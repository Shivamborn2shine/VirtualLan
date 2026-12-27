package netinfo

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"os/exec"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// InterfaceInfo describes a local active IPv4 network interface.
type InterfaceInfo struct {
	Name          string `json:"name"`
	IPv4          string `json:"ipv4"`
	Broadcast     string `json:"broadcast"`
	SubnetMask    string `json:"subnetMask"`
	CIDR          string `json:"cidr"`
	LinkType      string `json:"linkType"` // ethernet | wifi | hotspot | virtual
	LinkSpeedMbps int    `json:"linkSpeedMbps"`
	PriorityScore int    `json:"priorityScore"`
}

// WifiInfo holds Windows Wi-Fi radio telemetry parsed from netsh.
type WifiInfo struct {
	SSID      string `json:"ssid"`
	RadioType string `json:"radioType"`
	Band      string `json:"band"`
	SignalPct int    `json:"signalPct"`
	RxMbps    int    `json:"rxMbps"`
	TxMbps    int    `json:"txMbps"`
	State     string `json:"state"`
}

// LocalNetInfo summarizes all local network telemetry.
type LocalNetInfo struct {
	Interfaces       []InterfaceInfo `json:"interfaces"`
	Wifi             *WifiInfo       `json:"wifi,omitempty"`
	PrimaryIP        string          `json:"primaryIP"`
	PrimaryLinkLabel string          `json:"primaryLinkLabel"`
	PrimarySpeedMbps int             `json:"primarySpeedMbps"`
	UpdatedAt        string          `json:"updatedAt"`
}

// Collector periodically gathers local interface and Wi-Fi telemetry.
type Collector struct {
	mu      sync.RWMutex
	current LocalNetInfo
	stopCh  chan struct{}
}

// NewCollector starts a Collector and performs an immediate initial scan.
func NewCollector() *Collector {
	c := &Collector{
		stopCh: make(chan struct{}),
	}
	c.refresh()
	go c.loop()
	return c
}

// Close stops background telemetry polling.
func (c *Collector) Close() {
	select {
	case <-c.stopCh:
	default:
		close(c.stopCh)
	}
}

// Get returns the latest cached network snapshot in <1ms.
func (c *Collector) Get() LocalNetInfo {
	c.mu.RLock()
	defer c.mu.RUnlock()
	cp := c.current
	if c.current.Interfaces != nil {
		cp.Interfaces = make([]InterfaceInfo, len(c.current.Interfaces))
		copy(cp.Interfaces, c.current.Interfaces)
	}
	if c.current.Wifi != nil {
		w := *c.current.Wifi
		cp.Wifi = &w
	}
	return cp
}

// SameSubnet returns true if peerIP belongs to the subnet of any non-virtual local interface.
func (c *Collector) SameSubnet(peerIP string) bool {
	target := net.ParseIP(peerIP).To4()
	if target == nil {
		return false
	}
	snap := c.Get()
	for _, iface := range snap.Interfaces {
		if iface.LinkType == "virtual" {
			continue
		}
		_, ipNet, err := net.ParseCIDR(iface.CIDR)
		if err != nil {
			continue
		}
		if ipNet.Contains(target) {
			return true
		}
	}
	return false
}

// BroadcastAddrs returns directed broadcast addresses for all non-virtual active IPv4 interfaces.
func (c *Collector) BroadcastAddrs() []string {
	snap := c.Get()
	seen := make(map[string]bool)
	var out []string
	for _, iface := range snap.Interfaces {
		if iface.LinkType == "virtual" || iface.Broadcast == "" {
			continue
		}
		if !seen[iface.Broadcast] {
			seen[iface.Broadcast] = true
			out = append(out, iface.Broadcast)
		}
	}
	return out
}

// NonVirtualIPs returns all active non-virtual IPv4 addresses.
func (c *Collector) NonVirtualIPs() []string {
	snap := c.Get()
	out := make([]string, 0, len(snap.Interfaces))
	for _, iface := range snap.Interfaces {
		if iface.LinkType == "virtual" {
			continue
		}
		out = append(out, iface.IPv4)
	}
	if len(out) == 0 && len(snap.Interfaces) > 0 {
		out = append(out, snap.Interfaces[0].IPv4)
	}
	return out
}

func (c *Collector) loop() {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-c.stopCh:
			return
		case <-ticker.C:
			c.refresh()
		}
	}
}

func (c *Collector) refresh() {
	wifi := queryWindowsWifi()
	ifaces := enumerateInterfaces(wifi)

	primaryIP := "127.0.0.1"
	primaryLabel := "Local Loopback"
	primarySpeed := 0

	if len(ifaces) > 0 {
		best := ifaces[0]
		primaryIP = best.IPv4
		primarySpeed = best.LinkSpeedMbps
		switch best.LinkType {
		case "ethernet":
			if best.LinkSpeedMbps > 0 {
				primaryLabel = fmt.Sprintf("Ethernet • %d Mbps", best.LinkSpeedMbps)
			} else {
				primaryLabel = "Ethernet LAN"
			}
		case "wifi":
			if wifi != nil && wifi.SSID != "" {
				parts := []string{friendlyRadio(wifi.RadioType)}
				if wifi.Band != "" {
					parts = append(parts, wifi.Band)
				}
				if wifi.RxMbps > 0 {
					parts = append(parts, fmt.Sprintf("%d Mbps", wifi.RxMbps))
				}
				if wifi.SignalPct > 0 {
					parts = append(parts, fmt.Sprintf("%d%%", wifi.SignalPct))
				}
				primaryLabel = strings.Join(parts, " • ")
			} else {
				primaryLabel = "Wi-Fi"
			}
		case "hotspot":
			primaryLabel = "Wi-Fi Direct / Hotspot"
		default:
			primaryLabel = best.Name
		}
	}

	info := LocalNetInfo{
		Interfaces:       ifaces,
		Wifi:             wifi,
		PrimaryIP:        primaryIP,
		PrimaryLinkLabel: primaryLabel,
		PrimarySpeedMbps: primarySpeed,
		UpdatedAt:        time.Now().Format(time.RFC3339),
	}

	c.mu.Lock()
	c.current = info
	c.mu.Unlock()
}

