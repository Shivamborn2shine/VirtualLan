package transfer

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"vlan/internal/config"
	"vlan/internal/protocol"
)

const (
	StatusNegotiating = "negotiating"
	StatusPending     = "pending"
	StatusAccepted    = "accepted"
	StatusActive      = "active"
	StatusPaused      = "paused"
	StatusCompleted   = "completed"
	StatusRejected    = "rejected"
	StatusCanceled    = "canceled"
	StatusFailed      = "failed"
)

// TransferSnapshot is the JSON payload streamed to the Web UI via WebSocket.
type TransferSnapshot struct {
	TransferID     string    `json:"transferId"`
	Direction      string    `json:"direction"` // send | receive
	PeerID         string    `json:"peerId"`
	PeerName       string    `json:"peerName"`
	PeerIP         string    `json:"peerIP"`
	Title          string    `json:"title"`
	ModeLabel      string    `json:"modeLabel"`
	Status         string    `json:"status"`
	Error          string    `json:"error,omitempty"`
	TotalBytes     int64     `json:"totalBytes"`
	BytesDone      int64     `json:"bytesDone"`
	ProgressPct    float64   `json:"progressPct"`
	TotalFiles     int       `json:"totalFiles"`
	MicroFiles     int       `json:"microFiles"`
	StripedFiles   int       `json:"stripedFiles"`
	TotalWorkItems uint32    `json:"totalWorkItems"`
	WorkDone       uint32    `json:"workDone"`
	Lanes          int       `json:"lanes"`
	SpeedMBps      float64   `json:"speedMBps"`
	SpeedMbps      float64   `json:"speedMbps"`
	AvgMBps        float64   `json:"avgMBps"`
	ETASeconds     float64   `json:"etaSeconds"`
	LaneMBps       []float64 `json:"laneMBps"`
	Sparkline      []float64 `json:"sparkline"`
	DestPath       string    `json:"destPath,omitempty"`
	Resumed        bool      `json:"resumed,omitempty"`
	CreatedAt      string    `json:"createdAt"`
	CompletedAt    string    `json:"completedAt,omitempty"`
}

// BenchmarkResult summarizes a RAM-to-RAM multi-lane speed test.
type BenchmarkResult struct {
	Mbps             float64 `json:"mbps"`
	MBps             float64 `json:"MBps"`
	TotalBytes       int64   `json:"totalBytes"`
	DurationMs       int64   `json:"durationMs"`
	Lanes            int     `json:"lanes"`
	RecommendedLanes int     `json:"recommendedLanes"`
	TestedAt         string  `json:"testedAt"`
}

type telemetryTracker struct {
	prevTime      time.Time
	prevBytes     int64
	prevLaneBytes [16]int64
	speedMBps     float64
	laneMBps      [16]float64
	sparkline     []float64
}

// Engine coordinates all incoming/outgoing HyperLane transfers, approvals, telemetry, and benchmarks.
type Engine struct {
	cfg      *config.Store
	dataPort int
	listener net.Listener

	mu         sync.RWMutex
	senders    map[string]*SendSession
	receivers  map[string]*ReceiveSession
	guestItems map[string]TransferSnapshot
	telemetry  map[string]*telemetryTracker

	onUpdate func([]TransferSnapshot)
	onOffer  func(TransferSnapshot)
	stopCh   chan struct{}
	wg       sync.WaitGroup
}

// NewEngine creates a transfer engine (call Start to listen on dataPort).
func NewEngine(cfg *config.Store, dataPort int, onUpdate func([]TransferSnapshot), onOffer func(TransferSnapshot)) *Engine {
	return &Engine{
		cfg:        cfg,
		dataPort:   dataPort,
		senders:    make(map[string]*SendSession),
		receivers:  make(map[string]*ReceiveSession),
		guestItems: make(map[string]TransferSnapshot),
		telemetry:  make(map[string]*telemetryTracker),
		onUpdate:   onUpdate,
		onOffer:    onOffer,
		stopCh:     make(chan struct{}),
	}
}

// Start opens the dedicated HyperLane TCP data listener and telemetry loop.
func (e *Engine) Start() error {
	ln, err := net.Listen("tcp", fmt.Sprintf(":%d", e.dataPort))
	if err != nil {
		return fmt.Errorf("listen HyperLane data port %d: %w", e.dataPort, err)
	}
	e.listener = ln
	e.dataPort = ln.Addr().(*net.TCPAddr).Port

	e.wg.Add(2)
	go e.acceptLoop()
	go e.telemetryLoop()
	return nil
}

