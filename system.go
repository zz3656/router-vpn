package main

import (
	"bufio"
	"fmt"
	"net"
	"net/http"
	"os"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	systemSampleInterval = 2 * time.Second
	systemHistorySize    = 90
)

type InterfaceRate struct {
	RxBps float64 `json:"rx_bps"`
	TxBps float64 `json:"tx_bps"`
}

type SystemInterface struct {
	Name      string   `json:"name"`
	Role      string   `json:"role"`
	State     string   `json:"state"`
	Up        bool     `json:"up"`
	IPv4      []string `json:"ipv4"`
	MAC       string   `json:"mac,omitempty"`
	SpeedMbps int      `json:"speed_mbps,omitempty"`
	RxBps     float64  `json:"rx_bps"`
	TxBps     float64  `json:"tx_bps"`
	RxBytes   int64    `json:"rx_bytes"`
	TxBytes   int64    `json:"tx_bytes"`
}

type SystemHistoryPoint struct {
	Time           int64                    `json:"time"`
	CPUPercent     float64                  `json:"cpu_percent"`
	MemPercent     float64                  `json:"mem_percent"`
	SwapPercent    float64                  `json:"swap_percent"`
	DiskPercent    float64                  `json:"disk_percent"`
	TCPConnections int                      `json:"tcp_connections"`
	UDPConnections int                      `json:"udp_connections"`
	Interfaces     map[string]InterfaceRate `json:"interfaces"`
}

type SystemSnapshot struct {
	Time               int64                `json:"time"`
	Hostname           string               `json:"hostname"`
	UptimeSeconds      int64                `json:"uptime_seconds"`
	Load               []float64            `json:"load"`
	CPUCores           int                  `json:"cpu_cores"`
	CPUPercent         float64              `json:"cpu_percent"`
	MemTotal           int64                `json:"mem_total"`
	MemUsed            int64                `json:"mem_used"`
	MemPercent         float64              `json:"mem_percent"`
	SwapTotal          int64                `json:"swap_total"`
	SwapUsed           int64                `json:"swap_used"`
	SwapPercent        float64              `json:"swap_percent"`
	DiskTotal          int64                `json:"disk_total"`
	DiskUsed           int64                `json:"disk_used"`
	DiskPercent        float64              `json:"disk_percent"`
	TCPConnections     int                  `json:"tcp_connections"`
	UDPConnections     int                  `json:"udp_connections"`
	PanelUptimeSeconds int64                `json:"panel_uptime_seconds"`
	PanelMemoryBytes   uint64               `json:"panel_memory_bytes"`
	Goroutines         int                  `json:"goroutines"`
	IPv4               []string             `json:"ipv4"`
	IPv6               []string             `json:"ipv6"`
	Interfaces         []SystemInterface    `json:"interfaces"`
	History            []SystemHistoryPoint `json:"history"`
}

type interfaceCounters struct {
	RxBytes int64
	TxBytes int64
}

type cpuCounters struct {
	Total uint64
	Idle  uint64
}

type SystemSampler struct {
	mu             sync.Mutex
	current        SystemSnapshot
	history        []SystemHistoryPoint
	historyPath    string
	rawHistory     []HistorySeriesPoint
	minuteHistory  []HistorySeriesPoint
	lastRawPersist int64
	bucket         historyBucket
	prevAt         time.Time
	prevNet        map[string]interfaceCounters
	prevCPU        cpuCounters
	hadCPU         bool
	startedAt      time.Time
}

func newSystemSampler() *SystemSampler {
	return newSystemSamplerWithHistory("")
}

func newSystemSamplerWithHistory(path string) *SystemSampler {
	s := &SystemSampler{prevNet: make(map[string]interfaceCounters), startedAt: time.Now(), historyPath: path}
	if path != "" {
		s.minuteHistory, s.rawHistory = loadPersistedHistoryFull(path, time.Now())
	}
	s.sample(time.Now())
	return s
}

