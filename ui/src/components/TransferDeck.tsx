import React, { useRef, useState } from 'react';
import {
  FilePlus2,
  FolderOpen,
  HardDrive,
  Send,
  UploadCloud,
  X,
  Zap,
} from 'lucide-react';
import type { PeerInfo } from '../types';
import { baseName } from '../utils/format';

interface TransferDeckProps {
  peers: PeerInfo[];
  selectedPeerId: string;
  onSelectPeer: (id: string) => void;
  stagedPaths: string[];
  onAddPaths: (paths: string[]) => void;
  onRemovePath: (path: string) => void;
  onClearPaths: () => void;
  lanes: number;
  onChangeLanes: (lanes: number) => void;
  onPickOSFiles: () => Promise<void>;
  onPickOSFolder: () => Promise<void>;
  onOpenLocalBrowser: () => void;
  onUploadDropFiles: (files: FileList) => Promise<void>;
  onLaunchSend: () => Promise<void>;
  sending: boolean;
}

const LANE_PRESETS = [4, 8, 12, 16];

export const TransferDeck: React.FC<TransferDeckProps> = ({
  peers,
  selectedPeerId,
  onSelectPeer,
  stagedPaths,
  onRemovePath,
  onClearPaths,
  lanes,
  onChangeLanes,
  onPickOSFiles,
  onPickOSFolder,
  onOpenLocalBrowser,
  onUploadDropFiles,
  onLaunchSend,
  sending,
}) => {
  const [dragging, setDragging] = useState(false);
  const [uploadingDrop, setUploadingDrop] = useState(false);
  const fileInputRef = useRef<HTMLInputElement>(null);

  const selectedPeer = peers.find((p) => p.deviceId === selectedPeerId);
  const canSend = !!selectedPeer && selectedPeer.online && stagedPaths.length > 0 && !sending;

  const handleDrop = async (e: React.DragEvent) => {
    e.preventDefault();
    setDragging(false);
    if (e.dataTransfer.files && e.dataTransfer.files.length > 0) {
      setUploadingDrop(true);
      try {
        await onUploadDropFiles(e.dataTransfer.files);
      } finally {
        setUploadingDrop(false);
      }
    }
  };

  const handleBrowserFileSelect = async (e: React.ChangeEvent<HTMLInputElement>) => {
    if (e.target.files && e.target.files.length > 0) {
      setUploadingDrop(true);
      try {
        await onUploadDropFiles(e.target.files);
      } finally {
        setUploadingDrop(false);
        e.target.value = '';
      }
    }
  };

  return (
    <section className="glass-panel rounded-2xl p-5 flex flex-col gap-4">
      <div className="flex items-center justify-between gap-3 flex-wrap">
        <div className="flex items-center gap-2.5">
          <div className="flex h-9 w-9 items-center justify-center rounded-xl bg-emerald-500/15 border border-emerald-500/30">
            <Zap className="h-4 w-4 text-emerald-300" />
          </div>
          <div>
            <h2 className="text-sm font-semibold text-white tracking-tight">
              HyperLane Transfer Deck
            </h2>
            <p className="text-[11px] text-slate-400">
              Striped 4 MB chunks + Micro-Pack folder turbo • CRC32C verified
            </p>
          </div>
        </div>

        {/* Target peer dropdown */}
        <div className="flex items-center gap-2">
          <span className="text-[11px] text-slate-400">Target:</span>
          <select
            value={selectedPeerId}
            onChange={(e) => onSelectPeer(e.target.value)}
            className="rounded-lg border border-slate-700/80 bg-slate-950/80 px-3 py-1.5 text-xs font-medium text-slate-100 focus:border-cyan-400/70 focus:outline-none min-w-[165px]"
          >
            <option value="">Select peer…</option>
            {peers.map((p) => (
              <option key={p.deviceId} value={p.deviceId} disabled={!p.online}>
                {p.deviceName} ({p.bestIP || p.ips[0]}){p.online ? '' : ' — offline'}
              </option>
            ))}
          </select>
        </div>
      </div>

      {/* 3 Fast Native OS Inputs */}
      <div className="grid grid-cols-1 sm:grid-cols-3 gap-2.5">
        <button
          onClick={onPickOSFiles}
          className="inline-flex items-center justify-center gap-2 rounded-xl border border-slate-700/70 bg-slate-900/70 hover:bg-slate-800/80 hover:border-cyan-500/40 px-3 py-2.5 text-xs font-medium text-slate-100 transition cursor-pointer"
        >
          <FilePlus2 className="h-4 w-4 text-cyan-300" />
          Pick Files (OS)
        </button>
        <button
          onClick={onPickOSFolder}
          className="inline-flex items-center justify-center gap-2 rounded-xl border border-slate-700/70 bg-slate-900/70 hover:bg-slate-800/80 hover:border-emerald-500/40 px-3 py-2.5 text-xs font-medium text-slate-100 transition cursor-pointer"
        >
          <FolderOpen className="h-4 w-4 text-emerald-300" />
          Pick Folder (OS)
        </button>
        <button
          onClick={onOpenLocalBrowser}
          className="inline-flex items-center justify-center gap-2 rounded-xl border border-slate-700/70 bg-slate-900/70 hover:bg-slate-800/80 hover:border-amber-500/40 px-3 py-2.5 text-xs font-medium text-slate-100 transition cursor-pointer"
        >
          <HardDrive className="h-4 w-4 text-amber-300" />
          Browse Drives
        </button>
      </div>

      {/* Drag & drop area */}
      <div
        onDragOver={(e) => {
          e.preventDefault();
          setDragging(true);
        }}
        onDragLeave={() => setDragging(false)}
        onDrop={handleDrop}
        onClick={() => stagedPaths.length === 0 && fileInputRef.current?.click()}
        className={`rounded-xl border border-dashed p-4 transition-all ${
          dragging
            ? 'border-cyan-400 bg-cyan-500/10'
            : 'border-slate-700/70 bg-slate-950/40 hover:border-slate-600'
        } ${stagedPaths.length === 0 ? 'cursor-pointer' : ''}`}
      >
        <input
          ref={fileInputRef}
          type="file"
          multiple
          className="hidden"
          onChange={handleBrowserFileSelect}
        />

        {stagedPaths.length === 0 ? (
          <div className="py-5 text-center">
            <UploadCloud
              className={`mx-auto h-7 w-7 mb-2 ${dragging ? 'text-cyan-300' : 'text-slate-500'}`}
            />
            <p className="text-xs font-medium text-slate-200">
              {uploadingDrop
                ? 'Staging dropped files…'
                : 'Drag & drop files here, or use Native OS buttons above for zero-copy 100GB+ folders'}
            </p>
            <p className="mt-1 text-[11px] text-slate-500">
              Native pickers & Browse Drives read directly from NTFS with zero browser RAM overhead
            </p>
          </div>
        ) : (
          <div className="flex flex-col gap-2">
            <div className="flex items-center justify-between text-[11px] text-slate-400 px-1">
              <span className="font-mono text-cyan-300">
                {stagedPaths.length} item{stagedPaths.length > 1 ? 's' : ''} staged
              </span>
              <button
                onClick={(e) => {
                  e.stopPropagation();
                  onClearPaths();
                }}
                className="text-slate-400 hover:text-rose-300 transition cursor-pointer"
              >
                Clear all
              </button>
            </div>
            <div className="max-h-36 overflow-y-auto flex flex-col gap-1.5 pr-1">
              {stagedPaths.map((p) => (
                <div
                  key={p}
                  className="flex items-center justify-between gap-2 rounded-lg bg-slate-900/80 border border-slate-800 px-3 py-1.5"
                >
                  <div className="min-w-0">
                    <div className="text-xs font-medium text-slate-100 truncate">
                      {baseName(p)}
                    </div>
                    <div className="text-[10px] font-mono text-slate-500 truncate">{p}</div>
                  </div>
                  <button
                    onClick={() => onRemovePath(p)}
                    className="p-1 text-slate-500 hover:text-rose-300 transition cursor-pointer"
                  >
                    <X className="h-3.5 w-3.5" />
                  </button>
                </div>
              ))}
            </div>
          </div>
        )}
      </div>

      {/* Lane selector + Launch CTA */}
      <div className="flex items-center justify-between gap-3 flex-wrap pt-1">
        <div className="flex items-center gap-2 flex-wrap">
          <span className="text-[11px] font-medium text-slate-400">Parallel Lanes:</span>
          <div className="inline-flex rounded-lg border border-slate-700/70 bg-slate-950/70 p-0.5">
            {LANE_PRESETS.map((n) => (
              <button
                key={n}
                onClick={() => onChangeLanes(n)}
                className={`tabular-nums font-mono px-2.5 py-1 rounded-md text-[11px] font-semibold transition cursor-pointer ${
                  lanes === n
                    ? 'bg-cyan-500/25 text-cyan-200 border border-cyan-400/40'
                    : 'text-slate-400 hover:text-slate-200 border border-transparent'
                }`}
              >
                {n}L
              </button>
            ))}
          </div>
          {selectedPeer?.lastBenchmark && (
            <button
              onClick={() => onChangeLanes(selectedPeer.lastBenchmark!.recommendedLanes)}
              className="text-[10px] font-mono px-2 py-1 rounded-md bg-emerald-500/10 border border-emerald-500/30 text-emerald-300 hover:bg-emerald-500/20 cursor-pointer"
            >
              Auto: {selectedPeer.lastBenchmark.recommendedLanes}L
            </button>
          )}
        </div>

        <button
          disabled={!canSend}
          onClick={onLaunchSend}
          className="inline-flex items-center justify-center gap-2 rounded-xl bg-gradient-to-r from-cyan-500 to-emerald-500 hover:from-cyan-400 hover:to-emerald-400 disabled:from-slate-700 disabled:to-slate-700 disabled:text-slate-400 text-slate-950 font-semibold text-xs px-5 py-2.5 shadow-lg shadow-cyan-500/20 transition cursor-pointer"
        >
          <Send className="h-3.5 w-3.5" />
          {sending ? 'Launching…' : 'Launch Hyper-Transfer'}
        </button>
      </div>
    </section>
  );
};
