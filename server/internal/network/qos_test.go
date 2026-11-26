package network

import (
	"strings"
	"testing"

	"piso/server/internal/config"
)

func TestParsePortList(t *testing.T) {
	valid, err := ParsePortList("3074, 27015-27030 , 5000")
	if err != nil {
		t.Fatalf("expected valid ports, got err: %v", err)
	}
	if len(valid) != 3 || valid[0] != "3074" || valid[1] != "27015-27030" || valid[2] != "5000" {
		t.Fatalf("unexpected parsed ports: %v", valid)
	}

	badInputs := []string{"abc", "70000", "5000-4000", "80; rm -rf /", "1-2-3", "0"}
	for _, bad := range badInputs {
		if _, err := ParsePortList(bad); err == nil {
			t.Fatalf("expected error for invalid port input %q", bad)
		}
	}
}

func TestBuildNFTRuleset(t *testing.T) {
	cfg := config.DefaultConfig(true)
	cfg.QoS.CustomUDPPorts = "27015-27030"
	cfg.QoS.CustomTCPPorts = "3074"

	rules, err := BuildNFTRuleset(cfg)
	if err != nil {
		t.Fatalf("BuildNFTRuleset failed: %v", err)
	}

	expectedSnippets := []string{
		"tcp flags syn tcp option maxseg size set rt mtu",
		"chain qos_mark",
		"ip dscp set cs0",
		"tcp dport { 80, 443 } ct bytes > 10485760 ip dscp set cs1",
		"udp dport 443 ct bytes > 10485760 ip dscp set cs1",
		"tcp dport { 80, 443 } ct bytes < 524288 ip dscp set af41",
		"5000-5221, 5500-5700, 9000-9100, 30000-30200",
		"ip dscp set ef",
		"udp dport { 27015-27030 }",
		"tcp dport { 3074 }",
		`oifname "eth0" masquerade`,
	}
	for _, s := range expectedSnippets {
		if !strings.Contains(rules, s) {
			t.Fatalf("expected ruleset to contain %q\n---\n%s", s, rules)
		}
	}

	// Disabled QoS omits qos_mark chain
	cfg.QoS.Enabled = false
	cfg.QoS.MSSClamping = false
	rulesNoQoS, err := BuildNFTRuleset(cfg)
	if err != nil {
		t.Fatalf("BuildNFTRuleset disabled failed: %v", err)
	}
	if strings.Contains(rulesNoQoS, "chain qos_mark") || strings.Contains(rulesNoQoS, "maxseg") {
		t.Fatalf("expected qos_mark and mss clamp omitted when disabled")
	}
}

func TestBuildInitTCCommands(t *testing.T) {
	cfg := config.DefaultConfig(true)
	cfg.QoS.ISPDownMbps = 200
	cfg.QoS.ISPUpMbps = 50
	cfg.Network.WanIface = "eth0"
	cfg.Network.WanVlanID = 0

	cmds := BuildInitTCCommands(cfg, true)
	joined := make([]string, len(cmds))
	for i, c := range cmds {
		joined[i] = strings.Join(c, " ")
	}
	all := strings.Join(joined, "\n")

	mustContain := []string{
		"tc qdisc replace dev eth0 root cake bandwidth 50000kbit diffserv4 dual-srchost nat wash ack-filter rtt 40ms",
		"tc class add dev br-lan parent 1: classid 1:1 htb rate 200000kbit ceil 200000kbit",
		"tc qdisc add dev br-lan parent 1:9999 handle 9999: cake diffserv4 dual-dsthost nat rtt 40ms",
		"action mirred egress redirect dev ifb0",
		"tc class add dev ifb0 parent 1: classid 1:1 htb rate 50000kbit ceil 50000kbit",
	}
	for _, s := range mustContain {
		if !strings.Contains(all, s) {
			t.Fatalf("expected tc commands to contain %q\n---\n%s", s, all)
		}
	}

	// Tagged WAN VLAN check
	cfg.Network.WanVlanID = 10
	cmdsVlan := BuildInitTCCommands(cfg, true)
	foundVlanCake := false
	for _, c := range cmdsVlan {
		if strings.Contains(strings.Join(c, " "), "dev eth0.10 root cake") {
			foundVlanCake = true
		}
	}
	if !foundVlanCake {
		t.Fatalf("expected WAN cake command on eth0.10")
	}
}
