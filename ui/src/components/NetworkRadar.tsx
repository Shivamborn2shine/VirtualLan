import React, { useState } from 'react';
import {
  Activity,
  Gauge,
  Laptop,
  Plus,
  Radar,
  ShieldCheck,
  ShieldOff,
  Trash2,
  Wifi,
  Zap,
} from 'lucide-react';
import type { PeerInfo } from '../types';
import { formatBytes } from '../utils/format';

interface NetworkRadarProps {
  peers: PeerInfo[];
  selectedPeerId: string;
  onSelectPeer: (id: string) => void;
  onAddManual: (host: string) => Promise<void>;
  onToggleTrust: (peerId: string, trusted: boolean) => Promise<void>;
  onBenchmark: (peerId: string) => Promise<void>;
  onRemovePeer: (peerId: string) => Promise<void>;
  benchmarkingId: string | null;
}

function ScoreRing({ score }: { score: number }) {
  const radius = 17;
  const circ = 2 * Math.PI * radius;
  const pct = Math.max(0, Math.min(100, score));
  const offset = circ - (pct / 100) * circ;
  const color =
    score >= 88
      ? '#10B981'
      : score >= 74
        ? '#22D3EE'
        : score >= 55
          ? '#F59E0B'
          : '#F43F5E';

  return (
    <div className="relative flex h-11 w-11 shrink-0 items-center justify-center">
      <svg className="h-11 w-11 -rotate-90" viewBox="0 0 42 42">
        <circle
          cx="21"
          cy="21"
          r={radius}
          fill="none"
          stroke="rgba(148,163,184,0.16)"
          strokeWidth="3.5"
        />
        <circle
          cx="21"
          cy="21"
          r={radius}
          fill="none"
          stroke={color}
          strokeWidth="3.5"
          strokeLinecap="round"
          strokeDasharray={circ}
          strokeDashoffset={offset}
          style={{ transition: 'stroke-dashoffset 0.5s ease' }}
        />
      </svg>
      <span className="tabular-nums font-mono text-[11px] font-bold text-slate-100">
        {score}
      </span>
    </div>
  );
}

function qualityBadgeClass(label: string) {
  switch (label) {
    case 'HYPER LAN':
      return 'bg-emerald-500/15 text-emerald-300 border-emerald-500/35';
    case 'STRONG LAN':
      return 'bg-cyan-500/15 text-cyan-300 border-cyan-500/35';
    case 'GOOD WI-FI':
      return 'bg-amber-500/15 text-amber-300 border-amber-500/35';
    default:
      return 'bg-rose-500/15 text-rose-300 border-rose-500/35';
  }
}

