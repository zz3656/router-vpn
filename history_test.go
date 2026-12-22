package main

import (
	"math"
	"path/filepath"
	"testing"
	"time"
)

func synthHistory(n int, stepSeconds int64, end time.Time) []HistorySeriesPoint {
	out := make([]HistorySeriesPoint, 0, n)
	start := end.Unix() - int64(n-1)*stepSeconds
	for i := 0; i < n; i++ {
		out = append(out, HistorySeriesPoint{
			Time: start + int64(i)*stepSeconds,
			CPU:  float64(i),
			Mem:  float64(i) * 2,
			TCP:  i, UDP: i * 3, Rx: float64(i) * 100, Tx: float64(i) * 50,
			Load1: float64(i) / 10, PanelMemory: int64(i) * 1024,
		})
	}
	return out
}

func TestDownsampleHistory(t *testing.T) {
	points := synthHistory(10, 2, time.Unix(1_000_000, 0))
	out := downsampleHistory(points, 3)
	if len(out) != 3 {
		t.Fatalf("len = %d, want 3", len(out))
	}
	// step = ceil(10/3) = 4 -> chunks [0..3], [4..7], [8..9]
	if math.Abs(out[0].CPU-1.5) > 1e-9 {
		t.Errorf("first CPU avg = %v, want 1.5", out[0].CPU)
	}
	if math.Abs(out[1].CPU-5.5) > 1e-9 {
		t.Errorf("second CPU avg = %v, want 5.5", out[1].CPU)
	}
	if math.Abs(out[2].CPU-8.5) > 1e-9 {
		t.Errorf("third CPU avg = %v, want 8.5", out[2].CPU)
	}
	if out[0].Time != points[3].Time {
		t.Errorf("bucket timestamp = %d, want last sample of chunk %d", out[0].Time, points[3].Time)
	}
	if out[2].Time != points[9].Time {
		t.Errorf("last timestamp = %d, want %d", out[2].Time, points[9].Time)
	}
	// Integer counters are rounded averages.
	if out[0].TCP != 2 { // avg(0,1,2,3) = 1.5 -> 2
		t.Errorf("first TCP avg = %d, want 2", out[0].TCP)
	}
}

func TestDownsampleHistoryKeepsSmallInput(t *testing.T) {
	points := synthHistory(5, 2, time.Unix(1_000_000, 0))
	out := downsampleHistory(points, 10)
	if len(out) != 5 {
		t.Fatalf("len = %d, want 5", len(out))
	}
	if out[0].Time != points[0].Time || out[4].Time != points[4].Time {
		t.Errorf("timestamps changed: %+v", out)
	}
}

func TestSelectHistoryWindow(t *testing.T) {
	now := time.Unix(1_000_000, 0)
	points := synthHistory(100, 2, now) // spans 198s
	all := selectHistoryWindow(points, now, 5*time.Minute, 150)
	if len(all) != 100 {
		t.Fatalf("5m len = %d, want 100", len(all))
	}
	last30 := selectHistoryWindow(points, now, 30*time.Second, 150)
	// Samples are 2s apart, so a 30s window holds 16 points (now-30 ... now).
	if len(last30) != 16 {
		t.Fatalf("30s len = %d, want 16", len(last30))
	}
	if last30[0].Time != now.Unix()-30 || last30[len(last30)-1].Time != now.Unix() {
		t.Errorf("window boundaries = %d..%d", last30[0].Time, last30[len(last30)-1].Time)
	}
	if got := selectHistoryWindow(points, now, time.Hour, 20); len(got) != 20 {
		t.Errorf("downsampled len = %d, want 20", len(got))
	}
	empty := selectHistoryWindow(points, now.Add(48*time.Hour), time.Minute, 10)
	if empty == nil || len(empty) != 0 {
		t.Errorf("expected empty non-nil slice, got %#v", empty)
	}
}

