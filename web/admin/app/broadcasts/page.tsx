'use client';

// Email broadcast composer: write an announcement or newsletter from the
// email template blocks, pick an opt-in audience, preview it, send a test
// to yourself, then send now or at a set time. Each broadcast shows its
// delivery and unsubscribe numbers. Server side is
// server/internal/http/email_broadcasts.go.

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { CalendarClock, Mail, Send, X } from 'lucide-react';
import { useEffect, useState } from 'react';

import Shell, { hasAdminPerm, useMe } from '../../components/shell';
import { InlineErrorBanner } from '../../components/route-status';
import { api } from '../../lib/api';
import { StackTable } from '@spotto/shared';

type Kind = 'travellers' | 'vendors' | 'newsletter';
type Status = 'draft' | 'scheduled' | 'sending' | 'sent' | 'stopped' | 'cancelled';

interface Audience {
  kind: Kind;
  areas?: string[];
  countries?: string[];
  interests?: string[];
  lastActiveDays?: number;
  plans?: string[];
  categories?: string[];
  statuses?: string[];
}

interface Stats {
  waiting: number;
  sent: number;
  delivered: number;
  bounced: number;
  complained: number;
  failed: number;
  notSent: number;
  unsubscribed: number;
}

interface Broadcast {
  id: string;
  subject: string;
  preheader: string;
  title: string;
  body: string;
  buttonLabel: string;
  buttonUrl: string;
  note: string;
  audience: Audience;
  status: Status;
  scheduledAt?: string;
  startedAt?: string;
  finishedAt?: string;
  recipients: number;
  error?: string;
  createdByName?: string;
  createdAt: string;
  stats: Stats;
}

interface ListResponse {
  broadcasts: Broadcast[];
  configured: boolean;
  blocker: string;
  perMinute: number;
  maxScheduleDays: number;
  limits: Record<'subject' | 'preheader' | 'title' | 'body' | 'buttonLabel' | 'note', number>;
}

interface Option { value: string; label: string; count: number }
type Options = Record<'areas' | 'countries' | 'interests' | 'plans' | 'categories' | 'statuses', Option[]>;

type Draft = Omit<Broadcast, 'id' | 'status' | 'scheduledAt' | 'startedAt' | 'finishedAt' | 'recipients' | 'error' | 'createdByName' | 'createdAt' | 'stats'>;

const EMPTY: Draft = {
  subject: '', preheader: '', title: '', body: '', buttonLabel: '', buttonUrl: '', note: '',
  audience: { kind: 'travellers' },
};

const KIND_LABEL: Record<Kind, string> = {
  travellers: 'Travellers with News and offers on',
  vendors: 'Vendor owners with Growth tips on',
  newsletter: 'Confirmed newsletter subscribers',
};

const STATUS_STYLE: Record<Status, { label: string; color: string }> = {
  draft: { label: 'Draft', color: 'var(--muted)' },
  scheduled: { label: 'Scheduled', color: '#0284c7' },
  sending: { label: 'Sending', color: '#d97706' },
  sent: { label: 'Sent', color: '#16a34a' },
  stopped: { label: 'Stopped', color: 'var(--danger)' },
  cancelled: { label: 'Cancelled', color: 'var(--muted)' },
};

function audienceText(a: Audience, opts?: Options) {
  const parts: string[] = [];
  const names = (key: keyof Options, vals: string[]) =>
    vals.map((v) => opts?.[key]?.find((o) => o.value === v)?.label ?? v).join(', ');
  if (a.areas?.length) parts.push(`trip to ${names('areas', a.areas)}`);
  if (a.countries?.length) parts.push(`from ${a.countries.join(', ')}`);
  if (a.interests?.length) parts.push(`into ${a.interests.join(', ')}`);
  if (a.lastActiveDays) parts.push(`active in ${a.lastActiveDays} days`);
  if (a.plans?.length) parts.push(`on ${a.plans.join(', ')}`);
  if (a.categories?.length) parts.push(names('categories', a.categories));
  if (a.kind === 'vendors') parts.push(a.statuses?.length ? a.statuses.join(', ') : 'approved');
  return KIND_LABEL[a.kind] + (parts.length ? ` · ${parts.join(' · ')}` : '');
}

function pct(n: number, of: number) {
  return of > 0 ? ` (${((n / of) * 100).toFixed(1)}%)` : '';
}

