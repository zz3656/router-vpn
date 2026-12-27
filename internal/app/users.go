package app

import (
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"router-vpn/internal/api"
	"router-vpn/internal/domain"
	"router-vpn/internal/qrcode"
	"router-vpn/internal/service"
)

func (a *App) handleUsers(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		// 列表只回脱敏 DTO：口令、PSK、私钥都不出服务端，凭据走
		// GET /api/users/{name}/credentials（带审计）。
		a.mu.Lock()
		users := api.ToUserDTOs(a.State.Users)
		a.mu.Unlock()
		api.WriteData(w, http.StatusOK, map[string]interface{}{"users": users})
	case http.MethodPost:
		in, err := parseUserCreateInput(w, r)
		if err != nil {
			api.WriteErr(w, err)
			return
		}
		user, err := a.addUser(in.Username, in.Password, in.BillingRuleID, in.AllowedServices, in.MaxSessions, in.Note, in.L2TPPSK)
		if err != nil {
			api.WriteErr(w, err)
			return
		}
		api.WriteData(w, http.StatusOK, map[string]interface{}{"user": api.ToUserDTO(user)})
	default:
		api.WriteMethodNotAllowed(w, http.MethodGet, http.MethodPost)
	}
}

// userCreateRequest 是 POST /api/users 的请求体；校验后由 parseUserCreateInput
// 归一化成 addUser 需要的字段。handler 只负责调用 service 并写响应。
type userCreateRequest struct {
	Username        string   `json:"username"`
	Password        string   `json:"password"`
	L2TPPSK         string   `json:"l2tp_psk"`
	Note            string   `json:"note"`
	BillingRuleID   string   `json:"billing_rule_id"`
	AllowedServices []string `json:"allowed_services"`
	MaxSessions     *int     `json:"max_sessions"`
}

type userCreateInput struct {
	Username        string
	Password        string
	BillingRuleID   string
	AllowedServices []string
	MaxSessions     int
	Note            string
	L2TPPSK         string
}

func parseUserCreateInput(w http.ResponseWriter, r *http.Request) (userCreateInput, error) {
	var req userCreateRequest
	if err := api.DecodeJSONBody(w, r, &req); err != nil {
		return userCreateInput{}, err
	}
	req.Username = strings.TrimSpace(req.Username)
	if !domain.UsernameRE.MatchString(req.Username) {
		return userCreateInput{}, api.BadRequest("user.invalid_username", "用户名只能是 2-32 位字母、数字、下划线、点或横线")
	}
	if !domain.ValidPassword(req.Password) {
		return userCreateInput{}, api.BadRequest("user.invalid_password", "密码需要 4-64 位，且不能包含空白或引号")
	}
	note, err := normalizeUserNote(req.Note)
	if err != nil {
		return userCreateInput{}, err
	}
	l2tpPSK, err := normalizeL2TPPSK(req.L2TPPSK)
	if err != nil {
		return userCreateInput{}, err
	}
	if requestedL2TP(req.AllowedServices) && l2tpPSK == "" {
		return userCreateInput{}, api.BadRequest("user.l2tp_psk_required", "勾选 L2TP 时必须填写预共享密钥")
	}
	maxSessions := 1
	if req.MaxSessions != nil {
		maxSessions = *req.MaxSessions
	}
	return userCreateInput{
		Username: req.Username, Password: req.Password, BillingRuleID: req.BillingRuleID,
		AllowedServices: req.AllowedServices, MaxSessions: maxSessions, Note: note, L2TPPSK: l2tpPSK,
	}, nil
}

// userPatchRequest 是 PATCH /api/users/{name} 的请求体。
type userPatchRequest struct {
	Enabled         *bool     `json:"enabled"`
	Password        *string   `json:"password"`
	L2TPPSK         *string   `json:"l2tp_psk"`
	Note            *string   `json:"note"`
	QuotaBytes      *int64    `json:"quota_bytes"`
	CycleMode       *string   `json:"cycle_mode"`
	CycleDays       *int      `json:"cycle_days"`
	CycleAnchor     *string   `json:"cycle_anchor"`
	UploadKbps      *int      `json:"upload_kbps"`
	DownloadKbps    *int      `json:"download_kbps"`
	PricePerGBCents *int64    `json:"price_per_gb_cents"`
	BillingRuleID   *string   `json:"billing_rule_id"`
	AllowedServices *[]string `json:"allowed_services"`
	MaxSessions     *int      `json:"max_sessions"`
}

func parseUserPatchRequest(w http.ResponseWriter, r *http.Request) (userUpdate, error) {
	var req userPatchRequest
	if err := api.DecodeJSONBody(w, r, &req); err != nil {
		return userUpdate{}, err
	}
	if req.Enabled == nil && req.Password == nil && req.L2TPPSK == nil && req.Note == nil && req.QuotaBytes == nil && req.CycleMode == nil &&
		req.CycleDays == nil && req.CycleAnchor == nil && req.UploadKbps == nil && req.DownloadKbps == nil && req.PricePerGBCents == nil && req.BillingRuleID == nil &&
		req.AllowedServices == nil && req.MaxSessions == nil {
		return userUpdate{}, api.BadRequest("user.empty_patch", "至少需要 enabled、password、L2TP PSK、备注、计费或服务权限字段")
	}
	if req.Password != nil && !domain.ValidPassword(*req.Password) {
		return userUpdate{}, api.BadRequest("user.invalid_password", "密码需要 4-64 位，且不能包含空白或引号")
	}
	if req.L2TPPSK != nil {
		psk, err := normalizeL2TPPSK(*req.L2TPPSK)
		if err != nil {
			return userUpdate{}, err
		}
		req.L2TPPSK = &psk
	}
	if req.Note != nil {
		note, err := normalizeUserNote(*req.Note)
		if err != nil {
			return userUpdate{}, err
		}
		req.Note = &note
	}
	return userUpdate{
		Enabled: req.Enabled, Password: req.Password, L2TPPSK: req.L2TPPSK, Note: req.Note,
		QuotaBytes: req.QuotaBytes, CycleMode: req.CycleMode, CycleDays: req.CycleDays, CycleAnchor: req.CycleAnchor,
		UploadKbps: req.UploadKbps, DownloadKbps: req.DownloadKbps, PricePerGBCents: req.PricePerGBCents,
		BillingRuleID: req.BillingRuleID, AllowedServices: req.AllowedServices, MaxSessions: req.MaxSessions,
	}, nil
}

