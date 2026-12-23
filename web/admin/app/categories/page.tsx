'use client';

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import * as Icons from 'lucide-react';
import { useState } from 'react';
import {
  FieldError, fieldErrorId, requiredRule, useRequiredFields,
  VendorCategory, VENDOR_SEGMENTS, VendorSegment, SUPPORTED_ICON_NAMES, PIN_TONE_COLORS,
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

  const [editingCategory, setEditingCategory] = useState<VendorCategory | 'new' | null>(null);

  const deleteMutation = useMutation({
    mutationFn: (id: string) => api.del(`/admin/categories/${id}`),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['admin_categories'] });
    },
  });

  const grouped = (categories || []).reduce((acc, cat) => {
    if (!acc[cat.segment]) acc[cat.segment] = [];
    acc[cat.segment].push(cat);
    return acc;
  }, {} as Record<string, VendorCategory[]>);

  return (
    <Shell>
      {error && <InlineErrorBanner message="Failed to load categories." />}

      <div className="flex items-center justify-between mb-6">
        <h1 className="text-xl font-bold">Vendor Categories</h1>
        {canManage && (
          <button className="btn btn-primary text-sm px-4 py-2" onClick={() => setEditingCategory('new')}>
            + New Category
          </button>
        )}
      </div>

      {isLoading ? (
        <div className="flex justify-center p-10"><Icons.Loader2 className="animate-spin text-muted" size={24} /></div>
      ) : (
        <div className="flex flex-col gap-8">
          {VENDOR_SEGMENTS.map(segment => {
            const segCats = grouped[segment.id] || [];
            if (segCats.length === 0) return null;

            return (
              <div key={segment.id}>
                <h2 className="text-[13px] font-bold uppercase tracking-wide text-muted mb-4 pb-2 border-b border-line">
                  {segment.label}
                </h2>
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

                        {cat.bookingType && (
                          <div className="text-[11.5px] font-semibold text-muted bg-accent/30 rounded px-2 py-1 self-start">
                            {cat.bookingType} booking
                          </div>
                        )}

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
          onClose={() => setEditingCategory(null)}
          onSaved={() => {
            setEditingCategory(null);
            qc.invalidateQueries({ queryKey: ['admin_categories'] });
          }}
        />
      )}
    </Shell>
  );
}

function CategoryModal({ category, onClose, onSaved }: { category?: VendorCategory; onClose: () => void; onSaved: () => void }) {
  const isNew = !category;
  const [icon, setIcon] = useState(category?.icon || SUPPORTED_ICON_NAMES[0]);
  const [iconSearch, setIconSearch] = useState('');
  const [segment, setSegment] = useState<VendorSegment>(category?.segment || VENDOR_SEGMENTS[0].id);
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
              {VENDOR_SEGMENTS.map(s => (
                <option key={s.id} value={s.id}>{s.label}</option>
              ))}
            </select>
          </div>

          <div className="flex flex-col gap-1.5">
            <label className="text-[12px] font-bold text-muted uppercase tracking-wide">Icon</label>
            <div className="flex items-center gap-2 p-2 rounded border border-line bg-bg">
              <div
                className="w-9 h-9 rounded-full flex items-center justify-center shrink-0"
                style={{ backgroundColor: PIN_TONE_COLORS[segment] }}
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
