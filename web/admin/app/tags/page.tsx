'use client';

// Core Engine tags: the activity, vibe, food, stay and transport tags the
// app matches places, moments and free-text or voice searches against.
// The API serves the active ones with their synonyms at
// GET /api/v1/taxonomy/tags, which the app fetches at start (its compiled
// list is the offline fallback), so a new synonym changes matching with no
// app release. Slugs are stored on places and travellers' interests, so a
// slug never changes; a tag is turned off or merged, never deleted.

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import * as Icons from 'lucide-react';
import { useMemo, useState } from 'react';
import { FieldError, fieldErrorId, requiredRule, useRequiredFields } from '@spotto/shared';
import Shell, { hasAdminPerm, useMe } from '../../components/shell';
import { InlineErrorBanner } from '../../components/route-status';
import { api } from '../../lib/api';

type CoreTag = {
  slug: string;
  category: string;
  label: string;
  synonyms: string[];
  related: string[];
  parent?: string;
  description?: string;
  translations: Record<string, string>;
  sortOrder: number;
  active: boolean;
  mergedInto?: string;
  usage: number | null;
};
type Category = { id: string; label: string };
type Payload = {
  tags: CoreTag[];
  categories: Category[];
  limits: { slug: number; label: number; synonym: number; synonyms: number; related: number; description: number };
  merged?: { places: number; users: number };
};

const QUERY_KEY = ['admin_core_tags'];

function slugFromLabel(label: string) {
  return label.toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-+|-+$/g, '').slice(0, 48).replace(/-+$/, '');
}

const splitList = (s: string, sep: RegExp) => s.split(sep).map((x) => x.trim()).filter(Boolean);
const places = (n: number) => `${n} ${n === 1 ? 'place' : 'places'}`;

export default function CoreTagsPage() {
  const qc = useQueryClient();
  const { data: me } = useMe();
  const canManage = hasAdminPerm(me, 'tags.manage');

  const { data, error, isLoading } = useQuery<Payload>({
    queryKey: QUERY_KEY,
    queryFn: () => api.get<Payload>('/admin/tags'),
  });

  const [search, setSearch] = useState('');
  const [editing, setEditing] = useState<CoreTag | 'new' | null>(null);
  const [merging, setMerging] = useState<CoreTag | null>(null);
  const [notice, setNotice] = useState<string | null>(null);

  const groups = useMemo(() => {
    const q = search.trim().toLowerCase();
    const match = (t: CoreTag) => !q || t.label.toLowerCase().includes(q) || t.slug.includes(q)
      || t.synonyms.some((s) => s.toLowerCase().includes(q));
    return (data?.categories ?? []).map((c) => ({ ...c, tags: (data?.tags ?? []).filter((t) => t.category === c.id && match(t)) }));
  }, [data, search]);
  const labelOf = useMemo(() => new Map((data?.tags ?? []).map((t) => [t.slug, t.label])), [data]);

  const onSaved = (p: Payload, msg?: string) => { qc.setQueryData(QUERY_KEY, p); setNotice(msg ?? null); };

  return (
    <Shell>
      {error && <InlineErrorBanner message="Couldn't load the tags." />}

      <div className="flex flex-wrap items-start justify-between gap-4 mb-2">
        <div>
          <h1 className="text-xl font-bold">Core Engine tags</h1>
          <p className="text-[13px] text-muted mt-1 max-w-2xl">
            The tags the app matches places, moments and typed or spoken searches against. Synonyms are other words for the same tag
            (&quot;roof top&quot; for Rooftop). Changes reach the app with no update (it re-checks within an hour).
          </p>
        </div>
        {canManage && (
          <button className="btn btn-primary text-sm px-4 py-2" onClick={() => setEditing('new')}>+ New tag</button>
        )}
      </div>

      <input
        value={search}
        onChange={(e) => setSearch(e.target.value)}
        className="input my-5 max-w-sm"
        placeholder="Search tags and synonyms…"
        aria-label="Search tags and synonyms"
      />

      {notice && (
        <div className="mb-4 rounded border border-primary/30 bg-primary/10 text-primary px-3 py-2 text-[13px] font-semibold">{notice}</div>
      )}

      {isLoading ? (
        <div className="flex justify-center p-10"><Icons.Loader2 className="animate-spin text-muted" size={24} /></div>
      ) : (
        <div className="flex flex-col gap-6">
          {groups.map((g) => (
            <section key={g.id}>
              <h2 className="text-[12px] font-bold text-muted uppercase tracking-wide mb-2">{g.label} <span className="opacity-70">({g.tags.length})</span></h2>
              <div className="panel divide-y divide-line">
                {g.tags.map((t) => (
                  <div key={t.slug} className={`flex items-center gap-3 p-3 ${t.active ? '' : 'opacity-60'}`}>
                    <div className="flex-1 min-w-0">
                      <div className="font-bold text-[14px] truncate">
                        {t.label}
                        {t.mergedInto ? (
                          <span className="ml-2 text-[11px] font-semibold text-muted">Merged into {labelOf.get(t.mergedInto) ?? t.mergedInto}</span>
                        ) : !t.active && <span className="ml-2 text-[11px] font-semibold text-muted">Off</span>}
                        {t.parent && <span className="ml-2 text-[11px] font-semibold text-muted">in {labelOf.get(t.parent) ?? t.parent}</span>}
                      </div>
                      <div className="text-[12px] text-muted truncate">
                        <span className="font-mono">{t.slug}</span>
                        {t.synonyms.length > 0 && <> · {t.synonyms.join(', ')}</>}
                      </div>
                    </div>
                    {t.usage !== null && (
                      <div className="text-[12px] text-muted shrink-0 tabular-nums" title="Places whose tags resolve to this one">{places(t.usage)}</div>
                    )}
                    {canManage && !t.mergedInto && (
                      <div className="flex gap-1 shrink-0">
                        <IconButton title="Edit" onClick={() => setEditing(t)}><Icons.Pencil size={13} /></IconButton>
                        <IconButton title="Merge into another tag" onClick={() => setMerging(t)}><Icons.Merge size={13} /></IconButton>
                      </div>
                    )}
                  </div>
                ))}
                {g.tags.length === 0 && <div className="p-4 text-[13px] text-muted">{search ? 'No matches.' : 'No tags yet.'}</div>}
              </div>
            </section>
          ))}
        </div>
      )}

      {editing && data && (
        <TagModal
          tag={editing === 'new' ? undefined : editing}
          data={data}
          onClose={() => setEditing(null)}
          onSaved={(p) => { setEditing(null); onSaved(p); }}
        />
      )}
      {merging && data && (
        <MergeModal
          tag={merging}
          data={data}
          onClose={() => setMerging(null)}
          onSaved={(p) => {
            const into = labelOf.get(p.tags.find((t) => t.slug === merging.slug)?.mergedInto ?? '') ?? '';
            setMerging(null);
            onSaved(p, `Merged ${merging.label} into ${into}: ${places(p.merged?.places ?? 0)} and ${p.merged?.users ?? 0} traveller interests updated.`);
          }}
        />
      )}
    </Shell>
  );
}

