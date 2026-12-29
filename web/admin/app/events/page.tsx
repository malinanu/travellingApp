'use client';

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useConfirm, StackTable, errorMessage, UserError } from '@spotto/shared';
import { Calendar, CheckCircle2, Copy, Pencil, Plus, Search, Star, Trash2, X, XCircle } from 'lucide-react';
import { useState } from 'react';

import { InlineErrorBanner } from '../../components/route-status';
import Shell, { hasAdminPerm, useMe } from '../../components/shell';
import { api } from '../../lib/api';

interface AdminEvent {
  id: string;
  vendorId?: string;
  placeId?: string;
  title: string;
  description: string;
  category: string;
  startsAt: string;
  endsAt?: string;
  priceMinor: number;
  currency: string;
  status: 'draft' | 'published' | 'cancelled';
  isCommunity: boolean;
  regionId?: string;
  venueName?: string;
  recurrenceRule?: string;
  coverUrl?: string;
  ticketUrl?: string;
  tags?: string[];
  featured?: boolean;
  lat?: number;
  lng?: number;
}

/** Event times are entered and shown in Sri Lanka time (UTC+05:30, no DST). */
const COLOMBO_OFFSET_MS = 5.5 * 60 * 60 * 1000;

/** ISO instant to a datetime-local value in Colombo time. */
function toColomboInput(iso?: string): string {
  if (!iso) return '';
  const t = new Date(iso).getTime();
  if (Number.isNaN(t)) return '';
  return new Date(t + COLOMBO_OFFSET_MS).toISOString().slice(0, 16);
}

/** datetime-local value (Colombo time) to RFC3339 with the +05:30 offset. */
function fromColomboInput(v: string): string {
  return v ? `${v}:00+05:30` : '';
}

function formatColombo(iso: string): string {
  return new Date(iso).toLocaleString('en-GB', {
    timeZone: 'Asia/Colombo', weekday: 'short', day: 'numeric', month: 'short', hour: 'numeric', minute: '2-digit',
  });
}

interface EventForm {
  title: string;
  description: string;
  category: string;
  regionId: string;
  venueName: string;
  placeId: string;
  startsAt: string;
  endsAt: string;
  price: string;
  currency: string;
  coverUrl: string;
  ticketUrl: string;
  tags: string;
  featured: boolean;
  lat: string;
  lng: string;
  recurrenceRule: string;
}

const emptyForm: EventForm = {
  title: '', description: '', category: 'community', regionId: 'colombo', venueName: '', placeId: '',
  startsAt: '', endsAt: '', price: '', currency: 'LKR', coverUrl: '', ticketUrl: '', tags: '', featured: false,
  lat: '', lng: '', recurrenceRule: '',
};

function formFromEvent(ev: AdminEvent): EventForm {
  return {
    title: ev.title,
    description: ev.description ?? '',
    category: ev.category ?? '',
    regionId: ev.regionId ?? '',
    venueName: ev.venueName ?? '',
    placeId: ev.placeId ?? '',
    startsAt: toColomboInput(ev.startsAt),
    endsAt: toColomboInput(ev.endsAt),
    price: ev.priceMinor ? String(ev.priceMinor / 100) : '',
    currency: ev.currency || 'LKR',
    coverUrl: ev.coverUrl ?? '',
    ticketUrl: ev.ticketUrl ?? '',
    tags: (ev.tags ?? []).join(', '),
    featured: !!ev.featured,
    lat: ev.lat ? String(ev.lat) : '',
    lng: ev.lng ? String(ev.lng) : '',
    recurrenceRule: ev.recurrenceRule ?? '',
  };
}

/** The request body for create and edit; edit replaces every field. */
function bodyFromForm(f: EventForm) {
  if (!f.title.trim() || !f.startsAt) throw new UserError('Title and start time are required');
  const price = f.price.trim() ? Math.round(Number(f.price) * 100) : 0;
  if (!Number.isFinite(price) || price < 0) throw new UserError('Price must be a positive number');
  return {
    title: f.title.trim(),
    description: f.description.trim(),
    category: f.category.trim(),
    regionId: f.regionId.trim(),
    venueName: f.venueName.trim(),
    placeId: f.placeId.trim(),
    startsAt: fromColomboInput(f.startsAt),
    endsAt: fromColomboInput(f.endsAt),
    priceMinor: price,
    currency: f.currency.trim() || 'LKR',
    coverUrl: f.coverUrl.trim(),
    ticketUrl: f.ticketUrl.trim(),
    tags: f.tags.split(',').map((t) => t.trim()).filter(Boolean),
    featured: f.featured,
    lat: Number(f.lat) || 0,
    lng: Number(f.lng) || 0,
    recurrenceRule: f.recurrenceRule.trim(),
  };
}