func (s *SystemSampler) run() {
	ticker := time.NewTicker(systemSampleInterval)
	defer ticker.Stop()
	for now := range ticker.C {
		s.sample(now)
	}
}

func (s *SystemSampler) snapshot() SystemSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.current
	out.Load = append([]float64(nil), s.current.Load...)
	out.IPv4 = append([]string{}, s.current.IPv4...)
	out.IPv6 = append([]string{}, s.current.IPv6...)
	out.Interfaces = make([]SystemInterface, len(s.current.Interfaces))
	for i, iface := range s.current.Interfaces {
		out.Interfaces[i] = iface
		out.Interfaces[i].IPv4 = make([]string, len(iface.IPv4))
		copy(out.Interfaces[i].IPv4, iface.IPv4)
	}
	out.History = make([]SystemHistoryPoint, len(s.history))
	for i, point := range s.history {
		out.History[i] = point
		out.History[i].Interfaces = make(map[string]InterfaceRate, len(point.Interfaces))
		for name, rate := range point.Interfaces {
			out.History[i].Interfaces[name] = rate
		}
	}
	return out
}

func (s *SystemSampler) sample(now time.Time) {
	counters, _ := readNetCounters()
	interfaces := collectSystemInterfaces(now, s, counters)
	cpu, total, idle := readCPUCounters()
	memTotal, memUsed, memPercent := readMemory()
	swapTotal, swapUsed, swapPercent := readSwap()
	diskTotal, diskUsed, diskPercent := readDiskUsage()
	tcpConnections, udpConnections := readSocketCounts()
	ipv4, ipv6 := hostAddresses()
	load := readLoadAverage()
	uptime := readUptime()
	hostname, _ := os.Hostname()
	var memStats runtime.MemStats
	runtime.ReadMemStats(&memStats)

	cpuPercent := 0.0
	if s.hadCPU && total > s.prevCPU.Total {
		delta := total - s.prevCPU.Total
		idleDelta := idle - s.prevCPU.Idle
		if idleDelta <= delta {
			cpuPercent = float64(delta-idleDelta) / float64(delta) * 100
		}
		if cpuPercent > 100 {
			cpuPercent = 100
		}
	}

	cpuPercent = float64(int(cpuPercent*10+0.5)) / 10
	panelUptime := int64(now.Sub(s.startedAt).Seconds())
	if panelUptime < 0 {
		panelUptime = 0
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	point := SystemHistoryPoint{
		Time:           now.Unix(),
		CPUPercent:     cpuPercent,
		MemPercent:     memPercent,
		SwapPercent:    swapPercent,
		DiskPercent:    diskPercent,
		TCPConnections: tcpConnections,
		UDPConnections: udpConnections,
		Interfaces:     make(map[string]InterfaceRate, len(interfaces)),
	}
	for _, iface := range interfaces {
		point.Interfaces[iface.Name] = InterfaceRate{RxBps: iface.RxBps, TxBps: iface.TxBps}
	}
	s.history = append(s.history, point)
	if len(s.history) > systemHistorySize {
		s.history = append([]SystemHistoryPoint(nil), s.history[len(s.history)-systemHistorySize:]...)
	}
	s.current = SystemSnapshot{
		Time:               now.Unix(),
		Hostname:           hostname,
		UptimeSeconds:      uptime,
		Load:               load,
		CPUCores:           runtime.NumCPU(),
		CPUPercent:         cpuPercent,
		MemTotal:           memTotal,
		MemUsed:            memUsed,
		MemPercent:         memPercent,
		SwapTotal:          swapTotal,
		SwapUsed:           swapUsed,
		SwapPercent:        swapPercent,
		DiskTotal:          diskTotal,
		DiskUsed:           diskUsed,
		DiskPercent:        diskPercent,
		TCPConnections:     tcpConnections,
		UDPConnections:     udpConnections,
		PanelUptimeSeconds: panelUptime,
		PanelMemoryBytes:   memStats.Sys,
		Goroutines:         runtime.NumGoroutine(),
		IPv4:               ipv4,
		IPv6:               ipv6,
		Interfaces:         interfaces,
	}
	historyPoint := HistorySeriesPoint{
		Time:        now.Unix(),
		CPU:         cpuPercent,
		Mem:         memPercent,
		Swap:        swapPercent,
		Disk:        diskPercent,
		TCP:         tcpConnections,
		UDP:         udpConnections,
		PanelMemory: int64(memStats.Sys),
	}
	for _, iface := range interfaces {
		historyPoint.Rx += iface.RxBps
		historyPoint.Tx += iface.TxBps
	}
	if len(load) >= 3 {
		historyPoint.Load1, historyPoint.Load5, historyPoint.Load15 = load[0], load[1], load[2]
	}
	s.addHistoryLocked(historyPoint, now)
	s.prevAt = now
	s.prevNet = counters
	s.prevCPU = cpu
	s.hadCPU = true
}

func (a *App) handleSystem(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	if a.system == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "系统统计尚未就绪"})
		return
	}
	writeJSON(w, http.StatusOK, a.system.snapshot())
}

