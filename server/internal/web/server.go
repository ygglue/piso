package web

import (
	"crypto/hmac"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"golang.org/x/crypto/bcrypt"

	"piso/server/internal/config"
	"piso/server/internal/db"
	"piso/server/internal/fingerprint"
	"piso/server/internal/network"
	"piso/server/internal/session"
	"piso/server/internal/subvendo"
	"piso/server/internal/updater"
	"piso/server/internal/version"
)

//go:embed static/portal static/admin
var embeddedFS embed.FS

// HasEmbeddedAssets verifies embedded portal & admin UI assets exist (used by --self-test).
func HasEmbeddedAssets() error {
	for _, p := range []string{"static/portal/index.html", "static/admin/index.html"} {
		if _, err := embeddedFS.ReadFile(p); err != nil {
			return fmt.Errorf("missing embedded asset %s: %w", p, err)
		}
	}
	return nil
}

var upgrader = websocket.Upgrader{
	CheckOrigin: func(r *http.Request) bool { return true },
}

type Server struct {
	cfg            *config.Config
	cfgPath        string
	store          *db.Store
	net            network.Controller
	matcher        *fingerprint.Matcher
	sess           *session.Manager
	hub            *subvendo.Hub
	upd            *updater.Manager
	devMode        bool
	bootID         string
	startedAt      time.Time
	sysStats       *sysStatsCollector
	netMon         *internetMonitor
	triggerRestart func()
	cookieKey      []byte
	mux            *http.ServeMux
	wsMu           sync.RWMutex
	portalWS       map[int64][]*websocket.Conn
	reloadMu       sync.Mutex
	reloadSubs     map[chan struct{}]struct{}
}

func NewServer(
	cfg *config.Config,
	cfgPath string,
	store *db.Store,
	netCtrl network.Controller,
	matcher *fingerprint.Matcher,
	sess *session.Manager,
	hub *subvendo.Hub,
	upd *updater.Manager,
	devMode bool,
	triggerRestart func(),
) *Server {
	secret, err := store.GetSetting("session_hmac_key")
	if err != nil || secret == "" {
		secret = db.RandomHex(32)
		_ = store.SetSetting("session_hmac_key", secret)
	}
	s := &Server{
		cfg:            cfg,
		cfgPath:        cfgPath,
		store:          store,
		net:            netCtrl,
		matcher:        matcher,
		sess:           sess,
		hub:            hub,
		upd:            upd,
		devMode:        devMode,
		bootID:         db.RandomHex(8),
		startedAt:      time.Now(),
		sysStats:       newSysStatsCollector(filepath.Dir(cfg.DBPath)),
		netMon:         newInternetMonitor(nil),
		triggerRestart: triggerRestart,
		cookieKey:      []byte(secret),
		mux:            http.NewServeMux(),
		portalWS:       make(map[int64][]*websocket.Conn),
		reloadSubs:     make(map[chan struct{}]struct{}),
	}
	s.sysStats.Start(s.startedAt)
	s.netMon.SetOnChange(func(prev, next InternetStatus) {
		if !next.Checking && !next.Online && s.sess != nil {
			s.sess.PauseAllActiveForOutage()
		}
	})
	s.netMon.Start()
	hub.SetCoinListener(func(userID int64, ev subvendo.CoinEvent) {
		s.broadcastUserWS(userID, ev)
	})
	s.routes()
	return s
}

func (s *Server) Handler() http.Handler {
	return s.mux
}

