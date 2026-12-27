export interface TrustedPeer {
  deviceId: string;
  name: string;
  addedAt: string;
}

export interface AppConfig {
  deviceId: string;
  deviceName: string;
  saveDir: string;
  defaultLanes: number;
  chunkSizeMB: number;
  autoAcceptTrusted: boolean;
  guestModeEnabled: boolean;
  trustedPeers: Record<string, TrustedPeer>;
}

export interface InterfaceInfo {
  name: string;
  ipv4: string;
  broadcast: string;
  subnetMask: string;
  cidr: string;
  linkType: 'ethernet' | 'wifi' | 'hotspot' | 'virtual';
  linkSpeedMbps: number;
  priorityScore: number;
}

export interface WifiInfo {
  ssid: string;
  radioType: string;
  band: string;
  signalPct: number;
  rxMbps: number;
  txMbps: number;
  state: string;
}

export interface LocalNetInfo {
  interfaces: InterfaceInfo[];
  wifi?: WifiInfo;
  primaryIP: string;
  primaryLinkLabel: string;
  primarySpeedMbps: number;
  updatedAt: string;
}

export interface BenchmarkSummary {
  mbps: number;
  MBps: number;
  totalBytes: number;
  durationMs: number;
  lanes: number;
  recommendedLanes: number;
  testedAt: string;
}

export interface PeerInfo {
  deviceId: string;
  deviceName: string;
  os: string;
  httpPort: number;
  dataPort: number;
  ips: string[];
  linkLabel: string;
  wifiSSID?: string;
  wifiBand?: string;
  wifiSignal?: number;
  linkSpeedMbps?: number;
  version: number;
  bestIP: string;
  rttMs: number;
  sameSubnet: boolean;
  sameWifiSSID: boolean;
  connectionScore: number;
  qualityLabel: string;
  trusted: boolean;
  manual: boolean;
  online: boolean;
  lastSeen: string;
  lastBenchmark?: BenchmarkSummary;
}

export interface TransferSnapshot {
  transferId: string;
  direction: 'send' | 'receive';
  peerId: string;
  peerName: string;
  peerIP?: string;
  title: string;
  modeLabel: string;
  status:
    | 'negotiating'
    | 'pending'
    | 'accepted'
    | 'active'
    | 'paused'
    | 'completed'
    | 'rejected'
    | 'canceled'
    | 'failed';
  error?: string;
  totalBytes: number;
  bytesDone: number;
  progressPct: number;
  totalFiles: number;
  microFiles: number;
  stripedFiles: number;
  totalWorkItems: number;
  workDone: number;
  lanes: number;
  speedMBps: number;
  speedMbps: number;
  avgMBps: number;
  etaSeconds: number;
  laneMBps: number[];
  sparkline?: number[];
  destPath?: string;
  resumed?: boolean;
  createdAt: string;
  completedAt?: string;
}

export interface ClipboardItem {
  id: string;
  fromName: string;
  fromId: string;
  direction: 'send' | 'receive' | 'guest';
  text: string;
  createdAt: string;
}

export interface GuestFile {
  id: string;
  name: string;
  size: number;
  createdAt: string;
}

export interface StateSnapshot {
  config: AppConfig;
  netInfo: LocalNetInfo;
  peers: PeerInfo[];
  transfers: TransferSnapshot[];
  clipboard: ClipboardItem[];
  guestFiles: GuestFile[];
  guestURL: string;
  localURL: string;
  firewallOK: boolean;
}

export interface DirEntry {
  name: string;
  path: string;
  isDir: boolean;
  size: number;
  modTime: string;
}

export interface Shortcut {
  label: string;
  path: string;
  kind: 'drive' | 'folder';
}

export interface DirListing {
  path: string;
  parent: string;
  shortcuts?: Shortcut[];
  entries: DirEntry[];
}
