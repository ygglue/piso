package session

import (
	"testing"

	"piso/server/internal/config"
	"piso/server/internal/db"
	"piso/server/internal/network"
)

func setupSessionTest(t *testing.T) (*db.Store, *network.MockController, *Manager) {
	t.Helper()
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	mockNet := network.NewMockController()
	cfg := config.DefaultConfig(true)
	return store, mockNet, NewManager(store, mockNet, cfg)
}

func TestSessionLifecycle(t *testing.T) {
	store, mockNet, mgr := setupSessionTest(t)

	u := &db.User{DisplayName: "Tester", DeviceToken: "tok1"}
	if err := store.CreateUser(u); err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertBinding(u.ID, "02:aa:bb:cc:dd:01", "10.0.0.10", "Tester", true, true); err != nil {
		t.Fatal(err)
	}

	// Credit 5 pesos -> 1 hour (3600s) and active
	u, added, err := mgr.CreditCoins(u.ID, nil, 5)
	if err != nil || added != 3600 || u.Status != "active" || u.RemainingSeconds != 3600 {
		t.Fatalf("unexpected credit result: u=%+v added=%d err=%v", u, added, err)
	}
	if !mockNet.IsAllowed("10.0.0.10", "02:aa:bb:cc:dd:01") {
		t.Fatalf("expected client allowed in nftables")
	}

	// Pause -> revokes nftables, keeps time
	u, err = mgr.Pause(u.ID)
	if err != nil || u.Status != "paused" || u.RemainingSeconds != 3600 {
		t.Fatalf("unexpected pause result: %+v err=%v", u, err)
	}
	if mockNet.IsAllowed("10.0.0.10", "02:aa:bb:cc:dd:01") {
		t.Fatalf("expected client revoked while paused")
	}

	// Tick while paused should NOT decrement
	mgr.TickOnce()
	u, _ = store.GetUserByID(u.ID)
	if u.RemainingSeconds != 3600 {
		t.Fatalf("paused user time should not decrement, got %d", u.RemainingSeconds)
	}

	// Resume -> allows nftables and ticks down
	u, err = mgr.Resume(u.ID)
	if err != nil || u.Status != "active" {
		t.Fatalf("unexpected resume: %+v err=%v", u, err)
	}
	mgr.TickOnce()
	u, _ = store.GetUserByID(u.ID)
	if u.RemainingSeconds != 3599 {
		t.Fatalf("expected 3599s after 1 tick, got %d", u.RemainingSeconds)
	}

	// Expire when remaining reaches 0
	_ = store.SetUserStatusAndTime(u.ID, "active", 1)
	mgr.TickOnce()
	u, _ = store.GetUserByID(u.ID)
	if u.Status != "idle" || u.RemainingSeconds != 0 {
		t.Fatalf("expected expired user idle/0, got %+v", u)
	}
	if mockNet.IsAllowed("10.0.0.10", "02:aa:bb:cc:dd:01") {
		t.Fatalf("expected expired user revoked")
	}
}

func TestVoucherRedemption(t *testing.T) {
	store, mockNet, mgr := setupSessionTest(t)
	u := &db.User{DisplayName: "VoucherUser", DeviceToken: "tok2"}
	_ = store.CreateUser(u)
	_ = store.UpsertBinding(u.ID, "02:aa:bb:cc:dd:02", "10.0.0.11", "", true, true)

	vs, err := store.CreateVouchersWithOptions(1, 1800, 10, 0, 0, "PISO-", nil)
	if err != nil || len(vs) != 1 {
		t.Fatalf("create voucher failed: %v", err)
	}
	u, _, err = mgr.RedeemVoucher(u.ID, vs[0].Code)
	if err != nil || u.RemainingSeconds != 1800 || u.TotalSpentPHP != 10 || !mockNet.IsAllowed("10.0.0.11", "02:aa:bb:cc:dd:02") {
		t.Fatalf("redeem failed: u=%+v err=%v", u, err)
	}
	logs, err := store.ListUserLogs(db.UserLogFilter{UserID: u.ID})
	if err != nil || len(logs) == 0 || logs[0].EventType != "voucher_redeem" {
		t.Fatalf("expected voucher_redeem user log, got %+v err=%v", logs, err)
	}
	// Second redeem must fail
	if _, _, err := mgr.RedeemVoucher(u.ID, vs[0].Code); err == nil {
		t.Fatalf("expected duplicate voucher redeem to fail")
	}
}

func TestOutageAutoPauseAndResume(t *testing.T) {
	store, mockNet, mgr := setupSessionTest(t)

	// User 1: active user with remaining time (should auto-pause and auto-resume)
	u1 := &db.User{DisplayName: "ActiveOutageUser", DeviceToken: "tok_out_1"}
	_ = store.CreateUser(u1)
	_ = store.UpsertBinding(u1.ID, "02:aa:bb:cc:dd:11", "10.0.0.21", "", true, true)
	_, _, err := mgr.CreditCoins(u1.ID, nil, 5)
	if err != nil {
		t.Fatalf("credit u1: %v", err)
	}

	// User 2: manually paused user (must NOT auto-resume on next visit)
	u2 := &db.User{DisplayName: "ManualPausedUser", DeviceToken: "tok_out_2"}
	_ = store.CreateUser(u2)
	_ = store.UpsertBinding(u2.ID, "02:aa:bb:cc:dd:12", "10.0.0.22", "", true, true)
	_, _, _ = mgr.CreditCoins(u2.ID, nil, 5)
	if _, err := mgr.Pause(u2.ID); err != nil {
		t.Fatalf("pause u2: %v", err)
	}

	if count := mgr.PauseAllActiveForOutage(); count != 1 {
		t.Fatalf("expected 1 active user paused for outage, got %d", count)
	}

	got1, _ := store.GetUserByID(u1.ID)
	if got1.Status != "paused" || !got1.AutoPausedOutage {
		t.Fatalf("expected u1 paused with AutoPausedOutage=true, got status=%s auto=%v", got1.Status, got1.AutoPausedOutage)
	}
	if mockNet.IsAllowed("10.0.0.21", "02:aa:bb:cc:dd:11") {
		t.Fatalf("expected u1 firewall access revoked during outage pause")
	}

	// Next visit with internet back resumes u1 automatically
	resumed1, did1, err := mgr.ResumeFromOutage(u1.ID)
	if err != nil || !did1 || resumed1.Status != "active" || resumed1.AutoPausedOutage {
		t.Fatalf("expected u1 resumed cleanly, did=%v u=%+v err=%v", did1, resumed1, err)
	}
	if !mockNet.IsAllowed("10.0.0.21", "02:aa:bb:cc:dd:11") {
		t.Fatalf("expected u1 firewall access restored after outage resume")
	}

	// Manually paused user must stay paused on ResumeFromOutage
	resumed2, did2, err := mgr.ResumeFromOutage(u2.ID)
	if err != nil || did2 || resumed2.Status != "paused" {
		t.Fatalf("expected manual paused u2 to stay paused, did=%v status=%s err=%v", did2, resumed2.Status, err)
	}
}
