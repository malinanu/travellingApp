'use client';

// Website leads: contact form messages and newsletter sign-ups from the
// marketing website. Needs leads.view to look and export; leads.manage to
// mark a message new / replied / closed (with a note) and to unsubscribe a
// subscriber who asks by email. Every change and export is in the audit log.

import { useInfiniteQuery, useMutation, useQueryClient } from '@tanstack/react-query';
import { Download, Inbox, Mail, Search } from 'lucide-react';
import { useEffect, useState } from 'react';

import { DataTable, DetailList, Drawer, EmptyState, downloadAuthed, formatLocalDateTime, useConfirm, errorMessage } from '@spotto/shared';
import Shell, { hasAdminPerm, useMe } from '../../components/shell';
import { api } from '../../lib/api';
import { PageHeader, Tabs } from '../../lib/money-ui';

type ContactLead = {
  id: string;
  name: string;
  email: string;
  who: string;
  message: string;
  source: string;
  status: 'new' | 'replied' | 'closed';
  statusChangedAt?: string;
  statusChangedByEmail?: string;
  note?: string;
  createdAt: string;
};
type NewsletterLead = {
  id: string;
  email: string;
  source: string;
  state: 'confirmed' | 'unconfirmed' | 'unsubscribed';
  confirmedAt?: string;
  unsubscribedAt?: string;
  unsubscribeSource?: string;
  createdAt: string;
};
type LeadsPage<T> = { items: T[]; total: number; counts: Record<string, number> };

const PAGE = 50;

const CONTACT_STATUSES = [
  { id: '', label: 'All' },
  { id: 'new', label: 'New' },
  { id: 'replied', label: 'Replied' },
  { id: 'closed', label: 'Closed' },
] as const;
type ContactStatus = (typeof CONTACT_STATUSES)[number]['id'];

const SUBSCRIBER_STATES = [
  { id: '', label: 'All' },
  { id: 'confirmed', label: 'Confirmed' },
  { id: 'unconfirmed', label: 'Unconfirmed' },
  { id: 'unsubscribed', label: 'Unsubscribed' },
] as const;
type SubscriberState = (typeof SUBSCRIBER_STATES)[number]['id'];

const PILL: Record<string, { label: string; cls: string }> = {
  new: { label: 'New', cls: 'bg-amber-100 text-amber-800' },
  replied: { label: 'Replied', cls: 'bg-sky-100 text-sky-800' },
  closed: { label: 'Closed', cls: 'bg-slate-100 text-slate-600' },
  confirmed: { label: 'Confirmed', cls: 'bg-emerald-100 text-emerald-800' },
  unconfirmed: { label: 'Unconfirmed', cls: 'bg-amber-100 text-amber-800' },
  unsubscribed: { label: 'Unsubscribed', cls: 'bg-slate-100 text-slate-600' },
};

function Pill({ value }: { value: string }) {
  const p = PILL[value] ?? { label: value, cls: 'bg-slate-100 text-slate-600' };
  return <span className={`inline-flex rounded-full px-2 py-0.5 text-[11px] font-extrabold whitespace-nowrap ${p.cls}`}>{p.label}</span>;
}

/** Debounced copy of a search box, so typing doesn't fire a request per key. */
function useDebounced(value: string, ms = 300) {
  const [v, setV] = useState(value);
  useEffect(() => {
    const t = setTimeout(() => setV(value), ms);
    return () => clearTimeout(t);
  }, [value, ms]);
  return v;
}

function useLeads<T>(path: string, params: URLSearchParams) {
  return useInfiniteQuery({
    queryKey: ['admin-leads', path, params.toString()],
    initialPageParam: 0,
    queryFn: ({ pageParam }) => {
      const q = new URLSearchParams(params);
      q.set('limit', String(PAGE));
      q.set('offset', String(pageParam));
      return api.get<LeadsPage<T>>(`${path}?${q}`);
    },
    getNextPageParam: (last, pages) => {
      const loaded = pages.reduce((n, p) => n + p.items.length, 0);
      return loaded < last.total ? loaded : undefined;
    },
  });
}

