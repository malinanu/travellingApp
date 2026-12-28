'use client';

// Small building blocks both web apps use on their booking and money pages.
// Styled only with the theme tokens both apps define (line, ink, ink-soft,
// muted, accent, surface), so they follow each app's look and dark mode.

import { useCallback, useEffect, useMemo, useRef, useState, useSyncExternalStore, type ReactNode } from 'react';

import { labelTableCells } from './table-labels';

export { labelTableCells };

// ---- money ----

/** "LKR 4,500", or "LKR 4,500.50" when there are cents; minor units in. */
export function formatMinor(minor: number | undefined | null, currency = 'LKR'): string {
  const v = minor ?? 0;
  const negative = v < 0;
  const abs = Math.abs(v);
  const whole = Math.floor(abs / 100).toLocaleString('en-US');
  const cents = abs % 100;
  // LKR drops ".00"; other currencies always show their cents.
  const showCents = cents !== 0 || currency !== 'LKR';
  return `${negative ? '-' : ''}${currency} ${whole}${showCents ? `.${String(cents).padStart(2, '0')}` : ''}`;
}

/** An LKR-per-unit rate kept in millionths, as "302.50". */
export function formatFxRate(micros: number | undefined | null): string {
  const v = (micros ?? 0) / 1_000_000;
  return v.toLocaleString('en-US', { minimumFractionDigits: 2, maximumFractionDigits: 6 });
}

/** LKR amount typed by a person ("4,500.50") to minor units, or null. */
export function parseMajorToMinor(input: string): number | null {
  const clean = input.replace(/[,\s]/g, '').replace(/^LKR/i, '');
  if (!/^\d+(\.\d{1,2})?$/.test(clean)) return null;
  const [w, f = ''] = clean.split('.');
  return Number(w) * 100 + Number(f.padEnd(2, '0'));
}

/** An amount in minor units; "—" when there is no figure yet (still
 *  loading, or the request failed), never a made-up "LKR 0". */
export function Money({ minor, currency = 'LKR', signed = false, className = '' }: { minor: number | undefined | null; currency?: string; signed?: boolean; className?: string }) {
  if (minor == null) return <span className={`tabular-nums text-muted ${className}`}>—</span>;
  const v = minor;
  const tone = signed ? (v > 0 ? 'text-emerald-600' : v < 0 ? 'text-rose-600' : '') : '';
  return <span className={`tabular-nums ${tone} ${className}`}>{signed && v > 0 ? '+' : ''}{formatMinor(v, currency)}</span>;
}

// ---- status pill ----

type Tone = 'green' | 'amber' | 'red' | 'blue' | 'grey';
const TONES: Record<Tone, string> = {
  green: 'bg-emerald-500/15 text-emerald-700',
  amber: 'bg-amber-500/20 text-amber-800',
  red: 'bg-rose-500/15 text-rose-700',
  blue: 'bg-sky-500/15 text-sky-700',
  grey: 'bg-slate-500/15 text-slate-600',
};

const STATUS: Record<string, { label: string; tone: Tone }> = {
  // bookings
  awaiting_payment: { label: 'Awaiting payment', tone: 'amber' },
  confirmed: { label: 'Confirmed', tone: 'blue' },
  completed: { label: 'Checked in', tone: 'green' },
  no_show: { label: 'No-show', tone: 'red' },
  cancelled: { label: 'Cancelled', tone: 'grey' },
  expired: { label: 'Expired', tone: 'grey' },
  // payments
  not_required: { label: 'Free', tone: 'grey' },
  pending: { label: 'Unpaid', tone: 'amber' },
  paid: { label: 'Paid', tone: 'green' },
  refunded: { label: 'Refunded', tone: 'grey' },
  partially_refunded: { label: 'Part refunded', tone: 'amber' },
  failed: { label: 'Failed', tone: 'red' },
  // payouts and refunds
  draft: { label: 'Draft', tone: 'grey' },
  approved: { label: 'Approved', tone: 'blue' },
  requested: { label: 'Requested', tone: 'amber' },
  succeeded: { label: 'Refunded', tone: 'green' },
  manual: { label: 'Needs manual refund', tone: 'red' },
  manual_done: { label: 'Refunded by hand', tone: 'green' },
  scheduled: { label: 'Scheduled', tone: 'blue' },
  chargeback: { label: 'Chargeback', tone: 'red' },
  // exchange rates
  rate_ok: { label: 'In use', tone: 'green' },
  rate_stale: { label: 'Too old', tone: 'red' },
  rate_stale_soon: { label: 'Expires soon', tone: 'amber' },
  rate_missing: { label: 'Not set', tone: 'amber' },
  // emails
  queued: { label: 'Queued', tone: 'amber' },
  sent: { label: 'Sent', tone: 'blue' },
  delivery_delayed: { label: 'Delayed', tone: 'amber' },
  delivered: { label: 'Delivered', tone: 'green' },
  bounced: { label: 'Bounced', tone: 'red' },
  complained: { label: 'Marked as spam', tone: 'red' },
  suppressed: { label: 'Not sent: blocked', tone: 'grey' },
  skipped: { label: 'Not sent: no provider', tone: 'grey' },
};

