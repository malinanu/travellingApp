'use client';

// Admin Experiences: every vendor's bookable services (experiences, events,
// tables, rooms, rentals) with booking counts, a detail drawer, and a
// takedown that pulls a listing from travellers at once.

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Ban, RotateCcw, Search, Ticket, X } from 'lucide-react';
import Link from 'next/link';
import { useEffect, useState } from 'react';

import {
  Money,
  StatusPill,
  VENDOR_CATEGORIES,
  type AdminServiceDetail,
  type AdminServiceRow,
  type AdminServicesPage,
  type AdminServiceStatus,
  type BookingServiceType,
  StackTable, errorMessage,
} from '@spotto/shared';
import Shell, { hasAdminPerm, useMe } from '../../components/shell';
import { InlineErrorBanner } from '../../components/route-status';
import { api } from '../../lib/api';

type Tab = AdminServiceStatus | 'current' | 'all';

const STATUS_BADGE: Record<AdminServiceStatus, { label: string; bg: string; color: string }> = {
  live: { label: 'Live', bg: '#05966918', color: '#059669' },
  paused: { label: 'Paused by vendor', bg: '#64748b18', color: '#64748b' },
  taken_down: { label: 'Taken down', bg: '#e11d4818', color: '#e11d48' },
  archived: { label: 'Deleted by vendor', bg: '#64748b18', color: '#64748b' },
};

const TYPES: { id: BookingServiceType | ''; label: string }[] = [
  { id: '', label: 'All types' },
  { id: 'experience', label: 'Experiences' },
  { id: 'event', label: 'Events' },
  { id: 'session', label: 'Sessions' },
  { id: 'table', label: 'Tables' },
  { id: 'stay', label: 'Stays' },
  { id: 'rental', label: 'Rentals' },
];

const PAGE_SIZE = 50;
// Compact field style for the filter row, so the filters sit on one line.
const FILTER = 'input h-9 py-1.5 text-[13px]';

function when(iso?: string) {
  return iso ? new Date(iso).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' }) : '—';
}

/** LKR text box to minor units ('' stays unset). */
function toMinor(v: string): string {
  const n = Number(v);
  return v.trim() !== '' && Number.isFinite(n) && n >= 0 ? String(Math.round(n * 100)) : '';
}

export default function ExperiencesPage() {
  return (
    <Shell>
      <Experiences />
    </Shell>
  );
}

