'use client';

// Vendor self-serve ads: create a campaign (venue, offer, or a brand across
// many venues), add an image or short video, choose where it shows, submit
// it for review, then pay once it's approved. Results per day and per venue.

import { useQuery, useQueryClient } from '@tanstack/react-query';
import { ArrowLeft, Megaphone, Plus, Rocket } from 'lucide-react';
import { useEffect, useState } from 'react';

import {
  AdCampaignForm, AdCampaignRow, AdCampaignStats, AdCreativeUploader, AdPreview, AdStatusBadge, AdVenuePicker,
  categoryById, formatAdDate, formatMinor, normalizeCategories,
  type AdCampaign, type AdCampaignDetail, type AdPricing, type Offer, type PurchaseCheckout, type VendorPromotions, useCategoryTaxonomy,
} from '@spotto/shared';
import { LoadError } from '../../components/load-error';
import Shell, { RoleLockedCard, useBusiness, useMe } from '../../components/shell';
import { api } from '../../lib/api';

export default function AdsPage() {
  return (
    <Shell>
      <Ads />
    </Shell>
  );
}

function Ads() {
  useCategoryTaxonomy(api); // live categories and segments over the built-in lists
  const { data: me } = useMe();
  const { data: business } = useBusiness();
  const isStaff = me?.vendorRole === 'staff';
  const [openId, setOpenId] = useState<string | null>(null);
  const [creating, setCreating] = useState(false);

  const list = useQuery<{ campaigns: AdCampaign[]; pricing: AdPricing }>({
    queryKey: ['vendor-ads'],
    queryFn: () => api.get('/vendor/ads'),
    enabled: !isStaff,
  });
  const featuring = useQuery<{ campaigns: AdCampaign[] }>({
    queryKey: ['vendor-ads-featuring'],
    queryFn: () => api.get('/vendor/ads/featuring-me'),
    enabled: !isStaff,
  });
  const regions = useQuery<{ regions: { id: string; name: string }[] }>({
    queryKey: ['ad-regions'],
    queryFn: () => api.get('/vendor/ads-regions'),
    enabled: !isStaff,
    staleTime: 3600_000,
  });
  const offers = useQuery<Offer[]>({
    queryKey: ['vendor-offers'],
    queryFn: () => api.get('/vendor/offers'),
    enabled: !isStaff,
  });
  const promotions = useQuery<VendorPromotions>({
    queryKey: ['vendor-promotions'],
    queryFn: () => api.get('/vendor/promotions'),
    enabled: !isStaff,
  });

  if (isStaff) return <RoleLockedCard what="Ads" />;

  const canBrand = normalizeCategories(business?.category, business?.profile?.categories)
    .some((c) => categoryById(c)?.segment === 'brand');
  const pricing = list.data?.pricing;

  if (creating) {
    return (
      <div className="max-w-3xl">
        <BackLink onClick={() => setCreating(false)} />
        <h1 className="text-[24px] font-extrabold mb-1">New ad campaign</h1>
        <p className="text-muted font-semibold text-[14px] mb-6">Start with the basics. You'll add the image or video next.</p>
        <div className="card p-6">
          <AdCampaignForm api={api} base="/vendor/ads" canBrand={canBrand} offers={offers.data ?? []}
            regions={regions.data?.regions ?? []} pricing={pricing}
            onSaved={(c) => { setCreating(false); setOpenId(c.id); list.refetch(); }}
            onCancel={() => setCreating(false)} />
        </div>
      </div>
    );
  }

  if (openId) {
    return (
      <CampaignDetail id={openId} canBrand={canBrand} isOwner={me?.vendorRole === 'owner'} offers={offers.data ?? []}
        regions={regions.data?.regions ?? []} pricing={pricing} promotions={promotions.data}
        onPromotionUsed={() => promotions.refetch()}
        onBack={() => { setOpenId(null); list.refetch(); }} />
    );
  }

  const campaigns = list.data?.campaigns ?? [];
  return (
    <div className="max-w-4xl">
      <div className="flex flex-wrap items-start justify-between gap-4 mb-6">
        <div>
          <h1 className="text-[24px] font-extrabold">Ads</h1>
          <p className="text-muted font-semibold text-[14px]">
            Show a full-width image or short video in the Spots feed, search results and Discover. You pay per 1,000 views.
          </p>
        </div>
        <button type="button" className="btn btn-primary shrink-0" onClick={() => setCreating(true)}>
          <Plus size={16} /> New campaign
        </button>
      </div>
      {promotions.data && (
        <BoostCard p={promotions.data} isOwner={me?.vendorRole === 'owner'} onChange={() => promotions.refetch()} />
      )}
      {list.isLoading ? (
        <div className="card p-8 text-center text-muted font-semibold">Loading…</div>
      ) : list.isError && !list.data ? (
        <LoadError what="your ads" onRetry={() => list.refetch()} retrying={list.isFetching} />
      ) : campaigns.length === 0 ? (
        <div className="card p-10 text-center">
          <Megaphone className="mx-auto mb-3 text-accent" size={32} />
          <h2 className="text-[18px] font-extrabold mb-1">No ads yet</h2>
          <p className="text-muted font-semibold text-[14px] mb-4">
            Promote your venue or an offer to travellers nearby.
            {pricing ? ` Campaigns start at ${formatMinor(pricing.minSpendMinor)}.` : ''}
          </p>
          <button type="button" className="btn btn-primary" onClick={() => setCreating(true)}>Create your first ad</button>
        </div>
      ) : (
        <div className="space-y-2.5">
          {campaigns.map((c) => <AdCampaignRow key={c.id} c={c} onOpen={() => setOpenId(c.id)} />)}
        </div>
      )}
      {(featuring.data?.campaigns.length ?? 0) > 0 && (
        <FeaturingMe campaigns={featuring.data!.campaigns} onChange={() => featuring.refetch()} />
      )}
    </div>
  );
}