func collectSystemInterfaces(now time.Time, sampler *SystemSampler, counters map[string]interfaceCounters) []SystemInterface {
	wan := defaultRouteInterface()
	netInterfaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	dt := 0.0
	if !sampler.prevAt.IsZero() {
		dt = now.Sub(sampler.prevAt).Seconds()
	}
	result := make([]SystemInterface, 0, len(netInterfaces))
	for _, iface := range netInterfaces {
		if !includeSystemInterface(iface, wan) {
			continue
		}
		state := readInterfaceState(iface)
		role := interfaceRole(iface.Name, wan)
		if role != "WAN" && state != "up" {
			continue
		}
		ipv4 := make([]string, 0, 2)
		addrs, _ := iface.Addrs()
		for _, addr := range addrs {
			ipNet, ok := addr.(*net.IPNet)
			if !ok {
				continue
			}
			if v4 := ipNet.IP.To4(); v4 != nil {
				ipv4 = append(ipv4, v4.String())
			}
		}
		sort.Strings(ipv4)
		speed := 0
		if role == "WAN" || role == "接口" {
			speed = readInterfaceSpeed(iface.Name)
		}
		item := SystemInterface{
			Name:      iface.Name,
			Role:      role,
			State:     state,
			Up:        state == "up",
			IPv4:      ipv4,
			SpeedMbps: speed,
		}
		if len(iface.HardwareAddr) > 0 {
			item.MAC = iface.HardwareAddr.String()
		}
		if current, ok := counters[iface.Name]; ok {
			item.RxBytes = current.RxBytes
			item.TxBytes = current.TxBytes
			if dt > 0 {
				if previous, ok := sampler.prevNet[iface.Name]; ok {
					item.RxBps = positiveRate(current.RxBytes-previous.RxBytes, dt)
					item.TxBps = positiveRate(current.TxBytes-previous.TxBytes, dt)
				}
			}
		}
		result = append(result, item)
	}
	sort.SliceStable(result, func(i, j int) bool {
		ri, rj := interfaceRoleRank(result[i].Role), interfaceRoleRank(result[j].Role)
		if ri != rj {
			return ri < rj
		}
		return result[i].Name < result[j].Name
	})
	return result
}

func includeSystemInterface(iface net.Interface, wan string) bool {
	name := iface.Name
	if name == "lo" {
		return false
	}
	if name == wan || strings.HasPrefix(name, "wg") || strings.HasPrefix(name, "tun") || strings.HasPrefix(name, "ppp") {
		return true
	}
	if strings.HasPrefix(name, "docker") || strings.HasPrefix(name, "veth") || strings.HasPrefix(name, "br-") || strings.HasPrefix(name, "virbr") {
		return false
	}
	return iface.Flags&net.FlagUp != 0
}