func (s *Server) routes() {
	// Captive portal detection probes
	s.mux.HandleFunc("/capport", s.handleCapport)
	s.mux.HandleFunc("/generate_204", s.handleProbe)
	s.mux.HandleFunc("/gen_204", s.handleProbe)
	s.mux.HandleFunc("/hotspot-detect.html", s.handleProbe)
	s.mux.HandleFunc("/connecttest.txt", s.handleProbe)
	s.mux.HandleFunc("/ncsi.txt", s.handleProbe)
	s.mux.HandleFunc("/redirect", s.handleProbe)

	// Portal API
	s.mux.HandleFunc("/api/portal/id.js", s.handleETagID)
	s.mux.HandleFunc("/api/portal/identify", s.handleIdentify)
	s.mux.HandleFunc("/api/portal/ws", s.handlePortalWS)
	s.mux.HandleFunc("/api/portal/config", s.handlePortalConfig)
	s.mux.HandleFunc("/api/portal/internet", s.handlePortalInternet)
	s.mux.HandleFunc("/api/portal/coin/start", s.handleCoinStart)
	s.mux.HandleFunc("/api/portal/coin/stop", s.handleCoinStop)
	s.mux.HandleFunc("/api/portal/pause", s.handlePause)
	s.mux.HandleFunc("/api/portal/resume", s.handleResume)
	s.mux.HandleFunc("/api/portal/voucher", s.handleRedeemVoucher)

	// Sub-vendo ESP8266 endpoints
	s.mux.HandleFunc("/api/subvendo/ws", s.handleSubvendoWS)
	s.mux.HandleFunc("/api/subvendo/coin", s.handleSubvendoHTTP)

	// Dev simulator & live-reload endpoints (only active in --dev mode)
	s.mux.HandleFunc("/api/dev/coin", s.handleDevCoin)
	s.mux.HandleFunc("/api/dev/roam", s.handleDevRoam)
	s.mux.HandleFunc("/api/dev/mac-online", s.handleDevMACOnline)
	s.mux.HandleFunc("/api/dev/reload", s.handleDevReload)
	s.mux.HandleFunc("/api/dev/trigger-reload", s.handleDevTriggerReload)

	// Admin API
	s.mux.HandleFunc("/api/admin/login", s.handleAdminLogin)
	s.mux.HandleFunc("/api/admin/logout", s.handleAdminLogout)
	s.mux.HandleFunc("/api/admin/overview", s.requireAdmin(s.handleAdminOverview))
	s.mux.HandleFunc("/api/admin/users", s.requireAdmin(s.handleAdminUsers))
	s.mux.HandleFunc("/api/admin/users/merge", s.requireAdmin(s.handleAdminMergeUsers))
	s.mux.HandleFunc("/api/admin/users/", s.requireAdmin(s.handleAdminUserAction))
	s.mux.HandleFunc("/api/admin/rates", s.requireAdmin(s.handleAdminRates))
	s.mux.HandleFunc("/api/admin/rates/", s.requireAdmin(s.handleAdminRateDelete))
	s.mux.HandleFunc("/api/admin/vouchers", s.requireAdmin(s.handleAdminVouchers))
	s.mux.HandleFunc("/api/admin/vouchers/", s.requireAdmin(s.handleAdminVoucherDelete))
	s.mux.HandleFunc("/api/admin/voucher-batches", s.requireAdmin(s.handleAdminVoucherBatches))
	s.mux.HandleFunc("/api/admin/voucher-batches/", s.requireAdmin(s.handleAdminVoucherBatchItem))
	s.mux.HandleFunc("/api/admin/partners", s.requireAdmin(s.handleAdminPartners))
	s.mux.HandleFunc("/api/admin/partners/", s.requireAdmin(s.handleAdminPartnerDelete))
	s.mux.HandleFunc("/api/admin/subvendos", s.requireAdmin(s.handleAdminSubvendos))
	s.mux.HandleFunc("/api/admin/subvendos/", s.requireAdmin(s.handleAdminSubvendoDelete))
	s.mux.HandleFunc("/api/admin/user-logs", s.requireAdmin(s.handleAdminUserLogs))
	s.mux.HandleFunc("/api/admin/sales/cards", s.requireAdmin(s.handleAdminSalesCards))
	s.mux.HandleFunc("/api/admin/sales/daily", s.requireAdmin(s.handleAdminDailySales))
	s.mux.HandleFunc("/api/admin/transactions", s.requireAdmin(s.handleAdminTransactions))
	s.mux.HandleFunc("/api/admin/settings", s.requireAdmin(s.handleAdminSettings))
	s.mux.HandleFunc("/api/admin/portal-config", s.requireAdmin(s.handleAdminPortalConfig))
	s.mux.HandleFunc("/api/admin/qos", s.requireAdmin(s.handleAdminQoS))
	s.mux.HandleFunc("/api/admin/system/status", s.requireAdmin(s.handleAdminSystemStatus))
	s.mux.HandleFunc("/api/admin/backup/prepare", s.requireAdmin(s.handleAdminBackupPrepare))
	s.mux.HandleFunc("/api/admin/backup/download/", s.requireAdmin(s.handleAdminBackupDownload))
	s.mux.HandleFunc("/api/admin/backup/restore", s.requireAdmin(s.handleAdminBackupRestore))
	s.mux.HandleFunc("/api/admin/update/stage", s.requireAdmin(s.handleAdminUpdateStage))
	s.mux.HandleFunc("/api/admin/update/apply", s.requireAdmin(s.handleAdminUpdateApply))
	s.mux.HandleFunc("/api/admin/terminal/ws", s.requireAdmin(s.handleAdminTerminalWS))

	// Static Admin & Portal UI (supports live disk override for portal)
	s.mux.HandleFunc("/admin", s.handleAdminStatic)
	s.mux.HandleFunc("/admin/", s.handleAdminStatic)
	s.mux.HandleFunc("/", s.handlePortalStatic)
}

// --- Helpers ---

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func decodeJSON(r *http.Request, dst any) error {
	defer r.Body.Close()
	return json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(dst)
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func (s *Server) resolveClientUser(r *http.Request) (*db.User, string, string) {
	ip := clientIP(r)
	mac, _ := s.net.LookupMACByIP(ip)
	if mac != "" {
		if u, _, err := s.store.GetUserByMAC(mac); err == nil {
			return u, ip, mac
		}
	}
	if c, err := r.Cookie("piso_uid"); err == nil && c.Value != "" {
		if u, err := s.store.GetUserByToken(c.Value); err == nil {
			return u, ip, mac
		}
	}
	return nil, ip, mac
}

func (s *Server) broadcastUserWS(userID int64, payload any) {
	s.wsMu.RLock()
	conns := append([]*websocket.Conn(nil), s.portalWS[userID]...)
	s.wsMu.RUnlock()
	for _, c := range conns {
		_ = c.WriteJSON(payload)
	}
}

// --- Static Serving ---

func (s *Server) handlePortalStatic(w http.ResponseWriter, r *http.Request) {
	p := strings.TrimPrefix(r.URL.Path, "/")
	if p == "" {
		p = "index.html"
	}
	p = strings.TrimPrefix(p, "portal/")
	clean := filepath.Clean(p)
	if strings.HasPrefix(clean, "..") {
		http.NotFound(w, r)
		return
	}

	// Live override directory first (so user can customize logo/HTML/CSS without recompiling)
	if s.cfg.PortalOverrideDir != "" {
		overridePath := filepath.Join(s.cfg.PortalOverrideDir, clean)
		if info, err := os.Stat(overridePath); err == nil && !info.IsDir() {
			if data, err := os.ReadFile(overridePath); err == nil {
				s.serveAsset(w, clean, data)
				return
			}
		}
	}

	// In --dev mode, read live from disk so UI edits reload without recompiling
	if s.devMode {
		diskPath := filepath.Join("internal/web/static/portal", clean)
		if data, err := os.ReadFile(diskPath); err == nil {
			s.serveAsset(w, clean, data)
			return
		}
	}

	sub, err := fs.Sub(embeddedFS, "static/portal")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	data, err := fs.ReadFile(sub, clean)
	if err != nil {
		// Captive portal catch-all: serve index.html for unknown paths on portal
		if s.devMode {
			if d, err2 := os.ReadFile(filepath.Join("internal/web/static/portal", "index.html")); err2 == nil {
				s.serveAsset(w, "index.html", d)
				return
			}
		}
		data, err = fs.ReadFile(sub, "index.html")
		if err != nil {
			http.NotFound(w, r)
			return
		}
		clean = "index.html"
	}
	s.serveAsset(w, clean, data)
}

func (s *Server) handleAdminStatic(w http.ResponseWriter, r *http.Request) {
	p := strings.TrimPrefix(r.URL.Path, "/admin")
	p = strings.TrimPrefix(p, "/")
	if p == "" {
		p = "index.html"
	}
	clean := filepath.Clean(p)
	if strings.HasPrefix(clean, "..") {
		http.NotFound(w, r)
		return
	}
	if s.devMode {
		diskPath := filepath.Join("internal/web/static/admin", clean)
		if data, err := os.ReadFile(diskPath); err == nil {
			s.serveAsset(w, clean, data)
			return
		}
	}
	sub, err := fs.Sub(embeddedFS, "static/admin")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	data, err := fs.ReadFile(sub, clean)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	s.serveAsset(w, clean, data)
}

const devLiveReloadSnippet = `<script>(function(){var b=null,es=new EventSource('/api/dev/reload');es.addEventListener('boot',function(e){if(b&&b!==e.data)location.reload();b=e.data;});es.addEventListener('reload',function(){location.reload();});})();</script></body>`

func (s *Server) serveAsset(w http.ResponseWriter, name string, data []byte) {
	ext := filepath.Ext(name)
	switch ext {
	case ".html":
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if s.devMode {
			data = []byte(strings.Replace(string(data), "</body>", devLiveReloadSnippet, 1))
		}
	case ".css":
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
	case ".js":
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	case ".svg":
		w.Header().Set("Content-Type", "image/svg+xml")
		if !s.devMode {
			w.Header().Set("Cache-Control", "public, max-age=86400")
		}
	case ".png":
		w.Header().Set("Content-Type", "image/png")
	}
	if s.devMode {
		w.Header().Set("Cache-Control", "no-store")
	}
	_, _ = w.Write(data)
}

func (s *Server) handleDevReload(w http.ResponseWriter, r *http.Request) {
	if !s.devMode {
		http.NotFound(w, r)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	ch := make(chan struct{}, 2)
	s.reloadMu.Lock()
	s.reloadSubs[ch] = struct{}{}
	s.reloadMu.Unlock()
	defer func() {
		s.reloadMu.Lock()
		delete(s.reloadSubs, ch)
		s.reloadMu.Unlock()
	}()

	_, _ = fmt.Fprintf(w, "event: boot\ndata: %s\n\n", s.bootID)
	flusher.Flush()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-ch:
			_, _ = fmt.Fprint(w, "event: reload\ndata: 1\n\n")
			flusher.Flush()
		}
	}
}