// DataPort returns the bound TCP data port (useful when started with port 0 in tests).
func (e *Engine) DataPort() int {
	return e.dataPort
}

// Stop closes the listener and stops active goroutines.
func (e *Engine) Stop() {
	select {
	case <-e.stopCh:
	default:
		close(e.stopCh)
	}
	if e.listener != nil {
		_ = e.listener.Close()
	}
	e.mu.RLock()
	for _, s := range e.senders {
		s.abort()
	}
	for _, r := range e.receivers {
		r.closeResources(false)
	}
	e.mu.RUnlock()
	e.wg.Wait()
}

func (e *Engine) acceptLoop() {
	defer e.wg.Done()
	for {
		conn, err := e.listener.Accept()
		if err != nil {
			select {
			case <-e.stopCh:
				return
			default:
				continue
			}
		}
		go e.handleDataConn(conn)
	}
}

func (e *Engine) telemetryLoop() {
	defer e.wg.Done()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	tickCount := 0
	for {
		select {
		case <-e.stopCh:
			return
		case now := <-ticker.C:
			tickCount++
			hasActive := e.updateTelemetry(now)
			if hasActive || tickCount%15 == 0 {
				if hasActive {
					e.emitUpdate()
				}
			}
		}
	}
}

func (e *Engine) updateTelemetry(now time.Time) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	hasActive := false

	sample := func(id string, status string, totalBytes int64, laneArr *[16]atomic.Int64, lanes int) {
		if status == StatusActive {
			hasActive = true
		}
		tr, ok := e.telemetry[id]
		if !ok {
			tr = &telemetryTracker{prevTime: now, prevBytes: totalBytes}
			for i := 0; i < 16; i++ {
				tr.prevLaneBytes[i] = laneArr[i].Load()
			}
			e.telemetry[id] = tr
			return
		}
		dt := now.Sub(tr.prevTime).Seconds()
		if dt < 0.05 {
			return
		}
		if status != StatusActive {
			tr.speedMBps = 0
			for i := 0; i < 16; i++ {
				tr.laneMBps[i] = 0
			}
			tr.prevTime = now
			tr.prevBytes = totalBytes
			return
		}
		cur := totalBytes
		inst := float64(cur-tr.prevBytes) / (1024 * 1024) / dt
		if inst < 0 {
			inst = 0
		}
		tr.speedMBps = tr.speedMBps*0.55 + inst*0.45
		tr.prevBytes = cur
		for i := 0; i < lanes && i < 16; i++ {
			lb := laneArr[i].Load()
			ls := float64(lb-tr.prevLaneBytes[i]) / (1024 * 1024) / dt
			if ls < 0 {
				ls = 0
			}
			tr.laneMBps[i] = tr.laneMBps[i]*0.5 + ls*0.5
			tr.prevLaneBytes[i] = lb
		}
		tr.prevTime = now
		tr.sparkline = append(tr.sparkline, round2(tr.speedMBps))
		if len(tr.sparkline) > 60 {
			tr.sparkline = tr.sparkline[len(tr.sparkline)-60:]
		}
	}

	for id, s := range e.senders {
		s.mu.Lock()
		st, lanes := s.Status, s.Lanes
		s.mu.Unlock()
		sample(id, st, s.bytesDone.Load(), &s.laneBytes, lanes)
	}
	for id, r := range e.receivers {
		r.mu.Lock()
		st, lanes := r.Status, r.Lanes
		r.mu.Unlock()
		sample(id, st, r.bytesDone.Load(), &r.laneBytes, lanes)
	}
	return hasActive
}

// StartSend builds the manifest for paths and launches a multi-lane transfer to peer.
func (e *Engine) StartSend(peerID, peerName, peerIP string, peerHTTPPort, peerDataPort int, paths []string, lanes int) (TransferSnapshot, error) {
	c := e.cfg.Get()
	if lanes <= 0 {
		lanes = c.DefaultLanes
	}
	if lanes < 2 {
		lanes = 2
	}
	if lanes > 16 {
		lanes = 16
	}
	chunkBytes := int64(c.ChunkSizeMB) * 1024 * 1024
	manifest, work, srcPaths, err := BuildManifest(paths, chunkBytes)
	if err != nil {
		return TransferSnapshot{}, err
	}
	manifest.TransferID = newTransferID()
	manifest.SenderID = c.DeviceID
	manifest.SenderName = c.DeviceName
	manifest.SenderDataPort = e.dataPort

	sess := newSendSession(manifest, work, srcPaths, peerID, peerName, peerIP, peerHTTPPort, peerDataPort, lanes, e.emitUpdate)
	e.mu.Lock()
	e.senders[manifest.TransferID] = sess
	e.mu.Unlock()

	go sess.run()
	e.emitUpdate()
	return e.buildSendSnapshot(sess), nil
}