export function statusLabel(status: string): string {
  return STATUS[status]?.label ?? status.replace(/_/g, ' ');
}

export function StatusPill({ status, className = '' }: { status: string; className?: string }) {
  const s = STATUS[status] ?? { label: status.replace(/_/g, ' '), tone: 'grey' as Tone };
  return (
    <span className={`inline-flex items-center rounded-full px-2 py-0.5 text-[11px] font-extrabold whitespace-nowrap ${TONES[s.tone]} ${className}`}>
      {s.label}
    </span>
  );
}

// ---- empty state ----

export function EmptyState({ icon, title, body, action }: { icon?: ReactNode; title: string; body?: ReactNode; action?: ReactNode }) {
  return (
    <div className="flex flex-col items-center justify-center text-center py-12 px-6">
      {icon && <div className="mb-3 text-muted">{icon}</div>}
      <p className="font-extrabold text-[15px] text-ink">{title}</p>
      {body && <div className="mt-1 max-w-md text-[13px] font-semibold text-muted">{body}</div>}
      {action && <div className="mt-4">{action}</div>}
    </div>
  );
}

// ---- overlay pieces ----

function useEscape(open: boolean, onClose: () => void) {
  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => e.key === 'Escape' && onClose();
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [open, onClose]);
}

export interface ConfirmOptions {
  title: string;
  body?: ReactNode;
  confirmLabel?: string;
  cancelLabel?: string;
  /** danger paints the confirm button red (cancel, delete, no-show). */
  tone?: 'danger' | 'default';
  /** Ask for a typed reason; the promise then resolves to it. */
  reasonLabel?: string;
}

/** A confirm dialog driven by a promise:
 *   const [confirm, dialog] = useConfirm();
 *   if (await confirm({ title: 'Cancel booking?', tone: 'danger' })) ...
 * Render `dialog` once in the page. Resolves false (or null with a
 * reason prompt) when dismissed. */
export function useConfirm(): [(opts: ConfirmOptions) => Promise<boolean | string | null>, ReactNode] {
  const [opts, setOpts] = useState<ConfirmOptions | null>(null);
  const [reason, setReason] = useState('');
  const resolver = useRef<((v: boolean | string | null) => void) | null>(null);

  const confirm = useCallback((o: ConfirmOptions) => {
    setOpts(o);
    setReason('');
    return new Promise<boolean | string | null>((res) => {
      resolver.current = res;
    });
  }, []);
  const close = useCallback((v: boolean | string | null) => {
    resolver.current?.(v);
    resolver.current = null;
    setOpts(null);
  }, []);
  useEscape(!!opts, () => close(opts?.reasonLabel ? null : false));

  const dialog = opts ? (
    <div className="fixed inset-0 z-[80] flex items-end sm:items-center justify-center p-3 sm:p-4 pb-[max(0.75rem,env(safe-area-inset-bottom))]" role="dialog" aria-modal="true">
      <div className="absolute inset-0 bg-black/40" onClick={() => close(opts.reasonLabel ? null : false)} />
      <div className="relative w-full max-w-md rounded-2xl bg-surface border border-line p-5 shadow-xl">
        <h3 className="font-extrabold text-[16px] text-ink">{opts.title}</h3>
        {opts.body && <div className="mt-2 text-[13.5px] font-semibold text-ink-soft">{opts.body}</div>}
        {opts.reasonLabel && (
          <label className="block mt-3">
            <span className="text-[12px] font-extrabold text-muted">{opts.reasonLabel}</span>
            <textarea
              autoFocus
              value={reason}
              onChange={(e) => setReason(e.target.value)}
              rows={3}
              className="mt-1 w-full rounded-xl border border-line bg-transparent px-3 py-2 text-[13.5px] text-ink outline-none focus:border-accent"
            />
          </label>
        )}
        <div className="mt-5 flex flex-col-reverse sm:flex-row sm:justify-end gap-2">
          <button
            type="button"
            onClick={() => close(opts.reasonLabel ? null : false)}
            className="rounded-xl px-4 py-2 min-h-11 sm:min-h-0 text-[13.5px] font-extrabold text-ink-soft border border-line hover:bg-black/5"
          >
            {opts.cancelLabel ?? 'Keep it'}
          </button>
          <button
            type="button"
            disabled={!!opts.reasonLabel && !reason.trim()}
            onClick={() => close(opts.reasonLabel ? reason.trim() : true)}
            className={`rounded-xl px-4 py-2 min-h-11 sm:min-h-0 text-[13.5px] font-extrabold text-white disabled:opacity-50 ${
              opts.tone === 'danger' ? 'bg-rose-600 hover:bg-rose-700' : 'bg-accent hover:opacity-90'
            }`}
          >
            {opts.confirmLabel ?? 'Confirm'}
          </button>
        </div>
      </div>
    </div>
  ) : null;

  return [confirm, dialog];
}

