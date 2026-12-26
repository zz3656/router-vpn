package service

import "testing"

func TestParseSystemdShow(t *testing.T) {
	out := `Id=router-vpn-openvpn.service
LoadState=loaded
ActiveState=active
UnitFileState=enabled

Id=wg-quick@wg0.service
LoadState=loaded
ActiveState=failed
UnitFileState=disabled

Id=xl2tpd.service
LoadState=not-found
ActiveState=inactive
UnitFileState=static

Id=router-vpn.service
LoadState=loaded
ActiveState=activating
UnitFileState=generated
`
	got := ParseSystemdShow(out)
	if len(got) != 4 {
		t.Fatalf("parsed %d units, want 4: %+v", len(got), got)
	}
	if st := got["router-vpn-openvpn.service"]; !st.Active || !st.Enabled || st.Failed {
		t.Errorf("openvpn state wrong: %+v", st)
	}
	if st := got["wg-quick@wg0.service"]; st.Active || st.Enabled || !st.Failed {
		t.Errorf("wg state wrong: %+v", st)
	}
	if st := got["xl2tpd.service"]; st.Active || !st.Enabled || st.Failed {
		t.Errorf("xl2tpd state wrong (static counts as enabled): %+v", st)
	}
	if st := got["router-vpn.service"]; !st.Active || !st.Enabled || st.Failed {
		t.Errorf("activating/generated state wrong: %+v", st)
	}
	if len(ParseSystemdShow("")) != 0 {
		t.Error("empty output should yield no units")
	}
}

func TestHealthFrom(t *testing.T) {
	states := map[string]UnitState{
		"a.service": {Active: true, Enabled: true},
		"b.service": {Active: true, Enabled: true},
		"c.service": {Active: false, Enabled: true, Failed: true},
	}
	if active, enabled, failed := HealthFrom(states, "a.service", "b.service"); !active || !enabled || failed {
		t.Errorf("healthy group = active:%v enabled:%v failed:%v", active, enabled, failed)
	}
	if active, enabled, failed := HealthFrom(states, "a.service", "c.service"); active || !enabled || !failed {
		t.Errorf("one-down group = active:%v enabled:%v failed:%v", active, enabled, failed)
	}
	// 缺失的 unit 视为未 active/未 enabled（与旧 serviceHealth 的零值语义一致）。
	if active, enabled, _ := HealthFrom(states, "missing.service"); active || enabled {
		t.Errorf("missing unit should not be active/enabled: active:%v enabled:%v", active, enabled)
	}
}
