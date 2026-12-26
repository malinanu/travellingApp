'use client';

// Maps for Settings > Areas (OpenFreeMap base, see base-map-layer.tsx).
// AreasOverviewMap draws every area as its radius circle (switched-off
// ones grey); clicking one opens it. AreaPickMap is the editor's map:
// clicking sets the area's centre, drawn with its radius. Client-only, so
// pages load these with next/dynamic and ssr: false.

import { useEffect } from 'react';
import { Circle, CircleMarker, MapContainer, Tooltip, useMap, useMapEvents } from 'react-leaflet';

import BaseMapLayer from './base-map-layer';

const SRI_LANKA_CENTER: [number, number] = [7.8731, 80.7718];

export type AreaPin = { id: string; name: string; lat: number; lng: number; radiusKm: number; active: boolean; showInWeather: boolean };

export function AreasOverviewMap({ areas, onSelect }: { areas: AreaPin[]; onSelect?: (id: string) => void }) {
  return (
    <MapContainer center={SRI_LANKA_CENTER} zoom={7} scrollWheelZoom={false} className="h-[340px] w-full rounded-lg">
      <BaseMapLayer />
      {areas.map((a) => (
        <Circle
          key={a.id}
          center={[a.lat, a.lng]}
          radius={a.radiusKm * 1000}
          pathOptions={{ color: a.active ? '#0f766e' : '#9ca3af', weight: 1.5, fillOpacity: a.active ? 0.18 : 0.08 }}
          eventHandlers={onSelect ? { click: () => onSelect(a.id) } : undefined}
        >
          <Tooltip>
            {a.name}
            {!a.active ? ' (off)' : a.showInWeather ? ' · in weather picker' : ''}
          </Tooltip>
        </Circle>
      ))}
    </MapContainer>
  );
}

function ClickToSet({ onPick }: { onPick: (lat: number, lng: number) => void }) {
  useMapEvents({ click: (e) => onPick(Number(e.latlng.lat.toFixed(4)), Number(e.latlng.lng.toFixed(4))) });
  return null;
}

function FollowCentre({ lat, lng }: { lat: number; lng: number }) {
  const map = useMap();
  useEffect(() => {
    if (!map.getBounds().contains([lat, lng])) map.panTo([lat, lng]);
  }, [map, lat, lng]);
  return null;
}

export function AreaPickMap({
  lat, lng, radiusKm, onPick,
}: {
  lat: number | null;
  lng: number | null;
  radiusKm: number;
  onPick: (lat: number, lng: number) => void;
}) {
  const has = lat !== null && lng !== null;
  return (
    <MapContainer center={has ? [lat, lng] : SRI_LANKA_CENTER} zoom={has ? 10 : 7} className="h-[220px] w-full rounded-lg">
      <BaseMapLayer />
      <ClickToSet onPick={onPick} />
      {has && (
        <>
          <FollowCentre lat={lat} lng={lng} />
          {radiusKm > 0 && <Circle center={[lat, lng]} radius={radiusKm * 1000} pathOptions={{ color: '#0f766e', weight: 1.5, fillOpacity: 0.15 }} />}
          <CircleMarker center={[lat, lng]} radius={5} pathOptions={{ color: '#fff', weight: 2, fillColor: '#0f766e', fillOpacity: 1 }} />
        </>
      )}
    </MapContainer>
  );
}
