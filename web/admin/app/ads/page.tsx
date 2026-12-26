'use client';

// Ads & brand campaigns: review vendor-submitted campaigns, create campaigns
// for invoiced deals (brands such as beverage companies), pause or end
// campaigns, set ad pricing, and size the sponsored slot and its relevance
// floor.

import { useQuery, useQueryClient } from '@tanstack/react-query';
import { ArrowLeft, Megaphone, Plus } from 'lucide-react';
import { useEffect, useState } from 'react';

import {
  AD_PLACEMENT_LABELS, AdCampaignForm, AdCampaignRow, AdCampaignStats, AdCreativeUploader, AdPreview, AdStatusBadge,
  AdVenuePicker, formatAdDate, formatMinor,
  type AdCampaign, type AdCampaignDetail, type AdPlacement, type AdPricing, type AdStatus,
} from '@spotto/shared';
import { InlineErrorBanner } from '../../components/route-status';
import Shell, { hasAdminPerm, useMe } from '../../components/shell';
import { api } from '../../lib/api';

type Tab = 'review' | 'running' | 'all' | 'pricing' | 'slot';
const TAB_STATUSES: Record<Exclude<Tab, 'pricing' | 'slot'>, AdStatus[]> = {
  review: ['pending_review'],
  running: ['live', 'scheduled', 'paused', 'pending_payment'],
  all: [],
};

export default function AdsAdminPage() {
  return (
    <Shell>
      <AdsAdmin />
    </Shell>
  );
}

const panel = 'rounded-[14px] border border-line bg-surface';

function AdsAdmin() {
  const { data: me } = useMe();
  const canManage = hasAdminPerm(me, 'ads.manage');
  const canReview = hasAdminPerm(me, 'ads.review');
  const [tab, setTab] = useState<Tab>('review');
  const [openId, setOpenId] = useState<string | null>(null);
  const [creating, setCreating] = useState(false);

  const regions = useQuery<{ regions: { id: string; name: string }[] }>({
    queryKey: ['admin-ad-regions'],
    queryFn: () => api.get('/admin/ads-regions'),
    staleTime: 3600_000,
  });
  const pricing = useQuery<AdPricing>({ queryKey: ['admin-ad-pricing'], queryFn: () => api.get('/admin/ads/pricing') });
  const statuses = tab === 'pricing' || tab === 'slot' ? [] : TAB_STATUSES[tab];
  const list = useQuery<{ campaigns: AdCampaign[] }>({
    queryKey: ['admin-ads', tab],
    queryFn: () => api.get(`/admin/ads${statuses.length ? `?status=${statuses.join(',')}` : ''}`),
    enabled: tab !== 'pricing' && tab !== 'slot',
  });

  if (creating) {
    return (
      <div className="max-w-3xl">
        <Back onClick={() => setCreating(false)} />
        <h1 className="text-[22px] font-bold mb-1">New campaign for an advertiser</h1>
        <p className="text-muted text-[13.5px] mb-5">
          For deals billed by invoice. You'll add the creative and venues next, then approve it with the invoice reference.
        </p>
        <div className={`${panel} p-6`}>
          <AdCampaignForm api={api} base="/admin/ads" admin canBrand offers={[]} regions={regions.data?.regions ?? []}
            pricing={pricing.data} onSaved={(c) => { setCreating(false); setOpenId(c.id); }} onCancel={() => setCreating(false)} />
        </div>
      </div>
    );
  }
  if (openId) {
    return (
      <CampaignDetail id={openId} canManage={canManage} canReview={canReview} regions={regions.data?.regions ?? []}
        pricing={pricing.data} onBack={() => { setOpenId(null); list.refetch(); }} />
    );
  }

  const campaigns = list.data?.campaigns ?? [];
  return (
    <div className="max-w-5xl">
      <div className="flex items-start justify-between gap-4 mb-5">
        <div>
          <h1 className="text-[22px] font-bold">Ads & brand campaigns</h1>
          <p className="text-muted text-[13.5px]">Full-width ads in the Spots feed, search and Discover. Every campaign is reviewed before it runs.</p>
        </div>
        {canManage && (
          <button type="button" className="btn btn-primary shrink-0" onClick={() => setCreating(true)}>
            <Plus size={15} /> New campaign
          </button>
        )}
      </div>
      <div className="flex flex-wrap gap-1.5 mb-4">
        {([['review', 'Needs review'], ['running', 'Running'], ['all', 'All'], ['pricing', 'Pricing'], ['slot', 'Sponsored slot']] as [Tab, string][]).map(([t, l]) => (
          <button key={t} type="button" onClick={() => setTab(t)}
            className={`px-3.5 py-1.5 rounded-lg text-[13px] font-semibold border ${tab === t ? 'bg-accent text-white border-accent' : 'border-line text-ink-soft'}`}>
            {l}
          </button>
        ))}
      </div>
      {tab === 'pricing' ? (
        <PricingForm pricing={pricing.data} failed={pricing.isError} canEdit={canManage} onSaved={() => pricing.refetch()} />
      ) : tab === 'slot' ? (
        <SponsoredSlotForm canEdit={canManage} />
      ) : list.isLoading ? (
        <div className={`${panel} p-8 text-center text-muted`}>Loading…</div>
      ) : list.isError ? (
        <InlineErrorBanner className="" message="Couldn't load campaigns." onRetry={() => list.refetch()} />
      ) : campaigns.length === 0 ? (
        <div className={`${panel} p-10 text-center`}>
          <Megaphone className="mx-auto mb-2 text-accent" size={28} />
          <p className="text-muted text-[14px]">{tab === 'review' ? 'Nothing waiting for review.' : 'No campaigns here.'}</p>
        </div>
      ) : (
        <div className="space-y-2">
          {campaigns.map((c) => <AdCampaignRow key={c.id} c={c} showAdvertiser onOpen={() => setOpenId(c.id)} />)}
        </div>
      )}
    </div>
  );
}

