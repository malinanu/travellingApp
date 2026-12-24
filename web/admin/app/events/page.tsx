'use client';

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Calendar, CheckCircle2, Plus, Search, X, XCircle } from 'lucide-react';
import { useState } from 'react';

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
  const [modalOpen, setModalOpen] = useState(false);
  const [title, setTitle] = useState('');
  const [description, setDescription] = useState('');
  const [category, setCategory] = useState('community');
  const [startsAt, setStartsAt] = useState('');
  const [regionId, setRegionId] = useState('colombo');
  const [venueName, setVenueName] = useState('');
  const [err, setErr] = useState('');

  const { data: events = [], isLoading } = useQuery({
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

  const createMut = useMutation({
    mutationFn: async () => {
      if (!title.trim() || !startsAt) throw new Error('Title and start time are required');
      return api.post('/admin/events', {
        title: title.trim(),
        description: description.trim(),
        category,
        startsAt: new Date(startsAt).toISOString(),
        regionId: regionId.trim(),
        venueName: venueName.trim(),
        status: 'published',
      });
    },
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['admin-events'] });
      setModalOpen(false);
      setTitle('');
      setDescription('');
      setVenueName('');
      setErr('');
    },
    onError: (e: unknown) => setErr(e instanceof Error ? e.message : 'Failed to create community event'),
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
            onClick={() => setModalOpen(true)}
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

      <div className="overflow-hidden rounded-2xl border border-line bg-surface">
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
            ) : events.length === 0 ? (
              <tr><td colSpan={5} className="px-4 py-8 text-center text-muted">No events found.</td></tr>
            ) : (
              events.map((ev) => (
                <tr key={ev.id} className="hover:bg-black/[0.015]">
                  <td className="px-4 py-3">
                    <div className="font-bold">{ev.title}</div>
                    <div className="text-xs text-muted">{ev.venueName || ev.regionId || 'Sri Lanka'}</div>
                  </td>
                  <td className="px-4 py-3 text-xs font-semibold">
                    {ev.isCommunity ? 'Community' : 'Vendor'} · {ev.category}
                  </td>
                  <td className="px-4 py-3 text-xs text-muted">
                    <span className="inline-flex items-center gap-1">
                      <Calendar size={13} /> {new Date(ev.startsAt).toLocaleString()}
                    </span>
                  </td>
                  <td className="px-4 py-3">
                    <span className="rounded-full bg-black/5 px-2.5 py-0.5 text-xs font-bold capitalize">{ev.status}</span>
                  </td>
                  <td className="px-4 py-3 text-right space-x-2">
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
                  </td>
                </tr>
              ))
            )}
          </tbody>
        </table>
      </div>

      {modalOpen && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4">
          <div className="w-full max-w-md rounded-2xl bg-surface p-6 shadow-xl space-y-4">
            <div className="flex items-center justify-between">
              <h2 className="text-lg font-black">New Community Event</h2>
              <button onClick={() => setModalOpen(false)} className="rounded-lg p-1 hover:bg-black/5"><X size={18} /></button>
            </div>
            {err && <div className="rounded-xl bg-rose-50 p-3 text-xs font-bold text-rose-700">{err}</div>}
            <div className="space-y-3">
              <input value={title} onChange={(e) => setTitle(e.target.value)} placeholder="Event title" className="w-full rounded-xl border border-line px-3 py-2 text-sm" />
              <div className="grid grid-cols-2 gap-3">
                <input value={category} onChange={(e) => setCategory(e.target.value)} placeholder="Category" className="w-full rounded-xl border border-line px-3 py-2 text-sm" />
                <input value={regionId} onChange={(e) => setRegionId(e.target.value)} placeholder="Region ID (e.g. galle)" className="w-full rounded-xl border border-line px-3 py-2 text-sm" />
              </div>
              <input value={venueName} onChange={(e) => setVenueName(e.target.value)} placeholder="Venue / Location name" className="w-full rounded-xl border border-line px-3 py-2 text-sm" />
              <input type="datetime-local" value={startsAt} onChange={(e) => setStartsAt(e.target.value)} className="w-full rounded-xl border border-line px-3 py-2 text-sm" />
              <textarea rows={3} value={description} onChange={(e) => setDescription(e.target.value)} placeholder="Description" className="w-full rounded-xl border border-line px-3 py-2 text-sm" />
            </div>
            <div className="flex justify-end gap-2">
              <button onClick={() => setModalOpen(false)} className="rounded-xl border border-line px-4 py-2 text-sm font-bold">Cancel</button>
              <button onClick={() => createMut.mutate()} disabled={createMut.isPending} className="rounded-xl bg-accent px-4 py-2 text-sm font-bold text-white">
                {createMut.isPending ? 'Creating...' : 'Create'}
              </button>
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
