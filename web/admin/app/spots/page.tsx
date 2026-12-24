'use client';

// Spots: every place on the traveller map, including hidden and merged
// ones. Admins with the Spots permissions can add a curated spot, fix a
// spot's name, category, location, description and contact details, hide
// a spot from the app (nothing is deleted), and merge a duplicate into the
// spot that stays. A spot that belongs to a business is edited through
// that business, so the change sticks when the business saves later.
// ?spot=<id> opens a spot directly. Business performance opens the spot's
// sales report (/spots/performance).

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { BarChart3, CheckCircle2, EyeOff, GitMerge, MapPin, Pencil, Plus, Search, Store } from 'lucide-react';
import Link from 'next/link';
import { usePathname, useRouter, useSearchParams } from 'next/navigation';
import { Suspense, useEffect, useState, type ReactNode } from 'react';

import { FieldError, fieldErrorId, useRequiredFields, type VendorCategory } from '@spotto/shared';
import Shell, { hasAdminPerm, useMe } from '../../components/shell';
import { InlineErrorBanner } from '../../components/route-status';
import { api } from '../../lib/api';
import { VisitFields, sameVisit, visitDraft, visitFromDraft, visitSummary, type PlaceVisit } from '../../components/visit-details';

const RED = '#e11d48';
const AMBER = '#d97706';
const GREEN = '#059669';
const PAGE = 50;

interface AdminPlace {
  id: string;
  name: string;
  vendorId?: string;
  vendorStatus?: string;
  lat: number;
  lng: number;
  categoryId?: string;
  type?: string;
  region?: string;
  blurb?: string;
  address?: string;
  town?: string;
  source?: string;
  tags: string[];
  reviews: number;
  hiddenAt?: string;
  hiddenReason?: string;
  mergedInto?: string;
  mergedAt?: string;
  visit?: PlaceVisit;
}

interface MergeMoved {
  reviews: number;
  reviewsKept: number;
  photos: number;
  checkins: number;
  vibeCheckins: number;
  saves: number;
  events: number;
}

type StatusFilter = '' | 'visible' | 'hidden' | 'merged';

const FILTERS: { value: StatusFilter; label: string }[] = [
  { value: '', label: 'All' },
  { value: 'visible', label: 'In the app' },
  { value: 'hidden', label: 'Hidden' },
  { value: 'merged', label: 'Merged' },
];

export default function SpotsPage() {
  return (
    <Shell>
      <Suspense>
        <Spots />
      </Suspense>
    </Shell>
  );
}

