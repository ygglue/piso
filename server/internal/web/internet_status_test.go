package web

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestInternetMonitorTransitionsAndHTTP(t *testing.T) {
	var up atomic.Bool
	up.Store(true)

	mon := newInternetMonitor(func(ctx context.Context) (bool, time.Duration) {
		if up.Load() {
			return true, 12 * time.Millisecond
		}
		return false, 0
	})

	init := mon.Snapshot()
	if !init.Checking || init.Online {
		t.Fatalf("expected initial Checking=true Online=false, got %+v", init)
	}

	mon.CheckNow()
	st := mon.Snapshot()
	if st.Checking || !st.Online || st.LatencyMs != 12 {
		t.Fatalf("expected Online=true LatencyMs=12, got %+v", st)
	}

	up.Store(false)
	mon.CheckNow()
	st = mon.Snapshot()
	if st.Checking || st.Online || st.LatencyMs != 0 {
		t.Fatalf("expected Online=false LatencyMs=0, got %+v", st)
	}

	srv := &Server{netMon: mon}
	req := httptest.NewRequest(http.MethodGet, "/api/portal/internet", nil)
	rec := httptest.NewRecorder()
	srv.handlePortalInternet(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET expected 200, got %d", rec.Code)
	}
	var got InternetStatus
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if got.Online || got.Checking {
		t.Fatalf("unexpected status JSON: %+v", got)
	}

	postReq := httptest.NewRequest(http.MethodPost, "/api/portal/internet", nil)
	postRec := httptest.NewRecorder()
	srv.handlePortalInternet(postRec, postReq)
	if postRec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST expected 405, got %d", postRec.Code)
	}
}

func TestInternetDownBlocksCoinVoucherResumeAndFiresCallback(t *testing.T) {
	var transitions int
	mon := newInternetMonitor(func(ctx context.Context) (bool, time.Duration) {
		return false, 0
	})
	mon.SetOnChange(func(prev, next InternetStatus) {
		transitions++
	})
	mon.CheckNow()
	if transitions != 1 {
		t.Fatalf("expected 1 onChange transition when probe reports down, got %d", transitions)
	}

	srv := &Server{netMon: mon}
	if !srv.isInternetDown() {
		t.Fatalf("expected isInternetDown=true")
	}

	checks := []struct {
		name    string
		handler http.HandlerFunc
		target  string
		body    string
	}{
		{"coin start", srv.handleCoinStart, "/api/portal/coin/start", `{}`},
		{"redeem voucher", srv.handleRedeemVoucher, "/api/portal/voucher", `{"code":"ABC"}`},
		{"resume", srv.handleResume, "/api/portal/resume", `{}`},
	}
	for _, tc := range checks {
		req := httptest.NewRequest(http.MethodPost, tc.target, bytes.NewBufferString(tc.body))
		rec := httptest.NewRecorder()
		tc.handler(rec, req)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s expected 503 when internet is down, got %d: %s", tc.name, rec.Code, rec.Body.String())
		}
	}
}
