package server

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"log"
	"mime"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"vlan/internal/config"
	"vlan/internal/discovery"
	"vlan/internal/netinfo"
	"vlan/internal/syswin"
	"vlan/internal/transfer"
)

// ClipboardItem stores a received/sent text snippet.
type ClipboardItem struct {
	ID        string `json:"id"`
	FromName  string `json:"fromName"`
	FromID    string `json:"fromId"`
	Direction string `json:"direction"` // send | receive | guest
	Text      string `json:"text"`
	CreatedAt string `json:"createdAt"`
}

// GuestFile describes a file staged for zero-install guest downloads over /guest.
type GuestFile struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Path      string `json:"-"`
	Size      int64  `json:"size"`
	CreatedAt string `json:"createdAt"`
}

// Server serves local Control Center APIs, WebSocket updates, LAN P2P APIs, Guest Mode, and embedded UI.
type Server struct {
	cfg        *config.Store
	netInfo    *netinfo.Collector
	disc       *discovery.Service
	engine     *transfer.Engine
	hub        *Hub
	httpPort   int
	uiFS       fs.FS
	upgrader   websocket.Upgrader
	httpServer *http.Server

	mu         sync.RWMutex
	clipboard  []ClipboardItem
	guestFiles map[string]GuestFile
	firewallOK bool
	stageDir   string
}

func init() {
	// Ensure proper MIME types even when Windows registry maps .js to text/plain.
	_ = mime.AddExtensionType(".js", "application/javascript; charset=utf-8")
	_ = mime.AddExtensionType(".mjs", "application/javascript; charset=utf-8")
	_ = mime.AddExtensionType(".css", "text/css; charset=utf-8")
	_ = mime.AddExtensionType(".svg", "image/svg+xml")
	_ = mime.AddExtensionType(".json", "application/json; charset=utf-8")
}

// New creates a new hybrid HTTP/WebSocket Server.
func New(cfg *config.Store, ni *netinfo.Collector, disc *discovery.Service, eng *transfer.Engine, hub *Hub, httpPort int, uiFS fs.FS) *Server {
	stageDir := filepath.Join(os.TempDir(), "VLanStage")
	_ = os.MkdirAll(stageDir, 0o755)
	s := &Server{
		cfg:        cfg,
		netInfo:    ni,
		disc:       disc,
		engine:     eng,
		hub:        hub,
		httpPort:   httpPort,
		uiFS:       uiFS,
		clipboard:  make([]ClipboardItem, 0),
		guestFiles: make(map[string]GuestFile),
		stageDir:   stageDir,
		upgrader: websocket.Upgrader{
			CheckOrigin: func(r *http.Request) bool { return isLoopbackRequest(r) },
		},
	}
	go func() {
		ok := syswin.CheckFirewallRules()
		s.mu.Lock()
		s.firewallOK = ok
		s.mu.Unlock()
	}()
	return s
}