function Spots() {
  const { data: me } = useMe();
  const canEdit = hasAdminPerm(me, 'spots.edit');
  const [input, setInput] = useState('');
  const [q, setQ] = useState('');
  const [status, setStatus] = useState<StatusFilter>('');
  const [page, setPage] = useState(0);
  const [adding, setAdding] = useState(false);
  useEffect(() => {
    const t = setTimeout(() => { setQ(input.trim()); setPage(0); }, 300);
    return () => clearTimeout(t);
  }, [input]);

  const { data, isLoading, isError } = useQuery<{ places: AdminPlace[]; total: number }>({
    queryKey: ['admin-places', q, status, page],
    queryFn: () => api.get(`/admin/places?q=${encodeURIComponent(q)}${status ? `&status=${status}` : ''}&limit=${PAGE}&offset=${page * PAGE}`),
  });
  const places = data?.places ?? [];
  const total = data?.total ?? 0;

  const router = useRouter();
  const pathname = usePathname();
  const selectedId = useSearchParams().get('spot');
  const select = (id: string) => { setAdding(false); router.replace(`${pathname}?spot=${encodeURIComponent(id)}`, { scroll: false }); };

  return (
    <>
      <div className="flex items-center justify-between mb-3">
        <p className="text-muted font-semibold text-[13.5px]">{total} {total === 1 ? 'spot' : 'spots'}</p>
        {canEdit && (
          <button className="btn btn-primary py-1.5 px-3 text-[12px] flex items-center gap-1.5" onClick={() => { setAdding(true); router.replace(pathname, { scroll: false }); }}>
            <Plus size={13} /> Add a spot
          </button>
        )}
      </div>
      <div className="grid grid-cols-1 lg:grid-cols-[380px_1fr] gap-5 items-start">
        <div className="panel overflow-hidden">
          <div className="p-3 border-b border-line">
            <label className="flex items-center gap-2 input py-2">
              <Search size={14} className="text-muted shrink-0" />
              <input value={input} onChange={(e) => setInput(e.target.value)} placeholder="Spot name or id"
                aria-label="Search spots" className="bg-transparent outline-none w-full text-[13px]" />
            </label>
            <div className="flex gap-1.5 mt-2" role="group" aria-label="Filter spots">
              {FILTERS.map((f) => (
                <button key={f.value || 'all'} type="button" onClick={() => { setStatus(f.value); setPage(0); }}
                  aria-pressed={status === f.value} className="btn py-1 px-2.5 text-[11.5px]"
                  style={status === f.value ? { background: 'color-mix(in srgb, var(--accent) 14%, transparent)', borderColor: 'var(--accent)' } : undefined}>
                  {f.label}
                </button>
              ))}
            </div>
          </div>
          {isError && <div className="p-3"><InlineErrorBanner message="Couldn't load spots. Try again." /></div>}
          <div className="max-h-[calc(100vh-300px)] overflow-y-auto">
            {places.map((p) => (
              <button key={p.id} onClick={() => select(p.id)}
                className="w-full text-left px-4 py-3 border-b border-line last:border-0 transition-colors"
                style={{ background: selectedId === p.id ? 'color-mix(in srgb, var(--accent) 10%, transparent)' : 'transparent' }}>
                <div className="flex items-center justify-between gap-2">
                  <p className="font-bold text-[13.5px] truncate">{p.name}</p>
                  <StatePill place={p} />
                </div>
                <p className="text-[12px] text-muted font-semibold truncate mt-0.5">
                  {[p.type, p.region].filter(Boolean).join(' · ') || p.id}
                  {p.vendorId && ' · business'}
                </p>
              </button>
            ))}
            {isLoading && <p className="px-4 py-8 text-center text-muted font-semibold text-[13px]">Loading…</p>}
            {!isLoading && places.length === 0 && (
              <p className="px-4 py-8 text-center text-muted font-semibold text-[13px]">{q || status ? 'No spots match.' : 'No spots yet.'}</p>
            )}
          </div>
          {total > PAGE && (
            <div className="flex items-center justify-between p-3 border-t border-line text-[12px] font-semibold">
              <button className="btn py-1 px-2.5" disabled={page === 0} onClick={() => setPage(page - 1)}>Previous</button>
              <span className="text-muted">{page * PAGE + 1}–{Math.min(total, (page + 1) * PAGE)} of {total}</span>
              <button className="btn py-1 px-2.5" disabled={(page + 1) * PAGE >= total} onClick={() => setPage(page + 1)}>Next</button>
            </div>
          )}
        </div>

        {adding ? (
          <SpotForm onDone={(p) => select(p.id)} onCancel={() => setAdding(false)} />
        ) : selectedId ? (
          <SpotDetail key={selectedId} id={selectedId} onOpen={select} />
        ) : (
          <div className="panel p-10 text-center text-muted font-semibold">Pick a spot to see and change it.</div>
        )}
      </div>
    </>
  );
}

function StatePill({ place }: { place: AdminPlace }) {
  let label = '';
  let color = '';
  if (place.mergedInto) [label, color] = ['Merged', 'var(--muted)'];
  else if (place.hiddenAt) [label, color] = ['Hidden', RED];
  else if (place.vendorId && place.vendorStatus && place.vendorStatus !== 'approved') [label, color] = [`Business ${place.vendorStatus}`, AMBER];
  if (!label) return null;
  return (
    <span className="text-[10.5px] font-bold uppercase tracking-wide px-1.5 py-0.5 rounded shrink-0"
      style={{ color, background: `color-mix(in srgb, ${color} 12%, transparent)` }}>{label}</span>
  );
}

