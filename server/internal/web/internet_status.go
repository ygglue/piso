package web

import (
	"context"
	"net"
	"net/http"
	"sync"
	"time"
)

// InternetStatus describes the server's WAN reachability as observed by
// periodic TCP probes to well-known public resolvers.
type InternetStatus struct {
	Online    bool      `json:"online"`
	Checking  bool      `json:"checking,omitempty"`
	LatencyMs int64     `json:"latency_ms,omitempty"`
	CheckedAt time.Time `json:"checked_at,omitempty"`
}

type internetProbeFunc func(ctx context.Context) (bool, time.Duration)

type internetMonitor struct {
	mu       sync.RWMutex
	status   InternetStatus
	interval time.Duration
	probe    internetProbeFunc
	onChange func(prev, next InternetStatus)
}

func (m *internetMonitor) SetOnChange(fn func(prev, next InternetStatus)) {
	m.mu.Lock()
	m.onChange = fn
	m.mu.Unlock()
}

func newInternetMonitor(probe internetProbeFunc) *internetMonitor {
	if probe == nil {
		probe = defaultInternetProbe
	}
	return &internetMonitor{
		status:   InternetStatus{Checking: true},
		interval: 15 * time.Second,
		probe:    probe,
	}
}

func defaultInternetProbe(ctx context.Context) (bool, time.Duration) {
	targets := []string{"1.1.1.1:53", "8.8.8.8:53"}
	probeCtx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer cancel()

	type probeRes struct {
		ok      bool
		latency time.Duration
	}
	ch := make(chan probeRes, len(targets))
	dialer := net.Dialer{Timeout: 2500 * time.Millisecond}

	for _, addr := range targets {
		go func(target string) {
			start := time.Now()
			conn, err := dialer.DialContext(probeCtx, "tcp", target)
			if err != nil {
				ch <- probeRes{}
				return
			}
			_ = conn.Close()
			ch <- probeRes{ok: true, latency: time.Since(start)}
		}(addr)
	}

	for i := 0; i < len(targets); i++ {
		select {
		case res := <-ch:
			if res.ok {
				return true, res.latency
			}
		case <-probeCtx.Done():
			return false, 0
		}
	}
	return false, 0
}

func (m *internetMonitor) Start() {
	go func() {
		m.CheckNow()
		ticker := time.NewTicker(m.interval)
		defer ticker.Stop()
		for range ticker.C {
			m.CheckNow()
		}
	}()
}

func (m *internetMonitor) CheckNow() InternetStatus {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	ok, latency := m.probe(ctx)
	next := InternetStatus{
		Online:    ok,
		Checking:  false,
		CheckedAt: time.Now(),
	}
	if ok {
		ms := latency.Milliseconds()
		if ms < 1 {
			ms = 1
		}
		next.LatencyMs = ms
	}

	m.mu.Lock()
	prev := m.status
	m.status = next
	cb := m.onChange
	m.mu.Unlock()
	if cb != nil && (prev.Checking != next.Checking || prev.Online != next.Online) {
		cb(prev, next)
	}
	return next
}

func (m *internetMonitor) Snapshot() InternetStatus {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.status
}

func (s *Server) internetStatus() InternetStatus {
	if s.netMon == nil {
		return InternetStatus{Checking: true}
	}
	return s.netMon.Snapshot()
}

func (s *Server) isInternetDown() bool {
	if s.netMon == nil {
		return false
	}
	st := s.netMon.Snapshot()
	return !st.Checking && !st.Online
}

func (s *Server) handlePortalInternet(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	writeJSON(w, http.StatusOK, s.internetStatus())
}
