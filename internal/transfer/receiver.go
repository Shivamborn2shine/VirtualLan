package transfer

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"vlan/internal/protocol"
)

const (
	unpackWorkers     = 8
	maxFramePayload   = 24 * 1024 * 1024 // 24 MB safety limit
	benchScratchBytes = 4 * 1024 * 1024
)

type unpackJob struct {
	workID uint32
	laneID int
	data   []byte
	conn   net.Conn
	wmu    *sync.Mutex
}

// ReceiveSession tracks an incoming HyperLane transfer.
type ReceiveSession struct {
	mu             sync.Mutex
	Manifest       *Manifest
	SaveDir        string
	Status         string // pending | accepted | active | paused | completed | rejected | canceled | failed
	Error          string
	Lanes          int
	CreatedAt      time.Time
	StartedAt      time.Time
	CompletedAt    time.Time
	Resume         *ResumeState
	AutoAccepted   bool
	Resumed        bool
	partFiles      map[int]*os.File
	createdDirs    map[string]bool
	bytesDone      atomic.Int64
	laneBytes      [16]atomic.Int64
	lastFlushUnix  atomic.Int64
	completedCount atomic.Int32
	unpackCh       chan unpackJob
	unpackWG       sync.WaitGroup
	unpackClosed   bool
	doneCh         chan struct{}
	onceDone       sync.Once
	onUpdate       func()
}

func newReceiveSession(m *Manifest, saveDir string, autoAccept bool, onUpdate func()) (*ReceiveSession, error) {
	rs, resumed, err := LoadOrCreateResumeState(saveDir, m.TransferID, m.TotalWorkItems)
	if err != nil {
		return nil, err
	}

	s := &ReceiveSession{
		Manifest:     m,
		SaveDir:      saveDir,
		Status:       StatusPending,
		CreatedAt:    time.Now(),
		Resume:       rs,
		AutoAccepted: autoAccept,
		Resumed:      resumed,
		partFiles:    make(map[int]*os.File),
		createdDirs:  make(map[string]bool),
		doneCh:       make(chan struct{}),
		onUpdate:     onUpdate,
	}
	s.bytesDone.Store(rs.Bytes())
	s.completedCount.Store(int32(rs.DoneCount()))
	if autoAccept {
		s.Status = StatusAccepted
	}
	return s, nil
}

// Prepare opens/pre-allocates destination files and starts the micro-file unpack pool.
func (s *ReceiveSession) Prepare() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.Status == StatusActive {
		return nil
	}
	if err := os.MkdirAll(s.SaveDir, 0o755); err != nil {
		return err
	}

	// Track deduplicated paths per transfer when starting fresh.
	usedDest := make(map[string]bool)
	for _, entry := range s.Manifest.Files {
		dest, exists := s.Resume.DestPaths[entry.Index]
		if !exists || dest == "" {
			sanitized, err := SanitizeRelPath(s.SaveDir, entry.RelPath)
			if err != nil {
				return err
			}
			dest = sanitized
			if !s.Resumed {
				dest = deduplicatePath(dest, usedDest)
			}
			usedDest[strings.ToLower(dest)] = true
			s.Resume.DestPaths[entry.Index] = dest
			s.Resume.dirty = true
		}

		parentDir := filepath.Dir(dest)
		if !s.createdDirs[parentDir] {
			if err := os.MkdirAll(parentDir, 0o755); err != nil {
				return err
			}
			s.createdDirs[parentDir] = true
		}

		if !entry.IsMicro {
			partPath, ok := s.Resume.PartPaths[entry.Index]
			if !ok || partPath == "" {
				partPath = dest + ".vlanpart"
				s.Resume.PartPaths[entry.Index] = partPath
				s.Resume.dirty = true
			}
			f, err := os.OpenFile(partPath, os.O_CREATE|os.O_RDWR, 0o644)
			if err != nil {
				s.closePartFilesLocked()
				return fmt.Errorf("open part %s: %w", partPath, err)
			}
			if st, serr := f.Stat(); serr == nil && st.Size() != entry.Size {
				if err := f.Truncate(entry.Size); err != nil {
					f.Close()
					s.closePartFilesLocked()
					return fmt.Errorf("preallocate %s: %w", partPath, err)
				}
			}
			s.partFiles[entry.Index] = f
		}
	}

	if s.StartedAt.IsZero() {
		s.StartedAt = time.Now()
	}
	s.Status = StatusActive
	_ = s.Resume.Flush()

	if s.Manifest.MicroFiles > 0 && s.unpackCh == nil {
		s.unpackCh = make(chan unpackJob, 32)
		s.unpackClosed = false
		for i := 0; i < unpackWorkers; i++ {
			s.unpackWG.Add(1)
			go s.unpackWorker()
		}
	}

	// Handle empty-directory-only transfers immediately.
	if s.Manifest.TotalWorkItems == 0 {
		go s.finalize()
	}
	return nil
}

