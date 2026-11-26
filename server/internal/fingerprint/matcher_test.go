package fingerprint

import (
	"context"
	"testing"

	"piso/server/internal/config"
	"piso/server/internal/db"
	"piso/server/internal/network"
)

func setupMatcherTest(t *testing.T) (*db.Store, *network.MockController, *Matcher) {
	t.Helper()
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	mockNet := network.NewMockController()
	cfg := config.DefaultConfig(true)
	return store, mockNet, NewMatcher(store, mockNet, cfg)
}

func TestIdentifyTiers(t *testing.T) {
	ctx := context.Background()

	t.Run("exact MAC match and IP change on VLAN roam", func(t *testing.T) {
		store, mockNet, m := setupMatcherTest(t)
		res1, err := m.Identify(ctx, IdentifyInput{
			IP: "10.0.0.10", MAC: "aa:bb:cc:11:22:33", Hostname: "Jun-Phone", FPHash: "fp1",
		})
		if err != nil || res1.MatchTier != "new" {
			t.Fatalf("expected new user, got tier=%s err=%v", res1.MatchTier, err)
		}
		_ = store.AddUserSpentAndTime(res1.User.ID, 5, 3600, "active")
		_ = mockNet.AllowClient("10.0.0.10", "aa:bb:cc:11:22:33", 5000, 15000)

		res2, err := m.Identify(ctx, IdentifyInput{
			IP: "10.0.1.50", MAC: "aa:bb:cc:11:22:33", Hostname: "Jun-Phone", FPHash: "fp1",
		})
		if err != nil || res2.MatchTier != "exact_mac" || res2.User.ID != res1.User.ID {
			t.Fatalf("expected exact_mac same user, got tier=%s id=%d err=%v", res2.MatchTier, res2.User.ID, err)
		}
		if mockNet.IsAllowed("10.0.0.10", "aa:bb:cc:11:22:33") || !mockNet.IsAllowed("10.0.1.50", "aa:bb:cc:11:22:33") {
			t.Fatalf("expected nftables rule to move to new IP")
		}
	})

	t.Run("token sync migrates session when switching AP SSID with new randomized MAC", func(t *testing.T) {
		store, mockNet, m := setupMatcherTest(t)
		res1, _ := m.Identify(ctx, IdentifyInput{
			IP: "10.0.0.20", MAC: "02:11:22:33:44:55", FPHash: "fp-a",
		})
		_ = store.AddUserSpentAndTime(res1.User.ID, 10, 7200, "active")
		_ = mockNet.AllowClient("10.0.0.20", "02:11:22:33:44:55", 5000, 15000)

		res2, err := m.Identify(ctx, IdentifyInput{
			IP:         "10.0.0.21",
			MAC:        "06:aa:bb:cc:dd:ee", // new random MAC on AP 2
			TokenLocal: res1.User.DeviceToken,
		})
		if err != nil || res2.MatchTier != "token" || res2.User.ID != res1.User.ID {
			t.Fatalf("expected token migration, got tier=%s id=%d err=%v", res2.MatchTier, res2.User.ID, err)
		}
		if mockNet.IsMACAllowed("02:11:22:33:44:55") || !mockNet.IsAllowed("10.0.0.21", "06:aa:bb:cc:dd:ee") {
			t.Fatalf("expected old MAC revoked and new MAC allowed")
		}
	})

	t.Run("tier 2 fingerprint migrates when cookies cleared and old MAC offline", func(t *testing.T) {
		store, mockNet, m := setupMatcherTest(t)
		res1, _ := m.Identify(ctx, IdentifyInput{
			IP: "10.0.0.30", MAC: "02:de:ad:be:ef:01", DeviceModel: "SM-A546E", FPHash: "fp-unique-a54",
		})
		_ = store.AddUserSpentAndTime(res1.User.ID, 5, 3600, "active")
		mockNet.SetMACOnline("02:de:ad:be:ef:01", false) // old AP disconnected

		res2, err := m.Identify(ctx, IdentifyInput{
			IP: "10.0.0.31", MAC: "0a:99:88:77:66:55", DeviceModel: "SM-A546E", FPHash: "fp-unique-a54",
		})
		if err != nil || res2.MatchTier != "fingerprint" || res2.User.ID != res1.User.ID {
			t.Fatalf("expected fingerprint migration, got tier=%s id=%d err=%v", res2.MatchTier, res2.User.ID, err)
		}
	})

	t.Run("tier 2 refuses to steal session if original MAC is still online", func(t *testing.T) {
		store, mockNet, m := setupMatcherTest(t)
		res1, _ := m.Identify(ctx, IdentifyInput{
			IP: "10.0.0.40", MAC: "02:aa:00:00:00:01", DeviceModel: "iPhone14,5", FPHash: "fp-iphone",
		})
		_ = store.AddUserSpentAndTime(res1.User.ID, 5, 3600, "active")
		mockNet.SetMACOnline("02:aa:00:00:00:01", true) // Person A still actively online

		res2, err := m.Identify(ctx, IdentifyInput{
			IP: "10.0.0.41", MAC: "02:aa:00:00:00:02", DeviceModel: "iPhone14,5", FPHash: "fp-iphone",
		})
		if err != nil || res2.MatchTier != "new" || res2.User.ID == res1.User.ID {
			t.Fatalf("expected new profile because original phone is online, got tier=%s id=%d", res2.MatchTier, res2.User.ID)
		}
	})

	t.Run("tier 2 refuses ambiguous match when two offline phones share identical fingerprint", func(t *testing.T) {
		_, mockNet, m := setupMatcherTest(t)
		r1, _ := m.Identify(ctx, IdentifyInput{IP: "10.0.0.50", MAC: "02:10:00:00:00:01", FPHash: "fp-same"})
		mockNet.SetMACOnline("02:10:00:00:00:01", true)
		r2, _ := m.Identify(ctx, IdentifyInput{IP: "10.0.0.51", MAC: "02:10:00:00:00:02", FPHash: "fp-same"})
		if r1.User.ID == r2.User.ID {
			t.Fatalf("expected two distinct profiles")
		}
		mockNet.SetMACOnline("02:10:00:00:00:01", false)
		mockNet.SetMACOnline("02:10:00:00:00:02", false)

		r3, _ := m.Identify(ctx, IdentifyInput{IP: "10.0.0.52", MAC: "02:10:00:00:00:03", FPHash: "fp-same"})
		if r3.MatchTier != "new" {
			t.Fatalf("expected new profile on ambiguous collision, got %s", r3.MatchTier)
		}
	})

	t.Run("repeater OUI rewrite shares last 3 octets and migrates", func(t *testing.T) {
		store, mockNet, m := setupMatcherTest(t)
		res1, _ := m.Identify(ctx, IdentifyInput{
			IP: "10.0.0.60", MAC: "aa:bb:cc:44:55:66", FPHash: "fp-rep",
		})
		_ = store.AddUserSpentAndTime(res1.User.ID, 5, 3600, "active")
		mockNet.SetMACOnline("aa:bb:cc:44:55:66", false)

		// Repeater rewrote first 3 octets (even without randomized bit set!)
		res2, _ := m.Identify(ctx, IdentifyInput{
			IP: "10.0.0.61", MAC: "00:0f:b5:44:55:66", FPHash: "fp-rep",
		})
		if res2.MatchTier != "fingerprint" || res2.User.ID != res1.User.ID {
			t.Fatalf("expected repeater suffix match, got tier=%s id=%d", res2.MatchTier, res2.User.ID)
		}
	})
}
