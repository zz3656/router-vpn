package main

// clone 深拷贝一份 State。快照要带出 a.mu 临界区（写 /etc 配置、跑 systemctl、
// 等单元 active 都在锁外做），浅拷贝会和写方共享 Users / DNS / 各种 map 与指针
// 字段，`go test -race` 会直接报数据竞争。
func (s State) clone() State {
	out := s
	if s.OpenVPNLZO != nil {
		v := *s.OpenVPNLZO
		out.OpenVPNLZO = &v
	}
	out.DNS = append([]string(nil), s.DNS...)
	out.OpenVPNAdvanced.DataCiphers = append([]string(nil), s.OpenVPNAdvanced.DataCiphers...)
	out.OpenVPNAdvanced.PushDNS = append([]string(nil), s.OpenVPNAdvanced.PushDNS...)
	out.OpenVPNAdvanced.PushRoutes = append([]string(nil), s.OpenVPNAdvanced.PushRoutes...)
	out.L2TPAdvanced.DNS = append([]string(nil), s.L2TPAdvanced.DNS...)
	out.WireGuardAdvanced.AllowedIPs = append([]string(nil), s.WireGuardAdvanced.AllowedIPs...)
	if s.Users != nil {
		out.Users = make([]User, len(s.Users))
		for i, u := range s.Users {
			out.Users[i] = u.clone()
		}
	}
	out.BillingRules = append([]BillingRule(nil), s.BillingRules...)
	if s.EnabledServices != nil {
		out.EnabledServices = make(map[string]bool, len(s.EnabledServices))
		for k, v := range s.EnabledServices {
			out.EnabledServices[k] = v
		}
	}
	return out
}

// clone 深拷贝一个用户（ChargedCents 与 AllowedServices 是引用类型）。
func (u User) clone() User {
	out := u
	out.AllowedServices = append([]string(nil), u.AllowedServices...)
	if u.ChargedCents != nil {
		out.ChargedCents = make(map[string]int64, len(u.ChargedCents))
		for k, v := range u.ChargedCents {
			out.ChargedCents[k] = v
		}
	}
	return out
}

// snapshot 在 a.mu 下取一份深拷贝快照：可以在锁外随便读、随便渲染配置。
// 注意别在已经持有 a.mu 时调用（会自锁）。
func (a *App) snapshot() State {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.State.clone()
}
