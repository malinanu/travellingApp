'use client';

// Deals 6/8: how close the business is to the end of its free period for
// deals (GET /vendor/deals-access). Listing is always free; deals are free
// until the monthly staff-scanned visits or the months after the first
// deal run out, whichever comes first. After that new deals need the tier's
// plan. Shown on Plan & billing (full) and the dashboard (compact, only
// once it matters).

import Link from 'next/link';
import { useQuery } from '@tanstack/react-query';
import { Tag } from 'lucide-react';

import { formatCurrency } from '@spotto/shared';
import type { VendorDealsAccess } from '@spotto/shared';
import { api } from '../lib/api';

export function useDealsAccess(enabled = true) {
  return useQuery<VendorDealsAccess>({
    queryKey: ['deals-access'],
    queryFn: () => api.get<VendorDealsAccess>('/vendor/deals-access'),
    enabled,
    staleTime: 60_000,
  });
}

function fmtDate(iso?: string) {
  return iso ? new Date(iso).toLocaleDateString('en-GB', { day: 'numeric', month: 'short', year: 'numeric' }) : '';
}

function priceText(a: VendorDealsAccess) {
  const plan = a.tierName ? `your ${a.tierName} plan` : 'your plan';
  return a.monthlyPrice > 0 ? `${plan} (${formatCurrency(a.monthlyPrice)} a month)` : plan;
}

/** One line saying where the business is with free deals. */
export function dealsAccessLine(a: VendorDealsAccess): string {
  switch (a.status) {
    case 'not_started':
      return `Deals are free to start. Your free period begins with your first deal and lasts ${a.freeMonths} months, or until ${a.visitLimit} staff-scanned visits in a month.`;
    case 'free':
      return `Free until ${fmtDate(a.freeEndsAt)}, or until ${a.visitLimit} staff-scanned visits in a month, whichever comes first. After that, new deals need ${priceText(a)}.`;
    case 'subscribed':
      return a.inFreePeriod
        ? `Your plan covers your deals. Your free period runs until ${fmtDate(a.freeEndsAt)}.`
        : 'Your plan covers your deals.';
    default:
      return `Your free period ended${a.endedAt ? ` on ${fmtDate(a.endedAt)}` : ''}. To put out new deals, pay for ${priceText(a)}. Your listing stays free, and deals already running keep going until they end.`;
  }
}

function VisitsBar({ a }: { a: VendorDealsAccess }) {
  const pct = a.visitLimit > 0 ? Math.min(100, Math.round((a.scannedThisMonth / a.visitLimit) * 100)) : 0;
  return (
    <div className="mt-3">
      <div className="flex justify-between text-[12.5px] font-bold text-muted mb-1">
        <span>Staff-scanned visits this month</span>
        <span>{a.scannedThisMonth} of {a.visitLimit}</span>
      </div>
      <div className="h-2 rounded-full bg-sand overflow-hidden" role="progressbar" aria-valuemin={0} aria-valuemax={a.visitLimit} aria-valuenow={a.scannedThisMonth}>
        <div className="h-full rounded-full bg-accent" style={{ width: `${pct}%` }} />
      </div>
    </div>
  );
}

/** The free period card for Plan & billing. */
export function DealsFreePeriodCard() {
  const { data: a, isError } = useDealsAccess();
  if (isError) return <p className="text-[13px] text-muted font-semibold mb-5">Couldn&apos;t load your free period for deals.</p>;
  if (!a) return null;
  const locked = a.status === 'needs_subscription';
  return (
    <div className={`card p-5 mb-5 ${locked ? 'border-coral/40' : ''}`}>
      <p className="text-[12px] font-extrabold text-muted uppercase tracking-wider">Deals</p>
      <p className="text-[17px] font-extrabold mt-0.5">
        {a.status === 'not_started' && 'Free to start'}
        {a.status === 'free' && 'Free period'}
        {a.status === 'subscribed' && 'Covered by your plan'}
        {locked && 'Free period ended'}
      </p>
      <p className="text-[13px] text-muted font-semibold mt-0.5">{dealsAccessLine(a)}</p>
      {(a.status === 'free' || a.status === 'not_started') && <VisitsBar a={a} />}
    </div>
  );
}

/** A compact note for the dashboard, shown only when the free period is
 * nearly over or has ended without a plan. */
export function DealsFreePeriodNotice({ enabled }: { enabled: boolean }) {
  const { data: a } = useDealsAccess(enabled);
  if (!a) return null;
  const nearVisits = a.status === 'free' && a.visitLimit - a.scannedThisMonth <= Math.max(1, Math.ceil(a.visitLimit / 6));
  const nearDate = a.status === 'free' && !!a.freeEndsAt && new Date(a.freeEndsAt).getTime() - Date.now() < 14 * 86_400_000;
  if (a.status !== 'needs_subscription' && !nearVisits && !nearDate) return null;
  return (
    <div className="rounded-2xl p-5 bg-[#fff8e6] border border-[#f6b81e] text-[#7a5900]">
      <h3 className="font-extrabold text-[16px] mb-1 flex items-center gap-2">
        <Tag size={17} /> {a.status === 'needs_subscription' ? 'Free period for deals ended' : 'Free deals end soon'}
      </h3>
      <p className="text-[13.5px] font-medium mb-3">{dealsAccessLine(a)}</p>
      {a.status === 'free' && <VisitsBar a={a} />}
      <Link href="/subscription" className="btn-accent rounded-xl px-4 py-2 text-[13px] font-extrabold inline-flex items-center gap-1.5 mt-3">
        Plan &amp; billing
      </Link>
    </div>
  );
}