function BackLink({ onClick }: { onClick: () => void }) {
  return (
    <button type="button" onClick={onClick} className="inline-flex items-center gap-1.5 text-[13px] font-bold text-muted mb-4 hover:text-ink">
      <ArrowLeft size={15} /> All campaigns
    </button>
  );
}

function CampaignDetail({ id, canBrand, isOwner, offers, regions, pricing, promotions, onPromotionUsed, onBack }: {
  id: string; canBrand: boolean; isOwner: boolean; offers: Offer[]; regions: { id: string; name: string }[];
  pricing?: AdPricing; promotions?: VendorPromotions; onPromotionUsed: () => void; onBack: () => void;
}) {
  const qc = useQueryClient();
  const [editing, setEditing] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [awaitingPayment, setAwaitingPayment] = useState(false);
  const q = useQuery<AdCampaignDetail>({
    queryKey: ['vendor-ad', id],
    queryFn: () => api.get(`/vendor/ads/${id}`),
    // While the buyer is paying in another tab, check for the payment.
    refetchInterval: awaitingPayment ? 4000 : false,
  });
  const detail = q.data;
  const c = detail?.campaign;

  useEffect(() => {
    if (awaitingPayment && c?.paidAt) setAwaitingPayment(false);
  }, [awaitingPayment, c?.paidAt]);

  if (!detail || !c) {
    return (
      <div className="max-w-4xl">
        <BackLink onClick={onBack} />
        {q.isError ? (
          <LoadError what="this campaign" onRetry={() => q.refetch()} retrying={q.isFetching} />
        ) : (
          <div className="card p-8 text-center text-muted font-semibold">Loading…</div>
        )}
      </div>
    );
  }
  const refresh = () => { q.refetch(); qc.invalidateQueries({ queryKey: ['vendor-ads'] }); };
  const editable = c.status === 'draft' || c.status === 'rejected';

  async function act(fn: () => Promise<unknown>) {
    setBusy(true);
    setError('');
    try {
      await fn();
      refresh();
    } catch (e) {
      setError(e instanceof Error ? e.message : 'Something went wrong.');
    } finally {
      setBusy(false);
    }
  }

  async function pay() {
    setBusy(true);
    setError('');
    // Open the window before the request so popup blockers allow it.
    const win = window.open('', '_blank');
    try {
      const info = await api.post<PurchaseCheckout>(`/vendor/ads/${c!.id}/checkout`, {});
      if (win) win.location.href = info.url;
      else window.location.href = info.url;
      setAwaitingPayment(true);
    } catch (e) {
      win?.close();
      setError(e instanceof Error ? e.message : 'Could not start the payment.');
    } finally {
      setBusy(false);
    }
  }

  const canUseIncluded = !!promotions && promotions.remaining !== 0 && promotions.campaignCreditImpressions > 0 &&
    c.totalImpressions <= promotions.campaignCreditImpressions;

  const first = c.creatives[0];
  const nearest = c.venues.find((v) => !v.optedOutAt);

  return (
    <div className="max-w-5xl">
      <BackLink onClick={onBack} />
      <div className="flex flex-wrap items-center gap-3 mb-1">
        <h1 className="text-[24px] font-extrabold">{c.name}</h1>
        <AdStatusBadge status={c.status} />
      </div>
      <p className="text-muted font-semibold text-[13.5px] mb-5">
        {formatAdDate(c.startsAt)} – {formatAdDate(c.endsAt)} · {c.totalImpressions.toLocaleString()} views ·{' '}
        {formatMinor(c.priceMinor || detail.quoteMinor)}{c.priceMinor ? '' : ' (estimate)'}
      </p>

      <StatusNotice c={c} awaitingPayment={awaitingPayment} />

      <div className="flex flex-wrap gap-2 mb-6">
        {editable && <button type="button" className="btn btn-secondary" onClick={() => setEditing(!editing)}>{editing ? 'Close settings' : 'Edit settings'}</button>}
        {editable && (
          <button type="button" className="btn btn-primary" disabled={busy} onClick={() => act(() => api.post(`/vendor/ads/${c.id}/submit`, {}))}>
            Submit for review
          </button>
        )}
        {c.status === 'pending_payment' && (isOwner ? (
          canUseIncluded ? (
            <button type="button" className="btn btn-primary" disabled={busy}
              onClick={() => act(async () => { await api.post(`/vendor/ads/${c.id}/use-credit`, {}); onPromotionUsed(); })}>
              Use an included promotion
            </button>
          ) : (
            <button type="button" className="btn btn-primary" disabled={busy} onClick={pay}>Pay {formatMinor(c.priceMinor)}</button>
          )
        ) : <span className="text-[13px] font-bold text-muted self-center">The account owner can pay for this campaign.</span>)}
        {(c.status === 'live' || c.status === 'scheduled') && (
          <button type="button" className="btn btn-secondary" disabled={busy} onClick={() => act(() => api.post(`/vendor/ads/${c.id}/pause`, { paused: true }))}>Pause</button>
        )}
        {c.status === 'paused' && (
          <button type="button" className="btn btn-primary" disabled={busy} onClick={() => act(() => api.post(`/vendor/ads/${c.id}/pause`, { paused: false }))}>Resume</button>
        )}
        {c.status === 'draft' && (
          <button type="button" className="btn btn-secondary text-rose-600" disabled={busy}
            onClick={() => { if (confirm(`Delete the draft "${c.name}"?`)) act(async () => { await api.del(`/vendor/ads/${c.id}`); onBack(); }); }}>
            Delete draft
          </button>
        )}
      </div>
      {error && <p className="text-[13px] font-bold text-rose-600 mb-4">{error}</p>}

      {editing && editable && (
        <section className="card p-6 mb-6">
          <AdCampaignForm api={api} base="/vendor/ads" campaign={c} canBrand={canBrand} offers={offers} regions={regions} pricing={pricing}
            onSaved={() => { setEditing(false); refresh(); }} onCancel={() => setEditing(false)} />
        </section>
      )}

      {c.status !== 'draft' && c.status !== 'pending_review' && c.status !== 'rejected' && (
        <section className="card p-6 mb-6">
          <h2 className="text-[16px] font-extrabold mb-4">Results</h2>
          <AdCampaignStats detail={detail} />
        </section>
      )}

      <section className="card p-6 mb-6">
        <h2 className="text-[16px] font-extrabold mb-1">Image or video</h2>
        <p className="text-[13px] text-muted font-semibold mb-4">Add up to 5. The app rotates them.</p>
        {c.creatives.length > 0 && (
          <div className="grid sm:grid-cols-2 gap-4 mb-5">
            {c.creatives.map((cr) => (
              <div key={cr.id} className="space-y-2">
                <AdPreview creative={cr} advertiser={c.advertiserName || 'Your business'} venueName={c.objective === 'brand' ? nearest?.name : undefined}
                  offerNote={c.objective === 'brand' ? nearest?.offerNote : undefined} />
                {editable && (
                  <button type="button" className="text-[12px] font-bold text-rose-600"
                    onClick={() => act(() => api.del(`/vendor/ads/${c.id}/creatives/${cr.id}`))}>Remove</button>
                )}
              </div>
            ))}
          </div>
        )}
        {editable && c.creatives.length < 5 && <AdCreativeUploader api={api} base="/vendor/ads" campaign={c} onAdded={refresh} />}
        {!editable && c.creatives.length === 0 && <p className="text-[13px] text-muted font-semibold">No creatives.</p>}
      </section>

      {c.objective === 'brand' && (
        <section className="card p-6 mb-6">
          <h2 className="text-[16px] font-extrabold mb-1">Venues</h2>
          <p className="text-[13px] text-muted font-semibold mb-4">Where people can find your brand. Tapping the ad shows the nearest one first.</p>
          <AdVenuePicker api={api} base="/vendor/ads" searchPath="/vendor/ads-venues/search" campaign={c} onSaved={refresh} />
        </section>
      )}
      {!first && editable && (
        <p className="text-[12.5px] text-muted font-semibold">Add an image or video, then submit the campaign for review. We usually review within a working day.</p>
      )}
    </div>
  );
}

