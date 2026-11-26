package network

import (
	"bufio"
	"bytes"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strings"
	"sync"

	"piso/server/internal/config"
)

type LinuxController struct {
	cfg *config.Config
	mu  sync.Mutex
}

func NewLinuxController(cfg *config.Config) *LinuxController {
	return &LinuxController{cfg: cfg}
}

func (l *LinuxController) Init() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.initLocked()
}

func (l *LinuxController) ApplyQoS(cfg *config.Config) error {
	if _, err := BuildNFTRuleset(cfg); err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.cfg = cfg
	return l.initLocked()
}

func (l *LinuxController) initLocked() error {
	for _, mod := range []string{"ifb", "sch_cake", "tcp_bbr"} {
		_ = exec.Command("modprobe", mod).Run()
	}

	for _, kv := range SysctlTunings() {
		_ = exec.Command("sysctl", "-w", kv[0]+"="+kv[1]).Run()
	}

	ruleset, err := BuildNFTRuleset(l.cfg)
	if err != nil {
		return err
	}
	cmd := exec.Command("nft", "-f", "-")
	cmd.Stdin = strings.NewReader(ruleset)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("nft init: %w (%s)", err, string(out))
	}

	if err := l.runTCPlan(true); err != nil && l.cfg.QoS.Enabled {
		// Graceful fallback if sch_cake is unavailable in kernel
		_ = l.runTCPlan(false)
	}
	return nil
}

func (l *LinuxController) runTCPlan(useCake bool) error {
	cmds := BuildInitTCCommands(l.cfg, useCake)
	for _, args := range cmds {
		out, err := exec.Command(args[0], args[1:]...).CombinedOutput()
		if err != nil {
			// Ignore cleanup "del" errors when qdiscs don't exist yet, or "ifb0" already exists
			if (len(args) >= 3 && args[2] == "del") || (args[0] == "ip" && args[2] == "add") {
				continue
			}
			if useCake && strings.Contains(strings.Join(args, " "), "cake") {
				return fmt.Errorf("cake tc failed: %w (%s)", err, string(out))
			}
		}
	}
	return nil
}

func (l *LinuxController) AllowClient(ip, mac string, upKbps, downKbps int) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if net.ParseIP(ip) == nil || mac == "" {
		return fmt.Errorf("invalid client ip/mac: %s / %s", ip, mac)
	}
	elem := fmt.Sprintf("{ %s . %s }", ip, strings.ToLower(mac))
	_ = exec.Command("nft", "delete", "element", "inet", "piso", "allowed_clients", elem).Run()
	if out, err := exec.Command("nft", "add", "element", "inet", "piso", "allowed_clients", elem).CombinedOutput(); err != nil {
		return fmt.Errorf("nft allow %s: %w (%s)", elem, err, string(out))
	}
	l.applyClientTC(ip, upKbps, downKbps)
	return nil
}

func (l *LinuxController) RevokeClient(ip, mac string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if ip == "" || mac == "" {
		return nil
	}
	elem := fmt.Sprintf("{ %s . %s }", ip, strings.ToLower(mac))
	_ = exec.Command("nft", "delete", "element", "inet", "piso", "allowed_clients", elem).Run()
	l.removeClientTC(ip)
	return nil
}

func (l *LinuxController) AllowSubvendoIP(ip string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if net.ParseIP(ip) == nil {
		return nil
	}
	elem := fmt.Sprintf("{ %s }", ip)
	_ = exec.Command("nft", "add", "element", "inet", "piso", "subvendo_ips", elem).Run()
	return nil
}

func ipClassNum(ip string) int {
	parsed := net.ParseIP(ip).To4()
	if parsed == nil {
		return 100
	}
	id := (int(parsed[2])<<8 | int(parsed[3])) & 0x0FFF
	if id < 10 {
		id += 10
	}
	if id == 0x9999 {
		id = 0x9998
	}
	return id
}

func ipClassID(ip string) string {
	return fmt.Sprintf("%x", ipClassNum(ip))
}

