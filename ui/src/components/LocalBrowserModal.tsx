import React, { useEffect, useState } from 'react';
import {
  ArrowLeft,
  CheckSquare,
  File,
  Folder,
  HardDrive,
  Plus,
  Square,
  X,
} from 'lucide-react';
import type { DirListing } from '../types';
import { formatBytes } from '../utils/format';

interface LocalBrowserModalProps {
  open: boolean;
  onClose: () => void;
  onStagePaths: (paths: string[]) => void;
}

export const LocalBrowserModal: React.FC<LocalBrowserModalProps> = ({
  open,
  onClose,
  onStagePaths,
}) => {
  const [listing, setListing] = useState<DirListing | null>(null);
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [loading, setLoading] = useState(false);
  const [err, setErr] = useState('');

  const loadDir = async (path: string) => {
    setLoading(true);
    setErr('');
    try {
      const res = await fetch(`/api/local/browse?path=${encodeURIComponent(path)}`);
      const data = await res.json();
      if (!res.ok) throw new Error(data.error || 'Failed to read directory');
      setListing(data);
    } catch (e) {
      setErr(e instanceof Error ? e.message : 'Unable to open folder');
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    if (open) {
      setSelected(new Set());
      void loadDir('');
    }
  }, [open]);

  if (!open) return null;

  const toggle = (p: string) => {
    setSelected((prev) => {
      const next = new Set(prev);
      if (next.has(p)) next.delete(p);
      else next.add(p);
      return next;
    });
  };

  const handleConfirm = () => {
    if (selected.size > 0) {
      onStagePaths(Array.from(selected));
    }
    onClose();
  };

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/70 backdrop-blur-sm p-4">
      <div className="glass-panel w-full max-w-3xl rounded-2xl border border-slate-700/80 overflow-hidden flex flex-col max-h-[82vh]">
        <div className="flex items-center justify-between px-5 py-4 border-b border-slate-800">
          <div className="flex items-center gap-2.5">
            <HardDrive className="h-4 w-4 text-amber-300" />
            <h3 className="text-sm font-semibold text-white">Browse Local Windows Drives</h3>
          </div>
          <button
            onClick={onClose}
            className="rounded-lg p-1 text-slate-400 hover:text-white hover:bg-slate-800 cursor-pointer"
          >
            <X className="h-4 w-4" />
          </button>
        </div>

        {/* Shortcuts */}
        {listing?.shortcuts && (
          <div className="flex items-center gap-1.5 px-4 py-2.5 border-b border-slate-800/80 overflow-x-auto bg-slate-950/40">
            {listing.shortcuts.map((sc) => (
              <button
                key={sc.path}
                onClick={() => loadDir(sc.path)}
                className="shrink-0 inline-flex items-center gap-1.5 rounded-lg border border-slate-700/60 bg-slate-900/80 hover:border-cyan-500/50 px-2.5 py-1 text-[11px] text-slate-200 transition cursor-pointer"
              >
                {sc.kind === 'drive' ? (
                  <HardDrive className="h-3 w-3 text-amber-300" />
                ) : (
                  <Folder className="h-3 w-3 text-cyan-300" />
                )}
                {sc.label}
              </button>
            ))}
          </div>
        )}

        {/* Path bar */}
        <div className="flex items-center gap-2 px-4 py-2 border-b border-slate-800/60 bg-slate-950/60">
          <button
            disabled={!listing?.path}
            onClick={() => loadDir(listing?.parent || '')}
            className="rounded-lg border border-slate-700/70 bg-slate-900 hover:bg-slate-800 disabled:opacity-35 p-1.5 text-slate-200 cursor-pointer"
            title="Up one level"
          >
            <ArrowLeft className="h-3.5 w-3.5" />
          </button>
          <div className="flex-1 min-w-0 font-mono text-xs text-cyan-200 truncate">
            {listing?.path || 'This PC (Drives)'}
          </div>
          {listing?.path && (
            <button
              onClick={() => {
                onStagePaths([listing.path]);
                onClose();
              }}
              className="shrink-0 rounded-lg bg-emerald-500/15 border border-emerald-500/40 hover:bg-emerald-500/25 px-2.5 py-1 text-[11px] font-medium text-emerald-200 cursor-pointer"
            >
              Stage Entire Folder
            </button>
          )}
        </div>

        {/* Entries */}
        <div className="flex-1 overflow-y-auto p-3 min-h-[260px]">
          {err && (
            <div className="mb-2 rounded-lg border border-rose-500/40 bg-rose-500/10 px-3 py-2 text-xs text-rose-200">
              {err}
            </div>
          )}
          {loading ? (
            <div className="py-12 text-center text-xs text-slate-400">Loading directory…</div>
          ) : (
            <div className="flex flex-col gap-1">
              {listing?.entries.map((entry) => {
                const isSel = selected.has(entry.path);
                return (
                  <div
                    key={entry.path}
                    className={`flex items-center gap-2.5 rounded-lg px-3 py-2 border transition ${
                      isSel
                        ? 'border-cyan-400/50 bg-cyan-500/10'
                        : 'border-transparent hover:bg-slate-800/60'
                    }`}
                  >
                    <button
                      onClick={() => toggle(entry.path)}
                      className="text-slate-400 hover:text-cyan-300 cursor-pointer"
                    >
                      {isSel ? (
                        <CheckSquare className="h-4 w-4 text-cyan-300" />
                      ) : (
                        <Square className="h-4 w-4" />
                      )}
                    </button>
                    <button
                      onClick={() => (entry.isDir ? loadDir(entry.path) : toggle(entry.path))}
                      className="flex-1 min-w-0 flex items-center gap-2.5 text-left cursor-pointer"
                    >
                      {entry.isDir ? (
                        <Folder className="h-4 w-4 text-amber-300 shrink-0" />
                      ) : (
                        <File className="h-4 w-4 text-slate-400 shrink-0" />
                      )}
                      <span className="text-xs text-slate-100 truncate flex-1">{entry.name}</span>
                      {!entry.isDir && (
                        <span className="tabular-nums font-mono text-[11px] text-slate-400 shrink-0">
                          {formatBytes(entry.size)}
                        </span>
                      )}
                    </button>
                  </div>
                );
              })}
              {listing?.entries.length === 0 && (
                <div className="py-10 text-center text-xs text-slate-500">Folder is empty</div>
              )}
            </div>
          )}
        </div>

        {/* Footer */}
        <div className="flex items-center justify-between px-5 py-3.5 border-t border-slate-800 bg-slate-950/60">
          <span className="font-mono text-xs text-slate-400">
            {selected.size} selected
          </span>
          <div className="flex gap-2">
            <button
              onClick={onClose}
              className="rounded-lg border border-slate-700 bg-slate-900 hover:bg-slate-800 px-3.5 py-2 text-xs text-slate-200 cursor-pointer"
            >
              Cancel
            </button>
            <button
              disabled={selected.size === 0}
              onClick={handleConfirm}
              className="inline-flex items-center gap-1.5 rounded-lg bg-cyan-500 hover:bg-cyan-400 disabled:bg-slate-700 disabled:text-slate-400 text-slate-950 font-semibold px-4 py-2 text-xs cursor-pointer"
            >
              <Plus className="h-3.5 w-3.5" />
              Stage Selected ({selected.size})
            </button>
          </div>
        </div>
      </div>
    </div>
  );
};
