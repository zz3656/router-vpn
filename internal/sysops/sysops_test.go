package sysops

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func assertContent(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取 %s 失败：%v", path, err)
	}
	if string(got) != want {
		t.Fatalf("%s 内容 = %q，want %q", path, got, want)
	}
}

func assertPerm(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s 失败：%v", path, err)
	}
	if fi.Mode().Perm() != want {
		t.Fatalf("%s 权限 = %v，want %v", path, fi.Mode().Perm(), want)
	}
}

func dirNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("读取目录 %s 失败：%v", dir, err)
	}
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

// 受管配置必须整份替换：写完目录里只剩目标文件，没有临时文件残留；权限按调用方
// 给的落盘，而不是沿用旧文件的权限。
func TestWriteConfigReplacesWholeFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "server.conf")

	if err := WriteConfig(path, []byte("port 1194\n"), 0600); err != nil {
		t.Fatalf("首次写入失败：%v", err)
	}
	assertContent(t, path, "port 1194\n")
	assertPerm(t, path, 0600)

	if err := WriteConfig(path, []byte("port 20000\n"), 0644); err != nil {
		t.Fatalf("覆盖写入失败：%v", err)
	}
	assertContent(t, path, "port 20000\n")
	assertPerm(t, path, 0644)

	if names := dirNames(t, dir); len(names) != 1 || names[0] != "server.conf" {
		t.Fatalf("目录里残留了临时文件：%v", names)
	}
}

// 写入失败时目标必须保持原样：旧的 os.WriteFile 会把文件截断成半份，守护进程读到
// 就会起不来。这里用「目标是一个非空目录」让 rename 失败，模拟写到一半出错。
func TestWriteConfigFailureKeepsTargetIntact(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "target")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatalf("建目录失败：%v", err)
	}
	inner := filepath.Join(path, "keep")
	if err := os.WriteFile(inner, []byte("原样"), 0600); err != nil {
		t.Fatalf("写占位文件失败：%v", err)
	}

	if err := WriteConfig(path, []byte("新内容"), 0600); err == nil {
		t.Fatal("目标不可替换时应当报错")
	}
	fi, err := os.Stat(path)
	if err != nil || !fi.IsDir() {
		t.Fatalf("目标被破坏了：err=%v isDir=%v", err, err == nil && fi.IsDir())
	}
	assertContent(t, inner, "原样")
	if names := dirNames(t, dir); len(names) != 1 || names[0] != "target" {
		t.Fatalf("失败后残留了临时文件：%v", names)
	}
}

// 目录不存在时自动创建（0700），面板不再因为「从没启用过某协议、目录还没建」而
// 让整次保存报 500。
func TestWriteConfigCreatesMissingDir(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "openvpn", "server.conf")
	if err := WriteConfig(path, []byte("port 1194\n"), 0644); err != nil {
		t.Fatalf("写入失败：%v", err)
	}
	assertContent(t, path, "port 1194\n")
	assertPerm(t, path, 0644)
	assertPerm(t, filepath.Dir(path), 0700)
}

func TestPlanApplyRunsStepsInOrder(t *testing.T) {
	var calls []string
	reloaded := false
	plan := NewPlan()
	plan.Steps = []Step{
		{Unit: "router-vpn-nat.service", Action: ActionRestart, BestEffort: true},
		{Unit: "router-vpn-openvpn.service", Action: ActionRestart, DropsSessions: true},
		{Unit: "wg-quick@wg0.service", Action: ActionReload, Reload: func() error { reloaded = true; return nil }},
		{Unit: "xl2tpd.service", Action: ActionEnable},
	}
	run := func(args ...string) error {
		calls = append(calls, strings.Join(args, " "))
		return nil
	}
	if err := plan.ApplyWith(run); err != nil {
		t.Fatalf("Apply 失败：%v", err)
	}
	want := []string{
		"reset-failed router-vpn-nat.service",
		"restart router-vpn-nat.service",
		"reset-failed router-vpn-openvpn.service",
		"restart router-vpn-openvpn.service",
		"enable xl2tpd.service",
	}
	if strings.Join(calls, "|") != strings.Join(want, "|") {
		t.Fatalf("systemctl 调用序列 = %v，want %v", calls, want)
	}
	if !reloaded {
		t.Fatal("reload 步骤的在线同步动作没有执行")
	}
}

func TestPlanApplyStopsAtFirstHardFailure(t *testing.T) {
	var calls []string
	plan := NewPlan()
	plan.Steps = []Step{
		{Unit: "router-vpn-openvpn.service", Action: ActionRestart, DropsSessions: true},
		{Unit: "xl2tpd.service", Action: ActionStop, DropsSessions: true},
	}
	run := func(args ...string) error {
		call := strings.Join(args, " ")
		calls = append(calls, call)
		if call == "restart router-vpn-openvpn.service" {
			return errors.New("boom")
		}
		return nil
	}
	err := plan.ApplyWith(run)
	var se *StepError
	if !errors.As(err, &se) {
		t.Fatalf("err = %v，want *StepError", err)
	}
	if se.Step.Unit != "router-vpn-openvpn.service" {
		t.Fatalf("失败步骤 = %s，want router-vpn-openvpn.service", se.Step.Unit)
	}
	for _, c := range calls {
		if strings.Contains(c, "xl2tpd.service") {
			t.Fatalf("前一步失败后不该继续执行：%v", calls)
		}
	}
}

