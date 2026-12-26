'use client';

// Discovery: the app's busiest entry points, edited here instead of in an
// app release. Four lists: the "What's the plan today?" options, the quick
// searches on the search screen, and the Local Guide's prompt chips (plain
// and rainy-day). Built-in items mirror the app's bundled lists; admins
// relabel, reorder (drag), hide, schedule (start/end dates) and area-target
// them, and add new ones (e.g. "Poya day temples" on Poya days, only in
// Kandy). Served at GET /api/v1/discovery, which the app caches and checks
// against the traveller's day and location.

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import * as Icons from 'lucide-react';
import type { LucideIcon } from 'lucide-react';
import { useMemo, useState } from 'react';
import { FieldError, fieldErrorId, requiredRule, useRequiredFields } from '@spotto/shared';
import Shell, { hasAdminPerm, useMe } from '../../components/shell';
import { InlineErrorBanner } from '../../components/route-status';
import { api } from '../../lib/api';

type Slot = 'todays_plan' | 'search_suggestion' | 'guide_prompt' | 'guide_prompt_rainy';
type Translation = { label: string; subtitle?: string };
type Item = {
  slot: Slot;
  key: string;
  label: string;
  subtitle: string;
  icon: string;
  query: string;
  moment: string;
  tags: string[];
  sortOrder: number;
  startsOn: string;
  endsOn: string;
  areas: string[];
  translations: Record<string, Translation>;
  hidden: boolean;
  builtIn: boolean;
  edited: boolean;
  status: 'live' | 'scheduled' | 'ended';
};
type Labelled = { id: string; label: string };
type Payload = {
  today: string;
  slots: Record<Slot, Item[]>;
  planMoments: Labelled[];
  areas: Labelled[];
  icons: string[];
  languages: string[];
  limits: { label: number; prompt: number; subtitle: number; query: number; tags: number; areas: number; key: number };
};

const QUERY_KEY = ['admin_discovery'];

const SLOTS: { id: Slot; label: string; help: string }[] = [
  { id: 'todays_plan', label: "Today's plan", help: 'The "What\'s the plan today?" options on Discover. The app still lifts the right built-in plan to the front for the time of day; dated items show first.' },
  { id: 'search_suggestion', label: 'Quick searches', help: 'The "Try" chips on the search screen, before anything is typed.' },
  { id: 'guide_prompt', label: 'Guide prompts', help: 'The question chips that open a Local Guide chat.' },
  { id: 'guide_prompt_rainy', label: 'Rainy-day prompts', help: 'The Local Guide question chips shown instead when it is raining.' },
];

const LANGUAGE_NAMES: Record<string, string> = { si: 'Sinhala', nl: 'Dutch', de: 'German', fr: 'French', ru: 'Russian' };

// The app's icon names, drawn with the closest Lucide icon for the preview.
const ICONS: Record<string, string> = {
  auto_awesome: 'Sparkles', local_bar: 'Wine', favorite: 'Heart', family: 'Users', cafe: 'Coffee', music: 'Music',
  explore: 'Compass', headphones: 'Headphones', stories: 'BookOpen', route: 'Route', lightbulb: 'Lightbulb',
  landscape: 'Mountain', fort: 'Castle', temple: 'Landmark', terrain: 'MountainSnow', celebration: 'PartyPopper',
  beach: 'TreePalm', restaurant: 'UtensilsCrossed', nightlife: 'Martini', spa: 'Flower2', hiking: 'Footprints',
  park: 'Trees', shopping: 'ShoppingBag', event: 'CalendarDays', star: 'Star', offer: 'Tag', sunny: 'Sun',
  rainy: 'CloudRain', festival: 'Tent', sailing: 'Sailboat', surfing: 'Waves', work: 'Laptop', chat: 'MessageCircle',
};
const lucideFor = (name: string): LucideIcon =>
  (Icons as unknown as Record<string, LucideIcon>)[ICONS[name] ?? ''] ?? Icons.Sparkles;

const isPrompt = (slot: Slot) => slot === 'guide_prompt' || slot === 'guide_prompt_rainy';

function keyFromLabel(label: string, max: number) {
  return label.toLowerCase().replace(/[^a-z0-9]+/g, '_').replace(/^_+|_+$/g, '').slice(0, max).replace(/_+$/, '');
}

