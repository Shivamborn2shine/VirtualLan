package transfer

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"vlan/internal/config"
)

type testNode struct {
	store  *config.Store
	engine *Engine
	http   *httptest.Server
	port   int
	dir    string
}

func newTestNode(t *testing.T, name string, autoAccept bool) *testNode {
	t.Helper()
	cfgDir := t.TempDir()
	saveDir := t.TempDir()
	store, err := config.Open(cfgDir, name, saveDir)
	if err != nil {
		t.Fatalf("config.Open: %v", err)
	}
	_, _ = store.Update(config.UpdatePatch{AutoAcceptTrusted: &autoAccept})

	eng := NewEngine(store, 0, nil, nil)
	if err := eng.Start(); err != nil {
		t.Fatalf("eng.Start: %v", err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/p2p/offer", func(w http.ResponseWriter, r *http.Request) {
		var m Manifest
		if err := json.NewDecoder(r.Body).Decode(&m); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		resp, err := eng.HandleOffer(&m)
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		_ = json.NewEncoder(w).Encode(resp)
	})
	mux.HandleFunc("/p2p/status/", func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimPrefix(r.URL.Path, "/p2p/status/")
		resp, ok := eng.OfferStatus(id)
		if !ok {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(resp)
	})
	ts := httptest.NewServer(mux)
	u, _ := url.Parse(ts.URL)
	p, _ := strconv.Atoi(u.Port())

	t.Cleanup(func() {
		ts.Close()
		eng.Stop()
	})
	return &testNode{store: store, engine: eng, http: ts, port: p, dir: saveDir}
}

func fileSHA256(t *testing.T, p string) string {
	t.Helper()
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("read %s: %v", p, err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func writeRandomFile(t *testing.T, p string, size int64) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, size)
	if _, err := rand.Read(buf); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, buf, 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(buf)
	return hex.EncodeToString(sum[:])
}

