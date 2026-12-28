'use client';

// Push notification composer: write a notification, see who it reaches,
// try it on one phone, then send now or at a set time. Server side is
// server/internal/http/push_campaigns.go.

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Bell, CalendarClock, Send, Smartphone, X } from 'lucide-react';
import { useEffect, useState } from 'react';
import { BRAND_NAME, StackTable } from '@spotto/shared';

import Shell, { hasAdminPerm, useMe } from '../../components/shell';
import { InlineErrorBanner } from '../../components/route-status';
import { api } from '../../lib/api';

type Role = 'traveller' | 'vendor';
type Platform = 'android' | 'ios';
type Status = 'draft' | 'scheduled' | 'sending' | 'sent' | 'cancelled' | 'failed';

interface Audience {
  roles: Role[];
  platforms: Platform[];
  lastActiveDays: number;
}

interface Campaign {
  id: string;
  title: string;
  body: string;
  route: string;
  audience: Audience;
  status: Status;
  scheduledAt?: string;
  startedAt?: string;
  finishedAt?: string;
  recipients: number;
  devices: number;
  sentCount: number;
  failedCount: number;
  removedTokens: number;
  error?: string;
  createdByName?: string;
  createdAt: string;
}

interface ListResponse {
  campaigns: Campaign[];
  configured: boolean;
  limits: { title: number; body: number };
}

const SCREENS: { value: string; label: string }[] = [
  { value: '', label: 'Just open the app' },
  { value: '/t', label: 'Traveller: Discover' },
  { value: '/t/events', label: 'Traveller: Events' },
  { value: '/t/inspiration', label: 'Traveller: Inspiration board' },
  { value: '/t/guide', label: 'Traveller: Local Guide' },
  { value: '/v', label: 'Vendor: Home' },
  { value: '/v/offers', label: 'Vendor: Offers' },
];

const STATUS_STYLE: Record<Status, { label: string; color: string }> = {
  draft: { label: 'Draft', color: 'var(--muted)' },
  scheduled: { label: 'Scheduled', color: '#0284c7' },
  sending: { label: 'Sending', color: '#d97706' },
  sent: { label: 'Sent', color: '#16a34a' },
  cancelled: { label: 'Cancelled', color: 'var(--muted)' },
  failed: { label: 'Failed', color: 'var(--danger)' },
};

const EMPTY: { title: string; body: string; route: string; audience: Audience } = {
  title: '',
  body: '',
  route: '',
  audience: { roles: ['traveller'], platforms: [], lastActiveDays: 0 },
};

function audienceText(a: Audience) {
  const who = a.roles.map((r) => (r === 'traveller' ? 'travellers' : 'vendors')).join(' and ');
  const where = a.platforms.length === 1 ? ` on ${a.platforms[0] === 'ios' ? 'iPhone' : 'Android'}` : '';
  const when = a.lastActiveDays > 0 ? `, active in the last ${a.lastActiveDays} days` : '';
  return `All ${who}${where}${when}`;
}

function fmt(ts?: string) {
  return ts ? new Date(ts).toLocaleString() : '';
}

function errText(e: unknown) {
  return e instanceof Error ? e.message : 'Something went wrong. Try again.';
}

export default function PushPage() {
  return (
    <Shell>
      <PushComposer />
    </Shell>
  );
}

