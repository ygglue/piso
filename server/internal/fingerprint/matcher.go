package fingerprint

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"piso/server/internal/config"
	"piso/server/internal/db"
	"piso/server/internal/network"
)

type IdentifyInput struct {
	IP          string
	MAC         string
	Hostname    string
	DeviceModel string
	FPHash      string
	TokenCookie string
	TokenLocal  string
	TokenETag   string
}

type IdentifyResult struct {
	User      *db.User `json:"user"`
	MatchTier string   `json:"match_tier"` // exact_mac | token | fingerprint | new
}

type Matcher struct {
	store *db.Store
	net   network.Controller
	cfg   *config.Config
}

func NewMatcher(store *db.Store, net network.Controller, cfg *config.Config) *Matcher {
	return &Matcher{store: store, net: net, cfg: cfg}
}

// IsRandomizedMAC checks bit 0x02 (locally administered bit) of the first MAC octet.
func IsRandomizedMAC(mac string) bool {
	parts := strings.Split(strings.TrimSpace(mac), ":")
	if len(parts) != 6 || len(parts[0]) == 0 {
		return false
	}
	b0, err := strconv.ParseUint(parts[0], 16, 8)
	if err != nil {
		return false
	}
	return (b0 & 0x02) != 0
}

// SharesLast3Octets detects non-WDS repeater / extender OUI translation where the NIC suffix stays identical.
func SharesLast3Octets(macA, macB string) bool {
	a := strings.Split(strings.ToLower(strings.TrimSpace(macA)), ":")
	b := strings.Split(strings.ToLower(strings.TrimSpace(macB)), ":")
	if len(a) != 6 || len(b) != 6 {
		return false
	}
	return a[3] == b[3] && a[4] == b[4] && a[5] == b[5]
}

func isGenericHostname(h string) bool {
	h = strings.ToLower(strings.TrimSpace(h))
	switch h {
	case "", "*", "localhost", "iphone", "android", "galaxy", "redmi", "oppo", "vivo", "realme", "xiaomi", "pocophone":
		return true
	}
	return false
}

func (m *Matcher) effectiveSpeed(u *db.User) (int, int) {
	up := u.UpKbps
	down := u.DownKbps
	if up <= 0 {
		up = m.cfg.Session.DefaultUpKbps
	}
	if down <= 0 {
		down = m.cfg.Session.DefaultDownKbps
	}
	return up, down
}

func (m *Matcher) migrateBinding(u *db.User, input IdentifyInput) error {
	oldBindings, err := m.store.ListBindingsByUser(u.ID, true)
	if err != nil {
		return err
	}
	if !u.MultiDevice {
		for _, b := range oldBindings {
			if !strings.EqualFold(b.MACAddress, input.MAC) {
				_ = m.net.RevokeClient(b.IPAddress, b.MACAddress)
			}
		}
	}
	isRand := IsRandomizedMAC(input.MAC)
	if err := m.store.UpsertBinding(u.ID, input.MAC, input.IP, input.Hostname, isRand, !u.MultiDevice); err != nil {
		return err
	}
	_ = m.store.UpdateUserMetadata(u.ID, input.FPHash, input.DeviceModel, input.Hostname)
	if u.Status == "active" || u.IsVIP {
		up, down := m.effectiveSpeed(u)
		_ = m.net.AllowClient(input.IP, input.MAC, up, down)
	}
	return nil
}

