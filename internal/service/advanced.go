package service

import (
	"encoding/json"
	"fmt"
	"strings"

	"router-vpn/internal/api"
	"router-vpn/internal/domain"
)

// AdvancedRequest 是服务高级配置保存/预览请求体。DryRun 只算变更与影响面
// （计划），不落盘、不写配置、不重启任何服务。
type AdvancedRequest struct {
	Port      int             `json:"port"`
	PoolStart string          `json:"pool_start"`
	PoolEnd   string          `json:"pool_end"`
	Autostart *bool           `json:"autostart"`
	LZO       *bool           `json:"lzo"`
	Advanced  json.RawMessage `json:"advanced"`
	DryRun    bool            `json:"dry_run"`
}

// MutateAdvanced 把请求里的端口/地址池/LZO/高级参数落到 st（只改内存），
// 返回变更标签。任何一步校验失败都会把 st 还原，调用方不会拿到改了一半的状态。
// 纯函数式：既可以先在快照上试算（dry-run），也可以在锁里改真 state。
func MutateAdvanced(st *domain.State, name string, req AdvancedRequest) ([]string, error) {
	old := *st
	fail := func(err error) ([]string, error) {
		*st = old
		return nil, err
	}
	var changed []string

	if req.Port != 0 {
		cur := map[string]int{"openvpn": domain.OpenVPNPortOf(*st), "l2tp": domain.L2TPPortOf(*st), "wireguard": domain.WireGuardPortOf(*st)}[name]
		if req.Port != cur {
			if err := domain.ValidateServicePortFor(*st, name, req.Port); err != nil {
				return fail(api.AsBadRequest("service.port", err))
			}
			switch name {
			case "openvpn":
				st.OpenVPNPort = req.Port
			case "l2tp":
				st.L2TPPort = req.Port
			case "wireguard":
				st.WireGuardPort = req.Port
			}
			changed = append(changed, "port")
		}
	}
	if strings.TrimSpace(req.PoolStart) != "" || strings.TrimSpace(req.PoolEnd) != "" {
		r, err := domain.ParsePoolRange(name, strings.TrimSpace(req.PoolStart), strings.TrimSpace(req.PoolEnd))
		if err != nil {
			return fail(api.AsBadRequest("service.pool", err))
		}
		curStart, curEnd := domain.PoolForService(*st, name)
		if curStart != r.Start || curEnd != r.End {
			switch name {
			case "openvpn":
				st.OpenVPNPoolStart, st.OpenVPNPoolEnd = r.Start, r.End
			case "l2tp":
				st.L2TPPoolStart, st.L2TPPoolEnd = r.Start, r.End
			case "wireguard":
				st.WGPoolStart, st.WGPoolEnd = r.Start, r.End
			}
			changed = append(changed, "pool")
		}
	}
	if name == "openvpn" && req.LZO != nil {
		if domain.OpenVPNLZOOf(*st) != *req.LZO {
			v := *req.LZO
			st.OpenVPNLZO = &v
			changed = append(changed, "lzo")
		}
	}
	if len(req.Advanced) > 0 && string(req.Advanced) != "null" {
		switch name {
		case "openvpn":
			var in domain.OpenVPNAdvanced
			if err := json.Unmarshal(req.Advanced, &in); err != nil {
				return fail(api.BadRequest("service.advanced", fmt.Sprintf("高级参数格式错误：%v", err)))
			}
			norm, err := domain.NormalizeOpenVPNAdvanced(in)
			if err != nil {
				return fail(api.AsBadRequest("service.advanced", err))
			}
			before := st.OpenVPNAdvanced.Effective()
			if diff := DiffLabels(before, norm); len(diff) > 0 {
				st.OpenVPNAdvanced = norm
				changed = append(changed, "advanced("+strings.Join(diff, ",")+")")
			}
		case "l2tp":
			var in domain.L2TPAdvanced
			if err := json.Unmarshal(req.Advanced, &in); err != nil {
				return fail(api.BadRequest("service.advanced", fmt.Sprintf("高级参数格式错误：%v", err)))
			}
			norm, err := domain.NormalizeL2TPAdvanced(in)
			if err != nil {
				return fail(api.AsBadRequest("service.advanced", err))
			}
			before := st.L2TPAdvanced.Effective()
			if diff := DiffLabels(before, norm); len(diff) > 0 {
				st.L2TPAdvanced = norm
				changed = append(changed, "advanced("+strings.Join(diff, ",")+")")
			}
		case "wireguard":
			var in domain.WireGuardAdvanced
			if err := json.Unmarshal(req.Advanced, &in); err != nil {
				return fail(api.BadRequest("service.advanced", fmt.Sprintf("高级参数格式错误：%v", err)))
			}
			norm, err := domain.NormalizeWireGuardAdvanced(in)
			if err != nil {
				return fail(api.AsBadRequest("service.advanced", err))
			}
			before := st.WireGuardAdvanced.Effective()
			if diff := DiffLabels(before, norm); len(diff) > 0 {
				st.WireGuardAdvanced = norm
				changed = append(changed, "advanced("+strings.Join(diff, ",")+")")
			}
		}
	}
	return changed, nil
}