func (s *Server) handleDevTriggerReload(w http.ResponseWriter, r *http.Request) {
	if !s.devMode {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	s.reloadMu.Lock()
	for ch := range s.reloadSubs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	s.reloadMu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// --- Captive Portal Probes ---

func (s *Server) handleCapport(w http.ResponseWriter, r *http.Request) {
	u, _, _ := s.resolveClientUser(r)
	authorized := u != nil && (u.Status == "active" || u.IsVIP) && u.Status != "banned"
	rem := 0
	if u != nil {
		rem = u.RemainingSeconds
	}
	portalURL := fmt.Sprintf("http://%s/", s.cfg.Network.LanGatewayIP)
	if s.devMode && r.Host != "" {
		portalURL = fmt.Sprintf("http://%s/", r.Host)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"captive":           !authorized,
		"user-portal-url":   portalURL,
		"seconds-remaining": rem,
	})
}

func (s *Server) handleProbe(w http.ResponseWriter, r *http.Request) {
	u, _, _ := s.resolveClientUser(r)
	authorized := u != nil && (u.Status == "active" || u.IsVIP) && u.Status != "banned"
	if !authorized {
		target := fmt.Sprintf("http://%s/", s.cfg.Network.LanGatewayIP)
		if s.devMode && r.Host != "" {
			target = fmt.Sprintf("http://%s/", r.Host)
		}
		http.Redirect(w, r, target, http.StatusFound)
		return
	}
	switch r.URL.Path {
	case "/hotspot-detect.html":
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<HTML><HEAD><TITLE>Success</TITLE></HEAD><BODY>Success</BODY></HTML>"))
	case "/connecttest.txt":
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("Microsoft Connect Test"))
	case "/ncsi.txt":
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("Microsoft NCSI"))
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// --- Portal API ---

func (s *Server) handleETagID(w http.ResponseWriter, r *http.Request) {
	if inm := strings.TrimSpace(r.Header.Get("If-None-Match")); inm != "" {
		w.Header().Set("Cache-Control", "private, max-age=31536000")
		w.Header().Set("ETag", inm)
		w.WriteHeader(http.StatusNotModified)
		return
	}
	tok := ""
	if c, err := r.Cookie("piso_uid"); err == nil && c.Value != "" {
		tok = c.Value
	}
	if tok == "" {
		tok = db.RandomHex(16)
	}
	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "private, max-age=31536000")
	w.Header().Set("ETag", fmt.Sprintf("%q", tok))
	_, _ = fmt.Fprintf(w, "window.__PISO_ETAG_TOKEN = %q;\n", tok)
}

