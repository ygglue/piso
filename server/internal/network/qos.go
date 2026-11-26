package network

import (
	"fmt"
	"strconv"
	"strings"

	"piso/server/internal/config"
)

type GamePreset struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	UDPPorts []string `json:"udp_ports"`
	TCPPorts []string `json:"tcp_ports"`
	MaxLen   int      `json:"max_len,omitempty"` // optional packet length guard for high-port games like Roblox
}

var gamePresetOrder = []string{
	"mlbb",
	"codm",
	"wildrift",
	"pubgm",
	"freefire",
	"roblox",
	"valorant",
}

var GamePresets = map[string]GamePreset{
	"mlbb": {
		ID:       "mlbb",
		Name:     "Mobile Legends: Bang Bang",
		UDPPorts: []string{"5000-5221", "5500-5700", "9000-9100", "30000-30200"},
		TCPPorts: []string{"5000-5221", "9000-9100"},
		MaxLen:   1200,
	},
	"codm": {
		ID:       "codm",
		Name:     "Call of Duty Mobile",
		UDPPorts: []string{"7500-7999", "10000-10099", "17000-18000"},
		MaxLen:   1200,
	},
	"wildrift": {
		ID:       "wildrift",
		Name:     "LoL: Wild Rift",
		UDPPorts: []string{"5000-5500"},
		MaxLen:   1200,
	},
	"pubgm": {
		ID:       "pubgm",
		Name:     "PUBG Mobile",
		UDPPorts: []string{"10000-10400", "17500", "20000-20099"},
		MaxLen:   1200,
	},
	"freefire": {
		ID:       "freefire",
		Name:     "Free Fire",
		UDPPorts: []string{"6000-8000", "39698"},
		MaxLen:   1200,
	},
	"roblox": {
		ID:       "roblox",
		Name:     "Roblox",
		UDPPorts: []string{"49152-65535"},
		MaxLen:   512,
	},
	"valorant": {
		ID:       "valorant",
		Name:     "Valorant",
		UDPPorts: []string{"7000-8500"},
		MaxLen:   1200,
	},
}

func AllGamePresets() []GamePreset {
	out := make([]GamePreset, 0, len(gamePresetOrder))
	for _, id := range gamePresetOrder {
		out = append(out, GamePresets[id])
	}
	return out
}

// ParsePortList validates comma-separated single ports (e.g. 3074) or ranges (e.g. 27015-27030).
func ParsePortList(raw string) ([]string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	parts := strings.Split(raw, ",")
	var out []string
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if strings.Contains(p, "-") {
			bounds := strings.Split(p, "-")
			if len(bounds) != 2 {
				return nil, fmt.Errorf("invalid port range %q", p)
			}
			start, err1 := strconv.Atoi(strings.TrimSpace(bounds[0]))
			end, err2 := strconv.Atoi(strings.TrimSpace(bounds[1]))
			if err1 != nil || err2 != nil || start < 1 || end > 65535 || start > end {
				return nil, fmt.Errorf("invalid port range %q", p)
			}
			out = append(out, fmt.Sprintf("%d-%d", start, end))
		} else {
			port, err := strconv.Atoi(p)
			if err != nil || port < 1 || port > 65535 {
				return nil, fmt.Errorf("invalid port %q", p)
			}
			out = append(out, strconv.Itoa(port))
		}
	}
	return out, nil
}

func WANDevice(cfg *config.Config) string {
	if cfg.Network.Mode == "single_nic_vlan" && cfg.Network.WanVlanID > 0 {
		return fmt.Sprintf("%s.%d", cfg.Network.WanIface, cfg.Network.WanVlanID)
	}
	return cfg.Network.WanIface
}

