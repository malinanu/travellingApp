'use client';

// Vendor detail → Modes: the vendor's modes (spec section 6) read-only,
// with an Edit option for staff who hold vendors.edit. Saving replaces the
// whole set (PUT /admin/vendors/{id}/modes), which the server checks with
// the same rules as the vendor portal and records in the audit log.

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Edit3, Moon, Plus, Save, Trash2 } from 'lucide-react';
import { useState } from 'react';

import {
  ApiError,
  MODE_DAYS,
  MODE_LIMITS,
  budgetTierForSpend,
  crossesMidnight,
  emptyModeInput,
  formatModeHeader,
  modeToInput,
  occasionsForWindow,
  taxonomy,
  taxonomyLabel,
  tickableFacts,
  timeAgo,
  type ModeDay,
  type VendorModeInput,
  type VendorModesPayload,
  type VendorPlaceFacts,
} from '@spotto/shared';
import { api } from '../lib/api';

type DraftMode = VendorModeInput & { id?: string };

const label = (id: string) => taxonomyLabel(id) ?? id;
const companyLabel = (id: string) => taxonomy.company.find((c) => c.id === id)?.vendor_label ?? label(id);
const tierLabel = (tier: number) => taxonomy.budget_tiers.find((t) => t.tier === tier)?.label ?? '—';

function toggle(list: string[], id: string, max = Infinity): string[] {
  if (list.includes(id)) return list.filter((x) => x !== id);
  return list.length >= max ? list : [...list, id];
}

function Pill({ on, onClick, children, disabled }: { on: boolean; onClick: () => void; children: React.ReactNode; disabled?: boolean }) {
  return (
    <button
      type="button"
      onClick={onClick}
      disabled={disabled && !on}
      className="rounded-full px-2.5 py-1 text-[12px] font-bold disabled:opacity-40"
      style={{
        background: on ? 'var(--accent)' : 'var(--bg)',
        color: on ? '#fff' : 'var(--ink)',
        border: '1px solid var(--line)',
      }}
    >
      {children}
    </button>
  );
}

function Row({ k, children }: { k: string; children: React.ReactNode }) {
  return (
    <div className="flex gap-3 text-[12.5px]">
      <span className="w-28 shrink-0 font-bold text-muted">{k}</span>
      <span className="min-w-0 flex-1 font-semibold">{children}</span>
    </div>
  );
}

