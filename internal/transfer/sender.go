package transfer

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"vlan/internal/protocol"
)

const (
	pipelineDepth     = 2
	maxLaneRetries    = 10
	initialRetryDelay = 200 * time.Millisecond
)

// OfferResponse is returned by POST /p2p/offer and GET /p2p/status/{id}.
type OfferResponse struct {
	TransferID     string   `json:"transferId"`
	Decision       string   `json:"decision"` // pending | accepted | rejected | canceled
	CompletedWork  []uint32 `json:"completedWork,omitempty"`
	ReceiverDataIP string   `json:"receiverDataIP,omitempty"`
}

type workQueue struct {
	mu       sync.Mutex
	items    []WorkItem
	inFlight int
	closed   bool
	paused   bool
	cond     *sync.Cond
}

func newWorkQueue(items []WorkItem) *workQueue {
	wq := &workQueue{items: items}
	wq.cond = sync.NewCond(&wq.mu)
	return wq
}

func (wq *workQueue) Pop() (WorkItem, bool) {
	wq.mu.Lock()
	defer wq.mu.Unlock()
	for len(wq.items) == 0 && !wq.closed && !wq.paused {
		if wq.inFlight == 0 {
			// Everything finished!
			wq.closed = true
			wq.cond.Broadcast()
			return WorkItem{}, false
		}
		wq.cond.Wait()
	}
	if wq.closed || wq.paused {
		return WorkItem{}, false
	}
	item := wq.items[0]
	wq.items = wq.items[1:]
	wq.inFlight++
	return item, true
}

func (wq *workQueue) Ack() {
	wq.mu.Lock()
	if wq.inFlight > 0 {
		wq.inFlight--
	}
	if len(wq.items) == 0 && wq.inFlight == 0 {
		wq.closed = true
	}
	wq.cond.Broadcast()
	wq.mu.Unlock()
}

func (wq *workQueue) Requeue(item WorkItem) {
	wq.mu.Lock()
	if wq.inFlight > 0 {
		wq.inFlight--
	}
	wq.items = append([]WorkItem{item}, wq.items...)
	wq.cond.Signal()
	wq.mu.Unlock()
}

func (wq *workQueue) RequeueBatch(items []WorkItem) {
	if len(items) == 0 {
		return
	}
	wq.mu.Lock()
	for range items {
		if wq.inFlight > 0 {
			wq.inFlight--
		}
	}
	wq.items = append(items, wq.items...)
	wq.cond.Broadcast()
	wq.mu.Unlock()
}

func (wq *workQueue) Pause() {
	wq.mu.Lock()
	wq.paused = true
	wq.cond.Broadcast()
	wq.mu.Unlock()
}

func (wq *workQueue) Close() {
	wq.mu.Lock()
	wq.closed = true
	wq.cond.Broadcast()
	wq.mu.Unlock()
}

func (wq *workQueue) Remaining() int {
	wq.mu.Lock()
	defer wq.mu.Unlock()
	return len(wq.items) + wq.inFlight
}

// SendSession manages an outgoing multi-lane HyperLane transfer.
type SendSession struct {
	mu           sync.Mutex
	Manifest     *Manifest
	WorkItems    []WorkItem
	SrcPaths     []string
	PeerID       string
	PeerName     string
	PeerIP       string
	PeerHTTPPort int
	PeerDataPort int
	Lanes        int
	Status       string // negotiating | pending | active | paused | completed | rejected | canceled | failed
	Error        string
	CreatedAt    time.Time
	StartedAt    time.Time
	CompletedAt  time.Time

	bytesDone      atomic.Int64
	completedCount atomic.Int32
	laneBytes      [16]atomic.Int64
	ackedSet       map[uint32]bool
	ackedMu        sync.Mutex

	activeConnsMu sync.Mutex
	activeConns   []net.Conn
	wq            *workQueue
	ctx           context.Context
	cancel        context.CancelFunc
	runMu         sync.Mutex
	runDone       chan struct{}
	pausedFlag    atomic.Bool
	canceledFlag  atomic.Bool
	bufPool       sync.Pool
	fileCacheMu   sync.Mutex
	fileCache     map[int]*os.File
	onUpdate      func()
}