function Experiences() {
  const { data: me } = useMe();
  const [tab, setTab] = useState<Tab>('current');
  const [input, setInput] = useState('');
  const [q, setQ] = useState('');
  const [type, setType] = useState<BookingServiceType | ''>('');
  const [category, setCategory] = useState('');
  const [area, setArea] = useState('');
  const [minPrice, setMinPrice] = useState('');
  const [maxPrice, setMaxPrice] = useState('');
  const [hasBookings, setHasBookings] = useState<'' | 'true' | 'false'>('');
  const [vendor, setVendor] = useState<{ id: string; name: string } | null>(null);
  const [page, setPage] = useState(0);
  const [openId, setOpenId] = useState<string | null>(null);

  useEffect(() => {
    const t = setTimeout(() => setQ(input.trim()), 300);
    return () => clearTimeout(t);
  }, [input]);
  useEffect(() => setPage(0), [tab, q, type, category, area, minPrice, maxPrice, hasBookings, vendor]);

  const params = new URLSearchParams();
  if (tab !== 'current') params.set('status', tab);
  if (q) params.set('q', q);
  if (type) params.set('type', type);
  if (category) params.set('category', category);
  if (area.trim()) params.set('area', area.trim());
  if (toMinor(minPrice)) params.set('minPriceMinor', toMinor(minPrice));
  if (toMinor(maxPrice)) params.set('maxPriceMinor', toMinor(maxPrice));
  if (hasBookings) params.set('hasBookings', hasBookings);
  if (vendor) params.set('vendorId', vendor.id);
  params.set('limit', String(PAGE_SIZE));
  params.set('offset', String(page * PAGE_SIZE));

  const { data, isLoading, isError } = useQuery<AdminServicesPage>({
    queryKey: ['admin-services', params.toString()],
    queryFn: () => api.get<AdminServicesPage>(`/admin/services?${params}`),
  });

  const counts = data?.counts ?? {};
  const tabs: { id: Tab; label: string; count?: number }[] = [
    { id: 'current', label: 'Current', count: (counts.live ?? 0) + (counts.paused ?? 0) + (counts.taken_down ?? 0) },
    { id: 'live', label: 'Live', count: counts.live ?? 0 },
    { id: 'paused', label: 'Paused', count: counts.paused ?? 0 },
    { id: 'taken_down', label: 'Taken down', count: counts.taken_down ?? 0 },
    { id: 'archived', label: 'Deleted', count: counts.archived ?? 0 },
    { id: 'all', label: 'All' },
  ];
  const items = data?.items ?? [];
  const total = data?.total ?? 0;

  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-end justify-between gap-4">
        <div>
          <p className="text-[11px] font-extrabold uppercase tracking-wider text-muted">Vendors &amp; hosts</p>
          <h1 className="text-[22px] font-extrabold tracking-tight">Experiences</h1>
          <p className="text-[13px] text-muted mt-0.5">
            Everything travellers can book, across every vendor. Take down a misleading or unsafe listing in one step.
          </p>
        </div>
        <div className="relative w-full sm:w-72">
          <Search size={15} className="absolute left-3 top-1/2 -translate-y-1/2 text-muted" />
          <input className="input pl-9 w-full" placeholder="Search listing or vendor…" value={input} onChange={(e) => setInput(e.target.value)} />
        </div>
      </div>

      <div className="flex flex-wrap gap-2">
        {tabs.map((t) => (
          <button
            key={t.id}
            type="button"
            onClick={() => setTab(t.id)}
            className={`rounded-full px-3.5 py-1.5 text-[12px] font-bold border transition ${
              tab === t.id ? 'bg-ink text-surface border-ink' : 'bg-surface text-ink border-line hover:bg-surface-2'
            }`}
          >
            {t.label} {t.count !== undefined && <span className="opacity-70 ml-1">{t.count}</span>}
          </button>
        ))}
      </div>

      <div className="flex flex-wrap items-center gap-2">
        <select className={`${FILTER} w-auto`} value={type} onChange={(e) => setType(e.target.value as BookingServiceType | '')} aria-label="Type">
          {TYPES.map((t) => <option key={t.id} value={t.id}>{t.label}</option>)}
        </select>
        <select className={`${FILTER} w-auto max-w-[14rem]`} value={category} onChange={(e) => setCategory(e.target.value)} aria-label="Category">
          <option value="">All categories</option>
          {VENDOR_CATEGORIES.filter((c) => c.bookingType).map((c) => <option key={c.id} value={c.id}>{c.label}</option>)}
        </select>
        <input className={`${FILTER} w-40`} placeholder="Town or region" value={area} onChange={(e) => setArea(e.target.value)} aria-label="Area" />
        <div className="flex items-center gap-1" role="group" aria-label="Price range (LKR)">
          <input className={`${FILTER} w-[6.5rem]`} inputMode="decimal" placeholder="Min LKR" value={minPrice} onChange={(e) => setMinPrice(e.target.value)} aria-label="Minimum price (LKR)" />
          <span className="text-muted text-[12px] font-bold" aria-hidden="true">to</span>
          <input className={`${FILTER} w-[6.5rem]`} inputMode="decimal" placeholder="Max LKR" value={maxPrice} onChange={(e) => setMaxPrice(e.target.value)} aria-label="Maximum price (LKR)" />
        </div>
        <select className={`${FILTER} w-auto`} value={hasBookings} onChange={(e) => setHasBookings(e.target.value as '' | 'true' | 'false')} aria-label="Bookings">
          <option value="">Booked or not</option>
          <option value="true">Has bookings</option>
          <option value="false">Never booked</option>
        </select>
        {vendor && (
          <span className="inline-flex items-center gap-1 rounded-full border border-line bg-surface-2 px-2.5 py-1 text-[12.5px] font-bold">
            Vendor: {vendor.name}
            <button type="button" aria-label="Clear vendor filter" onClick={() => setVendor(null)}><X size={12} /></button>
          </span>
        )}
      </div>

      {isError && <InlineErrorBanner message="Could not load experiences." />}

      {isLoading ? (
        <div className="panel p-8 text-center text-[13px] text-muted font-semibold">Loading experiences…</div>
      ) : items.length === 0 ? (
        <div className="panel p-8 text-center">
          <Ticket size={24} className="mx-auto text-muted mb-2" />
          <p className="font-bold text-[14px]">No listings match</p>
          <p className="text-[12.5px] text-muted mt-1">Try another tab or clear a filter.</p>
        </div>
      ) : (
        <div className="panel overflow-hidden">
          <StackTable className="overflow-x-auto">
            <table className="w-full text-left text-[12.5px]">
              <thead className="border-b border-line bg-surface-2 text-[11px] font-extrabold uppercase tracking-wider text-muted">
                <tr>
                  <th className="px-4 py-3">Listing</th>
                  <th className="px-4 py-3">Vendor</th>
                  <th className="px-4 py-3">Status</th>
                  <th className="px-4 py-3 text-right">Price</th>
                  <th className="px-4 py-3">Next date</th>
                  <th className="px-4 py-3 text-right">Upcoming / all bookings</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-line">
                {items.map((r) => <Row key={r.service.id} r={r} onOpen={() => setOpenId(r.service.id)} onVendor={() => setVendor({ id: r.service.vendorId, name: r.vendorName })} />)}
              </tbody>
            </table>
          </StackTable>
          {total > PAGE_SIZE && (
            <div className="flex items-center justify-between border-t border-line px-4 py-2.5 text-[12px] text-muted">
              <span>{page * PAGE_SIZE + 1}–{Math.min(total, (page + 1) * PAGE_SIZE)} of {total}</span>
              <span className="flex gap-2">
                <button type="button" className="btn px-2.5 py-1" disabled={page === 0} onClick={() => setPage(page - 1)}>Previous</button>
                <button type="button" className="btn px-2.5 py-1" disabled={(page + 1) * PAGE_SIZE >= total} onClick={() => setPage(page + 1)}>Next</button>
              </span>
            </div>
          )}
        </div>
      )}

      {openId && (
        <Drawer
          id={openId}
          onClose={() => setOpenId(null)}
          mayTakeDown={hasAdminPerm(me, 'services.takedown')}
          mayCancelBookings={hasAdminPerm(me, 'bookings.manage')}
        />
      )}
    </div>
  );
}

