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

	vs, err := store.CreateVouchers(1, 1800, 0, 0, "PISO-")
	if err != nil || len(vs) != 1 {
		t.Fatalf("create voucher failed: %v", err)
	}
	u, _, err = mgr.RedeemVoucher(u.ID, vs[0].Code)
	if err != nil || u.RemainingSeconds != 1800 || !mockNet.IsAllowed("10.0.0.11", "02:aa:bb:cc:dd:02") {
		t.Fatalf("redeem failed: u=%+v err=%v", u, err)
	}
	// Second redeem must fail
	if _, _, err := mgr.RedeemVoucher(u.ID, vs[0].Code); err == nil {
		t.Fatalf("expected duplicate voucher redeem to fail")
	}
}
