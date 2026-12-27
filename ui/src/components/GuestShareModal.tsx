import React, { useState } from 'react';
import { QRCodeSVG } from 'qrcode.react';
import {
  Check,
  Copy,
  Download,
  FilePlus2,
  Globe,
  Trash2,
  X,
} from 'lucide-react';
import type { GuestFile } from '../types';
import { formatBytes } from '../utils/format';

interface GuestShareModalProps {
  open: boolean;
  onClose: () => void;
  guestURL: string;
  guestEnabled: boolean;
  onToggleGuest: (enabled: boolean) => Promise<void>;
  guestFiles: GuestFile[];
  onShareOSFiles: () => Promise<void>;
  onRemoveGuestFile: (id: string) => Promise<void>;
}

export const GuestShareModal: React.FC<GuestShareModalProps> = ({
  open,
  onClose,
  guestURL,
  guestEnabled,
  onToggleGuest,
  guestFiles,
  onShareOSFiles,
  onRemoveGuestFile,
}) => {
  const [copied, setCopied] = useState(false);

  if (!open) return null;

  const handleCopy = async () => {
    await navigator.clipboard.writeText(guestURL);
    setCopied(true);
    setTimeout(() => setCopied(false), 1600);
  };

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/75 backdrop-blur-sm p-4">
      <div className="glass-panel w-full max-w-xl rounded-2xl border border-slate-700/80 overflow-hidden">
        <div className="flex items-center justify-between px-5 py-4 border-b border-slate-800">
          <div className="flex items-center gap-2.5">
            <Globe className="h-4 w-4 text-cyan-300" />
            <h3 className="text-sm font-semibold text-white">
              Guest Web Mode & 1-Click Laptop 2 Setup
            </h3>
          </div>
          <button
            onClick={onClose}
            className="rounded-lg p-1 text-slate-400 hover:text-white hover:bg-slate-800 cursor-pointer"
          >
            <X className="h-4 w-4" />
          </button>
        </div>

        <div className="p-5 flex flex-col gap-5">
          <div className="flex flex-col sm:flex-row gap-5 items-center">
            <div className="rounded-2xl bg-white p-3 shrink-0 shadow-lg">
              <QRCodeSVG value={guestURL} size={136} level="M" />
            </div>

            <div className="flex-1 min-w-0 flex flex-col gap-3">
              <p className="text-xs text-slate-300 leading-relaxed">
                Open this URL on your <strong className="text-white">second Windows laptop</strong>{' '}
                or phone on the same Wi-Fi to instantly send/receive files in any browser — or grab{' '}
                <span className="font-mono text-emerald-300">VLan.exe</span> in 1 click for full
                multi-lane turbo speed.
              </p>

              <div className="flex gap-2">
                <input
                  readOnly
                  value={guestURL}
                  className="flex-1 min-w-0 rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 font-mono text-xs text-cyan-300"
                />
                <button
                  onClick={handleCopy}
                  className="inline-flex items-center gap-1.5 rounded-lg bg-cyan-500/20 border border-cyan-500/40 hover:bg-cyan-500/30 px-3 py-2 text-xs font-medium text-cyan-200 cursor-pointer"
                >
                  {copied ? <Check className="h-3.5 w-3.5" /> : <Copy className="h-3.5 w-3.5" />}
                  {copied ? 'Copied' : 'Copy'}
                </button>
              </div>

              <label className="inline-flex items-center gap-2 text-xs text-slate-300 cursor-pointer">
                <input
                  type="checkbox"
                  checked={guestEnabled}
                  onChange={(e) => onToggleGuest(e.target.checked)}
                  className="h-4 w-4 rounded border-slate-600 bg-slate-900 text-cyan-500"
                />
                Enable Guest Web Access on local Wi-Fi
              </label>
            </div>
          </div>

          <div className="rounded-xl border border-emerald-500/30 bg-emerald-500/10 p-3 flex items-center gap-2.5 text-xs text-emerald-200">
            <Download className="h-4 w-4 shrink-0" />
            <span>
              Direct EXE Beam:{' '}
              <span className="font-mono text-white">
                {guestURL.replace(/\/guest$/, '/download-agent')}
              </span>
            </span>
          </div>

          {/* Shared files shelf */}
          <div className="border-t border-slate-800 pt-4">
            <div className="flex items-center justify-between mb-2.5">
              <h4 className="text-xs font-semibold text-slate-200">
                Files Shared to Guest Downloads ({guestFiles.length})
              </h4>
              <button
                onClick={onShareOSFiles}
                className="inline-flex items-center gap-1.5 rounded-lg border border-slate-700 bg-slate-900 hover:bg-slate-800 px-2.5 py-1.5 text-[11px] font-medium text-slate-100 cursor-pointer"
              >
                <FilePlus2 className="h-3.5 w-3.5 text-cyan-300" />
                Add Files for Guests
              </button>
            </div>

            {guestFiles.length === 0 ? (
              <div className="rounded-lg border border-dashed border-slate-800 bg-slate-950/40 py-4 text-center text-[11px] text-slate-500">
                No files on the guest download shelf yet.
              </div>
            ) : (
              <div className="max-h-36 overflow-y-auto flex flex-col gap-1.5">
                {guestFiles.map((gf) => (
                  <div
                    key={gf.id}
                    className="flex items-center justify-between gap-2 rounded-lg bg-slate-950/70 border border-slate-800 px-3 py-2"
                  >
                    <div className="min-w-0">
                      <div className="text-xs text-slate-100 truncate">{gf.name}</div>
                      <div className="text-[10px] font-mono text-slate-500">
                        {formatBytes(gf.size)}
                      </div>
                    </div>
                    <button
                      onClick={() => onRemoveGuestFile(gf.id)}
                      className="p-1 text-slate-500 hover:text-rose-300 cursor-pointer"
                    >
                      <Trash2 className="h-3.5 w-3.5" />
                    </button>
                  </div>
                ))}
              </div>
            )}
          </div>
        </div>
      </div>
    </div>
  );
};
