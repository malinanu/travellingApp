'use client';

import { AlertTriangle, RotateCw } from 'lucide-react';

/** Shown in place of a list, chart or form when its GET failed, so a
 * failed load never reads as "nothing here". Retry re-runs the query. */
export function LoadError({ what, onRetry, retrying = false }: { what: string; onRetry: () => void; retrying?: boolean }) {
  return (
    <div className="rounded-2xl border border-rose-200 bg-rose-50/60 px-4 py-3.5 flex flex-wrap items-center gap-3" role="alert">
      <AlertTriangle size={17} className="shrink-0 text-rose-600" />
      <p className="flex-1 min-w-0 text-[13px] font-bold text-rose-700">Couldn&apos;t load {what}.</p>
      <button
        type="button"
        onClick={onRetry}
        disabled={retrying}
        className="inline-flex items-center gap-1.5 rounded-lg border border-rose-200 bg-surface px-3 py-1.5 text-[12.5px] font-extrabold text-rose-700 hover:bg-rose-50 disabled:opacity-60"
      >
        <RotateCw size={13} className={retrying ? 'animate-spin' : ''} /> {retrying ? 'Retrying…' : 'Retry'}
      </button>
    </div>
  );
}
