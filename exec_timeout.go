package main

// exec_timeout.go：外部命令统一带超时。请求路径与后台循环里的 wg / ip /
// systemctl / iptables / openssl / ping 等命令若卡住，会在超时后被杀掉并返回
// 错误，而不是永久占住 goroutine 或 HTTP 请求。

import (
	"context"
	"os/exec"
	"time"
)

const (
	// cmdTimeoutProbe 用于只读状态探测（wg show / ip / iptables / ping /
	// systemctl show / wg-quick strip）。
	cmdTimeoutProbe = 3 * time.Second
	// cmdTimeoutAction 用于会写系统状态或生成密钥证书的命令（openssl、wg set /
	// syncconf / pubkey、ipsec rereadsecrets、systemctl restart、限速脚本等）。
	cmdTimeoutAction = 15 * time.Second
)

// commandTimeout 构造带超时的 *exec.Cmd；调用方必须在命令结束后调用 cancel
// （defer cancel()），否则超时定时器要等到点才释放。
func commandTimeout(timeout time.Duration, name string, args ...string) (*exec.Cmd, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	cmd := exec.CommandContext(ctx, name, args...)
	// 子进程被杀后若孙进程仍占着输出管道，最多再等 1s 让 Wait 返回。
	cmd.WaitDelay = time.Second
	return cmd, cancel
}

func outputTimeout(timeout time.Duration, name string, args ...string) ([]byte, error) {
	cmd, cancel := commandTimeout(timeout, name, args...)
	defer cancel()
	return cmd.Output()
}

func combinedOutputTimeout(timeout time.Duration, name string, args ...string) ([]byte, error) {
	cmd, cancel := commandTimeout(timeout, name, args...)
	defer cancel()
	return cmd.CombinedOutput()
}

func runTimeout(timeout time.Duration, name string, args ...string) error {
	cmd, cancel := commandTimeout(timeout, name, args...)
	defer cancel()
	return cmd.Run()
}
