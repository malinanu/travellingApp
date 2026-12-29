'use client';

// Finance: what bookings earned Spotto in a period, the vendor ledger, and
// refunds that need a person (the gateway couldn't refund, or it failed).

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Download, Plus } from 'lucide-react';
import { useEffect, useState } from 'react';

import {
  DataTable, Drawer, EmptyState, Money, StatusPill, downloadAuthed, formatLocalDateTime, formatMinor, parseMajorToMinor, useConfirm,
  formatFxRate, type FinanceSummary, type FxRatesResponse, type LedgerEntry, type PaymentIssue, type Refund, type WebhookRejectionsResponse, BRAND_NAME, errorMessage,
} from '@spotto/shared';
import Shell, { hasAdminPerm, useMe } from '../../components/shell';
import { api } from '../../lib/api';
import { InlineErrorBanner } from '../../components/route-status';
import { KpiTile, PageHeader, RefundAmount, Tabs, colomboDay } from '../../lib/money-ui';
import PaymentReconciliation from './reconciliation';
import { WebhookLog } from './webhook-log';

type Tab = 'summary' | 'refunds' | 'ledger' | 'issues' | 'webhooks' | 'rejected' | 'fx';
const TABS: Tab[] = ['summary', 'refunds', 'ledger', 'issues', 'webhooks', 'rejected', 'fx'];

export default function FinancePage() {
  const { data: me } = useMe();
  const canPay = hasAdminPerm(me, 'finance.payouts');
  const canSetRates = hasAdminPerm(me, 'finance.commission');
  const [tab, setTab] = useState<Tab>('summary');
  // Links can open a tab directly (/finance?tab=fx). Read after mount so
  // the static page and the first render agree.
  useEffect(() => {
    const t = new URLSearchParams(window.location.search).get('tab') as Tab | null;
    if (t && TABS.includes(t)) setTab(t);
  }, []);
  const [from, setFrom] = useState(colomboDay(-30));
  const [to, setTo] = useState(colomboDay());

  return (
    <Shell>
      <PageHeader
        title="Finance"
        sub={`${BRAND_NAME} earns a commission on paid bookings and a per-guest fee on free tables. Amounts are in LKR; times are Sri Lankan time.`}
        actions={(tab === 'summary' || tab === 'ledger') && (
          <>
            <input type="date" className="input !w-auto" value={from} max={to} onChange={(e) => e.target.value && setFrom(e.target.value)} />
            <input type="date" className="input !w-auto" value={to} min={from} onChange={(e) => e.target.value && setTo(e.target.value)} />
          </>
        )}
      />
      <div className="mb-4">
        <Tabs value={tab} onChange={setTab} options={[{ id: 'summary', label: 'Summary' }, { id: 'refunds', label: 'Refunds' }, { id: 'ledger', label: 'Ledger' }, { id: 'issues', label: 'Payment issues' }, { id: 'webhooks', label: 'Webhook log' }, { id: 'rejected', label: 'Rejected webhooks' }, { id: 'fx', label: 'Exchange rates' }]} />
      </div>
      {tab === 'summary' && <Summary from={from} to={to} />}
      {tab === 'refunds' && <Refunds canAct={canPay} />}
      {tab === 'ledger' && <Ledger from={from} to={to} canAdjust={canPay} />}
      {tab === 'issues' && <><PaymentReconciliation canAct={canPay} /><PaymentIssues /></>}
      {tab === 'webhooks' && <WebhookLog canReplay={hasAdminPerm(me, 'finance.webhooks')} />}
      {tab === 'rejected' && <WebhookRejections />}
      {tab === 'fx' && <ExchangeRates canEdit={canSetRates} />}
    </Shell>
  );
}

