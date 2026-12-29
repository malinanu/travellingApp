'use client';

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Calendar, Eye, EyeOff, Plus, Repeat, Trash2, X } from 'lucide-react';
import { useState } from 'react';

import { BRAND_NAME, useConfirm, errorMessage, UserError } from '@spotto/shared';
import { LoadError } from '../../components/load-error';
import Shell from '../../components/shell';
import { api } from '../../lib/api';

interface VendorEvent {
  id: string;
  vendorId?: string;
  placeId?: string;
  title: string;
  description: string;
  category: string;
  startsAt: string;
  endsAt?: string;
  recurrenceRule?: string;
  priceMinor: number;
  currency: string;
  coverUrl?: string;
  status: 'draft' | 'published' | 'cancelled';
  venueName?: string;
}

const CATEGORIES = ['music', 'wellness', 'food', 'art', 'nightlife', 'workshop', 'community', 'general'];
const RECURRENCES = [
  { value: '', label: 'One-off event' },
  { value: 'weekly', label: 'Repeats weekly' },
  { value: 'monthly', label: 'Repeats monthly' },
];

export default function VendorEventsPage() {
  return (
    <Shell>
      <VendorEvents />
    </Shell>
  );
}

function toDatetimeLocal(iso?: string): string {
  if (!iso) return '';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '';
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

// The update endpoint treats recurrenceRule and priceMinor (and endsAt,
// whenever startsAt is sent) as always present, so a partial body would
// wipe them. Anything that PUTs an event sends this full shape — the same
// one the edit form sends.
function eventBody(ev: VendorEvent, status: VendorEvent['status']) {
  return {
    title: ev.title,
    description: ev.description,
    category: ev.category,
    startsAt: ev.startsAt,
    endsAt: ev.endsAt ?? '',
    recurrenceRule: ev.recurrenceRule ?? '',
    priceMinor: ev.priceMinor ?? 0,
    currency: ev.currency || 'LKR',
    coverUrl: ev.coverUrl ?? '',
    status,
  };
}

function VendorEvents() {
  const qc = useQueryClient();
  const [modalOpen, setModalOpen] = useState(false);
  const [editing, setEditing] = useState<VendorEvent | null>(null);
  const [title, setTitle] = useState('');
  const [description, setDescription] = useState('');
  const [category, setCategory] = useState('music');
  const [startsAt, setStartsAt] = useState('');
  const [endsAt, setEndsAt] = useState('');
  const [recurrenceRule, setRecurrenceRule] = useState('');
  const [priceLkr, setPriceLkr] = useState('0');
  const [coverUrl, setCoverUrl] = useState('');
  const [status, setStatus] = useState<'draft' | 'published'>('published');
  const [err, setErr] = useState('');
  // Errors from the card's publish toggle (e.g. the plan's event allowance).
  const [listErr, setListErr] = useState('');

  const [confirm, confirmDialog] = useConfirm();

  const { data: events = [], isLoading, isError, refetch, isFetching } = useQuery({
    queryKey: ['vendor-events'],
    queryFn: () => api.get<VendorEvent[]>('/vendor/events'),
  });

  const openNew = () => {
    setEditing(null);
    setTitle('');
    setDescription('');
    setCategory('music');
    const soon = new Date(Date.now() + 24 * 3600 * 1000);
    soon.setMinutes(0, 0, 0);
    setStartsAt(toDatetimeLocal(soon.toISOString()));
    setEndsAt('');
    setRecurrenceRule('');
    setPriceLkr('0');
    setCoverUrl('');
    setStatus('published');
    setErr('');
    setModalOpen(true);
  };

  const openEdit = (ev: VendorEvent) => {
    setEditing(ev);
    setTitle(ev.title);
    setDescription(ev.description);
    setCategory(ev.category || 'general');
    setStartsAt(toDatetimeLocal(ev.startsAt));
    setEndsAt(toDatetimeLocal(ev.endsAt));
    setRecurrenceRule(ev.recurrenceRule || '');
    setPriceLkr(String(Math.round((ev.priceMinor || 0) / 100)));
    setCoverUrl(ev.coverUrl || '');
    setStatus(ev.status === 'published' ? 'published' : 'draft');
    setErr('');
    setModalOpen(true);
  };

  const saveMut = useMutation({
    mutationFn: async () => {
      if (!title.trim()) throw new UserError('Title is required');
      if (!startsAt) throw new UserError('Start date and time are required');
      const payload = {
        title: title.trim(),
        description: description.trim(),
        category,
        startsAt: new Date(startsAt).toISOString(),
        endsAt: endsAt ? new Date(endsAt).toISOString() : '',
        recurrenceRule,
        priceMinor: Math.max(0, Math.round((Number(priceLkr) || 0) * 100)),
        currency: 'LKR',
        coverUrl: coverUrl.trim(),
        status,
      };
      if (editing) {
        return api.put(`/vendor/events/${editing.id}`, payload);
      }
      return api.post('/vendor/events', payload);
    },
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['vendor-events'] });
      setModalOpen(false);
    },
    onError: (e: unknown) => setErr(errorMessage(e, 'Couldn’t save the event. Please try again.')),
  });

  const toggleStatusMut = useMutation({
    mutationFn: (ev: VendorEvent) =>
      api.put(`/vendor/events/${ev.id}`, eventBody(ev, ev.status === 'published' ? 'draft' : 'published')),
    onMutate: () => setListErr(''),
    onSuccess: () => qc.invalidateQueries({ queryKey: ['vendor-events'] }),
    onError: (e: unknown) => setListErr(errorMessage(e, 'Couldn’t update the event. Please try again.')),
  });

  const deleteMut = useMutation({
    mutationFn: (id: string) => api.del(`/vendor/events/${id}`),
    onMutate: () => setListErr(''),
    onSuccess: () => qc.invalidateQueries({ queryKey: ['vendor-events'] }),
    onError: (e: unknown) => setListErr(errorMessage(e, 'Couldn’t delete the event. Please try again.')),
  });

  const askDelete = async (ev: VendorEvent) => {
    const ok = await confirm({
      title: `Delete “${ev.title}”?`,
      body: 'It comes off the Events feed and anyone who saved it stops seeing it. This can’t be undone.',
      confirmLabel: 'Delete event',
      tone: 'danger',
    });
    if (ok) deleteMut.mutate(ev.id);
  };

  return (
    <div className="space-y-6">
      {confirmDialog}
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-2xl font-black tracking-tight">Events</h1>
          <p className="text-sm text-muted">Host live music, workshops, tastings, and recurring nights.</p>
        </div>
        <button
          onClick={openNew}
          className="inline-flex items-center gap-2 rounded-xl bg-accent px-4 py-2.5 text-sm font-bold text-white shadow-sm hover:opacity-95"
        >
          <Plus size={16} /> Create Event
        </button>
      </div>

      {listErr && <div className="rounded-xl bg-rose-50 p-3 text-xs font-bold text-rose-700">{listErr}</div>}

      {isLoading ? (
        <div className="rounded-2xl border border-line bg-surface p-8 text-center text-sm text-muted">Loading events...</div>
      ) : isError && events.length === 0 ? (
        <LoadError what="your events" onRetry={() => refetch()} retrying={isFetching} />
      ) : events.length === 0 ? (
        <div className="rounded-2xl border border-dashed border-line bg-surface p-10 text-center">
          <Calendar className="mx-auto mb-2 text-muted" size={28} />
          <p className="font-bold">No events yet</p>
          <p className="mt-1 text-sm text-muted">Create your first event to appear in {BRAND_NAME}&apos;s nearby Events feed.</p>
        </div>
      ) : (
        <div className="grid gap-4 md:grid-cols-2">
          {events.map((ev) => (
            <div key={ev.id} className="rounded-2xl border border-line bg-surface p-4 shadow-sm flex flex-col justify-between gap-3">
              <div>
                <div className="flex items-start justify-between gap-2">
                  <div>
                    <span className="inline-block rounded-full bg-accent/10 px-2.5 py-0.5 text-[11px] font-bold uppercase text-accent">
                      {ev.category}
                    </span>
                    <h3 className="mt-1.5 text-base font-extrabold">{ev.title}</h3>
                  </div>
                  <span
                    className={`rounded-full px-2.5 py-0.5 text-[11px] font-bold uppercase ${
                      ev.status === 'published'
                        ? 'bg-emerald-500/10 text-emerald-700'
                        : ev.status === 'cancelled'
                          ? 'bg-rose-500/10 text-rose-700'
                          : 'bg-slate-500/10 text-slate-600'
                    }`}
                  >
                    {ev.status}
                  </span>
                </div>
                {ev.description && <p className="mt-1.5 text-sm text-muted line-clamp-2">{ev.description}</p>}
                <div className="mt-3 flex flex-wrap items-center gap-3 text-xs text-muted">
                  <span className="inline-flex items-center gap-1">
                    <Calendar size={13} /> {new Date(ev.startsAt).toLocaleString()}
                  </span>
                  {ev.recurrenceRule && (
                    <span className="inline-flex items-center gap-1">
                      <Repeat size={13} /> {ev.recurrenceRule}
                    </span>
                  )}
                  <span className="font-bold text-ink">
                    {ev.priceMinor > 0 ? `LKR ${(ev.priceMinor / 100).toLocaleString()}` : 'Free entry'}
                  </span>
                </div>
              </div>
              <div className="flex items-center justify-end gap-2 border-t border-line pt-3">
                <button
                  onClick={() => toggleStatusMut.mutate(ev)}
                  className="inline-flex items-center gap-1 rounded-lg border border-line px-3 py-1.5 text-xs font-bold hover:bg-black/5"
                >
                  {ev.status === 'published' ? <><EyeOff size={13} /> Unpublish</> : <><Eye size={13} /> Publish</>}
                </button>
                <button
                  onClick={() => openEdit(ev)}
                  className="rounded-lg border border-line px-3 py-1.5 text-xs font-bold hover:bg-black/5"
                >
                  Edit
                </button>
                <button
                  onClick={() => askDelete(ev)}
                  aria-label="Delete event"
                  title="Delete event"
                  className="inline-flex items-center gap-1 rounded-lg border border-rose-200 px-3 py-1.5 text-xs font-bold text-rose-600 hover:bg-rose-50"
                >
                  <Trash2 size={13} />
                </button>
              </div>
            </div>
          ))}
        </div>
      )}

      {modalOpen && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4">
          <div className="w-full max-w-lg rounded-2xl bg-surface p-4 sm:p-6 shadow-xl space-y-4 max-h-[90vh] overflow-y-auto">
            <div className="flex items-center justify-between">
              <h2 className="text-lg font-black">{editing ? 'Edit Event' : 'Create Event'}</h2>
              <button onClick={() => setModalOpen(false)} className="rounded-lg p-1 hover:bg-black/5">
                <X size={18} />
              </button>
            </div>
            {err && <div className="rounded-xl bg-rose-50 p-3 text-xs font-bold text-rose-700">{err}</div>}
            <div className="space-y-3">
              <div>
                <label className="block text-xs font-bold mb-1">Title</label>
                <input value={title} onChange={(e) => setTitle(e.target.value)} className="w-full rounded-xl border border-line px-3 py-2 text-sm" placeholder="Sunset Acoustic Session" />
              </div>
              <div className="grid grid-cols-2 gap-3">
                <div>
                  <label className="block text-xs font-bold mb-1">Category</label>
                  <select value={category} onChange={(e) => setCategory(e.target.value)} className="w-full rounded-xl border border-line px-3 py-2 text-sm">
                    {CATEGORIES.map((c) => <option key={c} value={c}>{c}</option>)}
                  </select>
                </div>
                <div>
                  <label className="block text-xs font-bold mb-1">Ticket Price (LKR)</label>
                  <input type="number" min="0" value={priceLkr} onChange={(e) => setPriceLkr(e.target.value)} className="w-full rounded-xl border border-line px-3 py-2 text-sm" />
                </div>
              </div>
              <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                <div>
                  <label className="block text-xs font-bold mb-1">Starts At</label>
                  <input type="datetime-local" value={startsAt} onChange={(e) => setStartsAt(e.target.value)} className="w-full rounded-xl border border-line px-3 py-2 text-sm" />
                </div>
                <div>
                  <label className="block text-xs font-bold mb-1">Ends At (optional)</label>
                  <input type="datetime-local" value={endsAt} onChange={(e) => setEndsAt(e.target.value)} className="w-full rounded-xl border border-line px-3 py-2 text-sm" />
                </div>
              </div>
              <div className="grid grid-cols-2 gap-3">
                <div>
                  <label className="block text-xs font-bold mb-1">Recurrence</label>
                  <select value={recurrenceRule} onChange={(e) => setRecurrenceRule(e.target.value)} className="w-full rounded-xl border border-line px-3 py-2 text-sm">
                    {RECURRENCES.map((r) => <option key={r.value} value={r.value}>{r.label}</option>)}
                  </select>
                </div>
                <div>
                  <label className="block text-xs font-bold mb-1">Status</label>
                  <select value={status} onChange={(e) => setStatus(e.target.value as 'draft' | 'published')} className="w-full rounded-xl border border-line px-3 py-2 text-sm">
                    <option value="published">Published</option>
                    <option value="draft">Draft</option>
                  </select>
                </div>
              </div>
              <div>
                <label className="block text-xs font-bold mb-1">Cover Image URL (optional)</label>
                <input value={coverUrl} onChange={(e) => setCoverUrl(e.target.value)} className="w-full rounded-xl border border-line px-3 py-2 text-sm" placeholder="https://..." />
              </div>
              <div>
                <label className="block text-xs font-bold mb-1">Description</label>
                <textarea rows={3} value={description} onChange={(e) => setDescription(e.target.value)} className="w-full rounded-xl border border-line px-3 py-2 text-sm" placeholder="Details, dress code, or highlights..." />
              </div>
            </div>
            <div className="flex justify-end gap-2 pt-2">
              <button onClick={() => setModalOpen(false)} className="rounded-xl border border-line px-4 py-2 text-sm font-bold">Cancel</button>
              <button
                onClick={() => saveMut.mutate()}
                disabled={saveMut.isPending}
                className="rounded-xl bg-accent px-4 py-2 text-sm font-bold text-white disabled:opacity-60"
              >
                {saveMut.isPending ? 'Saving...' : 'Save Event'}
              </button>
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
