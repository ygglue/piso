package session

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"

	"piso/server/internal/config"
	"piso/server/internal/db"
	"piso/server/internal/network"
)

type UpdateListener func(user *db.User)

type Manager struct {
	store     *db.Store
	net       network.Controller
	cfg       *config.Config
	mu        sync.RWMutex
	listeners map[int64][]chan *db.User
}

func NewManager(store *db.Store, net network.Controller, cfg *config.Config) *Manager {
	return &Manager{
		store:     store,
		net:       net,
		cfg:       cfg,
		listeners: make(map[int64][]chan *db.User),
	}
}

func (m *Manager) Subscribe(userID int64) (chan *db.User, func()) {
	ch := make(chan *db.User, 8)
	m.mu.Lock()
	m.listeners[userID] = append(m.listeners[userID], ch)
	m.mu.Unlock()

	cancel := func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		list := m.listeners[userID]
		for i, c := range list {
			if c == ch {
				m.listeners[userID] = append(list[:i], list[i+1:]...)
				close(ch)
				break
			}
		}
		if len(m.listeners[userID]) == 0 {
			delete(m.listeners, userID)
		}
	}
	return ch, cancel
}

func (m *Manager) notifyUser(userID int64) {
	u, err := m.store.GetUserByID(userID)
	if err != nil {
		return
	}
	m.mu.RLock()
	chans := append([]chan *db.User(nil), m.listeners[userID]...)
	m.mu.RUnlock()
	for _, ch := range chans {
		select {
		case ch <- u:
		default:
		}
	}
}

// RestoreAuthorized reapplies nftables allow rules for active/VIP users on startup (brownout resilience).
func (m *Manager) RestoreAuthorized() error {
	users, err := m.store.ListAuthorizedUsers()
	if err != nil {
		return err
	}
	for _, u := range users {
		if u.Status == "banned" {
			continue
		}
		if !u.IsVIP && u.RemainingSeconds <= 0 {
			_ = m.store.SetUserStatusAndTime(u.ID, "idle", 0)
			continue
		}
		bindings, err := m.store.ListBindingsByUser(u.ID, true)
		if err != nil {
			continue
		}
		up, down := m.effectiveSpeed(u, 0, 0)
		for _, b := range bindings {
			if b.IPAddress != "" && b.MACAddress != "" {
				_ = m.net.AllowClient(b.IPAddress, b.MACAddress, up, down)
			}
		}
	}
	return nil
}

func (m *Manager) RunTicker(ctx context.Context) {
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.TickOnce()
		}
	}
}

func (m *Manager) TickOnce() {
	expired, err := m.store.TickActiveUsers()
	if err != nil {
		return
	}
	for _, uid := range expired {
		bindings, _ := m.store.ListBindingsByUser(uid, true)
		for _, b := range bindings {
			_ = m.net.RevokeClient(b.IPAddress, b.MACAddress)
		}
		m.notifyUser(uid)
	}
	// Push periodic countdown sync to any connected portal WebSockets
	m.mu.RLock()
	var activeSubs []int64
	for uid := range m.listeners {
		activeSubs = append(activeSubs, uid)
	}
	m.mu.RUnlock()
	for _, uid := range activeSubs {
		m.notifyUser(uid)
	}
}

func (m *Manager) effectiveSpeed(u *db.User, rateUp, rateDown int) (int, int) {
	up := u.UpKbps
	down := u.DownKbps
	if up <= 0 {
		up = rateUp
	}
	if down <= 0 {
		down = rateDown
	}
	if up <= 0 {
		up = m.cfg.Session.DefaultUpKbps
	}
	if down <= 0 {
		down = m.cfg.Session.DefaultDownKbps
	}
	return up, down
}

func (m *Manager) allowUserBindings(u *db.User, rateUp, rateDown int) {
	bindings, err := m.store.ListBindingsByUser(u.ID, true)
	if err != nil {
		return
	}
	up, down := m.effectiveSpeed(u, rateUp, rateDown)
	for _, b := range bindings {
		if b.IPAddress != "" && b.MACAddress != "" {
			_ = m.net.AllowClient(b.IPAddress, b.MACAddress, up, down)
		}
	}
}

func (m *Manager) revokeUserBindings(userID int64) {
	bindings, err := m.store.ListBindingsByUser(userID, false)
	if err != nil {
		return
	}
	for _, b := range bindings {
		_ = m.net.RevokeClient(b.IPAddress, b.MACAddress)
	}
}

func (m *Manager) CalculateCoinSeconds(pesos int) (seconds, upKbps, downKbps int, err error) {
	if pesos <= 0 {
		return 0, 0, 0, errors.New("pesos must be positive")
	}
	rates, err := m.store.ListRates()
	if err != nil {
		return 0, 0, 0, err
	}
	if len(rates) == 0 {
		return pesos * 600, m.cfg.Session.DefaultUpKbps, m.cfg.Session.DefaultDownKbps, nil
	}
	// Exact match check first
	for _, r := range rates {
		if r.AmountPHP == pesos {
			return r.DurationSeconds, r.UpKbps, r.DownKbps, nil
		}
	}
	// Greedy breakdown by largest rate <= remaining
	sort.Slice(rates, func(i, j int) bool { return rates[i].AmountPHP > rates[j].AmountPHP })
	rem := pesos
	for _, r := range rates {
		if r.AmountPHP <= 0 {
			continue
		}
		for rem >= r.AmountPHP {
			seconds += r.DurationSeconds
			if r.UpKbps > upKbps {
				upKbps = r.UpKbps
			}
			if r.DownKbps > downKbps {
				downKbps = r.DownKbps
			}
			rem -= r.AmountPHP
		}
	}
	if rem > 0 {
		smallest := rates[len(rates)-1]
		seconds += (rem * smallest.DurationSeconds) / smallest.AmountPHP
	}
	return seconds, upKbps, downKbps, nil
}

