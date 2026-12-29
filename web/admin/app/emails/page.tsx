'use client';

// Every email the platform sent: search, read one as it was sent, resend,
// export; plus the suppression list (addresses we no longer email after a
// hard bounce, a spam complaint or an admin's block). Needs email.view;
// resending and changing the list need email.manage. Security emails
// (reset and setup links, PINs) are never shown or resent. The Templates
// tab (templates.tsx) edits the emails' wording; it needs email.view to
// look and email.templates to change.

import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Ban, Download, Mail, RotateCcw, Search } from 'lucide-react';
import { useEffect, useState } from 'react';

import {
  DataTable, DetailList, Drawer, EmptyState, StatusPill, downloadAuthed, formatLocalDateTime, statusLabel, useConfirm, errorMessage,
} from '@spotto/shared';
import Shell, { hasAdminPerm, useMe } from '../../components/shell';
import { api } from '../../lib/api';
import { PageHeader, Tabs, colomboDay } from '../../lib/money-ui';
import EmailTemplates from './templates';
import EmailHealth, { EmailHealthBanner } from './health';

type EmailMessage = {
  id: string;
  key: string;
  category: 'security' | 'transactional' | 'notification';
  to: string;
  toUserId?: string;
  subject: string;
  html?: string;
  text?: string;
  status: string;
  provider: string;
  providerMessageId?: string;
  error?: string;
  detail?: string;
  attempts: number;
  createdAt: string;
  sentAt?: string;
  deliveredAt?: string;
  updatedAt: string;
  bodiesClearedAt?: string;
};
type EmailPage = { items: EmailMessage[]; next?: string; counts?: Record<string, number> };
type EmailDetail = { email: EmailMessage; bodyHidden: boolean; bodyRemoved: boolean; suppressed?: string; resendBlocked?: string };
type EmailKind = { key: string; category: string; audience: string; about: string };
type SuppressedAddress = { address: string; reason: string; source: string; detail?: string; createdBy?: string; createdByEmail?: string; createdAt: string };

const STATUSES = [
  { id: '', label: 'All' },
  { id: 'queued', label: 'Queued' },
  { id: 'sent', label: 'Sent' },
  { id: 'delivered', label: 'Delivered' },
  { id: 'delivery_delayed', label: 'Delayed' },
  { id: 'bounced', label: 'Bounced' },
  { id: 'complained', label: 'Spam' },
  { id: 'failed', label: 'Failed' },
  { id: 'suppressed', label: 'Blocked' },
  { id: 'skipped', label: 'No provider' },
] as const;
type StatusFilter = (typeof STATUSES)[number]['id'];

const REASONS: Record<string, string> = {
  hard_bounce: 'Hard bounce',
  complaint: 'Marked as spam',
  manual: 'Blocked by an admin',
};

const PROBLEM_STATUSES = ['bounced', 'complained', 'failed'];

export default function EmailsPage() {
  const { data: me } = useMe();
  const [tab, setTab] = useState<'log' | 'health' | 'suppressions' | 'templates'>('log');
  // Alert emails and the dashboard tile link to ?tab=health.
  useEffect(() => { if (new URLSearchParams(window.location.search).get('tab') === 'health') setTab('health'); }, []);
  const allowed = hasAdminPerm(me, ['email.view', 'email.manage', 'email.templates']);
  const canSeeLog = hasAdminPerm(me, ['email.view', 'email.manage']);
  const shown = canSeeLog ? tab : 'templates';

  if (me && !allowed) {
    return (
      <Shell>
        <div className="panel p-8 text-center text-muted font-semibold">
          You need the email.view permission to see emails. Ask a super-admin for access.
        </div>
      </Shell>
    );
  }

  return (
    <Shell>
      <PageHeader
        title="Emails"
        sub="Every email the platform sent, and whether it arrived. Times are Sri Lankan time. Security emails (reset links, setup links, PINs) are listed but never shown or resent."
      />
      <EmailHealthBanner enabled={canSeeLog} />
      <div className="mb-3">
        <Tabs value={shown} onChange={setTab} options={[
          ...(canSeeLog ? [{ id: 'log' as const, label: 'Email log' }, { id: 'health' as const, label: 'Health' }, { id: 'suppressions' as const, label: 'Suppression list' }] : []),
          { id: 'templates' as const, label: 'Templates' },
        ]} />
      </div>
      {shown === 'templates' ? <EmailTemplates canEdit={hasAdminPerm(me, 'email.templates')} />
        : shown === 'health' ? <EmailHealth />
        : shown === 'log' ? <EmailLog canManage={hasAdminPerm(me, 'email.manage')} /> : <Suppressions canManage={hasAdminPerm(me, 'email.manage')} />}
    </Shell>
  );
}