// Start begins listening on :httpPort.
func (s *Server) Start() error {
	mux := s.routes()
	s.httpServer = &http.Server{
		Addr:              fmt.Sprintf(":%d", s.httpPort),
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	ln, err := net.Listen("tcp", s.httpServer.Addr)
	if err != nil {
		return err
	}
	s.httpPort = ln.Addr().(*net.TCPAddr).Port
	go func() {
		if err := s.httpServer.Serve(ln); err != nil && err != http.ErrServerClosed {
			log.Printf("[http] server error: %v", err)
		}
	}()
	return nil
}

// Stop gracefully stops the HTTP server and WebSocket hub.
func (s *Server) Stop() {
	if s.httpServer != nil {
		_ = s.httpServer.Close()
	}
	s.hub.Close()
}

// BroadcastState notifies UI clients of peer/transfer updates.
func (s *Server) BroadcastPeers(peers []discovery.PeerInfo) {
	s.hub.Broadcast("peers_update", peers)
}

func (s *Server) BroadcastTransfers(transfers []transfer.TransferSnapshot) {
	s.hub.Broadcast("transfers_update", transfers)
}

func (s *Server) BroadcastOffer(offer transfer.TransferSnapshot) {
	s.hub.Broadcast("incoming_offer", offer)
}

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()

	// WebSocket (strict localhost only)
	mux.HandleFunc("/ws", s.localhostOnly(s.handleWS))

	// Local PC Control API (strict localhost only)
	mux.HandleFunc("/api/local/state", s.localhostOnly(s.handleLocalState))
	mux.HandleFunc("/api/local/config", s.localhostOnly(s.handleLocalConfig))
	mux.HandleFunc("/api/local/pick-files", s.localhostOnly(s.handlePickFiles))
	mux.HandleFunc("/api/local/pick-folder", s.localhostOnly(s.handlePickFolder))
	mux.HandleFunc("/api/local/browse", s.localhostOnly(s.handleBrowse))
	mux.HandleFunc("/api/local/open-explorer", s.localhostOnly(s.handleOpenExplorer))
	mux.HandleFunc("/api/local/peers/manual", s.localhostOnly(s.handleAddManualPeer))
	mux.HandleFunc("/api/local/peers/", s.localhostOnly(s.handleLocalPeersSub))
	mux.HandleFunc("/api/local/transfers/send", s.localhostOnly(s.handleSendTransfer))
	mux.HandleFunc("/api/local/transfers/upload-stage", s.localhostOnly(s.handleUploadStage))
	mux.HandleFunc("/api/local/transfers/", s.localhostOnly(s.handleLocalTransfersSub))
	mux.HandleFunc("/api/local/clipboard/send", s.localhostOnly(s.handleSendClipboard))
	mux.HandleFunc("/api/local/guest/share", s.localhostOnly(s.handleGuestShare))
	mux.HandleFunc("/api/local/guest/remove", s.localhostOnly(s.handleGuestRemove))
	mux.HandleFunc("/api/local/firewall-check", s.localhostOnly(s.handleFirewallCheck))

	// LAN P2P Control API
	mux.HandleFunc("/p2p/ping", s.handleP2PPing)
	mux.HandleFunc("/p2p/offer", s.handleP2POffer)
	mux.HandleFunc("/p2p/status/", s.handleP2PStatus)
	mux.HandleFunc("/p2p/cancel/", s.handleP2PCancel)
	mux.HandleFunc("/p2p/pause/", s.handleP2PPause)
	mux.HandleFunc("/p2p/clipboard", s.handleP2PClipboard)

	// Guest Mode & 1-Click Native Agent Download (LAN accessible when GuestModeEnabled)
	mux.HandleFunc("/download-agent", s.guestGuard(s.handleDownloadAgent))
	mux.HandleFunc("/api/guest/info", s.guestGuard(s.handleGuestInfo))
	mux.HandleFunc("/api/guest/upload", s.guestGuard(s.handleGuestUpload))
	mux.HandleFunc("/api/guest/download/", s.guestGuard(s.handleGuestDownload))
	mux.HandleFunc("/api/guest/clipboard", s.guestGuard(s.handleGuestClipboard))

	// Embedded SPA static files
	mux.HandleFunc("/", s.handleSPA)

	return mux
}

func isLoopbackRequest(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (s *Server) localhostOnly(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !isLoopbackRequest(r) {
			http.Error(w, "forbidden: local control API requires localhost", http.StatusForbidden)
			return
		}
		next(w, r)
	}
}

func (s *Server) guestGuard(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.cfg.Get().GuestModeEnabled && !isLoopbackRequest(r) {
			http.Error(w, "guest mode is disabled on this device", http.StatusForbidden)
			return
		}
		next(w, r)
	}
}

func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	conn, err := s.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	// Enqueue the initial state snapshot via Hub.Add so all writes to conn are serialized.
	var initMsgs [][]byte
	initJSON := s.buildStateSnapshot()
	if b, err := json.Marshal(Event{Type: "state_snapshot", Payload: initJSON}); err == nil {
		initMsgs = append(initMsgs, b)
	}
	s.hub.Add(conn, initMsgs...)
}