function Back({ onClick }: { onClick: () => void }) {
  return (
    <button type="button" onClick={onClick} className="inline-flex items-center gap-1.5 text-[13px] font-semibold text-muted mb-4 hover:text-ink">
      <ArrowLeft size={15} /> All campaigns
    </button>
  );
}

function CampaignDetail({ id, canManage, canReview, regions, pricing, onBack }: {
  id: string; canManage: boolean; canReview: boolean; regions: { id: string; name: string }[]; pricing?: AdPricing; onBack: () => void;
}) {
  const qc = useQueryClient();
  const q = useQuery<AdCampaignDetail>({ queryKey: ['admin-ad', id], queryFn: () => api.get(`/admin/ads/${id}`) });
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [editing, setEditing] = useState(false);
  const [invoiceRef, setInvoiceRef] = useState('');
  const [rejectReason, setRejectReason] = useState('');
  const detail = q.data;
  const c = detail?.campaign;
  if (!detail || !c) {
    return (
      <div className="max-w-5xl">
        <Back onClick={onBack} />
        {q.isError
          ? <InlineErrorBanner className="" message="Couldn't load this campaign." onRetry={() => q.refetch()} />
          : <div className={`${panel} p-8 text-center text-muted`}>Loading…</div>}
      </div>
    );
  }

  const refresh = () => { q.refetch(); qc.invalidateQueries({ queryKey: ['admin-ads'] }); };
  const editable = c.status === 'draft' || c.status === 'rejected';
  const reviewable = c.status === 'pending_review' || (c.createdBy === 'admin' && c.status === 'draft');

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
  const nearest = c.venues.find((v) => !v.optedOutAt);

  return (
    <div className="max-w-5xl">
      <Back onClick={onBack} />
      <div className="flex flex-wrap items-center gap-3 mb-1">
        <h1 className="text-[22px] font-bold">{c.name}</h1>
        <AdStatusBadge status={c.status} />
        {c.adultsOnly && <span className="text-[11px] font-bold rounded-full px-2 py-0.5 bg-rose-500/10 text-rose-700">18+</span>}
      </div>
      <p className="text-muted text-[13px] mb-5">
        {c.advertiserName} · {c.objective === 'brand' ? 'Brand campaign' : c.objective === 'offer' ? 'Offer' : 'Venue'} ·{' '}
        {c.createdBy === 'admin' ? 'Created by admin (invoice)' : 'Self-serve'} · {formatAdDate(c.startsAt)} – {formatAdDate(c.endsAt)} ·{' '}
        {c.placements.map((p) => AD_PLACEMENT_LABELS[p]).join(', ')} · {c.totalImpressions.toLocaleString()} views ·{' '}
        {formatMinor(c.priceMinor || detail.quoteMinor)}{c.paymentRef ? ` · paid (${c.paymentRef})` : ''}
      </p>
      {c.keywords.length > 0 && <p className="text-[12.5px] text-muted mb-4">Keywords: {c.keywords.join(', ')}</p>}
      {c.status === 'rejected' && c.rejectReason && (
        <div className="rounded-lg border border-rose-500/30 bg-rose-500/10 px-4 py-2.5 text-[13px] mb-4">Rejected: {c.rejectReason}</div>
      )}

      {reviewable && canReview && (
        <section className={`${panel} p-5 mb-5`}>
          <h2 className="text-[15px] font-bold mb-3">Review</h2>
          <p className="text-[12.5px] text-muted mb-3">
            Check the creative is clear and honest, the venues are real and carry the brand, and alcohol or tobacco ads follow the law.
            {c.createdBy === 'vendor' ? ' Approving asks the vendor to pay, unless you add an invoice reference.' : ''}
          </p>
          <div className="flex flex-wrap gap-2 items-center mb-3">
            <input className="input w-64" placeholder={c.createdBy === 'admin' ? 'Invoice reference (required)' : 'Invoice reference (optional)'}
              value={invoiceRef} onChange={(e) => setInvoiceRef(e.target.value)} />
            <button type="button" className="btn btn-primary" disabled={busy}
              onClick={() => act(() => api.post(`/admin/ads/${c.id}/approve`, { invoiceRef }))}>Approve</button>
          </div>
          {c.status === 'pending_review' && <div className="flex flex-wrap gap-2 items-center">
            <input className="input w-full sm:w-80" placeholder="Reason shown to the advertiser" value={rejectReason} onChange={(e) => setRejectReason(e.target.value)} />
            <button type="button" className="btn btn-danger-outline" disabled={busy || !rejectReason.trim()}
              onClick={() => act(() => api.post(`/admin/ads/${c.id}/reject`, { reason: rejectReason }))}>Reject</button>
          </div>}
        </section>
      )}

      {canManage && (
        <div className="flex flex-wrap gap-2 mb-5">
          {editable && <button type="button" className="btn btn-secondary" onClick={() => setEditing(!editing)}>{editing ? 'Close settings' : 'Edit settings'}</button>}
          {(c.status === 'live' || c.status === 'scheduled') && (
            <button type="button" className="btn btn-secondary" disabled={busy} onClick={() => act(() => api.post(`/admin/ads/${c.id}/pause`, { paused: true }))}>Pause</button>
          )}
          {c.status === 'paused' && (
            <button type="button" className="btn btn-primary" disabled={busy} onClick={() => act(() => api.post(`/admin/ads/${c.id}/pause`, { paused: false }))}>Resume</button>
          )}
          {['scheduled', 'live', 'paused', 'pending_payment', 'pending_review'].includes(c.status) && (
            <button type="button" className="btn btn-danger-outline" disabled={busy}
              onClick={() => { if (confirm(`End "${c.name}" for good?`)) act(() => api.post(`/admin/ads/${c.id}/end`, {})); }}>End campaign</button>
          )}
        </div>
      )}
      {error && <p className="text-[13px] font-semibold text-rose-600 mb-4">{error}</p>}

      {editing && editable && (
        <section className={`${panel} p-6 mb-5`}>
          <AdCampaignForm api={api} base="/admin/ads" admin campaign={c} canBrand offers={[]} regions={regions} pricing={pricing}
            onSaved={() => { setEditing(false); refresh(); }} onCancel={() => setEditing(false)} />
        </section>
      )}

      {!['draft', 'pending_review', 'rejected'].includes(c.status) && (
        <section className={`${panel} p-5 mb-5`}>
          <h2 className="text-[15px] font-bold mb-3">Results</h2>
          <AdCampaignStats detail={detail} />
        </section>
      )}

      <section className={`${panel} p-5 mb-5`}>
        <h2 className="text-[15px] font-bold mb-3">Creatives</h2>
        {c.creatives.length === 0 && <p className="text-[13px] text-muted mb-3">No creatives yet.</p>}
        <div className="grid sm:grid-cols-2 gap-4 mb-4">
          {c.creatives.map((cr) => (
            <div key={cr.id} className="space-y-1.5">
              <AdPreview creative={cr} advertiser={c.advertiserName || ''} venueName={c.objective === 'brand' ? nearest?.name : undefined}
                offerNote={c.objective === 'brand' ? nearest?.offerNote : undefined} />
              {canManage && editable && (
                <button type="button" className="text-[12px] font-semibold text-rose-600"
                  onClick={() => act(() => api.del(`/admin/ads/${c.id}/creatives/${cr.id}`))}>Remove</button>
              )}
            </div>
          ))}
        </div>
        {canManage && editable && c.creatives.length < 5 && <AdCreativeUploader api={api} base="/admin/ads" campaign={c} onAdded={refresh} />}
      </section>

      {c.objective === 'brand' ? (
        <section className={`${panel} p-5 mb-5`}>
          <h2 className="text-[15px] font-bold mb-3">Venues</h2>
          {canManage ? (
            <AdVenuePicker api={api} base="/admin/ads" searchPath="/admin/ads-venues/search" campaign={c} onSaved={refresh} />
          ) : (
            <VenueList c={c} />
          )}
        </section>
      ) : (
        <section className={`${panel} p-5 mb-5`}>
          <h2 className="text-[15px] font-bold mb-3">Sends people to</h2>
          <VenueList c={c} />
        </section>
      )}
    </div>
  );
}

