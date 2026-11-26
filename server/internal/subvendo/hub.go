package subvendo

import (
	"errors"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"piso/server/internal/config"
	"piso/server/internal/db"
	"piso/server/internal/network"
	"piso/server/internal/session"
)

type CoinEvent struct {
	Type             string `json:"type"`
	SubvendoCode     string `json:"subvendo_code"`
	Pesos            int    `json:"pesos"`
	TotalPesos       int    `json:"total_pesos"`
	AddedSeconds     int    `json:"added_seconds"`
	RemainingSeconds int    `json:"remaining_seconds"`
	Status           string `json:"status"`
}

type CoinListener func(userID int64, ev CoinEvent)

type activeLock struct {
	userID     int64
	expiresAt  time.Time
	totalPesos int
}

type connClient struct {
	code   string
	conn   *websocket.Conn
	sendCh chan any
}

type Hub struct {
	store    *db.Store
	sess     *session.Manager
	net      network.Controller
	cfg      *config.Config
	mu       sync.RWMutex
	clients  map[string]*connClient
	locks    map[string]*activeLock
	listener CoinListener
}

func NewHub(store *db.Store, sess *session.Manager, net network.Controller, cfg *config.Config) *Hub {
	h := &Hub{
		store:   store,
		sess:    sess,
		net:     net,
		cfg:     cfg,
		clients: make(map[string]*connClient),
		locks:   make(map[string]*activeLock),
	}
	go h.expiryLoop()
	return h
}

func (h *Hub) SetCoinListener(fn CoinListener) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.listener = fn
}

func (h *Hub) expiryLoop() {
	t := time.NewTicker(1 * time.Second)
	defer t.Stop()
	for range t.C {
		now := time.Now()
		var expired []string
		h.mu.Lock()
		for code, lk := range h.locks {
			if now.After(lk.expiresAt) {
				expired = append(expired, code)
				delete(h.locks, code)
			}
		}
		h.mu.Unlock()
		for _, code := range expired {
			h.sendCommand(code, map[string]any{"cmd": "disable_coin"})
		}
	}
}

func (h *Hub) RegisterWS(code, secret, ip, fw string, rssi int, conn *websocket.Conn) (*connClient, error) {
	sv, err := h.store.GetSubvendoByCode(code)
	if err != nil {
		return nil, errors.New("unknown subvendo code")
	}
	if !sv.Enabled {
		return nil, errors.New("subvendo disabled")
	}
	if sv.Secret != secret {
		return nil, errors.New("invalid subvendo secret")
	}
	_ = h.store.UpdateSubvendoTelemetry(code, ip, fw, rssi)
	_ = h.net.AllowSubvendoIP(ip)

	c := &connClient{
		code:   code,
		conn:   conn,
		sendCh: make(chan any, 16),
	}
	h.mu.Lock()
	if old, ok := h.clients[code]; ok {
		close(old.sendCh)
		_ = old.conn.Close()
	}
	h.clients[code] = c
	h.mu.Unlock()

	// Ensure coinslot starts disabled until a user claims the lock
	h.sendCommand(code, map[string]any{"cmd": "disable_coin"})
	return c, nil
}

func (h *Hub) UnregisterWS(code string, c *connClient) {
	h.mu.Lock()
	if cur, ok := h.clients[code]; ok && cur == c {
		delete(h.clients, code)
		close(c.sendCh)
	}
	delete(h.locks, code)
	h.mu.Unlock()
}

func (c *connClient) WritePump() {
	for msg := range c.sendCh {
		if err := c.conn.WriteJSON(msg); err != nil {
			return
		}
	}
}

func (h *Hub) sendCommand(code string, payload any) {
	h.mu.RLock()
	c := h.clients[code]
	h.mu.RUnlock()
	if c == nil {
		return
	}
	select {
	case c.sendCh <- payload:
	default:
	}
}

func (h *Hub) IsOnline(code string) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	_, ok := h.clients[code]
	return ok
}

func (h *Hub) OnlineCodes() []string {
	h.mu.RLock()
	defer h.mu.RUnlock()
	var out []string
	for code := range h.clients {
		out = append(out, code)
	}
	return out
}

func (h *Hub) OnlineCount() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.clients)
}

func (h *Hub) StartCoinSession(code string, userID int64, allowOfflineDev bool) (int, error) {
	sv, err := h.store.GetSubvendoByCode(code)
	if err != nil || !sv.Enabled {
		return 0, errors.New("subvendo unavailable")
	}
	h.mu.Lock()
	defer h.mu.Unlock()

	if !allowOfflineDev {
		if _, ok := h.clients[code]; !ok {
			return 0, errors.New("subvendo is offline")
		}
	}
	if lk, busy := h.locks[code]; busy && time.Now().Before(lk.expiresAt) && lk.userID != userID {
		return 0, errors.New("another customer is currently inserting coins on this box")
	}
	timeout := time.Duration(h.cfg.Session.CoinLockTimeoutSec) * time.Second
	h.locks[code] = &activeLock{
		userID:    userID,
		expiresAt: time.Now().Add(timeout),
	}
	if c := h.clients[code]; c != nil {
		select {
		case c.sendCh <- map[string]any{"cmd": "enable_coin"}:
		default:
		}
	}
	return h.cfg.Session.CoinLockTimeoutSec, nil
}

func (h *Hub) StopCoinSession(code string, userID int64) {
	h.mu.Lock()
	if lk, ok := h.locks[code]; ok && lk.userID == userID {
		delete(h.locks, code)
	}
	h.mu.Unlock()
	h.sendCommand(code, map[string]any{"cmd": "disable_coin"})
}

func (h *Hub) HandleCoinPulses(code string, pulses int) (*CoinEvent, error) {
	if pulses <= 0 {
		return nil, errors.New("invalid pulse count")
	}
	sv, err := h.store.GetSubvendoByCode(code)
	if err != nil {
		return nil, err
	}

	h.mu.Lock()
	lk, ok := h.locks[code]
	if !ok || time.Now().After(lk.expiresAt) {
		delete(h.locks, code)
		h.mu.Unlock()
		h.sendCommand(code, map[string]any{"cmd": "disable_coin"})
		return nil, errors.New("no active coin session lock")
	}
	userID := lk.userID
	lk.totalPesos += pulses
	lk.expiresAt = time.Now().Add(time.Duration(h.cfg.Session.CoinLockTimeoutSec) * time.Second)
	totalPesos := lk.totalPesos
	listener := h.listener
	h.mu.Unlock()

	u, addedSec, err := h.sess.CreditCoins(userID, &sv.ID, pulses)
	if err != nil {
		return nil, err
	}
	ev := CoinEvent{
		Type:             "coin_received",
		SubvendoCode:     code,
		Pesos:            pulses,
		TotalPesos:       totalPesos,
		AddedSeconds:     addedSec,
		RemainingSeconds: u.RemainingSeconds,
		Status:           u.Status,
	}
	if listener != nil {
		listener(userID, ev)
	}
	return &ev, nil
}