function SpotDetail({ id, onOpen }: { id: string; onOpen: (id: string) => void }) {
  const { data: me } = useMe();
  const [editing, setEditing] = useState(false);
  const { data: p, isLoading, isError } = useQuery<AdminPlace>({
    queryKey: ['admin-place', id],
    queryFn: () => api.get<AdminPlace>(`/admin/places/${encodeURIComponent(id)}`),
  });
  if (isError) return <div className="panel p-6"><InlineErrorBanner message="Couldn't load this spot." /></div>;
  if (isLoading || !p) return <div className="panel p-10 text-center text-muted font-semibold">Loading…</div>;
  if (editing) return <SpotForm place={p} onDone={() => setEditing(false)} onCancel={() => setEditing(false)} />;

  const mapsUrl = `https://www.google.com/maps/search/?api=1&query=${p.lat},${p.lng}`;
  return (
    <div className="space-y-4">
      <div className="panel p-5">
        <div className="flex items-start justify-between gap-3">
          <div className="min-w-0">
            <h2 className="text-xl font-bold truncate">{p.name}</h2>
            <p className="text-[13px] text-muted font-semibold">{[p.type, p.region, p.town].filter(Boolean).join(' · ')}</p>
          </div>
          <StatePill place={p} />
        </div>
        {p.blurb && <p className="text-[13px] mt-3">{p.blurb}</p>}
        <dl className="grid grid-cols-[110px_1fr] gap-y-1.5 text-[12.5px] mt-4">
          <dt className="text-muted font-bold">Location</dt>
          <dd><a href={mapsUrl} target="_blank" rel="noreferrer" className="font-semibold underline">{p.lat.toFixed(5)}, {p.lng.toFixed(5)}</a></dd>
          {p.address && <><dt className="text-muted font-bold">Address</dt><dd>{p.address}</dd></>}
          <dt className="text-muted font-bold">Reviews</dt><dd>{p.reviews}</dd>
          {p.tags.length > 0 && <><dt className="text-muted font-bold">Tags</dt><dd>{p.tags.join(', ')}</dd></>}
          {p.visit && <><dt className="text-muted font-bold">Visit</dt><dd>{visitSummary(p.visit)}</dd></>}
          <dt className="text-muted font-bold">Id</dt><dd className="font-mono">{p.id}</dd>
          {p.vendorId && (
            <><dt className="text-muted font-bold">Business</dt>
            <dd className="flex items-center gap-1"><Store size={12} /> <span className="font-mono">{p.vendorId}</span>{p.vendorStatus && ` · ${p.vendorStatus}`}</dd></>
          )}
        </dl>
        {p.hiddenAt && (
          <p className="text-[12px] font-semibold mt-3" style={{ color: RED }}>
            Hidden since {new Date(p.hiddenAt).toLocaleString()}{p.hiddenReason && <> &middot; &ldquo;{p.hiddenReason}&rdquo;</>}
          </p>
        )}
        {p.mergedInto && (
          <p className="text-[12px] font-semibold mt-3 text-muted">
            Merged{p.mergedAt && ` on ${new Date(p.mergedAt).toLocaleDateString()}`} into{' '}
            <button className="underline font-bold" onClick={() => onOpen(p.mergedInto!)}>{p.mergedInto}</button>. Links to this spot open that one.
          </p>
        )}
        {p.vendorId && !p.mergedInto && (
          <p className="text-[11.5px] text-muted font-semibold mt-3">
            This spot belongs to a business. Edits here change the business too, so they stay when the business saves its profile.
          </p>
        )}
        {!p.mergedInto && (
          <div className="flex flex-wrap items-center gap-2 mt-4">
            {hasAdminPerm(me, 'spots.edit') && (
              <button className="btn py-1.5 px-3 text-[12px] flex items-center gap-1.5" onClick={() => setEditing(true)}>
                <Pencil size={12} /> Edit spot
              </button>
            )}
            <Link href={`/spots/performance?spot=${encodeURIComponent(p.id)}`} className="btn py-1.5 px-3 text-[12px] flex items-center gap-1.5">
              <BarChart3 size={12} /> Business performance
            </Link>
          </div>
        )}
      </div>

      {!p.mergedInto && hasAdminPerm(me, 'spots.hide') && <HidePanel place={p} />}
      {!p.mergedInto && hasAdminPerm(me, 'spots.merge') && <MergePanel place={p} onMerged={onOpen} />}
    </div>
  );
}

