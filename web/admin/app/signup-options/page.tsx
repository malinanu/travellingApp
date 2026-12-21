'use client';

// Sign-up options: the travel styles ("How do you travel?") and interests
// ("What are you into?") travellers pick in onboarding and on their
// profile. The app reads the active ones from GET /signup-options, so
// changes here reach it without an app release (within about 5 minutes).
// IDs are stored on traveller accounts, so they never change and options
// are archived rather than deleted.

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import * as Icons from 'lucide-react';
import { useMemo, useState } from 'react';
import { FieldError, fieldErrorId, requiredRule, useRequiredFields, SUPPORTED_ICON_NAMES } from '@spotto/shared';
import Shell, { hasAdminPerm, useMe } from '../../components/shell';
import { InlineErrorBanner } from '../../components/route-status';
import { api } from '../../lib/api';

type Kind = 'travel_style' | 'interest';
type Translation = { label?: string; blurb?: string };
type SignupOption = {
  kind: Kind;
  slug: string;
  label: string;
  blurb: string;
  icon: string;
  category: string;
  sortOrder: number;
  active: boolean;
  translations: Record<string, Translation>;
};
type AdminPayload = {
  travelStyles: SignupOption[];
  interests: SignupOption[];
  interestCategories: string[];
  locales: string[];
};

const QUERY_KEY = ['admin_signup_options'];

const CATEGORY_LABELS: Record<string, string> = {
  activity: 'Activity', vibe: 'Vibe', food: 'Food & Drink', stay: 'Stay', transport: 'Transport',
};
// Icon the app shows for an interest with no icon of its own (mirrors
// _iconForTagCategory in the app's onboarding screen).
const CATEGORY_ICONS: Record<string, string> = {
  activity: 'Compass', vibe: 'Sparkles', food: 'Utensils', stay: 'BedDouble', transport: 'Car',
};
const LOCALE_LABELS: Record<string, string> = {
  de: 'German', fr: 'French', nl: 'Dutch', ru: 'Russian', si: 'Sinhala',
};

function IconOf({ name, size = 16, className }: { name: string; size?: number; className?: string }) {
  const Comp = (Icons as any)[name] || Icons.CircleDashed;
  return <Comp size={size} className={className} />;
}

function slugify(label: string) {
  return label.toLowerCase().trim().replace(/[^a-z0-9]+/g, '-').replace(/^-+|-+$/g, '').slice(0, 48).replace(/-+$/, '');
}