export default function LeadsPage() {
  const { data: me } = useMe();
  const canView = hasAdminPerm(me, 'leads.view') || hasAdminPerm(me, 'leads.manage');
  const canManage = hasAdminPerm(me, 'leads.manage');
  const [tab, setTab] = useState<'contact' | 'newsletter'>('contact');

  if (me && !canView) {
    return (
      <Shell>
        <div className="panel p-8 text-center text-muted font-semibold">
          You need the leads.view permission to see website leads. Ask a super-admin for access.
        </div>
      </Shell>
    );
  }

  return (
    <Shell>
      <PageHeader
        title="Website leads"
        sub="Messages sent through the website's contact form, and people who signed up for the newsletter."
      />
      <div className="mb-4">
        <Tabs value={tab} onChange={setTab} options={[{ id: 'contact', label: 'Contact messages' }, { id: 'newsletter', label: 'Newsletter subscribers' }]} />
      </div>
      {canView && (tab === 'contact' ? <ContactMessages canManage={canManage} /> : <Subscribers canManage={canManage} />)}
    </Shell>
  );
}

function Toolbar({ q, setQ, placeholder, onExport }: { q: string; setQ: (v: string) => void; placeholder: string; onExport: () => void }) {
  return (
    <div className="flex flex-wrap items-center gap-2 mb-3">
      <label className="relative">
        <Search size={14} className="absolute left-2.5 top-1/2 -translate-y-1/2 text-muted" />
        <input className="input !pl-8 !w-72" placeholder={placeholder} aria-label="Search" value={q} onChange={(e) => setQ(e.target.value)} />
      </label>
      <button className="btn ml-auto" onClick={onExport}>
        <Download size={14} /> Export CSV
      </button>
    </div>
  );
}

function ContactMessages({ canManage }: { canManage: boolean }) {
  const [status, setStatus] = useState<ContactStatus>('new');
  const [q, setQ] = useState('');
  const dq = useDebounced(q.trim());
  const [selected, setSelected] = useState<ContactLead | null>(null);
  const params = new URLSearchParams();
  if (status) params.set('status', status);
  if (dq) params.set('q', dq);
  const { data, isLoading, isError, fetchNextPage, hasNextPage, isFetchingNextPage } = useLeads<ContactLead>('/admin/leads/contacts', params);
  const rows = data?.pages.flatMap((p) => p.items) ?? [];
  const counts = data?.pages[0]?.counts ?? {};
  const tabs = CONTACT_STATUSES.map((s) => ({ ...s, label: s.id && counts[s.id] !== undefined ? `${s.label} (${counts[s.id]})` : s.label }));

  return (
    <>
      <div className="mb-3"><Tabs value={status} onChange={setStatus} options={tabs} /></div>
      <Toolbar q={q} setQ={setQ} placeholder="Name, email or words in the message"
        onExport={() => downloadAuthed(api, `/admin/leads/contacts/export.csv?${params}`, `spotto-contact-messages${status ? '-' + status : ''}.csv`).catch((e) => window.alert(errorMessage(e, 'Couldn’t download the file. Please try again.')))} />
      {isError && <p className="text-rose-600 text-[13px] font-semibold mb-2">Couldn’t load contact messages. Try again.</p>}
      <div className="panel overflow-hidden">
        <DataTable
          loading={isLoading}
          rows={rows}
          rowKey={(c) => c.id}
          onRowClick={setSelected}
          empty={<EmptyState icon={<Inbox size={30} />} title="No messages here" body="Try another status or search." />}
          columns={[
            { key: 'when', header: 'Received', render: (c) => <span className="whitespace-nowrap font-semibold">{formatLocalDateTime(c.createdAt)}</span> },
            {
              key: 'from', header: 'From', render: (c) => (
                <span>
                  <span className="block font-semibold">{c.name || c.email}</span>
                  {c.name && <span className="block text-[12px] text-muted">{c.email}</span>}
                </span>
              ),
            },
            { key: 'msg', header: 'Message', render: (c) => <span className="text-[13px] line-clamp-2 max-w-[420px]">{c.message}</span> },
            { key: 'status', header: 'Status', render: (c) => <Pill value={c.status} /> },
          ]}
        />
      </div>
      {hasNextPage && (
        <div className="mt-3 text-center">
          <button className="btn" disabled={isFetchingNextPage} onClick={() => fetchNextPage()}>{isFetchingNextPage ? 'Loading…' : 'Load more'}</button>
        </div>
      )}
      {selected && <ContactDrawer lead={selected} canManage={canManage} onClose={() => setSelected(null)} />}
    </>
  );
}