func newSendSession(m *Manifest, work []WorkItem, srcPaths []string, peerID, peerName, peerIP string, httpPort, dataPort, lanes int, onUpdate func()) *SendSession {
	if lanes < 1 {
		lanes = 1
	}
	if lanes > 16 {
		lanes = 16
	}
	if len(work) > 0 && lanes > len(work) {
		lanes = len(work)
	}
	ctx, cancel := context.WithCancel(context.Background())
	chunkBufSize := int(m.ChunkSizeBytes) + protocol.ChunkMetaSize + protocol.FrameHeaderSize
	if chunkBufSize < 4*1024*1024+1024 {
		chunkBufSize = 4*1024*1024 + 1024
	}
	return &SendSession{
		Manifest:     m,
		WorkItems:    work,
		SrcPaths:     srcPaths,
		PeerID:       peerID,
		PeerName:     peerName,
		PeerIP:       peerIP,
		PeerHTTPPort: httpPort,
		PeerDataPort: dataPort,
		Lanes:        lanes,
		Status:       StatusNegotiating,
		CreatedAt:    time.Now(),
		ackedSet:     make(map[uint32]bool),
		ctx:          ctx,
		cancel:       cancel,
		fileCache:    make(map[int]*os.File),
		onUpdate:     onUpdate,
		bufPool: sync.Pool{
			New: func() any {
				b := make([]byte, chunkBufSize)
				return &b
			},
		},
	}
}

func (s *SendSession) getFile(idx int) (*os.File, error) {
	s.fileCacheMu.Lock()
	defer s.fileCacheMu.Unlock()
	if f, ok := s.fileCache[idx]; ok {
		return f, nil
	}
	f, err := os.Open(s.SrcPaths[idx])
	if err != nil {
		return nil, err
	}
	s.fileCache[idx] = f
	return f, nil
}

func (s *SendSession) closeFiles() {
	s.fileCacheMu.Lock()
	defer s.fileCacheMu.Unlock()
	for idx, f := range s.fileCache {
		_ = f.Close()
		delete(s.fileCache, idx)
	}
}

func (s *SendSession) registerConn(c net.Conn) {
	s.activeConnsMu.Lock()
	s.activeConns = append(s.activeConns, c)
	s.activeConnsMu.Unlock()
}

func (s *SendSession) closeActiveConns() {
	s.activeConnsMu.Lock()
	for _, c := range s.activeConns {
		_ = c.Close()
	}
	s.activeConns = nil
	s.activeConnsMu.Unlock()
}

func (s *SendSession) setStatus(status, errMsg string) {
	s.mu.Lock()
	s.Status = status
	s.Error = errMsg
	if status == StatusActive && s.StartedAt.IsZero() {
		s.StartedAt = time.Now()
	}
	if status == StatusCompleted || status == StatusFailed || status == StatusCanceled || status == StatusRejected {
		s.CompletedAt = time.Now()
	}
	s.mu.Unlock()
	if s.onUpdate != nil {
		s.onUpdate()
	}
}

func (s *SendSession) pause() {
	s.pausedFlag.Store(true)
	s.mu.Lock()
	wq := s.wq
	cancel := s.cancel
	s.mu.Unlock()
	if wq != nil {
		wq.Pause()
	}
	if cancel != nil {
		cancel()
	}
	s.closeActiveConns()
	// Wait briefly for the active run goroutine to finish unwinding before allowing immediate resume.
	s.mu.Lock()
	rd := s.runDone
	s.mu.Unlock()
	if rd != nil {
		select {
		case <-rd:
		case <-time.After(3 * time.Second):
		}
	}
	s.setStatus(StatusPaused, "")
}

func (s *SendSession) abort() {
	s.canceledFlag.Store(true)
	s.mu.Lock()
	wq := s.wq
	cancel := s.cancel
	s.mu.Unlock()
	if wq != nil {
		wq.Close()
	}
	if cancel != nil {
		cancel()
	}
	s.closeActiveConns()
	s.closeFiles()
	s.setStatus(StatusCanceled, "")
}

