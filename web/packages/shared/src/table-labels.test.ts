// Run with: node --experimental-strip-types --test packages/shared/src/table-labels.test.ts
import assert from 'node:assert/strict';
import { test } from 'node:test';

import { labelTableCells, type CellLike, type TableLike } from './table-labels.ts';

function cell(text: string, colSpan = 1): CellLike & { attrs: Record<string, string> } {
  const attrs: Record<string, string> = {};
  return {
    attrs,
    colSpan,
    textContent: text,
    getAttribute: (n) => attrs[n] ?? null,
    setAttribute: (n, v) => { attrs[n] = v; },
  };
}

function table(head: CellLike[][], body: CellLike[][]): TableLike {
  return { tHead: { rows: head.map((cells) => ({ cells })) }, tBodies: [{ rows: body.map((cells) => ({ cells })) }] };
}

test('labels each cell with its column heading', () => {
  const row = [cell('Café Rio'), cell('Galle'), cell('')];
  labelTableCells(table([[cell(' Vendor '), cell('Town ↑'), cell('')]], [row]));
  assert.deepEqual(row.map((c) => c.attrs['data-label']), ['Vendor', 'Town', '']);
});

test('spanning cells get no label and keep later columns aligned', () => {
  const empty = [cell('No results', 3)];
  const row = [cell('a'), cell('b', 1), cell('c')];
  labelTableCells(table([[cell('Group', 2), cell('Status')]], [empty, row]));
  assert.equal(empty[0].attrs['data-label'], '');
  assert.deepEqual(row.map((c) => c.attrs['data-label']), ['Group', 'Group', 'Status']);
});

test('uses the last header row and ignores tables without a head', () => {
  const row = [cell('1'), cell('2')];
  labelTableCells(table([[cell('Both', 2)], [cell('Left'), cell('Right')]], [row]));
  assert.deepEqual(row.map((c) => c.attrs['data-label']), ['Left', 'Right']);
  const bare: TableLike = { tHead: null, tBodies: [{ rows: [{ cells: [cell('x')] }] }] };
  assert.doesNotThrow(() => labelTableCells(bare));
});

test('a cell past the headings gets an empty label', () => {
  const row = [cell('a'), cell('b')];
  labelTableCells(table([[cell('Only')]], [row]));
  assert.deepEqual(row.map((c) => c.attrs['data-label']), ['Only', '']);
});