func enumerateInterfaces(wifi *WifiInfo) []InterfaceInfo {
	netIfs, err := net.Interfaces()
	if err != nil {
		return []InterfaceInfo{}
	}

	result := make([]InterfaceInfo, 0)
	for _, nif := range netIfs {
		if nif.Flags&net.FlagUp == 0 || nif.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := nif.Addrs()
		if err != nil {
			continue
		}
		linkType, score := classifyInterface(nif.Name)
		speed := 0
		if linkType == "wifi" && wifi != nil {
			if wifi.RxMbps > 0 {
				speed = wifi.RxMbps
			} else if wifi.TxMbps > 0 {
				speed = wifi.TxMbps
			}
		}

		for _, addr := range addrs {
			ipNet, ok := addr.(*net.IPNet)
			if !ok {
				continue
			}
			ip4 := ipNet.IP.To4()
			if ip4 == nil || ip4.IsLoopback() || ip4.IsLinkLocalUnicast() {
				continue
			}
			mask := ipNet.Mask
			if len(mask) != 4 {
				continue
			}
			bcast := make(net.IP, 4)
			for i := 0; i < 4; i++ {
				bcast[i] = ip4[i] | ^mask[i]
			}
			result = append(result, InterfaceInfo{
				Name:          nif.Name,
				IPv4:          ip4.String(),
				Broadcast:     bcast.String(),
				SubnetMask:    net.IP(mask).String(),
				CIDR:          ipNet.String(),
				LinkType:      linkType,
				LinkSpeedMbps: speed,
				PriorityScore: score,
			})
		}
	}

	sort.Slice(result, func(i, j int) bool {
		if result[i].PriorityScore != result[j].PriorityScore {
			return result[i].PriorityScore > result[j].PriorityScore
		}
		return result[i].IPv4 < result[j].IPv4
	})
	return result
}

func classifyInterface(name string) (string, int) {
	lower := strings.ToLower(name)
	virtualTokens := []string{
		"wsl", "hyper-v", "vethernet", "vmware", "vmnet", "virtualbox", "vbox",
		"tailscale", "wireguard", "wintun", "openvpn", "tap-", "tun", "docker",
		"loopback", "zerotier", "nordlynx", "proton", "bluetooth", "teredo",
	}
	for _, tok := range virtualTokens {
		if strings.Contains(lower, tok) {
			return "virtual", 10
		}
	}
	if strings.Contains(lower, "wi-fi direct") || strings.Contains(lower, "local area connection*") || strings.Contains(lower, "hotspot") {
		return "hotspot", 75
	}
	if strings.Contains(lower, "wi-fi") || strings.Contains(lower, "wifi") || strings.Contains(lower, "wlan") || strings.Contains(lower, "wireless") {
		return "wifi", 85
	}
	if strings.Contains(lower, "ethernet") || strings.Contains(lower, "eth") || strings.Contains(lower, "lan") {
		return "ethernet", 100
	}
	return "ethernet", 60
}

func friendlyRadio(radio string) string {
	r := strings.ToLower(radio)
	switch {
	case strings.Contains(r, "802.11be"):
		return "Wi-Fi 7"
	case strings.Contains(r, "802.11ax"):
		return "Wi-Fi 6"
	case strings.Contains(r, "802.11ac"):
		return "Wi-Fi 5"
	case strings.Contains(r, "802.11n"):
		return "Wi-Fi 4"
	case radio != "":
		return radio
	default:
		return "Wi-Fi"
	}
}

func queryWindowsWifi() *WifiInfo {
	if runtime.GOOS != "windows" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "netsh", "wlan", "show", "interfaces")
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return nil
	}
	return parseNetshWifi(out.String())
}

func parseNetshWifi(raw string) *WifiInfo {
	lines := strings.Split(raw, "\n")
	w := &WifiInfo{}
	connected := false
	for _, line := range lines {
		line = strings.TrimSpace(line)
		idx := strings.IndexByte(line, ':')
		if idx <= 0 {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(line[:idx]))
		val := strings.TrimSpace(line[idx+1:])
		switch key {
		case "state":
			w.State = val
			if strings.Contains(strings.ToLower(val), "connected") && !strings.Contains(strings.ToLower(val), "disconnected") {
				connected = true
			}
		case "ssid":
			if w.SSID == "" {
				w.SSID = val
			}
		case "radio type":
			w.RadioType = val
		case "band":
			w.Band = val
		case "channel":
			if w.Band == "" {
				if ch, err := strconv.Atoi(val); err == nil {
					if ch >= 1 && ch <= 14 {
						w.Band = "2.4 GHz"
					} else if ch >= 32 {
						w.Band = "5 GHz"
					}
				}
			}
		case "receive rate (mbps)":
			w.RxMbps = parseLeadingInt(val)
		case "transmit rate (mbps)":
			w.TxMbps = parseLeadingInt(val)
		case "signal":
			w.SignalPct = parseLeadingInt(strings.TrimSuffix(val, "%"))
		}
	}
	if !connected && w.SSID == "" {
		return nil
	}
	return w
}

func parseLeadingInt(s string) int {
	s = strings.TrimSpace(s)
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		} else {
			break
		}
	}
	if b.Len() == 0 {
		return 0
	}
	v, err := strconv.Atoi(b.String())
	if err != nil {
		return 0
	}
	return v
}
