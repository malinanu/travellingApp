'use client';

// What the daily payment reconciliation (scheduled task payment_reconcile)
// found: checkouts left pending and renewals that never arrived, checked
// against PayHere and PayPal. The job never charges or refunds anyone; it
// closes checkouts the gateway shows as unpaid, records payments the gateway
// confirms where that only changes Spotto's own records, and lists the rest
// here for a person.

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';

import { DataTable, EmptyState, Money, formatLocalDateTime, useConfirm } from '@spotto/shared';
import { InlineErrorBanner } from '../../components/route-status';
import { api } from '../../lib/api';

interface ReconFlag {
  id: string;
  subjectKind: string;
  subjectId: string;
  problem: string;
  gateway: string;
  vendorId: string;
  vendorName: string;
  subjectLabel: string;
  localStatus: string;
  gatewayStatus: string;
  gatewayPaymentId: string;
  amountMinor: number;
  currency: string;
  detail: string;
  action: string;
  stuckSince?: string;
  firstSeenAt: string;
  lastSeenAt: string;
  resolvedAt?: string;
  resolvedBy: string;
  resolution: string;
}

const PROBLEMS: Record<string, string> = {
  paid_not_recorded: 'Paid, not recorded',
  paid_more_than_once: 'Paid more than once',
  amount_mismatch: 'Amount differs',
  approved_not_captured: 'Approved, never captured',
  gateway_pending: 'Still pending at gateway',
  refunded_at_gateway: 'Refunded at gateway',
  chargeback_at_gateway: 'Chargeback at gateway',
  unknown_gateway_status: 'Unknown gateway status',
  renewal_missing: 'Renewal missing',
  lookup_unavailable: 'Gateway can’t be checked',
  fixed_recorded_payment: 'Fixed: payment recorded',
};

const GATEWAYS: Record<string, string> = { payhere: 'PayHere', paypal: 'PayPal' };

export default function PaymentReconciliation({ canAct }: { canAct: boolean }) {
  const qc = useQueryClient();
  const [confirm, dialog] = useConfirm();
  const [showResolved, setShowResolved] = useState(false);
  const [error, setError] = useState('');
  const { data = [], isLoading, isError, refetch } = useQuery<ReconFlag[]>({
    queryKey: ['payment-recon'],
    queryFn: () => api.get<ReconFlag[]>('/admin/finance/reconciliation?days=14'),
  });
  const act = useMutation({
    mutationFn: ({ id, action, note }: { id: string; action: 'resolve' | 'apply'; note?: string }) =>
      api.post(`/admin/finance/reconciliation/${id}/${action}`, { note: note ?? '' }),
    onSuccess: () => {
      setError('');
      qc.invalidateQueries({ queryKey: ['payment-recon'] });
      qc.invalidateQueries({ queryKey: ['payment-issues'] });
      qc.invalidateQueries({ queryKey: ['admin-refunds'] });
    },
    onError: (e: unknown) => setError(e instanceof Error ? e.message : 'That didn’t work. Try again.'),
  });
  const open = data.filter((f) => !f.resolvedAt);
  const resolved = data.filter((f) => !!f.resolvedAt);
  const rows = showResolved ? resolved : open;

  return (
    <div className="card p-4 mb-4">
      {dialog}
      <div className="flex flex-wrap items-baseline justify-between gap-2 mb-2">
        <h2 className="font-bold text-[15px]">Daily payment check</h2>
        <label className="flex items-center gap-2 text-[13px]">
          <input type="checkbox" checked={showResolved} onChange={(e) => setShowResolved(e.target.checked)} />
          Show fixed and resolved (last 14 days, {resolved.length})
        </label>
      </div>
      <p className="text-[13px] text-muted mb-3">
        Once a day the checkouts still pending and the plans that didn&apos;t renew are checked against PayHere and PayPal.
        Checkouts the gateway shows as unpaid are closed, and payments it confirms are recorded where that changes nothing
        but the app&apos;s own records. Nobody is charged or refunded by the check; everything else waits here.
      </p>
      {error && <p className="text-[13px] text-rose-600 mb-2" role="alert">{error}</p>}
      {isError ? <InlineErrorBanner className="" message="Couldn't load the daily payment check." onRetry={() => refetch()} /> : <DataTable
        loading={isLoading}
        rows={rows}
        rowKey={(f) => f.id}
        empty={showResolved
          ? <EmptyState title="Nothing resolved lately" body="Fixes the check made and flags resolved in the last 14 days show here." />
          : <EmptyState title="Nothing to check" body="The last daily check found no payment left half-way." />}
        columns={[
          {
            key: 'when', header: showResolved ? 'Resolved' : 'Stuck since',
            sortValue: (f) => (showResolved ? f.resolvedAt : f.stuckSince ?? f.firstSeenAt) ?? '',
            render: (f) => formatLocalDateTime((showResolved ? f.resolvedAt : f.stuckSince ?? f.firstSeenAt) ?? f.firstSeenAt),
          },
          {
            key: 'what', header: 'What',
            render: (f) => (
              <span>
                {f.subjectLabel || f.subjectId}
                <span className="block text-[11.5px] text-muted">
                  {[GATEWAYS[f.gateway] ?? f.gateway, f.vendorName].filter(Boolean).join(' · ')}
                </span>
              </span>
            ),
          },
          { key: 'amount', header: 'Amount', align: 'right', render: (f) => (f.currency && f.amountMinor ? <Money minor={f.amountMinor} currency={f.currency} /> : '—') },
          {
            key: 'problem', header: 'Found',
            render: (f) => (
              <span>
                <span className="font-medium">{PROBLEMS[f.problem] ?? f.problem}</span>
                {f.detail && <span className="block text-[12px] text-muted">{f.detail}</span>}
                {f.gatewayPaymentId && <span className="block font-mono text-[11.5px] text-muted">{f.gatewayPaymentId}</span>}
              </span>
            ),
          },
          {
            key: 'action', header: showResolved ? 'Outcome' : 'What to do',
            render: (f) => <span className="text-[12.5px]">{showResolved ? f.resolution : f.action}</span>,
          },
          {
            key: 'buttons', header: '', align: 'right',
            render: (f) => canAct && !f.resolvedAt ? (
              <span className="inline-flex gap-1.5">
                {f.subjectKind === 'booking_payment' && f.problem === 'paid_not_recorded' && (
                  <button className="btn btn-primary" disabled={act.isPending} onClick={async () => {
                    const ok = await confirm({
                      title: `Apply this payment to ${f.subjectLabel}?`,
                      body: 'The gateway is checked again first. The booking is then confirmed, or, if it can no longer be honoured, the traveller is refunded automatically.',
                      confirmLabel: 'Apply payment',
                    });
                    if (ok) act.mutate({ id: f.id, action: 'apply' });
                  }}>Apply payment</button>
                )}
                <button className="btn" disabled={act.isPending} onClick={async () => {
                  const note = await confirm({
                    title: 'Resolve this?',
                    body: 'Only once it is settled in the gateway dashboard or with the payer. If the check finds the same problem again, it opens a new row.',
                    reasonLabel: 'What you did', confirmLabel: 'Resolve',
                  });
                  if (typeof note === 'string') act.mutate({ id: f.id, action: 'resolve', note });
                }}>Resolve</button>
              </span>
            ) : null,
          },
        ]}
      />}
    </div>
  );
}