func waitForStatus(t *testing.T, eng *Engine, id, want string, timeout time.Duration) TransferSnapshot {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		for _, sn := range eng.Snapshots() {
			if sn.TransferID == id {
				if sn.Status == want {
					return sn
				}
				if sn.Status == StatusFailed || sn.Status == StatusRejected {
					t.Fatalf("transfer %s entered %s: %s", id, sn.Status, sn.Error)
				}
			}
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for transfer %s to reach %s", id, want)
	return TransferSnapshot{}
}

func TestLargeFileMultiLaneTransfer(t *testing.T) {
	sender := newTestNode(t, "Laptop-A", true)
	receiver := newTestNode(t, "Laptop-B", true)
	_ = receiver.store.SetTrusted(sender.store.Get().DeviceID, "Laptop-A", true)

	src := filepath.Join(t.TempDir(), "payload-40mb.bin")
	wantHash := writeRandomFile(t, src, 40*1024*1024)

	snap, err := sender.engine.StartSend(
		receiver.store.Get().DeviceID,
		"Laptop-B",
		"127.0.0.1",
		receiver.port,
		receiver.engine.DataPort(),
		[]string{src},
		8,
	)
	if err != nil {
		t.Fatalf("StartSend: %v", err)
	}

	done := waitForStatus(t, sender.engine, snap.TransferID, StatusCompleted, 30*time.Second)
	waitForStatus(t, receiver.engine, snap.TransferID, StatusCompleted, 10*time.Second)

	dst := filepath.Join(receiver.dir, "payload-40mb.bin")
	gotHash := fileSHA256(t, dst)
	if gotHash != wantHash {
		t.Fatalf("SHA-256 mismatch: got %s want %s", gotHash, wantHash)
	}
	t.Logf("40 MB 8-lane transfer completed in %.2f MB/s avg", done.AvgMBps)
}

func TestMicroFileFolderTurboTransfer(t *testing.T) {
	sender := newTestNode(t, "Laptop-A", true)
	receiver := newTestNode(t, "Laptop-B", true)
	_ = receiver.store.SetTrusted(sender.store.Get().DeviceID, "Laptop-A", true)

	srcRoot := filepath.Join(t.TempDir(), "ProjectFolder")
	wantHashes := make(map[string]string)

	for i := 0; i < 300; i++ {
		sub := fmt.Sprintf("sub_%02d/deep_%02d", i%10, i%5)
		rel := filepath.Join(sub, fmt.Sprintf("file_%03d.dat", i))
		sz := int64(100 + (i*173)%49900) // 100B to ~50KB
		wantHashes[rel] = writeRandomFile(t, filepath.Join(srcRoot, rel), sz)
	}
	emptyDirs := []string{"empty_a", "empty_b/nested_empty", "empty_c"}
	for _, ed := range emptyDirs {
		if err := os.MkdirAll(filepath.Join(srcRoot, ed), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	snap, err := sender.engine.StartSend(
		receiver.store.Get().DeviceID,
		"Laptop-B",
		"127.0.0.1",
		receiver.port,
		receiver.engine.DataPort(),
		[]string{srcRoot},
		6,
	)
	if err != nil {
		t.Fatalf("StartSend: %v", err)
	}
	if snap.ModeLabel != "Micro-Pack Turbo" {
		t.Fatalf("expected Micro-Pack Turbo mode, got %s", snap.ModeLabel)
	}

	waitForStatus(t, sender.engine, snap.TransferID, StatusCompleted, 30*time.Second)
	waitForStatus(t, receiver.engine, snap.TransferID, StatusCompleted, 10*time.Second)

	dstRoot := filepath.Join(receiver.dir, "ProjectFolder")
	for rel, wantHash := range wantHashes {
		gotHash := fileSHA256(t, filepath.Join(dstRoot, rel))
		if gotHash != wantHash {
			t.Fatalf("hash mismatch for %s", rel)
		}
	}
	for _, ed := range emptyDirs {
		info, err := os.Stat(filepath.Join(dstRoot, ed))
		if err != nil || !info.IsDir() {
			t.Fatalf("empty dir missing on receiver: %s (%v)", ed, err)
		}
	}
	t.Logf("300 micro-files + 3 empty dirs verified bit-for-bit!")
}

func TestPauseResumeIntegrity(t *testing.T) {
	sender := newTestNode(t, "Laptop-A", true)
	receiver := newTestNode(t, "Laptop-B", true)
	_ = receiver.store.SetTrusted(sender.store.Get().DeviceID, "Laptop-A", true)

	src := filepath.Join(t.TempDir(), "resume-48mb.bin")
	wantHash := writeRandomFile(t, src, 48*1024*1024)

	snap, err := sender.engine.StartSend(
		receiver.store.Get().DeviceID,
		"Laptop-B",
		"127.0.0.1",
		receiver.port,
		receiver.engine.DataPort(),
		[]string{src},
		4,
	)
	if err != nil {
		t.Fatalf("StartSend: %v", err)
	}

	// Pause once active (or even mid-transfer).
	deadline := time.Now().Add(10 * time.Second)
	paused := false
	for time.Now().Before(deadline) {
		for _, sn := range sender.engine.Snapshots() {
			if sn.TransferID == snap.TransferID && (sn.BytesDone > 4*1024*1024 || sn.Status == StatusCompleted) {
				if sn.Status == StatusActive {
					_ = sender.engine.PauseTransfer(snap.TransferID)
					paused = true
				}
				break
			}
		}
		if paused {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	if paused {
		waitForStatus(t, sender.engine, snap.TransferID, StatusPaused, 10*time.Second)
		if err := sender.engine.ResumeTransfer(snap.TransferID); err != nil {
			t.Fatalf("ResumeTransfer: %v", err)
		}
	}

	waitForStatus(t, sender.engine, snap.TransferID, StatusCompleted, 30*time.Second)
	waitForStatus(t, receiver.engine, snap.TransferID, StatusCompleted, 10*time.Second)

	dst := filepath.Join(receiver.dir, "resume-48mb.bin")
	gotHash := fileSHA256(t, dst)
	if gotHash != wantHash {
		t.Fatalf("SHA-256 mismatch after pause/resume: got %s want %s", gotHash, wantHash)
	}
	t.Logf("48 MB pause/resume verified (paused=%v)", paused)
}

func TestSpeedBenchmark(t *testing.T) {
	sender := newTestNode(t, "Laptop-A", true)
	receiver := newTestNode(t, "Laptop-B", true)

	res, err := sender.engine.RunSpeedBenchmark(context.Background(), "127.0.0.1", receiver.engine.DataPort(), 4, 500*time.Millisecond)
	if err != nil {
		t.Fatalf("RunSpeedBenchmark: %v", err)
	}
	if res.MBps <= 0 || res.Mbps <= 0 {
		t.Fatalf("expected positive benchmark throughput, got %+v", res)
	}
	t.Logf("Loopback 4-lane benchmark: %.2f MB/s (%.1f Mbps), rec lanes=%d", res.MBps, res.Mbps, res.RecommendedLanes)
}
