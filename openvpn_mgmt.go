package main

import (
	"bufio"
	"errors"
	"fmt"
	"net"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"router-vpn/internal/domain"
)

var (
	openVPNManagementSocket = envOrDefault("ROUTER_VPN_OPENVPN_MGMT_SOCKET", "/var/run/router-vpn-openvpn.sock")
	openVPNClientIDRE       = regexp.MustCompile(`^[0-9]+$`)
)

// openVPNCA returns the PEM text of the panel-managed OpenVPN CA. It is shown
// through /api/status so the UI can offer a one-click copy button.
var openVPNCACache struct {
	sync.Mutex
	modTime time.Time
	size    int64
	data    string
}

// openVPNCA returns the CA certificate text, cached until the file changes so
// the 2-second status poll does not re-read it from disk every time.
func openVPNCA() string {
	path := etcDir + "/openvpn/ca.crt"
	fi, err := os.Stat(path)
	if err != nil {
		return ""
	}
	openVPNCACache.Lock()
	defer openVPNCACache.Unlock()
	if !openVPNCACache.modTime.IsZero() && openVPNCACache.modTime.Equal(fi.ModTime()) && openVPNCACache.size == fi.Size() {
		return openVPNCACache.data
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	openVPNCACache.modTime = fi.ModTime()
	openVPNCACache.size = fi.Size()
	openVPNCACache.data = string(data)
	return openVPNCACache.data
}

// openVPNManagementCommand sends one command over the OpenVPN management
// UNIX socket and waits for SUCCESS/ERROR/END. Only local root-owned socket
// access is needed; the panel runs as root in production.
func openVPNManagementCommand(command string) (string, error) {
	command = strings.TrimSpace(command)
	if command == "" || strings.ContainsAny(command, "\r\n") {
		return "", errors.New("无效的管理命令")
	}
	conn, err := net.DialTimeout("unix", openVPNManagementSocket, 2*time.Second)
	if err != nil {
		return "", fmt.Errorf("连接 OpenVPN 管理接口失败：%v", err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		return "", err
	}
	if _, err := fmt.Fprintf(conn, "%s\n", command); err != nil {
		return "", fmt.Errorf("发送管理命令失败：%v", err)
	}
	reader := bufio.NewReader(conn)
	var output strings.Builder
	for {
		line, readErr := reader.ReadString('\n')
		if line != "" {
			output.WriteString(line)
		}
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "SUCCESS:") {
			return output.String(), nil
		}
		if strings.HasPrefix(trimmed, "ERROR:") {
			return output.String(), errors.New(strings.TrimPrefix(trimmed, "ERROR:"))
		}
		if trimmed == "END" && !strings.HasPrefix(command, "status") {
			return output.String(), nil
		}
		if readErr != nil {
			if output.Len() > 0 {
				return output.String(), errors.New("OpenVPN 管理接口未返回成功结果")
			}
			return "", fmt.Errorf("读取管理接口响应失败：%v", readErr)
		}
	}
}

// terminateOpenVPNSession kills one OpenVPN client instance. Prefer the
// status-file Client ID via client-kill; fall back to common-name kill for
// older status files that do not include a Client ID column.
func terminateOpenVPNSession(clientID, username string) error {
	clientID = strings.TrimSpace(clientID)
	username = strings.TrimSpace(username)
	if clientID != "" {
		if !openVPNClientIDRE.MatchString(clientID) {
			return errors.New("会话 ID 格式错误")
		}
		_, err := openVPNManagementCommand("client-kill " + clientID)
		return err
	}
	if username == "" {
		return errors.New("缺少会话用户")
	}
	if !domain.UsernameRE.MatchString(username) {
		return errors.New("用户名格式错误")
	}
	_, err := openVPNManagementCommand("kill " + username)
	return err
}

// terminateOpenVPNSessionsForUser kills every active OpenVPN client instance
// belonging to one username (common name) when the user is disabled, deleted
// or changes password.
func terminateOpenVPNSessionsForUser(username string) error {
	username = strings.TrimSpace(username)
	if !domain.UsernameRE.MatchString(username) {
		return errors.New("用户名格式错误")
	}
	_, err := openVPNManagementCommand("kill " + username)
	return err
}