/** A panel sliding in from the right for a record's details. */
export function Drawer({ open, onClose, title, subtitle, children, footer, width = 460 }: {
  open: boolean;
  onClose: () => void;
  title: ReactNode;
  subtitle?: ReactNode;
  children: ReactNode;
  footer?: ReactNode;
  width?: number;
}) {
  useEscape(open, onClose);
  if (!open) return null;
  return (
    <div className="fixed inset-0 z-[70]" role="dialog" aria-modal="true">
      <div className="absolute inset-0 bg-black/30" onClick={onClose} />
      <aside className="absolute right-0 top-0 h-full w-full bg-surface border-l border-line shadow-2xl flex flex-col" style={{ maxWidth: width }}>
        <div className="flex items-start gap-3 px-4 sm:px-5 py-4 border-b border-line">
          <div className="min-w-0 flex-1">
            <h3 className="font-extrabold text-[16px] text-ink truncate">{title}</h3>
            {subtitle && <div className="text-[12.5px] font-semibold text-muted mt-0.5">{subtitle}</div>}
          </div>
          <button type="button" onClick={onClose} aria-label="Close" className="-mr-2 -mt-1 w-11 h-11 shrink-0 rounded-lg flex items-center justify-center text-muted hover:bg-black/5 text-[22px] leading-none">
            ×
          </button>
        </div>
        <div className="flex-1 overflow-y-auto overscroll-contain px-4 sm:px-5 py-4">{children}</div>
        {footer && <div className="px-5 pt-3 pb-[max(0.75rem,env(safe-area-inset-bottom))] border-t border-line flex flex-wrap gap-2 justify-end">{footer}</div>}
      </aside>
    </div>
  );
}

/** Label / value rows for a drawer. */
export function DetailList({ rows }: { rows: [ReactNode, ReactNode][] }) {
  return (
    <dl className="divide-y divide-[color:var(--line)]">
      {rows.map(([k, v], i) => (
        <div key={i} className="flex flex-col gap-0.5 sm:flex-row sm:gap-4 py-2 text-[13px]">
          <dt className="sm:w-36 shrink-0 font-extrabold text-muted">{k}</dt>
          <dd className="min-w-0 flex-1 font-semibold text-ink break-words">{v}</dd>
        </div>
      ))}
    </dl>
  );
}

// ---- table ----

export interface Column<T> {
  key: string;
  header: ReactNode;
  render: (row: T) => ReactNode;
  /** Value to sort by; columns without one aren't sortable. */
  sortValue?: (row: T) => string | number;
  align?: 'left' | 'right';
  className?: string;
  /** How the column shows on a phone, where rows become cards: 'title' is
   * the card's heading (default: the first column), 'hide' leaves it out,
   * and anything else is a label/value line. A column with an empty header
   * (row actions) sits at the card's foot without a label. */
  mobile?: 'title' | 'hide';
}

/** Below this width (px) DataTable shows cards instead of a table. Tailwind's
 * md breakpoint, so it matches the layouts around it. */