function EmailLog({ canManage }: { canManage: boolean }) {
  const [status, setStatus] = useState<StatusFilter>('');
  const [key, setKey] = useState('');
  const [to, setTo] = useState('');
  const [from, setFrom] = useState(colomboDay(-7));
  const [until, setUntil] = useState(colomboDay(0));
  const [selected, setSelected] = useState<string | null>(null);

  const { data: catalog = [] } = useQuery<EmailKind[]>({
    queryKey: ['admin-email-catalog'],
    queryFn: () => api.get<EmailKind[]>('/admin/emails/catalog'),
    staleTime: Infinity,
  });

  const params = new URLSearchParams();
  if (status) params.set('status', status);
  if (key) params.set('key', key);
  if (to.trim()) params.set('to', to.trim());
  if (from) params.set('from', from);
  if (until) params.set('until', until);

  const { data, isLoading, isError, fetchNextPage, hasNextPage, isFetchingNextPage } = useInfiniteQuery({
    queryKey: ['admin-emails', params.toString()],
    initialPageParam: '',
    queryFn: ({ pageParam }) => {
      const q = new URLSearchParams(params);
      if (pageParam) q.set('before', pageParam);
      return api.get<EmailPage>(`/admin/emails?${q}`);
    },
    getNextPageParam: (last) => last.next || undefined,
  });
  const rows = data?.pages.flatMap((p) => p.items) ?? [];
  const counts: Record<string, number> = data?.pages[0]?.counts ?? {};
  const total7d = Object.values(counts).reduce((a, b) => a + b, 0);
  const problems7d = PROBLEM_STATUSES.reduce((a, s) => a + (counts[s] ?? 0), 0);
  const about = (k: string) => catalog.find((c) => c.key === k)?.about ?? k;

  return (
    <>
      {data && (
        <div className="grid grid-cols-2 sm:grid-cols-4 gap-2 mb-3">
          <Stat label="Last 7 days" value={total7d} />
          <Stat label="Delivered" value={counts.delivered ?? 0} />
          <Stat label="Waiting or sent" value={(counts.queued ?? 0) + (counts.sent ?? 0) + (counts.delivery_delayed ?? 0)} />
          <Stat label="Bounced, spam or failed" value={problems7d} warn={problems7d > 0} />
        </div>
      )}
      <div className="flex flex-wrap items-center gap-2 mb-3">
        <Tabs value={status} onChange={setStatus} options={[...STATUSES]} />
      </div>
      <div className="flex flex-wrap items-center gap-2 mb-3">
        <label className="relative">
          <Search size={14} className="absolute left-2.5 top-1/2 -translate-y-1/2 text-muted" />
          <input className="input !pl-8 !w-64" placeholder="Recipient, or part of it" aria-label="Recipient"
            value={to} onChange={(e) => setTo(e.target.value)} />
        </label>
        <select className="input !w-auto" value={key} onChange={(e) => setKey(e.target.value)} aria-label="Email type">
          <option value="">Every email type</option>
          {catalog.map((c) => <option key={c.key} value={c.key}>{c.about}</option>)}
        </select>
        <input type="date" className="input !w-auto" value={from} onChange={(e) => setFrom(e.target.value)} aria-label="From" />
        <input type="date" className="input !w-auto" value={until} onChange={(e) => setUntil(e.target.value)} aria-label="Until" />
        <button className="btn ml-auto" onClick={() => downloadAuthed(api, `/admin/emails/export.csv?${params}`, `spotto-emails-${from || 'all'}.csv`).catch((e) => window.alert(errorMessage(e, 'Couldn’t download the file. Please try again.')))}>
          <Download size={14} /> Export CSV
        </button>
      </div>
      {isError && <p className="text-rose-600 text-[13px] font-semibold mb-2">Couldn’t load emails. Try again, or check you have the email.view permission.</p>}
      <div className="panel overflow-hidden">
        <DataTable
          loading={isLoading}
          rows={rows}
          rowKey={(m) => m.id}
          onRowClick={(m) => setSelected(m.id)}
          empty={<EmptyState icon={<Mail size={30} />} title="No emails match" body="Try another status, type or date range." />}
          columns={[
            { key: 'when', header: 'Created', render: (m) => <span className="whitespace-nowrap font-semibold">{formatLocalDateTime(m.createdAt)}</span> },
            { key: 'to', header: 'To', render: (m) => <span className="font-medium">{m.to}</span> },
            {
              key: 'what', header: 'Email', render: (m) => (
                <span>
                  <span className="block font-semibold">{m.subject}</span>
                  <span className="block text-[12px] text-muted">{about(m.key)}</span>
                </span>
              ),
            },
            { key: 'status', header: 'Status', render: (m) => <StatusPill status={m.status} /> },
            { key: 'why', header: '', render: (m) => <span className="text-[12px] text-muted line-clamp-2 max-w-[260px]">{m.detail || m.error}</span> },
          ]}
        />
      </div>
      {hasNextPage && (
        <div className="mt-3 text-center">
          <button className="btn" disabled={isFetchingNextPage} onClick={() => fetchNextPage()}>
            {isFetchingNextPage ? 'Loading…' : 'Load older emails'}
          </button>
        </div>
      )}
      {selected && <EmailDrawer id={selected} canManage={canManage} about={about} onClose={() => setSelected(null)} onOpen={setSelected} />}
    </>
  );
}

