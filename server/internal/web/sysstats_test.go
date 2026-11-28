package web

import (
	"testing"
	"time"
)

func TestSysStatsCollectorCollect(t *testing.T) {
	c := newSysStatsCollector(".")
	st := c.Collect(time.Now().Add(-5 * time.Second))

	if st.Hostname == "" {
		t.Fatalf("expected non-empty hostname")
	}
	if st.CPUCores < 1 {
		t.Fatalf("expected CPUCores >= 1, got %d", st.CPUCores)
	}
	if st.MemTotalBytes == 0 {
		t.Fatalf("expected MemTotalBytes > 0")
	}
	if st.DiskTotalBytes == 0 {
		t.Fatalf("expected DiskTotalBytes > 0")
	}
	if st.AppUptimeSec < 5 {
		t.Fatalf("expected AppUptimeSec >= 5, got %d", st.AppUptimeSec)
	}
	if st.GoRoutines < 1 {
		t.Fatalf("expected GoRoutines >= 1, got %d", st.GoRoutines)
	}
	if st.MemPercent < 0 || st.MemPercent > 100 {
		t.Fatalf("expected MemPercent in [0, 100], got %v", st.MemPercent)
	}
	if st.DiskPercent < 0 || st.DiskPercent > 100 {
		t.Fatalf("expected DiskPercent in [0, 100], got %v", st.DiskPercent)
	}
	if len(st.History) < 1 {
		t.Fatalf("expected History len >= 1, got %d", len(st.History))
	}
	if st.History[0].TS <= 0 {
		t.Fatalf("expected History[0].TS > 0, got %d", st.History[0].TS)
	}
}
