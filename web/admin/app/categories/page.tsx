'use client';

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import * as Icons from 'lucide-react';
import { useState } from 'react';
import {
  FieldError, fieldErrorId, requiredRule, useRequiredFields, loadCategoryTaxonomy,
  VendorCategory, VendorSegment, VendorSegmentInfo, CategoryMeta, ReviewDimension, PinTone,
  SUPPORTED_ICON_NAMES, PIN_TONE_HEX, segmentPinColor,
} from '@spotto/shared';
import Shell, { hasAdminPerm, useMe } from '../../components/shell';
import { InlineErrorBanner } from '../../components/route-status';
import { api } from '../../lib/api';

export default function CategoriesPage() {
  const qc = useQueryClient();
  const { data: me } = useMe();
  const canManage = hasAdminPerm(me, 'categories.manage');

  const { data: categories, error, isLoading } = useQuery<VendorCategory[]>({
    queryKey: ['admin_categories'],
    queryFn: () => api.get<VendorCategory[]>('/admin/categories'),
  });

  // Segments and the review-question catalogue (shared with the app and
  // vendor portal).
  const { data: meta } = useQuery<CategoryMeta>({
    queryKey: ['category_meta'],
    queryFn: () => api.get<CategoryMeta>('/categories/meta'),
  });
  const segments = meta?.segments ?? [];

  const [editingCategory, setEditingCategory] = useState<VendorCategory | 'new' | null>(null);
  const [editingSegment, setEditingSegment] = useState<VendorSegmentInfo | 'new' | null>(null);
  const refreshAll = () => {
    qc.invalidateQueries({ queryKey: ['admin_categories'] });
    qc.invalidateQueries({ queryKey: ['category_meta'] });
    void loadCategoryTaxonomy(api, true);
  };

  const deleteMutation = useMutation({
    mutationFn: (id: string) => api.del(`/admin/categories/${id}`),
    onSuccess: refreshAll,
  });

  const grouped = (categories || []).reduce((acc, cat) => {
    if (!acc[cat.segment]) acc[cat.segment] = [];
    acc[cat.segment].push(cat);
    return acc;
  }, {} as Record<string, VendorCategory[]>);
  // Categories whose segment the list doesn't hold still show, under "Other".
  const knownSegments = new Set(segments.map((sg) => sg.id));
  const groups: { segment: VendorSegmentInfo; cats: VendorCategory[] }[] = [
    ...segments.map((sg) => ({ segment: sg, cats: grouped[sg.id] || [] })),
    ...Object.keys(grouped).filter((id) => !knownSegments.has(id))
      .map((id) => ({ segment: { id, label: id || 'Other' } as VendorSegmentInfo, cats: grouped[id] })),
  ];

  return (
    <Shell>
      {error && <InlineErrorBanner message="Failed to load categories." />}

      <div className="flex items-center justify-between mb-6">
        <h1 className="text-xl font-bold">Vendor Categories</h1>
        {canManage && (
          <div className="flex gap-2">
            <button className="btn bg-accent text-accent-foreground text-sm px-4 py-2" onClick={() => setEditingSegment('new')}>
              + New Segment
            </button>
            <button className="btn btn-primary text-sm px-4 py-2" onClick={() => setEditingCategory('new')}>
              + New Category
            </button>
          </div>
        )}
      </div>

      {isLoading ? (
        <div className="flex justify-center p-10"><Icons.Loader2 className="animate-spin text-muted" size={24} /></div>
      ) : (
        <div className="flex flex-col gap-8">
          {groups.map(({ segment, cats: segCats }) => {
            const known = knownSegments.has(segment.id);
            if (segCats.length === 0 && !known) return null;

            return (
              <div key={segment.id}>
                <h2 className="flex items-center gap-2 text-[13px] font-bold uppercase tracking-wide text-muted mb-4 pb-2 border-b border-line">
                  <span className="w-2.5 h-2.5 rounded-full shrink-0" style={{ backgroundColor: segmentPinColor(segment.id) }} />
                  {segment.label}
                  {segment.active === false && <span className="normal-case font-semibold text-[11px] bg-accent/40 rounded px-1.5">Hidden</span>}
                  {segment.onboardable === false && <span className="normal-case font-semibold text-[11px] bg-accent/40 rounded px-1.5">Not offered at sign-up</span>}
                  {canManage && known && (
                    <button className="ml-auto normal-case text-muted hover:text-primary" title={`Edit segment ${segment.label}`} onClick={() => setEditingSegment(segment)}>
                      <Icons.Pencil size={12} />
                    </button>
                  )}
                </h2>
                {segCats.length === 0 && <div className="text-[12.5px] text-muted">No categories yet.</div>}
                <div className="grid grid-cols-1 sm:grid-cols-2 md:grid-cols-3 lg:grid-cols-4 gap-4">
                  {segCats.map(cat => {
                    const IconComp = (Icons as any)[cat.icon] || Icons.CircleDashed;
                    return (
                      <div key={cat.id} className="panel p-4 flex flex-col gap-3 group relative">
                        <div className="flex items-center gap-3">
                          <div className="w-10 h-10 rounded-full bg-accent/30 flex items-center justify-center shrink-0">
                            <IconComp size={18} className="text-primary" />
                          </div>
                          <div className="flex-1 min-w-0">
                            <div className="font-bold text-[15px] truncate">{cat.label}</div>
                            <div className="text-[12px] font-mono text-muted truncate">{cat.id}</div>
                          </div>
                        </div>

                        <div className="flex flex-wrap gap-1.5">
                          {cat.active === false && (
                            <div className="text-[11.5px] font-semibold text-red-500 bg-red-500/10 rounded px-2 py-1">Inactive</div>
                          )}
                          {cat.bookingType && (
                            <div className="text-[11.5px] font-semibold text-muted bg-accent/30 rounded px-2 py-1">
                              {cat.bookingType} booking
                            </div>
                          )}
                          <div className="text-[11.5px] font-semibold text-muted bg-accent/30 rounded px-2 py-1" title="Review questions">
                            {(cat.reviewDimensions ?? []).length} review questions
                          </div>
                        </div>

                        {canManage && (
                        <div className="absolute top-2 right-2 opacity-0 group-hover:opacity-100 transition-opacity flex gap-1">
                          <button
                            className="w-7 h-7 rounded bg-bg hover:bg-accent flex items-center justify-center text-muted hover:text-primary transition-colors border border-line"
                            title="Edit"
                            onClick={() => setEditingCategory(cat)}
                          >
                            <Icons.Pencil size={12} />
                          </button>
                          <button
                            className="w-7 h-7 rounded bg-bg hover:bg-red-500/10 flex items-center justify-center text-muted hover:text-red-500 transition-colors border border-line"
                            title="Delete"
                            onClick={() => {
                              if (window.confirm(`Delete category ${cat.label}? Vendors using this category might break.`)) {
                                deleteMutation.mutate(cat.id);
                              }
                            }}
                          >
                            <Icons.Trash2 size={12} />
                          </button>
                        </div>
                        )}
                      </div>
                    );
                  })}
                </div>
              </div>
            );
          })}
        </div>
      )}

      {editingCategory && (
        <CategoryModal
          category={editingCategory === 'new' ? undefined : editingCategory}
          segments={segments}
          reviewDimensions={meta?.reviewDimensions ?? []}
          vibeDimensions={meta?.vibeDimensions ?? ['productive', 'loud', 'crowded']}
          onClose={() => setEditingCategory(null)}
          onSaved={() => {
            setEditingCategory(null);
            refreshAll();
          }}
        />
      )}

      {editingSegment && (
        <SegmentModal
          segment={editingSegment === 'new' ? undefined : editingSegment}
          pinTones={meta?.pinTones ?? (Object.keys(PIN_TONE_HEX) as PinTone[])}
          onClose={() => setEditingSegment(null)}
          onSaved={() => {
            setEditingSegment(null);
            refreshAll();
          }}
        />
      )}
    </Shell>
  );
}