function IconButton({ title, onClick, children }: { title: string; onClick: () => void; children: React.ReactNode }) {
  return (
    <button
      type="button"
      title={title}
      aria-label={title}
      onClick={onClick}
      className="w-8 h-8 rounded bg-bg hover:bg-accent flex items-center justify-center text-muted hover:text-primary transition-colors border border-line"
    >
      {children}
    </button>
  );
}

function Modal({ title, onClose, children }: { title: string; onClose: () => void; children: React.ReactNode }) {
  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/60 backdrop-blur-sm p-4">
      <div className="bg-surface w-full max-w-lg rounded-xl shadow-2xl border border-line flex flex-col max-h-full">
        <div className="flex items-center justify-between p-5 border-b border-line shrink-0">
          <h2 className="text-lg font-bold">{title}</h2>
          <button onClick={onClose} className="text-muted hover:text-ink" aria-label="Close"><Icons.X size={20} /></button>
        </div>
        {children}
      </div>
    </div>
  );
}

const labelClass = 'text-[12px] font-bold text-muted uppercase tracking-wide';

function TagModal({ tag, data, onClose, onSaved }: { tag?: CoreTag; data: Payload; onClose: () => void; onSaved: (p: Payload) => void }) {
  const isNew = !tag;
  const { limits } = data;
  const [label, setLabel] = useState(tag?.label ?? '');
  const [slug, setSlug] = useState(tag?.slug ?? '');
  const [slugTouched, setSlugTouched] = useState(false);
  const [category, setCategory] = useState(tag?.category ?? data.categories[0]?.id ?? '');
  const [synonyms, setSynonyms] = useState((tag?.synonyms ?? []).join('\n'));
  const [related, setRelated] = useState((tag?.related ?? []).join(', '));
  const [parent, setParent] = useState(tag?.parent ?? '');
  const [description, setDescription] = useState(tag?.description ?? '');
  const [si, setSi] = useState(tag?.translations?.si ?? '');
  const [ta, setTa] = useState(tag?.translations?.ta ?? '');
  const [active, setActive] = useState(tag?.active ?? true);
  const { errors, check, clear, fieldProps } = useRequiredFields();

  const effectiveSlug = isNew ? (slugTouched ? slug : slugFromLabel(label)) : tag!.slug;
  const slugRule = (v: string) => (!isNew ? null
    : !v ? 'Enter a slug'
    : /^[a-z0-9]+(-[a-z0-9]+)*$/.test(v) && v.length <= limits.slug ? null
    : 'Use lowercase letters, numbers and single hyphens');
  const parentOptions = data.tags.filter((t) => t.active && t.slug !== effectiveSlug);

  const mutation = useMutation({
    mutationFn: () => {
      const translations = { ...(tag?.translations ?? {}), si: si.trim(), ta: ta.trim() };
      const body = {
        slug: effectiveSlug, label: label.trim(), category, parent, description: description.trim(),
        synonyms: splitList(synonyms, /\n/), related: splitList(related, /[,\s]+/), translations,
        ...(isNew ? {} : { active }),
      };
      return isNew ? api.post<Payload>('/admin/tags', body) : api.put<Payload>(`/admin/tags/${tag!.slug}`, body);
    },
    onSuccess: onSaved,
  });

  return (
    <Modal title={isNew ? 'New tag' : `Edit ${tag!.label}`} onClose={onClose}>
      <form
        noValidate
        className="flex flex-col overflow-y-auto p-5 gap-5"
        onSubmit={(e) => {
          e.preventDefault();
          if (mutation.isPending) return;
          if (!check({ ctLabel: requiredRule(label, 'Enter a label'), ctSlug: slugRule(effectiveSlug) })) return;
          mutation.mutate();
        }}
      >
        {mutation.isError && (
          <div className="bg-red-500/10 text-red-500 p-3 rounded text-sm font-semibold">
            Couldn&apos;t save: {(mutation.error as Error)?.message || 'try again.'}
          </div>
        )}

        <div className="flex flex-col gap-1.5">
          <label className={labelClass} htmlFor="ct-label">Label</label>
          <input id="ct-label" value={label} maxLength={limits.label} className="input" placeholder="e.g. Rooftop"
            {...fieldProps('ctLabel')}
            onChange={(e) => { setLabel(e.target.value); if (e.target.value.trim()) clear('ctLabel'); }} />
          <FieldError id={fieldErrorId('ctLabel')} message={errors.ctLabel} />
        </div>

        <div className="flex flex-col gap-1.5">
          <label className={labelClass} htmlFor="ct-slug">Slug</label>
          <input id="ct-slug" value={effectiveSlug} disabled={!isNew} className="input font-mono disabled:opacity-50"
            {...fieldProps('ctSlug')}
            onChange={(e) => { const v = e.target.value.trim().toLowerCase(); setSlugTouched(true); setSlug(v); if (slugRule(v) === null) clear('ctSlug'); }} />
          <FieldError id={fieldErrorId('ctSlug')} message={errors.ctSlug} />
          <span className="text-[11px] text-muted">Stored on places and travellers&apos; interests, so it can&apos;t be changed{isNew ? ' later. Made from the label unless you edit it.' : '.'}</span>
        </div>

        <div className="grid grid-cols-2 gap-4">
          <div className="flex flex-col gap-1.5">
            <label className={labelClass} htmlFor="ct-category">Category</label>
            <select id="ct-category" value={category} onChange={(e) => setCategory(e.target.value)} className="input">
              {data.categories.map((c) => <option key={c.id} value={c.id}>{c.label}</option>)}
            </select>
          </div>
          <div className="flex flex-col gap-1.5">
            <label className={labelClass} htmlFor="ct-parent">Parent (optional)</label>
            <select id="ct-parent" value={parent} onChange={(e) => setParent(e.target.value)} className="input">
              <option value="">None</option>
              {parentOptions.map((t) => <option key={t.slug} value={t.slug}>{t.label}</option>)}
            </select>
          </div>
        </div>

        <div className="flex flex-col gap-1.5">
          <label className={labelClass} htmlFor="ct-synonyms">Synonyms</label>
          <textarea id="ct-synonyms" value={synonyms} rows={4} className="input" placeholder={'One per line, e.g.\nroof top\nsky bar'}
            onChange={(e) => setSynonyms(e.target.value)} />
          <span className="text-[11px] text-muted">
            Other words travellers or places use for this tag, one per line (up to {limits.synonyms}). Case, spaces and underscores don&apos;t matter.
            A word can belong to one tag only.
          </span>
        </div>

        <div className="flex flex-col gap-1.5">
          <label className={labelClass} htmlFor="ct-related">Related tags (optional)</label>
          <input id="ct-related" value={related} className="input font-mono" placeholder="beach-lounging, surf-hostel" onChange={(e) => setRelated(e.target.value)} />
          <span className="text-[11px] text-muted">Slugs, separated by commas.</span>
        </div>

        <div className="grid grid-cols-2 gap-4">
          <div className="flex flex-col gap-1.5">
            <label className={labelClass} htmlFor="ct-si">Sinhala label</label>
            <input id="ct-si" value={si} maxLength={limits.label} className="input" onChange={(e) => setSi(e.target.value)} />
          </div>
          <div className="flex flex-col gap-1.5">
            <label className={labelClass} htmlFor="ct-ta">Tamil label</label>
            <input id="ct-ta" value={ta} maxLength={limits.label} className="input" onChange={(e) => setTa(e.target.value)} />
          </div>
        </div>

        <div className="flex flex-col gap-1.5">
          <label className={labelClass} htmlFor="ct-description">Note (optional)</label>
          <input id="ct-description" value={description} maxLength={limits.description} className="input" onChange={(e) => setDescription(e.target.value)} />
        </div>

        {!isNew && (
          <label className="flex items-center gap-2 text-[13px]">
            <input type="checkbox" checked={active} onChange={(e) => setActive(e.target.checked)} />
            On: matching uses this tag. Turned off, places and travellers keep it but it stops matching.
          </label>
        )}

        <div className="flex justify-end gap-3 mt-2 pt-4 border-t border-line">
          <button type="button" onClick={onClose} className="btn bg-accent text-accent-foreground px-4 py-2 hover:bg-accent/80">Cancel</button>
          <button type="submit" disabled={mutation.isPending} className="btn btn-primary px-4 py-2 flex items-center gap-2">
            {mutation.isPending && <Icons.Loader2 size={14} className="animate-spin" />}
            {isNew ? 'Add tag' : 'Save changes'}
          </button>
        </div>
      </form>
    </Modal>
  );
}

