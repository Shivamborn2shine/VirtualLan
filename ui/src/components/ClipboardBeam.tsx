import React, { useState } from 'react';
import { Check, ClipboardCopy, MessageSquareText, Send } from 'lucide-react';
import type { ClipboardItem, PeerInfo } from '../types';
import { formatTime } from '../utils/format';

interface ClipboardBeamProps {
  items: ClipboardItem[];
  peers: PeerInfo[];
  selectedPeerId: string;
  onSend: (peerId: string, text: string) => Promise<void>;
}

export const ClipboardBeam: React.FC<ClipboardBeamProps> = ({
  items,
  peers,
  selectedPeerId,
  onSend,
}) => {
  const [text, setText] = useState('');
  const [sending, setSending] = useState(false);
  const [copiedId, setCopiedId] = useState<string | null>(null);
  const safeItems = Array.isArray(items) ? items : [];

  const onlinePeer = peers.find((p) => p.deviceId === selectedPeerId && p.online);

  const handleSend = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!onlinePeer || !text.trim()) return;
    setSending(true);
    try {
      await onSend(onlinePeer.deviceId, text.trim());
      setText('');
    } finally {
      setSending(false);
    }
  };

  const handleCopy = async (item: ClipboardItem) => {
    await navigator.clipboard.writeText(item.text);
    setCopiedId(item.id);
    setTimeout(() => setCopiedId(null), 1500);
  };

  return (
    <section className="glass-panel rounded-2xl p-5 flex flex-col gap-3">
      <div className="flex items-center gap-2">
        <MessageSquareText className="h-4 w-4 text-cyan-300" />
        <h2 className="text-sm font-semibold text-white">Clipboard & Link Beam</h2>
      </div>

      <form onSubmit={handleSend} className="flex gap-2">
        <input
          type="text"
          value={text}
          onChange={(e) => setText(e.target.value)}
          placeholder={
            onlinePeer
              ? `Beam text or link to ${onlinePeer.deviceName}…`
              : 'Select an online peer to beam text…'
          }
          className="flex-1 min-w-0 rounded-lg border border-slate-700/70 bg-slate-950/70 px-3 py-2 text-xs text-slate-100 placeholder:text-slate-500 focus:border-cyan-400/70 focus:outline-none"
        />
        <button
          type="submit"
          disabled={!onlinePeer || !text.trim() || sending}
          className="inline-flex items-center gap-1.5 rounded-lg bg-cyan-500/20 border border-cyan-500/40 hover:bg-cyan-500/30 disabled:opacity-45 px-3 py-2 text-xs font-medium text-cyan-200 transition cursor-pointer"
        >
          <Send className="h-3.5 w-3.5" />
          Beam
        </button>
      </form>

      {safeItems.length > 0 && (
        <div className="max-h-36 overflow-y-auto flex flex-col gap-1.5 pr-1">
          {safeItems.map((item) => (
            <div
              key={item.id}
              className="flex items-center justify-between gap-2 rounded-lg bg-slate-950/60 border border-slate-800/80 px-3 py-2"
            >
              <div className="min-w-0 flex-1">
                <div className="text-xs text-slate-100 truncate">{item.text}</div>
                <div className="text-[10px] font-mono text-slate-500 mt-0.5">
                  {item.direction === 'send'
                    ? `Sent to ${item.fromName}`
                    : `From ${item.fromName}`}{' '}
                  • {formatTime(item.createdAt)}
                </div>
              </div>
              <button
                onClick={() => handleCopy(item)}
                className="shrink-0 inline-flex items-center gap-1 rounded-md border border-slate-700/70 bg-slate-800/70 hover:bg-slate-700 px-2 py-1 text-[10px] text-slate-300 cursor-pointer"
              >
                {copiedId === item.id ? (
                  <>
                    <Check className="h-3 w-3 text-emerald-300" /> Copied
                  </>
                ) : (
                  <>
                    <ClipboardCopy className="h-3 w-3" /> Copy
                  </>
                )}
              </button>
            </div>
          ))}
        </div>
      )}
    </section>
  );
};
