import React, { useEffect, useRef, useState } from 'react';
import {
  CheckCircle2,
  Download,
  MessageSquareText,
  Send,
  UploadCloud,
  Wifi,
  Zap,
} from 'lucide-react';
import type { GuestFile } from '../types';
import { formatBytes } from '../utils/format';

interface GuestInfo {
  deviceName: string;
  linkLabel: string;
  files: GuestFile[];
  agentAvailable: boolean;
  agentSize: number;
  agentURL: string;
}

export const GuestModePage: React.FC = () => {
  const [info, setInfo] = useState<GuestInfo | null>(null);
  const [uploading, setUploading] = useState(false);
  const [statusMsg, setStatusMsg] = useState('');
  const [text, setText] = useState('');
  const fileRef = useRef<HTMLInputElement>(null);

  const loadInfo = async () => {
    const res = await fetch('/api/guest/info');
    if (res.ok) {
      setInfo(await res.json());
    }
  };

  useEffect(() => {
    void loadInfo();
    const timer = setInterval(loadInfo, 5000);
    return () => clearInterval(timer);
  }, []);

  const uploadFiles = async (files: FileList) => {
    if (!files.length) return;
    setUploading(true);
    setStatusMsg('');
    try {
      const fd = new FormData();
      Array.from(files).forEach((f) => fd.append('files', f));
      const res = await fetch('/api/guest/upload', { method: 'POST', body: fd });
      const data = await res.json();
      if (!res.ok) throw new Error(data.error || 'Upload failed');
      setStatusMsg(`Sent ${data.title} (${formatBytes(data.totalBytes)}) to ${info?.deviceName}!`);
    } catch (e) {
      setStatusMsg(e instanceof Error ? e.message : 'Upload failed');
    } finally {
      setUploading(false);
    }
  };

  const sendText = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!text.trim()) return;
    const res = await fetch('/api/guest/clipboard', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ text: text.trim() }),
    });
    if (res.ok) {
      setStatusMsg('Text snippet beamed!');
      setText('');
    }
  };

  return (
    <div className="min-h-screen px-4 py-8 max-w-2xl mx-auto flex flex-col gap-5">
      <header className="glass-panel rounded-2xl p-5 flex items-center justify-between gap-3 flex-wrap">
        <div className="flex items-center gap-3">
          <div className="flex h-10 w-10 items-center justify-center rounded-xl bg-gradient-to-br from-cyan-400 to-emerald-400 text-slate-950 font-black">
            <Zap className="h-5 w-5" />
          </div>
          <div>
            <h1 className="text-base font-bold text-white">VLan Guest Beam</h1>
            <p className="text-xs text-slate-400 flex items-center gap-1.5">
              <Wifi className="h-3 w-3 text-emerald-300" />
              Connected to <span className="text-slate-200">{info?.deviceName || 'host…'}</span>
            </p>
          </div>
        </div>
        <span className="text-[11px] font-mono px-2.5 py-1 rounded-full bg-emerald-500/15 border border-emerald-500/35 text-emerald-300">
          {info?.linkLabel || 'Same Wi-Fi'}
        </span>
      </header>

      {/* 1-Click Native Windows Agent Download */}
      {info?.agentAvailable && (
        <a
          href={info.agentURL}
          className="glass-panel rounded-2xl p-5 border border-emerald-500/40 bg-emerald-500/10 hover:bg-emerald-500/15 transition flex items-center justify-between gap-4"
        >
          <div>
            <div className="text-sm font-bold text-white flex items-center gap-2">
              <Download className="h-4 w-4 text-emerald-300" />
              Download VLan.exe for Windows
            </div>
            <p className="text-xs text-emerald-100/80 mt-1">
              Run on this laptop for full multi-lane parallel turbo speeds + folder streaming (
              {formatBytes(info.agentSize)})
            </p>
          </div>
          <span className="shrink-0 rounded-xl bg-emerald-400 text-slate-950 font-bold text-xs px-4 py-2.5">
            Get EXE
          </span>
        </a>
      )}

      {/* Upload Dropzone */}
      <section className="glass-panel rounded-2xl p-5">
        <input
          ref={fileRef}
          type="file"
          multiple
          className="hidden"
          onChange={(e) => e.target.files && uploadFiles(e.target.files)}
        />
        <button
          disabled={uploading}
          onClick={() => fileRef.current?.click()}
          className="w-full rounded-xl border-2 border-dashed border-cyan-500/40 hover:border-cyan-400 bg-slate-950/50 py-10 px-4 text-center transition cursor-pointer"
        >
          <UploadCloud className="mx-auto h-9 w-9 text-cyan-300 mb-2" />
          <div className="text-sm font-semibold text-white">
            {uploading ? 'Sending over Wi-Fi…' : `Send Files to ${info?.deviceName || 'Host'}`}
          </div>
          <div className="text-xs text-slate-400 mt-1">
            Tap to pick photos, videos, or documents — zero cloud upload
          </div>
        </button>

        {statusMsg && (
          <div className="mt-3 rounded-xl bg-emerald-500/15 border border-emerald-500/35 px-3 py-2 text-xs text-emerald-200 flex items-center gap-2">
            <CheckCircle2 className="h-4 w-4 shrink-0" />
            {statusMsg}
          </div>
        )}
      </section>

      {/* Download Shared Files */}
      <section className="glass-panel rounded-2xl p-5 flex flex-col gap-3">
        <h2 className="text-sm font-semibold text-white">
          Available Downloads ({info?.files.length || 0})
        </h2>
        {!info?.files.length ? (
          <div className="text-xs text-slate-500 py-3 text-center">
            No files currently shared from {info?.deviceName || 'the host'}.
          </div>
        ) : (
          <div className="flex flex-col gap-2">
            {info.files.map((gf) => (
              <a
                key={gf.id}
                href={`/api/guest/download/${gf.id}`}
                className="flex items-center justify-between gap-3 rounded-xl bg-slate-950/70 border border-slate-800 hover:border-cyan-500/40 px-4 py-3 transition"
              >
                <div className="min-w-0">
                  <div className="text-xs font-medium text-white truncate">{gf.name}</div>
                  <div className="text-[11px] font-mono text-slate-400">{formatBytes(gf.size)}</div>
                </div>
                <Download className="h-4 w-4 text-cyan-300 shrink-0" />
              </a>
            ))}
          </div>
        )}
      </section>

      {/* Send Text Snippet */}
      <section className="glass-panel rounded-2xl p-5">
        <h2 className="text-sm font-semibold text-white flex items-center gap-2 mb-2.5">
          <MessageSquareText className="h-4 w-4 text-cyan-300" />
          Send Text or Link
        </h2>
        <form onSubmit={sendText} className="flex gap-2">
          <input
            type="text"
            value={text}
            onChange={(e) => setText(e.target.value)}
            placeholder="Paste a URL or message…"
            className="flex-1 min-w-0 rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-xs text-white focus:border-cyan-400 focus:outline-none"
          />
          <button
            type="submit"
            disabled={!text.trim()}
            className="inline-flex items-center gap-1.5 rounded-lg bg-cyan-500 hover:bg-cyan-400 disabled:opacity-45 text-slate-950 font-semibold px-4 py-2 text-xs cursor-pointer"
          >
            <Send className="h-3.5 w-3.5" /> Send
          </button>
        </form>
      </section>
    </div>
  );
};

export default GuestModePage;