function VenueList({ c }: { c: AdCampaign }) {
  return (
    <div className="divide-y divide-[var(--line)] text-[13px]">
      {c.venues.map((v) => (
        <div key={v.vendorId} className="py-1.5 flex justify-between">
          <span className="font-semibold">{v.name}{v.town ? ` · ${v.town}` : ''}</span>
          <span className="text-muted">{v.optedOutAt ? 'opted out' : v.offerNote}</span>
        </div>
      ))}
    </div>
  );
}

const PLACEMENTS: AdPlacement[] = ['spots_feed', 'search', 'discover'];

function PricingForm({ pricing, failed, canEdit, onSaved }: { pricing?: AdPricing; failed: boolean; canEdit: boolean; onSaved: () => void }) {
  const [p, setP] = useState<AdPricing | undefined>(pricing);
  const [busy, setBusy] = useState(false);
  const [msg, setMsg] = useState('');
  useEffect(() => { setP(pricing); }, [pricing]);
  if (!p && failed) return <InlineErrorBanner className="" message="Couldn't load ad pricing." onRetry={onSaved} />;
  if (!p) return <div className={`${panel} p-8 text-center text-muted`}>Loading…</div>;

  // Prices are edited in rupees and stored in cents.
  const rupees = (minor: number) => minor / 100;
  const minor = (v: string) => Math.round(Number(v || 0) * 100);

  async function save() {
    setBusy(true);
    setMsg('');
    try {
      await api.put('/admin/ads/pricing', p);
      setMsg('Saved. New quotes use these prices; approved campaigns keep theirs.');
      onSaved();
    } catch (e) {
      setMsg(e instanceof Error ? e.message : 'Could not save.');
    } finally {
      setBusy(false);
    }
  }

  const label = 'block text-[12.5px] font-semibold text-ink-soft mb-1';
  return (
    <div className={`${panel} p-6 max-w-xl space-y-4`}>
      <p className="text-[13px] text-muted">Price per 1,000 views (LKR). A campaign on several placements is charged the highest of their prices.</p>
      {PLACEMENTS.map((pl) => (
        <div key={pl}>
          <label className={label}>{AD_PLACEMENT_LABELS[pl]}</label>
          <input type="number" min={0} className="input w-48" disabled={!canEdit} value={rupees(p.cpmMinor[pl] ?? 0)}
            onChange={(e) => setP({ ...p, cpmMinor: { ...p.cpmMinor, [pl]: minor(e.target.value) } })} />
        </div>
      ))}
      <div>
        <label className={label}>Video surcharge (%)</label>
        <input type="number" min={0} max={500} className="input w-48" disabled={!canEdit} value={p.videoSurchargeBps / 100}
          onChange={(e) => setP({ ...p, videoSurchargeBps: Math.round(Number(e.target.value || 0) * 100) })} />
      </div>
      <div>
        <label className={label}>Minimum spend (LKR)</label>
        <input type="number" min={0} className="input w-48" disabled={!canEdit} value={rupees(p.minSpendMinor)}
          onChange={(e) => setP({ ...p, minSpendMinor: minor(e.target.value) })} />
      </div>
      <div>
        <label className={label}>Minimum views per campaign</label>
        <input type="number" min={1} step={500} className="input w-48" disabled={!canEdit} value={p.minImpressions}
          onChange={(e) => setP({ ...p, minImpressions: Math.max(1, Math.round(Number(e.target.value || 1))) })} />
      </div>
      {msg && <p className="text-[13px] font-semibold">{msg}</p>}
      {canEdit && <button type="button" className="btn btn-primary" disabled={busy} onClick={save}>{busy ? 'Saving…' : 'Save pricing'}</button>}
    </div>
  );
}

