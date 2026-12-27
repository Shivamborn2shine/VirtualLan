package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"vlan/internal/config"
	"vlan/internal/discovery"
	"vlan/internal/netinfo"
	"vlan/internal/transfer"
)

func newTestServer(t *testing.T, uiFS fstest.MapFS) *Server {
	t.Helper()
	store, err := config.Open(t.TempDir(), "Test-PC", t.TempDir())
	if err != nil {
		t.Fatalf("config.Open: %v", err)
	}
	ni := netinfo.NewCollector()
	t.Cleanup(ni.Close)
	hub := NewHub()
	t.Cleanup(hub.Close)
	eng := transfer.NewEngine(store, 0, nil, nil)
	disc := discovery.NewService(store, ni, 0, 47891, 47892, nil)
	return New(store, ni, disc, eng, hub, 47891, uiFS)
}

func TestLocalStateNonNullSlices(t *testing.T) {
	srv := newTestServer(t, fstest.MapFS{
		"index.html": {Data: []byte("<html><body>ok</body></html>")},
	})

	req := httptest.NewRequest(http.MethodGet, "/api/local/state", nil)
	req.RemoteAddr = "127.0.0.1:12345"
	rec := httptest.NewRecorder()

	srv.routes().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200, got %d: %s", rec.Code, rec.Body.String())
	}

	body := rec.Body.String()
	for _, want := range []string{`"clipboard":[]`, `"peers":[]`, `"transfers":[]`, `"guestFiles":[]`} {
		if !strings.Contains(body, want) {
			t.Fatalf("expected JSON body to contain %s, got: %s", want, body)
		}
	}

	var parsed struct {
		NetInfo struct {
			Interfaces []any `json:"interfaces"`
		} `json:"netInfo"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &parsed); err != nil {
		t.Fatalf("unmarshal state: %v", err)
	}
	if parsed.NetInfo.Interfaces == nil {
		t.Fatalf("expected netInfo.interfaces to be JSON array, got null: %s", body)
	}
}

func TestSPAAssetMIMETypes(t *testing.T) {
	srv := newTestServer(t, fstest.MapFS{
		"index.html":    {Data: []byte("<!doctype html><html></html>")},
		"assets/app.js": {Data: []byte("export const x = 1;")},
	})

	req := httptest.NewRequest(http.MethodGet, "/assets/app.js", nil)
	req.RemoteAddr = "127.0.0.1:12345"
	rec := httptest.NewRecorder()

	srv.routes().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200, got %d", rec.Code)
	}
	ct := strings.ToLower(rec.Header().Get("Content-Type"))
	if !strings.Contains(ct, "javascript") {
		t.Fatalf("expected javascript Content-Type, got %q", ct)
	}
}
