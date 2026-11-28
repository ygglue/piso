//go:build !linux && !darwin

package web

func (c *sysStatsCollector) initPlatform() {}

func (c *sysStatsCollector) readDiskStats() (used, total uint64) { return 0, 0 }

func (c *sysStatsCollector) readPlatformStats(out *SystemStats) {
	out.CPUPercent = -1
	out.TempC = -1
}