func (s *Server) buildStateSnapshot() map[string]any {
	c := s.cfg.Get()
	ni := s.netInfo.Get()
	guestURL := fmt.Sprintf("http://%s:%d/guest", ni.PrimaryIP, s.httpPort)
	s.mu.RLock()
	fw := s.firewallOK
	clips := make([]ClipboardItem, len(s.clipboard))
	copy(clips, s.clipboard)
	gfiles := make([]GuestFile, 0, len(s.guestFiles))
	for _, gf := range s.guestFiles {
		gfiles = append(gfiles, gf)
	}
	s.mu.RUnlock()

	return map[string]any{
		"config":     c,
		"netInfo":    ni,
		"peers":      s.disc.List(),
		"transfers":  s.engine.Snapshots(),
		"clipboard":  clips,
		"guestFiles": gfiles,
		"guestURL":   guestURL,
		"localURL":   fmt.Sprintf("http://127.0.0.1:%d", s.httpPort),
		"firewallOK": fw,
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Server) handleLocalState(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.buildStateSnapshot())
}

func (s *Server) handleFirewallCheck(w http.ResponseWriter, r *http.Request) {
	ok := syswin.CheckFirewallRules()
	s.mu.Lock()
	s.firewallOK = ok
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]bool{"firewallOK": ok})
}

func (s *Server) handleLocalConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut && r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var patch config.UpdatePatch
	if err := json.NewDecoder(r.Body).Decode(&patch); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	updated, err := s.cfg.Update(patch)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	s.hub.Broadcast("config_update", updated)
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handlePickFiles(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	paths, err := syswin.PickFiles()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"paths": paths})
}

func (s *Server) handlePickFolder(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	p, err := syswin.PickFolder()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	var paths []string
	if p != "" {
		paths = []string{p}
	}
	writeJSON(w, http.StatusOK, map[string]any{"paths": paths})
}

func (s *Server) handleBrowse(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Query().Get("path")
	listing, err := syswin.ListDirectory(p)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, listing)
}

func (s *Server) handleOpenExplorer(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path string `json:"path"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	target := body.Path
	if target == "" {
		target = s.cfg.Get().SaveDir
	}
	if err := syswin.OpenInExplorer(target); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleAddManualPeer(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		Host string `json:"host"`
		Port int    `json:"port"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	host := strings.TrimSpace(body.Host)
	port := body.Port
	if h, pstr, err := net.SplitHostPort(host); err == nil {
		host = h
		if p, perr := strconv.Atoi(pstr); perr == nil {
			port = p
		}
	}
	peer, err := s.disc.AddManualPeer(host, port)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, peer)
}

func (s *Server) handleLocalPeersSub(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/local/peers/")
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) < 2 {
		http.NotFound(w, r)
		return
	}
	peerID, action := parts[0], parts[1]
	peer, ok := s.disc.Get(peerID)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "peer not found"})
		return
	}

	switch action {
	case "trust":
		var body struct {
			Trusted bool `json:"trusted"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if err := s.cfg.SetTrusted(peer.DeviceID, peer.DeviceName, body.Trusted); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		s.disc.RefreshTrust()
		writeJSON(w, http.StatusOK, map[string]any{"trusted": body.Trusted})

	case "benchmark":
		var body struct {
			Lanes      int `json:"lanes"`
			DurationMs int `json:"durationMs"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		lanes := body.Lanes
		if lanes <= 0 {
			lanes = s.cfg.Get().DefaultLanes
		}
		dur := 2 * time.Second
		if body.DurationMs >= 250 && body.DurationMs <= 10000 {
			dur = time.Duration(body.DurationMs) * time.Millisecond
		}
		res, err := s.engine.RunSpeedBenchmark(r.Context(), peer.BestIP, peer.DataPort, lanes, dur)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		s.disc.SetBenchmark(peer.DeviceID, discovery.BenchmarkSummary{
			Mbps:             res.Mbps,
			MBps:             res.MBps,
			TotalBytes:       res.TotalBytes,
			DurationMs:       res.DurationMs,
			Lanes:            res.Lanes,
			RecommendedLanes: res.RecommendedLanes,
			TestedAt:         res.TestedAt,
		})
		writeJSON(w, http.StatusOK, res)

	case "remove":
		s.disc.RemovePeer(peerID)
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})

	default:
		http.NotFound(w, r)
	}
}