func (s *Server) handleIdentify(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req struct {
		TokenLocal  string `json:"token_local"`
		TokenETag   string `json:"token_etag"`
		FPHash      string `json:"fp_hash"`
		DeviceModel string `json:"device_model"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}

	ip := clientIP(r)
	mac, err := s.net.LookupMACByIP(ip)
	if err != nil || mac == "" {
		if s.devMode {
			mac = "02:aa:bb:cc:dd:01"
		} else {
			writeErr(w, http.StatusBadRequest, "cannot determine client MAC address")
			return
		}
	}

	tokenCookie := ""
	if c, err := r.Cookie("piso_uid"); err == nil {
		tokenCookie = c.Value
	}

	model := strings.Trim(r.Header.Get("Sec-CH-UA-Model"), `" `)
	if model == "" {
		model = req.DeviceModel
	}

	res, err := s.matcher.Identify(r.Context(), fingerprint.IdentifyInput{
		IP:          ip,
		MAC:         mac,
		Hostname:    s.net.LookupHostnameByMAC(mac),
		DeviceModel: model,
		FPHash:      req.FPHash,
		TokenCookie: tokenCookie,
		TokenLocal:  req.TokenLocal,
		TokenETag:   req.TokenETag,
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	_ = s.store.RecordLoginIfNotRecent(res.User.ID, ip, mac, fmt.Sprintf("Connected (%s)", res.MatchTier), 5*time.Minute)

	netSt := s.internetStatus()
	autoResumed := false
	if !netSt.Checking && netSt.Online && res.User.Status == "paused" && res.User.AutoPausedOutage && res.User.RemainingSeconds > 0 {
		if resumed, didResume, rerr := s.sess.ResumeFromOutage(res.User.ID); rerr == nil && didResume && resumed != nil {
			res.User = resumed
			autoResumed = true
		}
	}

	http.SetCookie(w, &http.Cookie{
		Name:     "piso_uid",
		Value:    res.User.DeviceToken,
		Path:     "/",
		MaxAge:   31536000,
		SameSite: http.SameSiteLaxMode,
	})

	rates, _ := s.store.ListRates()
	subvendos, _ := s.store.ListSubvendos()
	var publicVendos []map[string]any
	for _, sv := range subvendos {
		if !sv.Enabled {
			continue
		}
		publicVendos = append(publicVendos, map[string]any{
			"code":     sv.Code,
			"name":     sv.Name,
			"location": sv.Location,
			"online":   s.hub.IsOnline(sv.Code),
		})
	}
	portalCfg := s.getPortalConfig()

	writeJSON(w, http.StatusOK, map[string]any{
		"user":         res.User,
		"match_tier":   res.MatchTier,
		"rates":        rates,
		"subvendos":    publicVendos,
		"dev_mode":     s.devMode,
		"internet":     netSt,
		"auto_resumed": autoResumed,
		"settings": map[string]any{
			"portal_title":        portalCfg.Title,
			"portal_announcement": portalCfg.Announcement,
			"allow_pause":         portalCfg.AllowPause,
			"portal":              portalCfg,
		},
	})
}

func (s *Server) handlePortalWS(w http.ResponseWriter, r *http.Request) {
	u, _, _ := s.resolveClientUser(r)
	if u == nil {
		tok := r.URL.Query().Get("token")
		if tok != "" {
			u, _ = s.store.GetUserByToken(tok)
		}
	}
	if u == nil {
		http.Error(w, "unidentified client", http.StatusUnauthorized)
		return
	}

	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	s.wsMu.Lock()
	s.portalWS[u.ID] = append(s.portalWS[u.ID], conn)
	s.wsMu.Unlock()

	subCh, cancel := s.sess.Subscribe(u.ID)
	done := make(chan struct{})

	go func() {
		defer close(done)
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}()

	_ = conn.WriteJSON(map[string]any{"type": "state", "user": u})

	for {
		select {
		case <-done:
			cancel()
			s.wsMu.Lock()
			list := s.portalWS[u.ID]
			for i, c := range list {
				if c == conn {
					s.portalWS[u.ID] = append(list[:i], list[i+1:]...)
					break
				}
			}
			s.wsMu.Unlock()
			_ = conn.Close()
			return
		case updated, ok := <-subCh:
			if !ok {
				return
			}
			_ = conn.WriteJSON(map[string]any{"type": "state", "user": updated})
		}
	}
}

func (s *Server) handleCoinStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if s.isInternetDown() {
		writeErr(w, http.StatusServiceUnavailable, "internet is currently down")
		return
	}
	u, _, _ := s.resolveClientUser(r)
	if u == nil {
		writeErr(w, http.StatusUnauthorized, "unidentified device")
		return
	}
	var req struct {
		SubvendoCode string `json:"subvendo_code"`
	}
	_ = decodeJSON(r, &req)
	if req.SubvendoCode == "" {
		req.SubvendoCode = "vendo-1"
	}
	timeout, err := s.hub.StartCoinSession(req.SubvendoCode, u.ID, s.devMode)
	if err != nil {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "subvendo_code": req.SubvendoCode, "timeout_sec": timeout})
}

func (s *Server) handleCoinStop(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	u, _, _ := s.resolveClientUser(r)
	if u == nil {
		writeErr(w, http.StatusUnauthorized, "unidentified device")
		return
	}
	var req struct {
		SubvendoCode string `json:"subvendo_code"`
	}
	_ = decodeJSON(r, &req)
	if req.SubvendoCode == "" {
		req.SubvendoCode = "vendo-1"
	}
	s.hub.StopCoinSession(req.SubvendoCode, u.ID)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handlePause(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if ap, _ := s.store.GetSetting("allow_pause"); ap == "false" {
		writeErr(w, http.StatusForbidden, "pause is disabled by admin")
		return
	}
	u, _, _ := s.resolveClientUser(r)
	if u == nil {
		writeErr(w, http.StatusUnauthorized, "unidentified device")
		return
	}
	updated, err := s.sess.Pause(u.ID)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": updated})
}

func (s *Server) handleResume(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if s.isInternetDown() {
		writeErr(w, http.StatusServiceUnavailable, "internet is currently down")
		return
	}
	u, _, _ := s.resolveClientUser(r)
	if u == nil {
		writeErr(w, http.StatusUnauthorized, "unidentified device")
		return
	}
	updated, err := s.sess.Resume(u.ID)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": updated})
}

func (s *Server) handleRedeemVoucher(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if s.isInternetDown() {
		writeErr(w, http.StatusServiceUnavailable, "internet is currently down")
		return
	}
	u, _, _ := s.resolveClientUser(r)
	if u == nil {
		writeErr(w, http.StatusUnauthorized, "unidentified device")
		return
	}
	var req struct {
		Code string `json:"code"`
	}
	if err := decodeJSON(r, &req); err != nil || strings.TrimSpace(req.Code) == "" {
		writeErr(w, http.StatusBadRequest, "voucher code required")
		return
	}
	updated, v, err := s.sess.RedeemVoucher(u.ID, req.Code)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": updated, "voucher": v})
}

// --- Subvendo ESP8266 Handlers ---

func (s *Server) handleSubvendoWS(w http.ResponseWriter, r *http.Request) {
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()

	var hello struct {
		Type   string `json:"type"`
		Code   string `json:"code"`
		Secret string `json:"secret"`
		FW     string `json:"fw"`
		RSSI   int    `json:"rssi"`
	}
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	if err := conn.ReadJSON(&hello); err != nil || hello.Type != "hello" {
		_ = conn.WriteJSON(map[string]string{"error": "expected hello"})
		return
	}
	_ = conn.SetReadDeadline(time.Time{})

	client, err := s.hub.RegisterWS(hello.Code, hello.Secret, clientIP(r), hello.FW, hello.RSSI, conn)
	if err != nil {
		_ = conn.WriteJSON(map[string]string{"error": err.Error()})
		return
	}
	defer s.hub.UnregisterWS(hello.Code, client)

	go client.WritePump()

	for {
		var msg struct {
			Type   string `json:"type"`
			Pulses int    `json:"pulses"`
			RSSI   int    `json:"rssi"`
		}
		if err := conn.ReadJSON(&msg); err != nil {
			return
		}
		switch msg.Type {
		case "coin":
			_, _ = s.hub.HandleCoinPulses(hello.Code, msg.Pulses)
		case "ping":
			_ = s.store.UpdateSubvendoTelemetry(hello.Code, clientIP(r), hello.FW, msg.RSSI)
		}
	}
}

func (s *Server) handleSubvendoHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	code := r.Header.Get("X-Vendo-Code")
	secret := r.Header.Get("X-Vendo-Secret")
	sv, err := s.store.GetSubvendoByCode(code)
	if err != nil || !sv.Enabled || sv.Secret != secret {
		writeErr(w, http.StatusUnauthorized, "invalid subvendo credentials")
		return
	}
	var req struct {
		Pulses int `json:"pulses"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	ev, err := s.hub.HandleCoinPulses(code, req.Pulses)
	if err != nil {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, ev)
}

// --- Dev Simulator Handlers ---

func (s *Server) handleDevCoin(w http.ResponseWriter, r *http.Request) {
	if !s.devMode {
		http.NotFound(w, r)
		return
	}
	var req struct {
		SubvendoCode string `json:"subvendo_code"`
		Pesos        int    `json:"pesos"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	if req.SubvendoCode == "" {
		req.SubvendoCode = "vendo-1"
	}
	ev, err := s.hub.HandleCoinPulses(req.SubvendoCode, req.Pesos)
	if err != nil {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, ev)
}

func (s *Server) handleDevRoam(w http.ResponseWriter, r *http.Request) {
	if !s.devMode {
		http.NotFound(w, r)
		return
	}
	mock, ok := s.net.(*network.MockController)
	if !ok {
		writeErr(w, http.StatusBadRequest, "not using mock controller")
		return
	}
	var req struct {
		OldMAC   string `json:"old_mac"`
		NewMAC   string `json:"new_mac"`
		Hostname string `json:"hostname"`
		OldAlive bool   `json:"old_alive"`
	}
	_ = decodeJSON(r, &req)
	ip := clientIP(r)
	if req.OldMAC != "" {
		mock.SetMACOnline(req.OldMAC, req.OldAlive)
	}
	if req.NewMAC == "" {
		req.NewMAC = fmt.Sprintf("02:%s:%s:%s:%s:%s", db.RandomHex(1), db.RandomHex(1), db.RandomHex(1), db.RandomHex(1), db.RandomHex(1))
	}
	mock.SetClient(ip, req.NewMAC, req.Hostname, true)
	writeJSON(w, http.StatusOK, map[string]any{"ip": ip, "new_mac": req.NewMAC})
}

func (s *Server) handleDevMACOnline(w http.ResponseWriter, r *http.Request) {
	if !s.devMode {
		http.NotFound(w, r)
		return
	}
	mock, ok := s.net.(*network.MockController)
	if !ok {
		writeErr(w, http.StatusBadRequest, "not using mock controller")
		return
	}
	var req struct {
		MAC    string `json:"mac"`
		Online bool   `json:"online"`
	}
	_ = decodeJSON(r, &req)
	mock.SetMACOnline(req.MAC, req.Online)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// --- Admin Auth & API ---

func (s *Server) signAdminCookie(username string) string {
	exp := time.Now().Add(24 * time.Hour).Unix()
	payload := fmt.Sprintf("%s|%d", username, exp)
	mac := hmac.New(sha256.New, s.cookieKey)
	mac.Write([]byte(payload))
	sig := hex.EncodeToString(mac.Sum(nil))
	return payload + "|" + sig
}

func (s *Server) verifyAdminCookie(val string) bool {
	parts := strings.Split(val, "|")
	if len(parts) != 3 {
		return false
	}
	payload := parts[0] + "|" + parts[1]
	mac := hmac.New(sha256.New, s.cookieKey)
	mac.Write([]byte(payload))
	expected := hex.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(expected), []byte(parts[2])) {
		return false
	}
	exp, err := strconv.ParseInt(parts[1], 10, 64)
	return err == nil && time.Now().Unix() < exp
}

func (s *Server) requireAdmin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie("piso_admin")
		if err != nil || !s.verifyAdminCookie(c.Value) {
			writeErr(w, http.StatusUnauthorized, "admin authentication required")
			return
		}
		next(w, r)
	}
}

