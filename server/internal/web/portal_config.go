package web

import (
	"encoding/json"
	"net/http"
	"strings"
)

const portalConfigSettingKey = "portal_config_json"

// PortalConfig stores the visual theme, copy, announcement banner, and
// feature toggles rendered on the public captive portal.
type PortalConfig struct {
	Title            string `json:"title"`
	Subtitle         string `json:"subtitle"`
	Announcement     string `json:"announcement"`
	AnnouncementTone string `json:"announcement_tone"`
	AllowPause       bool   `json:"allow_pause"`
	ShowRates        bool   `json:"show_rates"`
	ShowVoucherInput bool   `json:"show_voucher_input"`
	ShowUserInfo     bool   `json:"show_user_info"`
	InsertCoinLabel  string `json:"insert_coin_label"`
	FooterText       string `json:"footer_text"`
	ThemePreset      string `json:"theme_preset"`
	BgColor          string `json:"bg_color"`
	SurfaceColor     string `json:"surface_color"`
	BorderColor      string `json:"border_color"`
	TextColor        string `json:"text_color"`
	MutedColor       string `json:"muted_color"`
	AccentColor      string `json:"accent_color"`
	RadiusPx         int    `json:"radius_px"`
	FontStyle        string `json:"font_style"`
	CustomCSS        string `json:"custom_css"`
}

func defaultPortalConfig() PortalConfig {
	return PortalConfig{
		Title:            "Piso WiFi",
		Subtitle:         "",
		Announcement:     "",
		AnnouncementTone: "info",
		AllowPause:       true,
		ShowRates:        true,
		ShowVoucherInput: true,
		ShowUserInfo:     true,
		InsertCoinLabel:  "Insert Coin",
		FooterText:       "",
		ThemePreset:      "midnight",
		BgColor:          "#0f172a",
		SurfaceColor:     "#1e293b",
		BorderColor:      "#334155",
		TextColor:        "#f8fafc",
		MutedColor:       "#94a3b8",
		AccentColor:      "#3b82f6",
		RadiusPx:         14,
		FontStyle:        "system",
		CustomCSS:        "",
	}
}

func normalizeHexColor(raw, fallback string) string {
	s := strings.TrimSpace(raw)
	if len(s) == 4 && s[0] == '#' {
		hexPart := s[1:]
		if isHexString(hexPart) {
			return strings.ToLower(fmtExpandShortHex(hexPart))
		}
		return fallback
	}
	if len(s) == 7 && s[0] == '#' && isHexString(s[1:]) {
		return strings.ToLower(s)
	}
	return fallback
}

func fmtExpandShortHex(h string) string {
	return "#" + h[0:1] + h[0:1] + h[1:2] + h[1:2] + h[2:3] + h[2:3]
}

func isHexString(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		isDigit := c >= '0' && c <= '9'
		isLower := c >= 'a' && c <= 'f'
		isUpper := c >= 'A' && c <= 'F'
		if !isDigit && !isLower && !isUpper {
			return false
		}
	}
	return len(s) > 0
}

func sanitizeChoice(val string, allowed []string, fallback string) string {
	v := strings.ToLower(strings.TrimSpace(val))
	for _, opt := range allowed {
		if v == opt {
			return v
		}
	}
	return fallback
}

func clampRuneLen(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}