func interfaceRole(name, wan string) string {
	switch {
	case name == wan:
		return "WAN"
	case strings.HasPrefix(name, "wg"):
		return "WireGuard"
	case strings.HasPrefix(name, "tun"):
		return "OpenVPN"
	case strings.HasPrefix(name, "ppp"):
		return "L2TP"
	default:
		return "接口"
	}
}

func interfaceRoleRank(role string) int {
	switch role {
	case "WAN":
		return 0
	case "WireGuard":
		return 1
	case "OpenVPN":
		return 2
	case "L2TP":
		return 3
	default:
		return 4
	}
}

func positiveRate(delta int64, seconds float64) float64 {
	if delta <= 0 || seconds <= 0 {
		return 0
	}
	return float64(delta) / seconds
}

func readNetCounters() (map[string]interfaceCounters, error) {
	file, err := os.Open("/proc/net/dev")
	if err != nil {
		return nil, err
	}
	defer file.Close()
	result := make(map[string]interfaceCounters)
	scanner := bufio.NewScanner(file)
	line := 0
	for scanner.Scan() {
		line++
		if line <= 2 {
			continue
		}
		text := scanner.Text()
		colon := strings.IndexByte(text, ':')
		if colon < 0 {
			continue
		}
		fields := strings.Fields(text[colon+1:])
		if len(fields) < 9 {
			continue
		}
		rx, _ := strconv.ParseInt(fields[0], 10, 64)
		tx, _ := strconv.ParseInt(fields[8], 10, 64)
		result[strings.TrimSpace(text[:colon])] = interfaceCounters{RxBytes: rx, TxBytes: tx}
	}
	return result, scanner.Err()
}

func readCPUCounters() (cpuCounters, uint64, uint64) {
	file, err := os.Open("/proc/stat")
	if err != nil {
		return cpuCounters{}, 0, 0
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 9 || fields[0] != "cpu" {
			continue
		}
		var total, idle uint64
		for i, field := range fields[1:] {
			value, _ := strconv.ParseUint(field, 10, 64)
			total += value
			if i == 3 || i == 4 {
				idle += value
			}
		}
		return cpuCounters{Total: total, Idle: idle}, total, idle
	}
	return cpuCounters{}, 0, 0
}

func readMemory() (total, used int64, percent float64) {
	values := make(map[string]int64)
	file, err := os.Open("/proc/meminfo")
	if err == nil {
		defer file.Close()
		scanner := bufio.NewScanner(file)
		for scanner.Scan() {
			fields := strings.Fields(scanner.Text())
			if len(fields) < 2 {
				continue
			}
			value, _ := strconv.ParseInt(fields[1], 10, 64)
			values[strings.TrimSuffix(fields[0], ":")] = value * 1024
		}
	}
	total = values["MemTotal"]
	available := values["MemAvailable"]
	if available == 0 {
		available = values["MemFree"] + values["Buffers"] + values["Cached"]
	}
	if total > 0 {
		if available > total {
			available = total
		}
		used = total - available
		percent = float64(used) / float64(total) * 100
	}
	return
}

func readSwap() (total, used int64, percent float64) {
	file, err := os.Open("/proc/meminfo")
	if err != nil {
		return 0, 0, 0
	}
	defer file.Close()
	values := make(map[string]int64, 2)
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 2 {
			continue
		}
		key := strings.TrimSuffix(fields[0], ":")
		if key != "SwapTotal" && key != "SwapFree" {
			continue
		}
		value, _ := strconv.ParseInt(fields[1], 10, 64)
		values[key] = value * 1024
	}
	total = values["SwapTotal"]
	if total > 0 {
		free := values["SwapFree"]
		if free > total {
			free = total
		}
		used = total - free
		percent = float64(used) / float64(total) * 100
	}
	return
}

func readDiskUsage() (total, used int64, percent float64) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs("/", &stat); err != nil {
		return 0, 0, 0
	}
	total = int64(stat.Blocks) * int64(stat.Bsize)
	available := int64(stat.Bavail) * int64(stat.Bsize)
	if total > 0 {
		used = total - available
		if used < 0 {
			used = 0
		}
		percent = float64(used) / float64(total) * 100
	}
	return
}