function useInvalidateSpots() {
  const qc = useQueryClient();
  return (id?: string) => {
    qc.invalidateQueries({ queryKey: ['admin-places'] });
    if (id) qc.invalidateQueries({ queryKey: ['admin-place', id] });
  };
}

// Create (no place) or edit (place given). For a business's spot, tags
// come from the business's amenities, so they aren't offered here.
function SpotForm({ place, onDone, onCancel }: { place?: AdminPlace; onDone: (p: AdminPlace) => void; onCancel: () => void }) {
  const invalidate = useInvalidateSpots();
  const [name, setName] = useState(place?.name ?? '');
  const [categoryId, setCategoryId] = useState(place?.categoryId ?? '');
  const [lat, setLat] = useState(place ? String(place.lat) : '');
  const [lng, setLng] = useState(place ? String(place.lng) : '');
  const [blurb, setBlurb] = useState(place?.blurb ?? '');
  const [address, setAddress] = useState(place?.address ?? '');
  const [town, setTown] = useState(place?.town ?? '');
  const [phone, setPhone] = useState('');
  const [website, setWebsite] = useState('');
  const [tags, setTags] = useState((place?.tags ?? []).join(', '));
  const [visit, setVisit] = useState(visitDraft(place?.visit));
  const { errors, check, clear, fieldProps } = useRequiredFields();
  const isBusiness = !!place?.vendorId;

  const { data: categories = [] } = useQuery<VendorCategory[]>({
    queryKey: ['admin_categories'],
    queryFn: () => api.get<VendorCategory[]>('/admin/categories'),
  });

  const save = useMutation({
    mutationFn: () => {
      const body: Record<string, unknown> = {};
      const setIf = (key: string, value: unknown, before: unknown) => { if (!place || value !== before) body[key] = value; };
      setIf('name', name.trim(), place?.name);
      setIf('categoryId', categoryId, place?.categoryId);
      if (!place || Number(lat) !== place.lat || Number(lng) !== place.lng) { body.lat = Number(lat); body.lng = Number(lng); }
      setIf('blurb', blurb.trim(), place?.blurb ?? '');
      setIf('address', address.trim(), place?.address ?? '');
      setIf('town', town.trim(), place?.town ?? '');
      if (phone.trim()) body.phone = phone.trim();
      if (website.trim()) body.website = website.trim();
      if (!isBusiness) {
        const list = tags.split(',').map((t) => t.trim()).filter(Boolean);
        if (!place || list.join(',') !== place.tags.join(',')) body.tags = list;
      }
      const v = visitFromDraft(visit);
      if (place ? !sameVisit(v, place.visit) : Object.keys(v).length > 0) body.visit = v;
      return place
        ? api.patch<AdminPlace>(`/admin/places/${encodeURIComponent(place.id)}`, body)
        : api.post<AdminPlace>('/admin/places', body);
    },
    onSuccess: (p) => { invalidate(p.id); onDone(p); },
  });

  const coord = (v: string, min: number, max: number) => v.trim() !== '' && Number.isFinite(Number(v)) && Number(v) >= min && Number(v) <= max;

  return (
    <form noValidate className="panel p-5 space-y-3" onSubmit={(e) => {
      e.preventDefault();
      if (save.isPending) return;
      if (!check({
        spotName: name.trim() ? '' : 'Give the spot a name',
        spotCategory: categoryId ? '' : 'Pick a category',
        spotLat: coord(lat, -90, 90) ? '' : 'Enter a latitude between -90 and 90',
        spotLng: coord(lng, -180, 180) ? '' : 'Enter a longitude between -180 and 180',
      })) return;
      save.mutate();
    }}>
      <h2 className="text-lg font-bold">{place ? `Edit ${place.name}` : 'Add a spot'}</h2>
      <Field label="Name" error={errors.spotName} id="spotName">
        <input value={name} {...fieldProps('spotName')} onChange={(e) => { setName(e.target.value); clear('spotName'); }} className="input w-full py-1.5" maxLength={120} />
      </Field>
      <Field label="Category" error={errors.spotCategory} id="spotCategory">
        <select value={categoryId} {...fieldProps('spotCategory')} onChange={(e) => { setCategoryId(e.target.value); clear('spotCategory'); }} className="input w-full py-1.5">
          <option value="">Pick a category</option>
          {categories.filter((c) => c.segment !== 'future').map((c) => <option key={c.id} value={c.id}>{c.label}</option>)}
        </select>
      </Field>
      <div className="grid grid-cols-2 gap-3">
        <Field label="Latitude" error={errors.spotLat} id="spotLat">
          <input value={lat} inputMode="decimal" {...fieldProps('spotLat')} onChange={(e) => { setLat(e.target.value); clear('spotLat'); }} placeholder="6.9271" className="input w-full py-1.5" />
        </Field>
        <Field label="Longitude" error={errors.spotLng} id="spotLng">
          <input value={lng} inputMode="decimal" {...fieldProps('spotLng')} onChange={(e) => { setLng(e.target.value); clear('spotLng'); }} placeholder="79.8612" className="input w-full py-1.5" />
        </Field>
      </div>
      <p className="text-[11.5px] text-muted font-semibold -mt-1">Tip: in Google Maps, right-click the spot and click the coordinates to copy them.</p>
      <Field label="Description (optional)" id="spotBlurb">
        <textarea value={blurb} onChange={(e) => setBlurb(e.target.value)} rows={3} maxLength={600} className="input w-full py-1.5" />
      </Field>
      <div className="grid grid-cols-2 gap-3">
        <Field label="Address (optional)" id="spotAddress">
          <input value={address} onChange={(e) => setAddress(e.target.value)} className="input w-full py-1.5" />
        </Field>
        <Field label="Town (optional)" id="spotTown">
          <input value={town} onChange={(e) => setTown(e.target.value)} className="input w-full py-1.5" />
        </Field>
      </div>
      <div className="grid grid-cols-2 gap-3">
        <Field label={place ? 'New phone (leave empty to keep)' : 'Phone (optional)'} id="spotPhone">
          <input value={phone} onChange={(e) => setPhone(e.target.value)} className="input w-full py-1.5" />
        </Field>
        <Field label={place ? 'New website (leave empty to keep)' : 'Website (optional)'} id="spotWebsite">
          <input value={website} onChange={(e) => setWebsite(e.target.value)} placeholder="https://" className="input w-full py-1.5" />
        </Field>
      </div>
      {!isBusiness && (
        <Field label="Tags, separated by commas (optional)" id="spotTags">
          <input value={tags} onChange={(e) => setTags(e.target.value)} placeholder="beach, sunset, surf" className="input w-full py-1.5" />
        </Field>
      )}
      {isBusiness && <p className="text-[11.5px] text-muted font-semibold">This spot belongs to a business, so saving also updates the business. Its tags come from the business&apos;s amenities.</p>}
      <details open={!!place?.visit} className="border-t border-line pt-3">
        <summary className="text-[12.5px] font-bold cursor-pointer">Visit details (trip planning, optional)</summary>
        <div className="mt-3"><VisitFields value={visit} onChange={setVisit} /></div>
      </details>
      {save.isError && <p className="text-[12px] font-semibold" style={{ color: RED }}>{(save.error as Error).message}</p>}
      <div className="flex justify-end gap-2">
        <button type="button" className="btn py-1.5 px-3 text-[12px]" onClick={onCancel}>Cancel</button>
        <button type="submit" className="btn btn-primary py-1.5 px-3 text-[12px]" disabled={save.isPending}>
          {save.isPending ? 'Saving…' : place ? 'Save changes' : 'Add spot'}
        </button>
      </div>
    </form>
  );
}