function Summary({ from, to }: { from: string; to: string }) {
  const { data, isLoading, isError, refetch } = useQuery<FinanceSummary>({
    queryKey: ['finance-summary', from, to],
    queryFn: () => api.get<FinanceSummary>(`/admin/finance/summary?from=${from}&to=${to}`),
  });
  // No figures until the summary has loaded: "—", never a made-up LKR 0.
  const spotto = data ? (data.commissionMinor ?? 0) + (data.guestFeesMinor ?? 0) : undefined;
  return (
    <>
      {isError && <InlineErrorBanner message="Couldn't load the finance summary." onRetry={() => refetch()} />}
      <div className="grid grid-cols-2 lg:grid-cols-4 gap-3 mb-4">
        <KpiTile label={`${BRAND_NAME} earned`} value={<Money minor={spotto} />} hint={data && `${formatMinor(data.commissionMinor)} commission · ${formatMinor(data.guestFeesMinor)} guest fees`} />
        <KpiTile label="Paid by travellers" value={<Money minor={data?.grossMinor} />} hint={data && `${data.paidBookings ?? 0} paid of ${data.bookings ?? 0} bookings`} />
        <KpiTile label="Refunded" value={<Money minor={data?.refundedMinor} />} hint={data && `${data.openRefunds ?? 0} refund(s) need attention`} />
        <KpiTile label="Waiting to pay out" value={<Money minor={data?.pendingPayoutMinor} />} hint={data && `${data.pendingPayouts ?? 0} draft or approved payout(s)`} />
      </div>
      {!isError && <div className="panel overflow-hidden">
        <DataTable
          loading={isLoading}
          rows={data?.byCategory ?? []}
          rowKey={(c) => c.category}
          initialSort={{ key: 'commission', dir: 'desc' }}
          empty={<EmptyState title="No bookings in this period" />}
          columns={[
            { key: 'category', header: 'Category', sortValue: (c) => c.category, render: (c) => <span className="font-semibold">{c.category}</span> },
            { key: 'bookings', header: 'Bookings', align: 'right', sortValue: (c) => c.bookings, render: (c) => c.bookings },
            { key: 'gross', header: 'Paid by travellers', align: 'right', sortValue: (c) => c.grossMinor, render: (c) => <Money minor={c.grossMinor} /> },
            { key: 'commission', header: `${BRAND_NAME} earned`, align: 'right', sortValue: (c) => c.commissionMinor, render: (c) => <Money minor={c.commissionMinor} /> },
          ]}
        />
      </div>}
    </>
  );
}

function Refunds({ canAct }: { canAct: boolean }) {
  const qc = useQueryClient();
  const [status, setStatus] = useState<'' | 'manual' | 'failed' | 'requested'>('manual');
  const [confirm, dialog] = useConfirm();
  const { data = [], isLoading, isError, refetch } = useQuery<Refund[]>({
    queryKey: ['admin-refunds', status],
    queryFn: () => api.get<Refund[]>(`/admin/refunds${status ? `?status=${status}` : ''}`),
  });
  const done = useMutation({
    mutationFn: ({ id, reference }: { id: string; reference: string }) => api.post(`/admin/refunds/${id}/mark-done`, { reference }),
    onSuccess: () => qc.invalidateQueries({ queryKey: ['admin-refunds'] }),
  });
  const retry = useMutation({
    mutationFn: (id: string) => api.post(`/admin/refunds/${id}/retry`),
    onSuccess: () => qc.invalidateQueries({ queryKey: ['admin-refunds'] }),
  });
  return (
    <>
      {dialog}
      <div className="mb-3">
        <Tabs value={status} onChange={setStatus} options={[
          { id: 'manual', label: 'Needs manual refund' }, { id: 'failed', label: 'Failed' }, { id: 'requested', label: 'In progress' }, { id: '', label: 'All' },
        ]} />
      </div>
      {isError ? <InlineErrorBanner message="Couldn't load refunds." onRetry={() => refetch()} /> : <div className="panel overflow-hidden">
        <DataTable
          loading={isLoading}
          rows={data}
          rowKey={(r) => r.id}
          empty={<EmptyState title="Nothing to do" body="Refunds the gateway couldn’t make show up here." />}
          columns={[
            { key: 'when', header: 'Requested', sortValue: (r) => r.createdAt, render: (r) => formatLocalDateTime(r.createdAt) },
            { key: 'booking', header: 'Booking', render: (r) => <span><span className="font-mono text-[12px]">{r.bookingCode}</span> · {r.vendorName}</span> },
            { key: 'guest', header: 'Refund to', render: (r) => <span>{r.travellerName}<span className="block text-[11.5px] text-muted">{r.travellerEmail}</span></span> },
            { key: 'amount', header: 'Amount', align: 'right', render: (r) => <RefundAmount refund={r} /> },
            { key: 'status', header: 'Status', render: (r) => <StatusPill status={r.status} /> },
            {
              key: 'actions', header: '', align: 'right',
              render: (r) => canAct && ['manual', 'failed', 'requested'].includes(r.status) ? (
                <span className="inline-flex gap-1.5">
                  {r.status !== 'manual' && <button className="btn" disabled={retry.isPending} onClick={() => retry.mutate(r.id)}>Retry</button>}
                  <button className="btn btn-primary" onClick={async () => {
                    const reference = await confirm({
                      title: `Mark ${formatMinor(r.amountMinor)} as refunded?`,
                      body: 'Only after you have paid it back to the guest yourself.',
                      reasonLabel: 'Bank or gateway reference', confirmLabel: 'Mark refunded',
                    });
                    if (typeof reference === 'string') done.mutate({ id: r.id, reference });
                  }}>Mark refunded</button>
                </span>
              ) : null,
            },
          ]}
        />
      </div>}
    </>
  );
}