function StatusNotice({ c, awaitingPayment }: { c: AdCampaign; awaitingPayment: boolean }) {
  let text = '';
  let tone = 'bg-black/[0.03] border-line';
  switch (c.status) {
    case 'rejected':
      text = `Not approved: ${c.rejectReason || 'see the note from our team'}. Fix it and submit again.`;
      tone = 'bg-rose-500/10 border-rose-500/30';
      break;
    case 'pending_review':
      text = 'Waiting for review. We check every ad before it goes live, usually within a working day.';
      break;
    case 'pending_payment':
      text = awaitingPayment
        ? 'Finish the payment in the other tab. This page updates once it goes through.'
        : `Approved. Pay ${formatMinor(c.priceMinor)} to schedule it.`;
      tone = 'bg-amber-500/10 border-amber-500/30';
      break;
    case 'scheduled':
      text = `Paid and scheduled. It goes live on ${formatAdDate(c.startsAt)}.`;
      break;
    case 'ended':
      text = c.impressionsServed >= c.totalImpressions ? 'Finished: all views delivered.' : 'Finished.';
      break;
    default:
      return null;
  }
  return <div className={`rounded-xl border px-4 py-3 text-[13.5px] font-semibold mb-5 ${tone}`}>{text}</div>;
}

function FeaturingMe({ campaigns, onChange }: { campaigns: AdCampaign[]; onChange: () => void }) {
  return (
    <section className="mt-10">
      <h2 className="text-[17px] font-extrabold mb-1">Brand campaigns featuring you</h2>
      <p className="text-muted font-semibold text-[13.5px] mb-3">These brands send people to your venue. You can leave a campaign at any time.</p>
      <div className="space-y-2">
        {campaigns.map((c) => {
          const optedOut = c.venues.some((v) => !!v.optedOutAt);
          return (
            <div key={c.id} className="card p-4 flex items-center gap-4">
              <div className="flex-1 min-w-0">
                <div className="font-extrabold text-[14.5px] truncate">{c.advertiserName} · {c.name}</div>
                <div className="text-[12.5px] text-muted font-semibold">{formatAdDate(c.startsAt)} – {formatAdDate(c.endsAt)}</div>
              </div>
              <button type="button" className="btn btn-secondary"
                onClick={async () => { await api.post(`/vendor/ads/${c.id}/opt-out`, { optOut: !optedOut }); onChange(); }}>
                {optedOut ? 'Rejoin' : 'Leave campaign'}
              </button>
            </div>
          );
        })}
      </div>
    </section>
  );
}