function PushComposer() {
  const qc = useQueryClient();
  const { data: me } = useMe();
  const canSend = hasAdminPerm(me, 'push.send');
  const [draft, setDraft] = useState(EMPTY);
  const [editingId, setEditingId] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [testEmail, setTestEmail] = useState('');
  const [sendAt, setSendAt] = useState('');
  const [confirming, setConfirming] = useState(false);

  const list = useQuery<ListResponse>({
    queryKey: ['admin-push'],
    queryFn: () => api.get<ListResponse>('/admin/push/campaigns'),
    refetchInterval: (q) => (q.state.data?.campaigns.some((c) => c.status === 'sending') ? 3000 : false),
  });
  const limits = list.data?.limits ?? { title: 65, body: 240 };
  const configured = list.data?.configured ?? true;

  const audienceKey = JSON.stringify(draft.audience);
  const size = useQuery<{ users: number; devices: number }>({
    queryKey: ['admin-push-audience', audienceKey],
    queryFn: () => api.post('/admin/push/audience', draft.audience),
    enabled: draft.audience.roles.length > 0,
  });

  useEffect(() => setConfirming(false), [audienceKey, editingId]);

  const refresh = () => qc.invalidateQueries({ queryKey: ['admin-push'] });
  const done = (msg: string) => {
    setError(null);
    setNotice(msg);
    refresh();
  };

  const save = useMutation({
    mutationFn: () =>
      editingId
        ? api.put<Campaign>(`/admin/push/campaigns/${editingId}`, draft)
        : api.post<Campaign>('/admin/push/campaigns', draft),
    onSuccess: (c) => {
      setEditingId(c.id);
      done('Draft saved. Send a test to your own phone before it goes out.');
    },
    onError: (e) => setError(errText(e)),
  });
  const test = useMutation({
    mutationFn: () => api.post<{ devices: number; sent: number; failed: number }>(`/admin/push/campaigns/${editingId}/test`, { email: testEmail }),
    onSuccess: (r) => done(`Test sent to ${r.sent} of ${r.devices} device${r.devices === 1 ? '' : 's'} on that account.`),
    onError: (e) => setError(errText(e)),
  });
  const send = useMutation({
    mutationFn: () => api.post(`/admin/push/campaigns/${editingId}/send`, { confirm: true }),
    onSuccess: () => {
      reset();
      done('Sending now. The counts below update as it goes.');
    },
    onError: (e) => setError(errText(e)),
  });
  const schedule = useMutation({
    mutationFn: () => api.post(`/admin/push/campaigns/${editingId}/schedule`, { sendAt: new Date(sendAt).toISOString() }),
    onSuccess: () => {
      reset();
      done('Scheduled. You can cancel it from the list until it goes out.');
    },
    onError: (e) => setError(errText(e)),
  });
  const cancel = useMutation({
    mutationFn: (id: string) => api.post<Campaign>(`/admin/push/campaigns/${id}/cancel`, {}),
    onSuccess: (c) => done(c.status === 'draft' ? 'Schedule cancelled. It is a draft again.' : 'Draft cancelled.'),
    onError: (e) => setError(errText(e)),
  });

  function reset() {
    setDraft(EMPTY);
    setEditingId(null);
    setSendAt('');
    setConfirming(false);
  }

  function edit(c: Campaign) {
    setDraft({ title: c.title, body: c.body, route: c.route, audience: { ...c.audience, platforms: c.audience.platforms ?? [] } });
    setEditingId(c.id);
    setNotice(null);
    setError(null);
  }

  const toggle = <T,>(list: T[], v: T) => (list.includes(v) ? list.filter((x) => x !== v) : [...list, v]);
  const set = (patch: Partial<typeof draft>) => {
    setDraft((d) => ({ ...d, ...patch }));
    setNotice(null);
  };
  const setAud = (patch: Partial<Audience>) => set({ audience: { ...draft.audience, ...patch } });
  const customScreen = !SCREENS.some((s) => s.value === draft.route);

  return (
    <div className="space-y-4 max-w-5xl">
      <div className="flex items-center gap-2">
        <Bell size={18} />
        <h1 className="font-bold text-lg">Push notifications</h1>
      </div>
      {!configured && (
        <InlineErrorBanner message="Firebase isn't set up on this server, so notifications can be drafted but not sent. Add the Firebase service account (FIREBASE_SERVICE_ACCOUNT_JSON) to the API." />
      )}
      {list.isError && <InlineErrorBanner message={errText(list.error)} />}

      {canSend && (
        <div className="panel p-5 grid gap-5 md:grid-cols-[1fr_280px]">
          <div className="space-y-3">
            <h2 className="font-bold text-[15px]">{editingId ? 'Edit draft' : 'New notification'}</h2>
            <label className="block">
              <span className="text-[12.5px] font-semibold text-muted">Title ({draft.title.length}/{limits.title})</span>
              <input className="input mt-1" maxLength={limits.title} value={draft.title} onChange={(e) => set({ title: e.target.value })} />
            </label>
            <label className="block">
              <span className="text-[12.5px] font-semibold text-muted">Message ({draft.body.length}/{limits.body})</span>
              <textarea className="input mt-1" rows={3} maxLength={limits.body} value={draft.body} onChange={(e) => set({ body: e.target.value })} />
            </label>
            <label className="block">
              <span className="text-[12.5px] font-semibold text-muted">Screen to open when tapped</span>
              <select className="input mt-1" value={customScreen ? 'custom' : draft.route}
                onChange={(e) => set({ route: e.target.value === 'custom' ? '/t/' : e.target.value })}>
                {SCREENS.map((s) => <option key={s.value} value={s.value}>{s.label}</option>)}
                <option value="custom">Another app path…</option>
              </select>
              {customScreen && (
                <input className="input mt-1" placeholder="/t/…" value={draft.route} onChange={(e) => set({ route: e.target.value })} />
              )}
            </label>

            <fieldset className="space-y-2">
              <legend className="text-[12.5px] font-semibold text-muted">Who gets it</legend>
              <div className="flex flex-wrap gap-4 text-[13.5px] font-medium">
                {(['traveller', 'vendor'] as Role[]).map((r) => (
                  <label key={r} className="flex items-center gap-1.5">
                    <input type="checkbox" checked={draft.audience.roles.includes(r)} onChange={() => setAud({ roles: toggle(draft.audience.roles, r) })} />
                    {r === 'traveller' ? 'Travellers' : 'Vendors'}
                  </label>
                ))}
                <span className="text-muted">·</span>
                {(['android', 'ios'] as Platform[]).map((p) => (
                  <label key={p} className="flex items-center gap-1.5">
                    <input type="checkbox" checked={draft.audience.platforms.length === 0 || draft.audience.platforms.includes(p)}
                      onChange={() => {
                        const current = draft.audience.platforms.length === 0 ? (['android', 'ios'] as Platform[]) : draft.audience.platforms;
                        const next = toggle(current, p);
                        if (next.length > 0) setAud({ platforms: next.length === 2 ? [] : next });
                      }} />
                    {p === 'ios' ? 'iPhone' : 'Android'}
                  </label>
                ))}
              </div>
              <select className="input" value={draft.audience.lastActiveDays} onChange={(e) => setAud({ lastActiveDays: Number(e.target.value) })}>
                <option value={0}>Everyone with the app</option>
                <option value={7}>Used the app in the last 7 days</option>
                <option value={30}>Used the app in the last 30 days</option>
                <option value={90}>Used the app in the last 90 days</option>
              </select>
              <p className="text-[12.5px] text-muted font-semibold">
                {draft.audience.roles.length === 0
                  ? 'Pick travellers, vendors or both.'
                  : size.data
                    ? `Reaches ${size.data.users.toLocaleString()} people on ${size.data.devices.toLocaleString()} devices.`
                    : 'Counting…'}
              </p>
            </fieldset>

            {error && <p className="text-[13px] font-bold" style={{ color: 'var(--danger)' }}>{error}</p>}
            {notice && <p className="text-[13px] font-semibold" style={{ color: '#16a34a' }}>{notice}</p>}

            <div className="flex flex-wrap gap-2">
              <button className="btn btn-primary" disabled={save.isPending} onClick={() => save.mutate()}>
                {save.isPending ? 'Saving…' : editingId ? 'Save changes' : 'Save draft'}
              </button>
              {editingId && <button className="btn" onClick={reset}>New notification</button>}
            </div>

            {editingId && (
              <div className="space-y-3 pt-3 border-t" style={{ borderColor: 'var(--line)' }}>
                <div className="flex flex-wrap gap-2 items-center">
                  <input className="input max-w-xs" placeholder="Email of an app account to test on" value={testEmail} onChange={(e) => setTestEmail(e.target.value)} />
                  <button className="btn flex items-center gap-1.5" disabled={!testEmail || test.isPending || !configured} onClick={() => test.mutate()}>
                    <Smartphone size={14} /> {test.isPending ? 'Sending…' : 'Send test'}
                  </button>
                </div>
                <div className="flex flex-wrap gap-2 items-center">
                  <input type="datetime-local" className="input max-w-xs" value={sendAt} onChange={(e) => setSendAt(e.target.value)} />
                  <button className="btn flex items-center gap-1.5" disabled={!sendAt || schedule.isPending} onClick={() => schedule.mutate()}>
                    <CalendarClock size={14} /> Schedule
                  </button>
                </div>
                {confirming ? (
                  <div className="flex flex-wrap gap-2 items-center">
                    <span className="text-[13px] font-bold">
                      Send to {size.data?.users.toLocaleString() ?? '?'} people on {size.data?.devices.toLocaleString() ?? '?'} devices now? This can&apos;t be undone.
                    </span>
                    <button className="btn btn-danger" disabled={send.isPending} onClick={() => send.mutate()}>
                      {send.isPending ? 'Sending…' : 'Yes, send now'}
                    </button>
                    <button className="btn" onClick={() => setConfirming(false)}>Not yet</button>
                  </div>
                ) : (
                  <button className="btn btn-primary flex items-center gap-1.5" disabled={!configured || !size.data?.devices} onClick={() => setConfirming(true)}>
                    <Send size={14} /> Send now…
                  </button>
                )}
                <p className="text-[12px] text-muted">Save your changes before testing, scheduling or sending; those use the saved draft.</p>
              </div>
            )}
          </div>

          <div>
            <p className="text-[12.5px] font-semibold text-muted mb-2">Preview</p>
            <div className="rounded-2xl p-3 border" style={{ borderColor: 'var(--line)', background: 'var(--bg)' }}>
              <div className="flex items-center gap-1.5 text-[11px] text-muted font-semibold mb-1">
                <Bell size={11} /> {BRAND_NAME} · now
              </div>
              <p className="font-bold text-[13.5px] break-words">{draft.title || 'Title'}</p>
              <p className="text-[13px] break-words">{draft.body || 'Your message shows here.'}</p>
            </div>
          </div>
        </div>
      )}

      <StackTable className="panel overflow-x-auto">
        <table className="w-full text-[13px]">
          <thead>
            <tr className="text-left text-muted">
              <th className="p-3">Notification</th>
              <th className="p-3">Audience</th>
              <th className="p-3">Status</th>
              <th className="p-3">Devices</th>
              <th className="p-3"></th>
            </tr>
          </thead>
          <tbody>
            {(list.data?.campaigns ?? []).map((c) => (
              <tr key={c.id} className="border-t align-top" style={{ borderColor: 'var(--line)' }}>
                <td className="p-3 max-w-xs">
                  <p className="font-bold">{c.title}</p>
                  <p className="text-muted">{c.body}</p>
                  {c.route && <p className="text-muted font-mono text-[11.5px]">{c.route}</p>}
                </td>
                <td className="p-3">{audienceText(c.audience)}</td>
                <td className="p-3">
                  <span className="font-bold" style={{ color: STATUS_STYLE[c.status].color }}>{STATUS_STYLE[c.status].label}</span>
                  <p className="text-muted text-[12px]">
                    {c.status === 'scheduled' ? `for ${fmt(c.scheduledAt)}` : c.finishedAt ? fmt(c.finishedAt) : fmt(c.createdAt)}
                  </p>
                  {c.createdByName && <p className="text-muted text-[12px]">by {c.createdByName}</p>}
                  {c.error && <p className="text-[12px]" style={{ color: 'var(--danger)' }}>{c.error}</p>}
                </td>
                <td className="p-3">
                  {c.devices > 0 || c.status === 'sent' ? (
                    <>
                      <p>{c.sentCount.toLocaleString()} delivered to Firebase</p>
                      {c.failedCount > 0 && <p className="text-muted">{c.failedCount.toLocaleString()} failed</p>}
                      {c.removedTokens > 0 && <p className="text-muted">{c.removedTokens.toLocaleString()} old devices removed</p>}
                    </>
                  ) : (
                    <span className="text-muted">-</span>
                  )}
                </td>
                <td className="p-3 whitespace-nowrap">
                  {canSend && c.status === 'draft' && <button className="btn !py-1 !px-2 text-[12px] mr-1" onClick={() => edit(c)}>Edit</button>}
                  {canSend && (c.status === 'draft' || c.status === 'scheduled') && (
                    <button className="btn !py-1 !px-2 text-[12px] inline-flex items-center gap-1" disabled={cancel.isPending} onClick={() => cancel.mutate(c.id)}>
                      <X size={12} /> {c.status === 'scheduled' ? 'Unschedule' : 'Cancel'}
                    </button>
                  )}
                </td>
              </tr>
            ))}
            {list.data && list.data.campaigns.length === 0 && (
              <tr><td className="p-6 text-center text-muted" colSpan={5}>No notifications yet. Write one above.</td></tr>
            )}
          </tbody>
        </table>
      </StackTable>
    </div>
  );
}
