package config

import (
	"errors"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

type NetworkConfig struct {
	Mode              string   `yaml:"mode" json:"mode"`
	WanIface          string   `yaml:"wan_iface" json:"wan_iface"`
	WanVlanID         int      `yaml:"wan_vlan_id" json:"wan_vlan_id"`
	LanBridge         string   `yaml:"lan_bridge" json:"lan_bridge"`
	LanVlans          []int    `yaml:"lan_vlans" json:"lan_vlans"`
	LanExtraIfaces    []string `yaml:"lan_extra_ifaces" json:"lan_extra_ifaces"`
	LanGatewayIP      string   `yaml:"lan_gateway_ip" json:"lan_gateway_ip"`
	LanCIDR           string   `yaml:"lan_cidr" json:"lan_cidr"`
	DnsmasqLeasesPath string   `yaml:"dnsmasq_leases_path" json:"dnsmasq_leases_path"`
}

type SessionConfig struct {
	CoinLockTimeoutSec int `yaml:"coin_lock_timeout_sec" json:"coin_lock_timeout_sec"`
	OfflineGraceSec    int `yaml:"offline_grace_sec" json:"offline_grace_sec"`
	DefaultUpKbps      int `yaml:"default_up_kbps" json:"default_up_kbps"`
	DefaultDownKbps    int `yaml:"default_down_kbps" json:"default_down_kbps"`
}

type QoSConfig struct {
	Enabled             bool     `yaml:"enabled" json:"enabled"`
	ISPDownMbps         int      `yaml:"isp_down_mbps" json:"isp_down_mbps"`
	ISPUpMbps           int      `yaml:"isp_up_mbps" json:"isp_up_mbps"`
	BulkThresholdMB     int      `yaml:"bulk_threshold_mb" json:"bulk_threshold_mb"`
	InteractiveWebBoost bool     `yaml:"interactive_web_boost" json:"interactive_web_boost"`
	MSSClamping         bool     `yaml:"mss_clamping" json:"mss_clamping"`
	GamePresets         []string `yaml:"game_presets" json:"game_presets"`
	CustomUDPPorts      string   `yaml:"custom_udp_ports" json:"custom_udp_ports"`
	CustomTCPPorts      string   `yaml:"custom_tcp_ports" json:"custom_tcp_ports"`
}

type UpdateConfig struct {
	PublicKeyPath     string `yaml:"public_key_path" json:"public_key_path"`
	BinaryPath        string `yaml:"binary_path" json:"binary_path"`
	BackupDir         string `yaml:"backup_dir" json:"backup_dir"`
	StagingDir        string `yaml:"staging_dir" json:"staging_dir"`
	PendingMarkerPath string `yaml:"pending_marker_path" json:"pending_marker_path"`
	MaxUploadMB       int    `yaml:"max_upload_mb" json:"max_upload_mb"`
}

type Config struct {
	ListenAddr        string        `yaml:"listen_addr" json:"listen_addr"`
	DBPath            string        `yaml:"db_path" json:"db_path"`
	PortalOverrideDir string        `yaml:"portal_override_dir" json:"portal_override_dir"`
	PortalTitle       string        `yaml:"portal_title" json:"portal_title"`
	Network           NetworkConfig `yaml:"network" json:"network"`
	Session           SessionConfig `yaml:"session" json:"session"`
	QoS               QoSConfig     `yaml:"qos" json:"qos"`
	Update            UpdateConfig  `yaml:"update" json:"update"`
}

// DefaultConfig returns production defaults matching the user's PLDT VLAN router layout.
func DefaultConfig(dev bool) *Config {
	cfg := &Config{
		ListenAddr:        ":80",
		DBPath:            "/var/lib/piso/piso.db",
		PortalOverrideDir: "/etc/piso/portal",
		PortalTitle:       "Piso WiFi",
		Network: NetworkConfig{
			Mode:              "single_nic_vlan",
			WanIface:          "eth0",
			WanVlanID:         0,
			LanBridge:         "br-lan",
			LanVlans:          []int{22, 13},
			LanExtraIfaces:    []string{},
			LanGatewayIP:      "10.0.0.1",
			LanCIDR:           "10.0.0.1/22",
			DnsmasqLeasesPath: "/var/lib/misc/dnsmasq.leases",
		},
		Session: SessionConfig{
			CoinLockTimeoutSec: 60,
			OfflineGraceSec:    45,
			DefaultUpKbps:      5000,
			DefaultDownKbps:    15000,
		},
		QoS: QoSConfig{
			Enabled:             true,
			ISPDownMbps:         100,
			ISPUpMbps:           100,
			BulkThresholdMB:     10,
			InteractiveWebBoost: true,
			MSSClamping:         true,
			GamePresets:         []string{"mlbb", "codm", "wildrift", "pubgm"},
		},
		Update: UpdateConfig{
			PublicKeyPath:     "/etc/piso/update-pub.key",
			BinaryPath:        "/usr/local/bin/pisod",
			BackupDir:         "/var/lib/piso/backups",
			StagingDir:        "/var/lib/piso/updates",
			PendingMarkerPath: "/var/lib/piso/update-pending.json",
			MaxUploadMB:       64,
		},
	}
	if dev {
		cfg.ListenAddr = "127.0.0.1:8080"
		cfg.DBPath = "./data/piso.db"
		cfg.PortalOverrideDir = "./data/portal"
		cfg.Network.DnsmasqLeasesPath = "./data/dnsmasq.leases"
		cfg.Update.PublicKeyPath = "./data/update-pub.key"
		cfg.Update.BinaryPath = "./data/dev-pisod-target"
		cfg.Update.BackupDir = "./data/backups"
		cfg.Update.StagingDir = "./data/updates"
		cfg.Update.PendingMarkerPath = "./data/update-pending.json"
	}
	return cfg
}

// Load reads YAML config from path; if path does not exist, returns defaults (and writes it in dev mode).
func Load(path string, dev bool) (*Config, error) {
	cfg := DefaultConfig(dev)
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return cfg, nil
		}
		return nil, err
	}
	if err := yaml.Unmarshal(data, cfg); err != nil {
		return nil, err
	}
	if cfg.Network.LanBridge == "" {
		cfg.Network.LanBridge = "br-lan"
	}
	if cfg.Network.LanGatewayIP == "" {
		cfg.Network.LanGatewayIP = "10.0.0.1"
	}
	if cfg.Session.CoinLockTimeoutSec <= 0 {
		cfg.Session.CoinLockTimeoutSec = 60
	}
	if cfg.Session.OfflineGraceSec <= 0 {
		cfg.Session.OfflineGraceSec = 45
	}
	if cfg.QoS.ISPDownMbps <= 0 {
		cfg.QoS.ISPDownMbps = 100
	}
	if cfg.QoS.ISPUpMbps <= 0 {
		cfg.QoS.ISPUpMbps = 100
	}
	if cfg.QoS.BulkThresholdMB <= 0 {
		cfg.QoS.BulkThresholdMB = 10
	}
	if cfg.Update.MaxUploadMB <= 0 {
		cfg.Update.MaxUploadMB = 64
	}
	return cfg, nil
}

// Save writes the configuration to disk.
func Save(path string, cfg *Config) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	data, err := yaml.Marshal(cfg)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0644)
}
