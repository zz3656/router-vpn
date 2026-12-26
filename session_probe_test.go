package main

import (
	"testing"
	"time"
)

// Clients that firewall server-initiated ICMP but still pass traffic must not
// be reported as 100% loss: such samples are OK with RTT 0 (unknown), and the
// RTT average must ignore them instead of diluting to 0ms.
func TestProbeStatsAliveWithoutRTT(t *testing.T) {
	now := time.Now()
	samples := []sessionProbeSample{
		{At: now.Add(-20 * time.Second), OK: true, RTTms: 0},
		{At: now.Add(-10 * time.Second), OK: true, RTTms: 0},
		{At: now.Add(-5 * time.Second), OK: true, RTTms: 0},
	}
	count, fails, loss, rtt := probeStats(samples, now)
	if count != 3 || fails != 0 || loss != 0 {
		t.Fatalf("alive-without-RTT samples must not count as loss: count=%d fails=%d loss=%f", count, fails, loss)
	}
	if rtt != 0 {
		t.Fatalf("RTT must stay unknown (0) when no sample measured it, got %f", rtt)
	}
}

func TestProbeStatsMixedRTT(t *testing.T) {
	now := time.Now()
	samples := []sessionProbeSample{
		{At: now.Add(-30 * time.Second), OK: true, RTTms: 40},
		{At: now.Add(-20 * time.Second), OK: true, RTTms: 0},
		{At: now.Add(-10 * time.Second), OK: false, RTTms: 0},
		{At: now.Add(-5 * time.Second), OK: true, RTTms: 60},
	}
	count, fails, loss, rtt := probeStats(samples, now)
	if count != 4 || fails != 1 {
		t.Fatalf("count/fails wrong: %d/%d", count, fails)
	}
	if loss != 25 {
		t.Fatalf("loss want 25 got %f", loss)
	}
	if rtt != 50 {
		t.Fatalf("RTT average must ignore unknown samples: want 50 got %f", rtt)
	}
}
