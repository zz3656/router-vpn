package sysops

import (
	"fmt"
	"strings"
)

// Action 是一个计划步骤要对 systemd 单元做的事。
type Action string

const (
	// ActionReload 在线同步配置，不重启守护进程、不断开现有会话
	// （例如 WireGuard 的 wg syncconf）。
	ActionReload Action = "reload"
	// ActionRestart 重启守护进程：现有会话会断开，客户端需要重连。
	ActionRestart Action = "restart"
	// ActionStart 启动一个当前没在跑的单元。
	ActionStart Action = "start"
	// ActionStop 停止单元：现有会话会断开，直到重新启动。
	ActionStop Action = "stop"
	// ActionEnable / ActionDisable 只改开机自启，不影响当前连接。
	ActionEnable  Action = "enable"
	ActionDisable Action = "disable"
)

// Step 是计划里的一步：动哪个单元、怎么动、会不会断线。
type Step struct {
	Unit   string `json:"unit"`
	Action Action `json:"action"`
	// DropsSessions 标注这一步会不会断开现有客户端会话。前端据此决定要不要
	// 二次确认，也是「影响面」的唯一事实来源。
	DropsSessions bool `json:"drops_sessions"`
	// BestEffort 为真时这一步失败不算整体失败，只记一条日志
	// （NAT 重载就是这种：它不影响隧道，失败不该让整次保存回滚）。
	BestEffort bool   `json:"best_effort,omitempty"`
	Note       string `json:"note,omitempty"`
	// Reload 只在 Action == ActionReload 时使用：非 systemctl 的在线同步动作。
	// 为 nil 时 reload 退化为 restart。函数不能进 JSON，所以标记 json:"-"。
	Reload func() error `json:"-"`
}

// Plan 描述一次变更会重写哪些文件、对守护进程做什么。它是纯数据：可以原样
// JSON 序列化返回给前端做预览（dry-run），也可以交给 Apply 执行。
type Plan struct {
	Files []string `json:"files"`
	Steps []Step   `json:"steps"`
	// Notes 是不对应任何单元、但用户需要知道的影响（例如「面板会在新端口重启」）。
	Notes []string `json:"notes,omitempty"`
}

// NewPlan 返回一个空计划（切片非 nil，JSON 里是 [] 而不是 null）。
func NewPlan() Plan {
	return Plan{Files: []string{}, Steps: []Step{}}
}

// Empty 报告计划是否什么都不做。
func (p Plan) Empty() bool {
	return len(p.Files) == 0 && len(p.Steps) == 0 && len(p.Notes) == 0
}

// DropsSessions 报告计划里是否有任何一步会断开现有会话。
func (p Plan) DropsSessions() bool {
	for _, s := range p.Steps {
		if s.DropsSessions {
			return true
		}
	}
	return false
}

// RestartedUnits 返回计划里真正会被重启或启动的单元（不含 BestEffort 步骤），
// 调用方用它在执行后等待单元 active，判断新配置是否把服务弄坏了。
func (p Plan) RestartedUnits() []string {
	out := []string{}
	for _, s := range p.Steps {
		if s.BestEffort {
			continue
		}
		if s.Action == ActionRestart || s.Action == ActionStart {
			out = append(out, s.Unit)
		}
	}
	return out
}

// Label 是一步的中文短标签。
func (s Step) Label() string {
	switch s.Action {
	case ActionReload:
		return "在线同步 " + s.Unit
	case ActionRestart:
		return "重启 " + s.Unit
	case ActionStart:
		return "启动 " + s.Unit
	case ActionStop:
		return "停止 " + s.Unit
	case ActionEnable:
		return "设为开机自启 " + s.Unit
	case ActionDisable:
		return "取消开机自启 " + s.Unit
	}
	return string(s.Action) + " " + s.Unit
}

// Lines 把计划逐条展开成中文说明，供前端确认框与事件日志使用。
func (p Plan) Lines() []string {
	out := make([]string, 0, len(p.Steps)+len(p.Notes))
	for _, s := range p.Steps {
		line := s.Label()
		if s.DropsSessions {
			line += "（在线客户端会断开并需要重连）"
		} else {
			line += "（不影响现有连接）"
		}
		if s.Note != "" {
			line += "：" + s.Note
		}
		out = append(out, line)
	}
	out = append(out, p.Notes...)
	return out
}

// Impact 是一句话的影响面摘要。
func (p Plan) Impact() string {
	if len(p.Steps) == 0 {
		if len(p.Files) == 0 && len(p.Notes) == 0 {
			return "不涉及服务重启"
		}
		return "只重写配置文件，不重启任何服务"
	}
	var drop, keep []string
	for _, s := range p.Steps {
		if s.DropsSessions {
			drop = append(drop, s.Unit)
		} else {
			keep = append(keep, s.Unit)
		}
	}
	parts := make([]string, 0, 3)
	if len(drop) > 0 {
		parts = append(parts, "会断开现有连接："+strings.Join(drop, "、"))
	}
	if len(keep) > 0 {
		parts = append(parts, "不影响现有连接："+strings.Join(keep, "、"))
	}
	if len(p.Notes) > 0 {
		parts = append(parts, strings.Join(p.Notes, "；"))
	}
	return strings.Join(parts, "；")
}

// StepError 指出计划在哪一步失败，调用方据此决定回滚范围
// （例如开机自启开关失败时不该回滚已经生效的配置）。
type StepError struct {
	Step Step
	Err  error
}

func (e *StepError) Error() string {
	return fmt.Sprintf("%s 失败: %v", e.Step.Label(), e.Err)
}

func (e *StepError) Unwrap() error { return e.Err }

// Apply 按顺序执行计划。某一步失败即停止并返回 *StepError；BestEffort 步骤的
// 失败只记日志，不影响后续步骤。
func (p Plan) Apply() error {
	return p.ApplyWith(Run)
}

// ApplyWith 用给定的 systemctl 执行器跑计划（单测注入假执行器）。
func (p Plan) ApplyWith(run func(args ...string) error) error {
	for _, s := range p.Steps {
		if err := applyStep(s, run); err != nil {
			if s.BestEffort {
				Logf("计划步骤（尽力而为）失败：%s: %v", s.Label(), err)
				continue
			}
			return &StepError{Step: s, Err: err}
		}
	}
	return nil
}

func applyStep(s Step, run func(args ...string) error) error {
	switch s.Action {
	case ActionReload:
		if s.Reload != nil {
			return s.Reload()
		}
		// 没有在线同步动作时退化为重启，语义上仍然是「让新配置生效」。
		_ = run("reset-failed", s.Unit)
		return run("restart", s.Unit)
	case ActionRestart:
		_ = run("reset-failed", s.Unit)
		return run("restart", s.Unit)
	case ActionStart:
		return run("start", s.Unit)
	case ActionStop:
		return run("stop", s.Unit)
	case ActionEnable:
		return run("enable", s.Unit)
	case ActionDisable:
		return run("disable", s.Unit)
	}
	return fmt.Errorf("未知动作 %q", s.Action)
}