// BuildNFTRuleset generates the complete nftables table `inet piso` including portal rules,
// MSS clamping, general interactive/bulk DSCP classification, and gaming priority rules.
func BuildNFTRuleset(cfg *config.Config) (string, error) {
	customUDP, err := ParsePortList(cfg.QoS.CustomUDPPorts)
	if err != nil {
		return "", fmt.Errorf("custom_udp_ports: %w", err)
	}
	customTCP, err := ParsePortList(cfg.QoS.CustomTCPPorts)
	if err != nil {
		return "", fmt.Errorf("custom_tcp_ports: %w", err)
	}

	lanBr := cfg.Network.LanBridge
	wan := WANDevice(cfg)

	mssRule := ""
	if cfg.QoS.MSSClamping {
		mssRule = "\n\t\ttcp flags syn tcp option maxseg size set rt mtu"
	}

	qosChain := ""
	if cfg.QoS.Enabled {
		bulkMB := cfg.QoS.BulkThresholdMB
		if bulkMB <= 0 {
			bulkMB = 10
		}
		bulkBytes := int64(bulkMB) * 1024 * 1024

		var b strings.Builder
		b.WriteString("\n\tchain qos_mark {\n")
		b.WriteString("\t\ttype filter hook forward priority mangle; policy accept;\n")
		b.WriteString("\t\t# Normalize untrusted client DSCP tags\n")
		b.WriteString("\t\tip dscp set cs0\n")
		b.WriteString("\t\t# Bulk transfer demotion (app updates, 4K streams, torrents -> CS1)\n")
		b.WriteString(fmt.Sprintf("\t\ttcp dport { 80, 443 } ct bytes > %d ip dscp set cs1\n", bulkBytes))
		b.WriteString(fmt.Sprintf("\t\tudp dport 443 ct bytes > %d ip dscp set cs1\n", bulkBytes))
		b.WriteString("\t\ttcp dport 6881-6999 ip dscp set cs1\n")
		b.WriteString("\t\tudp dport 6881-6999 ip dscp set cs1\n")

		if cfg.QoS.InteractiveWebBoost {
			b.WriteString("\t\t# Interactive web & API snappy loading (first 512 KB -> AF41)\n")
			b.WriteString("\t\ttcp dport { 80, 443 } ct bytes < 524288 ip dscp set af41\n")
		}
		b.WriteString("\t\t# VoIP / Video Calls (Messenger, WhatsApp, Discord, Zoom -> AF41)\n")
		b.WriteString("\t\tudp dport { 3478-3481, 19302-19309, 50000-50099 } ip dscp set af41\n")

		b.WriteString("\t\t# Control & Latency-Critical (ICMP, DNS, NTP -> EF)\n")
		b.WriteString("\t\tip protocol icmp ip dscp set ef\n")
		b.WriteString("\t\tudp dport { 53, 123 } ip dscp set ef\n")
		b.WriteString("\t\ttcp dport 53 ip dscp set ef\n")

		for _, id := range cfg.QoS.GamePresets {
			preset, ok := GamePresets[strings.ToLower(strings.TrimSpace(id))]
			if !ok {
				continue
			}
			b.WriteString(fmt.Sprintf("\t\t# Game Preset: %s\n", preset.Name))
			maxLen := preset.MaxLen
			if maxLen <= 0 {
				maxLen = 1200
			}
			if len(preset.UDPPorts) > 0 {
				ports := strings.Join(preset.UDPPorts, ", ")
				b.WriteString(fmt.Sprintf("\t\tudp dport { %s } meta length < %d ct bytes < 52428800 ip dscp set ef\n", ports, maxLen))
				b.WriteString(fmt.Sprintf("\t\tudp sport { %s } meta length < %d ct bytes < 52428800 ip dscp set ef\n", ports, maxLen))
			}
			if len(preset.TCPPorts) > 0 {
				ports := strings.Join(preset.TCPPorts, ", ")
				b.WriteString(fmt.Sprintf("\t\ttcp dport { %s } ct bytes < 52428800 ip dscp set ef\n", ports))
			}
		}

		if len(customUDP) > 0 {
			ports := strings.Join(customUDP, ", ")
			b.WriteString(fmt.Sprintf("\t\tudp dport { %s } meta length < 1200 ct bytes < 52428800 ip dscp set ef\n", ports))
			b.WriteString(fmt.Sprintf("\t\tudp sport { %s } meta length < 1200 ct bytes < 52428800 ip dscp set ef\n", ports))
		}
		if len(customTCP) > 0 {
			ports := strings.Join(customTCP, ", ")
			b.WriteString(fmt.Sprintf("\t\ttcp dport { %s } ct bytes < 52428800 ip dscp set ef\n", ports))
		}
		b.WriteString("\t}\n")
		qosChain = b.String()
	}

	ruleset := fmt.Sprintf(`table inet piso
delete table inet piso

table inet piso {
	set allowed_clients {
		type ipv4_addr . ether_addr
		flags interval
	}
	set subvendo_ips {
		type ipv4_addr
	}

	chain prerouting {
		type nat hook prerouting priority dstnat; policy accept;
		iifname "%s" ip saddr . ether saddr @allowed_clients accept
		iifname "%s" ip saddr @subvendo_ips accept
		iifname "%s" tcp dport 80 redirect to :80
		iifname "%s" udp dport 53 redirect to :53
		iifname "%s" tcp dport 53 redirect to :53
	}

	chain forward {
		type filter hook forward priority filter; policy accept;%s
		ct state established,related accept
		iifname "%s" ip saddr . ether saddr @allowed_clients accept
		iifname "%s" ip saddr @subvendo_ips accept
		iifname "%s" tcp dport 443 reject with tcp reset
		iifname "%s" drop
	}
%s
	chain postrouting {
		type nat hook postrouting priority srcnat; policy accept;
		oifname "%s" masquerade
	}
}
`, lanBr, lanBr, lanBr, lanBr, lanBr, mssRule, lanBr, lanBr, lanBr, lanBr, qosChain, wan)

	return ruleset, nil
}

