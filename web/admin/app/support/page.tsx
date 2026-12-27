'use client';

// Shared Support inbox: traveller tickets from the app and vendor tickets
// from the portal, with filters, assignees, internal notes, saved replies
// and a highlight on tickets waiting longer than the SLA.

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { AlertTriangle, MessageSquare, Pencil, Send, Trash2 } from 'lucide-react';
import Link from 'next/link';
import { usePathname, useRouter, useSearchParams } from 'next/navigation';
import { Suspense, useState } from 'react';
import {
  Money,
  type SupportCannedReply,
  type SupportInboxMeta,
  type SupportTicket,
  type SupportTicketDetail,
} from '@spotto/shared';
import Shell, { hasAdminPerm, useMe } from '../../components/shell';
import { api } from '../../lib/api';

const STATUS_LABEL: Record<string, string> = { open: 'Open', answered: 'Waiting on user', closed: 'Resolved' };
const CATEGORY_LABEL: Record<string, string> = {
  booking: 'Booking', payment: 'Payment', account: 'Account', place_info: 'Place info', other: 'Other',
};

function errText(e: unknown, fallback: string) {
  return e instanceof Error && e.message ? e.message : fallback;
}

export default function AdminSupportInboxPage() {
  return (
    <Shell>
      <Suspense>
        <Inbox />
      </Suspense>
    </Shell>
  );
}

function Inbox() {
  const { data: me } = useMe();
  const canReply = hasAdminPerm(me, 'users.support_reply');
  const router = useRouter();
  const pathname = usePathname();
  const selectedId = useSearchParams().get('ticket');
  const select = (id: string) => router.replace(`${pathname}?ticket=${encodeURIComponent(id)}`);

  const [audience, setAudience] = useState('');
  const [category, setCategory] = useState('');
  const [status, setStatus] = useState('open');
  const [assignee, setAssignee] = useState('');
  const [overdueOnly, setOverdueOnly] = useState(false);
  const [showCanned, setShowCanned] = useState(false);

  const { data: meta } = useQuery<SupportInboxMeta>({
    queryKey: ['admin-support-meta'],
    queryFn: () => api.get<SupportInboxMeta>('/admin/support/meta'),
  });

  const params = new URLSearchParams();
  if (audience) params.set('audience', audience);
  if (category) params.set('category', category);
  if (status) params.set('status', status);
  if (assignee) params.set('assignee', assignee);
  if (overdueOnly) params.set('overdue', '1');
  const qs = params.toString();
  const { data: tickets = [], isLoading } = useQuery<SupportTicket[]>({
    queryKey: ['admin-support', qs],
    queryFn: () => api.get<SupportTicket[]>(`/admin/support${qs ? `?${qs}` : ''}`),
    refetchInterval: 60_000,
  });

  return (
    <div className="md:p-8 max-w-7xl mx-auto w-full space-y-5">
      <div className="flex flex-wrap items-center justify-between gap-4">
        <div>
          <h1 className="text-2xl font-bold text-[color:var(--ink)] flex items-center gap-2">
            <MessageSquare className="h-6 w-6 text-[var(--accent)]" /> Support inbox
          </h1>
          <p className="text-sm text-[var(--muted)] mt-1">
            Traveller and vendor questions. Replies reach travellers as a push and vendors by email.
            {meta ? ` Tickets waiting over ${meta.slaHours} hours are highlighted.` : ''}
          </p>
        </div>
        <button onClick={() => setShowCanned((v) => !v)} className="btn text-xs font-bold">
          {showCanned ? 'Hide saved replies' : 'Saved replies'}
        </button>
      </div>

      {showCanned && <CannedRepliesPanel canEdit={canReply} />}

      <div className="flex flex-wrap items-center gap-2">
        <select value={audience} onChange={(e) => setAudience(e.target.value)} className="input w-auto py-1.5 text-sm" aria-label="Audience">
          <option value="">Everyone</option>
          <option value="traveller">Travellers</option>
          <option value="vendor">Vendors</option>
        </select>
        <select value={category} onChange={(e) => setCategory(e.target.value)} className="input w-auto py-1.5 text-sm" aria-label="Category">
          <option value="">Any category</option>
          {Object.entries(CATEGORY_LABEL).map(([k, v]) => <option key={k} value={k}>{v}</option>)}
        </select>
        <select value={status} onChange={(e) => setStatus(e.target.value)} className="input w-auto py-1.5 text-sm" aria-label="Status">
          <option value="">Any status</option>
          {Object.entries(STATUS_LABEL).map(([k, v]) => <option key={k} value={k}>{v}</option>)}
        </select>
        <select value={assignee} onChange={(e) => setAssignee(e.target.value)} className="input w-auto py-1.5 text-sm" aria-label="Assignee">
          <option value="">Anyone</option>
          <option value="me">Assigned to me</option>
          <option value="none">Unassigned</option>
          {meta?.assignees.map((a) => <option key={a.id} value={a.id}>{a.name || a.email}</option>)}
        </select>
        <label className="flex items-center gap-1.5 text-sm text-[color:var(--ink)]">
          <input type="checkbox" checked={overdueOnly} onChange={(e) => setOverdueOnly(e.target.checked)} />
          Over SLA only
        </label>
      </div>

      {me && !canReply && (
        <p className="text-xs text-[var(--muted)]">
          You can read tickets but not answer them. A super-admin can grant &ldquo;Answer support tickets&rdquo; in Access control.
        </p>
      )}

      <div className="grid gap-5 lg:grid-cols-[minmax(0,2fr)_minmax(0,3fr)]">
        <div className="panel divide-y divide-[var(--line)] self-start">
          {isLoading && <p className="p-6 text-sm text-[var(--muted)]">Loading tickets…</p>}
          {!isLoading && tickets.length === 0 && <p className="p-6 text-sm text-[var(--muted)]">No tickets match these filters.</p>}
          {tickets.map((t) => (
            <button
              key={t.id}
              onClick={() => select(t.id)}
              className={`w-full text-left p-4 space-y-1 transition-colors ${selectedId === t.id ? 'bg-black/[0.05]' : 'hover:bg-black/[0.02]'} ${t.overdue ? 'border-l-4 border-red-500' : ''}`}
            >
              <div className="flex items-center justify-between gap-2">
                <span className="font-bold text-[14px] text-[color:var(--ink)] truncate">{t.subject}</span>
                <span className="shrink-0 px-2 py-0.5 rounded-full text-[10.5px] font-bold uppercase bg-black/10">{STATUS_LABEL[t.status] ?? t.status}</span>
              </div>
              <p className="text-xs text-[var(--muted)] truncate">
                {t.audience === 'vendor' ? (t.vendorName || 'Vendor') : (t.userName || t.userEmail || 'Traveller')}
                {' · '}{CATEGORY_LABEL[t.category ?? 'other']}
                {t.assigneeName ? ` · ${t.assigneeName}` : ''}
                {' · '}{new Date(t.updatedAt).toLocaleString()}
              </p>
              {t.overdue && t.awaitingSince && (
                <p className="text-xs font-bold text-red-600 flex items-center gap-1">
                  <AlertTriangle className="h-3.5 w-3.5" /> Waiting since {new Date(t.awaitingSince).toLocaleString()}
                </p>
              )}
            </button>
          ))}
        </div>
        <div>
          {selectedId ? (
            <TicketPane key={selectedId} id={selectedId} canReply={canReply} meta={meta} />
          ) : (
            <div className="panel p-6 text-sm text-[var(--muted)]">Pick a ticket to read the conversation.</div>
          )}
        </div>
      </div>
    </div>
  );
}

