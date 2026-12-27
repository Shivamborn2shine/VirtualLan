import React, { useCallback, useEffect, useState } from 'react';
import {
  Globe,
  Settings,
  ShieldAlert,
  Wifi,
  Zap,
} from 'lucide-react';
import type {
  AppConfig,
  ClipboardItem,
  GuestFile,
  PeerInfo,
  StateSnapshot,
  TransferSnapshot,
} from './types';
import { NetworkRadar } from './components/NetworkRadar';
import { TransferDeck } from './components/TransferDeck';
import { ActiveTransfers } from './components/ActiveTransfers';
import { ClipboardBeam } from './components/ClipboardBeam';
import { LocalBrowserModal } from './components/LocalBrowserModal';
import { IncomingModal } from './components/IncomingModal';
import { GuestShareModal } from './components/GuestShareModal';
import { SettingsModal } from './components/SettingsModal';

interface Toast {
  id: number;
  level: 'info' | 'success' | 'error';
  message: string;
}

function normalizeSnapshot(raw: StateSnapshot): StateSnapshot {
  return {
    ...raw,
    netInfo: {
      ...raw.netInfo,
      interfaces: Array.isArray(raw.netInfo?.interfaces) ? raw.netInfo.interfaces : [],
    },
    peers: Array.isArray(raw.peers) ? raw.peers : [],
    transfers: Array.isArray(raw.transfers) ? raw.transfers : [],
    clipboard: Array.isArray(raw.clipboard) ? raw.clipboard : [],
    guestFiles: Array.isArray(raw.guestFiles) ? raw.guestFiles : [],
  };
}

