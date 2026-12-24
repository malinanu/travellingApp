'use client';

// Interests and vibe tags: two lists of the shared Spotto taxonomy that
// admins edit here instead of in the app. Interests are the "What are you
// into?" chips of the new sign-up (U7); vibe tags are the words vendors
// pick for each mode. Built-in items come from taxonomy.json; edits are
// layered on top by the API and served at GET /api/v1/taxonomy, which the
// app caches (bundled copy as fallback). IDs are stored on users and vendor
// modes, so they never change and items are hidden rather than deleted.

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import * as Icons from 'lucide-react';
import { useMemo, useState } from 'react';
import { FieldError, fieldErrorId, requiredRule, useRequiredFields } from '@spotto/shared';
import Shell, { hasAdminPerm, useMe } from '../../components/shell';
import { InlineErrorBanner } from '../../components/route-status';
import { api } from '../../lib/api';

type ListName = 'interest-chips' | 'vibe-tags';
type ListItem = {
  list: string;
  id: string;
  label: string;
  vendorLabel?: string;
  tags?: string[];
  sortOrder: number;
  hidden: boolean;
  builtIn: boolean;
  edited: boolean;
};
type TagOption = { id: string; label: string; kind: string };
type Payload = {
  vibeTags: ListItem[];
  interestChips: ListItem[];
  tagOptions: TagOption[];
  limits: { label: number; vendorLabel: number };
};

const QUERY_KEY = ['admin_taxonomy_lists'];

const KIND_LABELS: Record<string, string> = {
  occasion: 'Occasions', company: 'Company', vibe: 'Vibe', fact: 'Features',
  cuisine: 'Cuisines', dietary: 'Dietary', value: 'Values',
};

const prefixOf = (list: ListName) => (list === 'vibe-tags' ? 'vibe_' : 'int_');

function idFromLabel(list: ListName, label: string) {
  const s = label.toLowerCase().replace(/[^a-z0-9]+/g, '_').replace(/^_+|_+$/g, '');
  return s ? (prefixOf(list) + s).slice(0, 48).replace(/_+$/, '') : '';
}

