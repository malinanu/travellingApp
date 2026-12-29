'use client';

// Ad campaign building blocks shared by the vendor portal (self-serve) and
// the Command Center (admin-created campaigns and review). Styled with the
// theme tokens both apps define, like ui.tsx.

import { useEffect, useState } from 'react';

import type { Api } from './api';
import {
  AD_PLACEMENT_LABELS, AD_STATUS_LABELS, quoteAdPrice,
  type AdCampaign, type AdCampaignDetail, type AdCreative, type AdCTA, type AdPlacement, type AdPricing,
  type AdStatus, type AdVenueCandidate, type Offer,
} from './types';
import { safeMediaSrc, errorMessage, UserError } from './api';
import { uploadMedia, validateFile, shrinkImage, localObjectUrl } from './upload';
import { formatMinor } from './ui';

const PLACEMENTS: AdPlacement[] = ['spots_feed', 'search', 'discover'];
const CTAS: AdCTA[] = ['View', 'Get offer', 'Directions', 'Book'];

export function AdStatusBadge({ status }: { status: AdStatus }) {
  const tone: Record<AdStatus, string> = {
    draft: 'bg-black/5 text-muted',
    pending_review: 'bg-amber-500/15 text-amber-700',
    pending_payment: 'bg-amber-500/15 text-amber-700',
    scheduled: 'bg-sky-500/15 text-sky-700',
    live: 'bg-emerald-500/15 text-emerald-700',
    paused: 'bg-black/5 text-ink-soft',
    ended: 'bg-black/5 text-muted',
    rejected: 'bg-rose-500/15 text-rose-700',
  };
  return (
    <span className={`inline-flex items-center rounded-full px-2.5 py-0.5 text-[11px] font-extrabold uppercase tracking-wide ${tone[status]}`}>
      {AD_STATUS_LABELS[status]}
    </span>
  );
}

function fmtDate(iso?: string) {
  return iso ? new Date(iso).toLocaleDateString('en-GB', { day: 'numeric', month: 'short', year: 'numeric' }) : '—';
}