// HandleOffer registers (or resumes) an incoming transfer offer from a LAN peer.
func (e *Engine) HandleOffer(m *Manifest) (OfferResponse, error) {
	if m.TransferID == "" || m.SenderID == "" {
		return OfferResponse{}, fmt.Errorf("invalid offer manifest")
	}

	e.mu.RLock()
	existing, ok := e.receivers[m.TransferID]
	e.mu.RUnlock()
	if ok {
		existing.mu.Lock()
		st := existing.Status
		existing.mu.Unlock()
		if st == StatusPaused {
			existing.mu.Lock()
			existing.Status = StatusAccepted
			existing.mu.Unlock()
			st = StatusAccepted
		}
		if st == StatusActive {
			st = StatusAccepted
		}
		return OfferResponse{
			TransferID:    m.TransferID,
			Decision:      st,
			CompletedWork: existing.Resume.CompletedList(),
		}, nil
	}

	c := e.cfg.Get()
	autoAccept := c.AutoAcceptTrusted && e.cfg.IsTrusted(m.SenderID)
	sess, err := newReceiveSession(m, c.SaveDir, autoAccept, e.emitUpdate)
	if err != nil {
		return OfferResponse{}, err
	}

	e.mu.Lock()
	e.receivers[m.TransferID] = sess
	e.mu.Unlock()

	snap := e.buildReceiveSnapshot(sess)
	if autoAccept {
		if err := sess.Prepare(); err != nil {
			return OfferResponse{}, err
		}
		e.emitUpdate()
		return OfferResponse{
			TransferID:    m.TransferID,
			Decision:      StatusAccepted,
			CompletedWork: sess.Resume.CompletedList(),
		}, nil
	}

	if e.onOffer != nil {
		e.onOffer(snap)
	}
	e.emitUpdate()
	return OfferResponse{
		TransferID:    m.TransferID,
		Decision:      StatusPending,
		CompletedWork: sess.Resume.CompletedList(),
	}, nil
}

// OfferStatus returns the current receiver decision and resume bitmap for transferID.
func (e *Engine) OfferStatus(transferID string) (OfferResponse, bool) {
	e.mu.RLock()
	sess, ok := e.receivers[transferID]
	e.mu.RUnlock()
	if !ok {
		return OfferResponse{}, false
	}
	sess.mu.Lock()
	st := sess.Status
	sess.mu.Unlock()
	if st == StatusActive {
		st = StatusAccepted
	}
	return OfferResponse{
		TransferID:    transferID,
		Decision:      st,
		CompletedWork: sess.Resume.CompletedList(),
	}, true
}

// AcceptTransfer approves a pending incoming transfer and optionally trusts the sender.
func (e *Engine) AcceptTransfer(transferID string, trustPeer bool) error {
	e.mu.RLock()
	sess, ok := e.receivers[transferID]
	e.mu.RUnlock()
	if !ok {
		return fmt.Errorf("transfer not found")
	}
	if trustPeer {
		_ = e.cfg.SetTrusted(sess.Manifest.SenderID, sess.Manifest.SenderName, true)
	}
	sess.mu.Lock()
	if sess.Status == StatusPending {
		sess.Status = StatusAccepted
	}
	sess.mu.Unlock()
	if err := sess.Prepare(); err != nil {
		return err
	}
	e.emitUpdate()
	return nil
}

// RejectTransfer declines a pending incoming transfer.
func (e *Engine) RejectTransfer(transferID string) error {
	e.mu.RLock()
	sess, ok := e.receivers[transferID]
	e.mu.RUnlock()
	if !ok {
		return fmt.Errorf("transfer not found")
	}
	sess.mu.Lock()
	sess.Status = StatusRejected
	sess.CompletedAt = time.Now()
	sess.mu.Unlock()
	sess.closeResources(true)
	e.emitUpdate()
	return nil
}