func (s *ReceiveSession) ensureDir(dir string) error {
	s.mu.Lock()
	if s.createdDirs[dir] {
		s.mu.Unlock()
		return nil
	}
	s.mu.Unlock()

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	s.mu.Lock()
	s.createdDirs[dir] = true
	s.mu.Unlock()
	return nil
}

func (s *ReceiveSession) unpackWorker() {
	defer s.unpackWG.Done()
	for job := range s.unpackCh {
		err := s.extractMicroPack(job.workID, job.laneID, job.data)
		if err != nil {
			log.Printf("[receiver] micro-pack %d failed: %v", job.workID, err)
			job.wmu.Lock()
			_ = protocol.WriteAck(job.conn, protocol.OpNack, job.workID)
			job.wmu.Unlock()
			continue
		}
		// If this pack finished the session, finalize BEFORE sending final ACK.
		if uint32(s.completedCount.Load()) >= s.Manifest.TotalWorkItems && s.Manifest.TotalWorkItems > 0 {
			s.finalize()
		}
		job.wmu.Lock()
		_ = protocol.WriteAck(job.conn, protocol.OpAck, job.workID)
		job.wmu.Unlock()
	}
}

func (s *ReceiveSession) extractMicroPack(workID uint32, laneID int, data []byte) error {
	if len(data) < 4 {
		return fmt.Errorf("truncated micro-pack")
	}
	count := binary.BigEndian.Uint32(data[0:4])
	pos := 4
	var packBytes int64
	for i := uint32(0); i < count; i++ {
		if pos+12 > len(data) {
			return fmt.Errorf("truncated micro-pack header at entry %d", i)
		}
		fileIdx := int(binary.BigEndian.Uint32(data[pos : pos+4]))
		dataLen := int(binary.BigEndian.Uint32(data[pos+4 : pos+8]))
		wantCRC := binary.BigEndian.Uint32(data[pos+8 : pos+12])
		pos += 12
		if pos+dataLen > len(data) {
			return fmt.Errorf("truncated micro-pack data at entry %d", i)
		}
		content := data[pos : pos+dataLen]
		pos += dataLen
		if protocol.Checksum(content) != wantCRC {
			return fmt.Errorf("file %d CRC32C mismatch in micro-pack %d", fileIdx, workID)
		}

		s.mu.Lock()
		dest, ok := s.Resume.DestPaths[fileIdx]
		s.mu.Unlock()
		if !ok || dest == "" {
			return fmt.Errorf("unknown file index %d", fileIdx)
		}
		if err := s.ensureDir(filepath.Dir(dest)); err != nil {
			return err
		}
		if err := os.WriteFile(dest, content, 0o644); err != nil {
			return fmt.Errorf("write micro-file %s: %w", dest, err)
		}
		packBytes += int64(dataLen)
	}

	if s.Resume.MarkDone(workID, packBytes) {
		s.bytesDone.Add(packBytes)
		if laneID >= 0 && laneID < 16 {
			s.laneBytes[laneID].Add(packBytes)
		}
		s.completedCount.Add(1)
		s.maybeFlushResume()
	}
	return nil
}

func (s *ReceiveSession) handleChunk(workID uint32, laneID int, payload []byte) error {
	if len(payload) < protocol.ChunkMetaSize {
		return fmt.Errorf("truncated chunk meta")
	}
	meta := protocol.DecodeChunkMeta(payload[:protocol.ChunkMetaSize])
	raw := payload[protocol.ChunkMetaSize:]
	if uint32(len(raw)) != meta.RawLen {
		return fmt.Errorf("chunk raw length mismatch: got %d want %d", len(raw), meta.RawLen)
	}

	s.mu.Lock()
	f, ok := s.partFiles[int(meta.FileIndex)]
	s.mu.Unlock()
	if !ok || f == nil {
		return fmt.Errorf("no open part file for index %d", meta.FileIndex)
	}

	if _, err := f.WriteAt(raw, meta.Offset); err != nil {
		return fmt.Errorf("WriteAt file %d offset %d: %w", meta.FileIndex, meta.Offset, err)
	}

	n := int64(len(raw))
	if s.Resume.MarkDone(workID, n) {
		s.bytesDone.Add(n)
		if laneID >= 0 && laneID < 16 {
			s.laneBytes[laneID].Add(n)
		}
		s.completedCount.Add(1)
		s.maybeFlushResume()
	}
	return nil
}