// BuildInitTCCommands returns the ordered ip/tc commands for CAKE anti-bufferbloat SQM
// on WAN egress, LAN HTB download ceiling + CAKE leaf, and IFB0 upload shaping.
func BuildInitTCCommands(cfg *config.Config, useCake bool) [][]string {
	wan := WANDevice(cfg)
	lanBr := cfg.Network.LanBridge

	downMbps := cfg.QoS.ISPDownMbps
	if downMbps <= 0 {
		downMbps = 100
	}
	upMbps := cfg.QoS.ISPUpMbps
	if upMbps <= 0 {
		upMbps = 100
	}
	downKbit := fmt.Sprintf("%dkbit", downMbps*1000)
	upKbit := fmt.Sprintf("%dkbit", upMbps*1000)

	cmds := [][]string{
		// Clean existing qdiscs/ifb
		{"tc", "qdisc", "del", "dev", wan, "root"},
		{"tc", "qdisc", "del", "dev", lanBr, "root"},
		{"tc", "qdisc", "del", "dev", lanBr, "ingress"},
		{"tc", "qdisc", "del", "dev", "ifb0", "root"},
		{"ip", "link", "add", "ifb0", "type", "ifb"},
		{"ip", "link", "set", "dev", "ifb0", "up"},
	}

	if cfg.QoS.Enabled && useCake {
		// 1. WAN upload anti-bufferbloat SQM with 4-tin diffserv + per-source fairness + ack-filter
		cmds = append(cmds, []string{
			"tc", "qdisc", "replace", "dev", wan, "root", "cake",
			"bandwidth", upKbit, "diffserv4", "dual-srchost", "nat", "wash", "ack-filter", "rtt", "40ms",
		})
	} else {
		cmds = append(cmds, []string{"tc", "qdisc", "replace", "dev", wan, "root", "fq_codel"})
	}

	// 2. LAN download HTB root capped at ISP download speed + fair leaf qdisc
	cmds = append(cmds,
		[]string{"tc", "qdisc", "add", "dev", lanBr, "root", "handle", "1:", "htb", "default", "9999"},
		[]string{"tc", "class", "add", "dev", lanBr, "parent", "1:", "classid", "1:1", "htb", "rate", downKbit, "ceil", downKbit},
		[]string{"tc", "class", "add", "dev", lanBr, "parent", "1:1", "classid", "1:9999", "htb", "rate", downKbit, "ceil", downKbit},
	)
	if cfg.QoS.Enabled && useCake {
		cmds = append(cmds, []string{
			"tc", "qdisc", "add", "dev", lanBr, "parent", "1:9999", "handle", "9999:", "cake",
			"diffserv4", "dual-dsthost", "nat", "rtt", "40ms",
		})
	} else {
		cmds = append(cmds, []string{"tc", "qdisc", "add", "dev", lanBr, "parent", "1:9999", "handle", "9999:", "fq_codel"})
	}

	// 3. Redirect LAN ingress -> ifb0 for per-user upload caps
	cmds = append(cmds,
		[]string{"tc", "qdisc", "add", "dev", lanBr, "handle", "ffff:", "ingress"},
		[]string{"tc", "filter", "add", "dev", lanBr, "parent", "ffff:", "protocol", "ip", "u32", "match", "u32", "0", "0", "action", "mirred", "egress", "redirect", "dev", "ifb0"},
		[]string{"tc", "qdisc", "add", "dev", "ifb0", "root", "handle", "1:", "htb", "default", "9999"},
		[]string{"tc", "class", "add", "dev", "ifb0", "parent", "1:", "classid", "1:1", "htb", "rate", upKbit, "ceil", upKbit},
		[]string{"tc", "class", "add", "dev", "ifb0", "parent", "1:1", "classid", "1:9999", "htb", "rate", upKbit, "ceil", upKbit},
		[]string{"tc", "qdisc", "add", "dev", "ifb0", "parent", "1:9999", "handle", "9999:", "fq_codel"},
	)

	return cmds
}

// SysctlTunings returns general kernel routing, BBR, TCP Fast Open, and conntrack optimizations.
func SysctlTunings() [][2]string {
	return [][2]string{
		{"net.ipv4.ip_forward", "1"},
		{"net.core.default_qdisc", "fq_codel"},
		{"net.ipv4.tcp_congestion_control", "bbr"},
		{"net.ipv4.tcp_fastopen", "3"},
		{"net.ipv4.tcp_mtu_probing", "1"},
		{"net.netfilter.nf_conntrack_max", "131072"},
		{"net.netfilter.nf_conntrack_tcp_timeout_established", "1800"},
		{"net.netfilter.nf_conntrack_udp_timeout", "30"},
		{"net.netfilter.nf_conntrack_udp_timeout_stream", "120"},
		{"net.netfilter.nf_conntrack_tcp_timeout_time_wait", "30"},
		{"net.core.netdev_max_backlog", "4096"},
		{"net.core.somaxconn", "4096"},
		{"net.ipv4.neigh.default.gc_thresh1", "1024"},
		{"net.ipv4.neigh.default.gc_thresh2", "2048"},
		{"net.ipv4.neigh.default.gc_thresh3", "4096"},
	}
}
