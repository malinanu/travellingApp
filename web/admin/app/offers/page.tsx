'use client';

// Admin Live Offers monitor queue — inspect active/ending/draft/ended vendor
// offers across the platform, monitor views/claims/redemptions, and take down
// problematic offers with an audit reason.

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Ban, Eye, Search, Tag, TicketCheck } from 'lucide-react';
import Link from 'next/link';
import { useEffect, useState } from 'react';

import type { AdminOffer, AdminOffersList } from '@spotto/shared';
import Shell, { hasAdminPerm, useMe } from '../../components/shell';
import { InlineErrorBanner } from '../../components/route-status';
import { api } from '../../lib/api';
import { StackTable } from '@spotto/shared';

type OfferTab = 'live' | 'ending' | 'scheduled' | 'draft' | 'ended' | 'all';

const STATUS_BADGE: Record<AdminOffer['status'], { label: string; bg: string; color: string }> = {
  live: { label: 'Live', bg: '#05966918', color: '#059669' },
  ending: { label: 'Ending', bg: '#d9770618', color: '#d97706' },
  scheduled: { label: 'Scheduled', bg: '#0b6f8618', color: '#0b6f86' },
  draft: { label: 'Draft', bg: '#64748b18', color: '#64748b' },
  ended: { label: 'Ended', bg: '#e11d4818', color: '#e11d48' },
};

export default function OffersMonitorPage() {
  return (
    <Shell>
      <OffersMonitor />
    </Shell>
  );
}