export default function SignupOptionsPage() {
  const qc = useQueryClient();
  const { data: me } = useMe();
  const canManage = hasAdminPerm(me, 'signup_options.manage');

  const { data, error, isLoading } = useQuery<AdminPayload>({
    queryKey: QUERY_KEY,
    queryFn: () => api.get<AdminPayload>('/admin/signup-options'),
  });

  const [kind, setKind] = useState<Kind>('travel_style');
  const [category, setCategory] = useState<string | null>(null);
  const [showArchived, setShowArchived] = useState(false);
  const [editing, setEditing] = useState<SignupOption | 'new' | null>(null);
  const [actionError, setActionError] = useState<string | null>(null);

  const all = useMemo(() => (kind === 'travel_style' ? data?.travelStyles : data?.interests) ?? [], [data, kind]);
  const active = all.filter((o) => o.active);
  const archived = all.filter((o) => !o.active);
  const visible = category ? active.filter((o) => o.category === category) : active;

  const refresh = () => qc.invalidateQueries({ queryKey: QUERY_KEY });
  const onError = (e: unknown) => setActionError((e as Error)?.message || 'Something went wrong. Try again.');

  const reorder = useMutation({
    mutationFn: (slugs: string[]) => api.put(`/admin/signup-options/${kind}/order`, { slugs }),
    onSuccess: () => { setActionError(null); refresh(); },
    onError: (e) => { onError(e); refresh(); },
  });
  const setActive = useMutation({
    mutationFn: ({ o, to }: { o: SignupOption; to: boolean }) =>
      api.post(`/admin/signup-options/${o.kind}/${o.slug}/${to ? 'restore' : 'archive'}`),
    onSuccess: () => { setActionError(null); refresh(); },
    onError,
  });

  // Reorder sends every option of the kind (archived ones keep their place
  // at the end) so the server can refuse a stale list.
  const move = (o: SignupOption, delta: -1 | 1) => {
    const order = active.map((x) => x.slug);
    const i = order.indexOf(o.slug);
    const j = i + delta;
    if (i < 0 || j < 0 || j >= order.length) return;
    [order[i], order[j]] = [order[j], order[i]];
    reorder.mutate([...order, ...archived.map((x) => x.slug)]);
  };

  const busy = reorder.isPending || setActive.isPending;

  return (
    <Shell>
      {error && <InlineErrorBanner message="Couldn't load the sign-up options." />}

      <div className="flex flex-wrap items-start justify-between gap-4 mb-2">
        <div>
          <h1 className="text-xl font-bold">Sign-up options</h1>
          <p className="text-[13px] text-muted mt-1 max-w-2xl">
            What travellers pick when they sign up and on their profile. Changes reach the app within about 5 minutes,
            with no app update. Archived options disappear for new picks, and travellers who already chose them keep them.
          </p>
        </div>
        {canManage && (
          <button className="btn btn-primary text-sm px-4 py-2" onClick={() => setEditing('new')}>
            + New {kind === 'travel_style' ? 'travel style' : 'interest'}
          </button>
        )}
      </div>

      <div className="flex gap-2 my-5" role="tablist">
        {([['travel_style', 'Travel styles', data?.travelStyles], ['interest', 'Interests', data?.interests]] as const).map(([k, label, list]) => (
          <button
            key={k}
            role="tab"
            aria-selected={kind === k}
            onClick={() => { setKind(k); setCategory(null); setActionError(null); }}
            className={`px-4 py-2 rounded-full text-[13px] font-bold border transition-colors ${
              kind === k ? 'bg-primary text-white border-primary' : 'border-line text-muted hover:text-ink'
            }`}
          >
            {label} <span className="opacity-70">({list?.filter((o) => o.active).length ?? 0})</span>
          </button>
        ))}
      </div>

      <p className="text-[12.5px] text-muted mb-4">
        {kind === 'travel_style'
          ? 'Step 1 of sign-up, "How do you travel?". Travellers pick one or more.'
          : 'Step 2 of sign-up, "What are you into?". Travellers filter by category and pick one or more.'}
      </p>

      {kind === 'interest' && data && (
        <div className="flex flex-wrap gap-2 mb-4">
          {[null, ...data.interestCategories].map((c) => (
            <button
              key={c ?? 'all'}
              onClick={() => setCategory(c)}
              className={`px-3 py-1.5 rounded-full text-[12.5px] font-semibold border ${
                category === c ? 'bg-accent text-primary border-primary/40' : 'border-line text-muted hover:text-ink'
              }`}
            >
              {c ? CATEGORY_LABELS[c] ?? c : 'All'}
            </button>
          ))}
        </div>
      )}

      {actionError && <InlineErrorBanner message={actionError} />}

      {isLoading ? (
        <div className="flex justify-center p-10"><Icons.Loader2 className="animate-spin text-muted" size={24} /></div>
      ) : (
        <>
          {category && canManage && (
            <p className="text-[12px] text-muted mb-2">Choose All to change the order.</p>
          )}
          <div className="panel divide-y divide-line">
            {visible.map((o) => {
              const idx = active.indexOf(o);
              return (
                <OptionRow
                  key={o.slug}
                  o={o}
                  controls={canManage && (
                    <>
                      {!category && (
                        <>
                          <IconButton title="Move up" disabled={busy || idx === 0} onClick={() => move(o, -1)}><Icons.ArrowUp size={13} /></IconButton>
                          <IconButton title="Move down" disabled={busy || idx === active.length - 1} onClick={() => move(o, 1)}><Icons.ArrowDown size={13} /></IconButton>
                        </>
                      )}
                      <IconButton title="Edit" onClick={() => setEditing(o)}><Icons.Pencil size={13} /></IconButton>
                      <IconButton
                        title="Archive"
                        disabled={busy}
                        onClick={() => {
                          if (window.confirm(`Archive "${o.label}"? New travellers won't see it. Travellers who already picked it keep it, and you can restore it any time.`)) {
                            setActive.mutate({ o, to: false });
                          }
                        }}
                      >
                        <Icons.Archive size={13} />
                      </IconButton>
                    </>
                  )}
                />
              );
            })}
            {visible.length === 0 && <div className="p-6 text-[13px] text-muted">Nothing here yet.</div>}
          </div>

          {archived.length > 0 && (
            <div className="mt-6">
              <button className="text-[13px] font-semibold text-muted hover:text-ink flex items-center gap-1.5" onClick={() => setShowArchived((v) => !v)}>
                {showArchived ? <Icons.ChevronDown size={14} /> : <Icons.ChevronRight size={14} />}
                Archived ({archived.length})
              </button>
              {showArchived && (
                <div className="panel divide-y divide-line mt-2 opacity-80">
                  {archived.map((o) => (
                    <OptionRow
                      key={o.slug}
                      o={o}
                      controls={canManage && (
                        <button
                          className="btn bg-accent text-accent-foreground text-[12px] px-3 py-1.5"
                          disabled={busy}
                          onClick={() => setActive.mutate({ o, to: true })}
                        >
                          Restore
                        </button>
                      )}
                    />
                  ))}
                </div>
              )}
            </div>
          )}
        </>
      )}

      {editing && data && (
        <OptionModal
          kind={kind}
          option={editing === 'new' ? undefined : editing}
          categories={data.interestCategories}
          locales={data.locales}
          defaultCategory={category ?? data.interestCategories[0]}
          onClose={() => setEditing(null)}
          onSaved={() => { setEditing(null); refresh(); }}
        />
      )}
    </Shell>
  );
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

function OptionRow({ o, controls }: { o: SignupOption; controls: React.ReactNode }) {
  const icon = o.icon || CATEGORY_ICONS[o.category] || 'CircleDashed';
  const translated = Object.keys(o.translations ?? {});
  return (
    <div className="flex items-center gap-3 p-3">
      <div className="w-9 h-9 rounded-full bg-accent/40 flex items-center justify-center shrink-0">
        <IconOf name={icon} className="text-primary" />
      </div>
      <div className="flex-1 min-w-0">
        <div className="font-bold text-[14px] truncate">{o.label}</div>
        <div className="text-[12px] text-muted truncate">
          <span className="font-mono">{o.slug}</span>
          {o.kind === 'interest' && <> · {CATEGORY_LABELS[o.category] ?? o.category}</>}
          {o.blurb && <> · {o.blurb}</>}
          {translated.length > 0 && <> · translated: {translated.join(', ')}</>}
        </div>
      </div>
      <div className="flex gap-1 shrink-0">{controls}</div>
    </div>
  );
}

function OptionModal({
  kind, option, categories, locales, defaultCategory, onClose, onSaved,
}: {
  kind: Kind;
  option?: SignupOption;
  categories: string[];
  locales: string[];
  defaultCategory: string;
  onClose: () => void;
  onSaved: () => void;
}) {
  const isNew = !option;
  const isStyle = kind === 'travel_style';
  const [label, setLabel] = useState(option?.label ?? '');
  const [slug, setSlug] = useState(option?.slug ?? '');
  const [slugTouched, setSlugTouched] = useState(false);
  const [blurb, setBlurb] = useState(option?.blurb ?? '');
  const [category, setCategory] = useState(option?.category || defaultCategory);
  const [icon, setIcon] = useState(option?.icon ?? (isStyle ? SUPPORTED_ICON_NAMES[0] : ''));
  const [iconSearch, setIconSearch] = useState('');
  const [translations, setTranslations] = useState<Record<string, Translation>>(option?.translations ?? {});
  const { errors, check, clear, fieldProps } = useRequiredFields();

  const effectiveSlug = isNew ? (slugTouched ? slug : slugify(label)) : option!.slug;
  const slugRule = (v: string) => (!isNew ? null
    : !v ? 'Enter an ID'
    : /^[a-z0-9][a-z0-9-]{0,47}$/.test(v) ? null : 'Use lowercase letters, numbers and hyphens, starting with a letter or number');

  const mutation = useMutation({
    mutationFn: () => {
      const body = { kind, slug: effectiveSlug, label: label.trim(), blurb: blurb.trim(), icon, category: isStyle ? '' : category, translations };
      return isNew
        ? api.post<SignupOption>('/admin/signup-options', body)
        : api.put<SignupOption>(`/admin/signup-options/${kind}/${option!.slug}`, body);
    },
    onSuccess: () => onSaved(),
  });

  const filteredIcons = SUPPORTED_ICON_NAMES.filter((n) => n.toLowerCase().includes(iconSearch.trim().toLowerCase()));
  const previewIcon = icon || CATEGORY_ICONS[category] || 'CircleDashed';
  const noun = isStyle ? 'travel style' : 'interest';

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/60 backdrop-blur-sm p-4">
      <div className="bg-surface w-full max-w-lg rounded-xl shadow-2xl border border-line flex flex-col max-h-full">
        <div className="flex items-center justify-between p-5 border-b border-line shrink-0">
          <h2 className="text-lg font-bold">{isNew ? `New ${noun}` : `Edit ${noun}`}</h2>
          <button onClick={onClose} className="text-muted hover:text-ink" aria-label="Close"><Icons.X size={20} /></button>
        </div>

        <form
          noValidate
          className="flex flex-col overflow-y-auto p-5 gap-5"
          onSubmit={(e) => {
            e.preventDefault();
            if (mutation.isPending) return;
            if (!check({ soLabel: requiredRule(label, 'Enter a label'), soSlug: slugRule(effectiveSlug) })) return;
            mutation.mutate();
          }}
        >
          {mutation.isError && (
            <div className="bg-red-500/10 text-red-500 p-3 rounded text-sm font-semibold">
              Couldn&apos;t save: {(mutation.error as Error)?.message || 'try again.'}
            </div>
          )}

          <div className="flex flex-col gap-1.5">
            <label className="text-[12px] font-bold text-muted uppercase tracking-wide" htmlFor="so-label">Label</label>
            <input id="so-label" value={label} maxLength={60} className="input" placeholder={isStyle ? 'e.g. Family Traveler' : 'e.g. Wellness'}
              {...fieldProps('soLabel')}
              onChange={(e) => { setLabel(e.target.value); if (e.target.value.trim()) clear('soLabel'); }} />
            <FieldError id={fieldErrorId('soLabel')} message={errors.soLabel} />
          </div>

          <div className="flex flex-col gap-1.5">
            <label className="text-[12px] font-bold text-muted uppercase tracking-wide" htmlFor="so-slug">ID</label>
            <input id="so-slug" value={effectiveSlug} disabled={!isNew} className="input font-mono disabled:opacity-50"
              {...fieldProps('soSlug')}
              onChange={(e) => { setSlugTouched(true); setSlug(e.target.value.trim().toLowerCase()); if (slugRule(e.target.value.trim().toLowerCase()) === null) clear('soSlug'); }} />
            <FieldError id={fieldErrorId('soSlug')} message={errors.soSlug} />
            <span className="text-[11px] text-muted">
              {isNew ? 'Saved on traveller accounts, so it can’t be changed later. Made from the label unless you edit it.' : 'Saved on traveller accounts, so it can’t be changed.'}
            </span>
          </div>

          {isStyle ? (
            <div className="flex flex-col gap-1.5">
              <label className="text-[12px] font-bold text-muted uppercase tracking-wide" htmlFor="so-blurb">Description</label>
              <input id="so-blurb" value={blurb} maxLength={160} className="input" placeholder="e.g. Kid-friendly stays, easy days out."
                onChange={(e) => setBlurb(e.target.value)} />
              <span className="text-[11px] text-muted">Shown under the label on the sign-up card.</span>
            </div>
          ) : (
            <div className="flex flex-col gap-1.5">
              <label className="text-[12px] font-bold text-muted uppercase tracking-wide" htmlFor="so-category">Category</label>
              <select id="so-category" value={category} onChange={(e) => setCategory(e.target.value)} className="input">
                {categories.map((c) => <option key={c} value={c}>{CATEGORY_LABELS[c] ?? c}</option>)}
              </select>
              <span className="text-[11px] text-muted">The filter it appears under in sign-up.</span>
            </div>
          )}

          <div className="flex flex-col gap-1.5">
            <label className="text-[12px] font-bold text-muted uppercase tracking-wide">Icon</label>
            <div className="flex items-center gap-2 p-2 rounded border border-line bg-bg">
              {isStyle ? (
                <div className="flex items-center gap-3 rounded-lg border border-line bg-surface px-3 py-2 flex-1 min-w-0">
                  <IconOf name={previewIcon} size={18} className="text-primary" />
                  <div className="min-w-0">
                    <div className="text-[13px] font-bold truncate">{label || 'Label'}</div>
                    <div className="text-[11px] text-muted truncate">{blurb || 'Description'}</div>
                  </div>
                </div>
              ) : (
                <span className="inline-flex items-center gap-1.5 rounded-full border border-line bg-surface px-3 py-1.5 text-[12.5px] font-semibold">
                  <IconOf name={previewIcon} size={14} className="text-primary" /> {label || 'Label'}
                </span>
              )}
              <span className="text-[11px] text-muted ml-auto shrink-0">App preview</span>
            </div>
            <input value={iconSearch} onChange={(e) => setIconSearch(e.target.value)} className="input" placeholder="Search icons…" />
            <div className="grid grid-cols-7 gap-1.5 max-h-36 overflow-y-auto p-1 border border-line rounded">
              {!isStyle && (
                <button type="button" title="Category icon" onClick={() => setIcon('')}
                  className={`h-9 rounded flex items-center justify-center border text-[10px] font-semibold ${icon === '' ? 'border-primary bg-primary/10 text-primary' : 'border-transparent text-muted hover:bg-accent'}`}>
                  Default
                </button>
              )}
              {filteredIcons.map((name) => (
                <button key={name} type="button" title={name} aria-label={name} onClick={() => setIcon(name)}
                  className={`w-9 h-9 rounded flex items-center justify-center border transition-colors ${
                    name === icon ? 'border-primary bg-primary/10 text-primary' : 'border-transparent text-muted hover:bg-accent hover:text-primary'
                  }`}>
                  <IconOf name={name} />
                </button>
              ))}
            </div>
            <span className="text-[11px] text-muted">
              {isStyle ? 'Only icons the app can show are listed.' : 'Default uses the category’s icon, as sign-up does today. Only icons the app can show are listed.'}
            </span>
          </div>

          <div className="flex flex-col gap-2">
            <label className="text-[12px] font-bold text-muted uppercase tracking-wide">Translations (optional)</label>
            <span className="text-[11px] text-muted -mt-1">Left empty, the app shows the English text.</span>
            {locales.map((loc) => (
              <div key={loc} className="grid grid-cols-[80px_1fr] items-center gap-2">
                <span className="text-[12px] font-semibold">{LOCALE_LABELS[loc] ?? loc}</span>
                <div className="flex flex-col gap-1">
                  <input value={translations[loc]?.label ?? ''} maxLength={60} className="input text-[13px]" placeholder="Label"
                    onChange={(e) => setTranslations((t) => ({ ...t, [loc]: { ...t[loc], label: e.target.value } }))} />
                  {isStyle && (
                    <input value={translations[loc]?.blurb ?? ''} maxLength={160} className="input text-[13px]" placeholder="Description"
                      onChange={(e) => setTranslations((t) => ({ ...t, [loc]: { ...t[loc], blurb: e.target.value } }))} />
                  )}
                </div>
              </div>
            ))}
          </div>

          <div className="flex justify-end gap-3 mt-2 pt-4 border-t border-line">
            <button type="button" onClick={onClose} className="btn bg-accent text-accent-foreground px-4 py-2 hover:bg-accent/80">Cancel</button>
            <button type="submit" disabled={mutation.isPending} className="btn btn-primary px-4 py-2 flex items-center gap-2">
              {mutation.isPending && <Icons.Loader2 size={14} className="animate-spin" />}
              {isNew ? `Add ${noun}` : 'Save changes'}
            </button>
          </div>
        </form>
      </div>
    </div>
  );
}