export const NetworkRadar: React.FC<NetworkRadarProps> = ({
  peers,
  selectedPeerId,
  onSelectPeer,
  onAddManual,
  onToggleTrust,
  onBenchmark,
  onRemovePeer,
  benchmarkingId,
}) => {
  const [manualHost, setManualHost] = useState('');
  const [adding, setAdding] = useState(false);
  const [manualErr, setManualErr] = useState('');

  const handleManualSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    const h = manualHost.trim();
    if (!h) return;
    setAdding(true);
    setManualErr('');
    try {
      await onAddManual(h);
      setManualHost('');
    } catch (err) {
      setManualErr(err instanceof Error ? err.message : 'Unable to reach peer');
    } finally {
      setAdding(false);
    }
  };

  return (
    <section className="glass-panel rounded-2xl p-5 flex flex-col gap-4">
      <div className="flex items-center justify-between gap-2">
        <div className="flex items-center gap-2.5">
          <div className="relative flex h-9 w-9 items-center justify-center rounded-xl bg-cyan-500/15 border border-cyan-500/30">
            <span className="radar-ping absolute inline-flex h-7 w-7 rounded-full bg-cyan-400/25" />
            <Radar className="h-4 w-4 text-cyan-300 relative z-10" />
          </div>
          <div>
            <h2 className="text-sm font-semibold text-white tracking-tight">
              Same-Network Radar
            </h2>
            <p className="text-[11px] text-slate-400">
              Live UDP broadcast & multicast discovery
            </p>
          </div>
        </div>
        <span className="tabular-nums font-mono text-[11px] px-2.5 py-1 rounded-full bg-slate-800/80 border border-slate-700/60 text-cyan-300">
          {peers.filter((p) => p.online).length} online
        </span>
      </div>

      {/* Peer list */}
      <div className="flex flex-col gap-3 max-h-[430px] overflow-y-auto pr-1">
        {peers.length === 0 ? (
          <div className="rounded-xl border border-dashed border-slate-700/70 bg-slate-900/40 px-4 py-8 text-center">
            <div className="relative mx-auto mb-3 flex h-12 w-12 items-center justify-center rounded-full bg-cyan-500/10 border border-cyan-500/25">
              <span className="radar-ping absolute h-10 w-10 rounded-full bg-cyan-400/20" />
              <Wifi className="h-5 w-5 text-cyan-300" />
            </div>
            <p className="text-sm font-medium text-slate-200">
              Scanning your Wi-Fi / LAN…
            </p>
            <p className="mt-1 text-xs text-slate-400 max-w-xs mx-auto">
              Run <span className="font-mono text-cyan-300">VLan.exe</span> on your second Windows
              laptop on the same Wi-Fi, or add its IP below.
            </p>
          </div>
        ) : (
          peers.map((peer) => {
            const selected = peer.deviceId === selectedPeerId;
            const benching = benchmarkingId === peer.deviceId;
            return (
              <div
                key={peer.deviceId}
                onClick={() => onSelectPeer(peer.deviceId)}
                className={`group cursor-pointer rounded-xl border p-3.5 transition-all ${
                  selected
                    ? 'border-cyan-400/60 bg-cyan-500/10 shadow-[0_0_24px_-12px_rgba(34,211,238,0.65)]'
                    : 'border-slate-700/50 bg-slate-900/50 hover:border-slate-600/80 hover:bg-slate-800/50'
                }`}
              >
                <div className="flex items-start gap-3">
                  <ScoreRing score={peer.connectionScore} />
                  <div className="min-w-0 flex-1">
                    <div className="flex items-center gap-2 flex-wrap">
                      <Laptop className="h-3.5 w-3.5 text-slate-300 shrink-0" />
                      <span className="text-sm font-semibold text-white truncate">
                        {peer.deviceName}
                      </span>
                      <span
                        className={`text-[10px] font-mono font-semibold px-1.5 py-0.5 rounded border ${qualityBadgeClass(peer.qualityLabel)}`}
                      >
                        {peer.qualityLabel}
                      </span>
                      {!peer.online && (
                        <span className="text-[10px] font-mono px-1.5 py-0.5 rounded bg-slate-700/60 text-slate-400">
                          OFFLINE
                        </span>
                      )}
                    </div>

                    <div className="mt-1 flex items-center gap-2 text-[11px] font-mono text-slate-400 flex-wrap">
                      <span className="text-slate-300">{peer.bestIP || peer.ips[0]}</span>
                      <span>•</span>
                      <span className="text-emerald-300">
                        {peer.rttMs > 0 ? `${peer.rttMs.toFixed(1)} ms` : 'probing'}
                      </span>
                      {peer.sameSubnet && (
                        <>
                          <span>•</span>
                          <span className="text-cyan-300">Same Subnet</span>
                        </>
                      )}
                      {peer.sameWifiSSID && peer.wifiSSID && (
                        <>
                          <span>•</span>
                          <span className="text-emerald-300">{peer.wifiSSID}</span>
                        </>
                      )}
                    </div>

                    <div className="mt-1 text-[11px] text-slate-400 truncate">
                      {peer.linkLabel || 'LAN link'}
                    </div>
                  </div>
                </div>

                {/* Benchmark readout */}
                {peer.lastBenchmark && (
                  <div className="mt-2.5 flex items-center justify-between rounded-lg bg-slate-950/60 border border-slate-800/80 px-2.5 py-1.5 text-[11px] font-mono">
                    <span className="flex items-center gap-1.5 text-emerald-300">
                      <Zap className="h-3 w-3" />
                      {peer.lastBenchmark.MBps.toFixed(1)} MB/s ({peer.lastBenchmark.mbps.toFixed(0)} Mbps)
                    </span>
                    <span className="text-slate-400">
                      {formatBytes(peer.lastBenchmark.totalBytes)} • rec {peer.lastBenchmark.recommendedLanes}L
                    </span>
                  </div>
                )}

                {/* Action buttons */}
                <div
                  className="mt-2.5 flex items-center gap-2"
                  onClick={(e) => e.stopPropagation()}
                >
                  <button
                    disabled={benching || !peer.online}
                    onClick={() => onBenchmark(peer.deviceId)}
                    className="flex-1 inline-flex items-center justify-center gap-1.5 rounded-lg border border-slate-700/70 bg-slate-800/70 hover:bg-slate-700/80 disabled:opacity-45 px-2.5 py-1.5 text-[11px] font-medium text-slate-100 transition cursor-pointer"
                  >
                    {benching ? (
                      <>
                        <Activity className="h-3 w-3 animate-spin text-cyan-300" />
                        Testing…
                      </>
                    ) : (
                      <>
                        <Gauge className="h-3 w-3 text-cyan-300" />
                        Speed Test
                      </>
                    )}
                  </button>
                  <button
                    onClick={() => onToggleTrust(peer.deviceId, !peer.trusted)}
                    title={
                      peer.trusted
                        ? 'Trusted (auto-accepts incoming transfers)'
                        : 'Click to trust & auto-accept'
                    }
                    className={`inline-flex items-center gap-1 rounded-lg border px-2.5 py-1.5 text-[11px] font-medium transition cursor-pointer ${
                      peer.trusted
                        ? 'border-emerald-500/40 bg-emerald-500/15 text-emerald-300 hover:bg-emerald-500/25'
                        : 'border-slate-700/70 bg-slate-800/70 text-slate-300 hover:bg-slate-700/80'
                    }`}
                  >
                    {peer.trusted ? (
                      <>
                        <ShieldCheck className="h-3 w-3" /> Trusted
                      </>
                    ) : (
                      <>
                        <ShieldOff className="h-3 w-3" /> Trust
                      </>
                    )}
                  </button>
                  {peer.manual && (
                    <button
                      onClick={() => onRemovePeer(peer.deviceId)}
                      title="Remove manual peer"
                      className="inline-flex items-center justify-center rounded-lg border border-slate-700/70 bg-slate-800/60 hover:bg-rose-500/20 hover:border-rose-500/40 p-1.5 text-slate-400 hover:text-rose-300 transition cursor-pointer"
                    >
                      <Trash2 className="h-3 w-3" />
                    </button>
                  )}
                </div>
              </div>
            );
          })
        )}
      </div>

      {/* Manual IP fallback */}
      <form onSubmit={handleManualSubmit} className="pt-2 border-t border-slate-800/80">
        <label className="block text-[11px] font-medium text-slate-400 mb-1.5">
          Manual IP Connect (if router blocks UDP discovery)
        </label>
        <div className="flex gap-2">
          <input
            type="text"
            value={manualHost}
            onChange={(e) => setManualHost(e.target.value)}
            placeholder="e.g. 192.168.1.42 or 192.168.1.42:47891"
            className="flex-1 min-w-0 rounded-lg border border-slate-700/70 bg-slate-950/70 px-3 py-2 text-xs font-mono text-slate-100 placeholder:text-slate-500 focus:border-cyan-400/70 focus:outline-none"
          />
          <button
            type="submit"
            disabled={adding || !manualHost.trim()}
            className="inline-flex items-center gap-1 rounded-lg bg-cyan-500/20 border border-cyan-500/40 hover:bg-cyan-500/30 disabled:opacity-45 px-3 py-2 text-xs font-medium text-cyan-200 transition cursor-pointer"
          >
            <Plus className="h-3.5 w-3.5" />
            {adding ? 'Adding…' : 'Connect'}
          </button>
        </div>
        {manualErr && <p className="mt-1.5 text-[11px] text-rose-300">{manualErr}</p>}
      </form>
    </section>
  );
};
