'use client';

// Loads the live category taxonomy (GET /categories + GET /categories/meta)
// into vendor-categories.ts once per page load, and re-renders the
// components that use it when it arrives. Until then (or if the load
// fails) the built-in fallback lists are used.
import { useEffect, useSyncExternalStore } from 'react';
import type { Api } from './api';
import { applyCategoryTaxonomy, type CategoryMeta, type VendorCategory } from './vendor-categories';

let version = 0;
let meta: CategoryMeta | null = null;
let loading: Promise<void> | null = null;
const listeners = new Set<() => void>();

function subscribe(fn: () => void) {
  listeners.add(fn);
  return () => {
    listeners.delete(fn);
  };
}

/** The last loaded segments and review-question catalogue (null before the
 * first load). */
export function categoryMeta(): CategoryMeta | null {
  return meta;
}

/** Fetches both lists and applies them. force refetches (after an admin
 * edit); otherwise one load per page. */
export function loadCategoryTaxonomy(api: Pick<Api, 'get'>, force = false): Promise<void> {
  if (loading && !force) return loading;
  loading = Promise.all([
    api.get<VendorCategory[]>('/categories').catch(() => null),
    api.get<CategoryMeta>('/categories/meta').catch(() => null),
  ]).then(([categories, m]) => {
    if (m) meta = m;
    applyCategoryTaxonomy(categories, m?.segments);
    if (!categories && !m) loading = null; // try again on the next mount
    version++;
    listeners.forEach((fn) => fn());
  });
  return loading;
}

/** Use in any component that renders categories or segments: starts the
 * load and re-renders when it lands. Returns a number that changes on each
 * load (handy as a memo dependency). */
export function useCategoryTaxonomy(api: Pick<Api, 'get'>): number {
  useEffect(() => {
    void loadCategoryTaxonomy(api);
  }, [api]);
  return useSyncExternalStore(subscribe, () => version, () => 0);
}