export function VendorModesPanel({ vendorId, canEdit }: { vendorId: string; canEdit: boolean }) {
  const qc = useQueryClient();
  const { data, isLoading, isError } = useQuery({
    queryKey: ['admin-vendor-modes', vendorId],
    queryFn: () => api.get<VendorModesPayload>(`/admin/vendors/${vendorId}/modes`),
  });
  const [editing, setEditing] = useState<{ modes: DraftMode[]; placeFacts: VendorPlaceFacts } | null>(null);
  const [err, setErr] = useState('');

  const save = useMutation({
    mutationFn: (body: { modes: DraftMode[]; placeFacts: VendorPlaceFacts }) =>
      api.put<VendorModesPayload>(`/admin/vendors/${vendorId}/modes`, body),
    onSuccess: (p) => {
      qc.setQueryData(['admin-vendor-modes', vendorId], p);
      qc.invalidateQueries({ queryKey: ['admin-vendor-audit', vendorId] });
      setEditing(null);
      setErr('');
    },
    onError: (e) => setErr(e instanceof ApiError || e instanceof Error ? e.message : 'Save failed.'),
  });

  if (isError) return <p className="px-4 py-8 text-center text-[13px] font-semibold text-rose-600">Couldn&apos;t load modes.</p>;
  if (isLoading || !data) return <p className="px-4 py-8 text-center text-[13px] font-semibold text-muted">Loading modes…</p>;

  if (editing) {
    const set = (i: number, patch: Partial<DraftMode>) =>
      setEditing({ ...editing, modes: editing.modes.map((m, j) => (j === i ? { ...m, ...patch } : m)) });
    const pf = editing.placeFacts;
    const setPf = (patch: Partial<VendorPlaceFacts>) => setEditing({ ...editing, placeFacts: { ...pf, ...patch } });
    return (
      <div className="space-y-4">
        {err && <p className="rounded-xl bg-rose-50 px-3 py-2 text-[12.5px] font-bold text-rose-700">{err}</p>}
        {editing.modes.map((m, i) => (
          <ModeEditor key={m.id ?? `new-${i}`} mode={m} onChange={(p) => set(i, p)}
            onRemove={() => setEditing({ ...editing, modes: editing.modes.filter((_, j) => j !== i) })} />
        ))}
        {editing.modes.length < MODE_LIMITS.modes && (
          <button
            onClick={() => setEditing({ ...editing, modes: [...editing.modes, emptyModeInput('New mode')] })}
            className="inline-flex items-center gap-1.5 rounded-xl px-3 py-1.5 text-[12.5px] font-bold"
            style={{ border: '1px solid var(--line)' }}
          >
            <Plus size={13} /> Add mode
          </button>
        )}
        <div className="space-y-2 rounded-xl p-3" style={{ border: '1px solid var(--line)' }}>
          <p className="text-[12.5px] font-black">Place facts (all modes)</p>
          <div className="flex flex-wrap gap-1.5">
            {tickableFacts('place').map((f) => (
              <Pill key={f.id} on={pf.facts.includes(f.id)} onClick={() => setPf({ facts: toggle(pf.facts, f.id) })}>{f.label}</Pill>
            ))}
          </div>
          <p className="text-[12px] font-bold text-muted">Cuisines (up to {MODE_LIMITS.cuisines})</p>
          <div className="flex flex-wrap gap-1.5">
            {taxonomy.cuisines.map((c) => (
              <Pill key={c.id} on={pf.cuisines.includes(c.id)} disabled={pf.cuisines.length >= MODE_LIMITS.cuisines}
                onClick={() => setPf({ cuisines: toggle(pf.cuisines, c.id, MODE_LIMITS.cuisines) })}>{c.label}</Pill>
            ))}
          </div>
          <p className="text-[12px] font-bold text-muted">Dietary</p>
          <div className="flex flex-wrap gap-1.5">
            {taxonomy.dietary.map((d) => (
              <Pill key={d.id} on={pf.dietaryOptions.includes(d.id)} onClick={() => setPf({ dietaryOptions: toggle(pf.dietaryOptions, d.id) })}>{d.vendor_label ?? d.label}</Pill>
            ))}
          </div>
          <p className="text-[12px] font-bold text-muted">Values</p>
          <div className="flex flex-wrap gap-1.5">
            {taxonomy.values.map((v) => (
              <Pill key={v.id} on={pf.values.includes(v.id)} onClick={() => setPf({ values: toggle(pf.values, v.id) })}>{v.label}</Pill>
            ))}
          </div>
        </div>
        <div className="flex justify-end gap-2">
          <button onClick={() => { setEditing(null); setErr(''); }} className="rounded-xl px-3 py-1.5 text-[12.5px] font-bold" style={{ border: '1px solid var(--line)' }}>Cancel</button>
          <button
            onClick={() => save.mutate(editing)}
            disabled={save.isPending}
            className="inline-flex items-center gap-1.5 rounded-xl px-3 py-1.5 text-[12.5px] font-bold text-white disabled:opacity-60"
            style={{ background: 'var(--accent)' }}
          >
            <Save size={13} /> {save.isPending ? 'Saving…' : 'Save modes'}
          </button>
        </div>
      </div>
    );
  }

  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <p className="text-[12.5px] font-semibold text-muted">
          {data.submittedAt
            ? `Submitted for review ${timeAgo(data.submittedAt)}${data.changedSinceSubmit ? ' · changed since' : ''}`
            : data.modes.length ? 'Not submitted for review yet' : 'No modes yet. Matching falls back to the place as a whole.'}
        </p>
        {canEdit && (
          <button
            onClick={() => setEditing({ modes: data.modes.map((m) => ({ ...modeToInput(m), id: m.id })), placeFacts: data.placeFacts })}
            className="inline-flex items-center gap-1.5 rounded-xl px-3 py-1.5 text-[12.5px] font-bold"
            style={{ border: '1px solid var(--line)' }}
          >
            <Edit3 size={13} /> Edit
          </button>
        )}
      </div>
      {data.modes.map((m) => (
        <div key={m.id} className="space-y-1.5 rounded-xl px-3.5 py-3" style={{ background: 'var(--bg)', border: '1px solid var(--line)' }}>
          <div className="flex items-center justify-between gap-2">
            <p className="text-[13.5px] font-black">{formatModeHeader(m)}</p>
            <span className="text-[11px] font-bold" style={{ color: m.complete ? '#15803d' : '#a97b00' }}>
              {m.activeNow ? 'On now · ' : ''}{m.complete ? 'Complete' : `Missing ${m.missing.join(', ')}`}
            </span>
          </div>
          <Row k="Occasions">{m.occasions.map((o, i) => `${i + 1}. ${label(o)}`).join('  ') || '—'}</Row>
          <Row k="Great for">{m.company.map(companyLabel).join(', ') || '—'}</Row>
          <Row k="Vibe">Energy {m.energy} · Style {m.style} · Crowd {m.crowd}{m.vibeTags.length ? ` · ${m.vibeTags.map(label).join(', ')}` : ''}</Row>
          <Row k="Mode facts">{m.modeFacts.map(label).join(', ') || '—'}</Row>
          <Row k="Spend">{m.spendPerPersonLkr ? `LKR ${m.spendPerPersonLkr.toLocaleString()} · ${tierLabel(m.budgetTier)}` : '—'}</Row>
        </div>
      ))}
      <div className="space-y-1.5 rounded-xl px-3.5 py-3" style={{ border: '1px solid var(--line)' }}>
        <p className="text-[12.5px] font-black">Place facts</p>
        <Row k="Facts">{data.placeFacts.facts.map(label).join(', ') || '—'}</Row>
        <Row k="Cuisines">{data.placeFacts.cuisines.map(label).join(', ') || '—'}</Row>
        <Row k="Dietary">{data.placeFacts.dietaryOptions.map(label).join(', ') || '—'}</Row>
        <Row k="Values">{data.placeFacts.values.map(label).join(', ') || '—'}</Row>
      </div>
      {data.warnings.length > 0 && (
        <ul className="space-y-1 rounded-xl bg-amber-50 px-3 py-2 text-[12px] font-semibold text-amber-800">
          {data.warnings.map((w) => <li key={w}>{w}</li>)}
        </ul>
      )}
    </div>
  );
}