// rechargeRequest 是 POST /api/users/{name}/recharge 的请求体。
type rechargeRequest struct {
	AmountCents int64  `json:"amount_cents"`
	Note        string `json:"note"`
}

func (a *App) handleUserSub(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/users/")
	parts := strings.Split(rest, "/")
	if len(parts) == 0 || parts[0] == "" {
		api.WriteNotFound(w, "用户名不能为空")
		return
	}
	name := parts[0]
	if len(parts) == 1 {
		switch r.Method {
		case http.MethodDelete:
			if err := a.removeUser(name); err != nil {
				api.WriteErr(w, err)
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		case http.MethodPatch:
			patch, err := parseUserPatchRequest(w, r)
			if err != nil {
				api.WriteErr(w, err)
				return
			}
			user, err := a.updateUser(name, patch)
			if err != nil {
				api.WriteErr(w, err)
				return
			}
			api.WriteData(w, http.StatusOK, map[string]interface{}{"user": api.ToUserDTO(user)})
			return
		default:
			api.WriteMethodNotAllowed(w, http.MethodDelete, http.MethodPatch)
			return
		}
	}
	if len(parts) != 2 {
		api.WriteNotFound(w, "未知的用户子路径")
		return
	}
	if parts[1] == "subscription" {
		a.handleUserSubscription(w, r, name)
		return
	}
	if r.Method == http.MethodPost && parts[1] == "recharge" {
		var req rechargeRequest
		if err := api.DecodeJSONBody(w, r, &req); err != nil {
			api.WriteErr(w, err)
			return
		}
		user, err := a.rechargeUser(name, req.AmountCents, req.Note)
		if err != nil {
			api.WriteErr(w, err)
			return
		}
		api.WriteData(w, http.StatusOK, map[string]interface{}{"user": api.ToUserDTO(user)})
		return
	}
	if r.Method == http.MethodPost && parts[1] == "reset-wireguard" {
		user, err := a.resetUserWG(name)
		if err != nil {
			api.WriteErr(w, err)
			return
		}
		api.WriteData(w, http.StatusOK, map[string]interface{}{"user": api.ToUserDTO(user)})
		return
	}
	if r.Method != http.MethodGet {
		api.WriteMethodNotAllowed(w, http.MethodGet)
		return
	}
	a.mu.Lock()
	var user *domain.User
	for i := range a.State.Users {
		if a.State.Users[i].Username == name {
			u := a.State.Users[i]
			user = &u
			break
		}
	}
	publicHost := a.State.PublicHost
	ovpnPort := domain.OpenVPNPortOf(a.State)
	l2tpPort := domain.L2TPPortOf(a.State)
	wgPort := domain.WireGuardPortOf(a.State)
	ovpnAdv := a.State.OpenVPNAdvanced.Effective()
	ovpnLZO := domain.OpenVPNLZOOf(a.State)
	wgAdv := a.State.WireGuardAdvanced.Effective()
	serverWGPublic := a.State.WGServerPublicKey
	dns := append([]string(nil), a.State.DNS...)
	l2tpPSK := ""
	pskSource := "none"
	if user != nil {
		l2tpPSK = domain.UserL2TPPSK(*user, a.State)
		pskSource = api.L2TPSKSource(*user, a.State)
	}
	a.mu.Unlock()
	if user == nil {
		api.WriteErr(w, api.NotFound("user.not_found", "用户不存在"))
		return
	}
	switch parts[1] {
	case "credentials":
		a.auditCredentialRead(r, name, "账号凭据（密码 / L2TP PSK）")
		api.WriteData(w, http.StatusOK, api.UserCredentials{
			Username:      name,
			Password:      user.Password,
			L2TPPSK:       l2tpPSK,
			L2TPPSKSource: pskSource,
		})
	case "openvpn":
		if !user.AllowsService("openvpn") {
			api.WriteErr(w, api.Forbidden("user.service_disabled", "该账号未开通 OpenVPN 服务"))
			return
		}
		cfg, err := openVPNClientConfig(publicHost, ovpnPort, *user, ovpnAdv)
		if err != nil {
			api.WriteErr(w, api.AsInternal("user.openvpn_config", err))
			return
		}
		a.auditCredentialRead(r, name, "OpenVPN 配置文件")
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.ovpn"`, name))
		_, _ = io.WriteString(w, cfg)
	case "wireguard":
		if !user.AllowsService("wireguard") {
			api.WriteErr(w, api.Forbidden("user.service_disabled", "该账号未开通 WireGuard 服务"))
			return
		}
		a.auditCredentialRead(r, name, "WireGuard 配置文件")
		cfg := wireGuardClientConfig(publicHost, wgPort, serverWGPublic, *user, dns, wgAdv)
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.conf"`, name))
		_, _ = io.WriteString(w, cfg)
	case "wireguard-qr.svg":
		if !user.AllowsService("wireguard") {
			api.WriteErr(w, api.Forbidden("user.service_disabled", "该账号未开通 WireGuard 服务"))
			return
		}
		cfg := wireGuardClientConfig(publicHost, wgPort, serverWGPublic, *user, dns, wgAdv)
		svg, err := qrcode.SVG([]byte(cfg), 6)
		if err != nil {
			api.WriteErr(w, api.AsInternal("user.wireguard_qr", err))
			return
		}
		a.auditCredentialRead(r, name, "WireGuard 配置二维码")
		w.Header().Set("Content-Type", "image/svg+xml; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		_, _ = io.WriteString(w, svg)
	case "authinfo":
		a.auditCredentialRead(r, name, "接入信息（含口令 / PSK / 私钥）")
		api.WriteData(w, http.StatusOK, map[string]interface{}{"items": buildUserAuthInfo(*user, publicHost, ovpnPort, l2tpPort, wgPort, serverWGPublic, dns, l2tpPSK, readOpenVPNTAKey(), ovpnAdv, wgAdv, ovpnLZO)})
	case "ikuai-openvpn":
		if !user.AllowsService("openvpn") {
			api.WriteErr(w, api.Forbidden("user.service_disabled", "该账号未开通 OpenVPN 服务"))
			return
		}
		a.auditCredentialRead(r, name, "爱快 OpenVPN 填写向导（含客户端私钥）")
		api.WriteData(w, http.StatusOK, service.IKuaiOpenVPNGuide(service.IKuaiGuideInput{
			Host:     publicHost,
			Port:     ovpnPort,
			User:     *user,
			Adv:      ovpnAdv,
			DNS:      dns,
			TAKey:    readOpenVPNTAKey(),
			GlobalCA: buildOpenVPNGlobalCA(),
			LZO:      ovpnLZO,
		}))
	default:
		api.WriteNotFound(w, "未知的用户子路径")
	}
}

func normalizeUserNote(raw string) (string, error) {
	note := strings.TrimSpace(strings.NewReplacer("\r", " ", "\n", " ", "\t", " ").Replace(raw))
	if utf8.RuneCountInString(note) > 100 {
		return "", api.BadRequest("user.note", "备注最多 100 个字符")
	}
	for _, r := range note {
		if unicode.IsControl(r) {
			return "", api.BadRequest("user.note", "备注不能包含控制字符")
		}
	}
	return note, nil
}

func requestedL2TP(services []string) bool {
	for _, s := range services {
		if strings.EqualFold(strings.TrimSpace(s), "l2tp") {
			return true
		}
	}
	return false
}

func normalizeL2TPPSK(raw string) (string, error) {
	psk := strings.TrimSpace(raw)
	if psk == "" {
		return "", nil
	}
	if len(psk) < 8 || len(psk) > 64 {
		return "", api.BadRequest("user.l2tp_psk", "L2TP 预共享密钥需要 8-64 位")
	}
	for _, r := range psk {
		if r < 33 || r > 126 || r == '"' || r == '\\' {
			return "", api.BadRequest("user.l2tp_psk", "L2TP 预共享密钥不能包含空白、引号或反斜杠")
		}
	}
	return psk, nil
}

// auditCredentialRead 记录一次凭据导出：谁、从哪个 IP、导出了哪个账号的哪类
// 凭据。凭据端点是只读 GET，而 api.WithAccessLog 只记非 GET 与 5xx，所以留痕必须
// 在 handler 里显式做。调用方必须已经释放 a.mu（appendEventC 自己会加锁）。
func (a *App) auditCredentialRead(r *http.Request, username, what string) {
	a.appendEventC("info", "audit", fmt.Sprintf("导出凭据：%s（%s）", what, username),
		"user="+username+" kind="+what+" ip="+api.ClientIP(r))
}

// precheckAddUser 在生成密钥前先做一遍只读校验：用户名重复、地址池已满、计费规则
// 不存在都要先于「生成密钥失败」返回。真正的分配与写入在 addUser 里持锁重做一遍。
func (a *App) precheckAddUser(username, billingRuleID string, services []string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, u := range a.State.Users {
		if u.Username == username {
			return api.Conflict("user.exists", "用户名已存在")
		}
	}
	if domain.ContainsString(services, "wireguard") {
		wgStart, wgEnd := domain.PoolForService(a.State, "wireguard")
		wgRange, err := domain.ParsePoolRange("wireguard", wgStart, wgEnd)
		if err != nil {
			return api.AsBadRequest("user.pool", err)
		}
		if _, ok := domain.NextFreeHostInRange(a.State.Users, domain.WGPoolPrefix, wgRange.StartHost, wgRange.EndHost, func(u domain.User) string { return u.WGAddress }); !ok {
			return api.Conflict("user.pool_full", fmt.Sprintf("WireGuard 地址池已满（%s - %s）", wgStart, wgEnd))
		}
	}
	if rid := strings.TrimSpace(billingRuleID); rid != "" && findBillingRule(a.State.BillingRules, rid) == nil {
		return api.BadRequest("user.billing_rule", "计费规则不存在")
	}
	return nil
}

func (a *App) addUser(username, password, billingRuleID string, allowedServices []string, maxSessions int, note, l2tpPSK string) (domain.User, error) {
	services, err := domain.ValidateAllowedServices(allowedServices)
	if err != nil {
		return domain.User{}, api.AsBadRequest("user.services", err)
	}
	if maxSessions < 0 || maxSessions > domain.MaxSessionsLimit {
		return domain.User{}, api.BadRequest("user.max_sessions", fmt.Sprintf("最大同时拨号数需要 0 到 %d 之间的整数", domain.MaxSessionsLimit))
	}

	// 先做一遍只读校验：参数错误必须先于「生成密钥失败」返回（契约测试依赖这个顺序）。
	if err := a.precheckAddUser(username, billingRuleID, services); err != nil {
		return domain.User{}, err
	}

	// applyMu 串行化系统副作用；密钥生成（exec wg）在锁外，a.mu 只保护内存与落盘。
	a.applyMu.Lock()
	defer a.applyMu.Unlock()

	priv, err := wgGenKey()
	if err != nil {
		return domain.User{}, api.AsInternal("user.wg_key", err)
	}
	pub, err := wgPubKey(priv)
	if err != nil {
		return domain.User{}, api.AsInternal("user.wg_key", err)
	}
	psk, err := wgGenPSK()
	if err != nil {
		return domain.User{}, api.AsInternal("user.wg_key", err)
	}

	a.mu.Lock()
	for _, u := range a.State.Users {
		if u.Username == username {
			a.mu.Unlock()
			return domain.User{}, api.Conflict("user.exists", "用户名已存在")
		}
	}
	var wgAddress string
	if domain.ContainsString(services, "wireguard") {
		wgStart, wgEnd := domain.PoolForService(a.State, "wireguard")
		wgRange, err := domain.ParsePoolRange("wireguard", wgStart, wgEnd)
		if err != nil {
			a.mu.Unlock()
			return domain.User{}, api.AsBadRequest("user.pool", err)
		}
		var ok bool
		wgAddress, ok = domain.NextFreeHostInRange(a.State.Users, domain.WGPoolPrefix, wgRange.StartHost, wgRange.EndHost, func(u domain.User) string { return u.WGAddress })
		if !ok {
			a.mu.Unlock()
			return domain.User{}, api.Conflict("user.pool_full", fmt.Sprintf("WireGuard 地址池已满（%s - %s）", wgStart, wgEnd))
		}
	}
	user := domain.User{
		Username:        username,
		Password:        password,
		L2TPPSK:         l2tpPSK,
		Note:            note,
		Enabled:         true,
		WGPrivateKey:    priv,
		WGPublicKey:     pub,
		WGPreSharedKey:  psk,
		WGAddress:       wgAddress,
		CreatedAt:       time.Now().Format(time.RFC3339),
		AllowedServices: services,
		MaxSessions:     maxSessions,
	}
	ruleName := ""
	if rid := strings.TrimSpace(billingRuleID); rid != "" {
		rule := findBillingRule(a.State.BillingRules, rid)
		if rule == nil {
			a.mu.Unlock()
			return domain.User{}, api.BadRequest("user.billing_rule", "计费规则不存在")
		}
		domain.ApplyBillingRuleToUser(&user, *rule, true)
		ruleName = rule.Name
	}
	prevNextIP := a.State.WGNextIP
	if wgAddress != "" {
		if host := domain.HostOctet(wgAddress, domain.WGPoolPrefix); host+1 > a.State.WGNextIP {
			a.State.WGNextIP = host + 1
		}
	}
	a.State.Users = append(a.State.Users, user)
	if err := a.saveLocked(); err != nil {
		a.State.Users = a.State.Users[:len(a.State.Users)-1]
		a.State.WGNextIP = prevNextIP
		a.mu.Unlock()
		return domain.User{}, api.AsInternal("user.save", err)
	}
	st := a.State.Clone()
	a.mu.Unlock()

	if err := a.applyUserFiles(st); err != nil {
		a.revertUserChange(func(s *domain.State) {
			s.WGNextIP = prevNextIP
			for i := range s.Users {
				if s.Users[i].Username == username {
					s.Users = append(s.Users[:i], s.Users[i+1:]...)
					break
				}
			}
		})
		return domain.User{}, api.AsInternal("user.apply_files", err)
	}
	event := "创建用户：" + username
	if ruleName != "" {
		event += "（套用规则：" + ruleName + "）"
	}
	a.appendEventC("info", "user", event, "user="+username+" allowed_services="+strings.Join(user.EffectiveServices(), ",")+" max_sessions="+strconv.Itoa(user.MaxSessions))
	return user, nil
}
func (a *App) snapshotLocked() domain.State {
	snap := a.State
	snap.Users = append([]domain.User(nil), a.State.Users...)
	snap.DNS = append([]string(nil), a.State.DNS...)
	snap.BillingRules = append([]domain.BillingRule(nil), a.State.BillingRules...)
	for i := range snap.Users {
		src := a.State.Users[i].ChargedCents
		if src == nil {
			continue
		}
		dst := make(map[string]int64, len(src))
		for k, v := range src {
			dst[k] = v
		}
		snap.Users[i].ChargedCents = dst
	}
	return snap
}

// nextFreeHost returns the lowest unused host address in a /24 such as
// "10.66.0". Hosts 2-254 are allocatable (.1 is the server). Deleted users
// release their address, so long-lived installations do not leak the pool.

func (a *App) removeUser(username string) error {
	a.applyMu.Lock()
	defer a.applyMu.Unlock()

	a.mu.Lock()
	idx := -1
	for i, u := range a.State.Users {
		if u.Username == username {
			idx = i
			break
		}
	}
	if idx < 0 {
		a.mu.Unlock()
		return api.NotFound("user.not_found", "用户不存在")
	}
	removed := a.State.Users[idx].Clone()
	a.State.Users = append(a.State.Users[:idx], a.State.Users[idx+1:]...)
	if err := a.saveLocked(); err != nil {
		a.State.Users = append(a.State.Users, domain.User{})
		copy(a.State.Users[idx+1:], a.State.Users[idx:])
		a.State.Users[idx] = removed
		a.mu.Unlock()
		return api.AsInternal("user.save", err)
	}
	st := a.State.Clone()
	a.mu.Unlock()

	if err := a.applyUserFiles(st); err != nil {
		a.revertUserChange(func(s *domain.State) {
			for i := range s.Users {
				if s.Users[i].Username == username {
					return // 别的请求已经重建同名用户：不动它
				}
			}
			pos := idx
			if pos > len(s.Users) {
				pos = len(s.Users)
			}
			s.Users = append(s.Users, domain.User{})
			copy(s.Users[pos+1:], s.Users[pos:])
			s.Users[pos] = removed
		})
		return api.AsInternal("user.apply_files", err)
	}
	// Keep the deleted account's ledger rows in the archive and drop its
	// cursors, so an account created later with the same name does not inherit
	// the old traffic (and an instant quota ban).
	a.usage.ArchiveUser(username, time.Now())
	if n := terminateL2TPSessionsForAccount(username, removed.L2TPAddress); n > 0 {
		a.appendEventC("info", "user", fmt.Sprintf("断开用户 %s 的 %d 个 L2TP 会话", username, n), "user="+username+" l2tp="+removed.L2TPAddress)
	}
	if err := terminateOpenVPNSessionsForUser(username); err == nil {
		a.appendEventC("info", "user", fmt.Sprintf("断开用户 %s 的 OpenVPN 会话", username), "user="+username)
	}
	a.appendEventC("info", "user", "删除用户："+username, "user="+username+" l2tp="+removed.L2TPAddress+" wg="+removed.WGAddress)
	return nil
}

// userUpdateFlags 记录这次更新触发了哪些后续动作（踢会话、写事件）。
type userUpdate struct {
	Enabled         *bool
	Password        *string
	L2TPPSK         *string
	Note            *string
	QuotaBytes      *int64
	CycleMode       *string
	CycleDays       *int
	CycleAnchor     *string
	UploadKbps      *int
	DownloadKbps    *int
	PricePerGBCents *int64
	BillingRuleID   *string
	AllowedServices *[]string
	MaxSessions     *int
}

type userUpdateFlags struct {
	pwChanged       bool
	pskChanged      bool
	noteChanged     bool
	billingChanged  bool
	servicesChanged bool
	revokedOpenVPN  bool
	revokedL2TP     bool
	wgRevoked       bool
}

// userUpdatePlan 是 planUserUpdate 的产物：内存变更已落盘，剩下的系统副作用
// （重写受管配置、踢会话）在锁外按快照执行。
type userUpdatePlan struct {
	changed  bool
	state    domain.State
	user     domain.User
	rollback userRollback
	flags    userUpdateFlags
}

// planUserUpdate 在 a.mu 内完成校验、内存变更与落盘，返回渲染配置用的深拷贝快照。
// 校验失败时用整份快照还原（此时仍持锁，不会有并发写入被覆盖）。
func (a *App) planUserUpdate(username string, patch userUpdate, newPSK string, newPSKErr error) (userUpdatePlan, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	idx := -1
	for i := range a.State.Users {
		if a.State.Users[i].Username == username {
			idx = i
			break
		}
	}
	if idx < 0 {
		return userUpdatePlan{}, api.NotFound("user.not_found", "用户不存在")
	}
	snap := a.snapshotLocked()
	rollback := captureUserRollback(&a.State, idx)
	u := &a.State.Users[idx]
	changed := false
	var flags userUpdateFlags
	oldOpenVPN := u.AllowsService("openvpn")
	oldL2TP := u.AllowsService("l2tp")
	if patch.AllowedServices != nil {
		services, err := domain.ValidateAllowedServices(*patch.AllowedServices)
		if err != nil {
			a.State = snap
			return userUpdatePlan{}, api.AsBadRequest("user.services", err)
		}
		if !domain.SameStringSet(u.EffectiveServices(), services) || len(u.AllowedServices) == 0 {
			u.AllowedServices = services
			changed = true
			flags.servicesChanged = true
		}
	}
	if u.AllowsService("wireguard") {
		if strings.TrimSpace(u.WGAddress) == "" {
			wgStart, wgEnd := domain.PoolForService(a.State, "wireguard")
			wgRange, err := domain.ParsePoolRange("wireguard", wgStart, wgEnd)
			if err != nil {
				a.State = snap
				return userUpdatePlan{}, api.AsBadRequest("user.pool", err)
			}
			addr, ok := domain.NextFreeHostInRange(a.State.Users, domain.WGPoolPrefix, wgRange.StartHost, wgRange.EndHost, func(x domain.User) string { return x.WGAddress })
			if !ok {
				a.State = snap
				return userUpdatePlan{}, api.Conflict("user.pool_full", fmt.Sprintf("WireGuard 地址池已满（%s - %s）", wgStart, wgEnd))
			}
			u.WGAddress = addr
			changed = true
			if host := domain.HostOctet(addr, domain.WGPoolPrefix); host+1 > a.State.WGNextIP {
				a.State.WGNextIP = host + 1
			}
		}
	} else if u.WGAddress != "" {
		u.WGAddress = ""
		changed = true
		flags.wgRevoked = true
	}
	if patch.MaxSessions != nil {
		if *patch.MaxSessions < 0 || *patch.MaxSessions > domain.MaxSessionsLimit {
			a.State = snap
			return userUpdatePlan{}, api.BadRequest("user.max_sessions", fmt.Sprintf("最大同时拨号数需要 0 到 %d 之间的整数", domain.MaxSessionsLimit))
		}
		if u.MaxSessions != *patch.MaxSessions {
			u.MaxSessions = *patch.MaxSessions
			changed = true
			flags.servicesChanged = true
		}
	}
	flags.revokedOpenVPN = oldOpenVPN && !u.AllowsService("openvpn")
	flags.revokedL2TP = oldL2TP && !u.AllowsService("l2tp")
	if patch.L2TPPSK != nil {
		if *patch.L2TPPSK == "" && u.AllowsService("l2tp") {
			a.State = snap
			return userUpdatePlan{}, api.BadRequest("user.l2tp_psk_required", "L2TP 用户需要预共享密钥")
		}
		if *patch.L2TPPSK != u.L2TPPSK {
			u.L2TPPSK = *patch.L2TPPSK
			changed = true
			flags.pskChanged = true
		}
	}
	if !oldL2TP && u.AllowsService("l2tp") && u.L2TPPSK == "" {
		if newPSKErr != nil {
			a.State = snap
			return userUpdatePlan{}, api.AsInternal("user.l2tp_psk", newPSKErr)
		}
		u.L2TPPSK = newPSK
		changed = true
		flags.pskChanged = true
	}
	if patch.Password != nil && *patch.Password != u.Password {
		u.Password = *patch.Password
		changed = true
		flags.pwChanged = true
	}
	if patch.Note != nil && *patch.Note != u.Note {
		u.Note = *patch.Note
		changed = true
		flags.noteChanged = true
	}
	if patch.Enabled != nil {
		if *patch.Enabled {
			if !u.Enabled || u.DisabledReason != "" {
				u.Enabled = true
				u.DisabledReason = ""
				changed = true
			}
		} else if u.Enabled || u.DisabledReason != "" {
			u.Enabled = false
			u.DisabledReason = ""
			changed = true
		}
	}
	if patch.QuotaBytes != nil {
		if *patch.QuotaBytes < 0 || *patch.QuotaBytes > domain.MaxQuotaBytes {
			a.State = snap
			return userUpdatePlan{}, api.BadRequest("user.quota", "流量配额格式错误：需要 0 到 1024 TB 之间的字节数")
		}
		if u.QuotaBytes != *patch.QuotaBytes {
			u.QuotaBytes = *patch.QuotaBytes
			changed = true
			flags.billingChanged = true
		}
	}
	if patch.CycleMode != nil {
		mode := strings.ToLower(strings.TrimSpace(*patch.CycleMode))
		if mode == "" {
			mode = "month"
		}
		if mode != "month" && mode != "custom" && mode != "none" && mode != "package" && mode != "week" && mode != "quarter" && mode != "year" {
			a.State = snap
			return userUpdatePlan{}, api.BadRequest("user.cycle", "套餐周期格式错误：流量套餐用 none，周期套餐可用 week/quarter/month/year 或 custom")
		}
		mode = domain.NormalizeCycleMode(mode)
		if u.CycleMode != mode {
			u.CycleMode = mode
			changed = true
			flags.billingChanged = true
		}
	}
	if patch.CycleDays != nil {
		if *patch.CycleDays < 0 || *patch.CycleDays > 366 {
			a.State = snap
			return userUpdatePlan{}, api.BadRequest("user.cycle", "自定义周期天数格式错误：需要 1 到 366")
		}
		if u.CycleDays != *patch.CycleDays {
			u.CycleDays = *patch.CycleDays
			changed = true
			flags.billingChanged = true
		}
	}
	if patch.CycleAnchor != nil {
		anchor := strings.TrimSpace(*patch.CycleAnchor)
		if anchor != "" && !domain.ValidCycleDate(anchor) {
			a.State = snap
			return userUpdatePlan{}, api.BadRequest("user.cycle", "周期起始日期格式错误：需要 YYYY-MM-DD")
		}
		if u.CycleAnchor != anchor {
			u.CycleAnchor = anchor
			changed = true
			flags.billingChanged = true
		}
	}
	if patch.UploadKbps != nil {
		if *patch.UploadKbps < 0 || *patch.UploadKbps > domain.MaxBandwidthKbps {
			a.State = snap
			return userUpdatePlan{}, api.BadRequest("user.bandwidth", "上行带宽限制格式错误：需要 0 到 10000000 kbit/s")
		}
		if u.UploadKbps != *patch.UploadKbps {
			u.UploadKbps = *patch.UploadKbps
			changed = true
			flags.billingChanged = true
		}
	}
	if patch.DownloadKbps != nil {
		if *patch.DownloadKbps < 0 || *patch.DownloadKbps > domain.MaxBandwidthKbps {
			a.State = snap
			return userUpdatePlan{}, api.BadRequest("user.bandwidth", "下行带宽限制格式错误：需要 0 到 10000000 kbit/s")
		}
		if u.DownloadKbps != *patch.DownloadKbps {
			u.DownloadKbps = *patch.DownloadKbps
			changed = true
			flags.billingChanged = true
		}
	}
	if patch.PricePerGBCents != nil {
		if *patch.PricePerGBCents < 0 || *patch.PricePerGBCents > domain.MaxPricePerGBCents {
			a.State = snap
			return userUpdatePlan{}, api.BadRequest("user.price", "流量单价格式错误：需要 0 到 10000000 元/GB")
		}
		if u.PricePerGBCents != *patch.PricePerGBCents {
			u.PricePerGBCents = *patch.PricePerGBCents
			changed = true
			flags.billingChanged = true
		}
	}
	if patch.BillingRuleID != nil {
		rid := strings.TrimSpace(*patch.BillingRuleID)
		if rid != "" {
			rule := findBillingRule(a.State.BillingRules, rid)
			if rule == nil {
				a.State = snap
				return userUpdatePlan{}, api.BadRequest("user.billing_rule", "计费规则不存在")
			}
			before := *u
			domain.ApplyBillingRuleToUser(u, *rule, u.BillingRuleID != rid)
			if u.BillingRuleID != before.BillingRuleID || u.QuotaBytes != before.QuotaBytes ||
				u.CycleMode != before.CycleMode || u.CycleDays != before.CycleDays || u.CycleAnchor != before.CycleAnchor ||
				u.UploadKbps != before.UploadKbps || u.DownloadKbps != before.DownloadKbps || u.PricePerGBCents != before.PricePerGBCents {
				changed = true
				flags.billingChanged = true
			}
		} else if u.BillingRuleID != "" {
			u.BillingRuleID = ""
			changed = true
			flags.billingChanged = true
		}
	} else if patch.QuotaBytes != nil || patch.CycleMode != nil || patch.CycleDays != nil || patch.CycleAnchor != nil ||
		patch.UploadKbps != nil || patch.DownloadKbps != nil || patch.PricePerGBCents != nil {
		// Direct per-field edits detach a user from a shared rule so later
		// rule edits do not overwrite explicit custom values.
		if u.BillingRuleID != "" {
			u.BillingRuleID = ""
			changed = true
			flags.billingChanged = true
		}
	}
	if patch.CycleMode != nil || patch.CycleDays != nil || patch.CycleAnchor != nil {
		mode := domain.NormalizeCycleMode(u.CycleMode)
		switch mode {
		case "custom":
			if u.CycleDays < 1 || u.CycleDays > 366 {
				a.State = snap
				return userUpdatePlan{}, api.BadRequest("user.cycle", "自定义周期必须设置 1 到 366 天")
			}
			if strings.TrimSpace(u.CycleAnchor) == "" {
				u.CycleAnchor = domain.BillingToday()
				flags.billingChanged = true
			}
		case "none":
			if u.CycleDays != 0 {
				u.CycleDays = 0
				changed = true
				flags.billingChanged = true
			}
			if u.CycleAnchor != "" {
				u.CycleAnchor = ""
				changed = true
				flags.billingChanged = true
			}
		case "month", "week", "quarter", "year":
			if u.CycleDays != 0 {
				u.CycleDays = 0
				changed = true
				flags.billingChanged = true
			}
			if u.CycleAnchor != "" {
				u.CycleAnchor = ""
				changed = true
				flags.billingChanged = true
			}
		}
		if u.CycleMode != mode {
			u.CycleMode = mode
			flags.billingChanged = true
			changed = true
		}
	}
	if !changed {
		return userUpdatePlan{user: u.Clone()}, nil
	}
	if err := a.saveLocked(); err != nil {
		a.State = snap
		return userUpdatePlan{}, api.AsInternal("user.save", err)
	}
	return userUpdatePlan{
		changed:  true,
		state:    a.State.Clone(),
		user:     u.Clone(),
		rollback: rollback,
		flags:    flags,
	}, nil
}

// updateUser 改一个用户：校验与落盘在 a.mu 内（planUserUpdate），写受管配置、踢会话、
// 写事件全部在锁外，由 applyMu 串行化。配置写入失败时只回滚这次改过的字段。
func (a *App) updateUser(username string, patch userUpdate) (domain.User, error) {
	// 新开通 L2TP 时要现生成预共享密钥（exec wg genpsk）：放在锁外，只有真的需要时
	// 才用，生成失败也只在需要时报错。
	newPSK, newPSKErr := "", error(nil)
	if patch.AllowedServices != nil {
		newPSK, newPSKErr = wgGenPSK()
	}

	a.applyMu.Lock()
	defer a.applyMu.Unlock()

	plan, err := a.planUserUpdate(username, patch, newPSK, newPSKErr)
	if err != nil {
		return domain.User{}, err
	}
	if !plan.changed {
		return plan.user, nil
	}
	if err := a.applyUserFiles(plan.state); err != nil {
		a.revertUserChange(plan.rollback.restore)
		return domain.User{}, api.AsInternal("user.apply_files", err)
	}

	u := plan.user
	f := plan.flags
	if f.pwChanged || f.pskChanged || (patch.Enabled != nil && !*patch.Enabled) {
		if err := terminateOpenVPNSessionsForUser(username); err == nil {
			a.appendEvent("info", fmt.Sprintf("断开用户 %s 的 OpenVPN 会话", username))
		}
		if n := terminateL2TPSessionsForAccount(username, u.L2TPAddress); n > 0 {
			a.appendEvent("info", fmt.Sprintf("断开用户 %s 的 %d 个 L2TP 会话", username, n))
		}
	} else if f.revokedOpenVPN || f.revokedL2TP {
		if f.revokedOpenVPN {
			if err := terminateOpenVPNSessionsForUser(username); err == nil {
				a.appendEvent("info", fmt.Sprintf("用户 %s 已取消开通 OpenVPN，断开现有会话", username))
			}
		}
		if f.revokedL2TP {
			if n := terminateL2TPSessionsForAccount(username, u.L2TPAddress); n > 0 {
				a.appendEvent("info", fmt.Sprintf("用户 %s 已取消开通 L2TP，断开 %d 个现有会话", username, n))
			}
		}
	}
	if f.wgRevoked {
		if err := terminateWireGuardSession(u.WGPublicKey); err == nil {
			a.appendEvent("info", fmt.Sprintf("用户 %s 已取消开通 WireGuard，断开现有会话", username))
		}
	}
	if f.billingChanged {
		ruleLabel := ""
		if u.BillingRuleID != "" {
			if r := findBillingRule(plan.state.BillingRules, u.BillingRuleID); r != nil {
				ruleLabel = "，规则=" + r.Name
			}
		}
		a.appendEvent("info", fmt.Sprintf("更新用户 %s 计费设置：配额=%d bytes，周期=%s，上行=%d kbit/s，下行=%d kbit/s，单价=%d 分/GB%s",
			username, u.QuotaBytes, domain.NormalizeCycleMode(u.CycleMode), u.UploadKbps, u.DownloadKbps, u.PricePerGBCents, ruleLabel))
	}
	if f.servicesChanged {
		services := u.EffectiveServices()
		labels := make([]string, 0, len(services))
		for _, svc := range services {
			labels = append(labels, service.Label(svc))
		}
		a.appendEvent("info", fmt.Sprintf("更新用户 %s 服务权限：开通=%s，最大同时拨号=%d%s",
			username, strings.Join(labels, "、"), u.MaxSessions, map[bool]string{true: "（不限制）", false: ""}[u.MaxSessions == 0]))
	}
	if patch.Enabled != nil {
		a.appendEvent("info", fmt.Sprintf("用户 %s %s", username, map[bool]string{true: "启用", false: "停用"}[*patch.Enabled]))
	}
	if patch.Password != nil {
		a.appendEvent("info", "重置用户密码："+username)
	}
	if f.noteChanged {
		a.appendEvent("info", "更新用户备注："+username)
	}
	if f.pskChanged {
		a.appendEvent("info", "更新用户 L2TP 预共享密钥："+username)
	}
	return u, nil
}
func (a *App) resetUserWG(username string) (domain.User, error) {
	a.applyMu.Lock()
	defer a.applyMu.Unlock()

	// 密钥生成是 exec，放在锁外。
	priv, err := wgGenKey()
	if err != nil {
		return domain.User{}, api.AsInternal("user.wg_key", err)
	}
	pub, err := wgPubKey(priv)
	if err != nil {
		return domain.User{}, api.AsInternal("user.wg_key", err)
	}
	psk, err := wgGenPSK()
	if err != nil {
		return domain.User{}, api.AsInternal("user.wg_key", err)
	}

	a.mu.Lock()
	idx := -1
	for i := range a.State.Users {
		if a.State.Users[i].Username == username {
			idx = i
			break
		}
	}
	if idx < 0 {
		a.mu.Unlock()
		return domain.User{}, api.NotFound("user.not_found", "用户不存在")
	}
	u := &a.State.Users[idx]
	prevPriv, prevPub, prevPSK := u.WGPrivateKey, u.WGPublicKey, u.WGPreSharedKey
	u.WGPrivateKey, u.WGPublicKey, u.WGPreSharedKey = priv, pub, psk
	if err := a.saveLocked(); err != nil {
		u.WGPrivateKey, u.WGPublicKey, u.WGPreSharedKey = prevPriv, prevPub, prevPSK
		a.mu.Unlock()
		return domain.User{}, api.AsInternal("user.save", err)
	}
	st := a.State.Clone()
	out := u.Clone()
	a.mu.Unlock()

	if err := a.applyUserFiles(st); err != nil {
		a.revertUserChange(func(s *domain.State) {
			for i := range s.Users {
				if s.Users[i].Username == username {
					s.Users[i].WGPrivateKey, s.Users[i].WGPublicKey, s.Users[i].WGPreSharedKey = prevPriv, prevPub, prevPSK
					break
				}
			}
		})
		return domain.User{}, api.AsInternal("user.apply_files", err)
	}
	a.appendEvent("info", "重新生成 WireGuard 密钥："+username)
	return out, nil
}
func (a *App) applyUserFiles(st domain.State) error {
	if a.applyUserFilesHook != nil {
		return a.applyUserFilesHook(st)
	}
	if a.skipApplyFiles || os.Getenv("ROUTER_VPN_PREVIEW") == "1" {
		return nil
	}
	if err := a.applyOpenVPNUserFiles(st); err != nil {
		return err
	}
	if err := writeL2TPConfigs(st); err != nil {
		return err
	}
	if err := writeWireGuardConfig(st); err != nil {
		return err
	}
	return syncWireGuard()
}

// applyOpenVPNUserFiles 补齐个人证书并重写 OpenVPN 服务端配置；CA bundle 或服务端
// 证书（公网地址变更后的重签）变了且服务在跑就重启一次（OpenVPN 只在启动时读 CA
// 与证书）。启动路径（loadApp）单独调它。
// 调用方应持有 applyMu（启动单线程路径可省略），且不得持有 a.mu。
func (a *App) applyOpenVPNUserFiles(st domain.State) error {
	if a.skipApplyFiles || os.Getenv("ROUTER_VPN_PREVIEW") == "1" {
		return nil
	}
	st, err := a.fillOpenVPNUserCerts(st)
	if err != nil {
		return err
	}
	bundlePath := filepath.Join(openVPNDir, "ca-bundle.crt")
	before, _ := os.ReadFile(bundlePath)
	certChanged, err := writeOpenVPNServerConfig(st)
	if err != nil {
		return err
	}
	after, _ := os.ReadFile(bundlePath)
	if (string(before) != string(after) || certChanged) && isActive("router-vpn-openvpn.service") {
		if err := restartUnit("router-vpn-openvpn.service"); err != nil {
			log.Printf("openvpn restart warning: %v", err)
		}
	}
	return nil
}

// fillOpenVPNUserCerts 为每个开通 OpenVPN 的用户补齐个人 CA 与客户端证书。openssl
// 在锁外跑（每用户数百毫秒到数秒），生成结果再在 a.mu 内合并回真 state 并落盘，
// 返回带新证书的快照供调用方渲染配置。
// 调用方应持有 applyMu（启动路径可省略），且不得持有 a.mu。
func (a *App) fillOpenVPNUserCerts(st domain.State) (domain.State, error) {
	generated := map[string]domain.User{}
	for i := range st.Users {
		u := &st.Users[i]
		if !u.AllowsService("openvpn") {
			continue
		}
		before := u.OVPNClientCert
		if err := ensureOpenVPNUserCerts(u); err != nil {
			return st, err
		}
		if before != u.OVPNClientCert {
			generated[u.Username] = *u
		}
	}
	if len(generated) == 0 {
		return st, nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for i := range a.State.Users {
		live := &a.State.Users[i]
		gen, ok := generated[live.Username]
		if !ok || !live.AllowsService("openvpn") || strings.TrimSpace(live.OVPNClientCert) != "" {
			continue // 等待期间别的请求已经补齐，或用户已不再开通 OpenVPN
		}
		live.OVPNCACert, live.OVPNCAKey = gen.OVPNCACert, gen.OVPNCAKey
		live.OVPNClientCert, live.OVPNClientKey = gen.OVPNClientCert, gen.OVPNClientKey
	}
	if err := a.saveLocked(); err != nil {
		return st, err
	}
	return a.State.Clone(), nil
}

// revertUserChange 在当前 state 上撤销这次改动并落盘，再按回滚后的快照尽力重写受管
// 配置（失败只记日志）。调用方必须持有 applyMu，且不得持有 a.mu。
func (a *App) revertUserChange(revert func(st *domain.State)) {
	a.mu.Lock()
	revert(&a.State)
	st := a.State.Clone()
	if err := a.saveLocked(); err != nil {
		log.Printf("回滚用户变更落盘失败: %v", err)
	}
	a.mu.Unlock()
	if err := a.applyUserFiles(st); err != nil {
		log.Printf("回滚后重写配置失败: %v", err)
	}
}

// userRollback 只记录 updateUser 可能改动的字段：回滚时不会覆盖别的请求在这期间
// 写入的余额、已结算流量（ChargedCents）或证书。
type userRollback struct {
	username        string
	AllowedServices []string
	WGAddress       string
	MaxSessions     int
	L2TPPSK         string
	Password        string
	Note            string
	Enabled         bool
	DisabledReason  string
	QuotaBytes      int64
	CycleMode       string
	CycleDays       int
	CycleAnchor     string
	UploadKbps      int
	DownloadKbps    int
	PricePerGBCents int64
	BillingRuleID   string
	WGNextIP        int
}

func captureUserRollback(st *domain.State, idx int) userRollback {
	u := &st.Users[idx]
	return userRollback{
		username:        u.Username,
		AllowedServices: append([]string(nil), u.AllowedServices...),
		WGAddress:       u.WGAddress,
		MaxSessions:     u.MaxSessions,
		L2TPPSK:         u.L2TPPSK,
		Password:        u.Password,
		Note:            u.Note,
		Enabled:         u.Enabled,
		DisabledReason:  u.DisabledReason,
		QuotaBytes:      u.QuotaBytes,
		CycleMode:       u.CycleMode,
		CycleDays:       u.CycleDays,
		CycleAnchor:     u.CycleAnchor,
		UploadKbps:      u.UploadKbps,
		DownloadKbps:    u.DownloadKbps,
		PricePerGBCents: u.PricePerGBCents,
		BillingRuleID:   u.BillingRuleID,
		WGNextIP:        st.WGNextIP,
	}
}

func (r userRollback) restore(st *domain.State) {
	st.WGNextIP = r.WGNextIP
	for i := range st.Users {
		if st.Users[i].Username != r.username {
			continue
		}
		u := &st.Users[i]
		u.AllowedServices = append([]string(nil), r.AllowedServices...)
		u.WGAddress = r.WGAddress
		u.MaxSessions = r.MaxSessions
		u.L2TPPSK = r.L2TPPSK
		u.Password = r.Password
		u.Note = r.Note
		u.Enabled = r.Enabled
		u.DisabledReason = r.DisabledReason
		u.QuotaBytes = r.QuotaBytes
		u.CycleMode = r.CycleMode
		u.CycleDays = r.CycleDays
		u.CycleAnchor = r.CycleAnchor
		u.UploadKbps = r.UploadKbps
		u.DownloadKbps = r.DownloadKbps
		u.PricePerGBCents = r.PricePerGBCents
		u.BillingRuleID = r.BillingRuleID
		return
	}
}