// PauseTransfer pauses an active outgoing transfer.
func (e *Engine) PauseTransfer(transferID string) error {
	e.mu.RLock()
	s, ok := e.senders[transferID]
	r, rok := e.receivers[transferID]
	e.mu.RUnlock()
	if ok {
		s.pause()
		return nil
	}
	if rok {
		r.mu.Lock()
		r.Status = StatusPaused
		r.mu.Unlock()
		_ = r.Resume.Flush()
		e.emitUpdate()
		return nil
	}
	return fmt.Errorf("transfer not found")
}

// ResumeTransfer resumes a paused outgoing transfer.
func (e *Engine) ResumeTransfer(transferID string) error {
	e.mu.RLock()
	s, ok := e.senders[transferID]
	e.mu.RUnlock()
	if !ok {
		return fmt.Errorf("resumable outgoing transfer not found")
	}
	s.mu.Lock()
	if s.Status != StatusPaused {
		st := s.Status
		s.mu.Unlock()
		return fmt.Errorf("transfer is %s, not paused", st)
	}
	s.mu.Unlock()
	go s.run()
	return nil
}

// CancelTransfer cancels a transfer on sender or receiver side.
func (e *Engine) CancelTransfer(transferID string) error {
	e.mu.RLock()
	s, ok := e.senders[transferID]
	r, rok := e.receivers[transferID]
	e.mu.RUnlock()
	if ok {
		s.abort()
		return nil
	}
	if rok {
		r.mu.Lock()
		r.Status = StatusCanceled
		r.CompletedAt = time.Now()
		r.mu.Unlock()
		r.closeResources(true)
		e.emitUpdate()
		return nil
	}
	return fmt.Errorf("transfer not found")
}

// RecordGuestUpload logs a zero-install browser guest upload in the transfer history.
func (e *Engine) RecordGuestUpload(title string, totalFiles int, totalBytes int64, destPath string) TransferSnapshot {
	id := newTransferID()
	now := time.Now().Format(time.RFC3339)
	snap := TransferSnapshot{
		TransferID:  id,
		Direction:   "receive",
		PeerID:      "guest-browser",
		PeerName:    "Guest Browser",
		Title:       title,
		ModeLabel:   "Guest HTTP",
		Status:      StatusCompleted,
		TotalBytes:  totalBytes,
		BytesDone:   totalBytes,
		ProgressPct: 100,
		TotalFiles:  totalFiles,
		Lanes:       1,
		DestPath:    destPath,
		CreatedAt:   now,
		CompletedAt: now,
	}
	e.mu.Lock()
	e.guestItems[id] = snap
	e.mu.Unlock()
	e.emitUpdate()
	return snap
}

// Snapshots returns all transfers ordered newest-first (active before completed).
func (e *Engine) Snapshots() []TransferSnapshot {
	e.mu.RLock()
	defer e.mu.RUnlock()
	out := make([]TransferSnapshot, 0, len(e.senders)+len(e.receivers)+len(e.guestItems))
	for _, s := range e.senders {
		out = append(out, e.buildSendSnapshotLocked(s))
	}
	for _, r := range e.receivers {
		out = append(out, e.buildReceiveSnapshotLocked(r))
	}
	for _, g := range e.guestItems {
		out = append(out, g)
	}
	sort.Slice(out, func(i, j int) bool {
		ai := isActiveStatus(out[i].Status)
		aj := isActiveStatus(out[j].Status)
		if ai != aj {
			return ai
		}
		return out[i].CreatedAt > out[j].CreatedAt
	})
	return out
}

func isActiveStatus(st string) bool {
	return st == StatusActive || st == StatusNegotiating || st == StatusPending || st == StatusAccepted || st == StatusPaused
}

func (e *Engine) buildSendSnapshot(s *SendSession) TransferSnapshot {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.buildSendSnapshotLocked(s)
}

