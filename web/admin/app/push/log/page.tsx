'use client';

// Push delivery log: one row per device per push (sent, failed or device
// removed), with filters, failure counts, one person's devices, and a test
// push to that person's phones. Needs push.view; the test push needs
// push.send. Server side is server/internal/http/admin_push_log.go.

import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { BellRing, Search, Smartphone } from 'lucide-react';
import { useState, type ReactNode } from 'react';

import { DataTable, DetailList, Drawer, EmptyState, formatLocalDateTime, useConfirm } from '@spotto/shared';
import Shell, { hasAdminPerm, useMe } from '../../../components/shell';
import { InlineErrorBanner } from '../../../components/route-status';
import { api } from '../../../lib/api';
import { PageHeader, Tabs, colomboDay } from '../../../lib/money-ui';

type Status = 'sent' | 'failed' | 'pruned';
type LogEntry = {
  id: number;
  createdAt: string;
  userId: string;
  userEmail: string;
  userName: string;
  userRole: string;
  vendorId?: string;
  vendorName?: string;
  deviceId: string;
  platform: string;
  kind: string;
  status: Status;
  errorCode?: string;
};
type Count = { value: string; count: number };
type LogPage = {
  items: LogEntry[];
  next?: string;
  summary: { sent: number; failed: number; pruned: number; errors: Count[] };
  kinds: Count[];
  retentionDays: number;
  configured: boolean;
  userNotFound?: boolean;
};
type Device = {
  id: string;
  platform: string;
  registered: boolean;
  registeredAt?: string;
  refreshedAt?: string;
  sent: number;
  failed: number;
  pruned: number;
  lastAt?: string;
  lastStatus?: Status | '';
  lastError?: string;
};
type DevicesResponse = {
  user: { id: string; email: string; name: string; role: string };
  devices: Device[];
  testsPerHour: number;
};

const STATUSES: { id: '' | Status; label: string }[] = [
  { id: '', label: 'All' },
  { id: 'sent', label: 'Sent' },
  { id: 'failed', label: 'Failed' },
  { id: 'pruned', label: 'Device removed' },
];

const STATUS_STYLE: Record<Status, { label: string; color: string }> = {
  sent: { label: 'Sent', color: '#16a34a' },
  failed: { label: 'Failed', color: 'var(--danger)' },
  pruned: { label: 'Device removed', color: 'var(--muted)' },
};

const KINDS: Record<string, string> = {
  campaign: 'Admin campaign',
  campaign_test: 'Campaign test',
  admin_test: 'Test push',
  flash_sale: 'Flash sale',
  inspiration_ready: 'Inspiration ready',
};

// What each FCM error means, in words an admin can act on.
const ERRORS: Record<string, string> = {
  UNREGISTERED: 'App uninstalled or the token expired; the device was removed',
  SENDER_ID_MISMATCH: 'The token belongs to another Firebase project',
  INVALID_ARGUMENT: 'Firebase rejected the token or the message',
  QUOTA_EXCEEDED: 'Firebase sending limit reached',
  THIRD_PARTY_AUTH_ERROR: 'Apple push key or certificate problem (iPhones)',
  UNAVAILABLE: 'Firebase was briefly unavailable',
  INTERNAL: 'Firebase internal error',
  NO_RESPONSE: 'Firebase gave no answer for this device',
  UNKNOWN: 'Unknown error',
};

const kindLabel = (k: string) => KINDS[k] ?? (k ? k.replace(/_/g, ' ') : '—');
const platformLabel = (p: string) => (p === 'ios' ? 'iPhone' : p === 'android' ? 'Android' : p || '—');
const errText = (e: unknown) => (e instanceof Error ? e.message : 'Something went wrong. Try again.');

function StatusText({ status }: { status: Status }) {
  const s = STATUS_STYLE[status] ?? { label: status, color: 'var(--muted)' };
  return <span className="font-bold whitespace-nowrap" style={{ color: s.color }}>{s.label}</span>;
}

