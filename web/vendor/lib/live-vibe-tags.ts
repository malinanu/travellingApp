'use client';

// The vibe tags vendors pick per mode, as the API serves them
// (GET /api/v1/taxonomy). Admins can relabel, reorder, hide and add vibe
// tags, so the portal reads the live list and falls back to the bundled
// shared taxonomy while it loads or when the API is unreachable.

import { taxonomy, taxonomyLabel, type SpottoTaxonomy, type TaxonomyItem } from '@spotto/shared';
import { useQuery } from '@tanstack/react-query';

import { api } from './api';

function useLiveTaxonomy() {
  return useQuery({
    queryKey: ['public_taxonomy'],
    queryFn: () => api.get<SpottoTaxonomy>('/api/v1/taxonomy'),
    staleTime: 10 * 60 * 1000,
    retry: 1,
  }).data;
}

/** Visible vibe tags, in the admin's order. */
export function useVibeTags(): TaxonomyItem[] {
  const live = useLiveTaxonomy();
  return Array.isArray(live?.vibe_tags) && live.vibe_tags.length > 0 ? live.vibe_tags : taxonomy.vibe_tags;
}

/** Label for any vibe tag ID: the live list, then the bundled taxonomy. */
export function useVibeTagLabel(): (id: string) => string {
  const tags = useVibeTags();
  return (id) => {
    const t = tags.find((x) => x.id === id);
    return t?.vendor_label || t?.label || taxonomyLabel(id) || id;
  };
}