const fmtDay = (d: string) => (d ? new Date(`${d}T00:00:00`).toLocaleDateString(undefined, { day: 'numeric', month: 'short', year: 'numeric' }) : '');
function windowText(it: Item) {
  if (it.startsOn && it.endsOn) return it.startsOn === it.endsOn ? fmtDay(it.startsOn) : `${fmtDay(it.startsOn)} – ${fmtDay(it.endsOn)}`;
  if (it.startsOn) return `from ${fmtDay(it.startsOn)}`;
  if (it.endsOn) return `until ${fmtDay(it.endsOn)}`;
  return '';
}

export default function DiscoveryPage() {
  const qc = useQueryClient();
  const { data: me } = useMe();
  const canManage = hasAdminPerm(me, 'content.publish');

  const { data, error, isLoading } = useQuery<Payload>({
    queryKey: QUERY_KEY,
    queryFn: () => api.get<Payload>('/admin/discovery'),
  });

  const [slot, setSlot] = useState<Slot>('todays_plan');
  const [editing, setEditing] = useState<Item | 'new' | null>(null);
  const [actionError, setActionError] = useState<string | null>(null);
  const [dragKey, setDragKey] = useState<string | null>(null);
  const [previewArea, setPreviewArea] = useState('');

  const items = useMemo(() => data?.slots[slot] ?? [], [data, slot]);
  const areaName = useMemo(() => new Map((data?.areas ?? []).map((a) => [a.id, a.label])), [data]);
  const momentName = useMemo(() => new Map((data?.planMoments ?? []).map((m) => [m.id, m.label])), [data]);

  const onSaved = (p: Payload) => { setActionError(null); qc.setQueryData(QUERY_KEY, p); };
  const onError = (e: unknown) => {
    setActionError((e as Error)?.message || 'Something went wrong. Try again.');
    qc.invalidateQueries({ queryKey: QUERY_KEY });
  };

  const reorder = useMutation({
    mutationFn: (keys: string[]) => api.put<Payload>(`/admin/discovery/${slot}/order`, { keys }),
    onSuccess: onSaved,
    onError,
  });
  const setHidden = useMutation({
    mutationFn: ({ it, hidden }: { it: Item; hidden: boolean }) =>
      api.post<Payload>(`/admin/discovery/${slot}/${it.key}/${hidden ? 'hide' : 'show'}`),
    onSuccess: onSaved,
    onError,
  });
  const remove = useMutation({
    mutationFn: (it: Item) => api.del<Payload>(`/admin/discovery/${slot}/${it.key}`),
    onSuccess: onSaved,
    onError,
  });
  const busy = reorder.isPending || setHidden.isPending || remove.isPending;

  // Reorder sends every key (hidden ones keep their place) so the server
  // can refuse a stale list.
  const moveTo = (from: number, to: number) => {
    if (from === to || to < 0 || to >= items.length) return;
    const order = items.map((x) => x.key);
    const [k] = order.splice(from, 1);
    order.splice(to, 0, k);
    reorder.mutate(order);
  };

  // What a traveller sees today: live, not hidden, and (with an area
  // picked) untargeted or targeting that area.
  const preview = items.filter((it) => !it.hidden && it.status === 'live'
    && (it.areas.length === 0 || (previewArea !== '' && it.areas.includes(previewArea))));

  return (
    <Shell>
      {error && <InlineErrorBanner message="Couldn't load the discovery lists." />}

      <div className="flex flex-wrap items-start justify-between gap-4 mb-2">
        <div>
          <h1 className="text-xl font-bold">Discovery</h1>
          <p className="text-[13px] text-muted mt-1 max-w-2xl">
            The app&apos;s busiest entry points. Changes reach the app with no update (it re-checks within about 30 minutes).
            Dated items appear and disappear on their days (Sri Lanka time); area-targeted items show only to travellers in those areas.
          </p>
        </div>
        {canManage && (
          <button className="btn btn-primary text-sm px-4 py-2" onClick={() => setEditing('new')}>+ New item</button>
        )}
      </div>

      <div className="flex flex-wrap gap-2 my-5" role="tablist">
        {SLOTS.map((s) => (
          <button
            key={s.id}
            role="tab"
            aria-selected={slot === s.id}
            onClick={() => { setSlot(s.id); setActionError(null); }}
            className={`px-4 py-2 rounded-full text-[13px] font-bold border transition-colors ${
              slot === s.id ? 'bg-primary text-white border-primary' : 'border-line text-muted hover:text-ink'
            }`}
          >
            {s.label} <span className="opacity-70">({data?.slots[s.id]?.filter((x) => !x.hidden && x.status === 'live').length ?? 0})</span>
          </button>
        ))}
      </div>

      <p className="text-[12.5px] text-muted mb-4">{SLOTS.find((s) => s.id === slot)?.help}</p>

      {actionError && <InlineErrorBanner message={actionError} />}

      {isLoading ? (
        <div className="flex justify-center p-10"><Icons.Loader2 className="animate-spin text-muted" size={24} /></div>
      ) : (
        <div className="grid gap-6 lg:grid-cols-[1fr_300px] items-start">
          <div className="panel divide-y divide-line">
            {items.map((it, i) => {
              const Icon = lucideFor(it.icon);
              return (
                <div
                  key={it.key}
                  onDragOver={(e) => { if (dragKey) e.preventDefault(); }}
                  onDrop={(e) => {
                    e.preventDefault();
                    const from = items.findIndex((x) => x.key === dragKey);
                    setDragKey(null);
                    if (from >= 0) moveTo(from, i);
                  }}
                  className={`flex items-center gap-3 p-3 ${it.hidden || it.status === 'ended' ? 'opacity-60' : ''} ${dragKey === it.key ? 'bg-accent/40' : ''}`}
                >
                  {canManage && (
                    <button
                      type="button"
                      draggable={!busy}
                      onDragStart={(e) => { setDragKey(it.key); e.dataTransfer.effectAllowed = 'move'; }}
                      onDragEnd={() => setDragKey(null)}
                      onKeyDown={(e) => {
                        if (busy) return;
                        if (e.key === 'ArrowUp') { e.preventDefault(); moveTo(i, i - 1); }
                        if (e.key === 'ArrowDown') { e.preventDefault(); moveTo(i, i + 1); }
                      }}
                      title="Drag to reorder (or focus and use the arrow keys)"
                      aria-label={`Reorder ${it.label}: drag, or use the up and down arrow keys`}
                      className="cursor-grab text-muted hover:text-ink shrink-0 disabled:opacity-40"
                      disabled={busy}
                    >
                      <Icons.GripVertical size={16} />
                    </button>
                  )}
                  {!isPrompt(slot) && <Icon size={16} className="text-primary shrink-0" />}
                  <div className="flex-1 min-w-0">
                    <div className="font-bold text-[14px] truncate">
                      {it.label}
                      {it.hidden && <Badge tone="muted">Hidden</Badge>}
                      {!it.builtIn && <Badge tone="primary">Added</Badge>}
                      {it.status === 'scheduled' && <Badge tone="primary">Scheduled</Badge>}
                      {it.status === 'ended' && <Badge tone="muted">Ended</Badge>}
                    </div>
                    <div className="text-[12px] text-muted truncate">
                      {[
                        it.subtitle,
                        slot === 'todays_plan' && (it.moment ? `works like ${momentName.get(it.moment) ?? it.moment}` : `runs “${it.query || it.label}”`),
                        slot === 'search_suggestion' && `searches “${it.query || it.label}”`,
                        windowText(it),
                        it.areas.length > 0 && `only in ${it.areas.map((a) => areaName.get(a) ?? a).join(', ')}`,
                        Object.keys(it.translations ?? {}).length > 0 && `${Object.keys(it.translations).length} translation(s)`,
                      ].filter(Boolean).join(' · ')}
                    </div>
                  </div>
                  {canManage && (
                    <div className="flex gap-1 shrink-0">
                      <IconButton title="Edit" onClick={() => setEditing(it)}><Icons.Pencil size={13} /></IconButton>
                      <IconButton
                        title={it.hidden ? 'Show' : 'Hide'}
                        disabled={busy}
                        onClick={() => setHidden.mutate({ it, hidden: !it.hidden })}
                      >
                        {it.hidden ? <Icons.Eye size={13} /> : <Icons.EyeOff size={13} />}
                      </IconButton>
                      {!it.builtIn && (
                        <IconButton
                          title="Delete"
                          disabled={busy}
                          onClick={() => { if (window.confirm(`Delete "${it.label}"? This can't be undone.`)) remove.mutate(it); }}
                        >
                          <Icons.Trash2 size={13} />
                        </IconButton>
                      )}
                    </div>
                  )}
                </div>
              );
            })}
            {items.length === 0 && <div className="p-6 text-[13px] text-muted">Nothing here yet.</div>}
          </div>

          <PhonePreview
            slot={slot}
            items={preview}
            areas={data?.areas ?? []}
            area={previewArea}
            onArea={setPreviewArea}
          />
        </div>
      )}

      {editing && data && (
        <ItemModal
          slot={slot}
          item={editing === 'new' ? undefined : editing}
          data={data}
          onClose={() => setEditing(null)}
          onSaved={(p) => { setEditing(null); onSaved(p); }}
        />
      )}
    </Shell>
  );
}