func (s *Server) handleSendTransfer(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		PeerID string   `json:"peerId"`
		Paths  []string `json:"paths"`
		Lanes  int      `json:"lanes"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	peer, ok := s.disc.Get(body.PeerID)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "target peer not found or offline"})
		return
	}
	snap, err := s.engine.StartSend(peer.DeviceID, peer.DeviceName, peer.BestIP, peer.HTTPPort, peer.DataPort, body.Paths, body.Lanes)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

func (s *Server) handleUploadStage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	mr, err := r.MultipartReader()
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	batchDir := filepath.Join(s.stageDir, randomID("drop"))
	if err := os.MkdirAll(batchDir, 0o755); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	var paths []string
	for {
		part, perr := mr.NextPart()
		if perr == io.EOF {
			break
		}
		if perr != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": perr.Error()})
			return
		}
		name := filepath.Base(part.FileName())
		if name == "" || name == "." || name == "/" || name == "\\" {
			_ = part.Close()
			continue
		}
		dst := filepath.Join(batchDir, name)
		f, ferr := os.Create(dst)
		if ferr != nil {
			_ = part.Close()
			continue
		}
		_, _ = io.Copy(f, part)
		_ = f.Close()
		_ = part.Close()
		paths = append(paths, dst)
	}
	writeJSON(w, http.StatusOK, map[string]any{"paths": paths})
}

func (s *Server) handleLocalTransfersSub(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, "/api/local/transfers/")
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) < 2 {
		http.NotFound(w, r)
		return
	}
	id, action := parts[0], parts[1]

	switch action {
	case "accept":
		var body struct {
			TrustPeer bool `json:"trustPeer"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if err := s.engine.AcceptTransfer(id, body.TrustPeer); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if body.TrustPeer {
			s.disc.RefreshTrust()
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})

	case "reject":
		if err := s.engine.RejectTransfer(id); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})

	case "pause":
		if err := s.engine.PauseTransfer(id); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})

	case "resume":
		if err := s.engine.ResumeTransfer(id); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})

	case "cancel":
		if err := s.engine.CancelTransfer(id); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})

	default:
		http.NotFound(w, r)
	}
}

func (s *Server) handleSendClipboard(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		PeerID string `json:"peerId"`
		Text   string `json:"text"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if strings.TrimSpace(body.Text) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "empty text"})
		return
	}
	peer, ok := s.disc.Get(body.PeerID)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "peer not found"})
		return
	}
	c := s.cfg.Get()
	payload, _ := json.Marshal(map[string]string{
		"fromId":   c.DeviceID,
		"fromName": c.DeviceName,
		"text":     body.Text,
	})
	url := fmt.Sprintf("http://%s:%d/p2p/clipboard", peer.BestIP, peer.HTTPPort)
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Post(url, "application/json", bytes.NewReader(payload))
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": fmt.Sprintf("peer returned HTTP %d", resp.StatusCode)})
		return
	}
	item := s.appendClipboard(c.DeviceID, peer.DeviceName, "send", body.Text)
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleGuestShare(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		Paths []string `json:"paths"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	var added []GuestFile
	s.mu.Lock()
	for _, p := range body.Paths {
		cleaned := filepath.Clean(p)
		st, err := os.Stat(cleaned)
		if err != nil || st.IsDir() {
			continue
		}
		gf := GuestFile{
			ID:        randomID("gf"),
			Name:      filepath.Base(cleaned),
			Path:      cleaned,
			Size:      st.Size(),
			CreatedAt: time.Now().Format(time.RFC3339),
		}
		s.guestFiles[gf.ID] = gf
		added = append(added, gf)
	}
	all := make([]GuestFile, 0, len(s.guestFiles))
	for _, gf := range s.guestFiles {
		all = append(all, gf)
	}
	s.mu.Unlock()
	s.hub.Broadcast("guest_files_update", all)
	writeJSON(w, http.StatusOK, map[string]any{"added": added, "files": all})
}