export const PHONE_MAX_WIDTH = 767;

/** True while the viewport matches the media query. Client-only pages: the
 * server snapshot is false. */
export function useMediaQuery(query: string): boolean {
  const subscribe = useCallback((onChange: () => void) => {
    const mq = window.matchMedia(query);
    mq.addEventListener('change', onChange);
    return () => mq.removeEventListener('change', onChange);
  }, [query]);
  return useSyncExternalStore(subscribe, () => window.matchMedia(query).matches, () => false);
}

/** Phones (narrower than Tailwind's md breakpoint). */
export function useIsPhone(): boolean {
  return useMediaQuery(`(max-width: ${PHONE_MAX_WIDTH}px)`);
}

function headerText(c: Column<unknown>): string {
  return typeof c.header === 'string' || typeof c.header === 'number' ? String(c.header) : c.key;
}

export function DataTable<T>({ columns, rows, rowKey, onRowClick, empty, loading, initialSort }: {
  columns: Column<T>[];
  rows: T[];
  rowKey: (row: T) => string;
  onRowClick?: (row: T) => void;
  empty?: ReactNode;
  loading?: boolean;
  initialSort?: { key: string; dir: 'asc' | 'desc' };
}) {
  const [sort, setSort] = useState(initialSort);
  const isPhone = useIsPhone();
  const sorted = useMemo(() => {
    const col = columns.find((c) => c.key === sort?.key);
    if (!col?.sortValue || !sort) return rows;
    const out = [...rows].sort((a, b) => {
      const x = col.sortValue!(a), y = col.sortValue!(b);
      return x < y ? -1 : x > y ? 1 : 0;
    });
    return sort.dir === 'desc' ? out.reverse() : out;
  }, [rows, columns, sort]);

  if (loading) {
    return (
      <div className="space-y-2 p-4">
        {[0, 1, 2].map((i) => <div key={i} className="h-9 rounded-lg bg-black/5 animate-pulse" />)}
      </div>
    );
  }
  if (!rows.length) return <>{empty ?? <EmptyState title="Nothing here yet" />}</>;

  if (isPhone) {
    return <DataCards columns={columns} rows={sorted} rowKey={rowKey} onRowClick={onRowClick} sort={sort} setSort={setSort} />;
  }

  return (
    <div className="overflow-x-auto">
      <table className="w-full text-[13px]">
        <thead>
          <tr className="border-b border-line">
            {columns.map((c) => (
              <th
                key={c.key}
                className={`px-3 py-2.5 font-extrabold text-[11.5px] uppercase tracking-wide text-muted whitespace-nowrap ${c.align === 'right' ? 'text-right' : 'text-left'} ${c.sortValue ? 'cursor-pointer select-none hover:text-ink' : ''}`}
                onClick={() => c.sortValue && setSort((s) => ({ key: c.key, dir: s?.key === c.key && s.dir === 'asc' ? 'desc' : 'asc' }))}
              >
                {c.header}
                {sort?.key === c.key && <span className="ml-1">{sort.dir === 'asc' ? '↑' : '↓'}</span>}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {sorted.map((row) => (
            <tr
              key={rowKey(row)}
              onClick={onRowClick ? () => onRowClick(row) : undefined}
              className={`border-b border-line last:border-0 ${onRowClick ? 'cursor-pointer hover:bg-black/[0.03]' : ''}`}
            >
              {columns.map((c) => (
                <td key={c.key} className={`px-3 py-2.5 align-middle text-ink ${c.align === 'right' ? 'text-right' : ''} ${c.className ?? ''}`}>
                  {c.render(row)}
                </td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

/** DataTable on a phone: one card per row, the title column on top and the
 * rest as label/value lines, so nothing scrolls sideways. Sorting stays
 * available through one compact select when any column sorts. */
function DataCards<T>({ columns, rows, rowKey, onRowClick, sort, setSort }: {
  columns: Column<T>[];
  rows: T[];
  rowKey: (row: T) => string;
  onRowClick?: (row: T) => void;
  sort?: { key: string; dir: 'asc' | 'desc' };
  setSort: (s: { key: string; dir: 'asc' | 'desc' } | undefined) => void;
}) {
  const shown = columns.filter((c) => c.mobile !== 'hide');
  const title = shown.find((c) => c.mobile === 'title') ?? shown[0];
  const rest = shown.filter((c) => c !== title);
  const lines = rest.filter((c) => c.header !== '' && c.header != null && c.header !== false);
  const foot = rest.filter((c) => !lines.includes(c));
  const sortable = columns.filter((c) => c.sortValue);

  return (
    <div>
      {sortable.length > 0 && (
        <div className="flex justify-end px-3 pt-3">
          <label className="flex items-center gap-2 text-[12px] font-extrabold text-muted">
            Sort
            <select
              aria-label="Sort by"
              value={sort ? `${sort.key}:${sort.dir}` : ''}
              onChange={(e) => {
                const [key, dir] = e.target.value.split(':');
                setSort(key ? { key, dir: dir === 'desc' ? 'desc' : 'asc' } : undefined);
              }}
              className="rounded-lg border border-line bg-transparent px-2 py-1.5 text-[13px] font-semibold text-ink"
            >
              {!sort && <option value="">As listed</option>}
              {sortable.flatMap((c) => [
                <option key={`${c.key}:asc`} value={`${c.key}:asc`}>{headerText(c as Column<unknown>)} ↑</option>,
                <option key={`${c.key}:desc`} value={`${c.key}:desc`}>{headerText(c as Column<unknown>)} ↓</option>,
              ])}
            </select>
          </label>
        </div>
      )}
      <ul className="divide-y divide-[color:var(--line)]">
        {rows.map((row) => (
          <li
            key={rowKey(row)}
            onClick={onRowClick ? () => onRowClick(row) : undefined}
            onKeyDown={onRowClick ? (e) => { if (e.key === 'Enter' && e.target === e.currentTarget) onRowClick(row); } : undefined}
            tabIndex={onRowClick ? 0 : undefined}
            className={`px-3 py-3 text-[13px] ${onRowClick ? 'cursor-pointer active:bg-black/[0.04]' : ''}`}
          >
            {title && <div className="font-extrabold text-ink break-words">{title.render(row)}</div>}
            {lines.length > 0 && (
              <dl className="mt-1.5 space-y-1">
                {lines.map((c) => (
                  <div key={c.key} className="flex items-start justify-between gap-3">
                    <dt className="shrink-0 text-[11.5px] font-extrabold uppercase tracking-wide text-muted pt-px">{c.header}</dt>
                    <dd className={`min-w-0 text-right font-semibold text-ink break-words ${c.className ?? ''}`}>{c.render(row)}</dd>
                  </div>
                ))}
              </dl>
            )}
            {foot.length > 0 && (
              <div className="mt-2 flex flex-wrap justify-end gap-2">
                {foot.map((c) => <div key={c.key}>{c.render(row)}</div>)}
              </div>
            )}
          </li>
        ))}
      </ul>
    </div>
  );
}

/** Wraps a plain <table> so that on a phone each row reads as a card (the
 * app's globals.css styles `.stack-table` below the md breakpoint): the
 * first cell is the card's heading and every other cell gets its column's
 * heading as a label. It copies the <th> text onto each cell as data-label,
 * and again whenever rows change. On wider screens the table is untouched.
 * Use it for list tables; tables of inputs or wide grids (cohorts) read
 * better scrolling sideways. */
export function StackTable({ children, className = '' }: { children: ReactNode; className?: string }) {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const root = ref.current;
    if (!root) return;
    const label = () => {
      root.querySelectorAll('table').forEach((t) => labelTableCells(t));
    };
    label();
    const mo = new MutationObserver(label);
    mo.observe(root, { childList: true, subtree: true, characterData: true });
    return () => mo.disconnect();
  }, []);
  return <div ref={ref} className={`stack-table ${className}`}>{children}</div>;
}

// ---- dates ----

/** "Tue 18 Nov, 19:30" in Sri Lankan time. */
export function formatLocalDateTime(iso: string | undefined): string {
  if (!iso) return '';
  return new Date(iso).toLocaleString('en-GB', {
    timeZone: 'Asia/Colombo', weekday: 'short', day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit',
  });
}

/** "18 Nov 2026" in Sri Lankan time. */
export function formatLocalDate(iso: string | undefined): string {
  if (!iso) return '';
  return new Date(iso).toLocaleDateString('en-GB', { timeZone: 'Asia/Colombo', day: 'numeric', month: 'short', year: 'numeric' });
}
