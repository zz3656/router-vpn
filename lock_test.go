package main

import (
	"encoding/json"
	"os"
	"sync"
	"testing"
	"time"
)

// Phase 3b：系统副作用（写受管配置、执行计划、等单元 active、生成密钥）必须在
// a.mu 之外，由 applyMu 串行化；a.mu 临界区里只留内存读写与落盘 state.json。

func newLockTestApp(t *testing.T) *App {
	t.Helper()
	dir := t.TempDir()
	oldState, oldEvents := statePath, eventsPath
	statePath, eventsPath = dir+"/state.json", dir+"/events.json"
	t.Cleanup(func() { statePath, eventsPath = oldState, oldEvents })
	return &App{State: State{
		Schema: 11, PublicHost: "vpn.example.com", DNS: []string{"1.1.1.1"},
		OpenVPNPort: 1194, L2TPPort: 1701, WireGuardPort: 51820, PanelPort: 8080,
	}}
}

// TestConfigWriteHappensOutsideStateLock 在写受管配置的那一刻探测 a.mu：写配置
// 在锁外，所以另一个 goroutine 必须能立刻拿到锁。回归到「持锁写 /etc」时这里会
// 超时并失败（不会死锁——探测有上限，钩子照常返回 nil）。
func TestConfigWriteHappensOutsideStateLock(t *testing.T) {
	a := newLockTestApp(t)
	var mu sync.Mutex
	heldAny := false
	calls := 0
	a.applyFilesHook = func(kind string, st State) error {
		got := make(chan struct{})
		go func() { a.mu.Lock(); a.mu.Unlock(); close(got) }()
		free := false
		select {
		case <-got:
			free = true
		case <-time.After(2 * time.Second):
		}
		mu.Lock()
		calls++
		if !free {
			heldAny = true
		}
		mu.Unlock()
		return nil
	}
	if err := a.setServicePort("l2tp", 1702); err != nil {
		t.Fatalf("setServicePort: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if calls == 0 {
		t.Fatal("钩子没被调用，测试没测到东西")
	}
	if heldAny {
		t.Fatal("写受管配置时仍持有 a.mu")
	}
	if a.State.L2TPPort != 1702 {
		t.Fatalf("端口未生效：%d", a.State.L2TPPort)
	}
}

// TestConcurrentServiceCommitsAreSerialized 让多个保存并发跑：applyMu 串行化系统
// 副作用、a.mu 只保护内存与落盘，配合 -race 验证没有数据竞争，也不会写出互相
// 冲突的端口。
func TestConcurrentServiceCommitsAreSerialized(t *testing.T) {
	a := newLockTestApp(t)
	a.applyFilesHook = func(kind string, st State) error { return nil }

	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			switch i % 4 {
			case 0:
				_ = a.setServicePort("openvpn", 20000+i)
			case 1:
				_ = a.setServicePool("l2tp", "10.77.0.2", "10.77.0.20")
			case 2:
				_ = a.setOpenVPNLZO(i%2 == 0)
			case 3:
				_ = a.snapshot()
			}
		}(i)
	}
	wg.Wait()

	st := a.snapshot()
	ports := []int{openVPNPortOf(st), l2tpPortOf(st), wireGuardPortOf(st)}
	if ports[0] == ports[1] || ports[0] == ports[2] || ports[1] == ports[2] {
		t.Fatalf("并发保存写出了冲突端口：%v", ports)
	}
	raw, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatalf("读取 state.json：%v", err)
	}
	var onDisk State
	if err := json.Unmarshal(raw, &onDisk); err != nil {
		t.Fatalf("state.json 不是合法 JSON：%v", err)
	}
	if openVPNPortOf(onDisk) != ports[0] {
		t.Fatalf("落盘端口与内存不一致：%d / %d", openVPNPortOf(onDisk), ports[0])
	}
}

// TestSnapshotIsDeepCopy 确认带出锁外的快照不会和真 state 共享引用类型。
func TestSnapshotIsDeepCopy(t *testing.T) {
	a := &App{State: State{
		Schema: 11, DNS: []string{"1.1.1.1"},
		EnabledServices: map[string]bool{"openvpn": true},
		Users: []User{{
			Username: "u1", AllowedServices: []string{"openvpn"},
			ChargedCents: map[string]int64{"2026-12": 100},
		}},
		OpenVPNAdvanced: OpenVPNAdvanced{DataCiphers: []string{"AES-256-GCM"}},
	}}
	snap := a.snapshot()
	snap.DNS[0] = "9.9.9.9"
	snap.EnabledServices["openvpn"] = false
	snap.Users[0].Username = "changed"
	snap.Users[0].AllowedServices[0] = "l2tp"
	snap.Users[0].ChargedCents["2026-12"] = 999
	snap.OpenVPNAdvanced.DataCiphers[0] = "AES-128-GCM"

	if a.State.DNS[0] != "1.1.1.1" || !a.State.EnabledServices["openvpn"] {
		t.Fatal("快照与真 state 共享了 DNS / EnabledServices")
	}
	if a.State.Users[0].Username != "u1" || a.State.Users[0].AllowedServices[0] != "openvpn" {
		t.Fatal("快照与真 state 共享了 Users")
	}
	if a.State.Users[0].ChargedCents["2026-12"] != 100 {
		t.Fatal("快照与真 state 共享了 ChargedCents")
	}
	if a.State.OpenVPNAdvanced.DataCiphers[0] != "AES-256-GCM" {
		t.Fatal("快照与真 state 共享了高级参数里的切片")
	}
}