func (s *Server) handleGuestRemove(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID string `json:"id"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	s.mu.Lock()
	delete(s.guestFiles, body.ID)
	all := make([]GuestFile, 0, len(s.guestFiles))
	for _, gf := range s.guestFiles {
		all = append(all, gf)
	}
	s.mu.Unlock()
	s.hub.Broadcast("guest_files_update", all)
	writeJSON(w, http.StatusOK, map[string]any{"files": all})
}

func (s *Server) appendClipboard(fromID, fromName, dir, text string) ClipboardItem {
	item := ClipboardItem{
		ID:        randomID("clip"),
		FromID:    fromID,
		FromName:  fromName,
		Direction: dir,
		Text:      text,
		CreatedAt: time.Now().Format(time.RFC3339),
	}
	s.mu.Lock()
	s.clipboard = append([]ClipboardItem{item}, s.clipboard...)
	if len(s.clipboard) > 40 {
		s.clipboard = s.clipboard[:40]
	}
	s.mu.Unlock()
	s.hub.Broadcast("clipboard_item", item)
	return item
}

// --- LAN P2P API ---

func (s *Server) handleP2PPing(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.disc.LocalBeacon())
}

func (s *Server) handleP2POffer(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var m transfer.Manifest
	if err := json.NewDecoder(io.LimitReader(r.Body, 64*1024*1024)).Decode(&m); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	resp, err := s.engine.HandleOffer(&m)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleP2PStatus(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/p2p/status/")
	resp, ok := s.engine.OfferStatus(id)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "transfer not found"})
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleP2PCancel(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/p2p/cancel/")
	_ = s.engine.CancelTransfer(id)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleP2PPause(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/p2p/pause/")
	_ = s.engine.PauseTransfer(id)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleP2PClipboard(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		FromID   string `json:"fromId"`
		FromName string `json:"fromName"`
		Text     string `json:"text"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1024*1024)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if strings.TrimSpace(body.Text) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "empty text"})
		return
	}
	item := s.appendClipboard(body.FromID, body.FromName, "receive", body.Text)
	writeJSON(w, http.StatusOK, item)
}

// --- Guest Mode & 1-Click Agent Beam ---

func (s *Server) handleDownloadAgent(w http.ResponseWriter, r *http.Request) {
	exe, err := os.Executable()
	if err != nil {
		http.Error(w, "executable unavailable", http.StatusInternalServerError)
		return
	}
	f, err := os.Open(exe)
	if err != nil {
		http.Error(w, "cannot read executable", http.StatusInternalServerError)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		http.Error(w, "stat failed", http.StatusInternalServerError)
		return
	}
	dlName := "VLan.exe"
	if !strings.HasSuffix(strings.ToLower(exe), ".exe") {
		dlName = filepath.Base(exe)
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, dlName))
	w.Header().Set("Content-Length", strconv.FormatInt(st.Size(), 10))
	_, _ = io.Copy(w, f)
}

func (s *Server) handleGuestInfo(w http.ResponseWriter, r *http.Request) {
	c := s.cfg.Get()
	ni := s.netInfo.Get()
	s.mu.RLock()
	files := make([]GuestFile, 0, len(s.guestFiles))
	for _, gf := range s.guestFiles {
		files = append(files, gf)
	}
	s.mu.RUnlock()
	exe, err := os.Executable()
	exeSize := int64(0)
	if err == nil {
		if st, serr := os.Stat(exe); serr == nil {
			exeSize = st.Size()
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"deviceName":     c.DeviceName,
		"linkLabel":      ni.PrimaryLinkLabel,
		"files":          files,
		"agentAvailable": exeSize > 0,
		"agentSize":      exeSize,
		"agentURL":       "/download-agent",
	})
}

