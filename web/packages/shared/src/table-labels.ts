// Column labels for StackTable (ui.tsx): plain DOM work, kept apart from
// the React file so it can be tested with node --test.

/** The parts of an HTMLTableElement this needs, so tests can pass a stub. */
export interface CellLike {
  colSpan: number;
  textContent: string | null;
  getAttribute(name: string): string | null;
  setAttribute(name: string, value: string): void;
}
export interface RowLike { cells: ArrayLike<CellLike> }
export interface TableLike {
  tHead: { rows: ArrayLike<RowLike> } | null;
  tBodies: ArrayLike<{ rows: ArrayLike<RowLike> }>;
}

/** Sets data-label on every body cell from the last header row, skipping
 * cells that span columns (empty states, expanded detail rows). */
export function labelTableCells(t: TableLike) {
  const heads = t.tHead?.rows;
  if (!heads?.length) return;
  const names: string[] = [];
  for (const th of Array.from(heads[heads.length - 1].cells)) {
    const name = (th.textContent ?? '').replace(/[↑↓▲▼]/g, '').trim();
    for (let i = 0; i < (th.colSpan || 1); i++) names.push(name);
  }
  for (const body of Array.from(t.tBodies)) {
    for (const tr of Array.from(body.rows)) {
      let i = 0;
      for (const td of Array.from(tr.cells)) {
        const span = td.colSpan || 1;
        const want = span > 1 ? '' : names[i] ?? '';
        if (td.getAttribute('data-label') !== want) td.setAttribute('data-label', want);
        i += span;
      }
    }
  }
}