function ContactDrawer({ lead, canManage, onClose }: { lead: ContactLead; canManage: boolean; onClose: () => void }) {
  const qc = useQueryClient();
  const [status, setStatus] = useState(lead.status);
  const [note, setNote] = useState(lead.note ?? '');
  const save = useMutation({
    mutationFn: () => api.put(`/admin/leads/contacts/${lead.id}`, { status, note }),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['admin-leads'] });
      onClose();
    },
  });
  const changed = status !== lead.status || note.trim() !== (lead.note ?? '');

  return (
    <Drawer
      open
      onClose={onClose}
      width={560}
      title={lead.name || lead.email}
      subtitle={<span className="inline-flex items-center gap-2">{lead.email} <Pill value={lead.status} /></span>}
      footer={canManage ? (
        <div className="flex flex-col gap-2 w-full">
          {save.isError && <p className="text-[12px] text-rose-600 font-semibold">{errorMessage(save.error)}</p>}
          <div className="flex items-center gap-2">
            <select className="input !w-auto" value={status} aria-label="Status" onChange={(e) => setStatus(e.target.value as ContactLead['status'])}>
              <option value="new">New</option>
              <option value="replied">Replied</option>
              <option value="closed">Closed</option>
            </select>
            <button className="btn btn-primary ml-auto" disabled={!changed || save.isPending} onClick={() => save.mutate()}>
              {save.isPending ? 'Saving…' : 'Save'}
            </button>
          </div>
        </div>
      ) : undefined}
    >
      <DetailList rows={[
        ['Received', formatLocalDateTime(lead.createdAt)],
        ['Email', <a key="e" className="underline" href={`mailto:${lead.email}`}>{lead.email}</a>],
        ['They are', lead.who || '—'],
        ['Sent from', lead.source || '—'],
        ['Last change', lead.statusChangedAt ? `${formatLocalDateTime(lead.statusChangedAt)}${lead.statusChangedByEmail ? ' by ' + lead.statusChangedByEmail : ''}` : '—'],
      ]} />
      <p className="mt-4 mb-1 text-[12px] font-extrabold text-muted uppercase">Message</p>
      <p className="whitespace-pre-wrap text-[13.5px] font-medium text-ink panel p-3">{lead.message}</p>
      <p className="mt-4 mb-1 text-[12px] font-extrabold text-muted uppercase">Team note</p>
      {canManage ? (
        <textarea className="input w-full min-h-[80px]" maxLength={1000} value={note} aria-label="Team note"
          placeholder="Optional: what was done, who is handling it" onChange={(e) => setNote(e.target.value)} />
      ) : (
        <p className="text-[13px] font-medium text-ink">{lead.note || '—'}</p>
      )}
    </Drawer>
  );
}

