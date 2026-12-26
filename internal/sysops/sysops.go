// Package sysops 收敛面板对系统的副作用：原子写受管配置、探测与操作 systemd
// 单元，以及把「要重写哪些文件、要不要重启守护进程」表达成可以先预览、再执行
// 的计划（Plan）。
//
// 三条规矩：
//
//   - 写配置一律 tmp + fsync + rename + 目录 fsync。写入失败时目标文件保持原样，
//     绝不会留下被截断的半份配置——守护进程读到坏配置会直接起不来，而面板此前
//     用 os.WriteFile 截断写，正好会制造这种半份文件。
//   - 计划先算出来再执行。调用方可以只把计划返回给前端做预览（dry-run），也可以
//     照着执行，并在失败时用旧 state 重写配置完成回滚。
//   - 计划区分 reload（在线同步，不断线）与 restart（断开现有会话），并逐条标注
//     DropsSessions，前端据此决定要不要二次确认。
//
// 这个包不持有任何业务状态：事务边界、state 回滚都由调用方（main 包）负责。
package sysops

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"router-vpn/internal/store"
)

const (
	// systemctlTimeout 是写操作（restart/stop/start 等）的上限：单元起不来时
	// 不能永久卡住调用方（systemd 自己可能等 90s）。
	systemctlTimeout = 20 * time.Second
	// probeTimeout 用于只读探测（is-active / is-enabled / reset-failed）。
	probeTimeout = 3 * time.Second
)

// systemctlCmd 构造带超时的 systemctl 命令；cancel 必须在命令结束后调用。
func systemctlCmd(timeout time.Duration, args ...string) (*exec.Cmd, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	cmd := exec.CommandContext(ctx, "systemctl", args...)
	cmd.WaitDelay = time.Second
	return cmd, cancel
}

// Logf 记录 BestEffort 步骤的失败。默认丢弃；main 把它接到 log.Printf。
var Logf = func(format string, args ...any) {}

// WriteConfig 原子地写一份受管配置：同目录临时文件 + fsync + rename + 目录
// fsync，权限在 rename 之前就落到临时文件上，所以目标文件不会以更宽的权限
// 存在。失败时目标文件保持原样。
//
// 目录不存在时按 0700 创建；需要更宽目录权限的调用方（例如 /etc/ppp/ip-up.d）
// 请先自行 MkdirAll。
func WriteConfig(path string, data []byte, perm os.FileMode) error {
	return store.WriteFileAtomic(path, data, perm)
}

// Run 执行一条 systemctl 命令，失败时把输出一起带进错误。
func Run(args ...string) error {
	cmd, cancel := systemctlCmd(systemctlTimeout, args...)
	defer cancel()
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("systemctl %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

// UnitActive 报告单元当前是否在跑（只读探测）。
func UnitActive(unit string) bool {
	cmd, cancel := systemctlCmd(probeTimeout, "is-active", "--quiet", unit)
	defer cancel()
	return cmd.Run() == nil
}

// UnitEnabled 报告单元是否设为开机自启（只读探测）。
func UnitEnabled(unit string) bool {
	return Run("is-enabled", unit) == nil
}

// RestartUnit 重启单元：先 reset-failed，免得上一次失败留下的状态挡住启动。
func RestartUnit(unit string) error {
	reset, cancel := systemctlCmd(probeTimeout, "reset-failed", unit)
	_ = reset.Run()
	cancel()
	return Run("restart", unit)
}

// StopUnit 停止单元。
func StopUnit(unit string) error {
	return Run("stop", unit)
}

// WaitActive 轮询直到所有单元都 active 或超时，用来判断「新配置能不能起来」。
// 空列表视为成功。
func WaitActive(units []string, timeout time.Duration) bool {
	if len(units) == 0 {
		return true
	}
	deadline := time.Now().Add(timeout)
	for {
		ok := true
		for _, u := range units {
			if !UnitActive(u) {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(250 * time.Millisecond)
	}
}