function Ledger({ from, to, canAdjust }: { from: string; to: string; canAdjust: boolean }) {
  const qc = useQueryClient();
  const [vendorId, setVendorId] = useState('');
  const [adjusting, setAdjusting] = useState(false);
  const q = `from=${from}&to=${to}${vendorId ? `&vendorId=${encodeURIComponent(vendorId)}` : ''}`;
  const { data = [], isLoading, isError, refetch } = useQuery<LedgerEntry[]>({
    queryKey: ['admin-ledger', q],
    queryFn: () => api.get<LedgerEntry[]>(`/admin/ledger?${q}`),
  });
  return (
    <>
      <div className="flex flex-wrap items-center gap-2 mb-3">
        <input className="input !w-64" placeholder="Filter by vendor id" value={vendorId} onChange={(e) => setVendorId(e.target.value.trim())} />
        <button className="btn ml-auto" onClick={() => downloadAuthed(api, `/admin/ledger?${q}&format=csv`, `spotto-ledger-${from}-${to}.csv`).catch((e) => window.alert(errorMessage(e, 'Couldn’t download the file. Please try again.')))}>
          <Download size={14} /> CSV
        </button>
        {canAdjust && <button className="btn btn-primary" onClick={() => setAdjusting(true)}><Plus size={14} /> Adjustment</button>}
      </div>
      {isError ? <InlineErrorBanner message="Couldn't load the ledger." onRetry={() => refetch()} /> : <div className="panel overflow-hidden">
        <DataTable
          loading={isLoading}
          rows={data}
          rowKey={(e) => e.id}
          empty={<EmptyState title="No ledger lines in this period" />}
          columns={[
            { key: 'when', header: 'Date', sortValue: (e) => e.createdAt, render: (e) => formatLocalDateTime(e.createdAt) },
            { key: 'vendor', header: 'Vendor', sortValue: (e) => e.vendorName ?? '', render: (e) => e.vendorName },
            { key: 'kind', header: 'Line', render: (e) => <span className="capitalize">{e.kind.replace(/_/g, ' ')}</span> },
            { key: 'booking', header: 'Booking', render: (e) => <span className="font-mono text-[12px]">{e.bookingCode || '—'}</span> },
            { key: 'memo', header: 'Memo', render: (e) => <span className="text-muted">{e.memo}</span> },
            { key: 'amount', header: 'Amount', align: 'right', sortValue: (e) => e.amountMinor, render: (e) => <Money minor={e.amountMinor} signed /> },
            { key: 'settled', header: '', render: (e) => (e.payoutId ? <StatusPill status="paid" /> : <span className="text-[12px] text-muted">Unsettled</span>) },
          ]}
        />
      </div>}
      {adjusting && <AdjustmentDrawer onClose={() => setAdjusting(false)} onDone={() => { setAdjusting(false); qc.invalidateQueries({ queryKey: ['admin-ledger'] }); }} />}
    </>
  );
}

