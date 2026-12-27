import React, { useEffect, useState } from 'react';
import { FolderOpen, Save, Settings, ShieldAlert, ShieldCheck, X } from 'lucide-react';
import type { AppConfig } from '../types';

interface SettingsModalProps {
  open: boolean;
  onClose: () => void;
  config: AppConfig;
  firewallOK: boolean;
  onSave: (patch: Partial<AppConfig>) => Promise<void>;
  onPickSaveDir: () => Promise<string | null>;
}

export const SettingsModal: React.FC<SettingsModalProps> = ({
  open,
  onClose,
  config,
  firewallOK,
  onSave,
  onPickSaveDir,
}) => {
  const [deviceName, setDeviceName] = useState(config.deviceName);
  const [saveDir, setSaveDir] = useState(config.saveDir);
  const [defaultLanes, setDefaultLanes] = useState(config.defaultLanes);
  const [chunkSizeMB, setChunkSizeMB] = useState(config.chunkSizeMB);
  const [autoAcceptTrusted, setAutoAcceptTrusted] = useState(config.autoAcceptTrusted);
  const [guestModeEnabled, setGuestModeEnabled] = useState(config.guestModeEnabled);
  const [saving, setSaving] = useState(false);

  useEffect(() => {
    if (open) {
      setDeviceName(config.deviceName);
      setSaveDir(config.saveDir);
      setDefaultLanes(config.defaultLanes);
      setChunkSizeMB(config.chunkSizeMB);
      setAutoAcceptTrusted(config.autoAcceptTrusted);
      setGuestModeEnabled(config.guestModeEnabled);
    }
  }, [open, config]);

  if (!open) return null;

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault();
    setSaving(true);
    try {
      await onSave({
        deviceName,
        saveDir,
        defaultLanes,
        chunkSizeMB,
        autoAcceptTrusted,
        guestModeEnabled,
      });
      onClose();
    } finally {
      setSaving(false);
    }
  };

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/75 backdrop-blur-sm p-4">
      <form
        onSubmit={handleSave}
        className="glass-panel w-full max-w-lg rounded-2xl border border-slate-700/80 overflow-hidden"
      >
        <div className="flex items-center justify-between px-5 py-4 border-b border-slate-800">
          <div className="flex items-center gap-2.5">
            <Settings className="h-4 w-4 text-cyan-300" />
            <h3 className="text-sm font-semibold text-white">VLan Engine Settings</h3>
          </div>
          <button
            type="button"
            onClick={onClose}
            className="rounded-lg p-1 text-slate-400 hover:text-white hover:bg-slate-800 cursor-pointer"
          >
            <X className="h-4 w-4" />
          </button>
        </div>

        <div className="p-5 flex flex-col gap-4">
          <div>
            <label className="block text-xs text-slate-300 mb-1">Device Name on LAN Radar</label>
            <input
              type="text"
              value={deviceName}
              onChange={(e) => setDeviceName(e.target.value)}
              className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-xs text-white focus:border-cyan-400 focus:outline-none"
            />
          </div>

          <div>
            <label className="block text-xs text-slate-300 mb-1">Default Receive Folder</label>
            <div className="flex gap-2">
              <input
                type="text"
                value={saveDir}
                onChange={(e) => setSaveDir(e.target.value)}
                className="flex-1 min-w-0 rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 font-mono text-xs text-white focus:border-cyan-400 focus:outline-none"
              />
              <button
                type="button"
                onClick={async () => {
                  const chosen = await onPickSaveDir();
                  if (chosen) setSaveDir(chosen);
                }}
                className="inline-flex items-center gap-1 rounded-lg border border-slate-700 bg-slate-900 hover:bg-slate-800 px-3 py-2 text-xs text-slate-200 cursor-pointer"
              >
                <FolderOpen className="h-3.5 w-3.5 text-amber-300" />
                Browse
              </button>
            </div>
          </div>

          <div className="grid grid-cols-2 gap-3">
            <div>
              <label className="block text-xs text-slate-300 mb-1">
                Default Parallel Lanes ({defaultLanes})
              </label>
              <input
                type="range"
                min={2}
                max={16}
                step={2}
                value={defaultLanes}
                onChange={(e) => setDefaultLanes(Number(e.target.value))}
                className="w-full accent-cyan-400"
              />
            </div>
            <div>
              <label className="block text-xs text-slate-300 mb-1">
                Chunk Size ({chunkSizeMB} MB)
              </label>
              <select
                value={chunkSizeMB}
                onChange={(e) => setChunkSizeMB(Number(e.target.value))}
                className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-xs text-white"
              >
                <option value={1}>1 MB</option>
                <option value={2}>2 MB</option>
                <option value={4}>4 MB (Recommended)</option>
                <option value={8}>8 MB</option>
                <option value={16}>16 MB</option>
              </select>
            </div>
          </div>

          <div className="flex flex-col gap-2 pt-1">
            <label className="inline-flex items-center gap-2.5 text-xs text-slate-200 cursor-pointer">
              <input
                type="checkbox"
                checked={autoAcceptTrusted}
                onChange={(e) => setAutoAcceptTrusted(e.target.checked)}
                className="h-4 w-4 rounded border-slate-600 bg-slate-900 text-emerald-500"
              />
              Auto-accept transfers from Trusted devices
            </label>
            <label className="inline-flex items-center gap-2.5 text-xs text-slate-200 cursor-pointer">
              <input
                type="checkbox"
                checked={guestModeEnabled}
                onChange={(e) => setGuestModeEnabled(e.target.checked)}
                className="h-4 w-4 rounded border-slate-600 bg-slate-900 text-cyan-500"
              />
              Allow Guest Web Mode & /download-agent on LAN
            </label>
          </div>

          {/* Firewall hint */}
          <div
            className={`rounded-xl border p-3 text-xs flex items-start gap-2.5 ${
              firewallOK
                ? 'border-emerald-500/35 bg-emerald-500/10 text-emerald-200'
                : 'border-amber-500/35 bg-amber-500/10 text-amber-200'
            }`}
          >
            {firewallOK ? (
              <ShieldCheck className="h-4 w-4 shrink-0 mt-0.5" />
            ) : (
              <ShieldAlert className="h-4 w-4 shrink-0 mt-0.5" />
            )}
            <div>
              <div className="font-semibold">
                {firewallOK
                  ? 'Windows Firewall Rule Active'
                  : 'Run Setup-Firewall.bat for Instant Wi-Fi Discovery'}
              </div>
              <div className="text-[11px] opacity-85 mt-0.5">
                Opens inbound UDP 47890 (discovery) and TCP 47891–47892 (HyperLane data & UI).
              </div>
            </div>
          </div>
        </div>

        <div className="flex justify-end gap-2 px-5 py-3.5 border-t border-slate-800 bg-slate-950/60">
          <button
            type="button"
            onClick={onClose}
            className="rounded-lg border border-slate-700 bg-slate-900 hover:bg-slate-800 px-3.5 py-2 text-xs text-slate-200 cursor-pointer"
          >
            Cancel
          </button>
          <button
            type="submit"
            disabled={saving}
            className="inline-flex items-center gap-1.5 rounded-lg bg-cyan-500 hover:bg-cyan-400 text-slate-950 font-semibold px-4 py-2 text-xs cursor-pointer"
          >
            <Save className="h-3.5 w-3.5" />
            {saving ? 'Saving…' : 'Save Settings'}
          </button>
        </div>
      </form>
    </div>
  );
};
