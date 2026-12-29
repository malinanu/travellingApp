'use client';

// A "Town/area" text input upgraded with Google Places Autocomplete —
// searching an address geocodes it to a precise lat/lng (reported via
// onLocationSelect, for the map below to jump to) while the field itself
// keeps showing/storing just the short town/locality name, not the full
// street address. That keeps this in sync with every other place that
// already assumes a short "Galle"-style town (admin vendor list/
// search/queue/geo-map chips, the vendor dashboard greeting, account and
// reports pages) — the map pin (lat/lng), not this text, is what actually
// drives precise traveler directions.
//
// When Google Maps is not configured (no NEXT_PUBLIC_GOOGLE_MAPS_API_KEY)
// or fails to load, falls back to debounced OpenStreetMap Nominatim address
// search so address lookup and map-pin geocoding still work reliably.

import { Loader2, MapPin } from 'lucide-react';
import { useEffect, useId, useRef, useState } from 'react';

import { FieldError, fieldErrorId, type DayHours, type FieldProps, type Weekday } from '@spotto/shared';
import { hasGoogleMapsKey, loadGoogleMaps } from '../lib/google-maps';
import { categoryFromGoogleTypes, hoursFromLegacyPeriods } from '../lib/google-place-mapping';

export interface PlaceDetails {
  placeId?: string;
  phone?: string;
  website?: string;
  category?: string;
  hours?: Partial<Record<Weekday, DayHours>> | null;
}

interface NominatimResult {
  place_id: number;
  display_name: string;
  lat: string;
  lon: string;
  address?: {
    city?: string;
    town?: string;
    village?: string;
    suburb?: string;
    neighbourhood?: string;
    county?: string;
    state_district?: string;
    state?: string;
  };
}

// Same priority order as townFromAddressComponents in app/login/page.tsx,
// adapted to the classic Autocomplete widget's PlaceResult shape
// (address_components / long_name) rather than the new Place class's
// (addressComponents / longText) — small enough to not be worth sharing.
const TOWN_COMPONENT_PRIORITY = ['locality', 'sublocality', 'administrative_area_level_2', 'administrative_area_level_1'];

function townFromLegacyAddressComponents(components: google.maps.GeocoderAddressComponent[] | undefined): string {
  for (const type of TOWN_COMPONENT_PRIORITY) {
    const match = components?.find((c) => c.types.includes(type));
    if (match) return match.long_name;
  }
  return '';
}

function townFromNominatim(result: NominatimResult): string {
  const a = result.address;
  if (a) {
    const candidate = a.city || a.town || a.village || a.suburb || a.neighbourhood || a.county || a.state_district || a.state;
    if (candidate) return candidate;
  }
  return result.display_name.split(',')[0]?.trim() ?? '';
}