function Field({ label, id, error, children }: { label: string; id: string; error?: string; children: ReactNode }) {
  return (
    <label className="block">
      <span className="text-[12px] font-bold block mb-1">{label}</span>
      {children}
      <FieldError id={fieldErrorId(id)} message={error} />
    </label>
  );
}

// Hide (reason required) or show again. Hidden spots leave the map, lists,
// search and Local Guide; nothing is deleted.
function HidePanel({ place }: { place: AdminPlace }) {
  const invalidate = useInvalidateSpots();
  const [confirming, setConfirming] = useState(false);
  const [reason, setReason] = useState('');
  const { errors, check, clear, fieldProps } = useRequiredFields();
  const hidden = !!place.hiddenAt;
  const run = useMutation({
    mutationFn: () => api.post(`/admin/places/${encodeURIComponent(place.id)}/${hidden ? 'show' : 'hide'}`, { reason: reason.trim() }),
    onSuccess: () => { setConfirming(false); setReason(''); invalidate(place.id); },
  });

  return (
    <div className="panel p-5">
      <h3 className="font-bold text-[14px] flex items-center gap-2 mb-2"><EyeOff size={14} /> {hidden ? 'Hidden from the app' : 'Shown in the app'}</h3>
      {confirming ? (
        <form noValidate className="space-y-2" onSubmit={(e) => {
          e.preventDefault();
          if (run.isPending) return;
          if (!hidden && !check({ hideReason: reason.trim() ? '' : 'Add a reason for the audit log' })) return;
          run.mutate();
        }}>
          <label className="block">
            <span className="text-[12px] font-bold block mb-1">Reason{hidden ? ' (optional)' : ''}, saved in the audit log</span>
            <input autoFocus value={reason} {...fieldProps('hideReason')} onChange={(e) => { setReason(e.target.value); clear('hideReason'); }}
              placeholder={hidden ? 'e.g. Reopened after renovation' : 'e.g. Closed permanently'} className="input w-full py-1.5" />
            <FieldError id={fieldErrorId('hideReason')} message={errors.hideReason} />
          </label>
          <div className="flex items-center gap-2">
            <span className="text-[11.5px] font-semibold text-muted mr-auto">
              {hidden ? 'It shows on the map, in lists and in search again.' : 'It leaves the map, lists, search and Local Guide. Nothing is deleted.'}
            </span>
            <button type="button" className="btn py-1 px-3 text-[12px]" onClick={() => setConfirming(false)}>Cancel</button>
            <button type="submit" className={`btn ${hidden ? 'btn-primary' : 'btn-danger'} py-1 px-3 text-[12px]`} disabled={run.isPending}>
              {run.isPending ? 'Saving…' : hidden ? 'Show spot' : 'Hide spot'}
            </button>
          </div>
        </form>
      ) : (
        <button className="btn py-1.5 px-3 text-[12px]" onClick={() => { run.reset(); setConfirming(true); }}>{hidden ? 'Show in the app again' : 'Hide from the app'}</button>
      )}
      {run.isError && <p className="text-[11.5px] font-semibold mt-2" style={{ color: RED }}>{(run.error as Error).message}</p>}
    </div>
  );
}

