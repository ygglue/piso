//go:build darwin

package web

import (
	"context"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"
)

func (c *sysStatsCollector) initPlatform() {}

func (c *sysStatsCollector) readPlatformStats(out *SystemStats) {
	out.CPUPercent = readDarwinCPUPercent()
	out.MemUsedBytes, out.MemTotalBytes = readDarwinMemInfo()
	out.Load1, out.Load5, out.Load15 = readDarwinLoadAvg()
	out.UptimeSec = readDarwinUptime()
	out.TempC = -1
}

func runShortCmd(name string, args ...string) (string, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).Output()
	if err != nil {
		return "", false
	}
	return string(out), true
}

func readDarwinCPUPercent() float64 {
	raw, ok := runShortCmd("ps", "-A", "-o", "%cpu")
	if !ok {
		return -1
	}
	cores := float64(runtime.NumCPU())
	if cores <= 0 {
		cores = 1
	}
	var sum float64
	for _, line := range strings.Split(raw, "\n") {
		f := strings.TrimSpace(line)
		if f == "" || strings.HasPrefix(f, "%") {
			continue
		}
		v, err := strconv.ParseFloat(f, 64)
		if err == nil && v >= 0 {
			sum += v
		}
	}
	pctVal := sum / cores
	if pctVal < 0 {
		pctVal = 0
	}
	if pctVal > 100 {
		pctVal = 100
	}
	return round1(pctVal)
}

func readDarwinMemInfo() (used, total uint64) {
	if rawTotal, ok := runShortCmd("sysctl", "-n", "hw.memsize"); ok {
		total, _ = strconv.ParseUint(strings.TrimSpace(rawTotal), 10, 64)
	}
	rawVM, ok := runShortCmd("vm_stat")
	if !ok {
		return 0, total
	}
	var pageSize uint64 = 4096
	var active, wired, compressor uint64
	for _, line := range strings.Split(rawVM, "\n") {
		if strings.Contains(line, "page size of") {
			parts := strings.Fields(line)
			for i, p := range parts {
				if p == "of" && i+1 < len(parts) {
					if ps, err := strconv.ParseUint(parts[i+1], 10, 64); err == nil && ps > 0 {
						pageSize = ps
					}
					break
				}
			}
			continue
		}
		colon := strings.IndexByte(line, ':')
		if colon < 0 {
			continue
		}
		key := strings.TrimSpace(line[:colon])
		valStr := strings.TrimSuffix(strings.TrimSpace(line[colon+1:]), ".")
		val, err := strconv.ParseUint(valStr, 10, 64)
		if err != nil {
			continue
		}
		switch key {
		case "Pages active":
			active = val
		case "Pages wired down":
			wired = val
		case "Pages occupied by compressor":
			compressor = val
		}
	}
	used = (active + wired + compressor) * pageSize
	if total > 0 && used > total {
		used = total
	}
	return used, total
}

func readDarwinLoadAvg() (l1, l5, l15 float64) {
	raw, ok := runShortCmd("sysctl", "-n", "vm.loadavg")
	if !ok {
		return 0, 0, 0
	}
	cleaned := strings.Trim(strings.TrimSpace(raw), "{}")
	fields := strings.Fields(cleaned)
	if len(fields) < 3 {
		return 0, 0, 0
	}
	l1, _ = strconv.ParseFloat(fields[0], 64)
	l5, _ = strconv.ParseFloat(fields[1], 64)
	l15, _ = strconv.ParseFloat(fields[2], 64)
	return l1, l5, l15
}

func readDarwinUptime() int64 {
	raw, ok := runShortCmd("sysctl", "-n", "kern.boottime")
	if !ok {
		return 0
	}
	idx := strings.Index(raw, "sec = ")
	if idx < 0 {
		return 0
	}
	rest := raw[idx+len("sec = "):]
	comma := strings.IndexAny(rest, ",} ")
	if comma > 0 {
		rest = rest[:comma]
	}
	bootSec, err := strconv.ParseInt(strings.TrimSpace(rest), 10, 64)
	if err != nil || bootSec <= 0 {
		return 0
	}
	up := time.Now().Unix() - bootSec
	if up < 0 {
		return 0
	}
	return up
}