function Row({ r, onOpen, onVendor }: { r: AdminServiceRow; onOpen: () => void; onVendor: () => void }) {
  const badge = STATUS_BADGE[r.status] ?? STATUS_BADGE.paused;
  const s = r.service;
  return (
    <tr className="hover:bg-surface-2/60 cursor-pointer" onClick={onOpen}>
      <td className="px-4 py-3">
        <div className="font-bold text-ink">{s.name}</div>
        <div className="text-[11.5px] text-muted capitalize">{s.type}{s.scheduling === 'occurrences' ? ' · dated runs' : ''}</div>
      </td>
      <td className="px-4 py-3">
        <button
          type="button"
          className="font-bold text-accent hover:underline text-left"
          title="Show only this vendor's listings"
          onClick={(e) => {
            e.stopPropagation();
            onVendor();
          }}
        >
          {r.vendorName}
        </button>
        <div className="text-[11.5px] text-muted">{[r.vendorCategory, r.vendorTown].filter(Boolean).join(' · ')}</div>
      </td>
      <td className="px-4 py-3">
        <span className="inline-flex items-center rounded-full px-2.5 py-0.5 text-[11px] font-extrabold" style={{ background: badge.bg, color: badge.color }}>
          {badge.label}
        </span>
      </td>
      <td className="px-4 py-3 text-right font-semibold">
        {s.pricingMode === 'free' || !s.priceMinor ? 'Free' : <Money minor={s.priceMinor} currency={s.currency} />}
      </td>
      <td className="px-4 py-3 text-muted font-medium">{s.scheduling === 'occurrences' ? when(r.nextOccurrenceAt) : 'Weekly'}</td>
      <td className="px-4 py-3 text-right font-semibold tabular-nums">{r.upcomingBookings} / {r.bookingsTotal}</td>
    </tr>
  );
}