export const App: React.FC = () => {
  const [state, setState] = useState<StateSnapshot | null>(null);
  const [selectedPeerId, setSelectedPeerId] = useState('');
  const [stagedPaths, setStagedPaths] = useState<string[]>([]);
  const [lanes, setLanes] = useState(8);
  const [sending, setSending] = useState(false);
  const [benchmarkingId, setBenchmarkingId] = useState<string | null>(null);
  const [wsConnected, setWsConnected] = useState(false);

  const [browserOpen, setBrowserOpen] = useState(false);
  const [guestOpen, setGuestOpen] = useState(false);
  const [settingsOpen, setSettingsOpen] = useState(false);
  const [pendingOffer, setPendingOffer] = useState<TransferSnapshot | null>(null);
  const [toasts, setToasts] = useState<Toast[]>([]);

  const pushToast = useCallback((message: string, level: Toast['level'] = 'info') => {
    const id = Date.now() + Math.random();
    setToasts((prev) => [...prev.slice(-3), { id, level, message }]);
    setTimeout(() => {
      setToasts((prev) => prev.filter((t) => t.id !== id));
    }, 4200);
  }, []);

  const fetchState = useCallback(async () => {
    try {
      const res = await fetch('/api/local/state');
      if (!res.ok) return;
      const snap = normalizeSnapshot((await res.json()) as StateSnapshot);
      setState(snap);
      setLanes((prev) => (prev ? prev : snap.config.defaultLanes));
      const waiting = snap.transfers.find(
        (t) => t.direction === 'receive' && t.status === 'pending',
      );
      if (waiting) setPendingOffer(waiting);
    } catch {
      // retry on next WS/poll
    }
  }, []);

  useEffect(() => {
    void fetchState();

    let ws: WebSocket | null = null;
    let reconnectTimer: number | null = null;
    let closed = false;

    const connect = () => {
      const proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
      ws = new WebSocket(`${proto}//${window.location.host}/ws`);
      ws.onopen = () => setWsConnected(true);
      ws.onmessage = (ev) => {
        try {
          const msg = JSON.parse(ev.data);
          switch (msg.type) {
            case 'state_snapshot': {
              const snap = normalizeSnapshot(msg.payload as StateSnapshot);
              setState(snap);
              setLanes(snap.config.defaultLanes);
              const waiting = snap.transfers.find(
                (t) => t.direction === 'receive' && t.status === 'pending',
              );
              if (waiting) setPendingOffer(waiting);
              break;
            }
            case 'config_update':
              setState((prev) =>
                prev ? { ...prev, config: msg.payload as AppConfig } : prev,
              );
              break;
            case 'peers_update':
              setState((prev) =>
                prev
                  ? { ...prev, peers: Array.isArray(msg.payload) ? (msg.payload as PeerInfo[]) : [] }
                  : prev,
              );
              break;
            case 'transfers_update': {
              const list = Array.isArray(msg.payload)
                ? (msg.payload as TransferSnapshot[])
                : [];
              setState((prev) => (prev ? { ...prev, transfers: list } : prev));
              setPendingOffer((cur) => {
                if (!cur) {
                  return (
                    list.find((t) => t.direction === 'receive' && t.status === 'pending') || null
                  );
                }
                const updated = list.find((t) => t.transferId === cur.transferId);
                return updated && updated.status === 'pending' ? updated : null;
              });
              break;
            }
            case 'incoming_offer':
              setPendingOffer(msg.payload as TransferSnapshot);
              break;
            case 'clipboard_item': {
              const item = msg.payload as ClipboardItem;
              setState((prev) =>
                prev
                  ? {
                      ...prev,
                      clipboard: [item, ...(Array.isArray(prev.clipboard) ? prev.clipboard : [])].slice(
                        0,
                        40,
                      ),
                    }
                  : prev,
              );
              if (item.direction !== 'send') {
                pushToast(`Clipboard received from ${item.fromName}`, 'info');
              }
              break;
            }
            case 'guest_files_update':
              setState((prev) =>
                prev
                  ? {
                      ...prev,
                      guestFiles: Array.isArray(msg.payload) ? (msg.payload as GuestFile[]) : [],
                    }
                  : prev,
              );
              break;
            case 'toast':
              pushToast(msg.payload.message, msg.payload.level || 'info');
              break;
          }
        } catch {
          // ignore malformed event
        }
      };
      ws.onclose = () => {
        setWsConnected(false);
        if (!closed) {
          reconnectTimer = window.setTimeout(connect, 1800);
        }
      };
    };

    connect();
    return () => {
      closed = true;
      if (reconnectTimer) window.clearTimeout(reconnectTimer);
      ws?.close();
    };
  }, [fetchState, pushToast]);

  // Auto-select first online peer when none selected.
  useEffect(() => {
    if (!state) return;
    if (!selectedPeerId) {
      const first = state.peers.find((p) => p.online);
      if (first) setSelectedPeerId(first.deviceId);
    }
  }, [state, selectedPeerId]);

  const addPaths = (paths: string[]) => {
    setStagedPaths((prev) => {
      const set = new Set(prev);
      paths.forEach((p) => p && set.add(p));
      return Array.from(set);
    });
  };

  const handleAddManual = async (host: string) => {
    const res = await fetch('/api/local/peers/manual', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ host }),
    });
    const data = await res.json();
    if (!res.ok) throw new Error(data.error || 'Failed to reach peer');
    setSelectedPeerId(data.deviceId);
    pushToast(`Connected to ${data.deviceName} (${data.bestIP})`, 'success');
    void fetchState();
  };

  const handleToggleTrust = async (peerId: string, trusted: boolean) => {
    await fetch(`/api/local/peers/${peerId}/trust`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ trusted }),
    });
    pushToast(trusted ? 'Peer trusted (auto-accept enabled)' : 'Trust removed', 'info');
  };

  const handleBenchmark = async (peerId: string) => {
    setBenchmarkingId(peerId);
    try {
      const res = await fetch(`/api/local/peers/${peerId}/benchmark`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ lanes, durationMs: 2000 }),
      });
      const data = await res.json();
      if (!res.ok) throw new Error(data.error || 'Benchmark failed');
      pushToast(
        `Speed Test: ${data.MBps.toFixed(1)} MB/s (${data.mbps.toFixed(0)} Mbps) — rec ${data.recommendedLanes}L`,
        'success',
      );
    } catch (e) {
      pushToast(e instanceof Error ? e.message : 'Speed test failed', 'error');
    } finally {
      setBenchmarkingId(null);
    }
  };

  const handleRemovePeer = async (peerId: string) => {
    await fetch(`/api/local/peers/${peerId}/remove`, { method: 'POST' });
    if (selectedPeerId === peerId) setSelectedPeerId('');
  };

  const handlePickOSFiles = async () => {
    try {
      const res = await fetch('/api/local/pick-files', { method: 'POST' });
      const data = await res.json();
      if (res.ok && data.paths?.length) addPaths(data.paths);
    } catch {
      pushToast('Failed to open Windows file dialog', 'error');
    }
  };

  const handlePickOSFolder = async () => {
    try {
      const res = await fetch('/api/local/pick-folder', { method: 'POST' });
      const data = await res.json();
      if (res.ok && data.paths?.length) addPaths(data.paths);
    } catch {
      pushToast('Failed to open Windows folder dialog', 'error');
    }
  };

  const handleUploadDropFiles = async (files: FileList) => {
    const fd = new FormData();
    Array.from(files).forEach((f) => fd.append('files', f));
    const res = await fetch('/api/local/transfers/upload-stage', { method: 'POST', body: fd });
    const data = await res.json();
    if (res.ok && data.paths?.length) {
      addPaths(data.paths);
      pushToast(`Staged ${data.paths.length} dropped file(s)`, 'success');
    } else {
      pushToast(data.error || 'Failed to stage dropped files', 'error');
    }
  };

  const handleLaunchSend = async () => {
    if (!selectedPeerId || !stagedPaths.length) return;
    setSending(true);
    try {
      const res = await fetch('/api/local/transfers/send', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          peerId: selectedPeerId,
          paths: stagedPaths,
          lanes,
        }),
      });
      const data = await res.json();
      if (!res.ok) throw new Error(data.error || 'Failed to start transfer');
      setStagedPaths([]);
      pushToast(`Launched ${data.modeLabel} (${data.lanes} lanes)`, 'success');
    } catch (e) {
      pushToast(e instanceof Error ? e.message : 'Send failed', 'error');
    } finally {
      setSending(false);
    }
  };

  const handleTransferAction = async (id: string, action: string, body?: object) => {
    await fetch(`/api/local/transfers/${id}/${action}`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: body ? JSON.stringify(body) : undefined,
    });
  };

  const handleOpenExplorer = async (path?: string) => {
    await fetch('/api/local/open-explorer', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ path: path || '' }),
    });
  };

  const handleSaveConfig = async (patch: Partial<AppConfig>) => {
    const res = await fetch('/api/local/config', {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(patch),
    });
    if (res.ok) {
      const cfg = await res.json();
      setState((prev) => (prev ? { ...prev, config: cfg } : prev));
      setLanes(cfg.defaultLanes);
      pushToast('Settings saved', 'success');
    }
  };

  const handleShareGuestOSFiles = async () => {
    const res = await fetch('/api/local/pick-files', { method: 'POST' });
    const data = await res.json();
    if (res.ok && data.paths?.length) {
      await fetch('/api/local/guest/share', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ paths: data.paths }),
      });
      pushToast(`Shared ${data.paths.length} file(s) to Guest Mode`, 'success');
    }
  };

  const handleRemoveGuestFile = async (id: string) => {
    await fetch('/api/local/guest/remove', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ id }),
    });
  };

  const handleSendClipboard = async (peerId: string, text: string) => {
    const res = await fetch('/api/local/clipboard/send', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ peerId, text }),
    });
    if (res.ok) {
      pushToast('Text beamed!', 'success');
    } else {
      const d = await res.json();
      pushToast(d.error || 'Clipboard beam failed', 'error');
    }
  };

  if (!state) {
    return (
      <div className="min-h-screen flex items-center justify-center text-slate-400 text-sm font-mono">
        Connecting to VLan HyperBeam engine…
      </div>
    );
  }

  return (
    <div className="min-h-screen px-4 sm:px-6 py-5 max-w-[1440px] mx-auto flex flex-col gap-5">
      {/* Top Telemetry Bar */}
      <header className="glass-panel rounded-2xl px-5 py-3.5 flex items-center justify-between gap-4 flex-wrap">
        <div className="flex items-center gap-3">
          <div className="flex h-10 w-10 items-center justify-center rounded-xl bg-gradient-to-br from-cyan-400 to-emerald-400 text-slate-950 shadow-lg shadow-cyan-500/20">
            <Zap className="h-5 w-5 fill-slate-950" />
          </div>
          <div>
            <div className="flex items-center gap-2">
              <h1 className="text-base font-bold tracking-tight text-white">VLan HyperBeam</h1>
              <span className="text-[10px] font-mono px-1.5 py-0.5 rounded bg-cyan-500/15 border border-cyan-500/35 text-cyan-300">
                RAW TURBO
              </span>
              <span
                className={`h-2 w-2 rounded-full ${wsConnected ? 'bg-emerald-400' : 'bg-rose-400 animate-pulse'}`}
                title={wsConnected ? 'Engine live' : 'Reconnecting…'}
              />
            </div>
            <p className="text-[11px] font-mono text-slate-400">
              {state.config.deviceName} • {state.netInfo.primaryIP}
            </p>
          </div>
        </div>

        <div className="flex items-center gap-2.5 flex-wrap">
          <div className="inline-flex items-center gap-2 rounded-xl bg-slate-950/70 border border-slate-800 px-3 py-1.5 text-xs font-mono text-emerald-300">
            <Wifi className="h-3.5 w-3.5" />
            <span>{state.netInfo.primaryLinkLabel}</span>
          </div>

          {!state.firewallOK && (
            <button
              onClick={() => setSettingsOpen(true)}
              className="inline-flex items-center gap-1.5 rounded-xl bg-amber-500/15 border border-amber-500/40 px-3 py-1.5 text-xs font-medium text-amber-200 hover:bg-amber-500/25 cursor-pointer"
              title="Run Setup-Firewall.bat so both laptops discover each other instantly"
            >
              <ShieldAlert className="h-3.5 w-3.5" />
              Firewall Setup
            </button>
          )}

          <button
            onClick={() => setGuestOpen(true)}
            className="inline-flex items-center gap-1.5 rounded-xl border border-cyan-500/40 bg-cyan-500/15 hover:bg-cyan-500/25 px-3 py-1.5 text-xs font-medium text-cyan-200 transition cursor-pointer"
          >
            <Globe className="h-3.5 w-3.5" />
            Guest / QR
          </button>

          <button
            onClick={() => setSettingsOpen(true)}
            className="inline-flex items-center gap-1.5 rounded-xl border border-slate-700/80 bg-slate-900/70 hover:bg-slate-800 px-3 py-1.5 text-xs font-medium text-slate-200 transition cursor-pointer"
          >
            <Settings className="h-3.5 w-3.5" />
            Settings
          </button>
        </div>
      </header>

      {/* Main 2-column HUD */}
      <main className="grid grid-cols-1 lg:grid-cols-12 gap-5 items-start">
        <div className="lg:col-span-4 flex flex-col gap-5">
          <NetworkRadar
            peers={state.peers}
            selectedPeerId={selectedPeerId}
            onSelectPeer={setSelectedPeerId}
            onAddManual={handleAddManual}
            onToggleTrust={handleToggleTrust}
            onBenchmark={handleBenchmark}
            onRemovePeer={handleRemovePeer}
            benchmarkingId={benchmarkingId}
          />
          <ClipboardBeam
            items={state.clipboard}
            peers={state.peers}
            selectedPeerId={selectedPeerId}
            onSend={handleSendClipboard}
          />
        </div>

        <div className="lg:col-span-8 flex flex-col gap-5">
          <TransferDeck
            peers={state.peers}
            selectedPeerId={selectedPeerId}
            onSelectPeer={setSelectedPeerId}
            stagedPaths={stagedPaths}
            onAddPaths={addPaths}
            onRemovePath={(p) => setStagedPaths((prev) => prev.filter((x) => x !== p))}
            onClearPaths={() => setStagedPaths([])}
            lanes={lanes}
            onChangeLanes={setLanes}
            onPickOSFiles={handlePickOSFiles}
            onPickOSFolder={handlePickOSFolder}
            onOpenLocalBrowser={() => setBrowserOpen(true)}
            onUploadDropFiles={handleUploadDropFiles}
            onLaunchSend={handleLaunchSend}
            sending={sending}
          />
          <ActiveTransfers
            transfers={state.transfers}
            onPause={(id) => handleTransferAction(id, 'pause')}
            onResume={(id) => handleTransferAction(id, 'resume')}
            onCancel={(id) => handleTransferAction(id, 'cancel')}
            onOpenExplorer={handleOpenExplorer}
          />
        </div>
      </main>

      {/* Modals */}
      <LocalBrowserModal
        open={browserOpen}
        onClose={() => setBrowserOpen(false)}
        onStagePaths={addPaths}
      />
      <IncomingModal
        offer={pendingOffer}
        onAccept={async (id, trustPeer) => {
          await handleTransferAction(id, 'accept', { trustPeer });
          setPendingOffer(null);
        }}
        onReject={async (id) => {
          await handleTransferAction(id, 'reject');
          setPendingOffer(null);
        }}
      />
      <GuestShareModal
        open={guestOpen}
        onClose={() => setGuestOpen(false)}
        guestURL={state.guestURL}
        guestEnabled={state.config.guestModeEnabled}
        onToggleGuest={(enabled) => handleSaveConfig({ guestModeEnabled: enabled })}
        guestFiles={state.guestFiles}
        onShareOSFiles={handleShareGuestOSFiles}
        onRemoveGuestFile={handleRemoveGuestFile}
      />
      <SettingsModal
        open={settingsOpen}
        onClose={() => setSettingsOpen(false)}
        config={state.config}
        firewallOK={state.firewallOK}
        onSave={handleSaveConfig}
        onPickSaveDir={async () => {
          const res = await fetch('/api/local/pick-folder', { method: 'POST' });
          const data = await res.json();
          return res.ok && data.paths?.[0] ? data.paths[0] : null;
        }}
      />

      {/* Toasts */}
      <div className="fixed bottom-4 right-4 z-50 flex flex-col gap-2 max-w-sm">
        {toasts.map((t) => (
          <div
            key={t.id}
            className={`rounded-xl border px-4 py-2.5 text-xs font-medium shadow-xl backdrop-blur-md ${
              t.level === 'success'
                ? 'border-emerald-500/40 bg-emerald-950/90 text-emerald-200'
                : t.level === 'error'
                  ? 'border-rose-500/40 bg-rose-950/90 text-rose-200'
                  : 'border-cyan-500/40 bg-slate-900/95 text-cyan-100'
            }`}
          >
            {t.message}
          </div>
        ))}
      </div>
    </div>
  );
};

export default App;