function ModeEditor({ mode, onChange, onRemove }: { mode: DraftMode; onChange: (p: Partial<DraftMode>) => void; onRemove: () => void }) {
  const allowed = occasionsForWindow(mode.start, mode.end);
  const tier = mode.spendPerPersonLkr > 0 ? budgetTierForSpend(mode.spendPerPersonLkr) : 0;
  const input = 'rounded-lg px-2 py-1 text-[12.5px]';
  const box = { border: '1px solid var(--line)', background: 'var(--bg)' };
  return (
    <div className="space-y-2.5 rounded-xl p-3" style={{ border: '1px solid var(--line)' }}>
      <div className="flex flex-wrap items-center gap-2">
        <input value={mode.name} maxLength={MODE_LIMITS.nameChars} onChange={(e) => onChange({ name: e.target.value })} className={`${input} font-bold`} style={box} aria-label="Mode name" />
        <input type="time" value={mode.start} onChange={(e) => onChange({ start: e.target.value })} className={input} style={box} aria-label="From" />
        <span className="text-muted">–</span>
        <input type="time" value={mode.end} onChange={(e) => onChange({ end: e.target.value })} className={input} style={box} aria-label="To" />
        {crossesMidnight(mode.start, mode.end) && <Moon size={13} className="text-muted" aria-label="Past midnight" />}
        <button onClick={onRemove} className="ml-auto rounded-lg p-1.5 text-rose-600" aria-label={`Remove ${mode.name}`}><Trash2 size={14} /></button>
      </div>
      <div className="flex flex-wrap gap-1.5">
        {MODE_DAYS.map((d) => (
          <Pill key={d.id} on={mode.days.includes(d.id)} onClick={() => onChange({ days: toggle(mode.days, d.id) as ModeDay[] })}>{d.short}</Pill>
        ))}
      </div>
      <p className="text-[12px] font-bold text-muted">Occasions (ranked, up to {MODE_LIMITS.occasions}; only those that fit the hours)</p>
      <div className="flex flex-wrap gap-1.5">
        {allowed.map((o) => {
          const rank = mode.occasions.indexOf(o.id);
          return (
            <Pill key={o.id} on={rank >= 0} disabled={mode.occasions.length >= MODE_LIMITS.occasions}
              onClick={() => onChange({ occasions: toggle(mode.occasions, o.id, MODE_LIMITS.occasions) })}>
              {rank >= 0 ? `${rank + 1}. ` : ''}{o.label}
            </Pill>
          );
        })}
      </div>
      <p className="text-[12px] font-bold text-muted">Great for (up to {MODE_LIMITS.company})</p>
      <div className="flex flex-wrap gap-1.5">
        {taxonomy.company.map((c) => (
          <Pill key={c.id} on={mode.company.includes(c.id)} disabled={mode.company.length >= MODE_LIMITS.company}
            onClick={() => onChange({ company: toggle(mode.company, c.id, MODE_LIMITS.company) })}>{c.vendor_label ?? c.label}</Pill>
        ))}
      </div>
      <div className="flex flex-wrap gap-3">
        {taxonomy.sliders.map((s) => (
          <label key={s.id} className="text-[12px] font-bold text-muted">
            {s.vendor_question}{' '}
            <select value={mode[s.id]} onChange={(e) => onChange({ [s.id]: Number(e.target.value) } as Partial<DraftMode>)} className={input} style={box}>
              {[1, 2, 3, 4, 5].map((n) => <option key={n} value={n}>{n}{s.vendor_labels[String(n)] ? ` · ${s.vendor_labels[String(n)]}` : ''}</option>)}
            </select>
          </label>
        ))}
      </div>
      <div className="flex flex-wrap gap-1.5">
        {taxonomy.vibe_tags.map((v) => (
          <Pill key={v.id} on={mode.vibeTags.includes(v.id)} disabled={mode.vibeTags.length >= MODE_LIMITS.vibeTags}
            onClick={() => onChange({ vibeTags: toggle(mode.vibeTags, v.id, MODE_LIMITS.vibeTags) })}>{v.label}</Pill>
        ))}
      </div>
      <p className="text-[12px] font-bold text-muted">Mode facts</p>
      <div className="flex flex-wrap gap-1.5">
        {tickableFacts('mode').map((f) => (
          <Pill key={f.id} on={mode.modeFacts.includes(f.id)} onClick={() => onChange({ modeFacts: toggle(mode.modeFacts, f.id) })}>{f.label}</Pill>
        ))}
      </div>
      <label className="flex items-center gap-2 text-[12px] font-bold text-muted">
        Spend per person (LKR)
        <input type="number" min={0} step={100} value={mode.spendPerPersonLkr || ''}
          onChange={(e) => onChange({ spendPerPersonLkr: Math.max(0, Math.round(Number(e.target.value) || 0)) })}
          className={`${input} w-28`} style={box} />
        {tier > 0 && <span className="text-ink">{tierLabel(tier)}</span>}
      </label>
    </div>
  );
}
