package main

import (
	"encoding/json"
	"log"
	"net/http"
	"os"
	"time"
)

// HistorySeriesPoint is one sampled (or averaged) point of host history used
// by /api/system/history. Times are unix seconds.
type HistorySeriesPoint struct {
	Time        int64   `json:"t"`
	CPU         float64 `json:"cpu"`
	Mem         float64 `json:"mem"`
	Swap        float64 `json:"swap"`
	Disk        float64 `json:"disk"`
	TCP         int     `json:"tcp"`
	UDP         int     `json:"udp"`
	Rx          float64 `json:"rx"`
	Tx          float64 `json:"tx"`
	Load1       float64 `json:"load1"`
	Load5       float64 `json:"load5"`
	Load15      float64 `json:"load15"`
	PanelMemory int64   `json:"panel_memory"`
}

type historyRangeSpec struct {
	Window    time.Duration
	MaxPoints int
	UseMinute bool
}

var historyRanges = map[string]historyRangeSpec{
	"5m":  {Window: 5 * time.Minute, MaxPoints: 150},
	"30m": {Window: 30 * time.Minute, MaxPoints: 180},
	"1h":  {Window: time.Hour, MaxPoints: 180},
	"6h":  {Window: 6 * time.Hour, MaxPoints: 180, UseMinute: true},
	"24h": {Window: 24 * time.Hour, MaxPoints: 240, UseMinute: true},
	"7d":  {Window: 7 * 24 * time.Hour, MaxPoints: 240, UseMinute: true},
}

const (
	systemRawHistorySize    = 1800  // 1 hour at the 2 second sampling interval
	systemMinuteHistorySize = 10080 // 7 days of 1 minute averages
	historyRetentionSeconds = 7 * 24 * 60 * 60
)

type historyResponse struct {
	Range             string               `json:"range"`
	ResolutionSeconds int                  `json:"resolution_seconds"`
	RetentionSeconds  int                  `json:"retention_seconds"`
	Points            []HistorySeriesPoint `json:"points"`
}

// historyBucket accumulates raw samples for one wall-clock minute.
type historyBucket struct {
	start int64
	count int
	sum   HistorySeriesPoint
}

func (b *historyBucket) add(p HistorySeriesPoint) {
	b.count++
	b.sum.CPU += p.CPU
	b.sum.Mem += p.Mem
	b.sum.Swap += p.Swap
	b.sum.Disk += p.Disk
	b.sum.TCP += p.TCP
	b.sum.UDP += p.UDP
	b.sum.Rx += p.Rx
	b.sum.Tx += p.Tx
	b.sum.Load1 += p.Load1
	b.sum.Load5 += p.Load5
	b.sum.Load15 += p.Load15
	b.sum.PanelMemory += p.PanelMemory
}

func (b *historyBucket) avg() HistorySeriesPoint {
	n := float64(b.count)
	return HistorySeriesPoint{
		Time:        b.start,
		CPU:         b.sum.CPU / n,
		Mem:         b.sum.Mem / n,
		Swap:        b.sum.Swap / n,
		Disk:        b.sum.Disk / n,
		TCP:         int(float64(b.sum.TCP)/n + 0.5),
		UDP:         int(float64(b.sum.UDP)/n + 0.5),
		Rx:          b.sum.Rx / n,
		Tx:          b.sum.Tx / n,
		Load1:       b.sum.Load1 / n,
		Load5:       b.sum.Load5 / n,
		Load15:      b.sum.Load15 / n,
		PanelMemory: int64(float64(b.sum.PanelMemory)/n + 0.5),
	}
}

// downsampleHistory averages consecutive points down to at most maxPoints.
// Each output point carries the timestamp of the newest sample it covers.
func downsampleHistory(points []HistorySeriesPoint, maxPoints int) []HistorySeriesPoint {
	if maxPoints <= 0 || len(points) <= maxPoints {
		return append([]HistorySeriesPoint(nil), points...)
	}
	step := (len(points) + maxPoints - 1) / maxPoints
	out := make([]HistorySeriesPoint, 0, maxPoints)
	for start := 0; start < len(points); start += step {
		end := start + step
		if end > len(points) {
			end = len(points)
		}
		chunk := points[start:end]
		var sum HistorySeriesPoint
		for _, p := range chunk {
			sum.CPU += p.CPU
			sum.Mem += p.Mem
			sum.Swap += p.Swap
			sum.Disk += p.Disk
			sum.TCP += p.TCP
			sum.UDP += p.UDP
			sum.Rx += p.Rx
			sum.Tx += p.Tx
			sum.Load1 += p.Load1
			sum.Load5 += p.Load5
			sum.Load15 += p.Load15
			sum.PanelMemory += p.PanelMemory
		}
		n := float64(len(chunk))
		out = append(out, HistorySeriesPoint{
			Time:        chunk[len(chunk)-1].Time,
			CPU:         sum.CPU / n,
			Mem:         sum.Mem / n,
			Swap:        sum.Swap / n,
			Disk:        sum.Disk / n,
			TCP:         int(float64(sum.TCP)/n + 0.5),
			UDP:         int(float64(sum.UDP)/n + 0.5),
			Rx:          sum.Rx / n,
			Tx:          sum.Tx / n,
			Load1:       sum.Load1 / n,
			Load5:       sum.Load5 / n,
			Load15:      sum.Load15 / n,
			PanelMemory: int64(float64(sum.PanelMemory)/n + 0.5),
		})
	}
	return out
}