func sanitizePortalConfig(in PortalConfig, defaults PortalConfig) PortalConfig {
	out := defaults

	title := strings.TrimSpace(in.Title)
	if title != "" {
		out.Title = clampRuneLen(title, 80)
	}
	out.Subtitle = clampRuneLen(strings.TrimSpace(in.Subtitle), 140)
	out.Announcement = clampRuneLen(strings.TrimSpace(in.Announcement), 500)
	out.AnnouncementTone = sanitizeChoice(
		in.AnnouncementTone,
		[]string{"info", "success", "warning", "danger"},
		defaults.AnnouncementTone,
	)
	out.AllowPause = in.AllowPause
	out.ShowRates = in.ShowRates
	out.ShowVoucherInput = in.ShowVoucherInput
	out.ShowUserInfo = in.ShowUserInfo

	coinLabel := strings.TrimSpace(in.InsertCoinLabel)
	if coinLabel != "" {
		out.InsertCoinLabel = clampRuneLen(coinLabel, 40)
	}
	out.FooterText = clampRuneLen(strings.TrimSpace(in.FooterText), 200)

	out.ThemePreset = sanitizeChoice(
		in.ThemePreset,
		[]string{"midnight", "emerald", "amber", "light", "custom"},
		defaults.ThemePreset,
	)
	out.BgColor = normalizeHexColor(in.BgColor, defaults.BgColor)
	out.SurfaceColor = normalizeHexColor(in.SurfaceColor, defaults.SurfaceColor)
	out.BorderColor = normalizeHexColor(in.BorderColor, defaults.BorderColor)
	out.TextColor = normalizeHexColor(in.TextColor, defaults.TextColor)
	out.MutedColor = normalizeHexColor(in.MutedColor, defaults.MutedColor)
	out.AccentColor = normalizeHexColor(in.AccentColor, defaults.AccentColor)

	if in.RadiusPx < 0 {
		out.RadiusPx = 0
	} else if in.RadiusPx > 28 {
		out.RadiusPx = 28
	} else {
		out.RadiusPx = in.RadiusPx
	}

	out.FontStyle = sanitizeChoice(
		in.FontStyle,
		[]string{"system", "modern", "mono", "classic"},
		defaults.FontStyle,
	)

	css := strings.TrimSpace(in.CustomCSS)
	if len(css) > 8192 {
		css = css[:8192]
	}
	// Strip HTML style-breakout tags in case a user pastes snippets containing them.
	css = strings.ReplaceAll(css, "</style", "/* end-style */")
	css = strings.ReplaceAll(css, "</STYLE", "/* end-style */")
	out.CustomCSS = css

	return out
}

func (s *Server) getPortalConfig() PortalConfig {
	cfg := defaultPortalConfig()
	if s.cfg != nil && strings.TrimSpace(s.cfg.PortalTitle) != "" {
		cfg.Title = strings.TrimSpace(s.cfg.PortalTitle)
	}
	if t, err := s.store.GetSetting("portal_title"); err == nil && strings.TrimSpace(t) != "" {
		cfg.Title = strings.TrimSpace(t)
	}
	if a, err := s.store.GetSetting("portal_announcement"); err == nil {
		cfg.Announcement = a
	}
	if ap, err := s.store.GetSetting("allow_pause"); err == nil && ap != "" {
		cfg.AllowPause = ap != "false"
	}

	raw, err := s.store.GetSetting(portalConfigSettingKey)
	if err == nil && strings.TrimSpace(raw) != "" {
		stored := defaultPortalConfig()
		if err := json.Unmarshal([]byte(raw), &stored); err == nil {
			cfg = sanitizePortalConfig(stored, defaultPortalConfig())
		}
	}
	return cfg
}

func (s *Server) savePortalConfig(in PortalConfig) (PortalConfig, error) {
	cleaned := sanitizePortalConfig(in, defaultPortalConfig())
	raw, err := json.Marshal(cleaned)
	if err != nil {
		return cleaned, err
	}
	if err := s.store.SetSetting(portalConfigSettingKey, string(raw)); err != nil {
		return cleaned, err
	}
	// Mirror legacy keys so existing settings consumers stay in sync.
	_ = s.store.SetSetting("portal_title", cleaned.Title)
	_ = s.store.SetSetting("portal_announcement", cleaned.Announcement)
	if cleaned.AllowPause {
		_ = s.store.SetSetting("allow_pause", "true")
	} else {
		_ = s.store.SetSetting("allow_pause", "false")
	}
	if s.cfg != nil {
		s.cfg.PortalTitle = cleaned.Title
	}
	return cleaned, nil
}

func (s *Server) handlePortalConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	writeJSON(w, http.StatusOK, s.getPortalConfig())
}

func (s *Server) handleAdminPortalConfig(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{
			"portal":   s.getPortalConfig(),
			"defaults": defaultPortalConfig(),
		})
	case http.MethodPut:
		req := defaultPortalConfig()
		if err := decodeJSON(r, &req); err != nil {
			writeErr(w, http.StatusBadRequest, "invalid json")
			return
		}
		saved, err := s.savePortalConfig(req)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":     true,
			"portal": saved,
		})
	default:
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}