func (s *SendSession) run() {
	s.runMu.Lock()
	defer s.runMu.Unlock()

	if s.canceledFlag.Load() {
		return
	}

	runDone := make(chan struct{})
	runCtx, runCancel := context.WithCancel(context.Background())

	s.pausedFlag.Store(false)
	s.mu.Lock()
	s.ctx = runCtx
	s.cancel = runCancel
	s.runDone = runDone
	s.mu.Unlock()

	defer func() {
		runCancel()
		close(runDone)
	}()

	s.setStatus(StatusNegotiating, "")

	resp, err := s.sendOffer()
	if err != nil {
		if s.pausedFlag.Load() || s.canceledFlag.Load() || runCtx.Err() != nil {
			return
		}
		s.setStatus(StatusFailed, fmt.Sprintf("offer failed: %v", err))
		return
	}

	if resp.Decision == StatusPending {
		s.setStatus(StatusPending, "")
		resp, err = s.waitForApproval()
		if err != nil {
			if s.pausedFlag.Load() || s.canceledFlag.Load() || runCtx.Err() != nil {
				return
			}
			s.setStatus(StatusFailed, fmt.Sprintf("approval wait failed: %v", err))
			return
		}
	}

	if resp.Decision == StatusRejected {
		s.closeFiles()
		s.setStatus(StatusRejected, "declined by receiver")
		return
	}
	if resp.Decision == StatusCanceled {
		s.closeFiles()
		s.setStatus(StatusCanceled, "canceled by receiver")
		return
	}

	// Build remaining work queue excluding already completed items (resume!).
	doneMap := make(map[uint32]bool, len(resp.CompletedWork))
	for _, id := range resp.CompletedWork {
		doneMap[id] = true
	}
	s.ackedMu.Lock()
	var remaining []WorkItem
	var alreadyBytes int64
	var alreadyCount int32
	for _, wi := range s.WorkItems {
		if doneMap[wi.WorkID] || s.ackedSet[wi.WorkID] {
			s.ackedSet[wi.WorkID] = true
			alreadyBytes += wi.TotalBytes
			alreadyCount++
		} else {
			remaining = append(remaining, wi)
		}
	}
	s.ackedMu.Unlock()

	s.bytesDone.Store(alreadyBytes)
	s.completedCount.Store(alreadyCount)

	if len(remaining) == 0 {
		s.closeFiles()
		s.setStatus(StatusCompleted, "")
		return
	}

	wq := newWorkQueue(remaining)
	s.mu.Lock()
	s.wq = wq
	s.mu.Unlock()
	s.setStatus(StatusActive, "")

	lanes := s.Lanes
	if lanes > len(remaining) {
		lanes = len(remaining)
	}
	if lanes < 1 {
		lanes = 1
	}

	var wg sync.WaitGroup
	var laneErr atomic.Value
	for i := 0; i < lanes; i++ {
		wg.Add(1)
		go func(laneID int) {
			defer wg.Done()
			if err := s.runLane(runCtx, wq, laneID); err != nil {
				laneErr.Store(err)
			}
		}(i)
	}
	wg.Wait()

	if s.canceledFlag.Load() {
		s.closeFiles()
		return
	}
	if s.pausedFlag.Load() || runCtx.Err() != nil {
		return
	}

	if wq.Remaining() == 0 && uint32(s.completedCount.Load()) >= s.Manifest.TotalWorkItems {
		s.closeFiles()
		s.setStatus(StatusCompleted, "")
		return
	}

	errMsg := "transfer interrupted before all chunks completed"
	if v := laneErr.Load(); v != nil {
		if e, ok := v.(error); ok {
			errMsg = e.Error()
		}
	}
	s.closeFiles()
	s.setStatus(StatusFailed, errMsg)
}

func (s *SendSession) sendOffer() (OfferResponse, error) {
	body, err := json.Marshal(s.Manifest)
	if err != nil {
		return OfferResponse{}, err
	}
	url := fmt.Sprintf("http://%s:%d/p2p/offer", s.PeerIP, s.PeerHTTPPort)
	req, err := http.NewRequestWithContext(s.ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return OfferResponse{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return OfferResponse{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return OfferResponse{}, fmt.Errorf("HTTP %d: %s", resp.StatusCode, string(raw))
	}
	var out OfferResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return OfferResponse{}, err
	}
	return out, nil
}

func (s *SendSession) waitForApproval() (OfferResponse, error) {
	url := fmt.Sprintf("http://%s:%d/p2p/status/%s", s.PeerIP, s.PeerHTTPPort, s.Manifest.TransferID)
	client := &http.Client{Timeout: 5 * time.Second}
	ticker := time.NewTicker(300 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-s.ctx.Done():
			return OfferResponse{Decision: StatusCanceled}, s.ctx.Err()
		case <-ticker.C:
			req, err := http.NewRequestWithContext(s.ctx, http.MethodGet, url, nil)
			if err != nil {
				return OfferResponse{}, err
			}
			resp, err := client.Do(req)
			if err != nil {
				continue
			}
			var out OfferResponse
			derr := json.NewDecoder(resp.Body).Decode(&out)
			resp.Body.Close()
			if derr != nil {
				continue
			}
			if out.Decision != StatusPending && out.Decision != "" {
				return out, nil
			}
		}
	}
}

