'use client';

// Settings > Areas: the one list of areas (Kandy, Ella, Mirissa, ...). The
// app reads the active ones from GET /api/v1/destinations (within about 5
// minutes, no app update) for trip destinations, its Core Engine (other
// names, signature tags, best months) and its weather picker; trip ideas
// build routes from best months and tags; each area's ads & analytics
// region is the one ads targeting and geo analytics use. IDs are stored on
// trips, so they never change; an area is switched off rather than deleted.

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Loader2, Pencil, X } from 'lucide-react';
import dynamic from 'next/dynamic';
import { useState } from 'react';
import Shell, { hasAdminPerm, useMe } from '../../components/shell';
import { InlineErrorBanner } from '../../components/route-status';
import { api } from '../../lib/api';
import { StackTable, errorMessage } from '@spotto/shared';

// Leaflet touches `window` at import time, so the maps stay out of the
// server-rendered bundle.
const mapLoading = () => <div className="h-full flex items-center justify-center text-muted text-sm">Loading map…</div>;
const AreasOverviewMap = dynamic(() => import('../../components/areas-map').then((m) => m.AreasOverviewMap), { ssr: false, loading: mapLoading });
const AreaPickMap = dynamic(() => import('../../components/areas-map').then((m) => m.AreaPickMap), { ssr: false, loading: mapLoading });

type Destination = {
  id: string;
  name: string;
  region: string;
  lat: number;
  lng: number;
  radiusKm: number;
  bestMonths: number[];
  tags: string[];
  areaIds: string[];
  blurb: string;
  imageUrl: string;
  sort: number;
  active: boolean;
  updatedAt: string;
  aliases: string[];
  signatureTags: string[];
  showInWeather: boolean;
  regionId: string;
};
type AdRegion = { id: string; name: string };
type AdminPayload = { destinations: Destination[]; regions: string[]; adRegions: AdRegion[] };

const QUERY_KEY = ['admin_destinations'];
const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];
const REGION_LABELS: Record<string, string> = {
  west_coast: 'West coast', south_coast: 'South coast', hill_country: 'Hill country', cultural_triangle: 'Cultural triangle',
  east_coast: 'East coast', north: 'North', wildlife_south_east: 'Wildlife & south-east',
};

const monthsLabel = (m: number[]) => (m.length === 0 ? 'All year' : m.map((n) => MONTHS[n - 1]).join(', '));
const splitList = (s: string) => s.split(',').map((x) => x.trim().toLowerCase()).filter(Boolean);