function TicketPane({ id, canReply, meta }: { id: string; canReply: boolean; meta?: SupportInboxMeta }) {
  const qc = useQueryClient();
  const [body, setBody] = useState('');
  const [internal, setInternal] = useState(false);
  const [resolve, setResolve] = useState(false);

  const { data, isLoading, error } = useQuery<SupportTicketDetail>({
    queryKey: ['admin-support-ticket', id],
    queryFn: () => api.get<SupportTicketDetail>(`/admin/support/${id}`),
  });
  const { data: canned = [] } = useQuery<SupportCannedReply[]>({
    queryKey: ['admin-support-canned'],
    queryFn: () => api.get<SupportCannedReply[]>('/admin/support/canned'),
    enabled: canReply,
  });

  const refresh = () => {
    qc.invalidateQueries({ queryKey: ['admin-support'] });
    qc.invalidateQueries({ queryKey: ['admin-support-ticket', id] });
  };
  const send = useMutation({
    mutationFn: () => api.post(`/admin/support/${id}/reply`, { body, internal, status: !internal && resolve ? 'closed' : undefined }),
    onSuccess: () => {
      setBody('');
      setResolve(false);
      refresh();
    },
  });
  const update = useMutation({
    mutationFn: (patch: { status?: string; assigneeId?: string }) => api.patch(`/admin/support/${id}`, patch),
    onSuccess: refresh,
  });

  if (isLoading) return <div className="panel p-6 text-sm text-[var(--muted)]">Loading…</div>;
  if (error || !data) return <div className="panel p-6 text-sm text-red-600">{errText(error, "Couldn't load this ticket.")}</div>;
  const { ticket: t, messages, booking } = data;

  return (
    <div className="panel p-5 space-y-4">
      <div className="space-y-1">
        <h2 className="font-bold text-lg text-[color:var(--ink)]">{t.subject}</h2>
        <p className="text-xs text-[var(--muted)]">
          {t.audience === 'vendor' ? 'Vendor' : 'Traveller'} ·{' '}
          <Link href={`/users?user=${encodeURIComponent(t.userId)}`} className="font-bold underline">
            {t.userName || t.userEmail || t.userId}
          </Link>
          {t.vendorName && t.vendorId && (
            <> · <Link href={`/vendors?id=${encodeURIComponent(t.vendorId)}`} className="font-bold underline">{t.vendorName}</Link></>
          )}
          {' · '}{CATEGORY_LABEL[t.category ?? 'other']} · opened {new Date(t.createdAt).toLocaleString()}
        </p>
        {t.placeId && (
          <p className="text-xs text-[var(--muted)]">
            Place: <Link href={`/spots?spot=${encodeURIComponent(t.placeId)}`} className="font-bold underline">{t.placeName || t.placeId}</Link>
          </p>
        )}
        {t.overdue && (
          <p className="text-xs font-bold text-red-600 flex items-center gap-1">
            <AlertTriangle className="h-3.5 w-3.5" /> Over the {meta?.slaHours ?? 24}-hour reply target
          </p>
        )}
      </div>

      {booking && (
        <div className="rounded-lg border border-[var(--line)] p-3 text-sm grid grid-cols-2 gap-x-4 gap-y-1">
          <span className="text-[var(--muted)]">Booking</span><span className="font-bold">{booking.code}</span>
          <span className="text-[var(--muted)]">Business</span><span>{booking.vendorName}</span>
          <span className="text-[var(--muted)]">Date</span><span>{new Date(booking.startAt).toLocaleString()}</span>
          <span className="text-[var(--muted)]">Status</span><span className="capitalize">{booking.status}{booking.cancelledAt ? ' (cancelled)' : ''}</span>
          <span className="text-[var(--muted)]">Payment</span><span className="capitalize">{booking.paymentStatus.replace(/_/g, ' ')}</span>
          <span className="text-[var(--muted)]">Amount</span>
          <span>
            <Money minor={booking.amountMinor} currency={booking.currency} />
            {booking.refundedMinor > 0 && <> · refunded <Money minor={booking.refundedMinor} currency={booking.currency} /></>}
          </span>
        </div>
      )}

      {canReply && (
        <div className="flex flex-wrap gap-2 text-sm">
          <select value={t.status} onChange={(e) => update.mutate({ status: e.target.value })} className="input w-auto py-1.5" aria-label="Ticket status">
            {Object.entries(STATUS_LABEL).map(([k, v]) => <option key={k} value={k}>{v}</option>)}
          </select>
          <select value={t.assigneeId ?? ''} onChange={(e) => update.mutate({ assigneeId: e.target.value })} className="input w-auto py-1.5" aria-label="Assignee">
            <option value="">Unassigned</option>
            {meta?.assignees.map((a) => <option key={a.id} value={a.id}>{a.name || a.email}</option>)}
          </select>
          {update.isError && <span className="text-xs font-semibold text-red-600 self-center">{errText(update.error, "Couldn't update the ticket.")}</span>}
        </div>
      )}

      <div className="space-y-3">
        {messages.map((m) => (
          <div
            key={m.id}
            className={`rounded-lg p-3 text-sm ${m.internal ? 'bg-amber-100/70 border border-amber-300' : m.authorKind === 'staff' ? 'bg-[var(--accent)]/10 ml-8' : 'bg-black/[0.04] mr-8'}`}
          >
            <span className="text-[11px] font-bold text-[var(--muted)] block mb-1">
              {m.internal ? 'Internal note' : m.authorKind === 'staff' ? 'Staff' : 'User'}
              {m.authorName ? ` · ${m.authorName}` : ''} · {new Date(m.createdAt).toLocaleString()}
            </span>
            <p className="whitespace-pre-wrap text-[color:var(--ink)]">{m.body}</p>
            {m.attachmentUrl && (
              <a href={m.attachmentUrl} target="_blank" rel="noreferrer" className="mt-2 block">
                {/* eslint-disable-next-line @next/next/no-img-element */}
                <img src={m.attachmentUrl} alt="Screenshot from the user" className="max-h-56 rounded border border-[var(--line)]" />
              </a>
            )}
          </div>
        ))}
      </div>

      {canReply && (
        <div className="space-y-2 border-t border-[var(--line)] pt-3">
          {canned.length > 0 && (
            <select
              value=""
              onChange={(e) => {
                const c = canned.find((x) => x.id === e.target.value);
                if (c) setBody((b) => (b.trim() ? `${b}\n\n${c.body}` : c.body));
              }}
              className="input py-1.5 text-sm"
              aria-label="Insert a saved reply"
            >
              <option value="">Insert a saved reply…</option>
              {canned.map((c) => <option key={c.id} value={c.id}>{c.title}</option>)}
            </select>
          )}
          <textarea
            className="input w-full text-sm min-h-[90px]"
            placeholder={internal ? 'Note for the team (the user never sees it)…' : 'Write a reply…'}
            value={body}
            onChange={(e) => setBody(e.target.value)}
          />
          <div className="flex flex-wrap items-center gap-4">
            <label className="flex items-center gap-1.5 text-sm">
              <input type="checkbox" checked={internal} onChange={(e) => setInternal(e.target.checked)} /> Internal note
            </label>
            {!internal && (
              <label className="flex items-center gap-1.5 text-sm">
                <input type="checkbox" checked={resolve} onChange={(e) => setResolve(e.target.checked)} /> Mark resolved
              </label>
            )}
            <button
              disabled={send.isPending || !body.trim()}
              onClick={() => send.mutate()}
              className="btn ml-auto px-4 py-2 text-xs font-bold bg-[var(--accent)] text-white rounded-lg flex items-center gap-1.5 disabled:opacity-50"
            >
              <Send className="h-3.5 w-3.5" /> {internal ? 'Add note' : 'Send reply'}
            </button>
          </div>
          {send.isError && <p className="text-xs font-semibold text-red-600">{errText(send.error, "Couldn't send. Please try again.")}</p>}
        </div>
      )}
    </div>
  );
}