func (l *LinuxController) applyClientTC(ip string, upKbps, downKbps int) {
	lanBr := l.cfg.Network.LanBridge
	cid := ipClassID(ip)
	prio := fmt.Sprintf("%d", ipClassNum(ip))
	l.removeClientTC(ip)

	if downKbps > 0 {
		rate := fmt.Sprintf("%dkbit", downKbps)
		_ = exec.Command("tc", "class", "add", "dev", lanBr, "parent", "1:1", "classid", "1:"+cid, "htb", "rate", rate, "ceil", rate).Run()
		_ = exec.Command("tc", "qdisc", "add", "dev", lanBr, "parent", "1:"+cid, "handle", cid+":", "fq_codel").Run()
		_ = exec.Command("tc", "filter", "add", "dev", lanBr, "protocol", "ip", "parent", "1:0", "prio", prio, "u32", "match", "ip", "dst", ip+"/32", "flowid", "1:"+cid).Run()
	}

	if upKbps > 0 {
		rate := fmt.Sprintf("%dkbit", upKbps)
		_ = exec.Command("tc", "class", "add", "dev", "ifb0", "parent", "1:1", "classid", "1:"+cid, "htb", "rate", rate, "ceil", rate).Run()
		_ = exec.Command("tc", "qdisc", "add", "dev", "ifb0", "parent", "1:"+cid, "handle", cid+":", "fq_codel").Run()
		_ = exec.Command("tc", "filter", "add", "dev", "ifb0", "protocol", "ip", "parent", "1:0", "prio", prio, "u32", "match", "ip", "src", ip+"/32", "flowid", "1:"+cid).Run()
	}
}

func (l *LinuxController) removeClientTC(ip string) {
	lanBr := l.cfg.Network.LanBridge
	cid := ipClassID(ip)
	prio := fmt.Sprintf("%d", ipClassNum(ip))

	_ = exec.Command("tc", "filter", "del", "dev", lanBr, "parent", "1:0", "prio", prio).Run()
	_ = exec.Command("tc", "qdisc", "del", "dev", lanBr, "parent", "1:"+cid).Run()
	_ = exec.Command("tc", "class", "del", "dev", lanBr, "classid", "1:"+cid).Run()

	_ = exec.Command("tc", "filter", "del", "dev", "ifb0", "parent", "1:0", "prio", prio).Run()
	_ = exec.Command("tc", "qdisc", "del", "dev", "ifb0", "parent", "1:"+cid).Run()
	_ = exec.Command("tc", "class", "del", "dev", "ifb0", "classid", "1:"+cid).Run()
}

func (l *LinuxController) LookupMACByIP(ip string) (string, error) {
	out, err := exec.Command("ip", "neigh", "show", ip).Output()
	if err == nil {
		fields := strings.Fields(string(out))
		for i, f := range fields {
			if f == "lladdr" && i+1 < len(fields) {
				return strings.ToLower(fields[i+1]), nil
			}
		}
	}
	data, err := os.ReadFile("/proc/net/arp")
	if err != nil {
		return "", err
	}
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Scan()
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) >= 4 && fields[0] == ip && fields[3] != "00:00:00:00:00:00" {
			return strings.ToLower(fields[3]), nil
		}
	}
	return "", fmt.Errorf("mac not found for ip %s", ip)
}

func (l *LinuxController) IsMACOnline(mac string) bool {
	mac = strings.ToLower(strings.TrimSpace(mac))
	if mac == "" {
		return false
	}
	out, err := exec.Command("ip", "neigh", "show").Output()
	if err != nil {
		return false
	}
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		line := strings.ToLower(sc.Text())
		if !strings.Contains(line, mac) {
			continue
		}
		if strings.Contains(line, "reachable") || strings.Contains(line, "delay") || strings.Contains(line, "probe") {
			return true
		}
	}
	return false
}

func (l *LinuxController) LookupHostnameByMAC(mac string) string {
	mac = strings.ToLower(strings.TrimSpace(mac))
	if mac == "" {
		return ""
	}
	data, err := os.ReadFile(l.cfg.Network.DnsmasqLeasesPath)
	if err != nil {
		return ""
	}
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) >= 4 && strings.ToLower(fields[1]) == mac && fields[3] != "*" {
			return fields[3]
		}
	}
	return ""
}
