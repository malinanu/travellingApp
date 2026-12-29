'use client';

// Finance > Webhook log: every PayHere and PayPal notification as it
// reached the API (secrets masked), whether its signature checked out,
// what it matched and what was done with it. Admins with
// finance.webhooks can replay one that wasn't applied: it is checked
// again and applied at most once.

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Search } from 'lucide-react';
import { useState } from 'react';

import {
  DataTable, DetailList, Drawer, EmptyState, formatLocalDateTime, useConfirm,
  type WebhookLogDetail, type WebhookLogEntry, type WebhookLogResponse, type WebhookReplayResult, errorMessage,
} from '@spotto/shared';
import { api } from '../../lib/api';
import { colomboDay } from '../../lib/money-ui';

const OUTCOMES: Record<string, string> = {
  applied: 'Applied',
  duplicate: 'Already applied',
  ignored: 'Ignored (not relevant)',
  failed: 'Failed (gateway retries)',
  rejected: 'Refused',
  bad_signature: 'Signature did not match',
  bad_request: 'Malformed request',
  unknown_gateway: 'Unknown gateway',
  verify_failed: 'Gateway check failed',
  unknown_order: 'Unknown order',
  amount_mismatch: 'Amount did not match',
  replay_error: 'Replay could not run',
};

const SIGNATURES: Record<string, string> = {
  valid: 'Valid',
  invalid: 'Invalid',
  error: 'Not checked (gateway down)',
  none: 'Not checked',
};

const ENDPOINTS: Record<string, string> = { bookings: 'Booking', billing: 'Subscription / card', purchases: 'Purchase' };

const outcomeLabel = (o?: string) => (o ? OUTCOMES[o] ?? o : '—');

function OutcomeText({ e }: { e: WebhookLogEntry }) {
  const bad = !['applied', 'duplicate', 'ignored'].includes(e.outcome) && !e.resolvedAt;
  return (
    <span className={bad ? 'text-rose-600 font-semibold' : ''}>
      {outcomeLabel(e.outcome)}
      {e.resolvedAt && <span className="block text-[11.5px] text-muted">Applied by a replay</span>}
    </span>
  );
}

function OrderCell({ e }: { e: WebhookLogEntry }) {
  if (!e.orderRef) return <>—</>;
  return (
    <span>
      <span className="font-mono text-[12px]">{e.bookingCode || e.orderRef}</span>
      {e.vendorId && (
        <a className="block text-[11.5px] underline" href={`/vendors?id=${encodeURIComponent(e.vendorId)}`} onClick={(ev) => ev.stopPropagation()}>
          Open vendor
        </a>
      )}
    </span>
  );
}

