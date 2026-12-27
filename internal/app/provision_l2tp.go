package app

import (
	"fmt"
	"os"
	"path/filepath"

	"router-vpn/internal/config"
	"router-vpn/internal/domain"
	"router-vpn/internal/sysops"
)

func writeL2TPConfigs(st domain.State) error {
	if err := sysops.WriteConfig(ipsecConf, []byte(config.L2TPIPSecConfigText(st)), 0644); err != nil {
		return err
	}
	secrets := config.L2TPIPSecSecretsText(st)
	if err := sysops.WriteConfig(ipsecSecrets, []byte(secrets), 0600); err != nil {
		return err
	}
	_ = sysops.RunTimeout(sysops.TimeoutAction, "ipsec", "rereadsecrets")
	l2tpAuth := fmt.Sprintf("* * %s\n", st.L2TPPSK)
	if err := sysops.WriteConfig(l2tpSecrets, []byte(l2tpAuth), 0600); err != nil {
		return err
	}
	if err := sysops.WriteConfig(xl2tpdConf, []byte(config.XL2TPDConfText(st)), 0644); err != nil {
		return err
	}
	if err := sysops.WriteConfig(pppOptions, []byte(config.L2TPPPPOptionsText(st)), 0644); err != nil {
		return err
	}
	if err := writePPPUpHook(); err != nil {
		return err
	}
	return sysops.WriteConfig(pppChapSecrets, []byte(config.L2TPChapSecretsText(st)), 0600)
}

func writePPPUpHook() error {
	// /etc/ppp/ip-up.d 必须保持 0755：pppd 以非 root 身份跑 hook 目录里的脚本。
	if err := os.MkdirAll(filepath.Dir(pppUpHook), 0755); err != nil {
		return err
	}
	if err := sysops.WriteConfig(pppUpHook, []byte(config.PPPUpHookText()), 0755); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(pppDownHook), 0755); err != nil {
		return err
	}
	return sysops.WriteConfig(pppDownHook, []byte(config.PPPDownHookText()), 0755)
}
