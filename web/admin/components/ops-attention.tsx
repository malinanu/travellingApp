'use client';

import Link from 'next/link';
import { AlertTriangle, ArrowRight, CheckCircle2, Info, RotateCw, ShieldAlert } from 'lucide-react';
import type { AdminOpsAttentionItem } from '@spotto/shared';
import { useOpsAttention } from './shell';

const TONE: Record<AdminOpsAttentionItem['tone'], { icon: typeof Info; box: string; text: string }> = {
  danger: { icon: ShieldAlert, box: 'border-red-500/40 bg-red-500/10', text: 'text-red-700' },
  warn: { icon: AlertTriangle, box: 'border-amber-500/40 bg-amber-500/10', text: 'text-amber-800' },
  info: { icon: Info, box: 'border-line bg-black/[0.03]', text: 'text-[color:var(--ink)]' },
};

function when(at?: string) {
  if (!at) return null;
  const d = new Date(at);
  if (Number.isNaN(d.getTime())) return null;
  return d.toLocaleString(undefined, { month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit' });
}

/** Dashboard "Needs attention": one tile per ops problem the admin can act
 * on, linking to the page that resolves it. Hidden while loading, so the
 * rest of the dashboard isn't held up by it; a failed call shows one small
 * line, never "Nothing needs attention". */
export default function OpsAttentionPanel() {
  const { data, isError, refetch } = useOpsAttention(true);
  if (isError) {
    return (
      <div className="mb-6 flex items-center gap-2 rounded-xl border border-line px-4 py-3 text-[13px] text-rose-600" role="alert">
        <AlertTriangle className="h-4 w-4 shrink-0" />
        <span className="flex-1 min-w-0">Couldn&apos;t load what needs attention.</span>
        <button type="button" onClick={() => refetch()} className="shrink-0 inline-flex items-center gap-1 font-bold text-[12.5px] underline underline-offset-2">
          <RotateCw className="h-3 w-3" /> Retry
        </button>
      </div>
    );
  }
  if (!data) return null;
  const items = data.items ?? [];
  if (items.length === 0) {
    return (
      <div className="mb-6 flex items-center gap-2 rounded-xl border border-line px-4 py-3 text-[13px] text-[var(--muted)]">
        <CheckCircle2 className="h-4 w-4 text-emerald-500" />
        Nothing needs attention right now.
      </div>
    );
  }
  return (
    <section className="mb-6" aria-label="Needs attention">
      <h2 className="mb-3 text-[13px] font-bold uppercase tracking-[0.12em] text-[var(--muted)]">Needs attention</h2>
      <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 gap-3">
        {items.map((it) => {
          const t = TONE[it.tone] ?? TONE.info;
          const Icon = t.icon;
          const at = when(it.at);
          return (
            <Link key={it.id} href={it.href} className={`group flex items-start gap-3 rounded-xl border p-4 transition-colors hover:border-[color:var(--accent)] ${t.box}`}>
              <Icon className={`mt-0.5 h-5 w-5 shrink-0 ${t.text}`} />
              <span className="min-w-0 flex-1">
                <span className="flex items-baseline gap-2">
                  <span className={`text-2xl font-bold leading-none ${t.text}`}>{it.count.toLocaleString()}</span>
                  <span className="text-[13px] font-semibold text-[color:var(--ink)]">{it.label}</span>
                </span>
                <span className="mt-1 block text-[12px] text-[var(--muted)]">{it.detail}</span>
                {at && <span className="mt-1 block text-[11px] font-semibold text-[var(--muted)]">{it.id === 'push-scheduled' ? 'Next' : 'Latest'}: {at}</span>}
              </span>
              <ArrowRight className="mt-1 h-4 w-4 shrink-0 text-[var(--muted)] group-hover:text-[color:var(--ink)]" />
            </Link>
          );
        })}
      </div>
    </section>
  );
}