function fmt(ts?: string) {
  return ts ? new Date(ts).toLocaleString() : '';
}

function errText(e: unknown) {
  return e instanceof Error ? e.message : 'Something went wrong. Try again.';
}

export default function BroadcastsPage() {
  return (
    <Shell>
      <Composer />
    </Shell>
  );
}

function Composer() {
  const qc = useQueryClient();
  const { data: me } = useMe();
  const canSend = hasAdminPerm(me, 'email_broadcasts.send');
  const [draft, setDraft] = useState<Draft>(EMPTY);
  const [editingId, setEditingId] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [sendAt, setSendAt] = useState('');
  const [confirming, setConfirming] = useState(false);
  const [debounced, setDebounced] = useState(draft);

  useEffect(() => {
    const t = setTimeout(() => setDebounced(draft), 500);
    return () => clearTimeout(t);
  }, [draft]);

  const list = useQuery<ListResponse>({
    queryKey: ['admin-broadcasts'],
    queryFn: () => api.get<ListResponse>('/admin/email-broadcasts'),
    refetchInterval: (q) => (q.state.data?.broadcasts.some((b) => b.status === 'sending' || b.stats.waiting > 0) ? 5000 : false),
  });
  const options = useQuery<Options>({
    queryKey: ['admin-broadcast-options'],
    queryFn: () => api.get<Options>('/admin/email-broadcasts/options'),
  });
  const limits = list.data?.limits;
  const configured = list.data?.configured ?? true;

  const audienceKey = JSON.stringify(debounced.audience);
  const size = useQuery<{ recipients: number }>({
    queryKey: ['admin-broadcast-audience', audienceKey],
    queryFn: () => api.post('/admin/email-broadcasts/audience', debounced.audience),
  });
  const preview = useQuery<{ subject: string; html: string }>({
    queryKey: ['admin-broadcast-preview', JSON.stringify(debounced)],
    queryFn: () => api.post('/admin/email-broadcasts/preview', debounced),
    enabled: debounced.subject.trim() !== '' && debounced.body.trim() !== '',
    retry: false,
  });

  useEffect(() => setConfirming(false), [audienceKey, editingId]);

  const done = (msg: string) => {
    setError(null);
    setNotice(msg);
    qc.invalidateQueries({ queryKey: ['admin-broadcasts'] });
  };

  const save = useMutation({
    mutationFn: () =>
      editingId
        ? api.put<Broadcast>(`/admin/email-broadcasts/${editingId}`, draft)
        : api.post<Broadcast>('/admin/email-broadcasts', draft),
    onSuccess: (b) => {
      setEditingId(b.id);
      done('Draft saved. Send yourself a test before it goes out.');
    },
    onError: (e) => setError(errText(e)),
  });
  const test = useMutation({
    mutationFn: () => api.post<{ sentTo: string }>(`/admin/email-broadcasts/${editingId}/test`, {}),
    onSuccess: (r) => done(`Test sent to ${r.sentTo}.`),
    onError: (e) => setError(errText(e)),
  });
  const send = useMutation({
    mutationFn: () => api.post<Broadcast>(`/admin/email-broadcasts/${editingId}/send`, { confirm: true }),
    onSuccess: (b) => {
      reset();
      done(`Sending to ${b.recipients.toLocaleString()} people. The numbers below update as it goes.`);
    },
    onError: (e) => setError(errText(e)),
  });
  const schedule = useMutation({
    mutationFn: () => api.post(`/admin/email-broadcasts/${editingId}/schedule`, { sendAt: new Date(sendAt).toISOString() }),
    onSuccess: () => {
      reset();
      done('Scheduled. You can unschedule it from the list until it goes out.');
    },
    onError: (e) => setError(errText(e)),
  });
  const cancel = useMutation({
    mutationFn: (id: string) => api.post<Broadcast>(`/admin/email-broadcasts/${id}/cancel`, {}),
    onSuccess: (b) => done(
      b.status === 'draft' ? 'Unscheduled. It is a draft again.' : b.status === 'stopped' ? 'Stopped. Nobody else will get it.' : 'Draft cancelled.',
    ),
    onError: (e) => setError(errText(e)),
  });

  function reset() {
    setDraft(EMPTY);
    setEditingId(null);
    setSendAt('');
    setConfirming(false);
  }

  function edit(b: Broadcast) {
    setDraft({
      subject: b.subject, preheader: b.preheader, title: b.title, body: b.body,
      buttonLabel: b.buttonLabel, buttonUrl: b.buttonUrl, note: b.note, audience: b.audience,
    });
    setEditingId(b.id);
    setNotice(null);
    setError(null);
  }

  const set = (patch: Partial<Draft>) => {
    setDraft((d) => ({ ...d, ...patch }));
    setNotice(null);
  };
  const setAud = (patch: Partial<Audience>) => set({ audience: { ...draft.audience, ...patch } });
  const field = (key: keyof Omit<Draft, 'audience'>, label: string, opts: { rows?: number; placeholder?: string } = {}) => {
    const max = limits?.[key as keyof ListResponse['limits']];
    const value = draft[key];
    return (
      <label className="block">
        <span className="text-[12.5px] font-semibold text-muted">{label}{max ? ` (${value.length}/${max})` : ''}</span>
        {opts.rows ? (
          <textarea className="input mt-1" rows={opts.rows} maxLength={max} placeholder={opts.placeholder} value={value} onChange={(e) => set({ [key]: e.target.value })} />
        ) : (
          <input className="input mt-1" maxLength={max} placeholder={opts.placeholder} value={value} onChange={(e) => set({ [key]: e.target.value })} />
        )}
      </label>
    );
  };
  const opt = options.data;
  const a = draft.audience;

  return (
    <div className="space-y-4 max-w-6xl">
      <div className="flex items-center gap-2">
        <Mail size={18} />
        <h1 className="font-bold text-lg">Email broadcasts</h1>
      </div>
      {!configured && list.data?.blocker && <InlineErrorBanner message={list.data.blocker} />}
      {list.isError && <InlineErrorBanner message={errText(list.error)} />}

      {canSend && (
        <div className="panel p-5 grid gap-5 lg:grid-cols-[1fr_420px]">
          <div className="space-y-3">
            <h2 className="font-bold text-[15px]">{editingId ? 'Edit draft' : 'New broadcast'}</h2>
            {field('subject', 'Subject')}
            {field('preheader', 'Inbox preview (optional)')}
            {field('title', 'Heading (optional, the subject if empty)')}
            {field('body', 'Main text (a blank line starts a new paragraph)', { rows: 7 })}
            <div className="grid gap-3 sm:grid-cols-[180px_1fr]">
              {field('buttonLabel', 'Button label (optional)')}
              {field('buttonUrl', 'Button link', { placeholder: 'https://' })}
            </div>
            {field('note', 'Small print (optional)', { rows: 2 })}

            <fieldset className="space-y-2">
              <legend className="text-[12.5px] font-semibold text-muted">Who gets it</legend>
              <select className="input" value={a.kind} onChange={(e) => set({ audience: { kind: e.target.value as Kind } })}>
                {(Object.keys(KIND_LABEL) as Kind[]).map((k) => <option key={k} value={k}>{KIND_LABEL[k]}</option>)}
              </select>
              {a.kind === 'travellers' && (
                <div className="grid gap-2 sm:grid-cols-2">
                  <MultiPick label="Trip to (any)" options={opt?.areas} value={a.areas} onChange={(areas) => setAud({ areas })} />
                  <MultiPick label="Home country (any)" options={opt?.countries} value={a.countries} onChange={(countries) => setAud({ countries })} />
                  <MultiPick label="Interests (any of)" options={opt?.interests} value={a.interests} onChange={(interests) => setAud({ interests })} />
                  <label className="block">
                    <span className="text-[12px] font-semibold text-muted">Last active</span>
                    <select className="input mt-1" value={a.lastActiveDays ?? 0} onChange={(e) => setAud({ lastActiveDays: Number(e.target.value) })}>
                      <option value={0}>Any time</option>
                      <option value={7}>In the last 7 days</option>
                      <option value={30}>In the last 30 days</option>
                      <option value={90}>In the last 90 days</option>
                    </select>
                  </label>
                </div>
              )}
              {a.kind === 'vendors' && (
                <div className="grid gap-2 sm:grid-cols-3">
                  <MultiPick label="Plan (any)" options={opt?.plans} value={a.plans} onChange={(plans) => setAud({ plans })} />
                  <MultiPick label="Category (any)" options={opt?.categories} value={a.categories} onChange={(categories) => setAud({ categories })} />
                  <MultiPick label="Status (approved if none)" options={opt?.statuses} value={a.statuses} onChange={(statuses) => setAud({ statuses })} />
                </div>
              )}
              <p className="text-[12.5px] text-muted font-semibold">
                {size.isError ? errText(size.error) : size.data ? `Reaches ${size.data.recipients.toLocaleString()} people right now.` : 'Counting…'}
                {' '}Only people who opted in are counted; blocked addresses are left out.
              </p>
            </fieldset>

            {error && <p className="text-[13px] font-bold" style={{ color: 'var(--danger)' }}>{error}</p>}
            {notice && <p className="text-[13px] font-semibold" style={{ color: '#16a34a' }}>{notice}</p>}

            <div className="flex flex-wrap gap-2">
              <button className="btn btn-primary" disabled={save.isPending} onClick={() => save.mutate()}>
                {save.isPending ? 'Saving…' : editingId ? 'Save changes' : 'Save draft'}
              </button>
              {editingId && <button className="btn" onClick={reset}>New broadcast</button>}
            </div>

            {editingId && (
              <div className="space-y-3 pt-3 border-t" style={{ borderColor: 'var(--line)' }}>
                <button className="btn" disabled={test.isPending} onClick={() => test.mutate()}>
                  {test.isPending ? 'Sending…' : 'Send me a test'}
                </button>
                <div className="flex flex-wrap gap-2 items-center">
                  <input type="datetime-local" className="input max-w-xs" value={sendAt} onChange={(e) => setSendAt(e.target.value)} />
                  <button className="btn flex items-center gap-1.5" disabled={!sendAt || schedule.isPending || !configured} onClick={() => schedule.mutate()}>
                    <CalendarClock size={14} /> Schedule
                  </button>
                </div>
                {confirming ? (
                  <div className="flex flex-wrap gap-2 items-center">
                    <span className="text-[13px] font-bold">
                      Email {size.data?.recipients.toLocaleString() ?? '?'} people now? This can&apos;t be undone.
                    </span>
                    <button className="btn btn-danger" disabled={send.isPending} onClick={() => send.mutate()}>
                      {send.isPending ? 'Starting…' : 'Yes, send now'}
                    </button>
                    <button className="btn" onClick={() => setConfirming(false)}>Not yet</button>
                  </div>
                ) : (
                  <button className="btn btn-primary flex items-center gap-1.5" disabled={!configured || !size.data?.recipients} onClick={() => setConfirming(true)}>
                    <Send size={14} /> Send now…
                  </button>
                )}
                <p className="text-[12px] text-muted">
                  Save your changes before testing, scheduling or sending; those use the saved draft.
                  {list.data ? ` Emails go out at about ${list.data.perMinute.toLocaleString()} a minute.` : ''}
                </p>
              </div>
            )}
          </div>

          <div>
            <p className="text-[12.5px] font-semibold text-muted mb-2">Preview{preview.data ? `: ${preview.data.subject}` : ''}</p>
            {preview.isError ? (
              <p className="text-[12.5px]" style={{ color: 'var(--danger)' }}>{errText(preview.error)}</p>
            ) : preview.data ? (
              // No scripts, no forms, no same-origin access: the email is shown, never run.
              <iframe title="Broadcast preview" sandbox="" referrerPolicy="no-referrer" srcDoc={preview.data.html}
                className="w-full h-[620px] rounded-lg border border-line bg-white" />
            ) : (
              <p className="text-[12.5px] text-muted">Add a subject and main text to see the email.</p>
            )}
          </div>
        </div>
      )}

      <StackTable className="panel overflow-x-auto">
        <table className="w-full text-[13px]">
          <thead>
            <tr className="text-left text-muted">
              <th className="p-3">Broadcast</th>
              <th className="p-3">Audience</th>
              <th className="p-3">Status</th>
              <th className="p-3">Delivery</th>
              <th className="p-3"></th>
            </tr>
          </thead>
          <tbody>
            {(list.data?.broadcasts ?? []).map((b) => (
              <tr key={b.id} className="border-t align-top" style={{ borderColor: 'var(--line)' }}>
                <td className="p-3 max-w-xs">
                  <p className="font-bold">{b.subject}</p>
                  <p className="text-muted line-clamp-2">{b.body}</p>
                </td>
                <td className="p-3 max-w-xs">{audienceText(b.audience, opt)}</td>
                <td className="p-3">
                  <span className="font-bold" style={{ color: STATUS_STYLE[b.status].color }}>{STATUS_STYLE[b.status].label}</span>
                  <p className="text-muted text-[12px]">
                    {b.status === 'scheduled' ? `for ${fmt(b.scheduledAt)}` : b.finishedAt ? fmt(b.finishedAt) : b.startedAt ? fmt(b.startedAt) : fmt(b.createdAt)}
                  </p>
                  {b.createdByName && <p className="text-muted text-[12px]">by {b.createdByName}</p>}
                  {b.error && <p className="text-[12px]" style={{ color: 'var(--danger)' }}>{b.error}</p>}
                </td>
                <td className="p-3 whitespace-nowrap">
                  {b.recipients > 0 ? (
                    <>
                      <p>{b.recipients.toLocaleString()} recipients</p>
                      {b.stats.waiting > 0 && <p className="text-muted">{b.stats.waiting.toLocaleString()} waiting</p>}
                      <p>{b.stats.sent.toLocaleString()} sent · {b.stats.delivered.toLocaleString()} delivered{pct(b.stats.delivered, b.stats.sent)}</p>
                      {(b.stats.bounced > 0 || b.stats.complained > 0) && (
                        <p style={{ color: 'var(--danger)' }}>
                          {b.stats.bounced.toLocaleString()} bounced{pct(b.stats.bounced, b.stats.sent)} · {b.stats.complained.toLocaleString()} spam reports{pct(b.stats.complained, b.stats.sent)}
                        </p>
                      )}
                      <p className="text-muted">{b.stats.unsubscribed.toLocaleString()} unsubscribed{pct(b.stats.unsubscribed, b.stats.sent)}</p>
                      {(b.stats.failed > 0 || b.stats.notSent > 0) && (
                        <p className="text-muted">{b.stats.failed.toLocaleString()} failed · {b.stats.notSent.toLocaleString()} not sent</p>
                      )}
                    </>
                  ) : (
                    <span className="text-muted">-</span>
                  )}
                </td>
                <td className="p-3 whitespace-nowrap">
                  {canSend && b.status === 'draft' && <button className="btn !py-1 !px-2 text-[12px] mr-1" onClick={() => edit(b)}>Edit</button>}
                  {canSend && (b.status === 'draft' || b.status === 'scheduled' || b.status === 'sending') && (
                    <button className="btn !py-1 !px-2 text-[12px] inline-flex items-center gap-1" disabled={cancel.isPending} onClick={() => cancel.mutate(b.id)}>
                      <X size={12} /> {b.status === 'scheduled' ? 'Unschedule' : b.status === 'sending' ? 'Stop' : 'Cancel'}
                    </button>
                  )}
                </td>
              </tr>
            ))}
            {list.data && list.data.broadcasts.length === 0 && (
              <tr><td className="p-6 text-center text-muted" colSpan={5}>No broadcasts yet. Write one above.</td></tr>
            )}
          </tbody>
        </table>
      </StackTable>
    </div>
  );
}

/** A short scrollable list of checkboxes; nothing ticked means "any". */
function MultiPick({ label, options, value, onChange }: { label: string; options?: Option[]; value?: string[]; onChange: (v: string[]) => void }) {
  const picked = value ?? [];
  const toggle = (v: string) => onChange(picked.includes(v) ? picked.filter((x) => x !== v) : [...picked, v]);
  return (
    <div>
      <span className="text-[12px] font-semibold text-muted">{label}</span>
      <div className="mt-1 max-h-32 overflow-y-auto rounded-lg border p-2 space-y-1" style={{ borderColor: 'var(--line)' }}>
        {(options ?? []).length === 0 && <p className="text-[12px] text-muted">Nothing to pick yet.</p>}
        {(options ?? []).map((o) => (
          <label key={o.value} className="flex items-center gap-1.5 text-[12.5px]">
            <input type="checkbox" checked={picked.includes(o.value)} onChange={() => toggle(o.value)} />
            <span className="truncate">{o.label}</span>
            {o.count > 0 && <span className="text-muted">({o.count.toLocaleString()})</span>}
          </label>
        ))}
      </div>
    </div>
  );
}