func (s *Server) handleGuestUpload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	mr, err := r.MultipartReader()
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	saveDir := s.cfg.Get().SaveDir
	_ = os.MkdirAll(saveDir, 0o755)
	var savedCount int
	var totalBytes int64
	var lastDest string
	var firstTitle string

	for {
		part, perr := mr.NextPart()
		if perr == io.EOF {
			break
		}
		if perr != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": perr.Error()})
			return
		}
		name := filepath.Base(part.FileName())
		if name == "" || name == "." || name == "/" || name == "\\" {
			_ = part.Close()
			continue
		}
		dst, derr := transfer.SanitizeRelPath(saveDir, name)
		if derr != nil {
			_ = part.Close()
			continue
		}
		if _, err := os.Stat(dst); err == nil {
			ext := filepath.Ext(dst)
			stem := strings.TrimSuffix(dst, ext)
			dst = fmt.Sprintf("%s (%d)%s", stem, time.Now().Unix(), ext)
		}
		f, ferr := os.Create(dst)
		if ferr != nil {
			_ = part.Close()
			continue
		}
		n, _ := io.Copy(f, part)
		_ = f.Close()
		_ = part.Close()
		savedCount++
		totalBytes += n
		lastDest = dst
		if firstTitle == "" {
			firstTitle = filepath.Base(dst)
		}
	}
	if savedCount == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "no files received"})
		return
	}
	title := firstTitle
	if savedCount > 1 {
		title = fmt.Sprintf("%d guest files", savedCount)
	}
	snap := s.engine.RecordGuestUpload(title, savedCount, totalBytes, lastDest)
	s.hub.Broadcast("toast", map[string]string{
		"level":   "success",
		"message": fmt.Sprintf("Guest uploaded %s", title),
	})
	writeJSON(w, http.StatusOK, snap)
}

func (s *Server) handleGuestDownload(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/api/guest/download/")
	s.mu.RLock()
	gf, ok := s.guestFiles[id]
	s.mu.RUnlock()
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, gf.Name))
	http.ServeFile(w, r, gf.Path)
}

func (s *Server) handleGuestClipboard(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		Text string `json:"text"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 256*1024)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if strings.TrimSpace(body.Text) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "empty text"})
		return
	}
	item := s.appendClipboard("guest-browser", "Guest Device", "guest", body.Text)
	writeJSON(w, http.StatusOK, item)
}

// --- Embedded SPA ---

func (s *Server) handleSPA(w http.ResponseWriter, r *http.Request) {
	if s.uiFS == nil {
		http.Error(w, "UI not embedded", http.StatusNotFound)
		return
	}
	p := strings.TrimPrefix(r.URL.Path, "/")
	if p == "" {
		p = "index.html"
	}
	// Restrict Guest devices from loading control UI routes if GuestMode disabled.
	if strings.HasPrefix(p, "guest") && !s.cfg.Get().GuestModeEnabled && !isLoopbackRequest(r) {
		http.Error(w, "guest mode is disabled", http.StatusForbidden)
		return
	}

	if f, err := s.uiFS.Open(p); err == nil {
		st, serr := f.Stat()
		_ = f.Close()
		if serr == nil && !st.IsDir() {
			http.FileServer(http.FS(s.uiFS)).ServeHTTP(w, r)
			return
		}
	}
	// SPA fallback to index.html
	idx, err := fs.ReadFile(s.uiFS, "index.html")
	if err != nil {
		http.Error(w, "index.html missing", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(idx)
}

func randomID(prefix string) string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return fmt.Sprintf("%s-%s", prefix, hex.EncodeToString(b))
}
