package discovery

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"vlan/internal/config"
	"vlan/internal/netinfo"
	"vlan/internal/protocol"
)

// Beacon is broadcast over UDP and returned by GET /p2p/ping.
type Beacon struct {
	DeviceID      string   `json:"deviceId"`
	DeviceName    string   `json:"deviceName"`
	OS            string   `json:"os"`
	HTTPPort      int      `json:"httpPort"`
	DataPort      int      `json:"dataPort"`
	IPs           []string `json:"ips"`
	LinkLabel     string   `json:"linkLabel"`
	WifiSSID      string   `json:"wifiSSID,omitempty"`
	WifiBand      string   `json:"wifiBand,omitempty"`
	WifiSignal    int      `json:"wifiSignal,omitempty"`
	LinkSpeedMbps int      `json:"linkSpeedMbps,omitempty"`
	Version       int      `json:"version"`
}

// BenchmarkSummary caches the latest speed test for a peer.
type BenchmarkSummary struct {
	Mbps             float64 `json:"mbps"`
	MBps             float64 `json:"MBps"`
	TotalBytes       int64   `json:"totalBytes"`
	DurationMs       int64   `json:"durationMs"`
	Lanes            int     `json:"lanes"`
	RecommendedLanes int     `json:"recommendedLanes"`
	TestedAt         string  `json:"testedAt"`
}

// PeerInfo represents a discovered or manually added peer on the LAN.
type PeerInfo struct {
	Beacon
	BestIP          string            `json:"bestIP"`
	RTTMs           float64           `json:"rttMs"`
	SameSubnet      bool              `json:"sameSubnet"`
	SameWifiSSID    bool              `json:"sameWifiSSID"`
	ConnectionScore int               `json:"connectionScore"`
	QualityLabel    string            `json:"qualityLabel"` // HYPER LAN | STRONG LAN | GOOD WI-FI | FAIR
	Trusted         bool              `json:"trusted"`
	Manual          bool              `json:"manual"`
	Online          bool              `json:"online"`
	LastSeen        string            `json:"lastSeen"`
	LastBenchmark   *BenchmarkSummary `json:"lastBenchmark,omitempty"`
}

type peerRecord struct {
	info        PeerInfo
	lastBeacon  time.Time
	lastProbe   time.Time
	probeActive bool
}

// Service handles UDP Broadcast + Multicast peer discovery, RTT probing, and connection scoring.
type Service struct {
	cfg           *config.Store
	netInfo       *netinfo.Collector
	discoveryPort int
	httpPort      int
	dataPort      int
	onChange      func([]PeerInfo)

	mu         sync.RWMutex
	peers      map[string]*peerRecord
	httpClient *http.Client
	stopCh     chan struct{}
	wg         sync.WaitGroup
}

// NewService creates a new LAN discovery service.
func NewService(cfg *config.Store, ni *netinfo.Collector, discoveryPort, httpPort, dataPort int, onChange func([]PeerInfo)) *Service {
	return &Service{
		cfg:           cfg,
		netInfo:       ni,
		discoveryPort: discoveryPort,
		httpPort:      httpPort,
		dataPort:      dataPort,
		onChange:      onChange,
		peers:         make(map[string]*peerRecord),
		httpClient: &http.Client{
			Timeout: 1500 * time.Millisecond,
		},
		stopCh: make(chan struct{}),
	}
}

// LocalBeacon returns this device's current beacon metadata.
func (s *Service) LocalBeacon() Beacon {
	c := s.cfg.Get()
	ni := s.netInfo.Get()
	b := Beacon{
		DeviceID:      c.DeviceID,
		DeviceName:    c.DeviceName,
		OS:            runtime.GOOS,
		HTTPPort:      s.httpPort,
		DataPort:      s.dataPort,
		IPs:           s.netInfo.NonVirtualIPs(),
		LinkLabel:     ni.PrimaryLinkLabel,
		LinkSpeedMbps: ni.PrimarySpeedMbps,
		Version:       int(protocol.Version),
	}
	if ni.Wifi != nil {
		b.WifiSSID = ni.Wifi.SSID
		b.WifiBand = ni.Wifi.Band
		b.WifiSignal = ni.Wifi.SignalPct
		if b.LinkSpeedMbps == 0 {
			b.LinkSpeedMbps = ni.Wifi.RxMbps
		}
	}
	return b
}

// Start begins listening for UDP beacons, broadcasting our own beacons, and probing peers.
func (s *Service) Start() {
	s.wg.Add(3)
	go s.listenLoop()
	go s.broadcastLoop()
	go s.maintenanceLoop()
}

// Stop cleanly shuts down discovery goroutines.
func (s *Service) Stop() {
	select {
	case <-s.stopCh:
	default:
		close(s.stopCh)
	}
	s.wg.Wait()
}