export default function AddressSearchField({
  label = 'Address', value, onChange, onLocationSelect, onPlaceDetails, onBlur, placeholder, autoFocus, variant = 'field',
  field, error,
}: {
  label?: string;
  value: string;
  onChange: (town: string) => void;
  onLocationSelect: (lat: number, lng: number) => void;
  // Fired alongside onLocationSelect/onChange when the matched result is an
  // actual Google Maps business listing (not just a bare address) with
  // phone/website/hours/category data attached — undefined/null fields mean
  // Google didn't have that particular piece of data for this place.
  onPlaceDetails?: (details: PlaceDetails) => void;
  onBlur?: () => void;
  placeholder?: string;
  autoFocus?: boolean;
  // 'field' matches the registration wizard's rounded pill Field component
  // (icon + chunky bordered box); 'plain' matches the profile page's
  // simpler shared `.input` class used by its other business-identity
  // fields (e.g. Business name right next to this one).
  variant?: 'field' | 'plain';
  // useRequiredFields().fieldProps(key) + its message, for forms where the
  // address is required (red glow + one-line message under the box).
  field?: FieldProps;
  error?: string;
}) {
  const hasKey = hasGoogleMapsKey;
  const listboxId = useId();
  const inputRef = useRef<HTMLInputElement>(null);
  const onChangeRef = useRef(onChange);
  onChangeRef.current = onChange;
  const onLocationSelectRef = useRef(onLocationSelect);
  onLocationSelectRef.current = onLocationSelect;
  const onPlaceDetailsRef = useRef(onPlaceDetails);
  onPlaceDetailsRef.current = onPlaceDetails;

  const [useFallback, setUseFallback] = useState(!hasKey);
  const [results, setResults] = useState<NominatimResult[]>([]);
  const [searching, setSearching] = useState(false);
  const [dropdownOpen, setDropdownOpen] = useState(false);
  const [hasSearched, setHasSearched] = useState(false);
  const [activeIndex, setActiveIndex] = useState(-1);
  // Only run fallback search after the user actually types, and skip once
  // when selecting a suggestion updates `value` to the resolved town name.
  const userTypedRef = useRef(false);
  const skipNextSearchRef = useRef(false);

  useEffect(() => {
    if (!hasKey || !inputRef.current) {
      setUseFallback(true);
      return;
    }
    let cancelled = false;
    let autocomplete: google.maps.places.Autocomplete | null = null;
    loadGoogleMaps().then(async (g) => {
      if (cancelled || !inputRef.current) return;
      const { Autocomplete } = await g.maps.importLibrary('places') as google.maps.PlacesLibrary;
      autocomplete = new Autocomplete(inputRef.current, {
        fields: [
          'place_id', 'formatted_address', 'geometry', 'address_components',
          'international_phone_number', 'website', 'opening_hours', 'types',
        ],
        componentRestrictions: { country: 'lk' },
      });
      autocomplete.addListener('place_changed', () => {
        const place = autocomplete!.getPlace();
        const loc = place.geometry?.location;
        if (loc) onLocationSelectRef.current(loc.lat(), loc.lng());
        const town = townFromLegacyAddressComponents(place.address_components) || place.formatted_address || '';
        if (town) onChangeRef.current(town);
        onPlaceDetailsRef.current?.({
          placeId: place.place_id,
          phone: place.international_phone_number,
          website: place.website,
          category: categoryFromGoogleTypes(place.types),
          hours: hoursFromLegacyPeriods(place.opening_hours?.periods),
        });
      });
    }).catch((err) => {
      // Google couldn't load (blocked, offline, bad key): switch to
      // Nominatim fallback so address search still works.
      console.warn('Google Places unavailable, falling back to OpenStreetMap address search:', err);
      if (!cancelled) setUseFallback(true);
    });
    return () => {
      cancelled = true;
      if (autocomplete) google.maps.event.clearInstanceListeners(autocomplete);
    };
    // hasKey never changes at runtime — this sets up the widget once.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [hasKey]);

  useEffect(() => {
    if (!useFallback || !userTypedRef.current) return;
    if (skipNextSearchRef.current) {
      skipNextSearchRef.current = false;
      return;
    }
    const q = value.trim();
    if (q.length < 2) {
      setResults([]);
      setSearching(false);
      setHasSearched(false);
      setDropdownOpen(false);
      return;
    }

    const controller = new AbortController();
    setSearching(true);
    const timer = setTimeout(async () => {
      try {
        const url = `https://nominatim.openstreetmap.org/search?format=jsonv2&q=${encodeURIComponent(q)}&countrycodes=lk&limit=6&addressdetails=1`;
        const res = await fetch(url, {
          signal: controller.signal,
          headers: { Accept: 'application/json' },
        });
        if (!res.ok) throw new Error(`HTTP ${res.status}`);
        const data = (await res.json()) as NominatimResult[];
        if (controller.signal.aborted) return;
        setResults(Array.isArray(data) ? data : []);
        setHasSearched(true);
        setDropdownOpen(true);
        setActiveIndex(-1);
      } catch (err) {
        if ((err as { name?: string })?.name === 'AbortError') return;
        // The query is what the vendor typed (an address), so it stays out of the log.
        console.warn(`address search: OpenStreetMap lookup failed (${err instanceof Error ? `${err.name}: ${err.message}` : 'error'})`);
        setResults([]);
        setHasSearched(true);
        setDropdownOpen(false);
      } finally {
        if (!controller.signal.aborted) setSearching(false);
      }
    }, 350);

    return () => {
      clearTimeout(timer);
      controller.abort();
    };
  }, [value, useFallback]);

  const selectResult = (item: NominatimResult) => {
    const lat = parseFloat(item.lat);
    const lng = parseFloat(item.lon);
    if (!Number.isNaN(lat) && !Number.isNaN(lng)) {
      onLocationSelectRef.current(lat, lng);
    }
    const town = townFromNominatim(item);
    skipNextSearchRef.current = true;
    userTypedRef.current = false;
    if (town) onChangeRef.current(town);
    setDropdownOpen(false);
    setActiveIndex(-1);
  };

  const handleInputChange = (next: string) => {
    userTypedRef.current = true;
    onChange(next);
  };

  const handleKeyDown = (e: React.KeyboardEvent<HTMLInputElement>) => {
    if (!useFallback || !dropdownOpen || results.length === 0) return;
    if (e.key === 'ArrowDown') {
      e.preventDefault();
      setActiveIndex((i) => (i + 1) % results.length);
    } else if (e.key === 'ArrowUp') {
      e.preventDefault();
      setActiveIndex((i) => (i <= 0 ? results.length - 1 : i - 1));
    } else if (e.key === 'Enter' && activeIndex >= 0 && results[activeIndex]) {
      e.preventDefault();
      selectResult(results[activeIndex]);
    } else if (e.key === 'Escape') {
      setDropdownOpen(false);
      setActiveIndex(-1);
    }
  };

  const handleBlur = () => {
    setDropdownOpen(false);
    setActiveIndex(-1);
    onBlur?.();
  };

  const dropdown = useFallback && dropdownOpen && (results.length > 0 || hasSearched) ? (
    <ul
      id={listboxId}
      role="listbox"
      className="absolute left-0 right-0 top-full mt-1.5 z-50 rounded-2xl bg-white border border-line shadow-lg overflow-hidden max-h-60 overflow-y-auto"
    >
      {results.length > 0 ? results.map((item, idx) => (
        <li key={item.place_id} role="option" aria-selected={idx === activeIndex}>
          <button
            type="button"
            onMouseDown={(e) => e.preventDefault()}
            onClick={() => selectResult(item)}
            className={`w-full text-left px-3.5 py-2.5 flex items-start gap-2.5 transition-colors border-b border-line/60 last:border-b-0 ${
              idx === activeIndex ? 'bg-accent-tint text-ink' : 'hover:bg-sand text-ink'
            }`}
          >
            <MapPin size={15} className="text-accent shrink-0 mt-0.5" />
            <span className="text-[13px] font-semibold leading-snug line-clamp-2">{item.display_name}</span>
          </button>
        </li>
      )) : (
        <li className="px-3.5 py-2.5 text-[12.5px] font-semibold text-muted">
          No matching addresses found — try a nearby town or drop a pin on the map.
        </li>
      )}
    </ul>
  ) : null;

  if (variant === 'plain') {
    return (
      <div className="relative">
        <label className="block">
          <span className="block text-[12.5px] font-extrabold mb-1.5 text-muted">{label}</span>
          <div className="relative">
            <input
              ref={inputRef}
              value={value}
              onChange={(e) => handleInputChange(e.target.value)}
              onKeyDown={handleKeyDown}
              onBlur={handleBlur}
              onFocus={() => { if (useFallback && results.length > 0) setDropdownOpen(true); }}
              autoFocus={autoFocus}
              autoComplete="off"
              role={useFallback ? 'combobox' : undefined}
              aria-expanded={useFallback ? dropdownOpen : undefined}
              aria-controls={useFallback ? listboxId : undefined}
              placeholder={placeholder ?? 'Search for your address…'}
              className="input pr-8"
              {...field}
            />
            {searching && (
              <Loader2 size={15} className="animate-spin text-muted absolute right-3 top-1/2 -translate-y-1/2 pointer-events-none" />
            )}
          </div>
          {field && <FieldError id={fieldErrorId(field['data-field'])} message={error} />}
        </label>
        {dropdown}
      </div>
    );
  }

  return (
    <div className="relative">
      <label className="block">
        <span className="block text-[12.5px] font-extrabold mb-1.5 text-ink-soft">{label}</span>
        <div data-field={field?.['data-field']} aria-invalid={field?.['aria-invalid']}
          className="flex items-center gap-2.5 rounded-2xl px-3.5 h-[50px] bg-white border-[1.5px] border-line field-box">
          <MapPin size={18} className="text-muted shrink-0" />
          <input
            ref={inputRef}
            value={value}
            onChange={(e) => handleInputChange(e.target.value)}
            onKeyDown={handleKeyDown}
            onBlur={handleBlur}
            onFocus={() => { if (useFallback && results.length > 0) setDropdownOpen(true); }}
            autoFocus={autoFocus}
            autoComplete="off"
            role={useFallback ? 'combobox' : undefined}
            aria-expanded={useFallback ? dropdownOpen : undefined}
            aria-controls={useFallback ? listboxId : undefined}
            placeholder={placeholder ?? 'Search for your address…'}
            className="flex-1 bg-transparent outline-none text-[15px] font-bold w-full text-ink"
            aria-describedby={field?.['aria-describedby']}
          />
          {searching && <Loader2 size={16} className="animate-spin text-muted shrink-0" />}
        </div>
        {field && <FieldError id={fieldErrorId(field['data-field'])} message={error} />}
      </label>
      {dropdown}
    </div>
  );
}
