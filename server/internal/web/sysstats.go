package web

import (
	"math"
	"os"
	"runtime"
	"sync"
	"time"
)

// SysHistoryPoint records a single rolling time-series sample for Admin Overview charts.
type SysHistoryPoint struct {
	TS    int64   `json:"ts"`
	CPU   float64 `json:"cpu"`
	Mem   float64 `json:"mem"`
	Load1 float64 `json:"load_1"`
}

// SystemStats captures host and pisod process health metrics for the Admin Overview.
type SystemStats struct {
	Hostname       string            `json:"hostname"`
	OS             string            `json:"os"`
	Arch           string            `json:"arch"`
	CPUCores       int               `json:"cpu_cores"`
	CPUPercent     float64           `json:"cpu_percent"`
	Load1          float64           `json:"load_1"`
	Load5          float64           `json:"load_5"`
	Load15         float64           `json:"load_15"`
	MemUsedBytes   uint64            `json:"mem_used_bytes"`
	MemTotalBytes  uint64            `json:"mem_total_bytes"`
	MemPercent     float64           `json:"mem_percent"`
	DiskUsedBytes  uint64            `json:"disk_used_bytes"`
	DiskTotalBytes uint64            `json:"disk_total_bytes"`
	DiskPercent    float64           `json:"disk_percent"`
	TempC          float64           `json:"temp_c"`
	UptimeSec      int64             `json:"uptime_sec"`
	AppUptimeSec   int64             `json:"app_uptime_sec"`
	GoRoutines     int               `json:"goroutines"`
	AppMemBytes    uint64            `json:"app_mem_bytes"`
	History        []SysHistoryPoint `json:"history"`
}

const maxSysHistoryPoints = 36 // 3 minutes at 5s intervals

type sysStatsCollector struct {
	diskPath   string
	mu         sync.Mutex
	hasPrevCPU bool
	prevIdle   uint64
	prevTotal  uint64

	histMu     sync.Mutex
	history    []SysHistoryPoint
	lastSample time.Time
	lastStats  SystemStats
}

func newSysStatsCollector(diskPath string) *sysStatsCollector {
	if diskPath == "" {
		diskPath = "/"
	}
	c := &sysStatsCollector{diskPath: diskPath}
	c.initPlatform()
	return c
}

// Start seeds the rolling metric history immediately and samples every 5 seconds.
func (c *sysStatsCollector) Start(startedAt time.Time) {
	go func() {
		c.Collect(startedAt)
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for range ticker.C {
			c.Collect(startedAt)
		}
	}()
}

// Collect returns a point-in-time snapshot of host CPU, memory, disk, uptime, and service health.
func (c *sysStatsCollector) Collect(startedAt time.Time) SystemStats {
	host, _ := os.Hostname()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)

	appUp := int64(time.Since(startedAt).Seconds())
	if appUp < 0 {
		appUp = 0
	}

	out := SystemStats{
		Hostname:     host,
		OS:           runtime.GOOS,
		Arch:         runtime.GOARCH,
		CPUCores:     runtime.NumCPU(),
		CPUPercent:   -1,
		TempC:        -1,
		AppUptimeSec: appUp,
		GoRoutines:   runtime.NumGoroutine(),
		AppMemBytes:  ms.Alloc,
	}

	diskUsed, diskTotal := c.readDiskStats()
	out.DiskUsedBytes = diskUsed
	out.DiskTotalBytes = diskTotal
	out.DiskPercent = pct(diskUsed, diskTotal)

	c.readPlatformStats(&out)
	out.MemPercent = pct(out.MemUsedBytes, out.MemTotalBytes)

	now := time.Now()
	c.histMu.Lock()
	if len(c.history) == 0 || now.Sub(c.lastSample) >= 2*time.Second {
		pt := SysHistoryPoint{
			TS:    now.Unix(),
			CPU:   out.CPUPercent,
			Mem:   out.MemPercent,
			Load1: out.Load1,
		}
		c.history = append(c.history, pt)
		if len(c.history) > maxSysHistoryPoints {
			c.history = append([]SysHistoryPoint(nil), c.history[len(c.history)-maxSysHistoryPoints:]...)
		}
		c.lastSample = now
	}
	out.History = make([]SysHistoryPoint, len(c.history))
	copy(out.History, c.history)
	c.lastStats = out
	c.histMu.Unlock()

	return out
}

func pct(used, total uint64) float64 {
	if total == 0 {
		return 0
	}
	v := (float64(used) / float64(total)) * 100
	if v < 0 {
		v = 0
	}
	if v > 100 {
		v = 100
	}
	return round1(v)
}

func round1(v float64) float64 {
	return math.Round(v*10) / 10
}
