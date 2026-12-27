# VLan HyperBeam v1

A blazing-fast, single-executable **Windows hybrid native engine + embedded Web UI** built for transferring files and entire folders between two laptops over the same Wi-Fi / LAN network — with **zero cloud**, **zero accounts**, **zero encryption overhead (raw LAN turbo)**, and **hardware-accelerated CRC32C bit-exact verification**.

---

## Download for Windows (64-bit)

- **Download Webpage:** [https://shivamborn2shine.github.io/VirtualLan/](https://shivamborn2shine.github.io/VirtualLan/)
- **Standalone Executable:** [Download `VLan.exe` (8.16 MB)](https://github.com/Shivamborn2shine/VirtualLan/raw/main/VLan.exe)
- **Full Windows Kit (ZIP):** [Download `VLan-Windows-x64.zip` (3.39 MB)](https://github.com/Shivamborn2shine/VirtualLan/raw/main/VLan-Windows-x64.zip) *(includes `VLan.exe`, `Setup-Firewall.bat`, `scripts/setup-firewall.ps1`, and `README.md`)*

> **GitHub Pages setup (one-time):** On GitHub open **Settings → Pages → Build and deployment**, set **Source** to *Deploy from a branch*, select **`main`** and folder **`/docs`**, then save. Your download page goes live at `https://shivamborn2shine.github.io/VirtualLan/`.

---

## Quick Start (2 Windows Laptops on the Same Wi-Fi)

1. **Allow Windows Firewall once** (recommended on both laptops):
   Double-click **`Setup-Firewall.bat`** (opens inbound `UDP 47890` and `TCP 47891–47892`).
2. **Launch `VLan.exe` on Laptop 1:**
   It starts the native HyperLane engine and automatically opens your Control Center at `http://127.0.0.1:47891`.
3. **Beam `VLan.exe` to Laptop 2 over Wi-Fi (no USB stick needed!):**
   - Click **Guest / QR** in the top bar on Laptop 1.
   - Open that LAN URL (e.g. `http://192.168.x.x:47891/guest`) in Laptop 2's browser.
   - Click **Download VLan.exe for Windows** and run it!
4. **Watch Same-Network Radar light up!**
   Both laptops immediately discover each other, measure live RTT (`ms`), display a **Connection Strength Score (0–100)**, and let you run a 1-click **Speed Test** to auto-tune parallel lanes (`4 / 8 / 12 / 16`).

---

## Why It's Faster Than AlterSend / LocalSend on LAN

| Feature | HyperLane v1 (`VLan.exe`) |
| --- | --- |
| **Transport** | Raw unencrypted parallel TCP (`N = 2..16` lanes, `TCP_NODELAY`, 4 MB socket buffers) |
| **Pipelining** | Async 2-in-flight frames per lane with work-stealing dynamic queue |
| **Large Files (≥ 2 MB)** | 4 MB Striped Chunks written concurrently via `WriteAt` to pre-allocated `.vlanpart` files |
| **Small-File Folders (< 2 MB)** | **Micro-Pack Turbo**: packs small files into 4 MB bundles across all lanes + 8-worker parallel disk unpack |
| **Integrity** | Hardware SSE4.2 **CRC32C (Castagnoli)** verified per chunk and per micro-file |
| **Resilience** | Auto-reconnect lane healing + persistent chunk-bitmask **Pause & Resume** |
| **Main USP** | Live Same-Network Radar, Windows Wi-Fi 5/6/7 link telemetry, RTT probe, Connection Strength Score, & 1-click RAM-to-RAM Speed Benchmark |
| **Hybrid UI** | Single portable `.exe` with embedded React Control Center, native Windows OS file/folder dialogs, NTFS Drive Browser, Clipboard Beam, and Guest QR Web Mode |

---

## Architecture & Ports

- **`UDP 47890`**: Dual Broadcast + Multicast (`239.255.47.89`) LAN radar beacons
- **`TCP 47891`**: Hybrid HTTP/WebSocket server
  - `/api/local/*` & `/ws`: **Strictly localhost-only** (native pickers, local drive browser, Explorer reveal)
  - `/p2p/*`: LAN peer negotiation (`ping`, `offer`, `status`, `pause`, `cancel`, `clipboard`)
  - `/guest`, `/api/guest/*`, `/download-agent`: Zero-install Guest Web Mode & direct `VLan.exe` self-download
- **`TCP 47892`**: Dedicated raw binary HyperLane data plane

---

## CLI Flags

```powershell
.\VLan.exe --port 47891 --data-port 47892 --discovery-port 47890 --name "Work-Laptop" --save-dir "D:\Incoming" --no-browser
```

- `--config-dir`: override config folder (default `%APPDATA%\VLan`)
- `--no-browser`: run headless without auto-opening browser

---

## Build from Source

```powershell
.\scripts\build.ps1
```

Outputs a single self-contained `VLan.exe` with the React/Vite UI embedded inside via `//go:embed`.
