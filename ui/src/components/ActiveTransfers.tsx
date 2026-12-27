import React, { useState } from 'react';
import {
  ArrowDownLeft,
  ArrowUpRight,
  CheckCircle2,
  FolderOpen,
  History,
  Pause,
  Play,
  ShieldCheck,
  XCircle,
  Zap,
} from 'lucide-react';
import type { TransferSnapshot } from '../types';
import { formatBytes, formatETA, formatTime, isActiveStatus } from '../utils/format';

interface ActiveTransfersProps {
  transfers: TransferSnapshot[];
  onPause: (id: string) => Promise<void>;
  onResume: (id: string) => Promise<void>;
  onCancel: (id: string) => Promise<void>;
  onOpenExplorer: (path?: string) => Promise<void>;
}

function Sparkline({ data }: { data?: number[] }) {
  const values = data && data.length > 1 ? data : [0, 0];
  const max = Math.max(10, ...values);
  const w = 180;
  const h = 34;
  const pts = values
    .map((v, i) => {
      const x = (i / Math.max(1, values.length - 1)) * w;
      const y = h - (v / max) * (h - 4) - 2;
      return `${x.toFixed(1)},${y.toFixed(1)}`;
    })
    .join(' ');
  const fillPts = `0,${h} ${pts} ${w},${h}`;

  return (
    <svg width={w} height={h} viewBox={`0 0 ${w} ${h}`} className="overflow-visible">
      <defs>
        <linearGradient id="sparkFill" x1="0" x2="0" y1="0" y2="1">
          <stop offset="0%" stopColor="#22D3EE" stopOpacity="0.35" />
          <stop offset="100%" stopColor="#22D3EE" stopOpacity="0.02" />
        </linearGradient>
      </defs>
      <polygon points={fillPts} fill="url(#sparkFill)" />
      <polyline
        fill="none"
        stroke="#22D3EE"
        strokeWidth="1.8"
        strokeLinecap="round"
        strokeLinejoin="round"
        points={pts}
      />
    </svg>
  );
}

function statusPill(status: TransferSnapshot['status']) {
  switch (status) {
    case 'active':
      return 'bg-cyan-500/15 text-cyan-300 border-cyan-500/35';
    case 'completed':
      return 'bg-emerald-500/15 text-emerald-300 border-emerald-500/35';
    case 'paused':
      return 'bg-amber-500/15 text-amber-300 border-amber-500/35';
    case 'pending':
    case 'negotiating':
    case 'accepted':
      return 'bg-indigo-500/15 text-indigo-300 border-indigo-500/35';
    default:
      return 'bg-rose-500/15 text-rose-300 border-rose-500/35';
  }
}