function MergeModal({ tag, data, onClose, onSaved }: { tag: CoreTag; data: Payload; onClose: () => void; onSaved: (p: Payload) => void }) {
  const [into, setInto] = useState('');
  const targets = data.tags.filter((t) => t.active && t.slug !== tag.slug);
  const target = targets.find((t) => t.slug === into);
  const mutation = useMutation({
    mutationFn: () => api.post<Payload>(`/admin/tags/${tag.slug}/merge`, { into }),
    onSuccess: onSaved,
  });

  return (
    <Modal title={`Merge ${tag.label}`} onClose={onClose}>
      <div className="flex flex-col p-5 gap-5">
        {mutation.isError && (
          <div className="bg-red-500/10 text-red-500 p-3 rounded text-sm font-semibold">
            Couldn&apos;t merge: {(mutation.error as Error)?.message || 'try again.'}
          </div>
        )}
        <div className="flex flex-col gap-1.5">
          <label className={labelClass} htmlFor="ct-into">Merge into</label>
          <select id="ct-into" value={into} onChange={(e) => setInto(e.target.value)} className="input">
            <option value="">Pick a tag…</option>
            {data.categories.map((c) => (
              <optgroup key={c.id} label={c.label}>
                {targets.filter((t) => t.category === c.id).map((t) => <option key={t.slug} value={t.slug}>{t.label}</option>)}
              </optgroup>
            ))}
          </select>
        </div>
        <p className="text-[13px] text-muted">
          {tag.usage !== null ? `${places(tag.usage)} carry ${tag.label}. ` : ''}
          {target
            ? `Their tags and travellers' interests will say ${target.label} instead, and ${tag.label} and its synonyms become synonyms of ${target.label}, so old words still match. This can't be undone.`
            : 'Pick the tag that should replace it.'}
        </p>
        <div className="flex justify-end gap-3 pt-4 border-t border-line">
          <button type="button" onClick={onClose} className="btn bg-accent text-accent-foreground px-4 py-2 hover:bg-accent/80">Cancel</button>
          <button type="button" disabled={!target || mutation.isPending} onClick={() => mutation.mutate()} className="btn btn-primary px-4 py-2 flex items-center gap-2 disabled:opacity-50">
            {mutation.isPending && <Icons.Loader2 size={14} className="animate-spin" />}
            Merge
          </button>
        </div>
      </div>
    </Modal>
  );
}