function AdjustmentDrawer({ onClose, onDone }: { onClose: () => void; onDone: () => void }) {
  const [form, setForm] = useState({ vendorId: '', amount: '', direction: 'credit' as 'credit' | 'debit', memo: '' });
  const [error, setError] = useState<string | null>(null);
  const minor = parseMajorToMinor(form.amount);
  const save = useMutation({
    mutationFn: () => api.post('/admin/ledger/adjustments', {
      vendorId: form.vendorId.trim(), amountMinor: (minor ?? 0) * (form.direction === 'credit' ? 1 : -1), memo: form.memo,
    }),
    onSuccess: onDone,
    onError: (e) => setError(errorMessage(e, 'Couldn’t save. Please try again.')),
  });
  return (
    <Drawer open onClose={onClose} title="Ledger adjustment" subtitle="A manual correction, kept in the audit log."
      footer={<>
        {error && <span className="mr-auto text-[12.5px] font-semibold text-rose-600 self-center">{error}</span>}
        <button className="btn" onClick={onClose}>Cancel</button>
        <button className="btn btn-primary" disabled={!form.vendorId || !minor || !form.memo || save.isPending} onClick={() => save.mutate()}>Add adjustment</button>
      </>}>
      <div className="space-y-3">
        <label className="block"><span className="text-[12px] font-bold">Vendor id</span>
          <input className="input mt-1" value={form.vendorId} onChange={(e) => setForm({ ...form, vendorId: e.target.value })} /></label>
        <div className="grid grid-cols-2 gap-2">
          <label className="block"><span className="text-[12px] font-bold">Direction</span>
            <select className="input mt-1" value={form.direction} onChange={(e) => setForm({ ...form, direction: e.target.value as 'credit' | 'debit' })}>
              <option value="credit">{BRAND_NAME} owes the vendor</option>
              <option value="debit">Vendor owes {BRAND_NAME}</option>
            </select></label>
          <label className="block"><span className="text-[12px] font-bold">Amount (LKR)</span>
            <input className="input mt-1" inputMode="decimal" value={form.amount} onChange={(e) => setForm({ ...form, amount: e.target.value })} /></label>
        </div>
        <label className="block"><span className="text-[12px] font-bold">Memo</span>
          <textarea className="input mt-1" rows={3} value={form.memo} onChange={(e) => setForm({ ...form, memo: e.target.value })} /></label>
      </div>
    </Drawer>
  );
}

/** Rates for gateways that can't charge LKR (PayPal charges USD). Checkouts
 *  through such a gateway are refused once its rate is too old. */