func (s *SendSession) runLane(ctx context.Context, wq *workQueue, laneID int) error {
	addr := fmt.Sprintf("%s:%d", s.PeerIP, s.PeerDataPort)
	retries := 0
	delay := initialRetryDelay

	for {
		if ctx.Err() != nil || s.pausedFlag.Load() || s.canceledFlag.Load() {
			return nil
		}
		if wq.Remaining() == 0 {
			return nil
		}

		dialer := net.Dialer{Timeout: 4 * time.Second}
		conn, err := dialer.DialContext(ctx, "tcp", addr)
		if err != nil {
			retries++
			if retries > maxLaneRetries {
				return fmt.Errorf("lane %d connect failed: %w", laneID, err)
			}
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(delay):
			}
			delay *= 2
			if delay > 2*time.Second {
				delay = 2 * time.Second
			}
			continue
		}

		protocol.TuneTCPSocket(conn)
		s.registerConn(conn)
		if err := protocol.WriteHello(conn, protocol.HelloLane{
			Mode:       protocol.ModeTransfer,
			LaneID:     uint8(laneID),
			TransferID: s.Manifest.TransferID,
		}); err != nil {
			_ = conn.Close()
			retries++
			if retries > maxLaneRetries {
				return fmt.Errorf("lane %d hello failed: %w", laneID, err)
			}
			continue
		}

		// Reset retry budget after a healthy connect.
		retries = 0
		delay = initialRetryDelay

		err = s.pumpLane(ctx, wq, laneID, conn)
		_ = conn.Close()
		if err == nil {
			return nil
		}
		if ctx.Err() != nil || s.pausedFlag.Load() || s.canceledFlag.Load() {
			return nil
		}
		log.Printf("[sender] lane %d healing after error: %v", laneID, err)
	}
}

func (s *SendSession) pumpLane(ctx context.Context, wq *workQueue, laneID int, conn net.Conn) error {
	var inFlightMu sync.Mutex
	inFlight := make(map[uint32]WorkItem, pipelineDepth)
	ackSlots := make(chan struct{}, pipelineDepth)
	readerErrCh := make(chan error, 1)

	requeueAll := func() {
		inFlightMu.Lock()
		var batch []WorkItem
		for id, wi := range inFlight {
			batch = append(batch, wi)
			delete(inFlight, id)
		}
		inFlightMu.Unlock()
		if len(batch) > 0 {
			wq.RequeueBatch(batch)
		}
	}

	// Reader goroutine for pipelined ACKs/NACKs.
	readerDone := make(chan struct{})
	go func() {
		defer close(readerDone)
		var hdrBuf [protocol.FrameHeaderSize]byte
		for {
			fh, err := protocol.ReadFrameHeader(conn, &hdrBuf)
			if err != nil {
				readerErrCh <- err
				return
			}
			inFlightMu.Lock()
			wi, ok := inFlight[fh.WorkID]
			if ok {
				delete(inFlight, fh.WorkID)
			}
			inFlightMu.Unlock()

			if !ok {
				continue
			}

			switch fh.Op {
			case protocol.OpAck:
				s.ackedMu.Lock()
				already := s.ackedSet[wi.WorkID]
				if !already {
					s.ackedSet[wi.WorkID] = true
				}
				s.ackedMu.Unlock()
				if !already {
					s.bytesDone.Add(wi.TotalBytes)
					s.completedCount.Add(1)
				}
				wq.Ack()
			case protocol.OpNack:
				wq.Requeue(wi)
			}
			select {
			case <-ackSlots:
			default:
			}
		}
	}()

	for {
		if ctx.Err() != nil || s.pausedFlag.Load() || s.canceledFlag.Load() {
			requeueAll()
			return nil
		}

		// Acquire pipeline slot before popping work.
		select {
		case ackSlots <- struct{}{}:
		case err := <-readerErrCh:
			requeueAll()
			return err
		case <-ctx.Done():
			requeueAll()
			return nil
		}

		wi, ok := wq.Pop()
		if !ok {
			<-ackSlots
			break
		}

		inFlightMu.Lock()
		inFlight[wi.WorkID] = wi
		inFlightMu.Unlock()

		var werr error
		if wi.Kind == WorkChunk {
			werr = s.writeChunkFrame(conn, laneID, wi)
		} else {
			werr = s.writeMicroPackFrame(conn, laneID, wi)
		}
		if werr != nil {
			requeueAll()
			return werr
		}
	}

	// Send OpLaneDone once all work written, then wait for remaining in-flight ACKs.
	waitDone := time.NewTimer(15 * time.Second)
	defer waitDone.Stop()
	for {
		inFlightMu.Lock()
		n := len(inFlight)
		inFlightMu.Unlock()
		if n == 0 {
			break
		}
		select {
		case err := <-readerErrCh:
			requeueAll()
			return err
		case <-ctx.Done():
			requeueAll()
			return nil
		case <-waitDone.C:
			requeueAll()
			return fmt.Errorf("timed out waiting for %d ACKs", n)
		default:
			time.Sleep(5 * time.Millisecond)
		}
	}

	var doneBuf [protocol.FrameHeaderSize]byte
	protocol.EncodeFrameHeader(doneBuf[:], protocol.FrameHeader{Op: protocol.OpLaneDone})
	_, _ = conn.Write(doneBuf[:])
	_ = conn.Close()
	<-readerDone
	return nil
}