func (s *Server) handleAdminLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	wantUser, _ := s.store.GetSetting("admin_username")
	wantHash, _ := s.store.GetSetting("admin_password_hash")
	if req.Username != wantUser || bcrypt.CompareHashAndPassword([]byte(wantHash), []byte(req.Password)) != nil {
		writeErr(w, http.StatusUnauthorized, "invalid username or password")
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     "piso_admin",
		Value:    s.signAdminCookie(wantUser),
		Path:     "/",
		HttpOnly: true,
		MaxAge:   86400,
		SameSite: http.SameSiteLaxMode,
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "username": wantUser})
}

func (s *Server) handleAdminLogout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: "piso_admin", Value: "", Path: "/", MaxAge: -1})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAdminOverview(w http.ResponseWriter, r *http.Request) {
	stats, err := s.store.GetStats(s.hub.OnlineCount())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"stats":        stats,
		"network":      s.cfg.Network,
		"online_codes": s.hub.OnlineCodes(),
		"system":       s.sysStats.Collect(s.startedAt),
	})
}

func (s *Server) handleAdminUsers(w http.ResponseWriter, r *http.Request) {
	users, err := s.store.ListUsers(r.URL.Query().Get("q"))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": users})
}

func (s *Server) handleAdminMergeUsers(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req struct {
		TargetUserID int64 `json:"target_user_id"`
		SourceUserID int64 `json:"source_user_id"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := s.store.MergeUsers(req.TargetUserID, req.SourceUserID); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	_ = s.store.RecordUserLog(&db.UserLog{
		UserID:    req.TargetUserID,
		EventType: "merge",
		Source:    "admin",
		Detail:    fmt.Sprintf("Merged profile #%d", req.SourceUserID),
	})
	s.sess.SyncUserFirewall(req.TargetUserID)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAdminUserAction(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/admin/users/")
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		http.NotFound(w, r)
		return
	}
	uid, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid user id")
		return
	}
	action := ""
	if len(parts) > 1 {
		action = parts[1]
	}

	switch {
	case action == "" && r.Method == http.MethodGet:
		u, err := s.store.GetUserByID(uid)
		if errors.Is(err, db.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "user not found")
			return
		}
		bindings, _ := s.store.ListBindingsByUser(uid, false)
		writeJSON(w, http.StatusOK, map[string]any{"user": u, "bindings": bindings})

	case action == "" && (r.Method == http.MethodPatch || r.Method == http.MethodPut):
		var req struct {
			DisplayName string `json:"display_name"`
			Notes       string `json:"notes"`
			IsVIP       bool   `json:"is_vip"`
			MultiDevice bool   `json:"multi_device"`
			UpKbps      int    `json:"up_kbps"`
			DownKbps    int    `json:"down_kbps"`
		}
		if err := decodeJSON(r, &req); err != nil {
			writeErr(w, http.StatusBadRequest, "invalid json")
			return
		}
		if err := s.store.UpdateUserAdmin(uid, req.DisplayName, req.Notes, req.IsVIP, req.MultiDevice, req.UpKbps, req.DownKbps); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		s.sess.SyncUserFirewall(uid)
		u, _ := s.store.GetUserByID(uid)
		writeJSON(w, http.StatusOK, map[string]any{"user": u})

	case action == "time" && r.Method == http.MethodPost:
		var req struct {
			DeltaSeconds int    `json:"delta_seconds"`
			Note         string `json:"note"`
		}
		if err := decodeJSON(r, &req); err != nil {
			writeErr(w, http.StatusBadRequest, "invalid json")
			return
		}
		u, err := s.sess.AdminAdjustTime(uid, req.DeltaSeconds, req.Note)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"user": u})

	case action == "pause" && r.Method == http.MethodPost:
		u, err := s.sess.PauseBy(uid, "admin")
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"user": u})

	case action == "resume" && r.Method == http.MethodPost:
		u, err := s.sess.ResumeBy(uid, "admin")
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"user": u})

	case action == "ban" && r.Method == http.MethodPost:
		var req struct {
			Banned bool `json:"banned"`
		}
		_ = decodeJSON(r, &req)
		u, err := s.sess.AdminSetBanned(uid, req.Banned)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"user": u})

	default:
		writeErr(w, http.StatusMethodNotAllowed, "unsupported action")
	}
}

func (s *Server) handleAdminRates(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		rates, err := s.store.ListRates()
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"rates": rates})
	case http.MethodPost:
		var rate db.Rate
		if err := decodeJSON(r, &rate); err != nil || rate.AmountPHP <= 0 || rate.DurationSeconds <= 0 {
			writeErr(w, http.StatusBadRequest, "valid amount_php and duration_seconds required")
			return
		}
		if err := s.store.UpsertRate(&rate); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"rate": rate})
	default:
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) handleAdminRateDelete(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	id, err := strconv.ParseInt(strings.TrimPrefix(r.URL.Path, "/api/admin/rates/"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid id")
		return
	}
	if err := s.store.DeleteRate(id); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAdminVouchers(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		list, err := s.store.ListVouchers()
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"vouchers": list})
	case http.MethodPost:
		var req struct {
			Count           int    `json:"count"`
			DurationSeconds int    `json:"duration_seconds"`
			AmountPHP       int    `json:"amount_php"`
			PartnerID       *int64 `json:"partner_id"`
			UpKbps          int    `json:"up_kbps"`
			DownKbps        int    `json:"down_kbps"`
			CodeLength      int    `json:"code_length"`
			Prefix          string `json:"prefix"`
		}
		if err := decodeJSON(r, &req); err != nil || req.DurationSeconds <= 0 {
			writeErr(w, http.StatusBadRequest, "duration_seconds required")
			return
		}
		req.Prefix = strings.TrimSpace(req.Prefix)
		batch, list, err := s.store.CreateVoucherBatch(req.Count, req.DurationSeconds, req.AmountPHP, req.UpKbps, req.DownKbps, req.CodeLength, req.Prefix, req.PartnerID)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"batch": batch, "vouchers": list})
	default:
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) handleAdminVoucherDelete(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	id, err := strconv.ParseInt(strings.TrimPrefix(r.URL.Path, "/api/admin/vouchers/"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid id")
		return
	}
	_ = s.store.DeleteVoucher(id)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAdminVoucherBatches(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	list, err := s.store.ListVoucherBatches(r.URL.Query().Get("partner"))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"batches": list})
}

func (s *Server) handleAdminVoucherBatchItem(w http.ResponseWriter, r *http.Request) {
	idStr := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/admin/voucher-batches/"), "/")
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil || id < 0 {
		writeErr(w, http.StatusBadRequest, "invalid batch id")
		return
	}
	switch r.Method {
	case http.MethodGet:
		batch, vouchers, err := s.store.GetVoucherBatch(id)
		if errors.Is(err, db.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "batch not found")
			return
		}
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"batch": batch, "vouchers": vouchers})
	case http.MethodDelete:
		if err := s.store.DeleteVoucherBatch(id); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	default:
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) handleAdminSubvendos(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		list, err := s.store.ListSubvendos()
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		for _, sv := range list {
			sv.Online = s.hub.IsOnline(sv.Code)
		}
		writeJSON(w, http.StatusOK, map[string]any{"subvendos": list})
	case http.MethodPost:
		var sv db.Subvendo
		if err := decodeJSON(r, &sv); err != nil || strings.TrimSpace(sv.Code) == "" || strings.TrimSpace(sv.Name) == "" {
			writeErr(w, http.StatusBadRequest, "name and code required")
			return
		}
		if err := s.store.UpsertSubvendo(&sv); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"subvendo": sv})
	default:
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) handleAdminSubvendoDelete(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	id, err := strconv.ParseInt(strings.TrimPrefix(r.URL.Path, "/api/admin/subvendos/"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid id")
		return
	}
	_ = s.store.DeleteSubvendo(id)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAdminPartners(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		list, err := s.store.ListPartners()
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"partners": list})
	case http.MethodPost:
		var p db.Partner
		if err := decodeJSON(r, &p); err != nil || strings.TrimSpace(p.Name) == "" {
			writeErr(w, http.StatusBadRequest, "partner name required")
			return
		}
		if err := s.store.UpsertPartner(&p); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"partner": p})
	default:
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) handleAdminPartnerDelete(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	id, err := strconv.ParseInt(strings.TrimPrefix(r.URL.Path, "/api/admin/partners/"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid id")
		return
	}
	if err := s.store.DeletePartner(id); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAdminUserLogs(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	uid, _ := strconv.ParseInt(q.Get("user_id"), 10, 64)
	days, _ := strconv.Atoi(q.Get("days"))

	perPage, _ := strconv.Atoi(q.Get("per_page"))
	if perPage <= 0 {
		perPage, _ = strconv.Atoi(q.Get("limit"))
	}
	if perPage <= 0 {
		perPage = 25
	} else if perPage > 200 {
		perPage = 200
	}

	page, _ := strconv.Atoi(q.Get("page"))
	if page < 1 {
		page = 1
	}

	filter := db.UserLogFilter{
		Query:     q.Get("q"),
		EventType: q.Get("event"),
		UserID:    uid,
		Days:      days,
		SortBy:    q.Get("sort"),
		Limit:     perPage,
		Offset:    (page - 1) * perPage,
	}
	logs, total, err := s.store.ListUserLogsPage(filter)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	totalPages := (total + perPage - 1) / perPage
	if totalPages < 1 {
		totalPages = 1
	}
	if total > 0 && page > totalPages {
		page = totalPages
		filter.Offset = (page - 1) * perPage
		logs, total, err = s.store.ListUserLogsPage(filter)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"logs":        logs,
		"total":       total,
		"page":        page,
		"per_page":    perPage,
		"total_pages": totalPages,
	})
}

func (s *Server) handleAdminSalesCards(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	days := 14
	if rawDays := q.Get("days"); rawDays != "" {
		if d, err := strconv.Atoi(rawDays); err == nil {
			days = d
		}
	}
	kindFilter := strings.TrimSpace(q.Get("kind"))
	allCards, err := s.store.ListSalesCards(days)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}

	var sumCoin, sumCoinCount, sumVoucher, sumVoucherCount, sumTotal int
	var sumPartnerShare, sumOwnerNet float64
	var out []*db.SalesCard
	for _, c := range allCards {
		if c.Kind == "coinslot" {
			if c.Code != "" && c.Code != "direct" {
				c.Online = s.hub.IsOnline(c.Code)
			}
			sumCoin += c.TotalPHP
			sumCoinCount += c.TxCount
		} else {
			sumVoucher += c.TotalPHP
			sumVoucherCount += c.TxCount
		}
		sumTotal += c.TotalPHP
		sumPartnerShare += c.PartnerSharePHP
		sumOwnerNet += c.OwnerNetPHP
		if kindFilter == "" || c.Kind == kindFilter {
			out = append(out, c)
		}
	}
	partners, _ := s.store.ListPartners()
	writeJSON(w, http.StatusOK, map[string]any{
		"cards":    out,
		"partners": partners,
		"days":     days,
		"summary": map[string]any{
			"coin_php":          sumCoin,
			"coin_count":        sumCoinCount,
			"voucher_php":       sumVoucher,
			"voucher_count":     sumVoucherCount,
			"total_php":         sumTotal,
			"partner_share_php": sumPartnerShare,
			"owner_net_php":     sumOwnerNet,
		},
	})
}

func (s *Server) handleAdminDailySales(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	days := 30
	if rawDays := q.Get("days"); rawDays != "" {
		if d, err := strconv.Atoi(rawDays); err == nil {
			days = d
		}
	}
	partnerFilter := q.Get("partner")
	sourceFilter := q.Get("source")
	rows, err := s.store.ListDailySalesByPartner(days, partnerFilter, sourceFilter)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	var sumCoin, sumVoucher, sumTotal, sumCoinCount, sumVoucherCount int
	var sumPartnerShare, sumOwnerNet float64
	for _, row := range rows {
		sumCoin += row.CoinPHP
		sumCoinCount += row.CoinCount
		sumVoucher += row.VoucherPHP
		sumVoucherCount += row.VoucherCount
		sumTotal += row.TotalPHP
		sumPartnerShare += row.PartnerSharePHP
		sumOwnerNet += row.OwnerNetPHP
	}
	partners, _ := s.store.ListPartners()
	writeJSON(w, http.StatusOK, map[string]any{
		"rows":     rows,
		"partners": partners,
		"summary": map[string]any{
			"coin_php":          sumCoin,
			"coin_count":        sumCoinCount,
			"voucher_php":       sumVoucher,
			"voucher_count":     sumVoucherCount,
			"total_php":         sumTotal,
			"partner_share_php": sumPartnerShare,
			"owner_net_php":     sumOwnerNet,
		},
	})
}

func (s *Server) handleAdminTransactions(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	days, _ := strconv.Atoi(q.Get("days"))
	salesOnly := q.Get("sales_only") == "1" || q.Get("sales_only") == "true"
	txs, err := s.store.ListTransactionsFiltered(
		limit,
		q.Get("subvendo"),
		q.Get("type"),
		q.Get("partner"),
		q.Get("date"),
		days,
		salesOnly,
	)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"transactions": txs})
}

func (s *Server) handleAdminSettings(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		st, err := s.store.GetAllSettings()
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"settings": st, "config": s.cfg})
	case http.MethodPut:
		var req struct {
			PortalTitle        *string `json:"portal_title"`
			PortalAnnouncement *string `json:"portal_announcement"`
			AllowPause         *string `json:"allow_pause"`
			NewPassword        string  `json:"new_password"`
			DefaultUpKbps      int     `json:"default_up_kbps"`
			DefaultDownKbps    int     `json:"default_down_kbps"`
		}
		if err := decodeJSON(r, &req); err != nil {
			writeErr(w, http.StatusBadRequest, "invalid json")
			return
		}
		if req.PortalTitle != nil || req.PortalAnnouncement != nil || req.AllowPause != nil {
			cur := s.getPortalConfig()
			if req.PortalTitle != nil && strings.TrimSpace(*req.PortalTitle) != "" {
				cur.Title = strings.TrimSpace(*req.PortalTitle)
			}
			if req.PortalAnnouncement != nil {
				cur.Announcement = *req.PortalAnnouncement
			}
			if req.AllowPause != nil && (*req.AllowPause == "true" || *req.AllowPause == "false") {
				cur.AllowPause = *req.AllowPause == "true"
			}
			_, _ = s.savePortalConfig(cur)
		}
		if req.NewPassword != "" {
			hash, err := bcrypt.GenerateFromPassword([]byte(req.NewPassword), bcrypt.DefaultCost)
			if err == nil {
				_ = s.store.SetSetting("admin_password_hash", string(hash))
			}
		}
		if req.DefaultUpKbps > 0 {
			s.cfg.Session.DefaultUpKbps = req.DefaultUpKbps
		}
		if req.DefaultDownKbps > 0 {
			s.cfg.Session.DefaultDownKbps = req.DefaultDownKbps
		}
		if s.cfgPath != "" {
			_ = config.Save(s.cfgPath, s.cfg)
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	default:
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) handleAdminQoS(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{
			"qos":           s.cfg.QoS,
			"presets":       network.AllGamePresets(),
			"sysctl_active": true,
		})
	case http.MethodPut:
		var req config.QoSConfig
		if err := decodeJSON(r, &req); err != nil {
			writeErr(w, http.StatusBadRequest, "invalid json")
			return
		}
		if req.ISPDownMbps <= 0 || req.ISPUpMbps <= 0 {
			writeErr(w, http.StatusBadRequest, "isp_down_mbps and isp_up_mbps must be positive")
			return
		}
		if req.BulkThresholdMB <= 0 {
			req.BulkThresholdMB = 10
		}
		if _, err := network.ParsePortList(req.CustomUDPPorts); err != nil {
			writeErr(w, http.StatusBadRequest, "invalid custom UDP ports: "+err.Error())
			return
		}
		if _, err := network.ParsePortList(req.CustomTCPPorts); err != nil {
			writeErr(w, http.StatusBadRequest, "invalid custom TCP ports: "+err.Error())
			return
		}

		nextCfg := *s.cfg
		nextCfg.QoS = req
		if err := s.net.ApplyQoS(&nextCfg); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		s.cfg.QoS = req
		if s.cfgPath != "" {
			_ = config.Save(s.cfgPath, s.cfg)
		}
		_ = s.sess.RestoreAuthorized()
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "qos": s.cfg.QoS})
	default:
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// --- System Backup & Signed Manual Update ---

func (s *Server) handleAdminSystemStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	_, fp, keyErr := s.upd.LoadPublicKey()
	rollbackLog := ""
	if b, err := os.ReadFile("/var/lib/piso/update-rollback.log"); err == nil {
		rollbackLog = strings.TrimSpace(string(b))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"version":            version.Version,
		"arch":               updater.CurrentArch(),
		"pubkey_configured":  keyErr == nil,
		"pubkey_fingerprint": fp,
		"dev_mode":           s.devMode,
		"last_rollback_log":  rollbackLog,
	})
}

func (s *Server) handleAdminBackupPrepare(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	meta, err := s.upd.CreateBackup(s.store, s.cfgPath)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"backup_id":    meta.BackupID,
		"filename":     meta.Filename,
		"size_bytes":   meta.SizeBytes,
		"download_url": "/api/admin/backup/download/" + meta.BackupID,
	})
}

func (s *Server) handleAdminBackupDownload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/api/admin/backup/download/")
	meta, err := s.upd.MarkBackupDownloaded(strings.TrimSpace(id))
	if err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", meta.Filename))
	http.ServeFile(w, r, meta.FilePath)
}

func (s *Server) handleAdminBackupRestore(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	maxMB := s.cfg.Update.MaxUploadMB
	if maxMB <= 0 {
		maxMB = 64
	}
	r.Body = http.MaxBytesReader(w, r.Body, int64(maxMB+1)*1024*1024)
	file, _, err := r.FormFile("file")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "backup file upload required: "+err.Error())
		return
	}
	defer file.Close()

	var closeFn func() error
	if !s.devMode {
		closeFn = s.store.Close
	}
	if err := s.upd.RestoreBackup(file, s.store, s.cfgPath, closeFn); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "restarting": !s.devMode})
	if !s.devMode && s.triggerRestart != nil {
		go func() {
			time.Sleep(500 * time.Millisecond)
			s.triggerRestart()
		}()
	}
}

func (s *Server) handleAdminUpdateStage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	maxMB := s.cfg.Update.MaxUploadMB
	if maxMB <= 0 {
		maxMB = 64
	}
	r.Body = http.MaxBytesReader(w, r.Body, int64(maxMB+1)*1024*1024)
	file, _, err := r.FormFile("file")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "update file upload required: "+err.Error())
		return
	}
	defer file.Close()

	staged, err := s.upd.StageAndVerify(file, s.cfgPath, s.store)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, staged)
}

func (s *Server) handleAdminUpdateApply(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req struct {
		StageID        string `json:"stage_id"`
		BackupID       string `json:"backup_id"`
		ConfirmedSaved bool   `json:"confirmed_saved"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	if !req.ConfirmedSaved {
		writeErr(w, http.StatusBadRequest, "please confirm you have saved the backup on your device")
		return
	}
	res, err := s.upd.ApplyStagedUpdate(req.StageID, req.BackupID)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
	if res.Restarting && s.triggerRestart != nil {
		go func() {
			time.Sleep(500 * time.Millisecond)
			s.triggerRestart()
		}()
	}
}