func (m *Matcher) Identify(_ context.Context, input IdentifyInput) (*IdentifyResult, error) {
	input.MAC = db.NormalizeMAC(input.MAC)
	if input.MAC == "" {
		return nil, fmt.Errorf("missing client MAC address")
	}
	if input.Hostname == "" {
		input.Hostname = m.net.LookupHostnameByMAC(input.MAC)
	}

	// Tier 1a: Exact MAC lookup
	if u, b, err := m.store.GetUserByMAC(input.MAC); err == nil {
		ipChanged := b.IPAddress != input.IP && input.IP != ""
		_ = m.store.UpsertBinding(u.ID, input.MAC, input.IP, input.Hostname, IsRandomizedMAC(input.MAC), !u.MultiDevice)
		_ = m.store.UpdateUserMetadata(u.ID, input.FPHash, input.DeviceModel, input.Hostname)
		if (u.Status == "active" || u.IsVIP) && ipChanged {
			if b.IPAddress != "" {
				_ = m.net.RevokeClient(b.IPAddress, input.MAC)
			}
			up, down := m.effectiveSpeed(u)
			_ = m.net.AllowClient(input.IP, input.MAC, up, down)
		}
		refreshed, _ := m.store.GetUserByID(u.ID)
		if refreshed != nil {
			u = refreshed
		}
		return &IdentifyResult{User: u, MatchTier: "exact_mac"}, nil
	}

	// Tier 1b: Exact persistent device token (Cookie -> localStorage -> ETag)
	for _, tok := range []string{input.TokenCookie, input.TokenLocal, input.TokenETag} {
		tok = strings.TrimSpace(tok)
		if tok == "" {
			continue
		}
		if u, err := m.store.GetUserByToken(tok); err == nil {
			if err := m.migrateBinding(u, input); err != nil {
				return nil, err
			}
			refreshed, _ := m.store.GetUserByID(u.ID)
			if refreshed != nil {
				u = refreshed
			}
			return &IdentifyResult{User: u, MatchTier: "token"}, nil
		}
	}

	// Tier 2: Composite hardware/network fingerprint with active-device safety guard
	if input.FPHash != "" {
		candidates, err := m.store.FindUsersByFPHash(input.FPHash)
		if err != nil {
			return nil, err
		}
		isNewRand := IsRandomizedMAC(input.MAC)

		var eligible []*db.User
		for _, cand := range candidates {
			// Must look like MAC randomization or repeater OUI translation
			if !isNewRand && !SharesLast3Octets(input.MAC, cand.CurrentMAC) {
				continue
			}
			eligible = append(eligible, cand)
		}

		// Narrow by non-generic DHCP hostname if available
		if !isGenericHostname(input.Hostname) && len(eligible) > 1 {
			var hostMatched []*db.User
			for _, cand := range eligible {
				if strings.EqualFold(strings.TrimSpace(cand.DHCPHostname), strings.TrimSpace(input.Hostname)) {
					hostMatched = append(hostMatched, cand)
				}
			}
			if len(hostMatched) > 0 {
				eligible = hostMatched
			}
		}

		// Ban enforcement: if single banned match, re-bind so MAC rotation cannot bypass ban
		var banned []*db.User
		for _, cand := range eligible {
			if cand.Status == "banned" {
				banned = append(banned, cand)
			}
		}
		if len(banned) == 1 && len(eligible) == 1 {
			u := banned[0]
			if err := m.migrateBinding(u, input); err != nil {
				return nil, err
			}
			refreshed, _ := m.store.GetUserByID(u.ID)
			if refreshed != nil {
				u = refreshed
			}
			return &IdentifyResult{User: u, MatchTier: "fingerprint"}, nil
		}

		// Safety guard: only migrate active/paused/VIP time if the old MAC is actually offline
		var offlineEligible []*db.User
		for _, cand := range eligible {
			if cand.Status == "banned" {
				continue
			}
			if cand.CurrentMAC != "" && m.net.IsMACOnline(cand.CurrentMAC) {
				continue
			}
			offlineEligible = append(offlineEligible, cand)
		}

		if len(offlineEligible) == 1 {
			u := offlineEligible[0]
			if err := m.migrateBinding(u, input); err != nil {
				return nil, err
			}
			refreshed, _ := m.store.GetUserByID(u.ID)
			if refreshed != nil {
				u = refreshed
			}
			return &IdentifyResult{User: u, MatchTier: "fingerprint"}, nil
		}
	}

	// Tier 3: Auto-create clean profile labeled from hostname / device model / MAC suffix
	displayName := autoLabel(input)
	u := &db.User{
		DisplayName:  displayName,
		DeviceToken:  db.RandomHex(16),
		FPHash:       input.FPHash,
		DeviceModel:  input.DeviceModel,
		DHCPHostname: input.Hostname,
		Status:       "idle",
	}
	if err := m.store.CreateUser(u); err != nil {
		return nil, err
	}
	if err := m.store.UpsertBinding(u.ID, input.MAC, input.IP, input.Hostname, IsRandomizedMAC(input.MAC), true); err != nil {
		return nil, err
	}
	refreshed, _ := m.store.GetUserByID(u.ID)
	if refreshed != nil {
		u = refreshed
	}
	return &IdentifyResult{User: u, MatchTier: "new"}, nil
}

func autoLabel(in IdentifyInput) string {
	if !isGenericHostname(in.Hostname) {
		return in.Hostname
	}
	if strings.TrimSpace(in.DeviceModel) != "" {
		return strings.TrimSpace(in.DeviceModel)
	}
	clean := strings.ReplaceAll(in.MAC, ":", "")
	if len(clean) >= 4 {
		return "Device " + strings.ToUpper(clean[len(clean)-4:])
	}
	return "Device"
}