function ExchangeRates({ canEdit }: { canEdit: boolean }) {
  const qc = useQueryClient();
  const { data, isLoading, isError, refetch } = useQuery<FxRatesResponse>({
    queryKey: ['fx-rates'],
    queryFn: () => api.get<FxRatesResponse>('/admin/finance/fx-rates'),
  });
  const needed = Array.from(new Set((data?.gateways ?? []).map((g) => g.chargeCurrency).filter((c) => c !== 'LKR')));
  const currencies = Array.from(new Set([...needed, ...(data?.rates ?? []).map((r) => r.currency)]));
  const [currency, setCurrency] = useState('');
  const [rate, setRate] = useState('');
  const [error, setError] = useState('');
  const save = useMutation({
    mutationFn: () => api.put('/admin/finance/fx-rates', { currency: currency || needed[0] || 'USD', lkrPerUnit: rate.trim() }),
    onSuccess: () => {
      setRate('');
      setError('');
      qc.invalidateQueries({ queryKey: ['fx-rates'] });
    },
    onError: (e: unknown) => setError(errorMessage(e, 'Could not save the rate.')),
  });
  const maxDays = Math.round((data?.maxAgeHours ?? 168) / 24);
  const margin = ((data?.marginBps ?? 0) / 100).toLocaleString('en-US', { maximumFractionDigits: 2 });

  return (
    <div className="grid lg:grid-cols-[1fr_320px] gap-4 items-start">
      <div className="card p-4">
        <p className="text-[13px] text-muted mb-3">
          Bookings are priced in LKR. A gateway that charges another currency converts at the rate below, plus a {margin}% margin
          for its fees. Rates older than {maxDays} days stop that gateway from taking payments until a new rate is set.
          {data?.autoApply
            ? ` The public rate is checked every few hours. When a rate is 2 days from expiring and the public rate is within ${((data?.autoApplyMaxDriftBps ?? 0) / 100).toLocaleString('en-US')}% of it, the public rate replaces it automatically.`
            : ' The public rate is shown for reference only.'}
        </p>
        {isLoading ? (
          <p className="text-[13px] text-muted">Loading…</p>
        ) : isError ? (
          <InlineErrorBanner className="" message="Couldn't load exchange rates." onRetry={() => refetch()} />
        ) : currencies.length === 0 ? (
          <EmptyState title="No rates needed" body="Every payment gateway that is switched on charges in LKR." />
        ) : (
          <DataTable
            rows={currencies.map((c) => ({
              currency: c,
              rate: data?.rates.find((r) => r.currency === c),
              suggestion: data?.suggestions?.find((x) => x.currency === c),
            }))}
            rowKey={(r) => r.currency}
            columns={[
              { key: 'cur', header: 'Currency', render: (r) => <span className="font-semibold">{r.currency}</span> },
              { key: 'rate', header: 'LKR per unit', align: 'right', render: (r) => (r.rate ? formatFxRate(r.rate.lkrPerUnitMicros) : '—') },
              {
                key: 'set', header: 'Set',
                render: (r) => (r.rate ? `${formatLocalDateTime(r.rate.setAt)}${r.rate.autoSet ? ' (automatic)' : ''}` : 'Never'),
              },
              {
                key: 'public', header: 'Public rate', align: 'right',
                render: (r) => (r.suggestion ? (
                  <span title={`${r.suggestion.source}, ${formatLocalDateTime(r.suggestion.fetchedAt)}`}>{formatFxRate(r.suggestion.lkrPerUnitMicros)}</span>
                ) : '—'),
              },
              {
                key: 'state', header: 'Status',
                render: (r) => (
                  <StatusPill status={!r.rate ? 'rate_missing' : r.rate.stale ? 'rate_stale' : r.rate.staleSoon ? 'rate_stale_soon' : 'rate_ok'} />
                ),
              },
            ]}
          />
        )}
      </div>
      {canEdit && currencies.length > 0 && (
        <form
          className="card p-4 space-y-3"
          onSubmit={(e) => {
            e.preventDefault();
            if (!/^\d+(\.\d{1,6})?$/.test(rate.trim())) {
              setError('Enter LKR per unit, e.g. 302.50');
              return;
            }
            save.mutate();
          }}
        >
          <h3 className="font-bold text-[14px]">Set a rate</h3>
          <label className="block text-[12px] font-semibold">
            Currency
            <select className="input mt-1" value={currency || currencies[0]} onChange={(e) => setCurrency(e.target.value)}>
              {currencies.map((c) => <option key={c} value={c}>{c}</option>)}
            </select>
          </label>
          <label className="block text-[12px] font-semibold">
            LKR for 1 {currency || currencies[0]}
            <input className="input mt-1" inputMode="decimal" placeholder="302.50" value={rate} onChange={(e) => setRate(e.target.value)} />
          </label>
          {error && <p className="text-[12px] text-rose-600">{error}</p>}
          <button type="submit" className="btn-primary w-full" disabled={save.isPending || !rate.trim()}>
            {save.isPending ? 'Saving…' : 'Save rate'}
          </button>
        </form>
      )}
    </div>
  );
}

/** Gateway notifications Spotto couldn't simply apply: chargebacks and
 *  disputes, amount mismatches, unknown orders, and payments refunded
 *  automatically because the booking was gone or already paid. */