// Sponsored slot: GET/PUT /admin/settings/sponsored-slot. Paid places that
// pass the floor are labelled Sponsored and shown in their own slot; the
// rest are shown as ordinary places where they rank on their own.
type SponsoredSlotConfig = {
  slots: number; position: number; minMatchPercent: number; minRating: number; minReviews: number; maxDistanceKm: number;
};

function SponsoredSlotForm({ canEdit }: { canEdit: boolean }) {
  const q = useQuery<{ config: SponsoredSlotConfig; defaults: SponsoredSlotConfig }>({
    queryKey: ['admin-sponsored-slot'],
    queryFn: () => api.get('/admin/settings/sponsored-slot'),
  });
  const [c, setC] = useState<SponsoredSlotConfig | undefined>(q.data?.config);
  const [busy, setBusy] = useState(false);
  const [msg, setMsg] = useState('');
  useEffect(() => { setC(q.data?.config); }, [q.data]);
  if (!c && q.isError) return <InlineErrorBanner className="" message="Couldn't load the sponsored slot settings." onRetry={() => q.refetch()} />;
  if (!c) return <div className={`${panel} p-8 text-center text-muted`}>Loading…</div>;

  async function save() {
    setBusy(true);
    setMsg('');
    try {
      await api.put('/admin/settings/sponsored-slot', c);
      setMsg('Saved. Results use it within a minute; the app moves or resizes the slot next time it opens.');
      q.refetch();
    } catch (e) {
      setMsg(e instanceof Error ? e.message : 'Could not save.');
    } finally {
      setBusy(false);
    }
  }

  const label = 'block text-[12.5px] font-semibold text-ink-soft mb-1';
  const hint = 'text-[12px] text-muted mt-1';
  const num = (key: keyof SponsoredSlotConfig, min: number, max: number, step = 1) => (
    <input type="number" min={min} max={max} step={step} className="input w-48" disabled={!canEdit} value={c[key]}
      onChange={(e) => setC({ ...c, [key]: Math.min(max, Math.max(min, Number(e.target.value || 0))) })} />
  );
  const d = q.data?.defaults;
  return (
    <div className={`${panel} p-6 max-w-xl space-y-4`}>
      <p className="text-[13px] text-muted">
        Paid places (Growth and Pro packages) never move up a ranked list. Those that pass the floor below are labelled
        Sponsored and shown in their own slot; the rest are shown as ordinary places, without a label, where they rank on their own.
      </p>
      <div>
        <label className={label}>Places in the slot</label>
        {num('slots', 0, 12)}
        <p className={hint}>The Spots feed&apos;s Featured Partners row (Today&apos;s plan shows one). 0 turns the slot off.{d ? ` Default ${d.slots}.` : ''}</p>
      </div>
      <div>
        <label className={label}>Feed sections above the slot</label>
        {num('position', 0, 10)}
        <p className={hint}>0 puts it at the top of the Spots feed.{d ? ` Default ${d.position}.` : ''}</p>
      </div>
      <div>
        <label className={label}>Minimum match (%)</label>
        {num('minMatchPercent', 0, 99)}
        <p className={hint}>Where results are ranked by match (vibe sort, Today&apos;s plan).{d ? ` Default ${d.minMatchPercent}.` : ''}</p>
      </div>
      <div>
        <label className={label}>Minimum rating</label>
        {num('minRating', 0, 5, 0.1)}
        <p className={hint}>Only judged once a place has the number of reviews below.{d ? ` Default ${d.minRating}.` : ''}</p>
      </div>
      <div>
        <label className={label}>Reviews before rating counts</label>
        {num('minReviews', 0, 10000)}
      </div>
      <div>
        <label className={label}>Maximum distance (km)</label>
        {num('maxDistanceKm', 0, 500)}
        <p className={hint}>From the traveller, when their location is known. 0 = no limit.</p>
      </div>
      {msg && <p className="text-[13px] font-semibold">{msg}</p>}
      {canEdit && <button type="button" className="btn btn-primary" disabled={busy} onClick={save}>{busy ? 'Saving…' : 'Save'}</button>}
    </div>
  );
}
