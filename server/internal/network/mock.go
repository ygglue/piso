package network

import (
	"fmt"
	"strings"
	"sync"

	"piso/server/internal/config"
)

type AllowedEntry struct {
	IP       string
	MAC      string
	UpKbps   int
	DownKbps int
}

// MockController simulates nftables, ARP/ip neigh, and dnsmasq leases for --dev mode and tests.
type MockController struct {
	mu          sync.RWMutex
	ipToMAC     map[string]string
	macToHost   map[string]string
	macOnline   map[string]bool
	allowed     map[string]AllowedEntry
	subvendoIPs map[string]bool
	LastQoS     *config.QoSConfig
	Initialized bool
}

func NewMockController() *MockController {
	m := &MockController{
		ipToMAC:     make(map[string]string),
		macToHost:   make(map[string]string),
		macOnline:   make(map[string]bool),
		allowed:     make(map[string]AllowedEntry),
		subvendoIPs: make(map[string]bool),
	}
	// Seed localhost dev client so opening http://127.0.0.1:8080 works out of the box.
	m.SetClient("127.0.0.1", "02:aa:bb:cc:dd:01", "Dev-Phone", true)
	return m
}

func (m *MockController) Init() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Initialized = true
	return nil
}

func (m *MockController) ApplyQoS(cfg *config.Config) error {
	if _, err := BuildNFTRuleset(cfg); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := cfg.QoS
	m.LastQoS = &cp
	return nil
}

func (m *MockController) SetClient(ip, mac, hostname string, online bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	mac = strings.ToLower(strings.TrimSpace(mac))
	m.ipToMAC[ip] = mac
	if hostname != "" {
		m.macToHost[mac] = hostname
	}
	m.macOnline[mac] = online
}

func (m *MockController) SetMACOnline(mac string, online bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.macOnline[strings.ToLower(strings.TrimSpace(mac))] = online
}

func (m *MockController) IsAllowed(ip, mac string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	key := ip + "|" + strings.ToLower(strings.TrimSpace(mac))
	_, ok := m.allowed[key]
	return ok
}

func (m *MockController) IsMACAllowed(mac string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	mac = strings.ToLower(strings.TrimSpace(mac))
	for _, e := range m.allowed {
		if e.MAC == mac {
			return true
		}
	}
	return false
}

func (m *MockController) AllowClient(ip, mac string, upKbps, downKbps int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	mac = strings.ToLower(strings.TrimSpace(mac))
	m.allowed[ip+"|"+mac] = AllowedEntry{IP: ip, MAC: mac, UpKbps: upKbps, DownKbps: downKbps}
	return nil
}

func (m *MockController) RevokeClient(ip, mac string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	mac = strings.ToLower(strings.TrimSpace(mac))
	if ip == "" {
		for k, e := range m.allowed {
			if e.MAC == mac {
				delete(m.allowed, k)
			}
		}
		return nil
	}
	delete(m.allowed, ip+"|"+mac)
	return nil
}

func (m *MockController) IsMACOnline(mac string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.macOnline[strings.ToLower(strings.TrimSpace(mac))]
}

func (m *MockController) LookupMACByIP(ip string) (string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	mac, ok := m.ipToMAC[ip]
	if !ok {
		return "", fmt.Errorf("no mock mac for %s", ip)
	}
	return mac, nil
}

func (m *MockController) LookupHostnameByMAC(mac string) string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.macToHost[strings.ToLower(strings.TrimSpace(mac))]
}

func (m *MockController) AllowSubvendoIP(ip string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.subvendoIPs[ip] = true
	return nil
}