function Badge({ tone, children }: { tone: 'muted' | 'primary'; children: React.ReactNode }) {
  return <span className={`ml-2 text-[11px] font-semibold ${tone === 'primary' ? 'text-primary' : 'text-muted'}`}>{children}</span>;
}

function IconButton({ title, onClick, disabled, children }: { title: string; onClick: () => void; disabled?: boolean; children: React.ReactNode }) {
  return (
    <button
      type="button"
      title={title}
      aria-label={title}
      disabled={disabled}
      onClick={onClick}
      className="w-8 h-8 rounded bg-bg hover:bg-accent flex items-center justify-center text-muted hover:text-primary transition-colors border border-line disabled:opacity-40 disabled:pointer-events-none"
    >
      {children}
    </button>
  );
}

// A rough phone frame showing today's chips the way the app lays them out.
function PhonePreview({ slot, items, areas, area, onArea }: {
  slot: Slot; items: Item[]; areas: Labelled[]; area: string; onArea: (a: string) => void;
}) {
  const title = slot === 'todays_plan' ? "What's the plan today?" : slot === 'search_suggestion' ? 'Try' : 'Ask your local guide';
  return (
    <div className="sticky top-4">
      <div className="flex items-center justify-between mb-2 gap-2">
        <span className="text-[12px] font-bold text-muted uppercase tracking-wide">Today in the app</span>
        <select aria-label="Preview as a traveller in" className="input !py-1 !text-[12px] max-w-[150px]" value={area} onChange={(e) => onArea(e.target.value)}>
          <option value="">Anywhere else</option>
          {areas.map((a) => <option key={a.id} value={a.id}>{a.label}</option>)}
        </select>
      </div>
      <div className="mx-auto w-[280px] rounded-[2rem] border-[6px] border-ink/80 bg-white p-4 min-h-[380px] shadow-xl text-[#1f2933]">
        <div className="mx-auto mb-4 h-1.5 w-16 rounded-full bg-black/20" />
        <div className={`font-extrabold mb-3 ${slot === 'search_suggestion' ? 'text-[12px] text-black/50' : 'text-[16px]'}`}>{title}</div>
        <div className={isPrompt(slot) ? 'flex flex-col gap-2' : 'flex flex-wrap gap-2'}>
          {items.map((it) => {
            const Icon = lucideFor(it.icon);
            return (
              <span key={it.key} className={`inline-flex items-center gap-1.5 rounded-full border border-black/15 px-3 py-1.5 text-[12px] font-semibold ${isPrompt(slot) ? 'self-start' : ''}`}>
                {!isPrompt(slot) && <Icon size={13} className="text-[#e8663d]" />}
                {it.label}
              </span>
            );
          })}
          {slot === 'todays_plan' && (
            <span className="inline-flex items-center gap-1.5 rounded-full border border-black/15 px-3 py-1.5 text-[12px] font-semibold">
              <Icons.Mic size={13} className="text-[#e8663d]" /> Something else
            </span>
          )}
          {items.length === 0 && slot !== 'todays_plan' && <span className="text-[12px] text-black/40">No chips today.</span>}
        </div>
      </div>
      <p className="text-[11px] text-muted mt-2 text-center">Live items for today, in your order. Translated wording shows in the traveller&apos;s language.</p>
    </div>
  );
}