export function WebhookLog({ canReplay }: { canReplay: boolean }) {
  const [gateway, setGateway] = useState('');
  const [endpoint, setEndpoint] = useState('');
  const [outcome, setOutcome] = useState('needs_attention');
  const [from, setFrom] = useState(colomboDay(-7));
  const [to, setTo] = useState(colomboDay());
  const [order, setOrder] = useState('');
  const [selected, setSelected] = useState<number | null>(null);

  const params = new URLSearchParams();
  if (gateway) params.set('gateway', gateway);
  if (endpoint) params.set('endpoint', endpoint);
  if (outcome) params.set('outcome', outcome);
  if (from) params.set('from', from);
  if (to) params.set('to', to);
  if (order.trim()) params.set('order', order.trim());
  const { data, isLoading, isError } = useQuery<WebhookLogResponse>({
    queryKey: ['webhook-log', params.toString()],
    queryFn: () => api.get<WebhookLogResponse>(`/admin/finance/webhooks?${params}`),
  });
  const entries = data?.entries ?? [];

  return (
    <div className="card p-4">
      <p className="text-[13px] text-muted mb-3">
        Every payment notification PayHere and PayPal sent, kept {data?.retentionDays ?? 90} days. Secrets such as saved-card
        tokens are masked. A notification that failed can be replayed: it is checked again and never applied twice.
      </p>
      <div className="flex flex-wrap items-center gap-2 mb-3 text-[13px]">
        <select className="input !w-auto" aria-label="Outcome" value={outcome} onChange={(e) => setOutcome(e.target.value)}>
          <option value="needs_attention">Needs attention</option>
          <option value="">All outcomes</option>
          {Object.entries(OUTCOMES).map(([id, label]) => <option key={id} value={id}>{label}</option>)}
        </select>
        <select className="input !w-auto" aria-label="Gateway" value={gateway} onChange={(e) => setGateway(e.target.value)}>
          <option value="">All gateways</option>
          <option value="payhere">PayHere</option>
          <option value="paypal">PayPal</option>
        </select>
        <select className="input !w-auto" aria-label="Kind" value={endpoint} onChange={(e) => setEndpoint(e.target.value)}>
          <option value="">All kinds</option>
          {Object.entries(ENDPOINTS).map(([id, label]) => <option key={id} value={id}>{label}</option>)}
        </select>
        <input type="date" className="input !w-auto" aria-label="From" value={from} max={to || undefined} onChange={(e) => setFrom(e.target.value)} />
        <input type="date" className="input !w-auto" aria-label="To" value={to} min={from || undefined} onChange={(e) => setTo(e.target.value)} />
        <label className="relative">
          <Search size={14} className="absolute left-2.5 top-1/2 -translate-y-1/2 text-muted" />
          <input className="input !pl-8 !w-52" placeholder="Order id" value={order} onChange={(e) => setOrder(e.target.value)} />
        </label>
      </div>
      {isError && <p className="text-rose-600 text-[13px] font-semibold mb-2">Couldn’t load the webhook log. You may need the finance.view permission.</p>}
      <DataTable
        loading={isLoading}
        rows={entries}
        rowKey={(e) => String(e.id)}
        onRowClick={(e) => setSelected(e.id)}
        empty={<EmptyState title="No notifications" body={outcome === 'needs_attention' ? 'Every payment notification in this period was applied.' : 'Nothing matches these filters.'} />}
        columns={[
          { key: 'when', header: 'Received', sortValue: (e) => e.receivedAt, render: (e) => formatLocalDateTime(e.receivedAt) },
          { key: 'gw', header: 'Gateway', render: (e) => e.gateway || '—' },
          { key: 'kind', header: 'Kind', render: (e) => ENDPOINTS[e.endpoint] ?? e.endpoint },
          { key: 'sig', header: 'Signature', render: (e) => SIGNATURES[e.signature] ?? e.signature },
          { key: 'outcome', header: 'Outcome', render: (e) => <OutcomeText e={e} /> },
          { key: 'order', header: 'Order', render: (e) => <OrderCell e={e} /> },
          { key: 'replays', header: 'Replays', align: 'right', render: (e) => (e.replayOf ? 'Replay' : e.replayCount || '—') },
        ]}
      />
      {entries.length >= 100 && <p className="text-[12px] text-muted mt-2">Showing the newest 100. Narrow the filters to see older ones.</p>}
      {selected !== null && <WebhookDrawer id={selected} canReplay={canReplay} onClose={() => setSelected(null)} />}
    </div>
  );
}

