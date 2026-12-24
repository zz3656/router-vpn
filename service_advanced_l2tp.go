package main

import (
	"fmt"
	"net"
	"strings"
)

// L2TPAdvanced holds L2TP/IPsec server knobs exposed in the advanced modal.
// Zero values = historical defaults.
type L2TPAdvanced struct {
	MTU             int      `json:"mtu,omitempty"`               // 0 = 1400
	MRU             int      `json:"mru,omitempty"`               // 0 = 1400
	DNS             []string `json:"dns,omitempty"`               // empty = State.DNS
	LocalID         string   `json:"local_id,omitempty"`          // ipsec leftid
	RemoteID        string   `json:"remote_id,omitempty"`         // ipsec rightid
	IKESuites       string   `json:"ike_suites,omitempty"`        // ike=
	ESPSuites       string   `json:"esp_suites,omitempty"`        // esp=
	DisableCHAP     bool     `json:"disable_chap,omitempty"`      // default false = allow CHAP
	DisableMSCHAPv2 bool     `json:"disable_mschapv2,omitempty"`  // default false = allow MSCHAPv2
	LCPEchoInterval int      `json:"lcp_echo_interval,omitempty"` // 0 = 10
	LCPEchoFailure  int      `json:"lcp_echo_failure,omitempty"`  // 0 = never tear down
	ExtraConfig     string   `json:"extra_config,omitempty"`      // whitelisted extra pppd options
}

const (
	defaultL2TPIKESuites = "aes128-sha256-modp3072,aes256-sha256-modp3072,aes128-sha256-modp2048,aes256-sha256-modp2048,aes256-sha1-modp2048,aes128-sha1-modp2048,3des-sha1-modp1024!"
	defaultL2TPESPSuites = "aes256-sha256,aes128-sha256,aes256-sha1,aes128-sha1,3des-sha1!"
)

func (a L2TPAdvanced) effective() L2TPAdvanced {
	if a.MTU == 0 {
		a.MTU = 1400
	}
	if a.MRU == 0 {
		a.MRU = 1400
	}
	if a.IKESuites == "" {
		a.IKESuites = defaultL2TPIKESuites
	}
	if a.ESPSuites == "" {
		a.ESPSuites = defaultL2TPESPSuites
	}
	if a.LCPEchoInterval == 0 {
		a.LCPEchoInterval = 10
	}
	return a
}

func validL2TPID(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '.' || r == '-' || r == '_' || r == '@' || r == ':' || r == '/' || r == '+' || r == '=':
		default:
			return false
		}
	}
	return true
}

func validL2TPSuiteList(s string) bool {
	if len(s) > 512 || strings.TrimSpace(s) == "" {
		return false
	}
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '-' || r == '_' || r == ',' || r == '!':
		default:
			return false
		}
	}
	return true
}

func normalizeL2TPAdvanced(in L2TPAdvanced) (L2TPAdvanced, error) {
	adv := in.effective()
	if in.MTU != 0 && (in.MTU < 1000 || in.MTU > 1500) {
		return adv, fmt.Errorf("MTU 需在 1000-1500 之间")
	}
	if in.MRU != 0 && (in.MRU < 1000 || in.MRU > 1500) {
		return adv, fmt.Errorf("MRU 需在 1000-1500 之间")
	}
	if in.DisableCHAP && in.DisableMSCHAPv2 {
		return adv, fmt.Errorf("CHAP 与 MSCHAPv2 至少允许一种认证方式")
	}
	if in.LCPEchoInterval < 0 || in.LCPEchoInterval > 120 {
		return adv, fmt.Errorf("LCP echo 间隔需在 1-120 秒之间")
	}
	if in.LCPEchoFailure < 0 || in.LCPEchoFailure > 10 {
		return adv, fmt.Errorf("LCP echo 失败次数需在 0-10 之间")
	}
	dns := make([]string, 0, 2)
	seen := map[string]bool{}
	for _, d := range in.DNS {
		d = strings.TrimSpace(d)
		if d == "" || seen[d] {
			continue
		}
		if net.ParseIP(d) == nil {
			return adv, fmt.Errorf("L2TP DNS 格式错误：%s", d)
		}
		seen[d] = true
		dns = append(dns, d)
	}
	if len(dns) > 2 {
		return adv, fmt.Errorf("L2TP DNS 最多 2 条（首选/备选）")
	}
	adv.DNS = dns
	adv.LocalID = strings.TrimSpace(in.LocalID)
	adv.RemoteID = strings.TrimSpace(in.RemoteID)
	if adv.LocalID != "" && !validL2TPID(adv.LocalID) {
		return adv, fmt.Errorf("本地标识格式错误（仅字母数字 . - _ @ : / + =，最多 64 字符）")
	}
	if adv.RemoteID != "" && !validL2TPID(adv.RemoteID) {
		return adv, fmt.Errorf("对方标识格式错误（仅字母数字 . - _ @ : / + =，最多 64 字符）")
	}
	adv.IKESuites = strings.TrimSpace(in.IKESuites)
	if adv.IKESuites == "" {
		adv.IKESuites = defaultL2TPIKESuites
	} else if !validL2TPSuiteList(adv.IKESuites) {
		return adv, fmt.Errorf("IKE 提案格式错误（算法用逗号分隔，如 aes256-sha256-modp3072）")
	}
	adv.ESPSuites = strings.TrimSpace(in.ESPSuites)
	if adv.ESPSuites == "" {
		adv.ESPSuites = defaultL2TPESPSuites
	} else if !validL2TPSuiteList(adv.ESPSuites) {
		return adv, fmt.Errorf("ESP 提案格式错误（算法用逗号分隔，如 aes256-sha256）")
	}
	extra, err := normalizeExtraConfig("l2tp", in.ExtraConfig)
	if err != nil {
		return adv, err
	}
	adv.ExtraConfig = extra
	return adv, nil
}
