'use client';

// Deals 8/8: the digital loyalty card (GET/PUT /vendor/loyalty). The
// vendor sets how many stamps a card needs and the reward; guests show a
// personal QR in the app and staff stamp it on the Validate screen, the
// same scanner as coupons. The card is offered during the free period for
// deals or with a plan.

import Link from 'next/link';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Gift } from 'lucide-react';
import { useEffect, useState } from 'react';

import type { VendorLoyalty } from '@spotto/shared';
import { LoadError } from './load-error';
import { api } from '../lib/api';
import { errorMessage } from '@spotto/shared';

export function LoyaltyCardPanel({ canEdit }: { canEdit: boolean }) {
  const qc = useQueryClient();
  const q = useQuery<VendorLoyalty>({
    queryKey: ['vendor-loyalty'],
    queryFn: () => api.get<VendorLoyalty>('/vendor/loyalty'),
  });
  const [stamps, setStamps] = useState(8);
  const [reward, setReward] = useState('');
  const [active, setActive] = useState(true);
  const [msg, setMsg] = useState('');
  useEffect(() => {
    if (q.data?.program) {
      setStamps(q.data.program.stampsNeeded);
      setReward(q.data.program.reward);
      setActive(q.data.program.active);
    }
  }, [q.data]);

  const save = useMutation({
    mutationFn: () => api.put<VendorLoyalty>('/vendor/loyalty', { stampsNeeded: stamps, reward, active }),
    onSuccess: (r) => {
      qc.setQueryData(['vendor-loyalty'], r);
      qc.invalidateQueries({ queryKey: ['growth'] });
      setMsg(r.offered ? 'Saved. Guests see the card in the app.' : 'Saved.');
    },
    onError: (e) => setMsg(errorMessage(e, 'Could not save.')),
  });

  if (q.isError) return <LoadError what="the loyalty card" onRetry={() => q.refetch()} retrying={q.isFetching} />;
  const d = q.data;
  if (!d) return <div className="card p-8 text-center text-muted">Loading…</div>;

  const locked = !d.dealsAccess.canOfferDeals;
  const s = d.stats;
  const stat = (label: string, value: number) => (
    <div className="rounded-xl bg-sand/70 p-3">
      <p className="text-[20px] font-extrabold">{value}</p>
      <p className="text-[12px] font-bold text-muted">{label}</p>
    </div>
  );

  return (
    <div className="grid lg:grid-cols-[1fr_320px] gap-5 items-start">
      <div className="card p-4 sm:p-6">
        <div className="flex items-center gap-3 mb-4">
          <span className="w-10 h-10 rounded-2xl bg-accent-tint text-accent flex items-center justify-center shrink-0">
            <Gift size={20} />
          </span>
          <div>
            <h2 className="font-extrabold text-[16px]">Loyalty card</h2>
            <p className="text-[13px] text-muted font-semibold">
              Guests collect a stamp each visit by showing their card in the app. Staff scan it on the Validate screen,
              the same as a coupon.
            </p>
          </div>
        </div>

        {locked && (
          <div className="rounded-xl bg-[#fdf0cd] border border-sun/50 p-3 mb-4 text-[13px] font-semibold">
            Your free period for deals has ended, so guests don&rsquo;t see the card and staff can&rsquo;t add stamps.
            Rewards guests already earned can still be given.{' '}
            <Link href="/subscription" className="text-accent font-extrabold">Choose a plan</Link> to offer it again.
          </div>
        )}

        <form
          className="space-y-4"
          onSubmit={(e) => {
            e.preventDefault();
            setMsg('');
            save.mutate();
          }}
        >
          <div>
            <label className="block text-[13px] font-extrabold mb-1" htmlFor="loyalty-stamps">Stamps for the reward</label>
            <input
              id="loyalty-stamps"
              type="number"
              className="input w-32"
              min={d.limits.minStamps}
              max={d.limits.maxStamps}
              value={stamps}
              disabled={!canEdit}
              onChange={(e) => setStamps(Math.round(Number(e.target.value || 0)))}
            />
            <p className="text-[12px] text-muted font-semibold mt-1">
              Between {d.limits.minStamps} and {d.limits.maxStamps}. A change applies to cards started after it.
            </p>
          </div>
          <div>
            <label className="block text-[13px] font-extrabold mb-1" htmlFor="loyalty-reward">Reward</label>
            <input
              id="loyalty-reward"
              className="input w-full"
              placeholder="e.g. A free coffee"
              maxLength={d.limits.maxRewardLength}
              value={reward}
              disabled={!canEdit}
              onChange={(e) => setReward(e.target.value)}
            />
          </div>
          <label className="flex items-center gap-2 text-[13px] font-bold">
            <input type="checkbox" checked={active} disabled={!canEdit} onChange={(e) => setActive(e.target.checked)} />
            Offer the card to guests
          </label>
          {msg && <p className="text-[13px] font-semibold">{msg}</p>}
          {canEdit && (
            <button className="btn-accent px-5" disabled={save.isPending || !reward.trim()}>
              {save.isPending ? 'Saving…' : 'Save'}
            </button>
          )}
        </form>
      </div>

      <div className="card p-4 sm:p-5 space-y-3">
        <h3 className="font-extrabold text-[14px]">How it&rsquo;s going</h3>
        <div className="grid grid-cols-2 gap-2">
          {stat('Guests with a card', s.holders)}
          {stat('Rewards waiting', s.rewardsWaiting)}
          {stat('Stamps this month', s.stampsThisMonth)}
          {stat('Rewards given this month', s.rewardsGivenThisMonth)}
        </div>
        <p className="text-[12px] text-muted font-semibold">
          One stamp per guest every {d.limits.stampGapMinutes} minutes, so a double scan adds nothing. A stamp counts
          toward your free deal visits only when the guest also used a coupon that visit, and then once.
        </p>
      </div>
    </div>
  );
}
