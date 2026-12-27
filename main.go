package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"

	"vlan/internal/config"
	"vlan/internal/discovery"
	"vlan/internal/netinfo"
	"vlan/internal/protocol"
	"vlan/internal/server"
	"vlan/internal/syswin"
	"vlan/internal/transfer"
)

func main() {
	httpPort := flag.Int("port", protocol.DefaultHTTPPort, "HTTP control & WebSocket port")
	dataPort := flag.Int("data-port", protocol.DefaultDataPort, "HyperLane binary data TCP port")
	discPort := flag.Int("discovery-port", protocol.DefaultDiscoveryPort, "UDP discovery broadcast/multicast port")
	nameOverride := flag.String("name", "", "Override displayed device name")
	saveDirOverride := flag.String("save-dir", "", "Override default receive directory")
	configDir := flag.String("config-dir", "", "Override config directory")
	noBrowser := flag.Bool("no-browser", false, "Do not auto-open browser UI on startup")
	flag.Parse()

	cfg, err := config.Open(*configDir, *nameOverride, *saveDirOverride)
	if err != nil {
		log.Fatalf("config init failed: %v", err)
	}

	ni := netinfo.NewCollector()
	defer ni.Close()

	hub := server.NewHub()

	var srv *server.Server
	eng := transfer.NewEngine(
		cfg,
		*dataPort,
		func(snaps []transfer.TransferSnapshot) {
			if srv != nil {
				srv.BroadcastTransfers(snaps)
			}
		},
		func(offer transfer.TransferSnapshot) {
			if srv != nil {
				srv.BroadcastOffer(offer)
			}
		},
	)
	if err := eng.Start(); err != nil {
		log.Fatalf("transfer engine failed: %v", err)
	}
	defer eng.Stop()

	disc := discovery.NewService(
		cfg,
		ni,
		*discPort,
		*httpPort,
		eng.DataPort(),
		func(peers []discovery.PeerInfo) {
			if srv != nil {
				srv.BroadcastPeers(peers)
			}
		},
	)
	disc.Start()
	defer disc.Stop()

	uiFS, err := getEmbeddedUIFS()
	if err != nil {
		log.Fatalf("embedded UI error: %v", err)
	}

	srv = server.New(cfg, ni, disc, eng, hub, *httpPort, uiFS)
	if err := srv.Start(); err != nil {
		log.Fatalf("HTTP server failed: %v", err)
	}
	defer srv.Stop()

	c := cfg.Get()
	localInfo := ni.Get()
	localURL := fmt.Sprintf("http://127.0.0.1:%d", *httpPort)
	guestURL := fmt.Sprintf("http://%s:%d/guest", localInfo.PrimaryIP, *httpPort)

	fmt.Println("==========================================================")
	fmt.Println("  VLan HyperBeam v1 — Same-Network Turbo File Transfer")
	fmt.Println("==========================================================")
	fmt.Printf("  Device:      %s (%s)\n", c.DeviceName, c.DeviceID[:8])
	fmt.Printf("  Network:     %s (%s)\n", localInfo.PrimaryLinkLabel, localInfo.PrimaryIP)
	fmt.Printf("  Save Dir:    %s\n", c.SaveDir)
	fmt.Printf("  Ports:       UDP %d | HTTP %d | HyperLane TCP %d\n", *discPort, *httpPort, eng.DataPort())
	fmt.Printf("  Control UI:  %s\n", localURL)
	fmt.Printf("  Guest / Exe: %s\n", guestURL)
	fmt.Println("==========================================================")
	fmt.Println("  Press Ctrl+C to stop VLan.")

	if !*noBrowser {
		syswin.OpenBrowser(localURL)
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	<-sigCh
	fmt.Println("\nShutting down VLan HyperBeam...")
}
