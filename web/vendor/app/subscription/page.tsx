'use client';

// Plan & billing. The business is in one tier (small cafe, mid-range, upper
// range by default), set by the admin team; this page shows that tier's
// price and features from /vendor/billing (the same LKR catalogue admins
// edit in the package builder) and lets the owner pay for it. Paying hands the owner
// to PayHere through a server-signed form; the plan only changes when
// PayHere confirms the payment to our API, so after returning we poll until
// that confirmation lands instead of trusting the redirect.

import { useEffect, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { AlertTriangle, Check, CreditCard, Crown, Loader2, ShieldCheck, Sparkles, Zap, LucideIcon } from 'lucide-react';

import { formatCurrency, BRAND_NAME, INTERVAL_NOUN, packagePrice, sixMonthDeal, errorMessage } from '@spotto/shared';
import type { BillingInterval, CheckoutForm, VendorBilling, VendorPackage } from '@spotto/shared';
import { DealsFreePeriodCard } from '../../components/deals-free-period';
import { LoadError } from '../../components/load-error';
import Shell, { RoleLockedCard, useMe } from '../../components/shell';
import { api } from '../../lib/api';

const ICONS: Record<string, LucideIcon> = { starter: Zap, growth: Sparkles, pro: Crown };

/** Posts the signed fields to PayHere's checkout page. */
function submitToPayHere(form: CheckoutForm) {
  const el = document.createElement('form');
  el.method = 'POST';
  el.action = form.action;
  for (const [name, value] of Object.entries(form.fields)) {
    const input = document.createElement('input');
    input.type = 'hidden';
    input.name = name;
    input.value = value;
    el.appendChild(input);
  }
  document.body.appendChild(el);
  el.submit();
}

function fmtDate(iso?: string) {
  return iso ? new Date(iso).toLocaleDateString('en-GB', { day: 'numeric', month: 'short', year: 'numeric' }) : '—';
}

export default function SubscriptionPage() {
  const qc = useQueryClient();
  const { data: me } = useMe();
  const isOwner = me?.vendorRole === 'owner';
  const [interval, setInterval] = useState<BillingInterval>('monthly');
  // ?checkout=<orderId> after PayHere sends the owner back.
  const [returned, setReturned] = useState<{ orderId: string; cancelled: boolean } | null>(null);
  const [waitedMs, setWaitedMs] = useState(0);

  useEffect(() => {
    const p = new URLSearchParams(window.location.search);
    const orderId = p.get('checkout');
    if (orderId) setReturned({ orderId, cancelled: p.get('cancelled') === '1' });
  }, []);

  const confirmedOrder = (b?: VendorBilling) =>
    !!returned && !!b?.transactions.some((t) => t.orderId === returned.orderId && t.status !== 'pending');
  const waiting = !!returned && !returned.cancelled && waitedMs < 90_000;

  const { data: billing, isLoading, isError, refetch, isFetching } = useQuery<VendorBilling>({
    queryKey: ['billing'],
    queryFn: () => api.get<VendorBilling>('/vendor/billing'),
    enabled: isOwner,
    // While PayHere's confirmation is on its way, check every 3 seconds.
    refetchInterval: (q) => (waiting && !confirmedOrder(q.state.data) ? 3000 : false),
  });

  useEffect(() => {
    if (!waiting || confirmedOrder(billing)) return;
    const t = setTimeout(() => setWaitedMs((ms) => ms + 3000), 3000);
    return () => clearTimeout(t);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [waiting, billing, waitedMs]);

  const checkout = useMutation({
    mutationFn: (v: { pkg: string; interval: BillingInterval }) =>
      api.post<CheckoutForm | { status: string }>('/vendor/billing/checkout', { package: v.pkg, interval: v.interval }),
    onSuccess: (res) => {
      if ('action' in res) submitToPayHere(res);
      else qc.invalidateQueries({ queryKey: ['billing'] });
    },
  });
  const cancel = useMutation({
    mutationFn: () => api.post('/vendor/billing/cancel', {}),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['billing'] });
      qc.invalidateQueries({ queryKey: ['business'] });
    },
  });

  if (me && !isOwner) {
    return (
      <Shell>
        <h1 className="text-2xl font-extrabold font-display mb-5">Plan &amp; billing</h1>
        <RoleLockedCard what="Plan & billing" />
      </Shell>
    );
  }

  // A failed load must not read as being on some tier.
  const billingFailed = isError && !billing;
  const sub = billing?.subscription;
  const paidActive = !!sub && ['active', 'past_due', 'cancelled'].includes(sub.status);
  // The vendor's own tier: the only package it can pay for.
  const current = billing?.tier ?? billing?.packages.find((p) => p.slug === billing.currentPackage);
  const confirmed = confirmedOrder(billing);
  const lastTx = billing?.transactions.find((t) => t.orderId === returned?.orderId);
  // The six-month seasonal option shows only once an admin has priced it
  // on at least one package (or the vendor is already on it).
  const offersSixMonth = (current?.sixMonthPrice ?? 0) > 0 || sub?.interval === 'six_month';
  const intervals: BillingInterval[] = offersSixMonth ? ['monthly', 'six_month', 'yearly'] : ['monthly', 'yearly'];
  const shownInterval: BillingInterval = intervals.includes(interval) ? interval : 'monthly';

  return (
    <Shell>
      <div className="mb-5 flex flex-wrap items-start justify-between gap-3">
        <div>
          <h1 className="text-2xl font-extrabold font-display">Plan &amp; billing</h1>
          <p className="text-muted font-semibold mt-0.5">Prices in Sri Lankan rupees. Pay by card through PayHere.</p>
        </div>
        {billing?.sandbox && (
          <span className="rounded-full bg-[#fbeec4] px-3 py-1 text-[12px] font-extrabold text-ink">PayHere sandbox: test cards only</span>
        )}
      </div>

      {returned?.cancelled && (
        <Banner tone="muted" icon={AlertTriangle} title="Payment cancelled">
          You left PayHere before paying, so nothing was charged and your plan hasn't changed.
        </Banner>
      )}
      {returned && !returned.cancelled && !confirmed && waiting && (
        <Banner tone="info" icon={Loader2} spin title="Confirming your payment…">
          PayHere is confirming the payment with us. This usually takes a few seconds; you can stay on this page.
        </Banner>
      )}
      {returned && !returned.cancelled && !confirmed && !waiting && (
        <Banner tone="muted" icon={AlertTriangle} title="Still waiting for PayHere">
          We haven't received the confirmation yet. If your card was charged, your plan will update shortly; refresh this page in a minute.
        </Banner>
      )}
      {confirmed && lastTx?.status === 'succeeded' && (
        <Banner tone="success" icon={ShieldCheck} title="Payment received">
          Your {current?.name ?? ''} plan is paid and active. A receipt is on its way to your email.
        </Banner>
      )}
      {confirmed && lastTx && lastTx.status !== 'succeeded' && (
        <Banner tone="danger" icon={AlertTriangle} title="Payment didn't go through">
          PayHere reported the payment as {lastTx.status}. You weren't charged; please try again or use another card.
        </Banner>
      )}
      {billing && !billing.paymentsEnabled && (
        <Banner tone="muted" icon={CreditCard} title="Online payments aren't switched on yet">
          You can see your tier's price below, but card payments open soon. To pay now, contact the {BRAND_NAME} team.
        </Banner>
      )}

      {billingFailed && (
        <div className="mb-5">
          <LoadError what="your plan" onRetry={() => refetch()} retrying={isFetching} />
        </div>
      )}

      {/* Current plan */}
      <div className="card p-5 mb-5 flex flex-wrap items-center justify-between gap-4">
        <div>
          <p className="text-[12px] font-extrabold text-muted uppercase tracking-wider">Your tier</p>
          <p className="text-[20px] font-extrabold mt-0.5">
            {isLoading ? '…' : billingFailed ? '—' : current?.name ?? billing?.currentPackage ?? '—'}
            {sub?.provider === 'manual' && paidActive && <span className="ml-2 text-[12px] font-bold text-muted">(complimentary)</span>}
          </p>
          <p className="text-[13px] text-muted font-semibold mt-0.5">
            {billing && !paidActive && `Your tier is set by the ${BRAND_NAME} team. To change it, contact us.`}
            {paidActive && sub?.status === 'past_due' &&
              `Last payment failed. Your plan stays active until ${fmtDate(new Date(new Date(sub.currentPeriodEnd ?? Date.now()).getTime() + 7 * 86_400_000).toISOString())}; please update your card at PayHere.`}
            {paidActive && sub?.status !== 'past_due' && sub?.cancelAtPeriodEnd &&
              `Paid until ${fmtDate(sub.currentPeriodEnd)}. You won't be charged again.`}
            {paidActive && sub?.status === 'active' && !sub.cancelAtPeriodEnd &&
              `${formatCurrency(sub.amount)} every ${INTERVAL_NOUN[sub.interval] ?? 'month'} · renews ${fmtDate(sub.currentPeriodEnd)}`}
          </p>
        </div>
        {paidActive && !sub?.cancelAtPeriodEnd && sub?.provider === 'payhere' && (
          <button
            className="btn btn-secondary"
            disabled={cancel.isPending}
            onClick={() => {
              if (window.confirm(`Cancel your ${current?.name ?? ''} plan? You keep it until ${fmtDate(sub?.currentPeriodEnd)} and won't be charged again.`)) {
                cancel.mutate();
              }
            }}
          >
            {cancel.isPending ? 'Cancelling…' : 'Cancel plan'}
          </button>
        )}
      </div>
      {cancel.isError && <p className="text-[13px] font-bold text-coral mb-4">{errorMessage(cancel.error)}</p>}

      {/* Deals: free period, then the tier's plan (deals_free_period.go) */}
      <DealsFreePeriodCard />

      {/* Interval toggle */}
      <div className="flex flex-wrap items-center gap-2 mb-4" role="radiogroup" aria-label="Billing interval">
        {intervals.map((iv) => (
          <button
            key={iv}
            role="radio"
            aria-checked={shownInterval === iv}
            onClick={() => setInterval(iv)}
            className={`rounded-xl border px-4 py-2 text-[13.5px] font-extrabold transition-colors ${
              shownInterval === iv ? 'border-accent bg-accent text-white' : 'border-line bg-white text-ink hover:border-accent'
            }`}
          >
            {iv === 'monthly' ? 'Monthly' : iv === 'six_month' ? 'Six months · seasonal' : 'Yearly'}
          </button>
        ))}
      </div>

      {current && (
        <div className="max-w-md mb-6">
          <TierCard
            pkg={current}
            interval={shownInterval}
            paying={paidActive && !sub?.cancelAtPeriodEnd && (sub?.interval === shownInterval || sub?.provider === 'manual')}
            disabled={!billing?.paymentsEnabled}
            pending={checkout.isPending}
            onPay={() => checkout.mutate({ pkg: current.slug, interval: shownInterval })}
          />
        </div>
      )}
      {checkout.isError && <p className="text-[13px] font-bold text-coral mb-4">{errorMessage(checkout.error)}</p>}

      {/* Payment history */}
      <div className="card p-5">
        <h2 className="font-extrabold text-[15px] mb-3">Payment history</h2>
        {billingFailed ? (
          <p className="text-[13px] text-muted font-semibold">Your payments show once your plan loads.</p>
        ) : (billing?.transactions ?? []).length === 0 ? (
          <p className="text-[13px] text-muted font-semibold">No payments yet.</p>
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full text-[13px]">
              <thead>
                <tr className="text-left text-muted font-extrabold">
                  <th className="py-2 pr-4">Date</th>
                  <th className="py-2 pr-4">Description</th>
                  <th className="py-2 pr-4">Amount</th>
                  <th className="py-2">Status</th>
                </tr>
              </thead>
              <tbody>
                {billing!.transactions.map((t) => (
                  <tr key={t.id} className="border-t border-line">
                    <td className="py-2 pr-4 font-semibold">{fmtDate(t.createdAt)}</td>
                    <td className="py-2 pr-4 font-semibold">{t.description}</td>
                    <td className="py-2 pr-4 font-bold">{formatCurrency(t.amountCents / 100, t.currency)}</td>
                    <td className="py-2 font-bold capitalize">{t.status}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </div>
    </Shell>
  );
}

function TierCard({ pkg, interval, paying, disabled, pending, onPay }: {
  pkg: VendorPackage;
  interval: BillingInterval;
  /** Already paid for on this billing period. */
  paying: boolean;
  disabled: boolean;
  pending: boolean;
  onPay: () => void;
}) {
  const Icon = ICONS[pkg.slug] ?? Sparkles;
  const price = packagePrice(pkg, interval);
  // A tier with no price for this interval isn't sold on it.
  const notOffered = price === 0;
  const deal = interval === 'six_month' ? sixMonthDeal(pkg) : null;
  return (
    <div className="card p-5 flex flex-col">
      <span className="w-10 h-10 rounded-xl bg-accent-tint text-accent flex items-center justify-center mb-3">
        <Icon size={20} />
      </span>
      <h3 className="font-extrabold text-[17px]">{pkg.name}</h3>
      <p className="text-[12.5px] text-muted font-semibold mt-0.5">{pkg.tagline}</p>
      <p className="mt-3">
        <span className="text-[28px] font-extrabold">{notOffered ? '—' : formatCurrency(price)}</span>
        {price > 0 && <span className="text-[12.5px] text-muted font-bold"> / {INTERVAL_NOUN[interval]}</span>}
      </p>
      {deal && (
        <p className="text-[12.5px] font-bold text-muted mt-0.5">
          {formatCurrency(deal.perMonth)} a month
          {deal.saving > 0 && (
            <span className="text-accent"> · save {formatCurrency(deal.saving)} ({deal.savingPct}%) vs monthly</span>
          )}
        </p>
      )}
      {notOffered && (
        <p className="text-[12.5px] font-bold text-muted mt-0.5">
          Not offered {interval === 'six_month' ? 'for six months' : 'on this billing'}. Choose another billing period.
        </p>
      )}
      <ul className="space-y-2 my-4 text-[13px] flex-1">
        {pkg.features.map((f) => (
          <li key={f.id} className="flex items-start gap-2">
            <Check size={15} className="text-accent shrink-0 mt-0.5" />
            <span className="font-semibold">{f.name}</span>
          </li>
        ))}
      </ul>
      <button className="btn btn-primary w-full" disabled={paying || disabled || pending || notOffered} onClick={onPay}>
        {paying ? 'Paid' : pending ? 'Opening PayHere…' : notOffered ? 'Not offered' : `Pay for ${pkg.name}`}
      </button>
    </div>
  );
}

function Banner({ tone, icon: Icon, spin, title, children }: {
  tone: 'info' | 'success' | 'danger' | 'muted';
  icon: LucideIcon;
  spin?: boolean;
  title: string;
  children: React.ReactNode;
}) {
  const tones = {
    info: 'bg-accent-tint border-accent/20',
    success: 'bg-emerald-50 border-emerald-200',
    danger: 'bg-red-50 border-red-200',
    muted: 'bg-white border-line',
  } as const;
  return (
    <div className={`mb-4 rounded-2xl border p-4 flex items-start gap-3 ${tones[tone]}`} role="status">
      <Icon size={20} className={`shrink-0 mt-0.5 ${spin ? 'animate-spin' : ''}`} />
      <div>
        <p className="font-extrabold text-[14.5px]">{title}</p>
        <p className="text-[13px] font-semibold text-ink-soft mt-0.5">{children}</p>
      </div>
    </div>
  );
}
