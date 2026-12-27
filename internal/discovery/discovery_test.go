package discovery

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"

	"vlan/internal/config"
	"vlan/internal/netinfo"
)

func TestAddManualPeerAndScore(t *testing.T) {
	cfgDir := t.TempDir()
	saveDir := t.TempDir()
	store, err := config.Open(cfgDir, "Laptop-A", saveDir)
	if err != nil {
		t.Fatalf("config.Open: %v", err)
	}
	ni := netinfo.NewCollector()
	defer ni.Close()

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(Beacon{
			DeviceID:      "peer-b-123",
			DeviceName:    "Laptop-B",
			OS:            "windows",
			HTTPPort:      47891,
			DataPort:      47892,
			IPs:           []string{"127.0.0.1"},
			LinkLabel:     "Ethernet • 1000 Mbps",
			LinkSpeedMbps: 1000,
			Version:       1,
		})
	}))
	defer ts.Close()

	u, _ := url.Parse(ts.URL)
	port, _ := strconv.Atoi(u.Port())

	svc := NewService(store, ni, 0, 47891, 47892, nil)
	peer, err := svc.AddManualPeer(u.Hostname(), port)
	if err != nil {
		t.Fatalf("AddManualPeer: %v", err)
	}
	if peer.DeviceID != "peer-b-123" || peer.DeviceName != "Laptop-B" {
		t.Fatalf("unexpected peer: %+v", peer)
	}
	if !peer.Online || !peer.Manual {
		t.Fatalf("expected online manual peer: %+v", peer)
	}
	if peer.ConnectionScore < 50 {
		t.Fatalf("expected reasonable connection score, got %d", peer.ConnectionScore)
	}
	list := svc.List()
	if len(list) != 1 {
		t.Fatalf("expected 1 peer in list, got %d", len(list))
	}
}