export default function AdminEventsPage() {
  return (
    <Shell>
      <AdminEvents />
    </Shell>
  );
}

function AdminEvents() {
  const qc = useQueryClient();
  const { data: me } = useMe();
  const canPublish = hasAdminPerm(me, 'content.publish');
  const [statusFilter, setStatusFilter] = useState('');
  const [q, setQ] = useState('');
  const [confirm, confirmDialog] = useConfirm();
  const [modalOpen, setModalOpen] = useState(false);
  // null: new event (or a duplicate); otherwise the event being edited.
  const [editing, setEditing] = useState<AdminEvent | null>(null);
  const [form, setForm] = useState<EventForm>(emptyForm);
  const [err, setErr] = useState('');
  const set = <K extends keyof EventForm>(k: K, v: EventForm[K]) => setForm((f) => ({ ...f, [k]: v }));

  const openNew = () => { setEditing(null); setForm(emptyForm); setErr(''); setModalOpen(true); };
  const openEdit = (ev: AdminEvent) => { setEditing(ev); setForm(formFromEvent(ev)); setErr(''); setModalOpen(true); };
  // A duplicate is a new event with the same details and blank times, for recurring events.
  const openDuplicate = (ev: AdminEvent) => { setEditing(null); setForm({ ...formFromEvent(ev), startsAt: '', endsAt: '' }); setErr(''); setModalOpen(true); };

  const { data: events = [], isLoading, isError, refetch } = useQuery({
    queryKey: ['admin-events', statusFilter, q],
    queryFn: () => {
      const params = new URLSearchParams();
      if (statusFilter) params.set('status', statusFilter);
      if (q.trim()) params.set('q', q.trim());
      return api.get<AdminEvent[]>(`/admin/events?${params.toString()}`);
    },
  });

  const statusMut = useMutation({
    mutationFn: ({ id, status }: { id: string; status: 'published' | 'draft' | 'cancelled' }) =>
      api.post(`/admin/events/${id}/status`, { status }),
    onSuccess: () => qc.invalidateQueries({ queryKey: ['admin-events'] }),
  });

  const saveMut = useMutation({
    mutationFn: async () => {
      const body = bodyFromForm(form);
      if (editing) return api.put(`/admin/events/${editing.id}`, body);
      return api.post('/admin/events', { ...body, status: 'published' });
    },
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['admin-events'] });
      setModalOpen(false);
      setEditing(null);
      setForm(emptyForm);
      setErr('');
    },
    onError: (e: unknown) => setErr(errorMessage(e, 'Couldn’t save the event. Please try again.')),
  });

  const deleteMut = useMutation({
    mutationFn: (id: string) => api.del(`/admin/events/${id}`),
    onSuccess: () => qc.invalidateQueries({ queryKey: ['admin-events'] }),
  });

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-2xl font-black tracking-tight">Events &amp; Community Gatherings</h1>
          <p className="text-sm text-muted">Moderate vendor events and publish city-wide community events.</p>
        </div>
        {canPublish && (
          <button
            onClick={openNew}
            className="inline-flex items-center gap-2 rounded-xl bg-accent px-4 py-2.5 text-sm font-bold text-white"
          >
            <Plus size={16} /> New Community Event
          </button>
        )}
      </div>

      <div className="flex flex-wrap items-center gap-3">
        <div className="relative flex-1 min-w-[220px]">
          <Search className="absolute left-3 top-2.5 text-muted" size={16} />
          <input
            value={q}
            onChange={(e) => setQ(e.target.value)}
            placeholder="Search events by title or venue..."
            className="w-full rounded-xl border border-line bg-surface pl-9 pr-3 py-2 text-sm"
          />
        </div>
        <select
          value={statusFilter}
          onChange={(e) => setStatusFilter(e.target.value)}
          className="rounded-xl border border-line bg-surface px-3 py-2 text-sm font-semibold"
        >
          <option value="">All statuses</option>
          <option value="published">Published</option>
          <option value="draft">Draft</option>
          <option value="cancelled">Cancelled</option>
        </select>
      </div>

      <StackTable className="overflow-x-auto rounded-2xl border border-line bg-surface">
        <table className="w-full text-left text-sm">
          <thead className="border-b border-line bg-black/[0.02] text-xs font-extrabold uppercase text-muted">
            <tr>
              <th className="px-4 py-3">Event</th>
              <th className="px-4 py-3">Type</th>
              <th className="px-4 py-3">Starts</th>
              <th className="px-4 py-3">Status</th>
              <th className="px-4 py-3 text-right">Actions</th>
            </tr>
          </thead>
          <tbody className="divide-y divide-line">
            {isLoading ? (
              <tr><td colSpan={5} className="px-4 py-8 text-center text-muted">Loading events...</td></tr>
            ) : isError ? (
              <tr><td colSpan={5} className="p-4"><InlineErrorBanner className="" message="Couldn't load events." onRetry={() => refetch()} /></td></tr>
            ) : events.length === 0 ? (
              <tr><td colSpan={5} className="px-4 py-8 text-center text-muted">No events found.</td></tr>
            ) : (
              events.map((ev) => (
                <tr key={ev.id} className="hover:bg-black/[0.015]">
                  <td className="px-4 py-3">
                    <div className="font-bold inline-flex items-center gap-1">
                      {ev.featured && <Star size={13} className="text-amber-500" aria-label="Featured" />}
                      {ev.title}
                    </div>
                    <div className="text-xs text-muted">{ev.venueName || ev.regionId || 'Sri Lanka'}</div>
                  </td>
                  <td className="px-4 py-3 text-xs font-semibold">
                    {ev.isCommunity ? 'Community' : 'Vendor'} · {ev.category}
                  </td>
                  <td className="px-4 py-3 text-xs text-muted">
                    <span className="inline-flex items-center gap-1">
                      <Calendar size={13} /> {formatColombo(ev.startsAt)}
                    </span>
                  </td>
                  <td className="px-4 py-3">
                    <span className="rounded-full bg-black/5 px-2.5 py-0.5 text-xs font-bold capitalize">{ev.status}</span>
                  </td>
                  <td className="px-4 py-3 text-right space-x-2">
                    {canPublish && (
                      <button
                        onClick={() => openEdit(ev)}
                        className="inline-flex items-center gap-1 rounded-lg border border-line px-2.5 py-1 text-xs font-bold hover:bg-black/5"
                      >
                        <Pencil size={13} /> Edit
                      </button>
                    )}
                    {canPublish && (
                      <button
                        onClick={() => openDuplicate(ev)}
                        title="Duplicate (for recurring events)"
                        aria-label="Duplicate event"
                        className="inline-flex items-center gap-1 rounded-lg border border-line px-2 py-1 text-xs font-bold hover:bg-black/5"
                      >
                        <Copy size={13} />
                      </button>
                    )}
                    {canPublish && ev.status !== 'published' && (
                      <button
                        onClick={() => statusMut.mutate({ id: ev.id, status: 'published' })}
                        className="inline-flex items-center gap-1 rounded-lg border border-emerald-200 px-2.5 py-1 text-xs font-bold text-emerald-700 hover:bg-emerald-50"
                      >
                        <CheckCircle2 size={13} /> Publish
                      </button>
                    )}
                    {canPublish && ev.status !== 'cancelled' && (
                      <button
                        onClick={() => statusMut.mutate({ id: ev.id, status: 'cancelled' })}
                        className="inline-flex items-center gap-1 rounded-lg border border-rose-200 px-2.5 py-1 text-xs font-bold text-rose-700 hover:bg-rose-50"
                      >
                        <XCircle size={13} /> Cancel
                      </button>
                    )}
                    {canPublish && ev.status === 'draft' && (
                      <button
                        onClick={async () => {
                          if (await confirm({ title: `Delete the draft "${ev.title}"?`, confirmLabel: 'Delete', tone: 'danger' })) deleteMut.mutate(ev.id);
                        }}
                        aria-label="Delete draft"
                        className="inline-flex items-center gap-1 rounded-lg border border-rose-200 px-2 py-1 text-xs font-bold text-rose-700 hover:bg-rose-50"
                      >
                        <Trash2 size={13} />
                      </button>
                    )}
                  </td>
                </tr>
              ))
            )}
          </tbody>
        </table>
      </StackTable>

      {modalOpen && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4">
          <div className="w-full max-w-lg max-h-[90vh] overflow-y-auto rounded-2xl bg-surface p-6 shadow-xl space-y-4">
            <div className="flex items-center justify-between">
              <h2 className="text-lg font-black">{editing ? 'Edit Event' : 'New Community Event'}</h2>
              <button onClick={() => setModalOpen(false)} className="rounded-lg p-1 hover:bg-black/5"><X size={18} /></button>
            </div>
            {editing && editing.status === 'published' && (
              <p className="rounded-xl bg-amber-50 p-3 text-xs font-semibold text-amber-800">
                Travellers who saved this event get a push if you change its time or venue.
              </p>
            )}
            {err && <div className="rounded-xl bg-rose-50 p-3 text-xs font-bold text-rose-700">{err}</div>}
            <div className="space-y-3">
              <input value={form.title} onChange={(e) => set('title', e.target.value)} placeholder="Event title" className="w-full rounded-xl border border-line px-3 py-2 text-sm" />
              <div className="grid grid-cols-2 gap-3">
                <input value={form.category} onChange={(e) => set('category', e.target.value)} placeholder="Category" className="w-full rounded-xl border border-line px-3 py-2 text-sm" />
                <input value={form.regionId} onChange={(e) => set('regionId', e.target.value)} placeholder="Region ID (e.g. galle)" className="w-full rounded-xl border border-line px-3 py-2 text-sm" />
              </div>
              <input value={form.venueName} onChange={(e) => set('venueName', e.target.value)} placeholder="Venue / Location name" className="w-full rounded-xl border border-line px-3 py-2 text-sm" />
              <div className="grid grid-cols-1 sm:grid-cols-3 gap-3">
                <input value={form.placeId} onChange={(e) => set('placeId', e.target.value)} placeholder="Place ID (optional)" className="w-full rounded-xl border border-line px-3 py-2 text-sm" />
                <input value={form.lat} onChange={(e) => set('lat', e.target.value)} inputMode="decimal" placeholder="Latitude" className="w-full rounded-xl border border-line px-3 py-2 text-sm" />
                <input value={form.lng} onChange={(e) => set('lng', e.target.value)} inputMode="decimal" placeholder="Longitude" className="w-full rounded-xl border border-line px-3 py-2 text-sm" />
              </div>
              <div className="grid grid-cols-2 gap-3">
                <label className="text-xs font-semibold text-muted">
                  Starts (Sri Lanka time)
                  <input type="datetime-local" value={form.startsAt} onChange={(e) => set('startsAt', e.target.value)} className="mt-1 w-full rounded-xl border border-line px-3 py-2 text-sm text-ink" />
                </label>
                <label className="text-xs font-semibold text-muted">
                  Ends (optional)
                  <input type="datetime-local" value={form.endsAt} onChange={(e) => set('endsAt', e.target.value)} className="mt-1 w-full rounded-xl border border-line px-3 py-2 text-sm text-ink" />
                </label>
              </div>
              <div className="grid grid-cols-2 gap-3">
                <input value={form.price} onChange={(e) => set('price', e.target.value)} inputMode="decimal" placeholder={`Price (${form.currency || 'LKR'}, blank = free)`} className="w-full rounded-xl border border-line px-3 py-2 text-sm" />
                <input value={form.ticketUrl} onChange={(e) => set('ticketUrl', e.target.value)} placeholder="Ticket link (https://...)" className="w-full rounded-xl border border-line px-3 py-2 text-sm" />
              </div>
              <input value={form.coverUrl} onChange={(e) => set('coverUrl', e.target.value)} placeholder="Cover image URL" className="w-full rounded-xl border border-line px-3 py-2 text-sm" />
              <input value={form.tags} onChange={(e) => set('tags', e.target.value)} placeholder="Tags, comma separated (e.g. music, family)" className="w-full rounded-xl border border-line px-3 py-2 text-sm" />
              <label className="flex items-center gap-2 text-sm font-semibold">
                <input type="checkbox" checked={form.featured} onChange={(e) => set('featured', e.target.checked)} /> Featured
              </label>
              <textarea rows={3} value={form.description} onChange={(e) => set('description', e.target.value)} placeholder="Description" className="w-full rounded-xl border border-line px-3 py-2 text-sm" />
            </div>
            <div className="flex justify-end gap-2">
              <button onClick={() => setModalOpen(false)} className="rounded-xl border border-line px-4 py-2 text-sm font-bold">Close</button>
              <button onClick={() => saveMut.mutate()} disabled={saveMut.isPending} className="rounded-xl bg-accent px-4 py-2 text-sm font-bold text-white">
                {saveMut.isPending ? 'Saving...' : editing ? 'Save changes' : 'Create'}
              </button>
            </div>
          </div>
        </div>
      )}
      {confirmDialog}
    </div>
  );
}
