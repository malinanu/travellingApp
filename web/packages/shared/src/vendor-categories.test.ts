// Run with: node --experimental-strip-types --test packages/shared/src/vendor-categories.test.ts
import assert from 'node:assert/strict';
import { test } from 'node:test';

import {
  VENDOR_CATEGORIES, VENDOR_SEGMENTS, applyCategoryTaxonomy, categoriesBySegment, categoryById,
  onboardableCategories, segmentLabel, segmentPinColor, segmentsForKind,
} from './vendor-categories.ts';

test('the server lists replace the built-in ones in place', () => {
  const before = VENDOR_CATEGORIES.length;
  assert.ok(before > 3, 'built-in fallback is loaded');

  applyCategoryTaxonomy(null, undefined);
  assert.equal(VENDOR_CATEGORIES.length, before, 'empty input keeps the current lists');

  applyCategoryTaxonomy(
    [
      { id: 'cafe', label: 'Cafe', segment: 'food_and_drink', icon: 'Coffee', sort: 2 },
      { id: 'bakery', label: 'Bakery', segment: 'food_and_drink', icon: 'Store', sort: 1 },
      { id: 'old-cafe', label: 'Old cafe', segment: 'food_and_drink', icon: 'Coffee', active: false },
      { id: 'night-market', label: 'Night market', segment: 'markets', icon: 'Store', reviewDimensions: ['value'] },
      { id: 'secret', label: 'Secret', segment: 'hidden_seg', icon: 'Store' },
      { id: 'flights', label: 'Flights', segment: 'future', icon: 'Plane' },
    ],
    [
      { id: 'markets', label: 'Markets', pinTone: 'plum', sort: 15, onboardable: true, active: true },
      { id: 'food_and_drink', label: 'Food & Drink', pinTone: 'coral', sort: 10, onboardable: true, active: true },
      { id: 'hidden_seg', label: 'Hidden', pinTone: 'clay', sort: 20, onboardable: true, active: false },
      { id: 'future', label: 'Future', pinTone: 'teal', sort: 90, onboardable: false, active: true },
    ],
  );

  assert.deepEqual(VENDOR_SEGMENTS.map((s) => s.id), ['food_and_drink', 'markets']);
  assert.deepEqual(categoriesBySegment('food_and_drink').map((c) => c.id), ['bakery', 'cafe']);
  assert.deepEqual(onboardableCategories().map((c) => c.id).sort(), ['bakery', 'cafe', 'night-market']);
  assert.equal(categoryById('old-cafe')?.label, 'Old cafe', 'inactive categories still resolve');
  assert.equal(segmentLabel('hidden_seg'), 'Hidden');
  assert.equal(segmentPinColor('markets'), '#7C5CFF');
  assert.equal(segmentPinColor('unknown'), '#0B6F86');
  assert.deepEqual(segmentsForKind('venue').map((s) => s.id), ['food_and_drink', 'markets']);
});