function ItemModal({ slot, item, data, onClose, onSaved }: {
  slot: Slot; item?: Item; data: Payload; onClose: () => void; onSaved: (p: Payload) => void;
}) {
  const isNew = !item;
  const prompt = isPrompt(slot);
  const lockedMoment = !!item?.builtIn && slot === 'todays_plan';
  const labelMax = prompt ? data.limits.prompt : data.limits.label;
  const [label, setLabel] = useState(item?.label ?? '');
  const [key, setKey] = useState(item?.key ?? '');
  const [keyTouched, setKeyTouched] = useState(false);
  const [subtitle, setSubtitle] = useState(item?.subtitle ?? '');
  const [icon, setIcon] = useState(item?.icon ?? '');
  const [moment, setMoment] = useState(item?.moment ?? '');
  const [query, setQuery] = useState(item?.query ?? '');
  const [tags, setTags] = useState((item?.tags ?? []).join(', '));
  const [startsOn, setStartsOn] = useState(item?.startsOn ?? '');
  const [endsOn, setEndsOn] = useState(item?.endsOn ?? '');
  const [areas, setAreas] = useState<string[]>(item?.areas ?? []);
  const [areaSearch, setAreaSearch] = useState('');
  const [translations, setTranslations] = useState<Record<string, Translation>>(item?.translations ?? {});
  const [showTranslations, setShowTranslations] = useState(Object.keys(item?.translations ?? {}).length > 0);
  const { errors, check, clear, fieldProps } = useRequiredFields();

  const effectiveKey = isNew ? (keyTouched ? key : keyFromLabel(label, data.limits.key)) : item!.key;
  const keyRule = (v: string) => (!isNew ? null
    : !v ? 'Enter a key'
    : /^[a-z0-9]+(_[a-z0-9]+)*$/.test(v) && v.length <= data.limits.key ? null
    : 'Use lowercase letters, numbers and single underscores');
  const areaName = new Map(data.areas.map((a) => [a.id, a.label]));
  const areaMatches = data.areas.filter((a) => !areas.includes(a.id) && a.label.toLowerCase().includes(areaSearch.trim().toLowerCase()));

  const mutation = useMutation({
    mutationFn: () => {
      const tr: Record<string, Translation> = {};
      for (const [lang, t] of Object.entries(translations)) {
        if (t.label.trim() || (t.subtitle ?? '').trim()) tr[lang] = { label: t.label.trim(), subtitle: (t.subtitle ?? '').trim() };
      }
      const body = {
        key: effectiveKey, label: label.trim(), subtitle: subtitle.trim(), icon, moment, query: query.trim(),
        tags: tags.split(',').map((t) => t.trim()).filter(Boolean), startsOn, endsOn, areas, translations: tr,
      };
      return isNew
        ? api.post<Payload>(`/admin/discovery/${slot}`, body)
        : api.put<Payload>(`/admin/discovery/${slot}/${item!.key}`, body);
    },
    onSuccess: onSaved,
  });

  const setTr = (lang: string, field: keyof Translation, v: string) =>
    setTranslations((t) => ({ ...t, [lang]: { label: t[lang]?.label ?? '', subtitle: t[lang]?.subtitle ?? '', [field]: v } }));

  const labelCls = 'text-[12px] font-bold text-muted uppercase tracking-wide';

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/60 backdrop-blur-sm p-4">
      <div className="bg-surface w-full max-w-lg rounded-xl shadow-2xl border border-line flex flex-col max-h-full">
        <div className="flex items-center justify-between p-5 border-b border-line shrink-0">
          <h2 className="text-lg font-bold">{isNew ? 'New item' : 'Edit item'} · {SLOTS.find((s) => s.id === slot)?.label}</h2>
          <button onClick={onClose} className="text-muted hover:text-ink" aria-label="Close"><Icons.X size={20} /></button>
        </div>

        <form
          noValidate
          className="flex flex-col overflow-y-auto p-5 gap-5"
          onSubmit={(e) => {
            e.preventDefault();
            if (mutation.isPending) return;
            if (!check({
              dsLabel: requiredRule(label, 'Enter a label'),
              dsKey: keyRule(effectiveKey),
              dsEnds: startsOn && endsOn && endsOn < startsOn ? 'The end date is before the start date' : null,
            })) return;
            mutation.mutate();
          }}
        >
          {mutation.isError && (
            <div className="bg-red-500/10 text-red-500 p-3 rounded text-sm font-semibold">
              Couldn&apos;t save: {(mutation.error as Error)?.message || 'try again.'}
            </div>
          )}

          <div className="flex flex-col gap-1.5">
            <label className={labelCls} htmlFor="ds-label">{prompt ? 'Question' : 'Label'}</label>
            <input id="ds-label" value={label} maxLength={labelMax} className="input"
              placeholder={prompt ? 'e.g. Where are the Vesak pandals tonight?' : slot === 'todays_plan' ? 'e.g. Poya day temples' : 'e.g. Esala Perahera'}
              {...fieldProps('dsLabel')}
              onChange={(e) => { setLabel(e.target.value); if (e.target.value.trim()) clear('dsLabel'); }} />
            <FieldError id={fieldErrorId('dsLabel')} message={errors.dsLabel} />
          </div>

          {isNew && (
            <div className="flex flex-col gap-1.5">
              <label className={labelCls} htmlFor="ds-key">Key</label>
              <input id="ds-key" value={effectiveKey} className="input font-mono" {...fieldProps('dsKey')}
                onChange={(e) => { const v = e.target.value.trim().toLowerCase(); setKeyTouched(true); setKey(v); if (keyRule(v) === null) clear('dsKey'); }} />
              <FieldError id={fieldErrorId('dsKey')} message={errors.dsKey} />
              <span className="text-[11px] text-muted">Made from the label unless you edit it. It can&apos;t be changed later.</span>
            </div>
          )}

          {slot === 'todays_plan' && (
            <>
              <div className="flex flex-col gap-1.5">
                <label className={labelCls} htmlFor="ds-sub">Subtitle (optional)</label>
                <input id="ds-sub" value={subtitle} maxLength={data.limits.subtitle} className="input" onChange={(e) => setSubtitle(e.target.value)} />
              </div>
              <div className="flex flex-col gap-1.5">
                <label className={labelCls} htmlFor="ds-moment">Matching</label>
                <select id="ds-moment" className="input" value={moment} disabled={lockedMoment} onChange={(e) => setMoment(e.target.value)}>
                  <option value="">Run a search phrase</option>
                  {data.planMoments.map((m) => <option key={m.id} value={m.id}>Works like “{m.label}”</option>)}
                </select>
                <span className="text-[11px] text-muted">
                  {lockedMoment ? 'A built-in plan keeps its own matching.' : 'Reuse a built-in plan’s matching, or let the app match a phrase as if the traveller typed it.'}
                </span>
              </div>
              {!moment && (
                <>
                  <div className="flex flex-col gap-1.5">
                    <label className={labelCls} htmlFor="ds-query">Search phrase (optional)</label>
                    <input id="ds-query" value={query} maxLength={data.limits.query} className="input" placeholder="Left empty, the label is used"
                      onChange={(e) => setQuery(e.target.value)} />
                  </div>
                  <div className="flex flex-col gap-1.5">
                    <label className={labelCls} htmlFor="ds-tags">Extra keywords (optional)</label>
                    <input id="ds-tags" value={tags} className="input" placeholder="e.g. temple, heritage" onChange={(e) => setTags(e.target.value)} />
                    <span className="text-[11px] text-muted">Comma-separated, up to {data.limits.tags}. Added to the phrase for matching.</span>
                  </div>
                </>
              )}
            </>
          )}

          {slot === 'search_suggestion' && (
            <div className="flex flex-col gap-1.5">
              <label className={labelCls} htmlFor="ds-query">Searches for (optional)</label>
              <input id="ds-query" value={query} maxLength={data.limits.query} className="input" placeholder="Left empty, the label is searched"
                onChange={(e) => setQuery(e.target.value)} />
            </div>
          )}

          {!prompt && (
            <div className="flex flex-col gap-1.5">
              <label className={labelCls} htmlFor="ds-icon">Icon</label>
              <div className="flex items-center gap-2">
                <select id="ds-icon" className="input flex-1" value={icon} onChange={(e) => setIcon(e.target.value)}>
                  <option value="">Default (sparkle)</option>
                  {data.icons.map((n) => <option key={n} value={n}>{n.replace(/_/g, ' ')}</option>)}
                </select>
                {(() => { const I = lucideFor(icon); return <I size={18} className="text-primary" />; })()}
              </div>
            </div>
          )}

          <div className="grid grid-cols-2 gap-3">
            <div className="flex flex-col gap-1.5">
              <label className={labelCls} htmlFor="ds-start">Show from</label>
              <input id="ds-start" type="date" value={startsOn} className="input" onChange={(e) => { setStartsOn(e.target.value); clear('dsEnds'); }} />
            </div>
            <div className="flex flex-col gap-1.5">
              <label className={labelCls} htmlFor="ds-end">Until (inclusive)</label>
              <input id="ds-end" type="date" value={endsOn} className="input" {...fieldProps('dsEnds')} onChange={(e) => { setEndsOn(e.target.value); clear('dsEnds'); }} />
            </div>
            <div className="col-span-2 -mt-1">
              <FieldError id={fieldErrorId('dsEnds')} message={errors.dsEnds} />
              <span className="text-[11px] text-muted">Sri Lanka dates. Leave both empty to show it every day.</span>
            </div>
          </div>

          <div className="flex flex-col gap-1.5">
            <label className={labelCls} htmlFor="ds-area">Only in these areas (optional)</label>
            <div className="flex flex-wrap gap-1.5 min-h-[28px]">
              {areas.map((a) => (
                <button key={a} type="button" onClick={() => setAreas((xs) => xs.filter((x) => x !== a))}
                  className="inline-flex items-center gap-1 rounded-full border border-primary/40 bg-primary/10 text-primary px-2.5 py-1 text-[12px] font-semibold">
                  {areaName.get(a) ?? a} <Icons.X size={11} />
                </button>
              ))}
              {areas.length === 0 && <span className="text-[12px] text-muted">Everywhere.</span>}
            </div>
            {areas.length < data.limits.areas && (
              <>
                <input id="ds-area" value={areaSearch} onChange={(e) => setAreaSearch(e.target.value)} className="input" placeholder="Search areas…" />
                <div className="max-h-32 overflow-y-auto border border-line rounded p-2 flex flex-wrap gap-1.5">
                  {areaMatches.map((a) => (
                    <button key={a.id} type="button" onClick={() => setAreas((xs) => [...xs, a.id])}
                      className="rounded-full border border-line px-2.5 py-1 text-[12px] font-semibold text-muted hover:text-ink">
                      {a.label}
                    </button>
                  ))}
                </div>
              </>
            )}
          </div>

          <div className="flex flex-col gap-2">
            <button type="button" className="text-left text-[12px] font-bold text-primary" onClick={() => setShowTranslations((v) => !v)}>
              {showTranslations ? '− Hide translations' : '+ Translations (optional)'}
            </button>
            {showTranslations && data.languages.map((lang) => (
              <div key={lang} className="grid gap-1.5">
                <span className="text-[11px] font-bold text-muted">{LANGUAGE_NAMES[lang] ?? lang}</span>
                <input aria-label={`${LANGUAGE_NAMES[lang] ?? lang} label`} value={translations[lang]?.label ?? ''} maxLength={labelMax} className="input"
                  placeholder={prompt ? 'Question' : 'Label'} onChange={(e) => setTr(lang, 'label', e.target.value)} />
                {slot === 'todays_plan' && (
                  <input aria-label={`${LANGUAGE_NAMES[lang] ?? lang} subtitle`} value={translations[lang]?.subtitle ?? ''} maxLength={data.limits.subtitle} className="input"
                    placeholder="Subtitle" onChange={(e) => setTr(lang, 'subtitle', e.target.value)} />
                )}
              </div>
            ))}
            {showTranslations && <span className="text-[11px] text-muted">Empty languages show the English wording.</span>}
          </div>

          <div className="flex justify-end gap-3 mt-2 pt-4 border-t border-line">
            <button type="button" onClick={onClose} className="btn bg-accent text-accent-foreground px-4 py-2 hover:bg-accent/80">Cancel</button>
            <button type="submit" disabled={mutation.isPending} className="btn btn-primary px-4 py-2 flex items-center gap-2">
              {mutation.isPending && <Icons.Loader2 size={14} className="animate-spin" />}
              {isNew ? 'Add item' : 'Save changes'}
            </button>
          </div>
        </form>
      </div>
    </div>
  );
}