const DEFAULT_REVIEW_DIMENSIONS = ['atmosphere', 'service', 'value'];

function CategoryModal({ category, segments, reviewDimensions, vibeDimensions, onClose, onSaved }: {
  category?: VendorCategory;
  segments: VendorSegmentInfo[];
  reviewDimensions: ReviewDimension[];
  vibeDimensions: string[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const isNew = !category;
  const [icon, setIcon] = useState(category?.icon || SUPPORTED_ICON_NAMES[0]);
  const [iconSearch, setIconSearch] = useState('');
  const [segment, setSegment] = useState<VendorSegment>(
    category?.segment || segments.find((sg) => sg.active !== false && sg.onboardable !== false)?.id || 'food_and_drink');
  const [vibe, setVibe] = useState<string[]>(category?.relevantVibeDimensions ?? vibeDimensions);
  // Kept in the order ticked: the review form asks them in this order.
  const [review, setReview] = useState<string[]>(category?.reviewDimensions ?? DEFAULT_REVIEW_DIMENSIONS);
  const [active, setActive] = useState(category?.active !== false);
  const toggle = (list: string[], id: string) => (list.includes(id) ? list.filter((x) => x !== id) : [...list, id]);
  const dimension = (id: string) => reviewDimensions.find((d) => d.id === id);
  const { errors, check, clear, fieldProps } = useRequiredFields();
  const idRule = (v: string) => (!isNew ? null
    : !v.trim() ? 'Enter an ID (slug)'
    : /^[a-z0-9-]+$/.test(v.trim()) ? null : 'Use lowercase letters, numbers and hyphens only');

  const mutation = useMutation({
    mutationFn: (data: VendorCategory) => {
      if (isNew) {
        return api.post<VendorCategory>('/admin/categories', data);
      } else {
        return api.put<VendorCategory>(`/admin/categories/${data.id}`, data);
      }
    },
    onSuccess: () => onSaved(),
  });

  const filteredIcons = SUPPORTED_ICON_NAMES.filter(name =>
    name.toLowerCase().includes(iconSearch.trim().toLowerCase())
  );

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/60 backdrop-blur-sm p-4">
      <div className="bg-surface w-full max-w-lg rounded-xl shadow-2xl border border-line flex flex-col max-h-full">
        <div className="flex items-center justify-between p-5 border-b border-line shrink-0">
          <h2 className="text-lg font-bold">{isNew ? 'New Category' : 'Edit Category'}</h2>
          <button onClick={onClose} className="text-muted hover:text-ink">
            <Icons.X size={20} />
          </button>
        </div>
        
        <form 
          noValidate
          className="flex flex-col overflow-y-auto p-5 gap-5"
          onSubmit={(e) => {
            e.preventDefault();
            if (mutation.isPending) return;
            const fd = new FormData(e.currentTarget);
            const id = isNew ? String(fd.get('id') ?? '') : category!.id;
            const label = String(fd.get('label') ?? '');
            if (!check({ catId: idRule(id), catLabel: requiredRule(label, 'Enter a label') })) return;
            mutation.mutate({
              id: id.trim(),
              label: label.trim(),
              segment,
              icon,
              relevantVibeDimensions: vibeDimensions.filter((d) => vibe.includes(d)),
              reviewDimensions: review,
              sort: Number(fd.get('sort')) || 0,
              active,
              bookingType: (fd.get('bookingType') as any) || undefined,
              // The main type is always allowed; extra types come from the checkboxes.
              allowedBookingTypes: fd.get('bookingType')
                ? Array.from(new Set([fd.get('bookingType') as string, ...(fd.getAll('allowedBookingTypes') as string[])])) as any
                : [],
            });
          }}
        >
          {mutation.isError && (
            <div className="bg-red-500/10 text-red-500 p-3 rounded text-sm font-semibold">
              Couldn&apos;t save the category: {(mutation.error as Error)?.message || 'try again.'}
            </div>
          )}

          <div className="flex flex-col gap-1.5">
            <label className="text-[12px] font-bold text-muted uppercase tracking-wide">ID (slug)</label>
            <input 
              name="id" 
              {...fieldProps('catId')}
              onChange={(e) => { if (idRule(e.target.value) === null) clear('catId'); }}
              defaultValue={category?.id} 
              disabled={!isNew}
              className="input disabled:opacity-50" 
              placeholder="e.g. coffee-shop"
            />
            <FieldError id={fieldErrorId('catId')} message={errors.catId} />
            {isNew && <span className="text-[11px] text-muted">Cannot be changed later.</span>}
          </div>

          <div className="flex flex-col gap-1.5">
            <label className="text-[12px] font-bold text-muted uppercase tracking-wide">Label</label>
            <input name="label" defaultValue={category?.label} className="input" placeholder="e.g. Coffee Shop"
              {...fieldProps('catLabel')} onChange={(e) => { if (e.target.value.trim()) clear('catLabel'); }} />
            <FieldError id={fieldErrorId('catLabel')} message={errors.catLabel} />
          </div>

          <div className="flex flex-col gap-1.5">
            <label className="text-[12px] font-bold text-muted uppercase tracking-wide">Segment</label>
            <select name="segment" value={segment} onChange={e => setSegment(e.target.value as VendorSegment)} className="input">
              {segments.map(s => (
                <option key={s.id} value={s.id}>
                  {s.label}{s.active === false ? ' (hidden)' : s.onboardable === false ? ' (not offered at sign-up)' : ''}
                </option>
              ))}
              {!segments.some((s) => s.id === segment) && <option value={segment}>{segment}</option>}
            </select>
          </div>

          <div className="grid grid-cols-2 gap-4">
            <div className="flex flex-col gap-1.5">
              <label className="text-[12px] font-bold text-muted uppercase tracking-wide">Sort</label>
              <input name="sort" type="number" min={-9999} max={9999} defaultValue={category?.sort ?? 0} className="input" />
              <span className="text-[11px] text-muted">Lower shows first in its segment.</span>
            </div>
            <label className="flex items-center gap-2 text-[13px] font-semibold mt-6">
              <input type="checkbox" checked={active} onChange={(e) => setActive(e.target.checked)} />
              Active
            </label>
          </div>
          {!active && (
            <span className="text-[11px] text-muted -mt-3">
              Hidden from app filters and business sign-up. Businesses already in it keep it.
            </span>
          )}

          <div className="flex flex-col gap-1.5">
            <label className="text-[12px] font-bold text-muted uppercase tracking-wide">Vibe questions</label>
            <div className="flex flex-wrap gap-3">
              {vibeDimensions.map((d) => (
                <label key={d} className="flex items-center gap-1.5 text-[13px] font-semibold capitalize">
                  <input type="checkbox" checked={vibe.includes(d)} onChange={() => setVibe(toggle(vibe, d))} />
                  {d}
                </label>
              ))}
            </div>
            <span className="text-[11px] text-muted">Which vibe readings make sense here (none ticked asks all three).</span>
          </div>

          <div className="flex flex-col gap-1.5">
            <label className="text-[12px] font-bold text-muted uppercase tracking-wide">Review questions</label>
            <div className="flex flex-wrap gap-3">
              {reviewDimensions.filter((d) => d.active || review.includes(d.id)).map((d) => (
                <label key={d.id} className="flex items-center gap-1.5 text-[13px] font-semibold">
                  <input type="checkbox" checked={review.includes(d.id)} onChange={() => setReview(toggle(review, d.id))} />
                  {d.label}
                </label>
              ))}
            </div>
            <div className="rounded border border-line bg-bg p-3 flex flex-col gap-2" aria-label="Review form preview">
              <div className="text-[11px] font-bold uppercase tracking-wide text-muted">Review form preview</div>
              <div className="flex items-center justify-between text-[13px] font-semibold">
                <span>Overall</span><span className="text-amber-500 tracking-widest">★★★★★</span>
              </div>
              {review.map((id) => {
                const d = dimension(id);
                const IconComp = (d && (Icons as any)[d.icon]) || Icons.Star;
                return (
                  <div key={id} className="flex items-center justify-between text-[13px]">
                    <span className="flex items-center gap-1.5"><IconComp size={13} className="text-muted" />{d?.label ?? id}</span>
                    <span className="text-muted tracking-widest">☆☆☆☆☆</span>
                  </div>
                );
              })}
              {review.length === 0 && <div className="text-[12px] text-muted">Only the overall rating is asked.</div>}
            </div>
          </div>

          <div className="flex flex-col gap-1.5">
            <label className="text-[12px] font-bold text-muted uppercase tracking-wide">Icon</label>
            <div className="flex items-center gap-2 p-2 rounded border border-line bg-bg">
              <div
                className="w-9 h-9 rounded-full flex items-center justify-center shrink-0"
                style={{ backgroundColor: segmentPinColor(segment) }}
              >
                {(() => {
                  const IconComp = (Icons as any)[icon] || Icons.CircleDashed;
                  return <IconComp size={18} className="text-white" />;
                })()}
              </div>
              <span className="text-[13px] font-semibold">{icon}</span>
              <span className="text-[11px] text-muted ml-auto">Pin preview</span>
            </div>
            <input
              value={iconSearch}
              onChange={e => setIconSearch(e.target.value)}
              className="input"
              placeholder="Search icons…"
            />
            <div className="grid grid-cols-6 gap-1.5 max-h-40 overflow-y-auto p-1 border border-line rounded">
              {filteredIcons.map(name => {
                const IconComp = (Icons as any)[name] || Icons.CircleDashed;
                const selected = name === icon;
                return (
                  <button
                    key={name}
                    type="button"
                    title={name}
                    onClick={() => setIcon(name)}
                    className={`w-9 h-9 rounded flex items-center justify-center border transition-colors ${
                      selected
                        ? 'border-primary bg-primary/10 text-primary'
                        : 'border-transparent text-muted hover:bg-accent hover:text-primary'
                    }`}
                  >
                    <IconComp size={16} />
                  </button>
                );
              })}
              {filteredIcons.length === 0 && (
                <div className="col-span-6 text-[12px] text-muted p-2">No matching icons.</div>
              )}
            </div>
            <span className="text-[11px] text-muted">
              Only icons the mobile app already knows how to render are selectable, so new categories always show up correctly.
            </span>
          </div>

          <div className="flex flex-col gap-1.5">
            <label className="text-[12px] font-bold text-muted uppercase tracking-wide">Booking Type (Optional)</label>
            <select name="bookingType" defaultValue={category?.bookingType || ''} className="input">
              <option value="">None (Not Bookable)</option>
              <option value="table">Table (Restaurants, Cafes)</option>
              <option value="stay">Stay (Hotels, Hostels)</option>
              <option value="session">Session (Classes, Treatments)</option>
              <option value="experience">Experience (Tours, Lessons, Trips)</option>
              <option value="event">Event (Ticketed nights)</option>
              <option value="rental">Rental (Bikes, Surfboards)</option>
            </select>
          </div>

          <div className="flex flex-col gap-1.5">
            <label className="text-[12px] font-bold text-muted uppercase tracking-wide">Also allow</label>
            <div className="flex flex-wrap gap-3">
              {['table', 'session', 'experience', 'event', 'stay', 'rental'].map((t) => (
                <label key={t} className="flex items-center gap-1.5 text-[13px] font-semibold capitalize">
                  <input type="checkbox" name="allowedBookingTypes" value={t} defaultChecked={category?.allowedBookingTypes?.includes(t as any)} />
                  {t}
                </label>
              ))}
            </div>
            <span className="text-[11px] text-muted">e.g. let bars also sell tickets to event nights. Ignored when the category isn't bookable.</span>
          </div>

          <div className="flex justify-end gap-3 mt-4 pt-4 border-t border-line">
            <button type="button" onClick={onClose} className="btn bg-accent text-accent-foreground px-4 py-2 hover:bg-accent/80">Cancel</button>
            <button type="submit" disabled={mutation.isPending} className="btn btn-primary px-4 py-2 flex items-center gap-2">
              {mutation.isPending && <Icons.Loader2 size={14} className="animate-spin" />}
              {isNew ? 'Create' : 'Save Changes'}
            </button>
          </div>
        </form>
      </div>
    </div>
  );
}

function SegmentModal({ segment, pinTones, onClose, onSaved }: {
  segment?: VendorSegmentInfo;
  pinTones: PinTone[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const isNew = !segment;
  const [tone, setTone] = useState<PinTone>(segment?.pinTone ?? 'teal');
  const { errors, check, clear, fieldProps } = useRequiredFields();
  const idRule = (v: string) => (!isNew ? null
    : /^[a-z][a-z0-9_]{1,39}$/.test(v.trim()) ? null : 'Use 2-40 lowercase letters, numbers or underscores, starting with a letter');

  const mutation = useMutation({
    mutationFn: (data: VendorSegmentInfo) => (isNew
      ? api.post<VendorSegmentInfo>('/admin/category-segments', data)
      : api.put<VendorSegmentInfo>(`/admin/category-segments/${data.id}`, data)),
    onSuccess: () => onSaved(),
  });

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/60 backdrop-blur-sm p-4">
      <div className="bg-surface w-full max-w-md rounded-xl shadow-2xl border border-line flex flex-col max-h-full">
        <div className="flex items-center justify-between p-5 border-b border-line shrink-0">
          <h2 className="text-lg font-bold">{isNew ? 'New Segment' : 'Edit Segment'}</h2>
          <button onClick={onClose} className="text-muted hover:text-ink"><Icons.X size={20} /></button>
        </div>
        <form
          noValidate
          className="flex flex-col overflow-y-auto p-5 gap-5"
          onSubmit={(e) => {
            e.preventDefault();
            if (mutation.isPending) return;
            const fd = new FormData(e.currentTarget);
            const id = isNew ? String(fd.get('id') ?? '') : segment!.id;
            const label = String(fd.get('label') ?? '');
            if (!check({ segId: idRule(id), segLabel: requiredRule(label, 'Enter a label') })) return;
            mutation.mutate({
              id: id.trim(),
              label: label.trim(),
              pinTone: tone,
              sort: Number(fd.get('sort')) || 0,
              onboardable: fd.get('onboardable') === 'on',
              active: fd.get('active') === 'on',
            });
          }}
        >
          {mutation.isError && (
            <div className="bg-red-500/10 text-red-500 p-3 rounded text-sm font-semibold">
              Couldn&apos;t save the segment: {(mutation.error as Error)?.message || 'try again.'}
            </div>
          )}
          <div className="flex flex-col gap-1.5">
            <label className="text-[12px] font-bold text-muted uppercase tracking-wide">ID</label>
            <input name="id" defaultValue={segment?.id} disabled={!isNew} className="input disabled:opacity-50" placeholder="e.g. markets"
              {...fieldProps('segId')} onChange={(e) => { if (idRule(e.target.value) === null) clear('segId'); }} />
            <FieldError id={fieldErrorId('segId')} message={errors.segId} />
            {isNew && <span className="text-[11px] text-muted">Cannot be changed later.</span>}
          </div>
          <div className="flex flex-col gap-1.5">
            <label className="text-[12px] font-bold text-muted uppercase tracking-wide">Label</label>
            <input name="label" defaultValue={segment?.label} className="input" placeholder="e.g. Markets"
              {...fieldProps('segLabel')} onChange={(e) => { if (e.target.value.trim()) clear('segLabel'); }} />
            <FieldError id={fieldErrorId('segLabel')} message={errors.segLabel} />
          </div>
          <div className="flex flex-col gap-1.5">
            <label className="text-[12px] font-bold text-muted uppercase tracking-wide">Pin colour</label>
            <div className="flex flex-wrap gap-2">
              {pinTones.map((t) => (
                <button key={t} type="button" title={t} aria-label={t} aria-pressed={tone === t} onClick={() => setTone(t)}
                  className={`w-8 h-8 rounded-full border-2 ${tone === t ? 'border-ink' : 'border-transparent'}`}
                  style={{ backgroundColor: PIN_TONE_HEX[t] }} />
              ))}
            </div>
          </div>
          <div className="flex flex-col gap-1.5">
            <label className="text-[12px] font-bold text-muted uppercase tracking-wide">Sort</label>
            <input name="sort" type="number" min={-9999} max={9999} defaultValue={segment?.sort ?? 0} className="input" />
          </div>
          <label className="flex items-center gap-2 text-[13px] font-semibold">
            <input type="checkbox" name="onboardable" defaultChecked={segment?.onboardable !== false} />
            Offered at business sign-up
          </label>
          <label className="flex items-center gap-2 text-[13px] font-semibold">
            <input type="checkbox" name="active" defaultChecked={segment?.active !== false} />
            Active (unticked hides it and its categories from app filters and sign-up)
          </label>
          <div className="flex justify-end gap-3 mt-4 pt-4 border-t border-line">
            <button type="button" onClick={onClose} className="btn bg-accent text-accent-foreground px-4 py-2 hover:bg-accent/80">Cancel</button>
            <button type="submit" disabled={mutation.isPending} className="btn btn-primary px-4 py-2 flex items-center gap-2">
              {mutation.isPending && <Icons.Loader2 size={14} className="animate-spin" />}
              {isNew ? 'Create' : 'Save Changes'}
            </button>
          </div>
        </form>
      </div>
    </div>
  );
}