export default function DestinationsPage() {
  const qc = useQueryClient();
  const { data: me } = useMe();
  const canEdit = hasAdminPerm(me, ['settings.edit', 'areas.manage']);
  const { data, error, isLoading } = useQuery<AdminPayload>({
    queryKey: QUERY_KEY,
    queryFn: () => api.get<AdminPayload>('/admin/destinations'),
  });
  const [editing, setEditing] = useState<Destination | 'new' | null>(null);

  return (
    <Shell>
      {error && <InlineErrorBanner message="Couldn't load the areas." />}
      <div className="flex flex-wrap items-start justify-between gap-4 mb-5">
        <div>
          <h1 className="text-xl font-bold">Areas</h1>
          <p className="text-[13px] text-muted mt-1 max-w-2xl">
            The places the app knows: trip destinations, the areas For You matches on, and the weather picker. Ads
            targeting and geo analytics use each area&apos;s region. Changes reach the app within about 5 minutes, no
            update needed. Switched-off areas stay on trips that already use them.
          </p>
        </div>
        {canEdit && (
          <button className="btn btn-primary text-sm px-4 py-2" onClick={() => setEditing('new')}>
            + New area
          </button>
        )}
      </div>

      {data && data.destinations.length > 0 && (
        <div className="panel p-2 mb-5">
          <AreasOverviewMap
            areas={data.destinations}
            onSelect={canEdit ? (id) => setEditing(data.destinations.find((d) => d.id === id) ?? null) : undefined}
          />
        </div>
      )}

      {isLoading ? (
        <div className="flex justify-center p-10"><Loader2 className="animate-spin text-muted" size={24} /></div>
      ) : (
        <StackTable className="panel overflow-x-auto">
          <table className="w-full text-[13px]">
            <thead>
              <tr className="text-left text-muted text-[11px] uppercase tracking-wide border-b border-line">
                <th className="p-3">Name</th>
                <th className="p-3">Region</th>
                <th className="p-3">Best months</th>
                <th className="p-3">Tags</th>
                <th className="p-3">Weather</th>
                <th className="p-3">Status</th>
                <th className="p-3" />
              </tr>
            </thead>
            <tbody className="divide-y divide-line">
              {(data?.destinations ?? []).map((d) => (
                <tr key={d.id} className={d.active ? '' : 'opacity-60'}>
                  <td className="p-3">
                    <div className="font-bold">{d.name}</div>
                    <div className="text-[11.5px] text-muted font-mono">{d.id}</div>
                  </td>
                  <td className="p-3">{REGION_LABELS[d.region] ?? d.region}</td>
                  <td className="p-3">{monthsLabel(d.bestMonths)}</td>
                  <td className="p-3 text-muted">{d.tags.join(', ')}</td>
                  <td className="p-3">{d.showInWeather ? 'Listed' : '—'}</td>
                  <td className="p-3">{d.active ? 'Live' : 'Off'}</td>
                  <td className="p-3 text-right">
                    {canEdit && (
                      <button
                        type="button"
                        title={`Edit ${d.name}`}
                        aria-label={`Edit ${d.name}`}
                        onClick={() => setEditing(d)}
                        className="w-8 h-8 rounded bg-bg hover:bg-accent inline-flex items-center justify-center text-muted hover:text-primary border border-line"
                      >
                        <Pencil size={13} />
                      </button>
                    )}
                  </td>
                </tr>
              ))}
              {data && data.destinations.length === 0 && (
                <tr><td colSpan={7} className="p-6 text-muted">No areas yet.</td></tr>
              )}
            </tbody>
          </table>
        </StackTable>
      )}

      {editing && data && (
        <DestinationModal
          destination={editing === 'new' ? undefined : editing}
          regions={data.regions}
          adRegions={data.adRegions ?? []}
          takenRegions={new Map(data.destinations.map((d) => [d.regionId, d.name]))}
          onClose={() => setEditing(null)}
          onSaved={() => { setEditing(null); qc.invalidateQueries({ queryKey: QUERY_KEY }); }}
        />
      )}
    </Shell>
  );
}

function Field({ label, htmlFor, hint, children }: { label: string; htmlFor?: string; hint?: string; children: React.ReactNode }) {
  return (
    <div className="flex flex-col gap-1.5">
      <label className="text-[12px] font-bold text-muted uppercase tracking-wide" htmlFor={htmlFor}>{label}</label>
      {children}
      {hint && <span className="text-[11px] text-muted">{hint}</span>}
    </div>
  );
}