func (s *ReceiveSession) maybeFlushResume() {
	now := time.Now().UnixMilli()
	prev := s.lastFlushUnix.Load()
	if now-prev >= 500 && s.lastFlushUnix.CompareAndSwap(prev, now) {
		_ = s.Resume.Flush()
	}
}

func (s *ReceiveSession) finalize() {
	s.onceDone.Do(func() {
		s.mu.Lock()
		if s.Status == StatusCanceled || s.Status == StatusRejected {
			s.closePartFilesLocked()
			s.mu.Unlock()
			close(s.doneCh)
			return
		}
		s.closePartFilesLocked()

		// Atomically rename every .vlanpart file into its final path.
		var renameErr error
		for _, entry := range s.Manifest.Files {
			if entry.IsMicro {
				continue
			}
			partPath := s.Resume.PartPaths[entry.Index]
			destPath := s.Resume.DestPaths[entry.Index]
			if partPath == "" || destPath == "" {
				continue
			}
			_ = os.Remove(destPath)
			if err := os.Rename(partPath, destPath); err != nil {
				renameErr = fmt.Errorf("rename %s -> %s: %w", partPath, destPath, err)
				break
			}
		}

		// Create empty directories recorded in the manifest.
		if renameErr == nil {
			for _, emptyRel := range s.Manifest.EmptyDirs {
				if dirPath, err := SanitizeRelPath(s.SaveDir, emptyRel); err == nil {
					_ = os.MkdirAll(dirPath, 0o755)
				}
			}
		}

		if renameErr != nil {
			s.Status = StatusFailed
			s.Error = renameErr.Error()
		} else {
			s.Status = StatusCompleted
			s.CompletedAt = time.Now()
			s.Resume.Delete()
		}
		s.mu.Unlock()

		close(s.doneCh)
		if s.onUpdate != nil {
			s.onUpdate()
		}
	})
}

func (s *ReceiveSession) closePartFilesLocked() {
	for idx, f := range s.partFiles {
		if f != nil {
			_ = f.Close()
		}
		delete(s.partFiles, idx)
	}
}

func (s *ReceiveSession) closeResources(deleteParts bool) {
	s.mu.Lock()
	if s.unpackCh != nil && !s.unpackClosed {
		s.unpackClosed = true
		close(s.unpackCh)
	}
	s.closePartFilesLocked()
	if deleteParts {
		for _, p := range s.Resume.PartPaths {
			if p != "" {
				_ = os.Remove(p)
			}
		}
		s.Resume.Delete()
	} else {
		_ = s.Resume.Flush()
	}
	s.mu.Unlock()
	if s.unpackCh != nil {
		s.unpackWG.Wait()
	}
}

func (s *ReceiveSession) primaryDestPath() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.Manifest.Files) == 1 {
		if d, ok := s.Resume.DestPaths[0]; ok && d != "" {
			return d
		}
	}
	if len(s.Manifest.Files) > 0 {
		rel := s.Manifest.Files[0].RelPath
		if idx := strings.IndexByte(rel, '/'); idx > 0 {
			top := rel[:idx]
			if p, err := SanitizeRelPath(s.SaveDir, top); err == nil {
				return p
			}
		}
	}
	return s.SaveDir
}

func deduplicatePath(dest string, used map[string]bool) string {
	exists := func(p string) bool {
		if used[strings.ToLower(p)] {
			return true
		}
		_, err := os.Stat(p)
		return err == nil
	}
	if !exists(dest) {
		return dest
	}
	dir := filepath.Dir(dest)
	base := filepath.Base(dest)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	for i := 1; i < 10000; i++ {
		candidate := filepath.Join(dir, fmt.Sprintf("%s (%d)%s", stem, i, ext))
		if !exists(candidate) {
			return candidate
		}
	}
	return dest
}

