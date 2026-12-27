import React from 'react';
import { AlertTriangle, RotateCcw } from 'lucide-react';

interface ErrorBoundaryProps {
  children: React.ReactNode;
}

interface ErrorBoundaryState {
  hasError: boolean;
  message: string;
}

export class ErrorBoundary extends React.Component<ErrorBoundaryProps, ErrorBoundaryState> {
  constructor(props: ErrorBoundaryProps) {
    super(props);
    this.state = { hasError: false, message: '' };
  }

  static getDerivedStateFromError(error: Error): ErrorBoundaryState {
    return {
      hasError: true,
      message: error?.message || 'An unexpected UI error occurred.',
    };
  }

  componentDidCatch(error: Error, info: React.ErrorInfo): void {
    console.error('[VLan UI ErrorBoundary]', error, info);
  }

  render() {
    if (this.state.hasError) {
      return (
        <div className="min-h-screen bg-[#090B10] text-slate-100 flex items-center justify-center p-6">
          <div className="max-w-md w-full rounded-2xl border border-rose-500/40 bg-[#111520] p-6 shadow-2xl">
            <div className="flex items-center gap-3 mb-3">
              <div className="flex h-10 w-10 items-center justify-center rounded-xl bg-rose-500/15 border border-rose-500/35">
                <AlertTriangle className="h-5 w-5 text-rose-300" />
              </div>
              <div>
                <h1 className="text-base font-semibold text-white">VLan UI Encountered an Error</h1>
                <p className="text-xs text-slate-400">Reload to reconnect to the local engine.</p>
              </div>
            </div>
            <pre className="rounded-xl bg-slate-950/80 border border-slate-800 p-3 text-xs font-mono text-rose-200 whitespace-pre-wrap break-words mb-4">
              {this.state.message}
            </pre>
            <button
              type="button"
              onClick={() => window.location.reload()}
              className="w-full inline-flex items-center justify-center gap-2 rounded-xl bg-cyan-500 hover:bg-cyan-400 text-slate-950 font-semibold text-xs px-4 py-2.5 cursor-pointer transition"
            >
              <RotateCcw className="h-3.5 w-3.5" />
              Reload Control Center
            </button>
          </div>
        </div>
      );
    }
    return this.props.children;
  }
}