func readSocketCounts() (tcp, udp int) {
	for _, path := range []string{"/proc/net/sockstat", "/proc/net/sockstat6"} {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(data), "\n") {
			fields := strings.Fields(line)
			if len(fields) < 3 || fields[1] != "inuse" {
				continue
			}
			value, _ := strconv.Atoi(fields[2])
			switch strings.TrimSuffix(fields[0], ":") {
			case "TCP", "TCP6":
				tcp += value
			case "UDP", "UDP6":
				udp += value
			}
		}
	}
	return
}

func hostAddresses() (ipv4, ipv6 []string) {
	ipv4 = make([]string, 0, 2)
	ipv6 = make([]string, 0, 2)
	wan := defaultRouteInterface()
	var interfaces []net.Interface
	if wan != "" {
		if iface, err := net.InterfaceByName(wan); err == nil {
			interfaces = append(interfaces, *iface)
		}
	}
	if len(interfaces) == 0 {
		if list, err := net.Interfaces(); err == nil {
			interfaces = list
		}
	}
	seen4 := make(map[string]bool)
	seen6 := make(map[string]bool)
	for _, iface := range interfaces {
		if iface.Flags&net.FlagLoopback != 0 || iface.Flags&net.FlagUp == 0 {
			continue
		}
		addrs, _ := iface.Addrs()
		for _, addr := range addrs {
			ipNet, ok := addr.(*net.IPNet)
			if !ok {
				continue
			}
			ip := ipNet.IP
			if v4 := ip.To4(); v4 != nil {
				if !v4.IsLoopback() && !v4.IsLinkLocalUnicast() && !seen4[v4.String()] {
					seen4[v4.String()] = true
					ipv4 = append(ipv4, v4.String())
				}
				continue
			}
			if ip.IsGlobalUnicast() && !ip.IsLinkLocalUnicast() && !seen6[ip.String()] {
				seen6[ip.String()] = true
				ipv6 = append(ipv6, ip.String())
			}
		}
	}
	sort.Strings(ipv4)
	sort.Strings(ipv6)
	return
}

func readLoadAverage() []float64 {
	data, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return []float64{0, 0, 0}
	}
	fields := strings.Fields(string(data))
	out := make([]float64, 3)
	for i := 0; i < 3 && i < len(fields); i++ {
		out[i], _ = strconv.ParseFloat(fields[i], 64)
	}
	return out
}

func readUptime() int64 {
	data, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return 0
	}
	fields := strings.Fields(string(data))
	if len(fields) == 0 {
		return 0
	}
	seconds, _ := strconv.ParseFloat(fields[0], 64)
	return int64(seconds)
}

func defaultRouteInterface() string {
	file, err := os.Open("/proc/net/route")
	if err != nil {
		return ""
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	scanner.Scan()
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) >= 2 && fields[1] == "00000000" {
			return fields[0]
		}
	}
	return ""
}

func readInterfaceState(iface net.Interface) string {
	data, err := os.ReadFile(fmt.Sprintf("/sys/class/net/%s/operstate", iface.Name))
	if err == nil {
		state := strings.TrimSpace(string(data))
		if state != "" {
			switch state {
			case "up":
				return "up"
			case "down":
				return "down"
			case "lowerlayerdown":
				return "down"
			default:
				if iface.Flags&net.FlagUp != 0 {
					return "up"
				}
				return state
			}
		}
	}
	if iface.Flags&net.FlagUp != 0 {
		return "up"
	}
	return "down"
}

func readInterfaceSpeed(name string) int {
	data, err := os.ReadFile(fmt.Sprintf("/sys/class/net/%s/speed", name))
	if err != nil {
		return 0
	}
	speed, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || speed <= 0 {
		return 0
	}
	return speed
}
