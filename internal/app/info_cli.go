package app

// info_cli.go：只读的 `router-vpn info` 子命令，把安装 / 卸载脚本需要的字段
// （面板端口、各协议端口与启用状态、安全入口）以 key=value 行打印出来。
// state.json 现在是密文（RVENC1），bash 脚本无法再 grep/sed 明文 JSON，所以统一
// 走这里。和 auth-file 一样不拿数据目录锁：所有写入都是原子 rename，读到的
// 总是完整文件；也不创建 state.key，缺密钥时直接报错。

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"router-vpn/internal/store"

	"router-vpn/internal/domain"
	"router-vpn/internal/service"
)

func infoBool(v bool) int {
	if v {
		return 1
	}
	return 0
}

func stateInfo(w io.Writer) error {
	raw, err := os.ReadFile(statePath)
	if err != nil {
		return err
	}
	if bytes.HasPrefix(raw, []byte(store.StateCipherMagic)) {
		if _, err := os.Stat(stateKeyFile()); err != nil {
			return fmt.Errorf("state.json 已加密但读取不到密钥文件 %s: %w", stateKeyFile(), err)
		}
	}
	plain, _, err := decryptStateBytes(raw)
	if err != nil {
		return err
	}
	var st domain.State
	if err := json.Unmarshal(plain, &st); err != nil {
		return fmt.Errorf("state 解析失败: %w", err)
	}
	enabled := effectiveEnabledServices(st.EnabledServices)
	fmt.Fprintf(w, "panel_port=%d\n", domain.PanelPortOf(st))
	fmt.Fprintf(w, "openvpn_port=%d\n", domain.OpenVPNPortOf(st))
	fmt.Fprintf(w, "l2tp_port=%d\n", domain.L2TPPortOf(st))
	fmt.Fprintf(w, "wireguard_port=%d\n", domain.WireGuardPortOf(st))
	fmt.Fprintf(w, "entry_enabled=%d\n", infoBool(st.EntryEnabled))
	fmt.Fprintf(w, "entry_path=%s\n", st.EntryPath)
	for _, k := range service.AllServiceKeys {
		fmt.Fprintf(w, "enabled_%s=%d\n", k, infoBool(enabled[k]))
	}
	return nil
}