function Stat({ label, value, warn }: { label: string; value: number; warn?: boolean }) {
  return (
    <div className="panel px-4 py-3">
      <p className="text-[11px] font-bold uppercase text-muted">{label}</p>
      <p className={`text-[20px] font-extrabold tabular-nums ${warn ? 'text-rose-600' : 'text-ink'}`}>{value.toLocaleString()}</p>
    </div>
  );
}

function EmailDrawer({ id, canManage, about, onClose, onOpen }: {
  id: string; canManage: boolean; about: (key: string) => string; onClose: () => void; onOpen: (id: string) => void;
}) {
  const qc = useQueryClient();
  const [confirm, dialog] = useConfirm();
  const [view, setView] = useState<'html' | 'text'>('html');
  const { data, isError } = useQuery<EmailDetail>({
    queryKey: ['admin-email', id],
    queryFn: () => api.get<EmailDetail>(`/admin/emails/${id}`),
  });
  const resend = useMutation({
    mutationFn: () => api.post<{ id: string }>(`/admin/emails/${id}/resend`),
    onSuccess: (res) => {
      qc.invalidateQueries({ queryKey: ['admin-emails'] });
      onOpen(res.id);
    },
  });
  const m = data?.email;

  return (
    <Drawer
      open
      onClose={onClose}
      width={680}
      title={m ? m.subject : 'Email'}
      subtitle={m ? <span className="inline-flex items-center gap-2">{m.to} <StatusPill status={m.status} /></span> : undefined}
      footer={m && canManage ? (
        <div className="flex flex-col gap-1 w-full">
          {data?.resendBlocked && <p className="text-[12px] text-muted font-semibold">{data.resendBlocked}</p>}
          {resend.isError && <p className="text-[12px] text-rose-600 font-semibold">{errorMessage(resend.error)}</p>}
          <div>
            <button className="btn" disabled={!!data?.resendBlocked || resend.isPending} onClick={async () => {
              const ok = await confirm({
                title: `Resend this email to ${m.to}?`,
                body: 'The same email goes out again as a new message. Use this when the person says they never got it.',
                confirmLabel: 'Resend email',
              });
              if (ok) resend.mutate();
            }}>
              <RotateCcw size={14} /> Resend email
            </button>
          </div>
        </div>
      ) : undefined}
    >
      {dialog}
      {isError && <p className="text-rose-600 text-[13px] font-semibold">Couldn’t load this email.</p>}
      {!m ? <div className="h-24 rounded-lg bg-black/5 animate-pulse" /> : (
        <>
          <DetailList rows={[
            ['Type', `${about(m.key)} (${m.category})`],
            ['To', m.to],
            ['Status', statusLabel(m.status)],
            ['Created', formatLocalDateTime(m.createdAt)],
            ...(m.sentAt ? [['Sent', formatLocalDateTime(m.sentAt)] as [string, string]] : []),
            ...(m.deliveredAt ? [['Delivered', formatLocalDateTime(m.deliveredAt)] as [string, string]] : []),
            ['Attempts', String(m.attempts)],
            ['Provider', m.provider ? `${m.provider}${m.providerMessageId ? ` · ${m.providerMessageId}` : ''}` : '—'],
            ...(m.detail ? [['What happened', m.detail] as [string, string]] : []),
            ...(m.error ? [['Last error', m.error] as [string, string]] : []),
            ...(data.suppressed ? [['Address', `On the suppression list: ${REASONS[data.suppressed] ?? data.suppressed}`] as [string, string]] : []),
          ]} />
          <h4 className="mt-5 mb-2 text-[12px] font-bold uppercase text-muted">Message</h4>
          {data.bodyHidden ? (
            <p className="text-[13px] text-muted font-semibold">Security emails hold one-time links or codes, so their content is never shown here.</p>
          ) : data.bodyRemoved ? (
            <p className="text-[13px] text-muted font-semibold">The content was removed after 30 days. The details above are kept for a year.</p>
          ) : (
            <>
              <div className="mb-2">
                <Tabs value={view} onChange={setView} options={[{ id: 'html', label: 'As sent' }, { id: 'text', label: 'Plain text' }]} />
              </div>
              {view === 'html' ? (
                // No scripts, no forms, no same-origin access: the email is shown, never run.
                <iframe title="Email as sent" sandbox="" referrerPolicy="no-referrer" srcDoc={m.html || ''}
                  className="w-full h-[520px] rounded-lg border border-line bg-white" />
              ) : (
                <pre className="whitespace-pre-wrap text-[13px] font-mono rounded-lg border border-line p-3">{m.text}</pre>
              )}
            </>
          )}
        </>
      )}
    </Drawer>
  );
}