export const ActiveTransfers: React.FC<ActiveTransfersProps> = ({
  transfers,
  onPause,
  onResume,
  onCancel,
  onOpenExplorer,
}) => {
  const [tab, setTab] = useState<'active' | 'history'>('active');

  const activeList = transfers.filter((t) => isActiveStatus(t.status));
  const historyList = transfers.filter((t) => !isActiveStatus(t.status));
  const shown = tab === 'active' ? activeList : historyList;

  return (
    <section className="glass-panel rounded-2xl p-5 flex flex-col gap-4">
      <div className="flex items-center justify-between gap-2 flex-wrap">
        <div className="flex items-center gap-1 rounded-xl bg-slate-950/70 border border-slate-800 p-1">
          <button
            onClick={() => setTab('active')}
            className={`inline-flex items-center gap-1.5 rounded-lg px-3 py-1.5 text-xs font-medium transition cursor-pointer ${
              tab === 'active'
                ? 'bg-cyan-500/20 text-cyan-200 border border-cyan-500/35'
                : 'text-slate-400 hover:text-slate-200 border border-transparent'
            }`}
          >
            <Zap className="h-3.5 w-3.5" />
            Live Transfers ({activeList.length})
          </button>
          <button
            onClick={() => setTab('history')}
            className={`inline-flex items-center gap-1.5 rounded-lg px-3 py-1.5 text-xs font-medium transition cursor-pointer ${
              tab === 'history'
                ? 'bg-emerald-500/20 text-emerald-200 border border-emerald-500/35'
                : 'text-slate-400 hover:text-slate-200 border border-transparent'
            }`}
          >
            <History className="h-3.5 w-3.5" />
            History ({historyList.length})
          </button>
        </div>

        <button
          onClick={() => onOpenExplorer(undefined)}
          className="inline-flex items-center gap-1.5 rounded-lg border border-slate-700/70 bg-slate-900/70 hover:bg-slate-800 px-2.5 py-1.5 text-[11px] font-medium text-slate-300 transition cursor-pointer"
        >
          <FolderOpen className="h-3.5 w-3.5 text-amber-300" />
          Open Downloads Folder
        </button>
      </div>

      {shown.length === 0 ? (
        <div className="rounded-xl border border-dashed border-slate-800 bg-slate-950/35 py-10 text-center text-xs text-slate-500">
          {tab === 'active'
            ? 'No active transfers right now. Stage files above and hit Launch Hyper-Transfer.'
            : 'Completed transfers will appear here with average speeds and quick Explorer links.'}
        </div>
      ) : (
        <div className="flex flex-col gap-3">
          {shown.map((t) => {
            const maxLane = Math.max(1, ...(t.laneMBps || [0]));
            return (
              <div
                key={t.transferId}
                className="rounded-xl border border-slate-700/60 bg-slate-900/60 p-4 flex flex-col gap-3"
              >
                <div className="flex items-start justify-between gap-3 flex-wrap">
                  <div className="min-w-0 flex-1">
                    <div className="flex items-center gap-2 flex-wrap">
                      {t.direction === 'send' ? (
                        <ArrowUpRight className="h-4 w-4 text-cyan-300 shrink-0" />
                      ) : (
                        <ArrowDownLeft className="h-4 w-4 text-emerald-300 shrink-0" />
                      )}
                      <span className="text-sm font-semibold text-white truncate max-w-[320px]">
                        {t.title}
                      </span>
                      <span
                        className={`text-[10px] font-mono font-semibold uppercase px-1.5 py-0.5 rounded border ${statusPill(t.status)}`}
                      >
                        {t.status}
                      </span>
                      <span className="text-[10px] font-mono px-1.5 py-0.5 rounded bg-slate-800 border border-slate-700/60 text-slate-300">
                        {t.modeLabel}
                      </span>
                    </div>
                    <div className="mt-1 flex items-center gap-2 text-[11px] font-mono text-slate-400 flex-wrap">
                      <span>
                        {t.direction === 'send' ? 'To' : 'From'}{' '}
                        <span className="text-slate-200">{t.peerName}</span>
                      </span>
                      <span>•</span>
                      <span>
                        {t.totalFiles} file{t.totalFiles !== 1 ? 's' : ''}
                      </span>
                      <span>•</span>
                      <span className="inline-flex items-center gap-1 text-emerald-300">
                        <ShieldCheck className="h-3 w-3" />
                        {t.workDone}/{t.totalWorkItems} CRC32C
                      </span>
                      {t.completedAt && (
                        <>
                          <span>•</span>
                          <span>{formatTime(t.completedAt)}</span>
                        </>
                      )}
                    </div>
                  </div>

                  {/* Speed readout + sparkline */}
                  <div className="flex items-center gap-4">
                    {t.status === 'active' && (
                      <div className="hidden md:block">
                        <Sparkline data={t.sparkline} />
                      </div>
                    )}
                    <div className="text-right">
                      <div className="tabular-nums font-mono text-lg font-bold text-white leading-none">
                        {(t.status === 'active' ? t.speedMBps : t.avgMBps).toFixed(1)}{' '}
                        <span className="text-xs font-medium text-cyan-300">MB/s</span>
                      </div>
                      <div className="tabular-nums font-mono text-[11px] text-slate-400 mt-1">
                        {t.status === 'active'
                          ? `${t.speedMbps.toFixed(0)} Mbps • ETA ${formatETA(t.etaSeconds)}`
                          : `${(t.avgMBps * 8).toFixed(0)} Mbps avg`}
                      </div>
                    </div>
                  </div>
                </div>

                {/* Progress bar */}
                <div>
                  <div className="h-2 w-full rounded-full bg-slate-800 overflow-hidden">
                    <div
                      className={`h-full rounded-full transition-all duration-150 ${
                        t.status === 'completed'
                          ? 'bg-emerald-400'
                          : t.status === 'paused'
                            ? 'bg-amber-400'
                            : t.status === 'failed' || t.status === 'canceled' || t.status === 'rejected'
                              ? 'bg-rose-500'
                              : 'bg-gradient-to-r from-cyan-400 to-emerald-400'
                      }`}
                      style={{ width: `${Math.min(100, Math.max(0, t.progressPct))}%` }}
                    />
                  </div>
                  <div className="mt-1.5 flex items-center justify-between text-[11px] font-mono text-slate-400">
                    <span>
                      {formatBytes(t.bytesDone)} / {formatBytes(t.totalBytes)}
                    </span>
                    <span className="text-slate-200">{t.progressPct.toFixed(1)}%</span>
                  </div>
                </div>

                {/* Per-lane activity mini-bars */}
                {t.status === 'active' && t.laneMBps && t.laneMBps.length > 0 && (
                  <div className="grid grid-cols-4 sm:grid-cols-8 lg:grid-cols-16 gap-1.5">
                    {t.laneMBps.map((val, idx) => {
                      const pct = Math.min(100, Math.round((val / maxLane) * 100));
                      return (
                        <div
                          key={idx}
                          className="rounded bg-slate-950/70 border border-slate-800/80 p-1 flex flex-col items-center gap-1"
                          title={`Lane ${idx + 1}: ${val.toFixed(1)} MB/s`}
                        >
                          <div className="h-5 w-full rounded-sm bg-slate-900 flex items-end overflow-hidden">
                            <div
                              className="w-full bg-cyan-400/90 transition-all duration-150"
                              style={{ height: `${Math.max(8, pct)}%` }}
                            />
                          </div>
                          <span className="text-[9px] font-mono text-slate-500">L{idx + 1}</span>
                        </div>
                      );
                    })}
                  </div>
                )}

                {t.error && (
                  <div className="text-[11px] font-mono text-rose-300 bg-rose-500/10 border border-rose-500/30 rounded-lg px-2.5 py-1.5">
                    {t.error}
                  </div>
                )}

                {/* Controls */}
                <div className="flex items-center justify-end gap-2">
                  {t.status === 'active' && t.direction === 'send' && (
                    <button
                      onClick={() => onPause(t.transferId)}
                      className="inline-flex items-center gap-1 rounded-lg border border-amber-500/35 bg-amber-500/10 hover:bg-amber-500/20 px-2.5 py-1 text-[11px] font-medium text-amber-200 transition cursor-pointer"
                    >
                      <Pause className="h-3 w-3" /> Pause
                    </button>
                  )}
                  {t.status === 'paused' && t.direction === 'send' && (
                    <button
                      onClick={() => onResume(t.transferId)}
                      className="inline-flex items-center gap-1 rounded-lg border border-emerald-500/35 bg-emerald-500/10 hover:bg-emerald-500/20 px-2.5 py-1 text-[11px] font-medium text-emerald-200 transition cursor-pointer"
                    >
                      <Play className="h-3 w-3" /> Resume
                    </button>
                  )}
                  {isActiveStatus(t.status) && (
                    <button
                      onClick={() => onCancel(t.transferId)}
                      className="inline-flex items-center gap-1 rounded-lg border border-rose-500/35 bg-rose-500/10 hover:bg-rose-500/20 px-2.5 py-1 text-[11px] font-medium text-rose-200 transition cursor-pointer"
                    >
                      <XCircle className="h-3 w-3" /> Cancel
                    </button>
                  )}
                  {t.status === 'completed' && t.direction === 'receive' && (
                    <button
                      onClick={() => onOpenExplorer(t.destPath)}
                      className="inline-flex items-center gap-1.5 rounded-lg border border-emerald-500/35 bg-emerald-500/10 hover:bg-emerald-500/20 px-3 py-1 text-[11px] font-medium text-emerald-200 transition cursor-pointer"
                    >
                      <CheckCircle2 className="h-3 w-3" />
                      Open in Explorer
                    </button>
                  )}
                </div>
              </div>
            );
          })}
        </div>
      )}
    </section>
  );
};