func (e *Engine) handleDataConn(conn net.Conn) {
	defer conn.Close()
	protocol.TuneTCPSocket(conn)

	r := bufio.NewReaderSize(conn, 256*1024)
	hello, err := protocol.ReadHello(r)
	if err != nil {
		return
	}

	if hello.Mode == protocol.ModeBenchmark {
		e.handleBenchmarkConn(conn, r)
		return
	}

	e.mu.RLock()
	sess, ok := e.receivers[hello.TransferID]
	e.mu.RUnlock()
	if !ok {
		return
	}

	if err := sess.Prepare(); err != nil {
		log.Printf("[receiver] prepare failed for %s: %v", hello.TransferID, err)
		return
	}

	laneID := int(hello.LaneID)
	sess.mu.Lock()
	if laneID+1 > sess.Lanes {
		sess.Lanes = laneID + 1
	}
	sess.mu.Unlock()

	var hdrBuf [protocol.FrameHeaderSize]byte
	var wmu sync.Mutex

	for {
		fh, err := protocol.ReadFrameHeader(r, &hdrBuf)
		if err != nil {
			_ = sess.Resume.Flush()
			return
		}
		if fh.Op == protocol.OpLaneDone {
			_ = sess.Resume.Flush()
			if uint32(sess.completedCount.Load()) >= sess.Manifest.TotalWorkItems && sess.Manifest.TotalWorkItems > 0 {
				// Wait for any async unpack jobs before finalizing if needed
				sess.mu.Lock()
				hasUnpack := sess.unpackCh != nil
				sess.mu.Unlock()
				if !hasUnpack {
					sess.finalize()
				}
			}
			return
		}
		if fh.PayloadLen > maxFramePayload {
			return
		}

		payload := make([]byte, fh.PayloadLen)
		if fh.PayloadLen > 0 {
			if _, err := io.ReadFull(r, payload); err != nil {
				_ = sess.Resume.Flush()
				return
			}
		}

		if protocol.Checksum(payload) != fh.CRC32C {
			wmu.Lock()
			_ = protocol.WriteAck(conn, protocol.OpNack, fh.WorkID)
			wmu.Unlock()
			continue
		}

		switch fh.Op {
		case protocol.OpChunkData:
			if err := sess.handleChunk(fh.WorkID, laneID, payload); err != nil {
				log.Printf("[receiver] chunk %d error: %v", fh.WorkID, err)
				wmu.Lock()
				_ = protocol.WriteAck(conn, protocol.OpNack, fh.WorkID)
				wmu.Unlock()
				continue
			}
			if uint32(sess.completedCount.Load()) >= sess.Manifest.TotalWorkItems && sess.Manifest.TotalWorkItems > 0 {
				sess.finalize()
			}
			wmu.Lock()
			_ = protocol.WriteAck(conn, protocol.OpAck, fh.WorkID)
			wmu.Unlock()

		case protocol.OpMicroPack:
			sess.mu.Lock()
			ch := sess.unpackCh
			closed := sess.unpackClosed
			sess.mu.Unlock()
			if ch != nil && !closed {
				ch <- unpackJob{
					workID: fh.WorkID,
					laneID: laneID,
					data:   payload,
					conn:   conn,
					wmu:    &wmu,
				}
			} else {
				if err := sess.extractMicroPack(fh.WorkID, laneID, payload); err != nil {
					wmu.Lock()
					_ = protocol.WriteAck(conn, protocol.OpNack, fh.WorkID)
					wmu.Unlock()
					continue
				}
				if uint32(sess.completedCount.Load()) >= sess.Manifest.TotalWorkItems && sess.Manifest.TotalWorkItems > 0 {
					sess.finalize()
				}
				wmu.Lock()
				_ = protocol.WriteAck(conn, protocol.OpAck, fh.WorkID)
				wmu.Unlock()
			}
		}
	}
}

func (e *Engine) handleBenchmarkConn(conn net.Conn, r io.Reader) {
	scratch := make([]byte, benchScratchBytes)
	var hdrBuf [protocol.FrameHeaderSize]byte
	var totalBytes uint64
	start := time.Now()

	for {
		fh, err := protocol.ReadFrameHeader(r, &hdrBuf)
		if err != nil {
			return
		}
		if fh.Op == protocol.OpLaneDone {
			elapsedMs := uint32(time.Since(start).Milliseconds())
			if elapsedMs == 0 {
				elapsedMs = 1
			}
			_ = protocol.WriteBenchDone(conn, totalBytes, elapsedMs)
			return
		}
		if fh.Op != protocol.OpBenchData {
			return
		}
		rem := int(fh.PayloadLen)
		for rem > 0 {
			chunk := rem
			if chunk > len(scratch) {
				chunk = len(scratch)
			}
			n, err := io.ReadFull(r, scratch[:chunk])
			if err != nil {
				return
			}
			totalBytes += uint64(n)
			rem -= n
		}
	}
}