function DestinationModal({
  destination, regions, adRegions, takenRegions, onClose, onSaved,
}: {
  destination?: Destination;
  regions: string[];
  adRegions: AdRegion[];
  /** regionId -> the area already using it. */
  takenRegions: Map<string, string>;
  onClose: () => void;
  onSaved: () => void;
}) {
  const isNew = !destination;
  const [id, setId] = useState(destination?.id ?? '');
  const [name, setName] = useState(destination?.name ?? '');
  const [region, setRegion] = useState(destination?.region ?? regions[0] ?? '');
  const [lat, setLat] = useState(destination ? String(destination.lat) : '');
  const [lng, setLng] = useState(destination ? String(destination.lng) : '');
  const [radiusKm, setRadiusKm] = useState(destination ? String(destination.radiusKm) : '12');
  const [months, setMonths] = useState<number[]>(destination?.bestMonths ?? []);
  const [tags, setTags] = useState((destination?.tags ?? []).join(', '));
  const [areaIds, setAreaIds] = useState((destination?.areaIds ?? []).join(', '));
  const [blurb, setBlurb] = useState(destination?.blurb ?? '');
  const [imageUrl, setImageUrl] = useState(destination?.imageUrl ?? '');
  const [sort, setSort] = useState(destination ? String(destination.sort) : '');
  const [active, setActive] = useState(destination?.active ?? true);
  const [aliases, setAliases] = useState((destination?.aliases ?? []).join(', '));
  const [signatureTags, setSignatureTags] = useState((destination?.signatureTags ?? []).join(', '));
  const [showInWeather, setShowInWeather] = useState(destination?.showInWeather ?? true);
  // '' = the area's own region (its id), created on save.
  const [regionId, setRegionId] = useState(destination && destination.regionId !== destination.id ? destination.regionId : '');
  const [formError, setFormError] = useState<string | null>(null);

  const mutation = useMutation({
    mutationFn: () => {
      const body = {
        id: id.trim().toLowerCase(), name: name.trim(), region,
        lat: Number(lat), lng: Number(lng), radiusKm: Number(radiusKm),
        bestMonths: [...months].sort((a, b) => a - b), tags: splitList(tags), areaIds: splitList(areaIds),
        blurb: blurb.trim(), imageUrl: imageUrl.trim(), active,
        aliases: splitList(aliases), signatureTags: splitList(signatureTags), showInWeather,
        regionId: regionId || (isNew ? id.trim().toLowerCase() : destination!.id),
        ...(sort.trim() !== '' ? { sort: Number(sort) } : {}),
      };
      return isNew
        ? api.post<Destination>('/admin/destinations', body)
        : api.put<Destination>(`/admin/destinations/${destination!.id}`, body);
    },
    onSuccess: () => onSaved(),
  });

  const latNum = lat.trim() !== '' && Number.isFinite(Number(lat)) ? Number(lat) : null;
  const lngNum = lng.trim() !== '' && Number.isFinite(Number(lng)) ? Number(lng) : null;
  const ownId = isNew ? id.trim().toLowerCase() : destination!.id;
  // Regions another area already uses can't be picked (one area per region).
  const regionChoices = adRegions.filter((r) => r.id !== ownId && (!takenRegions.has(r.id) || r.id === destination?.regionId));
  const toggleMonth = (m: number) => setMonths((cur) => (cur.includes(m) ? cur.filter((x) => x !== m) : [...cur, m]));

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/60 backdrop-blur-sm p-4">
      <div className="bg-surface w-full max-w-lg rounded-xl shadow-2xl border border-line flex flex-col max-h-full">
        <div className="flex items-center justify-between p-5 border-b border-line shrink-0">
          <h2 className="text-lg font-bold">{isNew ? 'New area' : `Edit ${destination!.name}`}</h2>
          <button onClick={onClose} className="text-muted hover:text-ink" aria-label="Close"><X size={20} /></button>
        </div>
        <form
          noValidate
          className="flex flex-col overflow-y-auto p-5 gap-4"
          onSubmit={(e) => {
            e.preventDefault();
            if (mutation.isPending) return;
            if (isNew && !/^[a-z0-9][a-z0-9-]{0,47}$/.test(id.trim().toLowerCase())) {
              setFormError('Enter an ID: lowercase letters, numbers and hyphens, e.g. knuckles.');
              return;
            }
            if (!name.trim()) { setFormError('Enter a name.'); return; }
            if (!Number.isFinite(Number(lat)) || !Number.isFinite(Number(lng)) || lat.trim() === '' || lng.trim() === '') {
              setFormError('Enter the latitude and longitude.');
              return;
            }
            setFormError(null);
            mutation.mutate();
          }}
        >
          {(formError || mutation.isError) && (
            <div className="bg-red-500/10 text-red-500 p-3 rounded text-sm font-semibold">
              {formError ?? `Couldn't save: ${errorMessage(mutation.error, 'try again.')}`}
            </div>
          )}

          <Field label="Name" htmlFor="dest-name">
            <input id="dest-name" className="input" value={name} maxLength={80} onChange={(e) => setName(e.target.value)} />
          </Field>
          <Field label="ID" htmlFor="dest-id" hint={isNew ? 'Saved on trips, so it can’t be changed later.' : 'Saved on trips, so it can’t be changed.'}>
            <input id="dest-id" className="input font-mono disabled:opacity-50" value={id} disabled={!isNew} onChange={(e) => setId(e.target.value)} />
          </Field>
          <Field label="Region" htmlFor="dest-region">
            <select id="dest-region" className="input" value={region} onChange={(e) => setRegion(e.target.value)}>
              {regions.map((r) => <option key={r} value={r}>{REGION_LABELS[r] ?? r}</option>)}
            </select>
          </Field>
          <Field label="Location" hint="Click the map to set the centre, or type the coordinates below.">
            <div className="h-[220px] border border-line rounded-lg overflow-hidden">
              <AreaPickMap
                lat={latNum}
                lng={lngNum}
                radiusKm={Number(radiusKm) || 0}
                onPick={(la, ln) => { setLat(String(la)); setLng(String(ln)); }}
              />
            </div>
          </Field>
          <div className="grid grid-cols-3 gap-3">
            <Field label="Latitude" htmlFor="dest-lat">
              <input id="dest-lat" className="input" inputMode="decimal" value={lat} onChange={(e) => setLat(e.target.value)} />
            </Field>
            <Field label="Longitude" htmlFor="dest-lng">
              <input id="dest-lng" className="input" inputMode="decimal" value={lng} onChange={(e) => setLng(e.target.value)} />
            </Field>
            <Field label="Radius (km)" htmlFor="dest-radius">
              <input id="dest-radius" className="input" inputMode="decimal" value={radiusKm} onChange={(e) => setRadiusKm(e.target.value)} />
            </Field>
          </div>
          <Field label="Best months" hint="The dry season there. None picked means all year.">
            <div className="flex flex-wrap gap-1.5">
              {MONTHS.map((label, i) => {
                const on = months.includes(i + 1);
                return (
                  <button
                    key={label}
                    type="button"
                    aria-pressed={on}
                    onClick={() => toggleMonth(i + 1)}
                    className={`px-2.5 py-1 rounded-full text-[12px] font-semibold border ${on ? 'bg-primary text-white border-primary' : 'border-line text-muted hover:text-ink'}`}
                  >
                    {label}
                  </button>
                );
              })}
            </div>
          </Field>
          <Field label="Tags" htmlFor="dest-tags" hint="Comma-separated, e.g. beach, surf, heritage, hill_country, tea, hiking, wildlife.">
            <input id="dest-tags" className="input" value={tags} onChange={(e) => setTags(e.target.value)} />
          </Field>
          <Field label="Other names" htmlFor="dest-aliases" hint="Comma-separated names the app also recognises, e.g. galle fort, fort.">
            <input id="dest-aliases" className="input" value={aliases} onChange={(e) => setAliases(e.target.value)} />
          </Field>
          <Field label="Signature tags" htmlFor="dest-sig" hint="Comma-separated For You tags the area is known for, e.g. surf, specialty-coffee, whale-watching.">
            <input id="dest-sig" className="input" value={signatureTags} onChange={(e) => setSignatureTags(e.target.value)} />
          </Field>
          <Field label="Ads & analytics region" htmlFor="dest-adregion" hint="The region ads target and geo analytics count this area under. Saving copies the area's name and centre onto it.">
            <select id="dest-adregion" className="input" value={regionId} onChange={(e) => setRegionId(e.target.value)}>
              <option value="">Its own ({ownId || 'the ID above'})</option>
              {regionChoices.map((r) => <option key={r.id} value={r.id}>{r.name} ({r.id})</option>)}
            </select>
          </Field>
          <Field label="Area IDs" htmlFor="dest-areas" hint="Optional. Comma-separated area IDs from the shared tag list, e.g. area_kandy.">
            <input id="dest-areas" className="input font-mono" value={areaIds} onChange={(e) => setAreaIds(e.target.value)} />
          </Field>
          <Field label="Description" htmlFor="dest-blurb">
            <textarea id="dest-blurb" className="input" rows={2} maxLength={300} value={blurb} onChange={(e) => setBlurb(e.target.value)} />
          </Field>
          <Field label="Image link" htmlFor="dest-image" hint="Optional https:// address.">
            <input id="dest-image" className="input" value={imageUrl} onChange={(e) => setImageUrl(e.target.value)} />
          </Field>
          <div className="grid grid-cols-2 gap-3 items-end">
            <Field label="Order" htmlFor="dest-sort" hint={isNew ? 'Left empty, it goes last.' : 'Lower comes first.'}>
              <input id="dest-sort" className="input" inputMode="numeric" value={sort} onChange={(e) => setSort(e.target.value)} />
            </Field>
            <div className="flex flex-col gap-2 pb-2">
              <label className="flex items-center gap-2 text-[13px] font-semibold">
                <input type="checkbox" checked={active} onChange={(e) => setActive(e.target.checked)} />
                Live in the app
              </label>
              <label className="flex items-center gap-2 text-[13px] font-semibold">
                <input type="checkbox" checked={showInWeather} onChange={(e) => setShowInWeather(e.target.checked)} />
                Show in weather picker
              </label>
            </div>
          </div>

          <div className="flex justify-end gap-3 mt-2 pt-4 border-t border-line">
            <button type="button" onClick={onClose} className="btn bg-accent text-accent-foreground px-4 py-2 hover:bg-accent/80">Cancel</button>
            <button type="submit" disabled={mutation.isPending} className="btn btn-primary px-4 py-2 flex items-center gap-2">
              {mutation.isPending && <Loader2 size={14} className="animate-spin" />}
              {isNew ? 'Add area' : 'Save changes'}
            </button>
          </div>
        </form>
      </div>
    </div>
  );
}