func (e *Engine) buildSendSnapshotLocked(s *SendSession) TransferSnapshot {
	s.mu.Lock()
	st := s.Status
	errMsg := s.Error
	lanes := s.Lanes
	started := s.StartedAt
	completed := s.CompletedAt
	created := s.CreatedAt
	s.mu.Unlock()

	done := s.bytesDone.Load()
	total := s.Manifest.TotalBytes
	pct := 0.0
	if total > 0 {
		pct = float64(done) / float64(total) * 100
		if pct > 100 {
			pct = 100
		}
	} else if st == StatusCompleted {
		pct = 100
	}

	avgMBps := 0.0
	if !started.IsZero() && done > 0 {
		end := time.Now()
		if !completed.IsZero() {
			end = completed
		}
		dur := end.Sub(started).Seconds()
		if dur > 0.01 {
			avgMBps = float64(done) / (1024 * 1024) / dur
		}
	}

	speedMBps, laneMBps, spark := e.readTelemetryLocked(s.Manifest.TransferID, lanes)
	eta := 0.0
	if speedMBps > 0.05 && total > done && st == StatusActive {
		eta = float64(total-done) / (1024 * 1024) / speedMBps
	}

	snap := TransferSnapshot{
		TransferID:     s.Manifest.TransferID,
		Direction:      "send",
		PeerID:         s.PeerID,
		PeerName:       s.PeerName,
		PeerIP:         s.PeerIP,
		Title:          s.Manifest.Title,
		ModeLabel:      s.Manifest.ModeLabel,
		Status:         st,
		Error:          errMsg,
		TotalBytes:     total,
		BytesDone:      done,
		ProgressPct:    round1(pct),
		TotalFiles:     s.Manifest.TotalFiles,
		MicroFiles:     s.Manifest.MicroFiles,
		StripedFiles:   s.Manifest.StripedFiles,
		TotalWorkItems: s.Manifest.TotalWorkItems,
		WorkDone:       uint32(s.completedCount.Load()),
		Lanes:          lanes,
		SpeedMBps:      round2(speedMBps),
		SpeedMbps:      round1(speedMBps * 8),
		AvgMBps:        round2(avgMBps),
		ETASeconds:     round1(eta),
		LaneMBps:       laneMBps,
		Sparkline:      spark,
		CreatedAt:      created.Format(time.RFC3339Nano),
	}
	if !completed.IsZero() {
		snap.CompletedAt = completed.Format(time.RFC3339)
	}
	return snap
}

func (e *Engine) buildReceiveSnapshot(r *ReceiveSession) TransferSnapshot {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.buildReceiveSnapshotLocked(r)
}

func (e *Engine) buildReceiveSnapshotLocked(r *ReceiveSession) TransferSnapshot {
	r.mu.Lock()
	st := r.Status
	errMsg := r.Error
	lanes := r.Lanes
	started := r.StartedAt
	completed := r.CompletedAt
	created := r.CreatedAt
	resumed := r.Resumed
	r.mu.Unlock()
	if lanes <= 0 {
		lanes = 1
	}

	done := r.bytesDone.Load()
	total := r.Manifest.TotalBytes
	pct := 0.0
	if total > 0 {
		pct = float64(done) / float64(total) * 100
		if pct > 100 {
			pct = 100
		}
	} else if st == StatusCompleted {
		pct = 100
	}

	avgMBps := 0.0
	if !started.IsZero() && done > 0 {
		end := time.Now()
		if !completed.IsZero() {
			end = completed
		}
		dur := end.Sub(started).Seconds()
		if dur > 0.01 {
			avgMBps = float64(done) / (1024 * 1024) / dur
		}
	}

	speedMBps, laneMBps, spark := e.readTelemetryLocked(r.Manifest.TransferID, lanes)
	eta := 0.0
	if speedMBps > 0.05 && total > done && st == StatusActive {
		eta = float64(total-done) / (1024 * 1024) / speedMBps
	}

	snap := TransferSnapshot{
		TransferID:     r.Manifest.TransferID,
		Direction:      "receive",
		PeerID:         r.Manifest.SenderID,
		PeerName:       r.Manifest.SenderName,
		Title:          r.Manifest.Title,
		ModeLabel:      r.Manifest.ModeLabel,
		Status:         st,
		Error:          errMsg,
		TotalBytes:     total,
		BytesDone:      done,
		ProgressPct:    round1(pct),
		TotalFiles:     r.Manifest.TotalFiles,
		MicroFiles:     r.Manifest.MicroFiles,
		StripedFiles:   r.Manifest.StripedFiles,
		TotalWorkItems: r.Manifest.TotalWorkItems,
		WorkDone:       uint32(r.completedCount.Load()),
		Lanes:          lanes,
		SpeedMBps:      round2(speedMBps),
		SpeedMbps:      round1(speedMBps * 8),
		AvgMBps:        round2(avgMBps),
		ETASeconds:     round1(eta),
		LaneMBps:       laneMBps,
		Sparkline:      spark,
		DestPath:       r.primaryDestPath(),
		Resumed:        resumed,
		CreatedAt:      created.Format(time.RFC3339Nano),
	}
	if !completed.IsZero() {
		snap.CompletedAt = completed.Format(time.RFC3339)
	}
	return snap
}