export default function TaxonomyListsPage() {
  const qc = useQueryClient();
  const { data: me } = useMe();
  const canManage = hasAdminPerm(me, 'signup_options.manage');

  const { data, error, isLoading } = useQuery<Payload>({
    queryKey: QUERY_KEY,
    queryFn: () => api.get<Payload>('/admin/taxonomy-lists'),
  });

  const [list, setList] = useState<ListName>('interest-chips');
  const [editing, setEditing] = useState<ListItem | 'new' | null>(null);
  const [actionError, setActionError] = useState<string | null>(null);

  const items = useMemo(() => (list === 'vibe-tags' ? data?.vibeTags : data?.interestChips) ?? [], [data, list]);
  const tagLabel = useMemo(() => new Map((data?.tagOptions ?? []).map((t) => [t.id, t.label])), [data]);

  const onSaved = (p: Payload) => { setActionError(null); qc.setQueryData(QUERY_KEY, p); };
  const onError = (e: unknown) => {
    setActionError((e as Error)?.message || 'Something went wrong. Try again.');
    qc.invalidateQueries({ queryKey: QUERY_KEY });
  };

  const reorder = useMutation({
    mutationFn: (ids: string[]) => api.put<Payload>(`/admin/taxonomy-lists/${list}/order`, { ids }),
    onSuccess: onSaved,
    onError,
  });
  const setHidden = useMutation({
    mutationFn: ({ it, hidden }: { it: ListItem; hidden: boolean }) =>
      api.post<Payload>(`/admin/taxonomy-lists/${list}/${it.id}/${hidden ? 'hide' : 'show'}`),
    onSuccess: onSaved,
    onError,
  });

  // Reorder sends every item (hidden ones keep their place) so the server
  // can refuse a stale list.
  const move = (i: number, delta: -1 | 1) => {
    const order = items.map((x) => x.id);
    const j = i + delta;
    if (j < 0 || j >= order.length) return;
    [order[i], order[j]] = [order[j], order[i]];
    reorder.mutate(order);
  };
  const busy = reorder.isPending || setHidden.isPending;
  const visibleCount = (xs?: ListItem[]) => xs?.filter((x) => !x.hidden).length ?? 0;

  return (
    <Shell>
      {error && <InlineErrorBanner message="Couldn't load the interests and vibe tags." />}

      <div className="flex flex-wrap items-start justify-between gap-4 mb-2">
        <div>
          <h1 className="text-xl font-bold">Interests &amp; vibe tags</h1>
          <p className="text-[13px] text-muted mt-1 max-w-2xl">
            Changes reach the app and the vendor portal with no app update (the app re-checks within a few hours).
            Hidden items disappear for new picks; travellers and vendors who already chose them keep them, and matching still uses them.
          </p>
        </div>
        {canManage && (
          <button className="btn btn-primary text-sm px-4 py-2" onClick={() => setEditing('new')}>
            + New {list === 'vibe-tags' ? 'vibe tag' : 'interest'}
          </button>
        )}
      </div>

      <div className="flex gap-2 my-5" role="tablist">
        {([['interest-chips', 'Interests', data?.interestChips], ['vibe-tags', 'Vibe tags', data?.vibeTags]] as const).map(([k, label, xs]) => (
          <button
            key={k}
            role="tab"
            aria-selected={list === k}
            onClick={() => { setList(k); setActionError(null); }}
            className={`px-4 py-2 rounded-full text-[13px] font-bold border transition-colors ${
              list === k ? 'bg-primary text-white border-primary' : 'border-line text-muted hover:text-ink'
            }`}
          >
            {label} <span className="opacity-70">({visibleCount(xs)})</span>
          </button>
        ))}
      </div>

      <p className="text-[12.5px] text-muted mb-4">
        {list === 'interest-chips'
          ? 'Sign-up step "What are you into?". Each interest sets the tags it lists, which matching uses to score places.'
          : 'The words vendors pick for each mode (up to 3), also used by matching and the photo step of sign-up.'}
      </p>

      {actionError && <InlineErrorBanner message={actionError} />}

      {isLoading ? (
        <div className="flex justify-center p-10"><Icons.Loader2 className="animate-spin text-muted" size={24} /></div>
      ) : (
        <div className="panel divide-y divide-line">
          {items.map((it, i) => (
            <div key={it.id} className={`flex items-center gap-3 p-3 ${it.hidden ? 'opacity-60' : ''}`}>
              <div className="flex-1 min-w-0">
                <div className="font-bold text-[14px] truncate">
                  {it.label}
                  {it.hidden && <span className="ml-2 text-[11px] font-semibold text-muted">Hidden</span>}
                  {!it.builtIn && <span className="ml-2 text-[11px] font-semibold text-primary">Added</span>}
                </div>
                <div className="text-[12px] text-muted truncate">
                  <span className="font-mono">{it.id}</span>
                  {it.vendorLabel && <> · vendors see “{it.vendorLabel}”</>}
                  {it.tags && it.tags.length > 0 && <> · {it.tags.map((t) => tagLabel.get(t) ?? t).join(', ')}</>}
                </div>
              </div>
              {canManage && (
                <div className="flex gap-1 shrink-0">
                  <IconButton title="Move up" disabled={busy || i === 0} onClick={() => move(i, -1)}><Icons.ArrowUp size={13} /></IconButton>
                  <IconButton title="Move down" disabled={busy || i === items.length - 1} onClick={() => move(i, 1)}><Icons.ArrowDown size={13} /></IconButton>
                  <IconButton title="Edit" onClick={() => setEditing(it)}><Icons.Pencil size={13} /></IconButton>
                  <IconButton
                    title={it.hidden ? 'Show' : 'Hide'}
                    disabled={busy}
                    onClick={() => {
                      if (it.hidden || window.confirm(`Hide "${it.label}"? It won't be offered for new picks. Anyone who already picked it keeps it, and you can show it again any time.`)) {
                        setHidden.mutate({ it, hidden: !it.hidden });
                      }
                    }}
                  >
                    {it.hidden ? <Icons.Eye size={13} /> : <Icons.EyeOff size={13} />}
                  </IconButton>
                </div>
              )}
            </div>
          ))}
          {items.length === 0 && <div className="p-6 text-[13px] text-muted">Nothing here yet.</div>}
        </div>
      )}

      {editing && data && (
        <ItemModal
          list={list}
          item={editing === 'new' ? undefined : editing}
          tagOptions={data.tagOptions}
          limits={data.limits}
          onClose={() => setEditing(null)}
          onSaved={(p) => { setEditing(null); onSaved(p); }}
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

function ItemModal({
  list, item, tagOptions, limits, onClose, onSaved,
}: {
  list: ListName;
  item?: ListItem;
  tagOptions: TagOption[];
  limits: Payload['limits'];
  onClose: () => void;
  onSaved: (p: Payload) => void;
}) {
  const isNew = !item;
  const isVibe = list === 'vibe-tags';
  const noun = isVibe ? 'vibe tag' : 'interest';
  const [label, setLabel] = useState(item?.label ?? '');
  const [id, setId] = useState(item?.id ?? '');
  const [idTouched, setIdTouched] = useState(false);
  const [vendorLabel, setVendorLabel] = useState(item?.vendorLabel ?? '');
  const [tags, setTags] = useState<string[]>(item?.tags ?? []);
  const [tagSearch, setTagSearch] = useState('');
  const { errors, check, clear, fieldProps } = useRequiredFields();

  const effectiveId = isNew ? (idTouched ? id : idFromLabel(list, label)) : item!.id;
  const idRule = (v: string) => (!isNew ? null
    : !v ? 'Enter an ID'
    : new RegExp(`^${prefixOf(list)}[a-z0-9]+(_[a-z0-9]+)*$`).test(v) && v.length <= 48 ? null
    : `Start with ${prefixOf(list)} and use lowercase letters, numbers and single underscores`);

  const groups = useMemo(() => {
    const q = tagSearch.trim().toLowerCase();
    const out = new Map<string, TagOption[]>();
    for (const t of tagOptions) {
      if (q && !t.label.toLowerCase().includes(q) && !t.id.includes(q)) continue;
      out.set(t.kind, [...(out.get(t.kind) ?? []), t]);
    }
    return [...out.entries()];
  }, [tagOptions, tagSearch]);
  const optionLabel = useMemo(() => new Map(tagOptions.map((t) => [t.id, t.label])), [tagOptions]);

  const mutation = useMutation({
    mutationFn: () => {
      const body = { id: effectiveId, label: label.trim(), vendorLabel: vendorLabel.trim(), tags };
      return isNew
        ? api.post<Payload>(`/admin/taxonomy-lists/${list}`, body)
        : api.put<Payload>(`/admin/taxonomy-lists/${list}/${item!.id}`, body);
    },
    onSuccess: onSaved,
  });

  const toggleTag = (t: string) => {
    setTags((xs) => (xs.includes(t) ? xs.filter((x) => x !== t) : [...xs, t]));
    clear('tlTags');
  };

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
            if (!check({
              tlLabel: requiredRule(label, 'Enter a label'),
              tlId: idRule(effectiveId),
              tlTags: !isVibe && tags.length === 0 ? 'Pick at least one tag, or this interest can’t match any place' : null,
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
            <label className="text-[12px] font-bold text-muted uppercase tracking-wide" htmlFor="tl-label">Label</label>
            <input id="tl-label" value={label} maxLength={limits.label} className="input" placeholder={isVibe ? 'e.g. Laid back' : 'e.g. Beach clubs'}
              {...fieldProps('tlLabel')}
              onChange={(e) => { setLabel(e.target.value); if (e.target.value.trim()) clear('tlLabel'); }} />
            <FieldError id={fieldErrorId('tlLabel')} message={errors.tlLabel} />
          </div>

          <div className="flex flex-col gap-1.5">
            <label className="text-[12px] font-bold text-muted uppercase tracking-wide" htmlFor="tl-id">ID</label>
            <input id="tl-id" value={effectiveId} disabled={!isNew} className="input font-mono disabled:opacity-50"
              {...fieldProps('tlId')}
              onChange={(e) => { const v = e.target.value.trim().toLowerCase(); setIdTouched(true); setId(v); if (idRule(v) === null) clear('tlId'); }} />
            <FieldError id={fieldErrorId('tlId')} message={errors.tlId} />
            <span className="text-[11px] text-muted">
              {isNew ? 'Saved on accounts and vendor modes, so it can’t be changed later. Made from the label unless you edit it.' : 'Saved on accounts and vendor modes, so it can’t be changed.'}
            </span>
          </div>

          {isVibe ? (
            <div className="flex flex-col gap-1.5">
              <label className="text-[12px] font-bold text-muted uppercase tracking-wide" htmlFor="tl-vendor">Vendor wording (optional)</label>
              <input id="tl-vendor" value={vendorLabel} maxLength={limits.vendorLabel} className="input" placeholder="Left empty, vendors see the label"
                onChange={(e) => setVendorLabel(e.target.value)} />
            </div>
          ) : (
            <div className="flex flex-col gap-1.5">
              <label className="text-[12px] font-bold text-muted uppercase tracking-wide">Tags it sets</label>
              <div className="flex flex-wrap gap-1.5 min-h-[28px]">
                {tags.map((t) => (
                  <button key={t} type="button" onClick={() => toggleTag(t)}
                    className="inline-flex items-center gap-1 rounded-full border border-primary/40 bg-primary/10 text-primary px-2.5 py-1 text-[12px] font-semibold">
                    {optionLabel.get(t) ?? t} <Icons.X size={11} />
                  </button>
                ))}
                {tags.length === 0 && <span className="text-[12px] text-muted">None yet.</span>}
              </div>
              <FieldError id={fieldErrorId('tlTags')} message={errors.tlTags} />
              <input value={tagSearch} onChange={(e) => setTagSearch(e.target.value)} className="input" placeholder="Search tags…" />
              <div className="max-h-48 overflow-y-auto border border-line rounded p-2 flex flex-col gap-2">
                {groups.map(([kind, opts]) => (
                  <div key={kind}>
                    <div className="text-[11px] font-bold text-muted uppercase tracking-wide mb-1">{KIND_LABELS[kind] ?? kind}</div>
                    <div className="flex flex-wrap gap-1.5">
                      {opts.map((t) => (
                        <button key={t.id} type="button" onClick={() => toggleTag(t.id)}
                          className={`rounded-full border px-2.5 py-1 text-[12px] font-semibold ${
                            tags.includes(t.id) ? 'border-primary bg-primary/10 text-primary' : 'border-line text-muted hover:text-ink'
                          }`}>
                          {t.label}
                        </button>
                      ))}
                    </div>
                  </div>
                ))}
              </div>
              <span className="text-[11px] text-muted">Places with these tags score higher for travellers who pick this interest.</span>
            </div>
          )}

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
