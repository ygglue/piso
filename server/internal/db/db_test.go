package db

import (
	"errors"
	"testing"
	"time"
)

func TestPartnersDailySalesAndUserLogs(t *testing.T) {
	store, err := Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	// Create partners
	ana := &Partner{Name: "Ate Ana Store", SharePct: 20, Notes: "Front street"}
	if err := store.UpsertPartner(ana); err != nil {
		t.Fatalf("create partner: %v", err)
	}

	// Create two users
	uZed := &User{DisplayName: "Zed Phone", DeviceToken: "tok-zed"}
	uAna := &User{DisplayName: "Ana Tablet", DeviceToken: "tok-ana"}
	if err := store.CreateUser(uZed); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateUser(uAna); err != nil {
		t.Fatal(err)
	}

	// Link a sub-vendo to Ana
	sv := &Subvendo{Name: "Ana Box", Code: "vendo-ana", Location: "Store", PartnerID: &ana.ID, Enabled: true}
	if err := store.UpsertSubvendo(sv); err != nil {
		t.Fatal(err)
	}

	// Create vouchers linked to Ana with price ₱15 each
	vs, err := store.CreateVouchersWithOptions(1, 3600, 15, 0, 0, "ANA-", &ana.ID)
	if err != nil || len(vs) != 1 {
		t.Fatalf("create partner voucher: %v", err)
	}
	if vs[0].AmountPHP != 15 || vs[0].PartnerID == nil || *vs[0].PartnerID != ana.ID {
		t.Fatalf("unexpected voucher attrs: %+v", vs[0])
	}

	// Record separated coin + voucher sales for Ana, plus direct owner coin sale
	if err := store.RecordTransaction(&Transaction{
		UserID: uZed.ID, SubvendoID: &sv.ID, PartnerID: &ana.ID, Type: "coin", AmountPHP: 25, SecondsDelta: 3600, Note: "Coin drop",
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordTransaction(&Transaction{
		UserID: uAna.ID, PartnerID: &ana.ID, Type: "voucher", AmountPHP: 15, SecondsDelta: 3600, Note: "Voucher " + vs[0].Code,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordTransaction(&Transaction{
		UserID: uZed.ID, Type: "coin", AmountPHP: 10, SecondsDelta: 600, Note: "Direct coin",
	}); err != nil {
		t.Fatal(err)
	}

	// Daily sales grouped by partner with separated CoinPHP and VoucherPHP
	daily, err := store.ListDailySalesByPartner(7, "", "")
	if err != nil {
		t.Fatalf("ListDailySalesByPartner: %v", err)
	}
	if len(daily) != 2 {
		t.Fatalf("expected 2 daily partner rows, got %d", len(daily))
	}
	if daily[0].PartnerName != "Ate Ana Store" || daily[0].CoinPHP != 25 || daily[0].VoucherPHP != 15 || daily[0].TotalPHP != 40 {
		t.Fatalf("unexpected Ana daily row: %+v", daily[0])
	}
	if daily[0].PartnerSharePHP != 8 || daily[0].OwnerNetPHP != 32 {
		t.Fatalf("unexpected 20%% share math: %+v", daily[0])
	}
	if daily[1].PartnerName != "Owner / Direct" || daily[1].CoinPHP != 10 || daily[1].VoucherPHP != 0 {
		t.Fatalf("unexpected Owner daily row: %+v", daily[1])
	}

	// Voucher-only source filter
	voucherOnly, err := store.ListDailySalesByPartner(7, "", "voucher")
	if err != nil || len(voucherOnly) != 1 || voucherOnly[0].VoucherPHP != 15 || voucherOnly[0].CoinPHP != 0 {
		t.Fatalf("unexpected voucher-only filter result: %+v err=%v", voucherOnly, err)
	}

	// User logs + login debouncing + sort by time vs sort by user
	if err := store.RecordLoginIfNotRecent(uZed.ID, "10.0.0.5", "02:00:00:00:00:01", "Connected", 5*time.Minute); err != nil {
		t.Fatal(err)
	}
	// Immediate duplicate login with same IP/MAC is debounced
	if err := store.RecordLoginIfNotRecent(uZed.ID, "10.0.0.5", "02:00:00:00:00:01", "Reload", 5*time.Minute); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordUserLog(&UserLog{
		UserID: uAna.ID, EventType: "voucher_redeem", Source: "voucher", PartnerID: &ana.ID, AmountPHP: 15, SecondsDelta: 3600, Detail: "Redeemed " + vs[0].Code,
	}); err != nil {
		t.Fatal(err)
	}

	byTime, err := store.ListUserLogs(UserLogFilter{SortBy: "time"})
	if err != nil {
		t.Fatal(err)
	}
	if len(byTime) != 2 {
		t.Fatalf("expected 2 debounced user logs, got %d", len(byTime))
	}
	if byTime[0].UserName != "Ana Tablet" {
		t.Fatalf("expected latest-first sort to return Ana Tablet first, got %q", byTime[0].UserName)
	}

	// Record a newer log for Zed so time vs user order differ cleanly
	if err := store.RecordUserLog(&UserLog{
		UserID: uZed.ID, EventType: "coin_add", Source: "coinslot", AmountPHP: 5, SecondsDelta: 300, Detail: "Inserted ₱5",
	}); err != nil {
		t.Fatal(err)
	}
	byTime, _ = store.ListUserLogs(UserLogFilter{SortBy: "time"})
	if byTime[0].UserName != "Zed Phone" {
		t.Fatalf("expected Zed Phone latest in chronological mode, got %q", byTime[0].UserName)
	}
	byUser, _ := store.ListUserLogs(UserLogFilter{SortBy: "user"})
	if byUser[0].UserName != "Ana Tablet" {
		t.Fatalf("expected Ana Tablet first in sort-by-user mode, got %q", byUser[0].UserName)
	}

	// UpsertSubvendo should never bind a partner
	if sv.PartnerID != nil {
		t.Fatalf("expected sub-vendo PartnerID cleared, got %v", *sv.PartnerID)
	}

	// Sales cards should return separate coinslot cards and partner cards with 7 daily points each
	cards, err := store.ListSalesCards(7)
	if err != nil {
		t.Fatalf("ListSalesCards: %v", err)
	}
	var anaBoxCard, anaPartnerCard *SalesCard
	for _, c := range cards {
		if c.Kind == "coinslot" && c.Code == "vendo-ana" {
			anaBoxCard = c
		}
		if c.Kind == "partner" && c.ID == ana.ID {
			anaPartnerCard = c
		}
	}
	if anaBoxCard == nil || len(anaBoxCard.Series) != 7 || anaBoxCard.TotalPHP != 25 || anaBoxCard.TodayPHP != 25 {
		t.Fatalf("unexpected coinslot sales card: %+v", anaBoxCard)
	}
	if anaPartnerCard == nil || len(anaPartnerCard.Series) != 7 || anaPartnerCard.TotalPHP != 15 || anaPartnerCard.TodayPHP != 15 || anaPartnerCard.PartnerSharePHP != 3 || anaPartnerCard.OwnerNetPHP != 12 {
		t.Fatalf("unexpected partner sales card: %+v", anaPartnerCard)
	}

	// Voucher batches should group vouchers into timestamped files with live counts and custom code length
	batch, batchVouchers, err := store.CreateVoucherBatch(3, 1800, 10, 0, 0, 8, "FILE-", &ana.ID)
	if err != nil || batch == nil || len(batchVouchers) != 3 {
		t.Fatalf("CreateVoucherBatch: %v", err)
	}
	if len(batchVouchers[0].Code) != len("FILE-")+8 {
		t.Fatalf("expected voucher code length %d, got %d (%q)", len("FILE-")+8, len(batchVouchers[0].Code), batchVouchers[0].Code)
	}
	if batch.PartnerName != "Ate Ana Store" || batch.TotalCount != 3 || batch.UnusedCount != 3 || batch.RedeemedCount != 0 {
		t.Fatalf("unexpected created batch: %+v", batch)
	}
	if _, err := store.RedeemVoucher(batchVouchers[0].Code, uAna.ID); err != nil {
		t.Fatalf("redeem batch voucher: %v", err)
	}
	loadedBatch, loadedList, err := store.GetVoucherBatch(batch.ID)
	if err != nil || len(loadedList) != 3 || loadedBatch.UnusedCount != 2 || loadedBatch.RedeemedCount != 1 {
		t.Fatalf("GetVoucherBatch after redeem: batch=%+v len=%d err=%v", loadedBatch, len(loadedList), err)
	}
	if err := store.DeleteVoucherBatch(batch.ID); err != nil {
		t.Fatalf("DeleteVoucherBatch: %v", err)
	}
	if _, _, err := store.GetVoucherBatch(batch.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound after DeleteVoucherBatch, got %v", err)
	}
}

func isValidPublicUserID(id string) bool {
	if len(id) != 6 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')) {
			return false
		}
	}
	return true
}

func TestUserPublicIDGenerationBackfillAndSearch(t *testing.T) {
	store, err := Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	u := &User{DisplayName: "Phone A"}
	if err := store.CreateUser(u); err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if !isValidPublicUserID(u.PublicID) {
		t.Fatalf("expected 6-char lowercase alphanumeric public_id, got %q", u.PublicID)
	}

	got, err := store.GetUserByID(u.ID)
	if err != nil {
		t.Fatalf("GetUserByID: %v", err)
	}
	if got.PublicID != u.PublicID {
		t.Fatalf("GetUserByID public_id mismatch: %q != %q", got.PublicID, u.PublicID)
	}

	found, err := store.ListUsers(u.PublicID)
	if err != nil {
		t.Fatalf("ListUsers: %v", err)
	}
	if len(found) != 1 || found[0].ID != u.ID {
		t.Fatalf("expected ListUsers by public_id to find user %d, got %+v", u.ID, found)
	}

	// Simulate legacy row without public_id and run backfillUserPublicIDs.
	if _, err := store.DB.Exec(`INSERT INTO users(public_id, display_name, device_token) VALUES('', 'Legacy Phone', 'tok_legacy_1')`); err != nil {
		t.Fatalf("insert legacy row: %v", err)
	}
	if err := store.backfillUserPublicIDs(); err != nil {
		t.Fatalf("backfillUserPublicIDs: %v", err)
	}
	legacy, err := store.GetUserByToken("tok_legacy_1")
	if err != nil {
		t.Fatalf("GetUserByToken: %v", err)
	}
	if !isValidPublicUserID(legacy.PublicID) || legacy.PublicID == u.PublicID {
		t.Fatalf("expected valid unique backfilled public_id, got %q", legacy.PublicID)
	}
}

func TestListUserLogsPagination(t *testing.T) {
	store, err := Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	u := &User{DisplayName: "Paginated User"}
	if err := store.CreateUser(u); err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	for i := 1; i <= 5; i++ {
		if err := store.RecordUserLog(&UserLog{
			UserID:    u.ID,
			EventType: "login",
			Source:    "portal",
			Detail:    "Event " + string(rune('0'+i)),
		}); err != nil {
			t.Fatalf("RecordUserLog %d: %v", i, err)
		}
	}

	p1, total, err := store.ListUserLogsPage(UserLogFilter{Limit: 2, Offset: 0})
	if err != nil || total != 5 || len(p1) != 2 {
		t.Fatalf("page 1: len=%d total=%d err=%v", len(p1), total, err)
	}
	p2, total2, err := store.ListUserLogsPage(UserLogFilter{Limit: 2, Offset: 2})
	if err != nil || total2 != 5 || len(p2) != 2 {
		t.Fatalf("page 2: len=%d total=%d err=%v", len(p2), total2, err)
	}
	p3, total3, err := store.ListUserLogsPage(UserLogFilter{Limit: 2, Offset: 4})
	if err != nil || total3 != 5 || len(p3) != 1 {
		t.Fatalf("page 3: len=%d total=%d err=%v", len(p3), total3, err)
	}
	if p1[0].ID == p2[0].ID || p2[0].ID == p3[0].ID || p1[0].UserPublicID != u.PublicID {
		t.Fatalf("overlapping pages or missing UserPublicID: p1=%d p2=%d p3=%d pub=%q", p1[0].ID, p2[0].ID, p3[0].ID, p1[0].UserPublicID)
	}

	matched, matchTotal, err := store.ListUserLogsPage(UserLogFilter{Query: u.PublicID, Limit: 25})
	if err != nil || matchTotal != 5 || len(matched) != 5 {
		t.Fatalf("query by public_id failed: len=%d total=%d err=%v", len(matched), matchTotal, err)
	}
}
