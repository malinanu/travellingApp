'use client';

// Subscriptions: revenue tiles, state tabs and one row per vendor with its
// plan. Money is LKR from real PayHere payments (/admin/kpis revenue);
// "Grant plan" comps a plan for a set number of days without payment
// (audited, never counted as revenue).

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Gift } from 'lucide-react';
import { useState } from 'react';

import { formatCurrency } from '@spotto/shared';
import type { AdminKPIs, PackagesConfig, Subscription } from '@spotto/shared';
import Shell, { hasAdminPerm, useMe } from '../../components/shell';
import { InlineErrorBanner } from '../../components/route-status';
import { api } from '../../lib/api';
import PackageBuilder from '../../components/package-builder';

const STATE_TABS = ['all', 'active', 'soon', 'cancelling', 'overdue', 'comp', 'free'] as const;
const STATE_STYLE: Record<string, string> = {
  active: '#16a34a', soon: '#d97706', cancelling: '#d97706', overdue: '#e11d48', pending: '#0b6f86',
  comp: '#0b6f86', free: '#6c8582',
};
// The free package can't be granted (the server refuses it).
const FREE_PACKAGE_SLUG = 'starter';

export default function SubscriptionsPage() {
  const qc = useQueryClient();
  const { data: me } = useMe();
  const canGrant = hasAdminPerm(me, 'subscriptions.upgrade');
  const [viewMode, setViewMode] = useState<'subscribers' | 'builder'>('subscribers');
  const [tab, setTab] = useState<(typeof STATE_TABS)[number]>('all');
  const { data: subs = [], isError, isLoading, refetch } = useQuery<Subscription[]>({
    queryKey: ['admin-subs'],
    queryFn: () => api.get<Subscription[]>('/admin/subscriptions'),
  });

  const { data: kpis, isError: kpisFailed, refetch: refetchKpis } = useQuery<AdminKPIs>({ queryKey: ['kpis'], queryFn: () => api.get<AdminKPIs>('/admin/kpis') });
  // Plan names and the grantable plans come from the packages admins edit.
  const { data: pkgConfig } = useQuery<PackagesConfig>({
    queryKey: ['admin-packages'],
    queryFn: () => api.get<PackagesConfig>('/admin/packages'),
  });
  const packages = [...(pkgConfig?.packages ?? [])].sort((a, b) => a.sortOrder - b.sortOrder);
  const planName = (slug: string) => packages.find((p) => p.slug === slug)?.name ?? slug;
  const grantable = packages.filter((p) => p.slug !== FREE_PACKAGE_SLUG);
  const [granting, setGranting] = useState<Subscription | null>(null);
  const [grantPkg, setGrantPkg] = useState('');
  const [grantDays, setGrantDays] = useState('30');
  const pkgChoice = grantPkg || grantable[0]?.slug || '';

  const grant = useMutation({
    mutationFn: ({ id, pkg, days }: { id: string; pkg: string; days: number }) =>
      api.post(`/admin/subscriptions/${id}/grant`, { package: pkg, days }),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['admin-subs'] });
      qc.invalidateQueries({ queryKey: ['kpis'] });
      setGranting(null);
    },
  });
  const askGrant = (s: Subscription) => {
    grant.reset();
    setGrantPkg('');
    setGrantDays('30');
    setGranting(s);
  };
  const submitGrant = (e: React.FormEvent) => {
    e.preventDefault();
    const days = Math.floor(Number(grantDays));
    if (!granting || !pkgChoice || !days) return;
    grant.mutate({ id: granting.id, pkg: pkgChoice, days });
  };

  const rev = kpis?.revenue;
  const overdue = subs.filter((s) => s.state === 'overdue').length;

  const filtered = subs.filter((s) => tab === 'all' || s.state === tab);

  return (
    <Shell>
      {/* Top Navigation Mode Tabs */}
      <div className="flex items-center justify-between mb-5 pb-3 border-b border-line">
        <div className="flex flex-wrap gap-2">
          <button
            onClick={() => setViewMode('subscribers')}
            className={`btn !py-2 !px-4 text-[13.5px] font-bold transition-all ${
              viewMode === 'subscribers'
                ? '!bg-ink text-white !border-ink shadow-sm'
                : '!bg-surface text-muted hover:text-ink !border-line'
            }`}
          >
            Vendor Subscribers
          </button>
          <button
            onClick={() => setViewMode('builder')}
            className={`btn !py-2 !px-4 text-[13.5px] font-bold transition-all flex items-center gap-2 ${
              viewMode === 'builder'
                ? '!bg-accent text-white !border-accent shadow-sm'
                : '!bg-surface text-muted hover:text-ink !border-line'
            }`}
          >
            <span>Package Builder</span>
            <span className="text-[10px] uppercase font-bold tracking-wider px-1.5 py-0.2 rounded bg-black/10 dark:bg-white/20">
              LKR pricing
            </span>
          </button>
        </div>
      </div>

      {viewMode === 'builder' ? (
        <PackageBuilder />
      ) : (
        <>
          {isError && <InlineErrorBanner message="Couldn't load subscriptions." onRetry={() => refetch()} />}
          {kpisFailed && !kpis && <InlineErrorBanner message="Couldn't load subscription revenue." onRetry={() => refetchKpis()} />}
      <div className="grid grid-cols-2 lg:grid-cols-5 gap-4 mb-5">
        {/* "—" until the figures load (or when they failed), never a made-up 0. */}
        <Tile label="MRR (paying plans)" value={rev ? formatCurrency(rev.mrr ?? 0) : '—'} />
        <Tile label="Revenue, last 30 days" value={rev ? formatCurrency(rev.revenue30d ?? 0) : '—'} />
        <Tile label="Paying vendors" value={rev ? `${rev.payingVendors ?? 0}` : '—'} />
        <Tile label="Comped vendors" value={rev ? `${rev.compedVendors ?? 0}` : '—'} />
        <Tile label="Overdue" value={isLoading || isError ? '—' : `${overdue}`} tone={overdue > 0 ? '#e11d48' : undefined} />
      </div>

      <div className="flex flex-wrap gap-1.5 mb-4">
        {STATE_TABS.map((t) => (
          <button key={t} onClick={() => setTab(t)} className="btn capitalize"
            style={{
              background: tab === t ? 'var(--accent)' : 'var(--surface)',
              color: tab === t ? '#fff' : 'var(--ink)',
              borderColor: tab === t ? 'var(--accent)' : 'var(--line)',
            }}>
            {t}
          </button>
        ))}
      </div>

      <div className="panel overflow-x-auto">
        <table className="w-full text-[13.5px]">
          <thead className="sticky top-0" style={{ background: 'var(--surface)' }}>
            <tr className="text-left border-b border-line">
              <Th>Vendor</Th><Th>Town</Th><Th>Plan</Th><Th>MRR</Th><Th>Renews / ends</Th><Th>State</Th><Th />
            </tr>
          </thead>
          <tbody>
            {filtered.map((s) => (
              <tr key={s.id} className="border-b border-line last:border-0 group">
                <td className="px-4 py-3 font-bold">{s.vendor}</td>
                <td className="px-4 py-3 text-muted font-medium">{s.town}</td>
                <td className="px-4 py-3 font-semibold">
                  {planName(s.tier)}
                  {s.interval && s.state !== 'free' && <span className="text-muted font-medium"> · {s.interval === 'six_month' ? '6 months' : s.interval}</span>}
                </td>
                <td className="px-4 py-3 font-bold">{s.mrr ? formatCurrency(s.mrr) : '—'}</td>
                <td className="px-4 py-3 text-muted font-medium">
                  {s.renewsAt ? new Date(s.renewsAt).toLocaleDateString() : s.since}
                </td>
                <td className="px-4 py-3">
                  <span className="font-bold text-[12px] uppercase" style={{ color: STATE_STYLE[s.state] }}>{s.state}</span>
                </td>
                <td className="px-4 py-3 text-right">
                  {canGrant && (s.state === 'free' || s.state === 'comp') && (
                    <button
                      className="btn !py-1.5 opacity-100 lg:opacity-0 lg:group-hover:opacity-100 focus:opacity-100 transition-opacity flex items-center gap-1.5 ml-auto"
                      onClick={() => askGrant(s)}
                      disabled={grant.isPending}
                    >
                      <Gift size={13} /> Grant plan
                    </button>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
        </>
      )}

      {granting && (
        <div className="fixed inset-0 z-[80] flex items-end sm:items-center justify-center p-4" role="dialog" aria-modal="true">
          <div className="absolute inset-0 bg-black/40" onClick={() => setGranting(null)} />
          <form onSubmit={submitGrant} className="relative w-full max-w-md rounded-2xl bg-surface border border-line p-5 shadow-xl">
            <h3 className="font-extrabold text-[16px] text-ink">Grant a plan to {granting.vendor}</h3>
            <p className="mt-1 text-[12.5px] font-semibold text-muted">No payment is taken, and it never counts as revenue.</p>
            <label className="block mt-4">
              <span className="text-[12px] font-extrabold text-muted">Plan</span>
              <select
                autoFocus
                value={pkgChoice}
                onChange={(e) => setGrantPkg(e.target.value)}
                className="mt-1 w-full rounded-xl border border-line bg-transparent px-3 py-2 text-[13.5px] text-ink outline-none focus:border-accent"
              >
                {grantable.map((p) => (
                  <option key={p.slug} value={p.slug}>{p.name}</option>
                ))}
              </select>
            </label>
            {grantable.length === 0 && (
              <p className="mt-1 text-[12px] font-semibold text-muted">No paid packages to grant yet. Add one in the Package Builder.</p>
            )}
            <label className="block mt-3">
              <span className="text-[12px] font-extrabold text-muted">For how many days? (1-366)</span>
              <input
                type="number"
                inputMode="numeric"
                min={1}
                max={366}
                value={grantDays}
                onChange={(e) => setGrantDays(e.target.value)}
                className="mt-1 w-full rounded-xl border border-line bg-transparent px-3 py-2 text-[13.5px] text-ink outline-none focus:border-accent"
              />
            </label>
            {grant.isError && <p className="mt-2 text-[12.5px] font-semibold text-rose-600">{(grant.error as Error).message}</p>}
            <div className="mt-5 flex justify-end gap-2">
              <button
                type="button"
                onClick={() => setGranting(null)}
                className="rounded-xl px-4 py-2 text-[13.5px] font-extrabold text-ink-soft border border-line hover:bg-black/5"
              >
                Cancel
              </button>
              <button
                type="submit"
                disabled={!pkgChoice || !Number(grantDays) || grant.isPending}
                className="rounded-xl px-4 py-2 text-[13.5px] font-extrabold text-white bg-accent hover:opacity-90 disabled:opacity-50"
              >
                Grant plan
              </button>
            </div>
          </form>
        </div>
      )}
    </Shell>
  );
}

function Tile({ label, value, tone }: { label: string; value: string; tone?: string }) {
  return (
    <div className="panel p-4">
      <p className="text-[11.5px] font-bold text-muted">{label}</p>
      <p className="text-[24px] font-bold mt-1" style={tone ? { color: tone } : undefined}>{value}</p>
    </div>
  );
}

function Th({ children }: { children?: React.ReactNode }) {
  return <th className="px-4 py-3 text-[11px] font-bold uppercase text-muted">{children}</th>;
}
