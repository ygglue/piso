package subvendo

import (
	"testing"

	"piso/server/internal/config"
	"piso/server/internal/db"
	"piso/server/internal/network"
	"piso/server/internal/session"
)

func TestSubvendoLockAndCoinCredit(t *testing.T) {
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	mockNet := network.NewMockController()
	cfg := config.DefaultConfig(true)
	sess := session.NewManager(store, mockNet, cfg)
	hub := NewHub(store, sess, mockNet, cfg)

	u1 := &db.User{DisplayName: "User1", DeviceToken: "t1"}
	u2 := &db.User{DisplayName: "User2", DeviceToken: "t2"}
	_ = store.CreateUser(u1)
	_ = store.CreateUser(u2)
	_ = store.UpsertBinding(u1.ID, "02:00:00:00:00:01", "10.0.0.2", "", true, true)

	// Start session in dev-allowed mode
	if _, err := hub.StartCoinSession("vendo-1", u1.ID, true); err != nil {
		t.Fatalf("start lock failed: %v", err)
	}

	// User 2 must be blocked while User 1 holds the lock
	if _, err := hub.StartCoinSession("vendo-1", u2.ID, true); err == nil {
		t.Fatalf("expected busy error for second user")
	}

	ev, err := hub.HandleCoinPulses("vendo-1", 5)
	if err != nil || ev.Pesos != 5 || ev.AddedSeconds != 3600 {
		t.Fatalf("unexpected coin event: %+v err=%v", ev, err)
	}

	hub.StopCoinSession("vendo-1", u1.ID)

	// Now User 2 can acquire lock
	if _, err := hub.StartCoinSession("vendo-1", u2.ID, true); err != nil {
		t.Fatalf("user2 should acquire lock after stop: %v", err)
	}
}