function WebhookDrawer({ id, canReplay, onClose }: { id: number; canReplay: boolean; onClose: () => void }) {
  const qc = useQueryClient();
  const [confirm, dialog] = useConfirm();
  const [result, setResult] = useState<WebhookReplayResult | null>(null);
  const [error, setError] = useState<string | null>(null);
  const { data } = useQuery<WebhookLogDetail>({
    queryKey: ['webhook-log-entry', id],
    queryFn: () => api.get<WebhookLogDetail>(`/admin/finance/webhooks/${id}`),
  });
  const replay = useMutation({
    mutationFn: () => api.post<WebhookReplayResult>(`/admin/finance/webhooks/${id}/replay`),
    onSuccess: (r) => {
      setResult(r);
      setError(null);
      qc.invalidateQueries({ queryKey: ['webhook-log'] });
      qc.invalidateQueries({ queryKey: ['webhook-log-entry', id] });
    },
    onError: (e) => setError(errorMessage(e, 'Couldn’t replay it. Please try again.')),
  });
  const e = data?.entry;
  let payload = e?.payload ?? '';
  try {
    payload = payload ? JSON.stringify(JSON.parse(payload), null, 2) : '';
  } catch {
    // Not JSON: shown as stored.
  }

  return (
    <Drawer
      open
      onClose={onClose}
      width={620}
      title={`Notification #${id}`}
      subtitle={e ? `${e.gateway || '—'} · ${ENDPOINTS[e.endpoint] ?? e.endpoint} · ${formatLocalDateTime(e.receivedAt)}` : undefined}
      footer={canReplay && e?.replayable ? (
        <button className="btn btn-primary" disabled={replay.isPending} onClick={async () => {
          const ok = await confirm({
            title: 'Replay this notification?',
            body: 'It goes through the same checks again. If the payment was already applied nothing changes; otherwise it is applied now.',
            confirmLabel: 'Replay',
          });
          if (ok) replay.mutate();
        }}>{replay.isPending ? 'Replaying…' : 'Replay'}</button>
      ) : undefined}
    >
      {dialog}
      {!e ? (
        <p className="text-[13px] text-muted">Loading…</p>
      ) : (
        <>
          {result && (
            <p className={`text-[13px] font-semibold mb-3 ${result.resolved ? 'text-emerald-700' : 'text-ink'}`}>
              Replay: {outcomeLabel(result.outcome)} (signature {SIGNATURES[result.signature] ?? result.signature}).
              {result.outcome === 'duplicate' && ' It was already applied, so nothing changed.'}
            </p>
          )}
          {error && <p className="text-rose-600 text-[13px] font-semibold mb-3">{error}</p>}
          <DetailList rows={[
            ['Outcome', <OutcomeText key="o" e={e} />],
            ['Signature', SIGNATURES[e.signature] ?? e.signature],
            ['Detail', e.detail || '—'],
            ['HTTP answer', String(e.httpStatus)],
            ['Order', <OrderCell key="ord" e={e} />],
            ['Subscription', e.subscriptionRef || '—'],
            ['Gateway event', e.eventKey ? <span className="font-mono text-[12px]">{e.eventKey}</span> : '—'],
            ['From', <span key="ip" className="font-mono text-[12px]">{e.remoteIp || '—'}</span>],
            ['Replays', e.replayCount ? `${e.replayCount} · last ${outcomeLabel(e.lastReplayOutcome)}${e.lastReplayAt ? ` at ${formatLocalDateTime(e.lastReplayAt)}` : ''}` : '—'],
            ['Can replay', e.replayable ? 'Yes' : e.replayOf ? 'No (this is a replay)' : 'No'],
          ]} />
          <h4 className="font-extrabold text-[13px] mt-4 mb-1">Payload{e.payloadTruncated ? ' (cut short)' : ''}</h4>
          <pre className="text-[11.5px] bg-black/5 rounded-lg p-3 overflow-auto max-h-80 whitespace-pre-wrap break-all">{payload || '—'}</pre>
          {e.headers && Object.keys(e.headers).length > 0 && (
            <>
              <h4 className="font-extrabold text-[13px] mt-4 mb-1">Headers</h4>
              <pre className="text-[11.5px] bg-black/5 rounded-lg p-3 overflow-auto whitespace-pre-wrap break-all">
                {Object.entries(e.headers).map(([k, v]) => `${k}: ${v}`).join('\n')}
              </pre>
            </>
          )}
          {(data?.replays.length ?? 0) > 0 && (
            <>
              <h4 className="font-extrabold text-[13px] mt-4 mb-1">Replays</h4>
              <ul className="text-[13px] space-y-1">
                {data!.replays.map((r) => (
                  <li key={r.id}>{formatLocalDateTime(r.receivedAt)} · {outcomeLabel(r.outcome)} · signature {SIGNATURES[r.signature] ?? r.signature}</li>
                ))}
              </ul>
            </>
          )}
        </>
      )}
    </Drawer>
  );
}
