//go:build linux

package web

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func (c *sysStatsCollector) initPlatform() {
	if idle, total, ok := readLinuxCPUSample(); ok {
		c.mu.Lock()
		c.prevIdle = idle
		c.prevTotal = total
		c.hasPrevCPU = true
		c.mu.Unlock()
	}
}

func (c *sysStatsCollector) readPlatformStats(out *SystemStats) {
	out.CPUPercent = c.readLinuxCPUPercent()
	out.MemUsedBytes, out.MemTotalBytes = readLinuxMemInfo()
	out.Load1, out.Load5, out.Load15 = readLinuxLoadAvg()
	out.UptimeSec = readLinuxUptime()
	out.TempC = readLinuxTempC()
}

func readLinuxCPUSample() (idle, total uint64, ok bool) {
	b, err := os.ReadFile("/proc/stat")
	if err != nil {
		return 0, 0, false
	}
	for _, line := range strings.Split(string(b), "\n") {
		if !strings.HasPrefix(line, "cpu ") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 5 {
			return 0, 0, false
		}
		var vals [8]uint64
		n := len(fields) - 1
		if n > len(vals) {
			n = len(vals)
		}
		for i := 0; i < n; i++ {
			v, err := strconv.ParseUint(fields[i+1], 10, 64)
			if err != nil {
				return 0, 0, false
			}
			vals[i] = v
			total += v
		}
		idle = vals[3] + vals[4] // idle + iowait
		return idle, total, true
	}
	return 0, 0, false
}

func (c *sysStatsCollector) readLinuxCPUPercent() float64 {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.hasPrevCPU {
		idle1, total1, ok := readLinuxCPUSample()
		if !ok {
			return -1
		}
		time.Sleep(80 * time.Millisecond)
		idle2, total2, ok := readLinuxCPUSample()
		if !ok {
			return -1
		}
		c.prevIdle = idle2
		c.prevTotal = total2
		c.hasPrevCPU = true
		return cpuDeltaPct(idle1, total1, idle2, total2)
	}

	idle2, total2, ok := readLinuxCPUSample()
	if !ok {
		return -1
	}
	idle1, total1 := c.prevIdle, c.prevTotal
	c.prevIdle = idle2
	c.prevTotal = total2
	return cpuDeltaPct(idle1, total1, idle2, total2)
}

func cpuDeltaPct(idle1, total1, idle2, total2 uint64) float64 {
	if total2 <= total1 {
		return 0
	}
	totalDelta := total2 - total1
	var idleDelta uint64
	if idle2 > idle1 {
		idleDelta = idle2 - idle1
	}
	if idleDelta > totalDelta {
		idleDelta = totalDelta
	}
	busy := (float64(totalDelta-idleDelta) / float64(totalDelta)) * 100
	if busy < 0 {
		busy = 0
	}
	if busy > 100 {
		busy = 100
	}
	return round1(busy)
}

func readLinuxMemInfo() (used, total uint64) {
	b, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0, 0
	}
	var memTotal, memAvail, memFree, buffers, cached uint64
	var hasAvail bool
	for _, line := range strings.Split(string(b), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		kb, err := strconv.ParseUint(fields[1], 10, 64)
		if err != nil {
			continue
		}
		switch fields[0] {
		case "MemTotal:":
			memTotal = kb * 1024
		case "MemAvailable:":
			memAvail = kb * 1024
			hasAvail = true
		case "MemFree:":
			memFree = kb * 1024
		case "Buffers:":
			buffers = kb * 1024
		case "Cached:":
			cached = kb * 1024
		}
	}
	if memTotal == 0 {
		return 0, 0
	}
	if !hasAvail {
		memAvail = memFree + buffers + cached
	}
	if memAvail > memTotal {
		memAvail = memTotal
	}
	return memTotal - memAvail, memTotal
}

func readLinuxLoadAvg() (l1, l5, l15 float64) {
	b, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return 0, 0, 0
	}
	fields := strings.Fields(string(b))
	if len(fields) < 3 {
		return 0, 0, 0
	}
	l1, _ = strconv.ParseFloat(fields[0], 64)
	l5, _ = strconv.ParseFloat(fields[1], 64)
	l15, _ = strconv.ParseFloat(fields[2], 64)
	return l1, l5, l15
}

func readLinuxUptime() int64 {
	b, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return 0
	}
	fields := strings.Fields(string(b))
	if len(fields) == 0 {
		return 0
	}
	sec, err := strconv.ParseFloat(fields[0], 64)
	if err != nil || sec < 0 {
		return 0
	}
	return int64(sec)
}

func readLinuxTempC() float64 {
	matches, err := filepath.Glob("/sys/class/thermal/thermal_zone*/temp")
	if err != nil || len(matches) == 0 {
		return -1
	}
	preferredTokens := []string{"x86_pkg_temp", "coretemp", "k10temp", "cpu", "soc", "acpitz"}
	bestFallback := -1.0
	for _, tempPath := range matches {
		tb, err := os.ReadFile(tempPath)
		if err != nil {
			continue
		}
		milli, err := strconv.ParseInt(strings.TrimSpace(string(tb)), 10, 64)
		if err != nil || milli < 1000 || milli > 125000 {
			continue
		}
		c := round1(float64(milli) / 1000.0)
		typeBytes, err := os.ReadFile(filepath.Join(filepath.Dir(tempPath), "type"))
		if err == nil {
			ztype := strings.ToLower(strings.TrimSpace(string(typeBytes)))
			for _, tok := range preferredTokens {
				if strings.Contains(ztype, tok) {
					return c
				}
			}
		}
		if bestFallback < 0 {
			bestFallback = c
		}
	}
	return bestFallback
}