// List returns a sorted snapshot of discovered peers.
func (s *Service) List() []PeerInfo {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]PeerInfo, 0, len(s.peers))
	for _, rec := range s.peers {
		cp := rec.info
		cp.Trusted = s.cfg.IsTrusted(cp.DeviceID)
		if rec.info.IPs != nil {
			cp.IPs = append([]string(nil), rec.info.IPs...)
		}
		if rec.info.LastBenchmark != nil {
			bm := *rec.info.LastBenchmark
			cp.LastBenchmark = &bm
		}
		out = append(out, cp)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Online != out[j].Online {
			return out[i].Online
		}
		if out[i].ConnectionScore != out[j].ConnectionScore {
			return out[i].ConnectionScore > out[j].ConnectionScore
		}
		return strings.ToLower(out[i].DeviceName) < strings.ToLower(out[j].DeviceName)
	})
	return out
}

// Get returns a single peer snapshot by deviceID.
func (s *Service) Get(deviceID string) (PeerInfo, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	rec, ok := s.peers[deviceID]
	if !ok {
		return PeerInfo{}, false
	}
	cp := rec.info
	cp.Trusted = s.cfg.IsTrusted(cp.DeviceID)
	if rec.info.IPs != nil {
		cp.IPs = append([]string(nil), rec.info.IPs...)
	}
	if rec.info.LastBenchmark != nil {
		bm := *rec.info.LastBenchmark
		cp.LastBenchmark = &bm
	}
	return cp, true
}

// SetBenchmark stores the latest benchmark result on a peer record.
func (s *Service) SetBenchmark(deviceID string, bm BenchmarkSummary) {
	s.mu.Lock()
	if rec, ok := s.peers[deviceID]; ok {
		cp := bm
		rec.info.LastBenchmark = &cp
	}
	s.mu.Unlock()
	s.emitChange()
}

// RefreshTrust notifies listeners after trust state changes.
func (s *Service) RefreshTrust() {
	s.emitChange()
}

// AddManualPeer pings host:httpPort/p2p/ping and pins the discovered peer.
func (s *Service) AddManualPeer(host string, httpPort int) (PeerInfo, error) {
	host = strings.TrimSpace(host)
	if host == "" {
		return PeerInfo{}, fmt.Errorf("empty host")
	}
	if httpPort <= 0 {
		httpPort = protocol.DefaultHTTPPort
	}

	b, rtt, err := s.pingHost(host, httpPort)
	if err != nil {
		return PeerInfo{}, fmt.Errorf("reach %s:%d: %w", host, httpPort, err)
	}
	if b.DeviceID == s.cfg.Get().DeviceID {
		return PeerInfo{}, fmt.Errorf("cannot add this device as a peer")
	}

	now := time.Now()
	s.mu.Lock()
	rec, exists := s.peers[b.DeviceID]
	if !exists {
		rec = &peerRecord{}
		s.peers[b.DeviceID] = rec
	}
	rec.lastBeacon = now
	rec.lastProbe = now
	// Ensure host is included in IPs list.
	ips := mergeUniqueStrings(append([]string{host}, b.IPs...))
	b.IPs = ips
	rec.info.Beacon = b
	rec.info.BestIP = host
	rec.info.RTTMs = round1(rtt)
	rec.info.Manual = true
	rec.info.Online = true
	rec.info.LastSeen = now.Format(time.RFC3339)
	s.recomputeScoreLocked(rec)
	cp := rec.info
	cp.Trusted = s.cfg.IsTrusted(cp.DeviceID)
	s.mu.Unlock()

	s.emitChange()
	return cp, nil
}

// RemovePeer removes a peer from the radar table.
func (s *Service) RemovePeer(deviceID string) {
	s.mu.Lock()
	delete(s.peers, deviceID)
	s.mu.Unlock()
	s.emitChange()
}

func (s *Service) listenLoop() {
	defer s.wg.Done()

	addr := &net.UDPAddr{IP: net.IPv4zero, Port: s.discoveryPort}
	conn, err := net.ListenUDP("udp4", addr)
	if err != nil {
		log.Printf("[discovery] warning: cannot bind UDP :%d (%v) — running in send-only / manual-peer mode", s.discoveryPort, err)
		<-s.stopCh
		return
	}
	defer conn.Close()

	// Also attempt multicast join on 239.255.47.89 (best-effort across interfaces).
	mcastAddr := &net.UDPAddr{IP: net.ParseIP(protocol.MulticastGroup), Port: s.discoveryPort}
	mconn, merr := net.ListenMulticastUDP("udp4", nil, mcastAddr)
	if merr == nil {
		defer mconn.Close()
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.readUDP(mconn)
		}()
	}

	s.readUDP(conn)
}