function Subscribers({ canManage }: { canManage: boolean }) {
  const [state, setState] = useState<SubscriberState>('');
  const [q, setQ] = useState('');
  const dq = useDebounced(q.trim());
  const [selected, setSelected] = useState<NewsletterLead | null>(null);
  const params = new URLSearchParams();
  if (state) params.set('status', state);
  if (dq) params.set('q', dq);
  const { data, isLoading, isError, fetchNextPage, hasNextPage, isFetchingNextPage } = useLeads<NewsletterLead>('/admin/leads/newsletter', params);
  const rows = data?.pages.flatMap((p) => p.items) ?? [];
  const counts = data?.pages[0]?.counts ?? {};
  const tabs = SUBSCRIBER_STATES.map((s) => ({ ...s, label: s.id && counts[s.id] !== undefined ? `${s.label} (${counts[s.id]})` : s.label }));

  return (
    <>
      <div className="mb-3"><Tabs value={state} onChange={setState} options={tabs} /></div>
      <Toolbar q={q} setQ={setQ} placeholder="Email, or part of it"
        onExport={() => downloadAuthed(api, `/admin/leads/newsletter/export.csv?${params}`, `spotto-newsletter${state ? '-' + state : ''}.csv`).catch((e) => window.alert(errorMessage(e, 'Couldn’t download the file. Please try again.')))} />
      <p className="text-[12px] text-muted font-semibold mb-2">
        Confirmed means the person clicked the confirmation link in their sign-up email; unconfirmed means they haven’t (yet).
      </p>
      {isError && <p className="text-rose-600 text-[13px] font-semibold mb-2">Couldn’t load subscribers. Try again.</p>}
      <div className="panel overflow-hidden">
        <DataTable
          loading={isLoading}
          rows={rows}
          rowKey={(n) => n.id}
          onRowClick={setSelected}
          empty={<EmptyState icon={<Mail size={30} />} title="No subscribers here" body="Try another state or search." />}
          columns={[
            { key: 'when', header: 'Signed up', render: (n) => <span className="whitespace-nowrap font-semibold">{formatLocalDateTime(n.createdAt)}</span> },
            { key: 'email', header: 'Email', render: (n) => <span className="font-medium">{n.email}</span> },
            { key: 'source', header: 'From', render: (n) => <span className="text-[12px] text-muted">{n.source || '—'}</span> },
            { key: 'state', header: 'State', render: (n) => <Pill value={n.state} /> },
          ]}
        />
      </div>
      {hasNextPage && (
        <div className="mt-3 text-center">
          <button className="btn" disabled={isFetchingNextPage} onClick={() => fetchNextPage()}>{isFetchingNextPage ? 'Loading…' : 'Load more'}</button>
        </div>
      )}
      {selected && <SubscriberDrawer lead={selected} canManage={canManage} onClose={() => setSelected(null)} />}
    </>
  );
}

function SubscriberDrawer({ lead, canManage, onClose }: { lead: NewsletterLead; canManage: boolean; onClose: () => void }) {
  const qc = useQueryClient();
  const [confirm, dialog] = useConfirm();
  const unsubscribe = useMutation({
    mutationFn: () => api.post(`/admin/leads/newsletter/${lead.id}/unsubscribe`),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['admin-leads'] });
      onClose();
    },
  });

  return (
    <Drawer
      open
      onClose={onClose}
      title={lead.email}
      subtitle={<Pill value={lead.state} />}
      footer={canManage && lead.state !== 'unsubscribed' ? (
        <div className="flex flex-col gap-1 w-full">
          {unsubscribe.isError && <p className="text-[12px] text-rose-600 font-semibold">{errorMessage(unsubscribe.error)}</p>}
          <div>
            <button className="btn" disabled={unsubscribe.isPending} onClick={async () => {
              const ok = await confirm({
                title: `Unsubscribe ${lead.email}?`,
                body: 'They get no more newsletters. Use this when someone asks to be taken off the list. If they sign up again on the website, they are subscribed again.',
                confirmLabel: 'Unsubscribe',
                tone: 'danger',
              });
              if (ok) unsubscribe.mutate();
            }}>
              Unsubscribe
            </button>
          </div>
        </div>
      ) : undefined}
    >
      <DetailList rows={[
        ['Signed up', formatLocalDateTime(lead.createdAt)],
        ['Signed up from', lead.source || '—'],
        ['Confirmed', lead.confirmedAt ? formatLocalDateTime(lead.confirmedAt) : 'Not yet'],
        ['Unsubscribed', lead.unsubscribedAt ? `${formatLocalDateTime(lead.unsubscribedAt)}${lead.unsubscribeSource === 'admin' ? ' (by an admin)' : ''}` : '—'],
      ]} />
      {dialog}
    </Drawer>
  );
}