function CannedRepliesPanel({ canEdit }: { canEdit: boolean }) {
  const qc = useQueryClient();
  const [editing, setEditing] = useState<{ id?: string; title: string; body: string } | null>(null);
  const { data: canned = [] } = useQuery<SupportCannedReply[]>({
    queryKey: ['admin-support-canned'],
    queryFn: () => api.get<SupportCannedReply[]>('/admin/support/canned'),
  });
  const save = useMutation({
    mutationFn: (c: { id?: string; title: string; body: string }) =>
      c.id ? api.put(`/admin/support/canned/${c.id}`, c) : api.post('/admin/support/canned', c),
    onSuccess: () => {
      setEditing(null);
      qc.invalidateQueries({ queryKey: ['admin-support-canned'] });
    },
  });
  const remove = useMutation({
    mutationFn: (id: string) => api.del(`/admin/support/canned/${id}`),
    onSuccess: () => qc.invalidateQueries({ queryKey: ['admin-support-canned'] }),
  });

  return (
    <div className="panel p-5 space-y-3">
      <div className="flex items-center justify-between">
        <h2 className="font-bold text-[color:var(--ink)]">Saved replies</h2>
        {canEdit && !editing && (
          <button onClick={() => setEditing({ title: '', body: '' })} className="btn text-xs font-bold">New saved reply</button>
        )}
      </div>
      {canned.length === 0 && !editing && <p className="text-sm text-[var(--muted)]">No saved replies yet.</p>}
      {canned.map((c) => (
        <div key={c.id} className="flex items-start justify-between gap-3 border-t border-[var(--line)] pt-2">
          <div className="min-w-0">
            <p className="font-bold text-sm">{c.title}</p>
            <p className="text-xs text-[var(--muted)] whitespace-pre-wrap line-clamp-2">{c.body}</p>
          </div>
          {canEdit && (
            <div className="flex gap-1 shrink-0">
              <button onClick={() => setEditing({ id: c.id, title: c.title, body: c.body })} className="btn p-1.5" aria-label={`Edit ${c.title}`}>
                <Pencil className="h-3.5 w-3.5" />
              </button>
              <button
                onClick={() => { if (window.confirm(`Delete the saved reply "${c.title}"?`)) remove.mutate(c.id); }}
                className="btn p-1.5"
                aria-label={`Delete ${c.title}`}
              >
                <Trash2 className="h-3.5 w-3.5" />
              </button>
            </div>
          )}
        </div>
      ))}
      {editing && (
        <div className="space-y-2 border-t border-[var(--line)] pt-3">
          <input className="input w-full text-sm" placeholder="Title (only staff see it)" value={editing.title}
            onChange={(e) => setEditing({ ...editing, title: e.target.value })} />
          <textarea className="input w-full text-sm min-h-[80px]" placeholder="Reply text" value={editing.body}
            onChange={(e) => setEditing({ ...editing, body: e.target.value })} />
          <div className="flex gap-2">
            <button
              disabled={save.isPending || !editing.title.trim() || !editing.body.trim()}
              onClick={() => save.mutate(editing)}
              className="btn px-4 py-1.5 text-xs font-bold bg-[var(--accent)] text-white rounded-lg disabled:opacity-50"
            >
              Save
            </button>
            <button onClick={() => setEditing(null)} className="btn px-4 py-1.5 text-xs font-bold">Cancel</button>
          </div>
          {save.isError && <p className="text-xs font-semibold text-red-600">{errText(save.error, "Couldn't save. Please try again.")}</p>}
        </div>
      )}
    </div>
  );
}