function Drawer({ id, onClose, mayTakeDown, mayCancelBookings }: { id: string; onClose: () => void; mayTakeDown: boolean; mayCancelBookings: boolean }) {
  const qc = useQueryClient();
  const [confirming, setConfirming] = useState(false);
  const [reason, setReason] = useState('');
  const [cancelBookings, setCancelBookings] = useState(false);
  const [result, setResult] = useState('');

  const { data, isLoading, isError } = useQuery<AdminServiceDetail>({
    queryKey: ['admin-service', id],
    queryFn: () => api.get<AdminServiceDetail>(`/admin/services/${id}`),
  });

  const refresh = () => {
    qc.invalidateQueries({ queryKey: ['admin-services'] });
    qc.invalidateQueries({ queryKey: ['admin-service', id] });
  };
  const takedown = useMutation({
    mutationFn: () =>
      api.post<{ occurrencesCancelled: number; bookingsCancelled: number; bookingsFailed: number; bookingsKept: number }>(
        `/admin/services/${id}/takedown`,
        { reason, cancelBookings },
      ),
    onSuccess: (r) => {
      setConfirming(false);
      setReason('');
      const parts = ['Taken down. The business has been emailed.'];
      if (r.occurrencesCancelled) parts.push(`${r.occurrencesCancelled} unbooked date(s) cancelled.`);
      if (r.bookingsCancelled) parts.push(`${r.bookingsCancelled} booking(s) cancelled and refunded in full.`);
      if (r.bookingsFailed) parts.push(`${r.bookingsFailed} booking(s) could not be cancelled: check Bookings.`);
      if (r.bookingsKept) parts.push(`${r.bookingsKept} upcoming booking(s) still stand.`);
      setResult(parts.join(' '));
      refresh();
    },
  });
  const reinstate = useMutation({
    mutationFn: () => api.post<{ active: boolean }>(`/admin/services/${id}/reinstate`, {}),
    onSuccess: (r) => {
      setResult(r.active ? 'Reinstated and bookable again. The business has been emailed.' : 'Reinstated, but the business had it switched off. They have been emailed.');
      refresh();
    },
  });

  const s = data?.service;
  const counts = data?.bookingCounts ?? {};
  const upcomingDates = (data?.occurrences ?? []).filter((o) => o.status === 'scheduled');

  return (
    <div className="fixed inset-0 z-40 flex justify-end bg-black/40" onClick={onClose}>
      <aside className="h-full w-full max-w-xl overflow-y-auto bg-surface p-5 space-y-5 shadow-xl" onClick={(e) => e.stopPropagation()}>
        <div className="flex items-start justify-between gap-3">
          <div>
            <p className="text-[11px] font-extrabold uppercase tracking-wider text-muted">{s?.type ?? 'Listing'}</p>
            <h2 className="text-[18px] font-extrabold">{s?.name ?? '…'}</h2>
            {data && (
              <p className="text-[12.5px] text-muted">
                by{' '}
                <Link href={`/vendors?id=${data.vendor.id}`} className="font-bold text-accent hover:underline">{data.vendor.name}</Link>
                {data.vendor.town ? ` · ${data.vendor.town}` : ''}
              </p>
            )}
          </div>
          <button type="button" className="btn p-1.5" aria-label="Close" onClick={onClose}><X size={16} /></button>
        </div>

        {isError && <InlineErrorBanner message="Could not load this listing." />}
        {isLoading && <p className="text-[13px] text-muted">Loading…</p>}
        {result && <div className="panel p-3 text-[12.5px] font-semibold">{result}</div>}

        {data && s && (
          <>
            {data.status === 'taken_down' && (
              <div className="rounded-lg border p-3 text-[12.5px]" style={{ borderColor: '#e11d4855', background: '#e11d480d' }}>
                <p className="font-bold" style={{ color: '#e11d48' }}>Taken down {when(s.takenDownAt)}{data.takenDownBy ? ` by ${data.takenDownBy}` : ''}</p>
                {s.takedownReason && <p className="mt-1">{s.takedownReason}</p>}
              </div>
            )}

            {data.photos.length > 0 && (
              <div className="grid grid-cols-4 gap-2">
                {data.photos.map((p) => (
                  // eslint-disable-next-line @next/next/no-img-element
                  <img key={p.id} src={p.thumbUrl || p.url} alt="" className="aspect-square w-full rounded-md object-cover" />
                ))}
              </div>
            )}

            {s.description && <p className="text-[13px] whitespace-pre-line">{s.description}</p>}

            <dl className="grid grid-cols-2 gap-x-4 gap-y-2 text-[12.5px]">
              <dt className="text-muted">Price</dt>
              <dd className="font-semibold">
                {s.pricingMode === 'free' || !s.priceMinor ? 'Free' : <><Money minor={s.priceMinor} currency={s.currency} /> {s.pricingMode?.replace('_', ' ')}</>}
                {s.priceLabel ? ` · ${s.priceLabel}` : ''}
              </dd>
              <dt className="text-muted">Cancellation</dt>
              <dd className="font-semibold">
                Full refund up to {s.freeCancelHours ?? 0}h before; {s.lateCancelRefundPct ?? 0}% after
              </dd>
              <dt className="text-muted">Capacity</dt>
              <dd className="font-semibold">{s.capacity} {s.capacityUnit === 'guests' ? 'guests' : 'bookings'}</dd>
              {s.meetingPoint?.note && (<><dt className="text-muted">Meeting point</dt><dd className="font-semibold">{s.meetingPoint.note}</dd></>)}
              <dt className="text-muted">Bookings</dt>
              <dd className="font-semibold">
                {data.upcomingBookings} upcoming · {counts.confirmed ?? 0} confirmed · {counts.completed ?? 0} checked in · {counts.cancelled ?? 0} cancelled
              </dd>
            </dl>

            {s.scheduling === 'occurrences' && (
              <section>
                <h3 className="text-[12px] font-extrabold uppercase tracking-wider text-muted mb-1.5">Upcoming dates</h3>
                {upcomingDates.length === 0 ? (
                  <p className="text-[12.5px] text-muted">No upcoming dates.</p>
                ) : (
                  <ul className="divide-y divide-line text-[12.5px]">
                    {upcomingDates.map((o) => (
                      <li key={o.id} className="flex justify-between py-1.5">
                        <span>{when(o.startAt)}</span>
                        <span className="text-muted">{o.remaining ?? '—'} left</span>
                      </li>
                    ))}
                  </ul>
                )}
              </section>
            )}

            <section>
              <h3 className="text-[12px] font-extrabold uppercase tracking-wider text-muted mb-1.5">Recent bookings</h3>
              {data.recentBookings.length === 0 ? (
                <p className="text-[12.5px] text-muted">No bookings yet.</p>
              ) : (
                <ul className="divide-y divide-line text-[12.5px]">
                  {data.recentBookings.map((b) => (
                    <li key={b.id} className="flex items-center justify-between gap-2 py-1.5">
                      <span>
                        <span className="font-bold">{b.code}</span> · {when(b.startAt)} · {b.partySize} guest{b.partySize === 1 ? '' : 's'}
                      </span>
                      <StatusPill status={b.status} />
                    </li>
                  ))}
                </ul>
              )}
            </section>

            <section>
              <h3 className="text-[12px] font-extrabold uppercase tracking-wider text-muted mb-1.5">Open reports on this vendor</h3>
              {data.reports.length === 0 ? (
                <p className="text-[12.5px] text-muted">None.</p>
              ) : (
                <ul className="divide-y divide-line text-[12.5px]">
                  {data.reports.map((r) => (
                    <li key={r.id} className="py-1.5">
                      <span className="font-bold capitalize">{r.reason.replace('_', ' ')}</span> · {when(r.createdAt)}
                      {r.details && <p className="text-muted">{r.details}</p>}
                    </li>
                  ))}
                </ul>
              )}
            </section>

            {mayTakeDown && data.status !== 'archived' && (
              <div className="border-t border-line pt-4">
                {data.status === 'taken_down' ? (
                  <button type="button" className="btn inline-flex items-center gap-1.5 px-3.5 py-1.5 text-[12.5px]" disabled={reinstate.isPending} onClick={() => reinstate.mutate()}>
                    <RotateCcw size={13} /> {reinstate.isPending ? 'Reinstating…' : 'Reinstate'}
                  </button>
                ) : confirming ? (
                  <div className="space-y-3">
                    <p className="text-[12.5px] text-muted">
                      Travellers stop seeing and booking it at once. Unbooked future dates are cancelled.
                      {data.upcomingBookings > 0 && !cancelBookings && ` The ${data.upcomingBookings} upcoming booking(s) still stand; the business honours them or cancels them, which refunds in full.`}
                    </p>
                    <label className="block text-[11.5px] font-bold text-muted">
                      Reason (recorded in the audit log and emailed to the business)
                      <textarea className="input mt-1 w-full min-h-[80px]" placeholder="e.g. Photos don't match the tour, safety complaint…" value={reason} onChange={(e) => setReason(e.target.value)} />
                    </label>
                    {mayCancelBookings && data.upcomingBookings > 0 && (
                      <label className="flex items-start gap-2 text-[12.5px]">
                        <input type="checkbox" className="mt-0.5" checked={cancelBookings} onChange={(e) => setCancelBookings(e.target.checked)} />
                        <span>Also cancel the {data.upcomingBookings} upcoming booking(s) and refund every guest in full</span>
                      </label>
                    )}
                    {takedown.isError && <InlineErrorBanner message={errorMessage(takedown.error, 'Takedown failed.')} />}
                    <div className="flex justify-end gap-2">
                      <button type="button" className="btn px-3.5 py-1.5 text-[12.5px]" onClick={() => setConfirming(false)}>Cancel</button>
                      <button
                        type="button"
                        className="btn-primary px-3.5 py-1.5 text-[12.5px]"
                        style={{ background: '#e11d48' }}
                        disabled={takedown.isPending || reason.trim() === ''}
                        onClick={() => takedown.mutate()}
                      >
                        {takedown.isPending ? 'Taking down…' : 'Confirm takedown'}
                      </button>
                    </div>
                  </div>
                ) : (
                  <button type="button" className="btn inline-flex items-center gap-1.5 px-3.5 py-1.5 text-[12.5px]" style={{ color: '#e11d48' }} onClick={() => { setConfirming(true); setResult(''); }}>
                    <Ban size={13} /> Take down
                  </button>
                )}
              </div>
            )}
          </>
        )}
      </aside>
    </div>
  );
}