func (e *Engine) readTelemetryLocked(id string, lanes int) (float64, []float64, []float64) {
	tr, ok := e.telemetry[id]
	if !ok {
		return 0, make([]float64, lanes), nil
	}
	lb := make([]float64, lanes)
	for i := 0; i < lanes && i < 16; i++ {
		lb[i] = round2(tr.laneMBps[i])
	}
	var spark []float64
	if len(tr.sparkline) > 0 {
		spark = append([]float64(nil), tr.sparkline...)
	}
	return tr.speedMBps, lb, spark
}

func (e *Engine) emitUpdate() {
	if e.onUpdate != nil {
		e.onUpdate(e.Snapshots())
	}
}

// RunSpeedBenchmark blasts zero-alloc RAM buffers across parallel TCP lanes to measure true link speed.
func (e *Engine) RunSpeedBenchmark(ctx context.Context, peerIP string, peerDataPort, lanes int, duration time.Duration) (BenchmarkResult, error) {
	if lanes < 1 {
		lanes = 8
	}
	if lanes > 16 {
		lanes = 16
	}
	if duration <= 0 {
		duration = 2 * time.Second
	}

	addr := fmt.Sprintf("%s:%d", peerIP, peerDataPort)
	benchBuf := make([]byte, protocol.FrameHeaderSize+1024*1024)
	protocol.EncodeFrameHeader(benchBuf[:protocol.FrameHeaderSize], protocol.FrameHeader{
		Op:         protocol.OpBenchData,
		PayloadLen: 1024 * 1024,
	})

	start := time.Now()
	deadline := start.Add(duration)
	var totalBytes atomic.Int64
	var errCount atomic.Int32
	var wg sync.WaitGroup

	for i := 0; i < lanes; i++ {
		wg.Add(1)
		go func(laneID int) {
			defer wg.Done()
			d := net.Dialer{Timeout: 3 * time.Second}
			conn, err := d.DialContext(ctx, "tcp", addr)
			if err != nil {
				errCount.Add(1)
				return
			}
			defer conn.Close()
			protocol.TuneTCPSocket(conn)
			if err := protocol.WriteHello(conn, protocol.HelloLane{
				Mode:       protocol.ModeBenchmark,
				LaneID:     uint8(laneID),
				TransferID: "bench",
			}); err != nil {
				errCount.Add(1)
				return
			}

			for time.Now().Before(deadline) && ctx.Err() == nil {
				if _, err := conn.Write(benchBuf); err != nil {
					break
				}
				totalBytes.Add(1024 * 1024)
			}

			var doneBuf [protocol.FrameHeaderSize]byte
			protocol.EncodeFrameHeader(doneBuf[:], protocol.FrameHeader{Op: protocol.OpLaneDone})
			_, _ = conn.Write(doneBuf[:])
			_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
			var resp [protocol.FrameHeaderSize + 12]byte
			_, _ = io.ReadFull(conn, resp[:])
		}(i)
	}
	wg.Wait()

	elapsed := time.Since(start)
	tb := totalBytes.Load()
	if tb == 0 {
		return BenchmarkResult{}, fmt.Errorf("benchmark failed: peer %s unreachable on %d lanes", addr, errCount.Load())
	}
	sec := elapsed.Seconds()
	if sec < 0.001 {
		sec = 0.001
	}
	mbpsBytes := float64(tb) / (1024 * 1024) / sec
	mbpsBits := mbpsBytes * 8

	recLanes := 8
	switch {
	case mbpsBits >= 1500:
		recLanes = 16
	case mbpsBits >= 700:
		recLanes = 12
	case mbpsBits >= 250:
		recLanes = 8
	default:
		recLanes = 4
	}

	return BenchmarkResult{
		Mbps:             round1(mbpsBits),
		MBps:             round2(mbpsBytes),
		TotalBytes:       tb,
		DurationMs:       elapsed.Milliseconds(),
		Lanes:            lanes,
		RecommendedLanes: recLanes,
		TestedAt:         time.Now().Format(time.RFC3339),
	}, nil
}

func newTransferID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return fmt.Sprintf("tr-%s", hex.EncodeToString(b))
}

func round1(v float64) float64 {
	return float64(int(v*10+0.5)) / 10
}

func round2(v float64) float64 {
	return float64(int(v*100+0.5)) / 100
}
