'use client';

// Deals 6/8: the free period for deals (GET/PUT /admin/settings/deals).
// Listing is always free; deals are free until a vendor reaches the
// visits below in one calendar month or the months after its first deal,
// whichever comes first. After that, new deals need the vendor's tier plan
// (the price is the tier's, set in the package builder above).

import { useQuery } from '@tanstack/react-query';
import { useEffect, useState } from 'react';

import type { DealsSettings } from '@spotto/shared';
import { InlineErrorBanner } from './route-status';
import { hasAdminPerm, useMe } from './shell';
import { api } from '../lib/api';
import { errorMessage } from '@spotto/shared';

const panel = 'rounded-[14px] border border-line bg-surface';

export default function DealsSettingsForm() {
  const { data: me } = useMe();
  const canEdit = hasAdminPerm(me, 'packages.manage');
  const q = useQuery<{ config: DealsSettings; defaults: DealsSettings }>({
    queryKey: ['admin-deals-settings'],
    queryFn: () => api.get('/admin/settings/deals'),
  });
  const [c, setC] = useState<DealsSettings | undefined>(q.data?.config);
  const [busy, setBusy] = useState(false);
  const [msg, setMsg] = useState('');
  useEffect(() => { setC(q.data?.config); }, [q.data]);
  if (!c && q.isError) return <InlineErrorBanner className="" message="Couldn't load the deals settings." onRetry={() => q.refetch()} />;
  if (!c) return <div className={`${panel} p-8 text-center text-muted`}>Loading…</div>;

  async function save() {
    setBusy(true);
    setMsg('');
    try {
      await api.put('/admin/settings/deals', c);
      setMsg('Saved. Vendors see the new limits straight away; free periods that now pass them end within the hour.');
      q.refetch();
    } catch (e) {
      setMsg(errorMessage(e, 'Could not save.'));
    } finally {
      setBusy(false);
    }
  }

  const d = q.data?.defaults;
  const label = 'block text-[12.5px] font-semibold text-ink-soft mb-1';
  const hint = 'text-[12px] text-muted mt-1';
  const num = (key: keyof DealsSettings, min: number, max: number) => (
    <input type="number" min={min} max={max} className="input w-40" disabled={!canEdit} value={c[key]}
      onChange={(e) => setC({ ...c, [key]: Math.min(max, Math.max(min, Math.round(Number(e.target.value || 0)))) })} />
  );
  return (
    <div className={`${panel} p-6 max-w-xl space-y-4 mt-6`}>
      <div>
        <h2 className="text-[15px] font-extrabold">Free period for deals</h2>
        <p className="text-[13px] text-muted mt-1">
          Listing is always free. Deals are free until either limit below, whichever comes first. Only staff scans of a
          coupon at the counter count as visits. After that, new deals need the vendor&apos;s tier plan; its listing and
          running deals stay.
        </p>
      </div>
      <div>
        <label className={label}>Staff-scanned visits in a calendar month</label>
        {num('freeVisitsPerMonth', 1, 100000)}
        <p className={hint}>Reaching this in any one month ends the free period.{d ? ` Default ${d.freeVisitsPerMonth}.` : ''}</p>
      </div>
      <div>
        <label className={label}>Months after the first deal</label>
        {num('freeMonths', 1, 60)}
        <p className={hint}>{d ? `Default ${d.freeMonths}.` : ''}</p>
      </div>
      <div>
        <label className={label}>Heads-up when this many visits are left</label>
        {num('warnVisitsLeft', 0, Math.max(0, c.freeVisitsPerMonth - 1))}
        <p className={hint}>Emails and notifies the vendor once a month. 0 = off.{d ? ` Default ${d.warnVisitsLeft}.` : ''}</p>
      </div>
      <div>
        <label className={label}>Heads-up this many days before the months run out</label>
        {num('warnDaysLeft', 0, 90)}
        <p className={hint}>0 = off.{d ? ` Default ${d.warnDaysLeft}.` : ''}</p>
      </div>
      <div>
        <label className={label}>Days before a deal with no end date ends</label>
        {num('openEndedDealDays', 0, 365)}
        <p className={hint}>
          For vendors without a plan once the free period ends. Deals with an end date run to it. 0 = keep running.
          {d ? ` Default ${d.openEndedDealDays}.` : ''}
        </p>
      </div>
      <div className="pt-2 border-t border-line">
        <h3 className="text-[14px] font-extrabold mt-2">Loyalty card</h3>
        <p className="text-[13px] text-muted mt-1">
          Vendors set the stamps and reward; staff stamp the card with the coupon scanner. A loyalty scan counts as a
          visit above only when the guest also used a coupon in the same visit, and then once.
        </p>
      </div>
      <div>
        <label className={label}>Minutes before the same guest can get another stamp</label>
        {num('loyaltyStampGapMinutes', 1, 1440)}
        <p className={hint}>Stops two stamps in one visit.{d ? ` Default ${d.loyaltyStampGapMinutes}.` : ''}</p>
      </div>
      <div>
        <label className={label}>Minutes a coupon and a stamp count as one visit</label>
        {num('loyaltySameVisitMinutes', 1, 1440)}
        <p className={hint}>{d ? `Default ${d.loyaltySameVisitMinutes}.` : ''}</p>
      </div>
      <div>
        <label className={label}>Seconds a guest&apos;s loyalty QR works</label>
        {num('loyaltyQrSeconds', 30, 900)}
        <p className={hint}>The app shows a new QR before it runs out, so a screenshot can&apos;t be reused.{d ? ` Default ${d.loyaltyQrSeconds}.` : ''}</p>
      </div>
      {msg && <p className="text-[13px] font-semibold">{msg}</p>}
      {canEdit && <button type="button" className="btn btn-primary" disabled={busy} onClick={save}>{busy ? 'Saving…' : 'Save'}</button>}
    </div>
  );
}
