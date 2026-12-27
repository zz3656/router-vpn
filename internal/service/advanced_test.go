package service

import (
	"encoding/json"
	"reflect"
	"testing"

	"router-vpn/internal/domain"
)

func TestMutateAdvancedPortPoolLZO(t *testing.T) {
	st := domain.State{
		Schema:        11,
		OpenVPNPort:   1194,
		L2TPPort:      1701,
		WireGuardPort: 51820,
	}
	req := AdvancedRequest{Port: 1195, LZO: new(bool)}
	changed, err := MutateAdvanced(&st, "openvpn", req)
	if err != nil {
		t.Fatal(err)
	}
	if st.OpenVPNPort != 1195 {
		t.Fatalf("port = %d, want 1195", st.OpenVPNPort)
	}
	if domain.OpenVPNLZOOf(st) {
		t.Fatal("LZO should be true")
	}
	if !reflect.DeepEqual(changed, []string{"port", "lzo"}) {
		t.Fatalf("changed = %v", changed)
	}

	// Re-applying the same values is a no-op.
	changed, err = MutateAdvanced(&st, "openvpn", req)
	if err != nil || len(changed) != 0 {
		t.Fatalf("repeat: changed=%v err=%v", changed, err)
	}
}

func TestMutateAdvancedRollsBackOnError(t *testing.T) {
	st := domain.State{
		Schema:        11,
		OpenVPNPort:   1194,
		L2TPPort:      1701,
		WireGuardPort: 51820,
	}
	before := st
	bad := json.RawMessage(`{"proto":`)
	_, err := MutateAdvanced(&st, "openvpn", AdvancedRequest{
		Port:      1195,
		PoolStart: "not-an-ip",
		PoolEnd:   "10.8.0.254",
		LZO:       new(bool),
		Advanced:  bad,
	})
	if err == nil {
		t.Fatal("invalid request must fail")
	}
	if !reflect.DeepEqual(st, before) {
		t.Fatalf("failed mutation leaked into state: %+v", st)
	}
}

func TestMutateAdvancedRejectsUnknownService(t *testing.T) {
	st := domain.State{Schema: 11, OpenVPNPort: 1194, L2TPPort: 1701, WireGuardPort: 51820}
	_, err := MutateAdvanced(&st, "bogus", AdvancedRequest{Port: 1234})
	if err == nil {
		t.Fatal("unknown service with port change must fail validation")
	}
}
