package network

import "piso/server/internal/config"

type Controller interface {
	Init() error
	ApplyQoS(cfg *config.Config) error
	AllowClient(ip, mac string, upKbps, downKbps int) error
	RevokeClient(ip, mac string) error
	IsMACOnline(mac string) bool
	LookupMACByIP(ip string) (string, error)
	LookupHostnameByMAC(mac string) string
	AllowSubvendoIP(ip string) error
}