function Suppressions({ canManage }: { canManage: boolean }) {
  const qc = useQueryClient();
  const [confirm, dialog] = useConfirm();
  const [q, setQ] = useState('');
  const [address, setAddress] = useState('');
  const [note, setNote] = useState('');
  const { data = [], isLoading, isError } = useQuery<SuppressedAddress[]>({
    queryKey: ['admin-email-suppressions', q.trim()],
    queryFn: () => api.get<SuppressedAddress[]>(`/admin/email-suppressions?q=${encodeURIComponent(q.trim())}`),
  });
  const refresh = () => qc.invalidateQueries({ queryKey: ['admin-email-suppressions'] });
  const add = useMutation({
    mutationFn: () => api.post('/admin/email-suppressions', { address: address.trim(), note: note.trim() }),
    onSuccess: () => { setAddress(''); setNote(''); refresh(); },
  });
  const remove = useMutation({
    mutationFn: (v: { address: string; reason: string }) => api.post('/admin/email-suppressions/remove', v),
    onSuccess: refresh,
  });

  return (
    <>
      {dialog}
      <p className="text-[13px] text-muted font-medium mb-3 max-w-3xl">
        We stop emailing an address after a hard bounce (the mailbox doesn’t exist) or a spam complaint, so the sending domain keeps a good name.
        A spam complaint still lets security emails through. Remove an address only when the person has fixed their mailbox or asked to hear from us again.
      </p>
      {canManage && (
        <form className="panel p-3 mb-3 flex flex-wrap items-end gap-2" onSubmit={(e) => { e.preventDefault(); if (address.trim()) add.mutate(); }}>
          <label className="flex flex-col gap-1">
            <span className="text-[12px] font-extrabold text-muted">Block an address</span>
            <input className="input !w-64" type="email" placeholder="name@example.com" value={address} onChange={(e) => setAddress(e.target.value)} />
          </label>
          <label className="flex flex-col gap-1 grow min-w-[200px]">
            <span className="text-[12px] font-extrabold text-muted">Note (kept in the audit log)</span>
            <input className="input" value={note} maxLength={500} onChange={(e) => setNote(e.target.value)} />
          </label>
          <button className="btn" type="submit" disabled={!address.trim() || add.isPending}><Ban size={14} /> Block address</button>
          {add.isError && <p className="w-full text-[12px] text-rose-600 font-semibold">{errorMessage(add.error)}</p>}
        </form>
      )}
      <div className="flex flex-wrap items-center gap-2 mb-3">
        <label className="relative">
          <Search size={14} className="absolute left-2.5 top-1/2 -translate-y-1/2 text-muted" />
          <input className="input !pl-8 !w-64" placeholder="Search addresses" aria-label="Search addresses" value={q} onChange={(e) => setQ(e.target.value)} />
        </label>
      </div>
      {isError && <p className="text-rose-600 text-[13px] font-semibold mb-2">Couldn’t load the suppression list.</p>}
      {remove.isError && <p className="text-rose-600 text-[13px] font-semibold mb-2">{errorMessage(remove.error)}</p>}
      <div className="panel overflow-hidden">
        <DataTable
          loading={isLoading}
          rows={data}
          rowKey={(a) => a.address}
          empty={<EmptyState icon={<Ban size={30} />} title="No blocked addresses" body="Addresses show up here after a hard bounce, a spam complaint or an admin’s block." />}
          columns={[
            { key: 'address', header: 'Address', render: (a) => <span className="font-semibold">{a.address}</span> },
            { key: 'reason', header: 'Why', render: (a) => REASONS[a.reason] ?? a.reason },
            { key: 'detail', header: 'Detail', render: (a) => <span className="text-[12px] text-muted line-clamp-2 max-w-[280px]">{a.detail || (a.createdByEmail ? `By ${a.createdByEmail}` : a.source)}</span> },
            { key: 'when', header: 'Since', render: (a) => <span className="whitespace-nowrap">{formatLocalDateTime(a.createdAt)}</span> },
            ...(canManage ? [{
              key: 'actions', header: '', align: 'right' as const, render: (a: SuppressedAddress) => (
                <button className="btn" disabled={remove.isPending} onClick={async () => {
                  const reason = await confirm({
                    title: `Email ${a.address} again?`,
                    body: a.reason === 'complaint'
                      ? 'This person marked one of our emails as spam. Only remove it if they asked to hear from us again.'
                      : 'Only remove it if the person has fixed their mailbox. Another hard bounce puts it straight back.',
                    reasonLabel: 'Why (kept in the audit log)', confirmLabel: 'Remove from list', tone: 'danger',
                  });
                  if (typeof reason === 'string') remove.mutate({ address: a.address, reason });
                }}>
                  Remove
                </button>
              ),
            }] : []),
          ]}
        />
      </div>
    </>
  );
}
