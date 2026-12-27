import React, { useState } from 'react';
import { ArrowDownLeft, Check, ShieldCheck, X } from 'lucide-react';
import type { TransferSnapshot } from '../types';
import { formatBytes } from '../utils/format';

interface IncomingModalProps {
  offer: TransferSnapshot | null;
  onAccept: (id: string, trustPeer: boolean) => Promise<void>;
  onReject: (id: string) => Promise<void>;
}

export const IncomingModal: React.FC<IncomingModalProps> = ({
  offer,
  onAccept,
  onReject,
}) => {
  const [trust, setTrust] = useState(true);
  const [busy, setBusy] = useState(false);

  if (!offer) return null;

  const handleAccept = async () => {
    setBusy(true);
    try {
      await onAccept(offer.transferId, trust);
    } finally {
      setBusy(false);
    }
  };

  const handleReject = async () => {
    setBusy(true);
    try {
      await onReject(offer.transferId);
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/75 backdrop-blur-sm p-4">
      <div className="glass-panel w-full max-w-md rounded-2xl border border-emerald-500/40 p-6 shadow-2xl shadow-emerald-950/50">
        <div className="flex items-center gap-3">
          <div className="flex h-11 w-11 items-center justify-center rounded-xl bg-emerald-500/15 border border-emerald-500/35">
            <ArrowDownLeft className="h-5 w-5 text-emerald-300" />
          </div>
          <div>
            <h3 className="text-base font-semibold text-white">Incoming Hyper-Transfer</h3>
            <p className="text-xs text-slate-400">
              From <span className="text-emerald-300 font-medium">{offer.peerName}</span>
            </p>
          </div>
        </div>

        <div className="mt-4 rounded-xl bg-slate-950/70 border border-slate-800 p-4 flex flex-col gap-2">
          <div className="text-sm font-medium text-white truncate">{offer.title}</div>
          <div className="flex items-center gap-3 text-xs font-mono text-slate-400 flex-wrap">
            <span className="text-cyan-300">{formatBytes(offer.totalBytes)}</span>
            <span>•</span>
            <span>
              {offer.totalFiles} file{offer.totalFiles !== 1 ? 's' : ''}
            </span>
            <span>•</span>
            <span>{offer.modeLabel}</span>
          </div>
        </div>

        <label className="mt-4 flex items-center gap-2.5 cursor-pointer select-none">
          <input
            type="checkbox"
            checked={trust}
            onChange={(e) => setTrust(e.target.checked)}
            className="h-4 w-4 rounded border-slate-600 bg-slate-900 text-emerald-500 focus:ring-emerald-500"
          />
          <span className="text-xs text-slate-200 inline-flex items-center gap-1.5">
            <ShieldCheck className="h-3.5 w-3.5 text-emerald-300" />
            Always trust & auto-accept from {offer.peerName}
          </span>
        </label>

        <div className="mt-5 flex gap-2.5">
          <button
            disabled={busy}
            onClick={handleReject}
            className="flex-1 inline-flex items-center justify-center gap-1.5 rounded-xl border border-slate-700 bg-slate-900 hover:bg-rose-500/20 hover:border-rose-500/40 px-4 py-2.5 text-xs font-medium text-slate-200 hover:text-rose-200 transition cursor-pointer"
          >
            <X className="h-4 w-4" /> Decline
          </button>
          <button
            disabled={busy}
            onClick={handleAccept}
            className="flex-1 inline-flex items-center justify-center gap-1.5 rounded-xl bg-emerald-500 hover:bg-emerald-400 text-slate-950 font-semibold px-4 py-2.5 text-xs transition cursor-pointer"
          >
            <Check className="h-4 w-4" /> Accept Transfer
          </button>
        </div>
      </div>
    </div>
  );
};