function toLocalInput(iso: string) {
  const d = new Date(iso);
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

export function ctr(c: { impressionsServed: number; clicks: number }) {
  return c.impressionsServed > 0 ? `${((c.clicks / c.impressionsServed) * 100).toFixed(1)}%` : '—';
}

/** The ad as the app draws it in the Spots feed: full width, 16:9, with a
 * "Sponsored" label, the headline and the nearest venue line. */
export function AdPreview({ creative, advertiser, venueName, offerNote }: {
  creative?: Pick<AdCreative, 'kind' | 'mediaUrl' | 'posterUrl' | 'headline' | 'body' | 'cta'>;
  advertiser: string;
  venueName?: string;
  offerNote?: string;
}) {
  const img = creative ? safeMediaSrc(creative.kind === 'video' ? creative.posterUrl || '' : creative.mediaUrl) : '';
  const video = creative?.kind === 'video' ? safeMediaSrc(creative.mediaUrl) : '';
  return (
    <div className="rounded-[18px] overflow-hidden border border-line bg-surface max-w-[420px]">
      <div className="relative aspect-video bg-black/5">
        {video ? (
          <video src={video} poster={img || undefined} muted loop autoPlay playsInline className="w-full h-full object-cover" />
        ) : img ? (
          // eslint-disable-next-line @next/next/no-img-element
          <img src={img} alt="" className="w-full h-full object-cover" />
        ) : (
          <div className="w-full h-full flex items-center justify-center text-muted text-[13px] font-semibold">Image or video</div>
        )}
        <span className="absolute top-2.5 left-2.5 rounded-full bg-black/55 text-white text-[10.5px] font-bold px-2 py-0.5">Sponsored</span>
      </div>
      <div className="p-3.5 flex items-center gap-3">
        <div className="flex-1 min-w-0">
          <div className="text-[11.5px] font-bold text-muted truncate">{advertiser}</div>
          <div className="text-[15px] font-extrabold text-ink truncate">{creative?.headline || 'Your headline'}</div>
          <div className="text-[12.5px] font-semibold text-ink-soft truncate">
            {venueName ? <>At <b>{venueName}</b>{offerNote ? ` · ${offerNote}` : ''}</> : creative?.body || 'A short line about the offer'}
          </div>
        </div>
        <span className="shrink-0 rounded-full bg-accent text-white text-[12px] font-extrabold px-3.5 py-1.5">{creative?.cta || 'View'}</span>
      </div>
    </div>
  );
}

type FormState = {
  name: string;
  objective: AdCampaign['objective'];
  offerId: string;
  startsAt: string;
  endsAt: string;
  placements: AdPlacement[];
  keywords: string;
  regionIds: string[];
  totalImpressions: number;
  dailyImpressionCap: number;
  adultsOnly: boolean;
  advertiserVendorId: string;
};

function initialForm(c?: AdCampaign): FormState {
  const start = new Date(Date.now() + 24 * 3600_000);
  const end = new Date(Date.now() + 15 * 24 * 3600_000);
  return {
    name: c?.name ?? '',
    objective: c?.objective ?? 'vendor',
    offerId: c?.offerId ?? '',
    startsAt: toLocalInput(c?.startsAt ?? start.toISOString()),
    endsAt: toLocalInput(c?.endsAt ?? end.toISOString()),
    placements: c?.placements ?? ['spots_feed'],
    keywords: (c?.keywords ?? []).join(', '),
    regionIds: c?.regionIds ?? [],
    totalImpressions: c?.totalImpressions ?? 10000,
    dailyImpressionCap: c?.dailyImpressionCap ?? 0,
    adultsOnly: c?.adultsOnly ?? false,
    advertiserVendorId: c?.advertiserVendorId ?? '',
  };
}

/** Campaign settings form. `base` is '/vendor/ads' or '/admin/ads'. */
export function AdCampaignForm({ api, base, campaign, canBrand, offers, regions, pricing, admin, onSaved, onCancel }: {
  api: Api;
  base: string;
  campaign?: AdCampaign;
  canBrand: boolean;
  offers: Offer[];
  regions: { id: string; name: string }[];
  pricing?: AdPricing;
  admin?: boolean;
  onSaved: (c: AdCampaign) => void;
  onCancel: () => void;
}) {
  const [f, setF] = useState<FormState>(() => initialForm(campaign));
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [advertiserQuery, setAdvertiserQuery] = useState('');
  const [advertisers, setAdvertisers] = useState<AdVenueCandidate[]>([]);
  const set = <K extends keyof FormState>(k: K, v: FormState[K]) => setF((p) => ({ ...p, [k]: v }));

  useEffect(() => {
    if (!admin || campaign || advertiserQuery.trim().length < 2) return;
    const t = setTimeout(() => {
      api.get<{ venues: AdVenueCandidate[] }>(`/admin/ads-venues/search?q=${encodeURIComponent(advertiserQuery.trim())}`)
        .then((r) => setAdvertisers(r.venues)).catch(() => setAdvertisers([]));
    }, 250);
    return () => clearTimeout(t);
  }, [admin, campaign, advertiserQuery, api]);

  const quote = pricing ? quoteAdPrice(pricing, f.totalImpressions, f.placements, !!campaign?.creatives.some((c) => c.kind === 'video')) : 0;

  async function save() {
    setBusy(true);
    setError('');
    const body = {
      name: f.name, objective: f.objective, offerId: f.objective === 'offer' ? f.offerId : null,
      startsAt: new Date(f.startsAt).toISOString(), endsAt: new Date(f.endsAt).toISOString(),
      placements: f.placements, keywords: f.keywords.split(',').map((k) => k.trim()).filter(Boolean),
      regionIds: f.regionIds, totalImpressions: Number(f.totalImpressions), dailyImpressionCap: Number(f.dailyImpressionCap),
      adultsOnly: f.adultsOnly, advertiserVendorId: f.advertiserVendorId,
    };
    try {
      const saved = campaign
        ? (await api.put<AdCampaignDetail>(`${base}/${campaign.id}`, body)).campaign
        : await api.post<AdCampaign>(base, body);
      onSaved(saved);
    } catch (e) {
      setError(errorMessage(e, 'Could not save.'));
    } finally {
      setBusy(false);
    }
  }

  const label = 'block text-[13px] font-extrabold mb-1.5';
  return (
    <div className="space-y-5">
      {admin && !campaign && (
        <div>
          <label className={label}>Advertiser</label>
          <input className="input w-full" placeholder="Search approved vendors and brands" value={advertiserQuery}
            onChange={(e) => { setAdvertiserQuery(e.target.value); set('advertiserVendorId', ''); }} />
          {advertisers.length > 0 && !f.advertiserVendorId && (
            <div className="mt-1.5 border border-line rounded-xl divide-y divide-[var(--line)] max-h-48 overflow-auto">
              {advertisers.map((a) => (
                <button key={a.vendorId} type="button" className="w-full text-left px-3 py-2 text-[13px] hover:bg-black/5"
                  onClick={() => { set('advertiserVendorId', a.vendorId); setAdvertiserQuery(`${a.name} · ${a.town}`); }}>
                  <b>{a.name}</b> <span className="text-muted">· {a.town} · {a.category}</span>
                </button>
              ))}
            </div>
          )}
        </div>
      )}
      <div>
        <label className={label}>Campaign name</label>
        <input className="input w-full" maxLength={80} value={f.name} onChange={(e) => set('name', e.target.value)} placeholder="December sunset deals" />
      </div>
      {!campaign && (
        <div>
          <label className={label}>What are you promoting?</label>
          <div className="flex flex-wrap gap-2">
            {([['vendor', 'My venue'], ['offer', 'One of my offers'], ...(canBrand ? [['brand', 'My brand at many venues']] : [])] as [AdCampaign['objective'], string][]).map(([v, l]) => (
              <button key={v} type="button" onClick={() => set('objective', v)}
                className={`px-3.5 py-2 rounded-xl text-[13px] font-extrabold border ${f.objective === v ? 'bg-accent text-white border-accent' : 'border-line text-ink'}`}>
                {l}
              </button>
            ))}
          </div>
        </div>
      )}
      {f.objective === 'offer' && (
        <div>
          <label className={label}>Offer</label>
          <select className="input w-full" value={f.offerId} onChange={(e) => set('offerId', e.target.value)}>
            <option value="">Choose an offer</option>
            {offers.filter((o) => o.status !== 'ended').map((o) => <option key={o.id} value={o.id}>{o.title}</option>)}
          </select>
        </div>
      )}
      <div className="grid sm:grid-cols-2 gap-3">
        <div>
          <label className={label}>Starts</label>
          <input type="datetime-local" className="input w-full" value={f.startsAt} onChange={(e) => set('startsAt', e.target.value)} />
        </div>
        <div>
          <label className={label}>Ends (up to 90 days)</label>
          <input type="datetime-local" className="input w-full" value={f.endsAt} onChange={(e) => set('endsAt', e.target.value)} />
        </div>
      </div>
      <div>
        <label className={label}>Where in the app</label>
        <div className="flex flex-wrap gap-2">
          {PLACEMENTS.map((p) => {
            const on = f.placements.includes(p);
            return (
              <button key={p} type="button"
                onClick={() => set('placements', on ? f.placements.filter((x) => x !== p) : [...f.placements, p])}
                className={`px-3.5 py-2 rounded-xl text-[13px] font-extrabold border ${on ? 'bg-accent text-white border-accent' : 'border-line text-ink'}`}>
                {AD_PLACEMENT_LABELS[p]}
                {pricing && <span className="ml-1.5 opacity-80 font-semibold">{formatMinor(pricing.cpmMinor[p])} / 1,000</span>}
              </button>
            );
          })}
        </div>
      </div>
      <div>
        <label className={label}>Search keywords {f.placements.includes('search') ? '(needed for search ads)' : '(optional)'}</label>
        <input className="input w-full" value={f.keywords} onChange={(e) => set('keywords', e.target.value)} placeholder="beer, sunset drinks, live music" />
        <p className="text-[12px] text-muted font-semibold mt-1">Your search ad shows when someone searches one of these words.</p>
      </div>
      <div>
        <label className={label}>Areas (leave empty for all of Sri Lanka)</label>
        <div className="flex flex-wrap gap-1.5 max-h-36 overflow-auto">
          {regions.map((r) => {
            const on = f.regionIds.includes(r.id);
            return (
              <button key={r.id} type="button"
                onClick={() => set('regionIds', on ? f.regionIds.filter((x) => x !== r.id) : [...f.regionIds, r.id])}
                className={`px-2.5 py-1 rounded-lg text-[12px] font-bold border ${on ? 'bg-accent text-white border-accent' : 'border-line text-ink-soft'}`}>
                {r.name}
              </button>
            );
          })}
        </div>
      </div>
      <div className="grid sm:grid-cols-2 gap-3">
        <div>
          <label className={label}>Total impressions</label>
          <input type="number" min={pricing?.minImpressions ?? 1} step={1000} className="input w-full" value={f.totalImpressions}
            onChange={(e) => set('totalImpressions', Number(e.target.value))} />
        </div>
        <div>
          <label className={label}>Daily cap (0 = even pacing)</label>
          <input type="number" min={0} step={100} className="input w-full" value={f.dailyImpressionCap}
            onChange={(e) => set('dailyImpressionCap', Number(e.target.value))} />
        </div>
      </div>
      {admin && (
        <label className="flex items-center gap-2 text-[13px] font-bold">
          <input type="checkbox" checked={f.adultsOnly} onChange={(e) => set('adultsOnly', e.target.checked)} />
          18+ only (always on for alcohol brands)
        </label>
      )}
      {pricing && (
        <div className="rounded-xl bg-black/[0.03] border border-line px-4 py-3 text-[13px] font-semibold">
          Estimated price: <b className="text-ink">{formatMinor(quote)}</b>
          <span className="text-muted"> · minimum {formatMinor(pricing.minSpendMinor)}{pricing.videoSurchargeBps ? ` · video +${pricing.videoSurchargeBps / 100}%` : ''}</span>
        </div>
      )}
      {error && <p className="text-[13px] font-bold text-rose-600">{error}</p>}
      <div className="flex gap-2">
        <button type="button" className="btn btn-primary" disabled={busy || (admin && !campaign && !f.advertiserVendorId)} onClick={save}>
          {busy ? 'Saving…' : campaign ? 'Save changes' : 'Create draft'}
        </button>
        <button type="button" className="btn btn-secondary" onClick={onCancel}>Cancel</button>
      </div>
    </div>
  );
}

/** Upload an image, or a video plus its cover frame, and add it as a
 * creative. The cover is grabbed from the video in the browser. */
export function AdCreativeUploader({ api, base, campaign, onAdded }: {
  api: Api; base: string; campaign: AdCampaign; onAdded: () => void;
}) {
  const [file, setFile] = useState<File | null>(null);
  const [headline, setHeadline] = useState('');
  const [body, setBody] = useState('');
  const [cta, setCta] = useState<AdCTA>('View');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [previewUrl, setPreviewUrl] = useState('');
  useEffect(() => {
    setPreviewUrl('');
    if (!file) return;
    let url = '';
    let cancelled = false;
    localObjectUrl(file).then((u) => {
      if (cancelled) URL.revokeObjectURL(u);
      else { url = u; setPreviewUrl(u); }
    }).catch(() => setError("Couldn't read that file."));
    return () => { cancelled = true; if (url) URL.revokeObjectURL(url); };
  }, [file]);
  const isVideo = !!file?.type.startsWith('video/');

  async function add() {
    if (!file) return;
    setBusy(true);
    setError('');
    try {
      let mediaId = '';
      let posterMediaId = '';
      let durationS = 0;
      if (isVideo) {
        const problem = validateFile(file, 'video');
        if (problem) throw new UserError(problem);
        if (file.size > 20 << 20) throw new UserError('Videos can be at most 20 MB.');
        const { poster, duration } = await grabVideoFrame(file);
        if (duration > 15.5) throw new UserError('Videos can be at most 15 seconds.');
        durationS = Math.max(1, Math.round(duration));
        const v = await uploadMedia(api, file, { ownerType: 'ad', ownerId: campaign.id, role: 'ad_video' });
        const p = await uploadMedia(api, poster, { ownerType: 'ad', ownerId: campaign.id, role: 'ad_poster' });
        mediaId = v.id;
        posterMediaId = p.id;
      } else {
        const img = await shrinkImage(file, 1600);
        const problem = validateFile(img, 'image');
        if (problem) throw new UserError(problem);
        mediaId = (await uploadMedia(api, img, { ownerType: 'ad', ownerId: campaign.id, role: 'ad_image' })).id;
      }
      await api.post(`${base}/${campaign.id}/creatives`, { mediaId, posterMediaId, headline, body, cta, durationS });
      setFile(null);
      setHeadline('');
      setBody('');
      onAdded();
    } catch (e) {
      setError(errorMessage(e, 'Upload failed.'));
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="grid lg:grid-cols-[1fr_420px] gap-5 items-start">
      <div className="space-y-3">
        <input type="file" accept="image/jpeg,image/png,image/webp,video/mp4,video/webm,video/quicktime"
          onChange={(e) => setFile(e.target.files?.[0] ?? null)} className="block text-[13px]" />
        <p className="text-[12px] text-muted font-semibold">16:9 works best. Image, or a video up to 15 seconds and 20 MB (plays muted).</p>
        <input className="input w-full" maxLength={40} placeholder="Headline (up to 40 characters)" value={headline} onChange={(e) => setHeadline(e.target.value)} />
        <input className="input w-full" maxLength={90} placeholder="Short line (up to 90 characters)" value={body} onChange={(e) => setBody(e.target.value)} />
        <select className="input w-full" value={cta} onChange={(e) => setCta(e.target.value as AdCTA)}>
          {CTAS.map((c) => <option key={c} value={c}>Button: {c}</option>)}
        </select>
        {error && <p className="text-[13px] font-bold text-rose-600">{error}</p>}
        <button type="button" className="btn btn-primary" disabled={!file || !headline.trim() || busy} onClick={add}>
          {busy ? 'Uploading…' : 'Add creative'}
        </button>
      </div>
      <AdPreview advertiser={campaign.advertiserName || 'Your business'}
        creative={file ? { kind: isVideo ? 'video' : 'image', mediaUrl: previewUrl, posterUrl: '', headline, body, cta } : undefined} />
    </div>
  );
}

/** Loads a video file and grabs a frame (about 1 s in) as a JPEG cover. */
function grabVideoFrame(file: File): Promise<{ poster: File; duration: number }> {
  return localObjectUrl(file).then((url) => new Promise<{ poster: File; duration: number }>((resolve, reject) => {
    const v = document.createElement('video');
    v.muted = true;
    v.preload = 'auto';
    v.src = url;
    v.onloadedmetadata = () => { v.currentTime = Math.min(1, (v.duration || 1) / 2); };
    v.onseeked = () => {
      const canvas = document.createElement('canvas');
      canvas.width = v.videoWidth;
      canvas.height = v.videoHeight;
      canvas.getContext('2d')?.drawImage(v, 0, 0);
      canvas.toBlob((blob) => {
        URL.revokeObjectURL(url);
        if (!blob) return reject(new UserError("Couldn't read the video."));
        resolve({ poster: new File([blob], 'cover.jpg', { type: 'image/jpeg' }), duration: v.duration });
      }, 'image/jpeg', 0.85);
    };
    v.onerror = () => { URL.revokeObjectURL(url); reject(new UserError("Couldn't read the video.")); };
  }));
}

/** Brand campaigns: pick the venues that carry the brand. */
export function AdVenuePicker({ api, base, searchPath, campaign, onSaved }: {
  api: Api; base: string; searchPath: string; campaign: AdCampaign; onSaved: () => void;
}) {
  const [venues, setVenues] = useState(campaign.venues.map((v) => ({ vendorId: v.vendorId, name: v.name, town: v.town ?? '', offerNote: v.offerNote ?? '', optedOut: !!v.optedOutAt })));
  const [q, setQ] = useState('');
  const [results, setResults] = useState<AdVenueCandidate[]>([]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const editable = campaign.status === 'draft' || campaign.status === 'rejected';

  useEffect(() => {
    if (q.trim().length < 2) { setResults([]); return; }
    const t = setTimeout(() => {
      api.get<{ venues: AdVenueCandidate[] }>(`${searchPath}?q=${encodeURIComponent(q.trim())}`).then((r) => setResults(r.venues)).catch(() => setResults([]));
    }, 250);
    return () => clearTimeout(t);
  }, [q, api, searchPath]);

  async function save() {
    setBusy(true);
    setError('');
    try {
      await api.put(`${base}/${campaign.id}/venues`, { venues: venues.map((v) => ({ vendorId: v.vendorId, offerNote: v.offerNote })) });
      onSaved();
    } catch (e) {
      setError(errorMessage(e, 'Could not save.'));
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="space-y-3">
      {editable && (
        <div>
          <input className="input w-full" placeholder="Add a venue: search by name or town" value={q} onChange={(e) => setQ(e.target.value)} />
          {results.length > 0 && (
            <div className="mt-1.5 border border-line rounded-xl max-h-48 overflow-auto">
              {results.filter((r) => !venues.some((v) => v.vendorId === r.vendorId)).map((r) => (
                <button key={r.vendorId} type="button" className="w-full text-left px-3 py-2 text-[13px] hover:bg-black/5"
                  onClick={() => { setVenues([...venues, { vendorId: r.vendorId, name: r.name, town: r.town, offerNote: '', optedOut: false }]); setQ(''); }}>
                  <b>{r.name}</b> <span className="text-muted">· {r.town}</span>
                </button>
              ))}
            </div>
          )}
        </div>
      )}
      {venues.length === 0 && <p className="text-[13px] text-muted font-semibold">No venues yet. Add the bars and restaurants that serve your brand.</p>}
      <div className="divide-y divide-[var(--line)] border border-line rounded-xl">
        {venues.map((v, i) => (
          <div key={v.vendorId} className="flex items-center gap-3 px-3 py-2">
            <div className="flex-1 min-w-0">
              <div className="text-[13.5px] font-extrabold truncate">{v.name}{v.optedOut && <span className="ml-2 text-[11px] text-rose-600">opted out</span>}</div>
              <div className="text-[12px] text-muted font-semibold">{v.town}</div>
            </div>
            <input className="input w-56 text-[12.5px]" maxLength={80} placeholder="Offer here (optional)" disabled={!editable} value={v.offerNote}
              onChange={(e) => setVenues(venues.map((x, j) => (j === i ? { ...x, offerNote: e.target.value } : x)))} />
            {editable && (
              <button type="button" className="text-[12px] font-bold text-rose-600" onClick={() => setVenues(venues.filter((_, j) => j !== i))}>Remove</button>
            )}
          </div>
        ))}
      </div>
      {error && <p className="text-[13px] font-bold text-rose-600">{error}</p>}
      {editable && <button type="button" className="btn btn-primary" disabled={busy} onClick={save}>{busy ? 'Saving…' : 'Save venues'}</button>}
      <p className="text-[12px] text-muted font-semibold">Each venue is told it's featured and can opt out. People see the venues nearest to them first.</p>
    </div>
  );
}

/** Results: totals, CTR, a per-day table and clicks per venue. */
export function AdCampaignStats({ detail }: { detail: AdCampaignDetail }) {
  const c = detail.campaign;
  const pct = c.totalImpressions > 0 ? Math.min(100, (c.impressionsServed / c.totalImpressions) * 100) : 0;
  return (
    <div className="space-y-4">
      <div className="grid grid-cols-2 sm:grid-cols-4 gap-3">
        {[
          ['Impressions', c.impressionsServed.toLocaleString()],
          ['Clicks', c.clicks.toLocaleString()],
          ['Click rate', ctr(c)],
          ['Budget used', `${pct.toFixed(0)}%`],
        ].map(([k, v]) => (
          <div key={k} className="rounded-xl border border-line px-4 py-3">
            <div className="text-[11.5px] font-bold text-muted uppercase tracking-wide">{k}</div>
            <div className="text-[20px] font-extrabold text-ink">{v}</div>
          </div>
        ))}
      </div>
      <div className="h-2 rounded-full bg-black/5 overflow-hidden"><div className="h-full bg-accent" style={{ width: `${pct}%` }} /></div>
      {detail.days.length > 0 && (
        <div className="overflow-x-auto">
          <table className="w-full min-w-[440px] text-[13px]">
            <thead><tr className="text-left text-muted text-[11.5px] uppercase">
              <th className="py-1.5">Day</th><th>Impressions</th><th>Clicks</th><th>Video views</th><th>Hidden</th>
            </tr></thead>
            <tbody>
              {detail.days.slice(-14).reverse().map((d) => (
                <tr key={d.day} className="border-t border-line font-semibold">
                  <td className="py-1.5">{fmtDate(d.day)}</td><td>{d.impressions}</td><td>{d.clicks}</td><td>{d.videoViews}</td><td>{d.hides}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {detail.venueClicks.length > 0 && (
        <div>
          <div className="text-[12px] font-extrabold text-muted uppercase mb-1.5">Clicks by venue</div>
          {detail.venueClicks.map((v) => (
            <div key={v.vendorId} className="flex justify-between text-[13px] font-semibold border-t border-line py-1.5">
              <span>{v.name}</span><span>{v.clicks}</span>
            </div>
          ))}
        </div>
      )}
    </div>
  );
}

/** One row in a campaign list. */
export function AdCampaignRow({ c, onOpen, showAdvertiser }: { c: AdCampaign; onOpen: () => void; showAdvertiser?: boolean }) {
  return (
    <button type="button" onClick={onOpen} className="w-full text-left rounded-[18px] border border-line bg-surface p-4 flex items-center gap-4 hover:border-accent/40">
      <div className="flex-1 min-w-0">
        <div className="flex items-center gap-2 mb-0.5">
          <span className="text-[15px] font-extrabold truncate">{c.name}</span>
          <AdStatusBadge status={c.status} />
        </div>
        <div className="text-[12.5px] text-muted font-semibold truncate">
          {showAdvertiser && c.advertiserName ? `${c.advertiserName} · ` : ''}
          {c.objective === 'brand' ? 'Brand campaign' : c.objective === 'offer' ? 'Offer' : 'Venue'} ·{' '}
          {fmtDate(c.startsAt)} – {fmtDate(c.endsAt)} · {c.placements.map((p) => AD_PLACEMENT_LABELS[p]).join(', ')}
        </div>
      </div>
      <div className="text-right shrink-0 text-[12.5px] font-semibold text-ink-soft">
        <div>{c.impressionsServed.toLocaleString()} / {c.totalImpressions.toLocaleString()} views</div>
        <div>{c.clicks.toLocaleString()} clicks · {ctr(c)}</div>
      </div>
    </button>
  );
}

export { fmtDate as formatAdDate };
