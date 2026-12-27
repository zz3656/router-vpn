package app

import (
	"router-vpn/internal/config"
	"router-vpn/internal/sysops"
)

// writeSystemdUnits 把面板自管的三个单元（文本见 internal/config/systemd.go）
// 原子写入 /etc/systemd/system。
func writeSystemdUnits() error {
	for path, content := range config.SystemdUnitFiles() {
		if err := sysops.WriteConfig(path, []byte(content), 0644); err != nil {
			return err
		}
	}
	return nil
}