func TestHistoryResponseRanges(t *testing.T) {
	now := time.Now()
	s := &SystemSampler{}
	s.rawHistory = synthHistory(120, 2, now) // last 4 minutes
	// Minute history covering 8 hours.
	s.minuteHistory = make([]HistorySeriesPoint, 0, 480)
	for i := 479; i >= 0; i-- {
		s.minuteHistory = append(s.minuteHistory, HistorySeriesPoint{Time: now.Unix() - int64(i)*60, CPU: float64(i % 100)})
	}

	resp := s.historyResponse("5m")
	if resp.Range != "5m" || resp.RetentionSeconds != 604800 {
		t.Fatalf("unexpected meta: %+v", resp)
	}
	if len(resp.Points) == 0 || len(resp.Points) > 150 {
		t.Fatalf("5m points = %d", len(resp.Points))
	}
	if resp.Points[len(resp.Points)-1].Time != now.Unix() {
		t.Errorf("last point time = %d, want %d", resp.Points[len(resp.Points)-1].Time, now.Unix())
	}

	long := s.historyResponse("6h")
	if len(long.Points) == 0 || len(long.Points) > 180 {
		t.Fatalf("6h points = %d", len(long.Points))
	}
	if long.Points[0].Time < now.Unix()-int64((6*time.Hour).Seconds())-1 {
		t.Errorf("6h includes data older than window: %d", long.Points[0].Time)
	}

	fallback := s.historyResponse("30d")
	if fallback.Range != "1h" {
		t.Errorf("unknown range fallback = %q, want 1h", fallback.Range)
	}

	empty := (&SystemSampler{}).historyResponse("24h")
	if empty.Points == nil || len(empty.Points) != 0 {
		t.Errorf("empty sampler should return empty slice, got %#v", empty.Points)
	}
}

func TestHistoryBucketAvg(t *testing.T) {
	b := &historyBucket{start: 600}
	b.add(HistorySeriesPoint{CPU: 10, Mem: 20, TCP: 2, PanelMemory: 100, Rx: 1000})
	b.add(HistorySeriesPoint{CPU: 30, Mem: 40, TCP: 3, PanelMemory: 200, Rx: 2000})
	avg := b.avg()
	if avg.Time != 600 || math.Abs(avg.CPU-20) > 1e-9 || math.Abs(avg.Mem-30) > 1e-9 {
		t.Errorf("avg = %+v", avg)
	}
	if avg.TCP != 3 || avg.PanelMemory != 150 || math.Abs(avg.Rx-1500) > 1e-9 {
		t.Errorf("avg counters = %+v", avg)
	}
}

func TestSystemSamplerRecordsHistory(t *testing.T) {
	s := &SystemSampler{prevNet: make(map[string]interfaceCounters)}
	base := time.Unix(1_000_020, 0)
	s.sample(base)
	if len(s.rawHistory) == 0 {
		t.Fatal("sample() should record a raw history point")
	}
	last := s.rawHistory[len(s.rawHistory)-1]
	if last.Time != base.Unix() {
		t.Errorf("history timestamp = %d, want %d", last.Time, base.Unix())
	}
	if last.Mem <= 0 && last.Disk <= 0 {
		t.Errorf("expected real system samples in history: %+v", last)
	}
	// A second sample in the next minute flushes the first minute bucket.
	s.sample(base.Add(time.Minute))
	if len(s.minuteHistory) != 1 {
		t.Fatalf("minuteHistory len = %d, want 1 after minute rollover", len(s.minuteHistory))
	}
}

func TestHistoryPersistenceRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.json")
	now := time.Now()
	s := &SystemSampler{historyPath: path}
	s.minuteHistory = []HistorySeriesPoint{
		{Time: now.Unix() - 8*86400, CPU: 1},
		{Time: now.Unix() - 120, CPU: 20},
		{Time: now.Unix() - 60, CPU: 30},
	}
	s.rawHistory = []HistorySeriesPoint{
		{Time: now.Unix() - 2*3600, CPU: 2},
		{Time: now.Unix() - 4, CPU: 50},
		{Time: now.Unix() - 2, CPU: 60},
	}
	s.persistHistoryLocked()
	loaded, loadedRaw := loadPersistedHistoryFull(path, now)
	if len(loadedRaw) != 2 || loadedRaw[0].CPU != 50 || loadedRaw[1].CPU != 60 {
		t.Fatalf("loaded raw points = %+v, want 2 recent points", loadedRaw)
	}
	loaded = loadPersistedHistory(path, now)
	if len(loaded) != 2 {
		t.Fatalf("loaded points = %d, want 2 (8-day-old point filtered)", len(loaded))
	}
	if loaded[0].CPU != 20 || loaded[1].CPU != 30 {
		t.Fatalf("unexpected loaded points: %+v", loaded)
	}
	// After restart rawHistory is empty; longer ranges should fall back to persisted minute history.
	s2 := &SystemSampler{minuteHistory: loaded}
	resp := s2.historyResponse("6h")
	if len(resp.Points) != 2 {
		t.Fatalf("restarted sampler points = %d, want 2", len(resp.Points))
	}
}