// selectHistoryWindow picks points inside [now-window, now] from source and
// downsamples them. Pure, so it can be unit tested with synthetic series.
func selectHistoryWindow(source []HistorySeriesPoint, now time.Time, window time.Duration, maxPoints int) []HistorySeriesPoint {
	cutoff := now.Add(-window).Unix()
	start := 0
	for start < len(source) && source[start].Time < cutoff {
		start++
	}
	selected := source[start:]
	if len(selected) == 0 {
		return []HistorySeriesPoint{}
	}
	return downsampleHistory(selected, maxPoints)
}

type persistedHistory struct {
	Version   int                  `json:"version"`
	SavedAt   int64                `json:"saved_at"`
	Points    []HistorySeriesPoint `json:"points"`
	RawPoints []HistorySeriesPoint `json:"raw_points,omitempty"`
}

func loadPersistedHistoryFull(path string, now time.Time) ([]HistorySeriesPoint, []HistorySeriesPoint) {
	data, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			log.Printf("history load warning: %v", err)
		}
		return nil, nil
	}
	var file persistedHistory
	if err := json.Unmarshal(data, &file); err != nil {
		log.Printf("history parse warning: %v", err)
		return nil, nil
	}
	cutoff := now.Unix() - historyRetentionSeconds
	points := make([]HistorySeriesPoint, 0, len(file.Points))
	for _, p := range file.Points {
		if p.Time >= cutoff {
			points = append(points, p)
		}
	}
	if len(points) > systemMinuteHistorySize {
		points = points[len(points)-systemMinuteHistorySize:]
	}
	rawCutoff := now.Unix() - int64(systemRawHistorySize)*2
	raw := make([]HistorySeriesPoint, 0, len(file.RawPoints))
	for _, p := range file.RawPoints {
		if p.Time >= rawCutoff {
			raw = append(raw, p)
		}
	}
	if len(raw) > systemRawHistorySize {
		raw = raw[len(raw)-systemRawHistorySize:]
	}
	return points, raw
}

func loadPersistedHistory(path string, now time.Time) []HistorySeriesPoint {
	points, _ := loadPersistedHistoryFull(path, now)
	return points
}

func (s *SystemSampler) flushHistory() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.bucket.count > 0 {
		s.minuteHistory = append(s.minuteHistory, s.bucket.avg())
		if len(s.minuteHistory) > systemMinuteHistorySize {
			s.minuteHistory = append([]HistorySeriesPoint(nil), s.minuteHistory[len(s.minuteHistory)-systemMinuteHistorySize:]...)
		}
		s.bucket = historyBucket{}
	}
	s.persistHistoryLocked()
}

func (s *SystemSampler) persistHistoryLocked() {
	if s.historyPath == "" {
		return
	}
	file := persistedHistory{Version: 1, SavedAt: time.Now().Unix(), Points: s.minuteHistory, RawPoints: s.rawHistory}
	data, err := json.Marshal(file)
	if err != nil {
		log.Printf("history encode warning: %v", err)
		return
	}
	tmp := s.historyPath + ".tmp"
	if err := os.WriteFile(tmp, data, 0600); err != nil {
		log.Printf("history write warning: %v", err)
		return
	}
	if err := os.Rename(tmp, s.historyPath); err != nil {
		log.Printf("history rename warning: %v", err)
	}
}

func (s *SystemSampler) addHistoryLocked(p HistorySeriesPoint, now time.Time) {
	s.rawHistory = append(s.rawHistory, p)
	if len(s.rawHistory) > systemRawHistorySize {
		s.rawHistory = append([]HistorySeriesPoint(nil), s.rawHistory[len(s.rawHistory)-systemRawHistorySize:]...)
	}
	if s.historyPath != "" && now.Unix()-s.lastRawPersist >= 30 {
		s.lastRawPersist = now.Unix()
		s.persistHistoryLocked()
	}
	minute := now.Unix() / 60 * 60
	if s.bucket.count == 0 {
		s.bucket.start = minute
	} else if s.bucket.start != minute {
		s.minuteHistory = append(s.minuteHistory, s.bucket.avg())
		if len(s.minuteHistory) > systemMinuteHistorySize {
			s.minuteHistory = append([]HistorySeriesPoint(nil), s.minuteHistory[len(s.minuteHistory)-systemMinuteHistorySize:]...)
		}
		s.persistHistoryLocked()
		s.lastRawPersist = now.Unix()
		s.bucket = historyBucket{start: minute}
	}
	s.bucket.add(p)
}

func (s *SystemSampler) historyResponse(rangeKey string) historyResponse {
	spec, ok := historyRanges[rangeKey]
	if !ok {
		rangeKey = "1h"
		spec = historyRanges[rangeKey]
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	source := s.rawHistory
	if (spec.UseMinute || len(s.rawHistory) == 0) && len(s.minuteHistory) > 0 {
		source = s.minuteHistory
	}
	now := time.Now()
	if len(s.rawHistory) > 0 {
		now = time.Unix(s.rawHistory[len(s.rawHistory)-1].Time, 0)
	}
	points := selectHistoryWindow(source, now, spec.Window, spec.MaxPoints)
	resolution := int(spec.Window.Seconds())
	if len(points) > 1 {
		resolution = int(points[len(points)-1].Time-points[0].Time) / (len(points) - 1)
	}
	return historyResponse{
		Range:             rangeKey,
		ResolutionSeconds: resolution,
		RetentionSeconds:  historyRetentionSeconds,
		Points:            points,
	}
}

func (a *App) handleSystemHistory(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	if a.system == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "系统统计尚未就绪"})
		return
	}
	writeJSON(w, http.StatusOK, a.system.historyResponse(r.URL.Query().Get("range")))
}