func (s *Service) readUDP(conn *net.UDPConn) {
	buf := make([]byte, 4096)
	for {
		_ = conn.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
		n, src, err := conn.ReadFromUDP(buf)
		if err != nil {
			select {
			case <-s.stopCh:
				return
			default:
			}
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				continue
			}
			continue
		}

		var b Beacon
		if err := json.Unmarshal(buf[:n], &b); err != nil {
			continue
		}
		if b.DeviceID == "" || b.DeviceID == s.cfg.Get().DeviceID || b.HTTPPort <= 0 {
			continue
		}
		if src != nil && src.IP != nil {
			if ip4 := src.IP.To4(); ip4 != nil {
				b.IPs = mergeUniqueStrings(append([]string{ip4.String()}, b.IPs...))
			}
		}
		s.ingestBeacon(b)
	}
}

func (s *Service) ingestBeacon(b Beacon) {
	now := time.Now()
	needProbe := false
	changed := false

	s.mu.Lock()
	rec, exists := s.peers[b.DeviceID]
	if !exists {
		rec = &peerRecord{
			info: PeerInfo{
				Beacon: b,
				Online: true,
			},
		}
		if len(b.IPs) > 0 {
			rec.info.BestIP = b.IPs[0]
		}
		s.peers[b.DeviceID] = rec
		changed = true
		needProbe = true
	} else {
		if rec.info.DeviceName != b.DeviceName || rec.info.LinkLabel != b.LinkLabel || rec.info.WifiSignal != b.WifiSignal || !rec.info.Online {
			changed = true
		}
		rec.info.Beacon = b
		rec.info.Online = true
		if rec.info.BestIP == "" && len(b.IPs) > 0 {
			rec.info.BestIP = b.IPs[0]
		}
		if now.Sub(rec.lastProbe) >= 4*time.Second && !rec.probeActive {
			needProbe = true
		}
	}
	rec.lastBeacon = now
	rec.info.LastSeen = now.Format(time.RFC3339)
	s.recomputeScoreLocked(rec)
	if needProbe {
		rec.probeActive = true
	}
	s.mu.Unlock()

	if changed {
		s.emitChange()
	}
	if needProbe {
		go s.probePeer(b.DeviceID)
	}
}

func (s *Service) probePeer(deviceID string) {
	s.mu.RLock()
	rec, ok := s.peers[deviceID]
	if !ok {
		s.mu.RUnlock()
		return
	}
	ips := append([]string(nil), rec.info.IPs...)
	if rec.info.BestIP != "" {
		ips = mergeUniqueStrings(append([]string{rec.info.BestIP}, ips...))
	}
	httpPort := rec.info.HTTPPort
	s.mu.RUnlock()

	type probeRes struct {
		ip     string
		beacon Beacon
		rtt    float64
		err    error
	}

	resCh := make(chan probeRes, len(ips))
	for _, ip := range ips {
		go func(target string) {
			b, rtt, err := s.pingHost(target, httpPort)
			resCh <- probeRes{ip: target, beacon: b, rtt: rtt, err: err}
		}(ip)
	}

	var best *probeRes
	for i := 0; i < len(ips); i++ {
		r := <-resCh
		if r.err != nil {
			continue
		}
		if best == nil || r.rtt < best.rtt {
			cp := r
			best = &cp
		}
	}

	now := time.Now()
	changed := false
	s.mu.Lock()
	rec, ok = s.peers[deviceID]
	if ok {
		rec.probeActive = false
		rec.lastProbe = now
		if best != nil {
			rec.lastBeacon = now
			rec.info.Online = true
			rec.info.LastSeen = now.Format(time.RFC3339)
			rec.info.BestIP = best.ip
			if best.beacon.DeviceName != "" {
				rec.info.DeviceName = best.beacon.DeviceName
			}
			if best.beacon.LinkLabel != "" {
				rec.info.LinkLabel = best.beacon.LinkLabel
			}
			if best.beacon.WifiSSID != "" {
				rec.info.WifiSSID = best.beacon.WifiSSID
				rec.info.WifiBand = best.beacon.WifiBand
				rec.info.WifiSignal = best.beacon.WifiSignal
			}
			if best.beacon.LinkSpeedMbps > 0 {
				rec.info.LinkSpeedMbps = best.beacon.LinkSpeedMbps
			}
			if rec.info.RTTMs <= 0 {
				rec.info.RTTMs = round1(best.rtt)
			} else {
				// EWMA smoothing
				rec.info.RTTMs = round1(rec.info.RTTMs*0.6 + best.rtt*0.4)
			}
			s.recomputeScoreLocked(rec)
			changed = true
		}
	}
	s.mu.Unlock()

	if changed {
		s.emitChange()
	}
}

