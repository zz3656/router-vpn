package app

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"router-vpn/internal/auth"
	"strings"
	"testing"

	"router-vpn/internal/domain"
	"router-vpn/internal/service"
)

func TestServiceProvisionedState(t *testing.T) {
	fresh := domain.State{Schema: 11}
	for _, k := range service.AllServiceKeys {
		if serviceProvisioned(fresh, k) {
			t.Fatalf("%s should report unprovisioned for a fresh state", k)
		}
	}
	st := domain.State{L2TPPSK: "psk-value", WGServerPrivateKey: "priv", WGServerPublicKey: "pub"}
	if !serviceProvisioned(st, "l2tp") {
		t.Fatal("l2tp should be provisioned when L2TPPSK is set")
	}
	if !serviceProvisioned(st, "wireguard") {
		t.Fatal("wireguard should be provisioned when server key pair is set")
	}
}

func TestEnsureServiceSecretsL2TP(t *testing.T) {
	oldState := statePath
	statePath = filepath.Join(t.TempDir(), "state.json")
	defer func() { statePath = oldState }()

	a := &App{State: domain.State{Schema: 11, PublicHost: "203.0.113.10"}}
	if err := a.ensureServiceSecrets("l2tp"); err != nil {
		t.Fatalf("ensure l2tp: %v", err)
	}
	psk := a.State.L2TPPSK
	if strings.TrimSpace(psk) == "" || !serviceProvisioned(a.State, "l2tp") {
		t.Fatalf("L2TPPSK not generated: %q", psk)
	}
	// Second call must keep the existing PSK.
	if err := a.ensureServiceSecrets("l2tp"); err != nil {
		t.Fatalf("ensure l2tp again: %v", err)
	}
	if a.State.L2TPPSK != psk {
		t.Fatalf("L2TPPSK changed on second ensure: %q -> %q", psk, a.State.L2TPPSK)
	}
}

func TestSetupWizardEnableServiceGeneratesSecrets(t *testing.T) {
	oldState := statePath
	statePath = filepath.Join(t.TempDir(), "state.json")
	defer func() { statePath = oldState }()

	app := &App{
		State: domain.State{Schema: 11, AdminUser: "admin", AdminPasswordHash: auth.HashPassword("initpass1234"),
			InitialPassword: false, SetupDone: false,
			PanelPort:       8080,
			EnabledServices: map[string]bool{"openvpn": false, "l2tp": false, "wireguard": false}},
		sessions:       map[string]*adminSession{},
		skipApplyFiles: true,
	}
	// Enable only L2TP through the wizard's setService path.
	if err := app.setService("l2tp", true); err != nil {
		t.Fatalf("setService l2tp: %v", err)
	}
	if !serviceProvisioned(app.State, "l2tp") {
		t.Fatal("enabling l2tp via wizard should provision its PSK")
	}
	if serviceProvisioned(app.State, "wireguard") || serviceProvisioned(app.State, "openvpn") {
		t.Fatal("other services must stay unprovisioned")
	}
}

func TestHandleSetupServicesProvisionsSelected(t *testing.T) {
	oldState := statePath
	statePath = filepath.Join(t.TempDir(), "state.json")
	defer func() { statePath = oldState }()

	app := &App{
		State: domain.State{Schema: 11, AdminUser: "admin", AdminPasswordHash: auth.HashPassword("initpass1234"),
			InitialPassword: false, SetupDone: false,
			PanelPort:       8080,
			EnabledServices: map[string]bool{"openvpn": false, "l2tp": false, "wireguard": false}},
		sessions:       map[string]*adminSession{},
		skipApplyFiles: true,
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/setup/services", strings.NewReader(`{"services":{"openvpn":false,"l2tp":true,"wireguard":false}}`))
	app.handleSetupServices(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("setup services status = %d %s", rec.Code, rec.Body.String())
	}
	if !serviceProvisioned(app.State, "l2tp") || !app.State.EnabledServices["l2tp"] {
		t.Fatal("l2tp should be enabled and provisioned")
	}
	if app.State.EnabledServices["openvpn"] || app.State.EnabledServices["wireguard"] {
		t.Fatal("unselected services must stay disabled")
	}
}