// Merge this spot (the duplicate) into another one that stays.
function MergePanel({ place, onMerged }: { place: AdminPlace; onMerged: (id: string) => void }) {
  const invalidate = useInvalidateSpots();
  const [open, setOpen] = useState(false);
  const [search, setSearch] = useState('');
  const [target, setTarget] = useState<AdminPlace | null>(null);
  const [reason, setReason] = useState('');
  const [done, setDone] = useState<MergeMoved | null>(null);
  const { errors, check, clear, fieldProps } = useRequiredFields();

  const needle = search.trim();
  const { data: matches } = useQuery<{ places: AdminPlace[] }>({
    queryKey: ['admin-places-merge', needle],
    queryFn: () => api.get(`/admin/places?q=${encodeURIComponent(needle)}&status=visible&limit=8`),
    enabled: open && needle.length >= 2,
  });

  const merge = useMutation({
    mutationFn: () => api.post<{ mergedInto: string; moved: MergeMoved }>(`/admin/places/${encodeURIComponent(place.id)}/merge`, { intoId: target!.id, reason: reason.trim() }),
    onSuccess: (res) => { setDone(res.moved); invalidate(place.id); invalidate(res.mergedInto); },
  });

  if (done && target) {
    return (
      <div className="panel p-5 text-[12.5px] font-semibold">
        <p className="flex items-center gap-1.5" style={{ color: GREEN }}><CheckCircle2 size={13} /> Merged into {target.name}.</p>
        <p className="text-muted mt-1">
          Moved {done.reviews} reviews, {done.photos} photos, {done.checkins + done.vibeCheckins} check-ins and {done.saves} saves.
          {done.reviewsKept > 0 && ` ${done.reviewsKept} reviews stayed behind because the same traveller had already reviewed ${target.name}.`}
        </p>
        <button className="btn py-1 px-3 text-[12px] mt-3" onClick={() => onMerged(target.id)}>Open {target.name}</button>
      </div>
    );
  }

  return (
    <div className="panel p-5">
      <h3 className="font-bold text-[14px] flex items-center gap-2 mb-2"><GitMerge size={14} /> Merge a duplicate</h3>
      {!open ? (
        <>
          <p className="text-[12px] text-muted font-semibold mb-2">If {place.name} is a duplicate, merge it into the spot that should stay.</p>
          <button className="btn py-1.5 px-3 text-[12px]" onClick={() => { merge.reset(); setOpen(true); }}>Merge into another spot</button>
        </>
      ) : (
        <form noValidate className="space-y-2" onSubmit={(e) => {
          e.preventDefault();
          if (merge.isPending) return;
          if (!check({
            mergeTarget: target ? '' : 'Pick the spot to keep',
            mergeReason: reason.trim() ? '' : 'Add a reason for the audit log',
          })) return;
          merge.mutate();
        }}>
          <div {...fieldProps('mergeTarget')}>
            <span className="text-[12px] font-bold block mb-1">Spot to keep</span>
            {target ? (
              <div className="flex items-center justify-between input py-1.5">
                <span className="font-semibold text-[12.5px] truncate"><MapPin size={12} className="inline mr-1" />{target.name}{target.region && ` · ${target.region}`}</span>
                <button type="button" className="text-[11.5px] font-bold underline" onClick={() => setTarget(null)}>Change</button>
              </div>
            ) : (
              <>
                <input value={search} onChange={(e) => setSearch(e.target.value)} placeholder="Search by name" aria-label="Search for the spot to keep" className="input w-full py-1.5" autoFocus />
                {(matches?.places ?? []).filter((m) => m.id !== place.id).map((m) => (
                  <button key={m.id} type="button" className="w-full text-left px-2 py-1.5 text-[12.5px] hover:bg-[var(--bg)] rounded"
                    onClick={() => { setTarget(m); clear('mergeTarget'); }}>
                    <span className="font-bold">{m.name}</span> <span className="text-muted">· {[m.type, m.region].filter(Boolean).join(' · ')} · {m.reviews} reviews</span>
                  </button>
                ))}
              </>
            )}
            <FieldError id={fieldErrorId('mergeTarget')} message={errors.mergeTarget} />
          </div>
          <label className="block">
            <span className="text-[12px] font-bold block mb-1">Reason (saved in the audit log)</span>
            <input value={reason} {...fieldProps('mergeReason')} onChange={(e) => { setReason(e.target.value); clear('mergeReason'); }}
              placeholder="e.g. Same cafe listed twice" className="input w-full py-1.5" />
            <FieldError id={fieldErrorId('mergeReason')} message={errors.mergeReason} />
          </label>
          <div className="flex items-center gap-2">
            <span className="text-[11.5px] font-semibold text-muted mr-auto">
              Reviews, photos, check-ins and saves move over, and {place.name} leaves the app. This can&apos;t be undone from here.
            </span>
            <button type="button" className="btn py-1 px-3 text-[12px]" onClick={() => setOpen(false)}>Cancel</button>
            <button type="submit" className="btn btn-danger py-1 px-3 text-[12px]" disabled={merge.isPending}>
              {merge.isPending ? 'Merging…' : 'Merge spots'}
            </button>
          </div>
        </form>
      )}
      {merge.isError && <p className="text-[11.5px] font-semibold mt-2" style={{ color: RED }}>{(merge.error as Error).message}</p>}
    </div>
  );
}