func (s *Service) pingHost(ip string, httpPort int) (Beacon, float64, error) {
	url := fmt.Sprintf("http://%s:%d/p2p/ping", ip, httpPort)
	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return Beacon{}, 0, err
	}
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return Beacon{}, 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Beacon{}, 0, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 16*1024))
	if err != nil {
		return Beacon{}, 0, err
	}
	rttMs := float64(time.Since(start).Microseconds()) / 1000.0
	var b Beacon
	if err := json.Unmarshal(body, &b); err != nil {
		return Beacon{}, 0, err
	}
	return b, rttMs, nil
}

func (s *Service) broadcastLoop() {
	defer s.wg.Done()
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: 0})
	if err != nil {
		log.Printf("[discovery] cannot open UDP sender socket: %v", err)
		return
	}
	defer conn.Close()

	sendOnce := func() {
		payload, err := json.Marshal(s.LocalBeacon())
		if err != nil {
			return
		}
		targets := []string{"255.255.255.255", protocol.MulticastGroup}
		targets = append(targets, s.netInfo.BroadcastAddrs()...)
		targets = mergeUniqueStrings(targets)
		for _, t := range targets {
			ip := net.ParseIP(t)
			if ip == nil {
				continue
			}
			_, _ = conn.WriteToUDP(payload, &net.UDPAddr{IP: ip, Port: s.discoveryPort})
		}
	}

	sendOnce()
	ticker := time.NewTicker(1200 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-s.stopCh:
			return
		case <-ticker.C:
			sendOnce()
		}
	}
}

func (s *Service) maintenanceLoop() {
	defer s.wg.Done()
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-s.stopCh:
			return
		case <-ticker.C:
			now := time.Now()
			var toProbe []string
			changed := false
			s.mu.Lock()
			for id, rec := range s.peers {
				age := now.Sub(rec.lastBeacon)
				if rec.info.Manual {
					if age > 30*time.Second && rec.info.Online {
						rec.info.Online = false
						changed = true
					}
				} else {
					if age > 12*time.Second {
						delete(s.peers, id)
						changed = true
						continue
					}
				}
				if now.Sub(rec.lastProbe) >= 4*time.Second && !rec.probeActive {
					rec.probeActive = true
					toProbe = append(toProbe, id)
				}
			}
			s.mu.Unlock()

			if changed {
				s.emitChange()
			}
			for _, id := range toProbe {
				go s.probePeer(id)
			}
		}
	}
}

func (s *Service) recomputeScoreLocked(rec *peerRecord) {
	ni := s.netInfo.Get()
	sameSubnet := false
	if rec.info.BestIP != "" {
		sameSubnet = s.netInfo.SameSubnet(rec.info.BestIP)
	}
	if !sameSubnet {
		for _, ip := range rec.info.IPs {
			if s.netInfo.SameSubnet(ip) {
				sameSubnet = true
				break
			}
		}
	}
	sameSSID := ni.Wifi != nil && ni.Wifi.SSID != "" && rec.info.WifiSSID != "" && ni.Wifi.SSID == rec.info.WifiSSID

	rec.info.SameSubnet = sameSubnet
	rec.info.SameWifiSSID = sameSSID

	score := 40
	if sameSubnet {
		score += 20
	}
	if sameSSID {
		score += 10
	}

	// RTT contribution
	rtt := rec.info.RTTMs
	switch {
	case rtt > 0 && rtt <= 2.5:
		score += 20
	case rtt > 0 && rtt <= 6:
		score += 16
	case rtt > 0 && rtt <= 15:
		score += 10
	case rtt > 0 && rtt <= 35:
		score += 5
	}

	// Link speed / Wi-Fi signal contribution
	speed := rec.info.LinkSpeedMbps
	if speed >= 1000 {
		score += 10
	} else if speed >= 400 {
		score += 7
	} else if speed >= 150 {
		score += 4
	}
	if rec.info.WifiSignal > 0 && rec.info.WifiSignal < 50 {
		score -= 10
	} else if rec.info.WifiSignal >= 80 {
		score += 3
	}

	// Local link hint
	if strings.Contains(strings.ToLower(rec.info.LinkLabel), "ethernet") && rtt > 0 && rtt <= 3 {
		score += 5
	}

	if score > 100 {
		score = 100
	}
	if score < 15 {
		score = 15
	}
	rec.info.ConnectionScore = score

	switch {
	case score >= 88:
		rec.info.QualityLabel = "HYPER LAN"
	case score >= 74:
		rec.info.QualityLabel = "STRONG LAN"
	case score >= 55:
		rec.info.QualityLabel = "GOOD WI-FI"
	default:
		rec.info.QualityLabel = "FAIR"
	}
}

func (s *Service) emitChange() {
	if s.onChange != nil {
		s.onChange(s.List())
	}
}

func mergeUniqueStrings(in []string) []string {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, v := range in {
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}

func round1(v float64) float64 {
	return float64(int(v*10+0.5)) / 10
}