// BoostCard puts the vendor's place first among sponsored places in the app
// for a few days: with an included promotion when the plan has one left,
// otherwise for a one-off payment. One button either way.
function BoostCard({ p, isOwner, onChange }: { p: VendorPromotions; isOwner: boolean; onChange: () => void }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [awaiting, setAwaiting] = useState(false);
  useEffect(() => {
    if (!awaiting) return;
    const t = setInterval(onChange, 4000);
    return () => clearInterval(t);
  }, [awaiting, onChange]);
  useEffect(() => {
    if (awaiting && p.boostedUntil) setAwaiting(false);
  }, [awaiting, p.boostedUntil]);

  const included = p.remaining !== 0 && p.includedPerMonth !== 0;
  const canPay = p.boostPriceLkr > 0 && p.paymentsEnabled;
  const until = p.boostedUntil ? new Date(p.boostedUntil).toLocaleDateString(undefined, { day: 'numeric', month: 'short' }) : '';
  const left = p.includedPerMonth < 0 ? 'Unlimited promotions on your plan.'
    : p.includedPerMonth > 0 ? `${p.remaining} of ${p.includedPerMonth} included promotions left this month.` : '';
  if (!included && !canPay && !p.boostedUntil) return null;

  async function boost() {
    setBusy(true);
    setError('');
    const win = included ? null : window.open('', '_blank');
    try {
      const res = await api.post<{ checkout?: PurchaseCheckout }>('/vendor/promotions/boost', { useIncluded: included });
      if (res.checkout) {
        if (win) win.location.href = res.checkout.url;
        else window.location.href = res.checkout.url;
        setAwaiting(true);
      } else {
        onChange();
      }
    } catch (e) {
      win?.close();
      setError(e instanceof Error ? e.message : 'Could not boost your profile.');
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="card p-5 mb-6 flex flex-wrap items-center gap-4">
      <span className="w-11 h-11 rounded-xl bg-accent-tint text-accent flex items-center justify-center shrink-0"><Rocket size={22} /></span>
      <div className="flex-1 min-w-[220px]">
        <h2 className="font-extrabold text-[15px]">Boost your profile</h2>
        <p className="text-[13px] text-muted font-semibold">
          {p.boostedUntil ? `Boosted until ${until}. ` : ''}
          Show first among featured places nearby for {p.boostDays} days. {left}
          {awaiting ? ' Finish the payment in the other tab.' : ''}
        </p>
        {error && <p className="text-[12.5px] font-bold text-rose-600 mt-1">{error}</p>}
      </div>
      {isOwner ? ((included || canPay) && (
        <button type="button" className="btn btn-primary shrink-0" disabled={busy || awaiting} onClick={boost}>
          {included ? 'Boost now' : `Boost for ${formatMinor(p.boostPriceLkr * 100)}`}
        </button>
      )) : <span className="text-[13px] font-bold text-muted">The account owner can boost your profile.</span>}
    </div>
  );
}