func (s *SendSession) writeChunkFrame(conn net.Conn, laneID int, wi WorkItem) error {
	f, err := s.getFile(wi.FileIndex)
	if err != nil {
		return err
	}
	payloadLen := protocol.ChunkMetaSize + int(wi.Length)
	totalLen := protocol.FrameHeaderSize + payloadLen

	bufPtr := s.bufPool.Get().(*[]byte)
	buf := *bufPtr
	if cap(buf) < totalLen {
		buf = make([]byte, totalLen)
		*bufPtr = buf
	} else {
		buf = buf[:totalLen]
	}
	defer s.bufPool.Put(bufPtr)

	payload := buf[protocol.FrameHeaderSize:totalLen]
	protocol.EncodeChunkMeta(payload[:protocol.ChunkMetaSize], protocol.ChunkMeta{
		FileIndex: uint32(wi.FileIndex),
		Offset:    wi.Offset,
		RawLen:    uint32(wi.Length),
	})

	rawDst := payload[protocol.ChunkMetaSize:]
	n, err := f.ReadAt(rawDst, wi.Offset)
	if err != nil && err != io.EOF {
		return fmt.Errorf("ReadAt file %d offset %d: %w", wi.FileIndex, wi.Offset, err)
	}
	if int64(n) != wi.Length {
		return fmt.Errorf("short read file %d: got %d want %d", wi.FileIndex, n, wi.Length)
	}

	crc := protocol.Checksum(payload)
	protocol.EncodeFrameHeader(buf[:protocol.FrameHeaderSize], protocol.FrameHeader{
		Op:         protocol.OpChunkData,
		WorkID:     wi.WorkID,
		PayloadLen: uint32(payloadLen),
		CRC32C:     crc,
	})

	if _, err := conn.Write(buf[:totalLen]); err != nil {
		return err
	}
	if laneID >= 0 && laneID < 16 {
		s.laneBytes[laneID].Add(wi.Length)
	}
	return nil
}

func (s *SendSession) writeMicroPackFrame(conn net.Conn, laneID int, wi WorkItem) error {
	// Pre-compute exact pack size: 4 + sum(12 + fileSize).
	payloadLen := 4
	for _, fidx := range wi.FileIndices {
		payloadLen += 12 + int(s.Manifest.Files[fidx].Size)
	}
	totalLen := protocol.FrameHeaderSize + payloadLen

	buf := make([]byte, totalLen)
	payload := buf[protocol.FrameHeaderSize:]
	binary.BigEndian.PutUint32(payload[0:4], uint32(len(wi.FileIndices)))
	pos := 4
	for _, fidx := range wi.FileIndices {
		entry := s.Manifest.Files[fidx]
		sz := int(entry.Size)
		content := payload[pos+12 : pos+12+sz]
		if sz > 0 {
			data, err := os.ReadFile(s.SrcPaths[fidx])
			if err != nil {
				return fmt.Errorf("read micro-file %s: %w", s.SrcPaths[fidx], err)
			}
			if len(data) != sz {
				return fmt.Errorf("micro-file %s size changed (%d -> %d)", s.SrcPaths[fidx], sz, len(data))
			}
			copy(content, data)
		}
		binary.BigEndian.PutUint32(payload[pos:pos+4], uint32(fidx))
		binary.BigEndian.PutUint32(payload[pos+4:pos+8], uint32(sz))
		binary.BigEndian.PutUint32(payload[pos+8:pos+12], protocol.Checksum(content))
		pos += 12 + sz
	}

	crc := protocol.Checksum(payload)
	protocol.EncodeFrameHeader(buf[:protocol.FrameHeaderSize], protocol.FrameHeader{
		Op:         protocol.OpMicroPack,
		WorkID:     wi.WorkID,
		PayloadLen: uint32(payloadLen),
		CRC32C:     crc,
	})

	if _, err := conn.Write(buf[:totalLen]); err != nil {
		return err
	}
	if laneID >= 0 && laneID < 16 {
		s.laneBytes[laneID].Add(wi.TotalBytes)
	}
	return nil
}
