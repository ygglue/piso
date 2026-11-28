package web

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"piso/server/internal/config"
	"piso/server/internal/db"
)

func newTestPortalServer(t *testing.T) *Server {
	t.Helper()
	store, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	return &Server{
		cfg:   config.DefaultConfig(true),
		store: store,
	}
}

func TestPortalConfigDefaultsAndLegacyFallback(t *testing.T) {
	s := newTestPortalServer(t)

	got := s.getPortalConfig()
	if got.Title != "Piso WiFi" {
		t.Fatalf("expected default title 'Piso WiFi', got %q", got.Title)
	}
	if !got.AllowPause || !got.ShowRates || !got.ShowVoucherInput {
		t.Fatalf("expected feature toggles enabled by default, got %+v", got)
	}

	if err := s.store.SetSetting("portal_title", "Corner Tambayan WiFi"); err != nil {
		t.Fatal(err)
	}
	if err := s.store.SetSetting("portal_announcement", "Promo 5 pesos = 2 hours"); err != nil {
		t.Fatal(err)
	}
	if err := s.store.SetSetting("allow_pause", "false"); err != nil {
		t.Fatal(err)
	}

	got = s.getPortalConfig()
	if got.Title != "Corner Tambayan WiFi" {
		t.Fatalf("expected legacy title fallback, got %q", got.Title)
	}
	if got.Announcement != "Promo 5 pesos = 2 hours" {
		t.Fatalf("expected legacy announcement fallback, got %q", got.Announcement)
	}
	if got.AllowPause {
		t.Fatalf("expected allow_pause=false from legacy setting")
	}
}

func TestPortalConfigSaveSanitizesAndSyncs(t *testing.T) {
	s := newTestPortalServer(t)

	saved, err := s.savePortalConfig(PortalConfig{
		Title:            "  Barangay Hotspot  ",
		Subtitle:         "Fast fiber internet",
		Announcement:     "  Maintenance at 2AM  ",
		AnnouncementTone: "WARNING",
		AllowPause:       false,
		ShowRates:        true,
		ShowVoucherInput: false,
		ShowUserInfo:     false,
		InsertCoinLabel:  "Drop Coin Here",
		FooterText:       "Support: 0917-000-0000",
		ThemePreset:      "light",
		BgColor:          "#fff",
		SurfaceColor:     "not-a-color",
		BorderColor:      "#E2E8F0",
		TextColor:        "#0f172a",
		MutedColor:       "#64748b",
		AccentColor:      "#2563EB",
		RadiusPx:         99,
		FontStyle:        "INVALID",
		CustomCSS:        ".card{border-width:2px}</style><script>",
	})
	if err != nil {
		t.Fatalf("savePortalConfig error: %v", err)
	}

	if saved.Title != "Barangay Hotspot" {
		t.Fatalf("expected trimmed title, got %q", saved.Title)
	}
	if saved.AnnouncementTone != "warning" {
		t.Fatalf("expected tone 'warning', got %q", saved.AnnouncementTone)
	}
	if saved.BgColor != "#ffffff" {
		t.Fatalf("expected expanded #ffffff, got %q", saved.BgColor)
	}
	if saved.SurfaceColor != defaultPortalConfig().SurfaceColor {
		t.Fatalf("expected invalid color fallback, got %q", saved.SurfaceColor)
	}
	if saved.RadiusPx != 28 {
		t.Fatalf("expected radius clamped to 28, got %d", saved.RadiusPx)
	}
	if saved.FontStyle != "system" {
		t.Fatalf("expected font fallback to 'system', got %q", saved.FontStyle)
	}
	if bytes.Contains([]byte(saved.CustomCSS), []byte("</style")) {
		t.Fatalf("expected closing style tag neutralized, got %q", saved.CustomCSS)
	}

	// Verify round-trip and legacy mirror sync.
	loaded := s.getPortalConfig()
	if loaded.Title != "Barangay Hotspot" || loaded.ShowVoucherInput || loaded.ShowUserInfo || loaded.AllowPause {
		t.Fatalf("unexpected round-trip config: %+v", loaded)
	}
	if tVal, _ := s.store.GetSetting("portal_title"); tVal != "Barangay Hotspot" {
		t.Fatalf("expected synced portal_title, got %q", tVal)
	}
	if apVal, _ := s.store.GetSetting("allow_pause"); apVal != "false" {
		t.Fatalf("expected synced allow_pause=false, got %q", apVal)
	}

	// Legacy JSON missing show_user_info must default to true.
	if err := s.store.SetSetting(portalConfigSettingKey, `{"title":"Legacy","allow_pause":true,"show_rates":true,"show_voucher_input":true}`); err != nil {
		t.Fatal(err)
	}
	legacyLoaded := s.getPortalConfig()
	if !legacyLoaded.ShowUserInfo {
		t.Fatalf("expected ShowUserInfo=true for legacy stored JSON without field")
	}
}

func TestHandleAdminPortalConfigHTTP(t *testing.T) {
	s := newTestPortalServer(t)

	body, _ := json.Marshal(PortalConfig{
		Title:            "Café WiFi",
		Announcement:     "Free 10 mins!",
		AnnouncementTone: "success",
		AllowPause:       true,
		ShowRates:        true,
		ShowVoucherInput: true,
		InsertCoinLabel:  "Insert Coin",
		ThemePreset:      "emerald",
		RadiusPx:         16,
		FontStyle:        "modern",
	})
	req := httptest.NewRequest(http.MethodPut, "/api/admin/portal-config", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	s.handleAdminPortalConfig(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	getReq := httptest.NewRequest(http.MethodGet, "/api/portal/config", nil)
	getRec := httptest.NewRecorder()
	s.handlePortalConfig(getRec, getReq)
	if getRec.Code != http.StatusOK {
		t.Fatalf("GET expected 200, got %d", getRec.Code)
	}
	var got PortalConfig
	if err := json.Unmarshal(getRec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if got.Title != "Café WiFi" || got.ThemePreset != "emerald" || got.RadiusPx != 16 {
		t.Fatalf("unexpected GET /api/portal/config payload: %+v", got)
	}
}