function OffersMonitor() {
  const qc = useQueryClient();
  const { data: me } = useMe();
  const mayTakeDown = hasAdminPerm(me, 'vendors.takedown');
  const [tab, setTab] = useState<OfferTab>('live');
  const [input, setInput] = useState('');
  const [q, setQ] = useState('');
  const [takedownTarget, setTakedownTarget] = useState<AdminOffer | null>(null);
  const [reason, setReason] = useState('');

  useEffect(() => {
    const t = setTimeout(() => setQ(input.trim()), 300);
    return () => clearTimeout(t);
  }, [input]);

  const params = new URLSearchParams();
  if (tab !== 'all') params.set('status', tab);
  if (q) params.set('q', q);

  const { data, isLoading, isError } = useQuery<AdminOffersList>({
    queryKey: ['admin-offers', tab, q],
    queryFn: () => api.get<AdminOffersList>(`/admin/offers?${params}`),
  });

  const takedown = useMutation({
    mutationFn: ({ id, reason }: { id: string; reason: string }) =>
      api.post(`/admin/offers/${id}/takedown`, { reason }),
    onSuccess: () => {
      setTakedownTarget(null);
      setReason('');
      qc.invalidateQueries({ queryKey: ['admin-offers'] });
    },
  });

  const counts = data?.counts ?? {};
  const total = (counts.live ?? 0) + (counts.ending ?? 0) + (counts.scheduled ?? 0) + (counts.draft ?? 0) + (counts.ended ?? 0);
  const tabs: { id: OfferTab; label: string; count: number }[] = [
    { id: 'live', label: 'Live', count: counts.live ?? 0 },
    { id: 'ending', label: 'Ending', count: counts.ending ?? 0 },
    { id: 'scheduled', label: 'Scheduled', count: counts.scheduled ?? 0 },
    { id: 'draft', label: 'Draft', count: counts.draft ?? 0 },
    { id: 'ended', label: 'Ended', count: counts.ended ?? 0 },
    { id: 'all', label: 'All', count: total },
  ];
  const items = data?.items ?? [];

  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-end justify-between gap-4">
        <div>
          <p className="text-[11px] font-extrabold uppercase tracking-wider text-muted">Vendors &amp; hosts</p>
          <h1 className="text-[22px] font-extrabold tracking-tight">Live offers monitor</h1>
          <p className="text-[13px] text-muted mt-0.5">
            Review active vendor deals, watch claim velocity, and take down policy-violating offers.{' '}
            <Link href="/offers/numbers" className="font-bold text-accent hover:underline">Deal numbers by vendor</Link>
          </p>
        </div>

        <div className="relative w-full sm:w-72">
          <Search size={15} className="absolute left-3 top-1/2 -translate-y-1/2 text-muted" />
          <input
            className="input pl-9 w-full"
            placeholder="Search offer or vendor…"
            value={input}
            onChange={(e) => setInput(e.target.value)}
          />
        </div>
      </div>

      <div className="flex flex-wrap gap-2">
        {tabs.map((t) => {
          const active = tab === t.id;
          return (
            <button
              key={t.id}
              type="button"
              onClick={() => setTab(t.id)}
              className={`rounded-full px-3.5 py-1.5 text-[12px] font-bold border transition ${
                active
                  ? 'bg-ink text-surface border-ink'
                  : 'bg-surface text-ink border-line hover:bg-surface-2'
              }`}
            >
              {t.label} <span className="opacity-70 ml-1">{t.count}</span>
            </button>
          );
        })}
      </div>

      {isError && <InlineErrorBanner message="Could not load offers." />}

      {isLoading ? (
        <div className="panel p-8 text-center text-[13px] text-muted font-semibold">Loading offers…</div>
      ) : items.length === 0 ? (
        <div className="panel p-8 text-center">
          <Tag size={24} className="mx-auto text-muted mb-2" />
          <p className="font-bold text-[14px]">No offers in this view</p>
          <p className="text-[12.5px] text-muted mt-1">Try switching status tabs or clearing the search filter.</p>
        </div>
      ) : (
        <div className="panel overflow-hidden">
          <StackTable className="overflow-x-auto">
            <table className="w-full text-left text-[12.5px]">
              <thead className="border-b border-line bg-surface-2 text-[11px] font-extrabold uppercase tracking-wider text-muted">
                <tr>
                  <th className="px-4 py-3">Offer</th>
                  <th className="px-4 py-3">Vendor</th>
                  <th className="px-4 py-3">Status</th>
                  <th className="px-4 py-3">Schedule</th>
                  <th className="px-4 py-3 text-right">Views</th>
                  <th className="px-4 py-3 text-right">Claimed / Limit</th>
                  <th className="px-4 py-3 text-right">Redeemed</th>
                  <th className="px-4 py-3 text-right">Action</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-line">
                {items.map((o) => {
                  const badge = STATUS_BADGE[o.status] ?? STATUS_BADGE.draft;
                  const canTakedown = mayTakeDown && (o.status === 'live' || o.status === 'ending' || o.status === 'scheduled');
                  return (
                    <tr key={o.id} className="hover:bg-surface-2/60">
                      <td className="px-4 py-3">
                        <div className="font-bold text-ink">{o.title}</div>
                        <div className="text-[11.5px] text-muted">
                          {o.type} · {o.value}
                        </div>
                      </td>
                      <td className="px-4 py-3">
                        <Link href={`/vendors?id=${o.vendorId}`} className="font-bold text-accent hover:underline">
                          {o.vendorName}
                        </Link>
                        <div className="text-[11.5px] text-muted">
                          {[o.vendorCategory, o.vendorRegion].filter(Boolean).join(' · ')}
                        </div>
                      </td>
                      <td className="px-4 py-3">
                        <span
                          className="inline-flex items-center rounded-full px-2.5 py-0.5 text-[11px] font-extrabold"
                          style={{ background: badge.bg, color: badge.color }}
                        >
                          {badge.label}
                        </span>
                      </td>
                      <td className="px-4 py-3 text-muted font-medium">
                        {o.start || '—'} → {o.end || '—'}
                      </td>
                      <td className="px-4 py-3 text-right font-semibold tabular-nums">
                        <span className="inline-flex items-center gap-1">
                          <Eye size={12} className="text-muted" /> {o.views.toLocaleString()}
                        </span>
                      </td>
                      <td className="px-4 py-3 text-right font-semibold tabular-nums">
                        {o.claimed.toLocaleString()} / {o.limit > 0 ? o.limit.toLocaleString() : '∞'}
                      </td>
                      <td className="px-4 py-3 text-right font-semibold tabular-nums">
                        <span className="inline-flex items-center gap-1">
                          <TicketCheck size={12} className="text-muted" /> {o.redeemed.toLocaleString()}
                        </span>
                      </td>
                      <td className="px-4 py-3 text-right">
                        {canTakedown ? (
                          <button
                            type="button"
                            className="btn py-1 px-2.5 text-[11.5px] inline-flex items-center gap-1"
                            style={{ color: '#e11d48' }}
                            onClick={() => {
                              setTakedownTarget(o);
                              setReason('');
                            }}
                          >
                            <Ban size={12} /> Take down
                          </button>
                        ) : (
                          <span className="text-[11.5px] text-muted">—</span>
                        )}
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </StackTable>
        </div>
      )}

      {takedownTarget && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4">
          <div className="panel w-full max-w-md p-5 space-y-4">
            <div>
              <h2 className="text-[16px] font-extrabold">Take down offer?</h2>
              <p className="text-[12.5px] text-muted mt-1">
                Ending <span className="font-bold text-ink">{takedownTarget.title}</span> by{' '}
                <span className="font-bold text-ink">{takedownTarget.vendorName}</span> immediately removes it from
                travellers.
              </p>
            </div>
            <div>
              <label className="block text-[11.5px] font-bold text-muted mb-1">Reason (recorded in the audit log and emailed to the business)</label>
              <textarea
                className="input w-full min-h-[80px]"
                placeholder="e.g. Misleading discount terms, expired inventory…"
                value={reason}
                onChange={(e) => setReason(e.target.value)}
              />
            </div>
            <div className="flex justify-end gap-2">
              <button type="button" className="btn px-3.5 py-1.5 text-[12.5px]" onClick={() => setTakedownTarget(null)}>
                Cancel
              </button>
              <button
                type="button"
                className="btn-primary px-3.5 py-1.5 text-[12.5px]"
                style={{ background: '#e11d48' }}
                disabled={takedown.isPending}
                onClick={() => takedown.mutate({ id: takedownTarget.id, reason })}
              >
                {takedown.isPending ? 'Ending…' : 'Confirm takedown'}
              </button>
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