func (m *Manager) CreditCoins(userID int64, subvendoID *int64, pesos int) (*db.User, int, error) {
	u, err := m.store.GetUserByID(userID)
	if err != nil {
		return nil, 0, err
	}
	if u.Status == "banned" {
		return nil, 0, errors.New("user is banned")
	}
	sec, rUp, rDown, err := m.CalculateCoinSeconds(pesos)
	if err != nil {
		return nil, 0, err
	}
	if err := m.store.AddUserSpentAndTime(userID, pesos, sec, "active"); err != nil {
		return nil, 0, err
	}
	_ = m.store.RecordTransaction(&db.Transaction{
		UserID:       userID,
		SubvendoID:   subvendoID,
		Type:         "coin",
		AmountPHP:    pesos,
		SecondsDelta: sec,
		Note:         fmt.Sprintf("Inserted ₱%d", pesos),
	})
	u, err = m.store.GetUserByID(userID)
	if err != nil {
		return nil, sec, err
	}
	m.allowUserBindings(u, rUp, rDown)
	m.notifyUser(userID)
	return u, sec, nil
}

func (m *Manager) RedeemVoucher(userID int64, code string) (*db.User, *db.Voucher, error) {
	u, err := m.store.GetUserByID(userID)
	if err != nil {
		return nil, nil, err
	}
	if u.Status == "banned" {
		return nil, nil, errors.New("user is banned")
	}
	v, err := m.store.RedeemVoucher(code, userID)
	if err != nil {
		return nil, nil, err
	}
	if err := m.store.AddUserSpentAndTime(userID, 0, v.DurationSeconds, "active"); err != nil {
		return nil, nil, err
	}
	_ = m.store.RecordTransaction(&db.Transaction{
		UserID:       userID,
		Type:         "voucher",
		AmountPHP:    0,
		SecondsDelta: v.DurationSeconds,
		Note:         "Voucher " + v.Code,
	})
	u, err = m.store.GetUserByID(userID)
	if err != nil {
		return nil, v, err
	}
	m.allowUserBindings(u, v.UpKbps, v.DownKbps)
	m.notifyUser(userID)
	return u, v, nil
}

func (m *Manager) Pause(userID int64) (*db.User, error) {
	u, err := m.store.GetUserByID(userID)
	if err != nil {
		return nil, err
	}
	if u.Status != "active" || u.RemainingSeconds <= 0 {
		return u, nil
	}
	if err := m.store.SetUserStatusAndTime(userID, "paused", u.RemainingSeconds); err != nil {
		return nil, err
	}
	m.revokeUserBindings(userID)
	u, _ = m.store.GetUserByID(userID)
	m.notifyUser(userID)
	return u, nil
}

func (m *Manager) Resume(userID int64) (*db.User, error) {
	u, err := m.store.GetUserByID(userID)
	if err != nil {
		return nil, err
	}
	if u.Status == "banned" {
		return nil, errors.New("user is banned")
	}
	if u.RemainingSeconds <= 0 && !u.IsVIP {
		return nil, errors.New("no remaining time")
	}
	if err := m.store.SetUserStatusAndTime(userID, "active", u.RemainingSeconds); err != nil {
		return nil, err
	}
	u, _ = m.store.GetUserByID(userID)
	m.allowUserBindings(u, 0, 0)
	m.notifyUser(userID)
	return u, nil
}

func (m *Manager) AdminAdjustTime(userID int64, deltaSeconds int, note string) (*db.User, error) {
	u, err := m.store.GetUserByID(userID)
	if err != nil {
		return nil, err
	}
	newRem := u.RemainingSeconds + deltaSeconds
	if newRem < 0 {
		newRem = 0
	}
	newStatus := u.Status
	if u.Status != "banned" {
		if newRem > 0 {
			if newStatus == "idle" {
				newStatus = "active"
			}
		} else if !u.IsVIP {
			newStatus = "idle"
		}
	}
	if err := m.store.SetUserStatusAndTime(userID, newStatus, newRem); err != nil {
		return nil, err
	}
	txType := "admin_grant"
	if deltaSeconds < 0 {
		txType = "admin_deduct"
	}
	_ = m.store.RecordTransaction(&db.Transaction{
		UserID:       userID,
		Type:         txType,
		SecondsDelta: deltaSeconds,
		Note:         note,
	})
	u, _ = m.store.GetUserByID(userID)
	if u.Status == "active" || u.IsVIP {
		m.allowUserBindings(u, 0, 0)
	} else {
		m.revokeUserBindings(userID)
	}
	m.notifyUser(userID)
	return u, nil
}

func (m *Manager) AdminSetBanned(userID int64, banned bool) (*db.User, error) {
	u, err := m.store.GetUserByID(userID)
	if err != nil {
		return nil, err
	}
	status := "idle"
	if banned {
		status = "banned"
	} else if u.RemainingSeconds > 0 {
		status = "paused"
	}
	if err := m.store.SetUserStatusAndTime(userID, status, u.RemainingSeconds); err != nil {
		return nil, err
	}
	if banned {
		m.revokeUserBindings(userID)
	}
	u, _ = m.store.GetUserByID(userID)
	m.notifyUser(userID)
	return u, nil
}

func (m *Manager) SyncUserFirewall(userID int64) {
	u, err := m.store.GetUserByID(userID)
	if err != nil {
		return
	}
	if u.Status == "banned" {
		m.revokeUserBindings(userID)
		return
	}
	if u.Status == "active" || u.IsVIP {
		m.allowUserBindings(u, 0, 0)
	} else {
		m.revokeUserBindings(userID)
	}
	m.notifyUser(userID)
}
