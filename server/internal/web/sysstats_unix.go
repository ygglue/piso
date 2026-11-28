//go:build linux || darwin

package web

import "syscall"

func (c *sysStatsCollector) readDiskStats() (used, total uint64) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(c.diskPath, &st); err != nil {
		if err := syscall.Statfs("/", &st); err != nil {
			return 0, 0
		}
	}
	if st.Bsize <= 0 {
		return 0, 0
	}
	bsize := uint64(st.Bsize)
	total = uint64(st.Blocks) * bsize
	avail := uint64(st.Bavail) * bsize
	if avail > total {
		return 0, total
	}
	return total - avail, total
}