// BestEffort 步骤（NAT 重载）失败只记日志：它不影响隧道，不该让整次保存回滚。
func TestPlanBestEffortFailureIsLoggedNotFatal(t *testing.T) {
	var logged []string
	old := Logf
	Logf = func(format string, args ...any) { logged = append(logged, format) }
	defer func() { Logf = old }()

	stopped := false
	plan := NewPlan()
	plan.Steps = []Step{
		{Unit: "router-vpn-nat.service", Action: ActionRestart, BestEffort: true},
		{Unit: "xl2tpd.service", Action: ActionStop, DropsSessions: true},
	}
	run := func(args ...string) error {
		if strings.Join(args, " ") == "restart router-vpn-nat.service" {
			return errors.New("nat 挂了")
		}
		stopped = true
		return nil
	}
	if err := plan.ApplyWith(run); err != nil {
		t.Fatalf("BestEffort 步骤失败不该让整份计划失败：%v", err)
	}
	if !stopped {
		t.Fatal("BestEffort 失败后后续步骤没有执行")
	}
	if len(logged) != 1 {
		t.Fatalf("应当记一条日志，实际 %d 条", len(logged))
	}
}

// 等待 active 的单元只算真正重启/启动的：NAT 是尽力而为的 oneshot，不能因为它
// 没起来就判定「新配置把服务弄坏了」并回滚。
func TestRestartedUnitsSkipsBestEffort(t *testing.T) {
	plan := NewPlan()
	plan.Steps = []Step{
		{Unit: "router-vpn-nat.service", Action: ActionRestart, BestEffort: true},
		{Unit: "router-vpn-openvpn.service", Action: ActionRestart, DropsSessions: true},
		{Unit: "xl2tpd.service", Action: ActionEnable},
	}
	got := plan.RestartedUnits()
	if len(got) != 1 || got[0] != "router-vpn-openvpn.service" {
		t.Fatalf("RestartedUnits = %v，want [router-vpn-openvpn.service]", got)
	}
}

func TestPlanImpactAndLines(t *testing.T) {
	empty := NewPlan()
	if got := empty.Impact(); got != "不涉及服务重启" {
		t.Fatalf("空计划 Impact = %q", got)
	}
	if empty.DropsSessions() {
		t.Fatal("空计划不该断线")
	}

	plan := NewPlan()
	plan.Files = []string{"/etc/router-vpn/openvpn/server.conf"}
	plan.Steps = []Step{
		{Unit: "router-vpn-nat.service", Action: ActionRestart, BestEffort: true, Note: "重载 NAT 与防火墙规则"},
		{Unit: "router-vpn-openvpn.service", Action: ActionRestart, DropsSessions: true},
	}
	plan.Notes = []string{"面板将在新端口重启"}

	if !plan.DropsSessions() {
		t.Fatal("应当报告会断线")
	}
	impact := plan.Impact()
	for _, want := range []string{"会断开现有连接：router-vpn-openvpn.service", "不影响现有连接：router-vpn-nat.service", "面板将在新端口重启"} {
		if !strings.Contains(impact, want) {
			t.Fatalf("Impact = %q，缺少 %q", impact, want)
		}
	}
	lines := plan.Lines()
	if len(lines) != 3 {
		t.Fatalf("Lines = %v，want 3 条", lines)
	}
	if !strings.Contains(lines[0], "不影响现有连接") || !strings.Contains(lines[1], "在线客户端会断开") {
		t.Fatalf("Lines = %v", lines)
	}
}

// 计划要能原样 JSON 化给前端做预览；Reload 是函数，不能进 JSON。
func TestPlanJSONShape(t *testing.T) {
	plan := NewPlan()
	plan.Files = []string{"/etc/wireguard/wg0.conf"}
	plan.Steps = []Step{
		{Unit: "wg-quick@wg0.service", Action: ActionReload, Reload: func() error { return nil }},
	}
	data, err := json.Marshal(plan)
	if err != nil {
		t.Fatalf("计划无法序列化：%v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("反序列化失败：%v", err)
	}
	for _, key := range []string{"files", "steps"} {
		if _, ok := decoded[key]; !ok {
			t.Fatalf("计划 JSON 缺少 %s：%s", key, data)
		}
	}
	if strings.Contains(string(data), "func") {
		t.Fatalf("Reload 函数被序列化了：%s", data)
	}
	steps, ok := decoded["steps"].([]any)
	if !ok || len(steps) != 1 {
		t.Fatalf("steps = %v", decoded["steps"])
	}
	step := steps[0].(map[string]any)
	if step["unit"] != "wg-quick@wg0.service" || step["action"] != "reload" || step["drops_sessions"] != false {
		t.Fatalf("step = %v", step)
	}
}

// 没有在线同步动作时 reload 退化为重启，语义仍然是「让新配置生效」。
func TestReloadWithoutHookFallsBackToRestart(t *testing.T) {
	var calls []string
	plan := NewPlan()
	plan.Steps = []Step{{Unit: "wg-quick@wg0.service", Action: ActionReload}}
	run := func(args ...string) error {
		calls = append(calls, strings.Join(args, " "))
		return nil
	}
	if err := plan.ApplyWith(run); err != nil {
		t.Fatalf("Apply 失败：%v", err)
	}
	if len(calls) != 2 || calls[0] != "reset-failed wg-quick@wg0.service" || calls[1] != "restart wg-quick@wg0.service" {
		t.Fatalf("调用序列 = %v", calls)
	}
}

func TestUnknownActionFails(t *testing.T) {
	plan := NewPlan()
	plan.Steps = []Step{{Unit: "x.service", Action: Action("frobnicate")}}
	err := plan.ApplyWith(func(args ...string) error { return nil })
	var se *StepError
	if !errors.As(err, &se) {
		t.Fatalf("err = %v，want *StepError", err)
	}
}