export default function PushLogPage() {
  const { data: me } = useMe();
  if (me && !hasAdminPerm(me, 'push.view')) {
    return (
      <Shell>
        <div className="panel p-8 text-center text-muted font-semibold">
          You need the push.view permission to see the push log. Ask a super-admin for access.
        </div>
      </Shell>
    );
  }
  return (
    <Shell>
      <PushLog canSend={hasAdminPerm(me, 'push.send')} />
    </Shell>
  );
}

function PushLog({ canSend }: { canSend: boolean }) {
  const [status, setStatus] = useState<'' | Status>('');
  const [user, setUser] = useState('');
  const [vendor, setVendor] = useState('');
  const [kind, setKind] = useState('');
  const [platform, setPlatform] = useState('');
  const [from, setFrom] = useState(colomboDay(-7));
  const [until, setUntil] = useState(colomboDay(0));
  const [selected, setSelected] = useState<string | null>(null);

  const params = new URLSearchParams();
  if (status) params.set('status', status);
  if (user.trim()) params.set('user', user.trim());
  if (vendor.trim()) params.set('vendor', vendor.trim());
  if (kind) params.set('kind', kind);
  if (platform) params.set('platform', platform);
  if (from) params.set('from', from);
  if (until) params.set('until', until);

  const { data, isLoading, isError, error, fetchNextPage, hasNextPage, isFetchingNextPage } = useInfiniteQuery({
    queryKey: ['admin-push-log', params.toString()],
    initialPageParam: '',
    queryFn: ({ pageParam }) => {
      const q = new URLSearchParams(params);
      if (pageParam) q.set('before', pageParam);
      return api.get<LogPage>(`/admin/push/log?${q}`);
    },
    getNextPageParam: (last) => last.next || undefined,
  });
  const first = data?.pages[0];
  const rows = data?.pages.flatMap((p) => p.items) ?? [];
  const sum = first?.summary;

  return (
    <>
      <PageHeader
        title="Push delivery log"
        sub={`Every push, one row per phone: whether Firebase took it, refused it, or said the phone is gone (that phone is then removed). Kept ${first?.retentionDays ?? 30} days. Times are Sri Lankan time. Click a row to see that person's phones.`}
      />
      {first && !first.configured && (
        <div className="mb-3"><InlineErrorBanner message="Firebase isn't set up on this server, so no pushes are being sent. Add the Firebase service account (FIREBASE_SERVICE_ACCOUNT_JSON) to the API." /></div>
      )}
      {sum && (
        <div className="grid grid-cols-2 sm:grid-cols-4 gap-2 mb-3">
          <Stat label="Sent" value={sum.sent} />
          <Stat label="Failed" value={sum.failed} warn={sum.failed > 0} />
          <Stat label="Devices removed" value={sum.pruned} />
          <div className="panel px-4 py-3">
            <p className="text-[11px] font-bold uppercase text-muted">Top failures</p>
            {sum.errors.length === 0 ? (
              <p className="text-[13px] font-semibold text-muted">None</p>
            ) : (
              sum.errors.slice(0, 3).map((e) => (
                <p key={e.value} className="text-[12px] font-semibold" title={ERRORS[e.value]}>
                  {e.value} <span className="text-muted">× {e.count.toLocaleString()}</span>
                </p>
              ))
            )}
          </div>
        </div>
      )}
      <div className="flex flex-wrap items-center gap-2 mb-3">
        <Tabs value={status} onChange={setStatus} options={STATUSES} />
      </div>
      <div className="flex flex-wrap items-center gap-2 mb-3">
        <label className="relative">
          <Search size={14} className="absolute left-2.5 top-1/2 -translate-y-1/2 text-muted" />
          <input className="input !pl-8 !w-64" placeholder="Person: email or account ID" aria-label="Person"
            value={user} onChange={(e) => setUser(e.target.value)} />
        </label>
        <input className="input !w-44" placeholder="Vendor ID" aria-label="Vendor ID" value={vendor} onChange={(e) => setVendor(e.target.value)} />
        <select className="input !w-auto" value={kind} onChange={(e) => setKind(e.target.value)} aria-label="Push type">
          <option value="">Every push type</option>
          {(first?.kinds ?? []).map((k) => <option key={k.value} value={k.value}>{kindLabel(k.value)}</option>)}
        </select>
        <select className="input !w-auto" value={platform} onChange={(e) => setPlatform(e.target.value)} aria-label="Platform">
          <option value="">Android and iPhone</option>
          <option value="android">Android</option>
          <option value="ios">iPhone</option>
        </select>
        <input type="date" className="input !w-auto" value={from} onChange={(e) => setFrom(e.target.value)} aria-label="From" />
        <input type="date" className="input !w-auto" value={until} onChange={(e) => setUntil(e.target.value)} aria-label="Until" />
      </div>
      {isError && <div className="mb-2"><InlineErrorBanner message={errText(error)} /></div>}
      {first?.userNotFound && <p className="text-[13px] font-semibold text-muted mb-2">No account uses that email.</p>}
      <div className="panel overflow-hidden">
        <DataTable
          loading={isLoading}
          rows={rows}
          rowKey={(e) => String(e.id)}
          onRowClick={(e) => setSelected(e.userId)}
          empty={<EmptyState icon={<BellRing size={30} />} title="No pushes match" body="Try another status, person or date range." />}
          columns={[
            { key: 'when', header: 'When', render: (e) => <span className="whitespace-nowrap font-semibold">{formatLocalDateTime(e.createdAt)}</span> },
            {
              key: 'who', header: 'Person', render: (e) => (
                <span>
                  <span className="block font-semibold">{e.userName || e.userEmail || e.userId}</span>
                  <span className="block text-[12px] text-muted">{e.userName ? e.userEmail : ''}{e.userRole ? ` · ${e.userRole}` : ''}</span>
                </span>
              ),
            },
            { key: 'vendor', header: 'Vendor', render: (e) => <span className="text-[12.5px]">{e.vendorName || e.vendorId || '—'}</span> },
            { key: 'kind', header: 'Push', render: (e) => kindLabel(e.kind) },
            { key: 'device', header: 'Phone', render: (e) => <span className="whitespace-nowrap">{platformLabel(e.platform)}</span> },
            { key: 'status', header: 'Status', render: (e) => <StatusText status={e.status} /> },
            {
              key: 'why', header: '', render: (e) => e.errorCode
                ? <span className="text-[12px] text-muted max-w-[240px] inline-block" title={e.errorCode}>{ERRORS[e.errorCode] ?? e.errorCode}</span>
                : null,
            },
          ]}
        />
      </div>
      {hasNextPage && (
        <div className="mt-3 text-center">
          <button className="btn" disabled={isFetchingNextPage} onClick={() => fetchNextPage()}>
            {isFetchingNextPage ? 'Loading…' : 'Load older pushes'}
          </button>
        </div>
      )}
      {selected && (
        <DevicesDrawer
          userId={selected}
          canSend={canSend && (first?.configured ?? true)}
          onClose={() => setSelected(null)}
          onFilter={(id) => { setUser(id); setSelected(null); }}
        />
      )}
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

function DevicesDrawer({ userId, canSend, onClose, onFilter }: {
  userId: string; canSend: boolean; onClose: () => void; onFilter: (id: string) => void;
}) {
  const qc = useQueryClient();
  const [confirm, dialog] = useConfirm();
  const [notice, setNotice] = useState<string | null>(null);
  const { data, isError, error } = useQuery<DevicesResponse>({
    queryKey: ['admin-push-devices', userId],
    queryFn: () => api.get<DevicesResponse>(`/admin/push/users/${encodeURIComponent(userId)}/devices`),
  });
  const test = useMutation({
    mutationFn: () => api.post<{ devices: number; sent: number; failed: number; pruned: number }>(`/admin/push/users/${encodeURIComponent(userId)}/test`, {}),
    onSuccess: (r) => {
      setNotice(`Test sent to ${r.sent} of ${r.devices} phone${r.devices === 1 ? '' : 's'}${r.failed ? `, ${r.failed} failed` : ''}${r.pruned ? `, ${r.pruned} removed as gone` : ''}.`);
      qc.invalidateQueries({ queryKey: ['admin-push-devices', userId] });
      qc.invalidateQueries({ queryKey: ['admin-push-log'] });
    },
  });
  const u = data?.user;
  const registered = data?.devices.filter((d) => d.registered) ?? [];

  return (
    <Drawer
      open
      onClose={onClose}
      width={600}
      title={u ? u.name || u.email : 'Phones'}
      subtitle={u ? `${u.email} · ${u.role}` : undefined}
      footer={u ? (
        <div className="flex flex-col gap-1 w-full">
          {test.isError && <p className="text-[12px] text-rose-600 font-semibold">{errText(test.error)}</p>}
          {notice && <p className="text-[12px] font-semibold" style={{ color: '#16a34a' }}>{notice}</p>}
          <div className="flex flex-wrap gap-2">
            {canSend && (
              <button className="btn btn-primary" disabled={registered.length === 0 || test.isPending} onClick={async () => {
                const ok = await confirm({
                  title: `Send a test push to ${u.name || u.email}?`,
                  body: `A notification saying "Test notification" goes to their ${registered.length} registered phone${registered.length === 1 ? '' : 's'}. It's kept in the audit log. Up to ${data?.testsPerHour ?? 5} per person per hour.`,
                  confirmLabel: 'Send test push',
                });
                if (ok) { setNotice(null); test.mutate(); }
              }}>
                <Smartphone size={14} /> {test.isPending ? 'Sending…' : 'Send test push'}
              </button>
            )}
            <button className="btn" onClick={() => onFilter(u.id)}>Show only this person</button>
          </div>
        </div>
      ) : undefined}
    >
      {dialog}
      {isError && <InlineErrorBanner message={errText(error)} />}
      {!data ? <div className="h-24 rounded-lg bg-black/5 animate-pulse" /> : data.devices.length === 0 ? (
        <p className="text-[13px] text-muted font-semibold">
          No phones registered for notifications. They need to sign in to the app and allow notifications.
        </p>
      ) : (
        <div className="space-y-4">
          {data.devices.map((d) => (
            <div key={d.id} className="rounded-lg border border-line p-3">
              <p className="font-bold text-[13.5px] mb-1">
                {platformLabel(d.platform)}
                <span className="ml-2 text-[12px] font-semibold text-muted">{d.registered ? 'Registered' : 'No longer registered'}</span>
              </p>
              <DetailList rows={[
                ...(d.registeredAt ? [['First registered', formatLocalDateTime(d.registeredAt)] as [string, string]] : []),
                ...(d.refreshedAt ? [['Last token refresh', formatLocalDateTime(d.refreshedAt)] as [string, string]] : []),
                ['Pushes', `${d.sent.toLocaleString()} sent · ${d.failed.toLocaleString()} failed${d.pruned ? ' · removed as gone' : ''}`],
                ...(d.lastAt ? [['Last push', <span key="l">{formatLocalDateTime(d.lastAt)} · {d.lastStatus ? <StatusText status={d.lastStatus} /> : ''}</span>] as [string, ReactNode]] : []),
                ...(d.lastError ? [['Last error', ERRORS[d.lastError] ? `${ERRORS[d.lastError]} (${d.lastError})` : d.lastError] as [string, string]] : []),
              ]} />
            </div>
          ))}
        </div>
      )}
    </Drawer>
  );
}