function PaymentIssues() {
  const { data, isLoading, isError, refetch } = useQuery<PaymentIssue[]>({
    queryKey: ['payment-issues'],
    queryFn: () => api.get<PaymentIssue[]>('/admin/finance/payment-issues'),
  });
  return (
    <div className="card p-4">
      <p className="text-[13px] text-muted mb-3">
        A chargeback means the traveller&apos;s bank or PayPal pulled the money back. The vendor isn&apos;t debited automatically:
        agree it with them, then record it as a ledger adjustment.
      </p>
      {isLoading ? (
        <p className="text-[13px] text-muted">Loading…</p>
      ) : isError ? (
        <InlineErrorBanner className="" message="Couldn't load payment issues." onRetry={() => refetch()} />
      ) : (
        <DataTable
          rows={data ?? []}
          rowKey={(i) => i.eventId}
          empty={<EmptyState title="No payment issues" body="Every gateway notification so far was applied normally." />}
          columns={[
            { key: 'when', header: 'Received', sortValue: (i) => i.receivedAt, render: (i) => formatLocalDateTime(i.receivedAt) },
            { key: 'gw', header: 'Gateway', render: (i) => i.gateway },
            {
              key: 'booking', header: 'Booking',
              render: (i) => (i.bookingCode ? <span><span className="font-mono text-[12px]">{i.bookingCode}</span> · {i.vendorName}</span> : '—'),
            },
            { key: 'amount', header: 'Payment', align: 'right', render: (i) => (i.currency ? <Money minor={i.amountMinor} currency={i.currency} /> : '—') },
            {
              key: 'what', header: 'What happened',
              render: (i) => (
                <span className="flex items-center gap-2">
                  {i.status === 'chargeback' && <StatusPill status="chargeback" />}
                  <span>{i.outcome}</span>
                </span>
              ),
            },
          ]}
        />
      )}
    </div>
  );
}

const REJECTION_REASONS: Record<string, string> = {
  bad_signature: 'Signature did not match',
  bad_request: 'Malformed request',
  unknown_gateway: 'Unknown gateway',
  verify_failed: 'Gateway check failed',
  unknown_order: 'Unknown order',
  amount_mismatch: 'Amount did not match',
};

function WebhookRejections() {
  const [days, setDays] = useState(7);
  const { data, isLoading, isError, refetch } = useQuery<WebhookRejectionsResponse>({
    queryKey: ['webhook-rejections', days],
    queryFn: () => api.get<WebhookRejectionsResponse>(`/admin/finance/webhook-rejections?days=${days}`),
  });
  const counts = data?.counts ?? [];
  return (
    <div className="card p-4">
      <p className="text-[13px] text-muted mb-3">
        Payment notifications the API refused. A few bad signatures are usually scanners. A run of them from one gateway,
        or any unknown order or amount mismatch, can mean a misconfigured secret or a payment that was never applied.
      </p>
      <div className="flex items-center gap-2 mb-3 text-[13px]">
        <label htmlFor="rej-days">Show the last</label>
        <select id="rej-days" className="input w-auto" value={days} onChange={(e) => setDays(Number(e.target.value))}>
          <option value={1}>1 day</option>
          <option value={7}>7 days</option>
          <option value={30}>30 days</option>
          <option value={90}>90 days</option>
        </select>
      </div>
      {counts.length > 0 && (
        <ul className="text-[13px] mb-3 space-y-1">
          {counts.map((c) => (
            <li key={`${c.endpoint}-${c.gateway}-${c.reason}`}>
              <span className="font-medium">{c.count}</span> · {c.gateway || '—'} · {c.endpoint} · {REJECTION_REASONS[c.reason] ?? c.reason}
            </li>
          ))}
        </ul>
      )}
      {isLoading ? (
        <p className="text-[13px] text-muted">Loading…</p>
      ) : isError ? (
        <InlineErrorBanner className="" message="Couldn't load rejected webhooks." onRetry={() => refetch()} />
      ) : (
        <DataTable
          rows={data?.rejections ?? []}
          rowKey={(r) => String(r.id)}
          empty={<EmptyState title="No rejected webhooks" body="Every payment notification in this period passed its checks." />}
          columns={[
            { key: 'when', header: 'Received', sortValue: (r) => r.receivedAt, render: (r) => formatLocalDateTime(r.receivedAt) },
            { key: 'gw', header: 'Gateway', render: (r) => r.gateway || '—' },
            { key: 'endpoint', header: 'Endpoint', render: (r) => r.endpoint },
            { key: 'reason', header: 'Reason', render: (r) => REJECTION_REASONS[r.reason] ?? r.reason },
            { key: 'order', header: 'Order', render: (r) => (r.orderRef ? <span className="font-mono text-[12px]">{r.orderRef}</span> : '—') },
            { key: 'ip', header: 'From', render: (r) => <span className="font-mono text-[12px]">{r.remoteIp || '—'}</span> },
            { key: 'detail', header: 'Detail', render: (r) => <span className="text-[12px] text-muted">{r.detail || '—'}</span> },
          ]}
        />
      )}
    </div>
  );
}
