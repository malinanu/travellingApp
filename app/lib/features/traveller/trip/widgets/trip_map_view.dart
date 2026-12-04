// Interactive route map for Trip Planner:
// - Whole-trip mode: plots island-level route across area segments and stops.
// - Per-day mode: plots ordered non-skipped stops for a single day.
// Keeps "Open in Google Maps" for turn-by-turn navigation.

import 'dart:math' as math;

import 'package:flutter/material.dart';
import 'package:google_maps_flutter/google_maps_flutter.dart';
import 'package:url_launcher/url_launcher.dart';

import '../../../../core/theme/palette.dart';
import '../../../../data/catalog/trip_catalog.dart';

class _MapPoint {
  final String id;
  final String title;
  final String subtitle;
  final double lat;
  final double lng;
  final bool isSegmentHub;

  const _MapPoint({
    required this.id,
    required this.title,
    required this.subtitle,
    required this.lat,
    required this.lng,
    this.isSegmentHub = false,
  });
}

class TripMapView extends StatefulWidget {
  final Trip trip;
  final int? initialDayIndex;

  const TripMapView({
    super.key,
    required this.trip,
    this.initialDayIndex,
  });

  @override
  State<TripMapView> createState() => _TripMapViewState();
}

class _TripMapViewState extends State<TripMapView> {
  static const LatLng _sriLankaCenter = LatLng(7.8731, 80.7718);

  GoogleMapController? _map;
  int? _selectedDayIndex; // null => whole trip

  @override
  void initState() {
    super.initState();
    _selectedDayIndex = widget.initialDayIndex;
  }

  @override
  void didUpdateWidget(TripMapView oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.initialDayIndex != widget.initialDayIndex) {
      _selectedDayIndex = widget.initialDayIndex;
    }
    if (oldWidget.trip != widget.trip || oldWidget.initialDayIndex != widget.initialDayIndex) {
      WidgetsBinding.instance.addPostFrameCallback((_) => _fitCamera());
    }
  }

  List<_MapPoint> _pointsForWholeTrip() {
    final trip = widget.trip;
    final pts = <_MapPoint>[];

    if (trip.segments.isNotEmpty) {
      for (final seg in trip.segments) {
        final segStops = <_MapPoint>[];
        final start = (seg.startDay - 1).clamp(0, trip.days.length);
        final end = (seg.endDay - 1).clamp(0, trip.days.length - 1);
        for (var d = start; d <= end; d++) {
          final day = trip.days[d];
          for (final stop in day.stops) {
            if (stop.skipped) continue;
            final place = tripPlace(stop);
            if (place == null) continue;
            segStops.add(_MapPoint(
              id: 'stop_${d}_${stop.id}',
              title: place.name,
              subtitle: 'Day ${d + 1} · ${seg.location}',
              lat: place.lat,
              lng: place.lng,
            ));
          }
        }
        if (segStops.isNotEmpty) {
          pts.addAll(segStops);
        } else {
          final coords = tripRegionCoords(seg.regionId, seg.location);
          if (coords != null) {
            final range = seg.startDay == seg.endDay
                ? 'Day ${seg.startDay}'
                : 'Days ${seg.startDay}-${seg.endDay}';
            pts.add(_MapPoint(
              id: 'seg_${seg.id}',
              title: seg.location,
              subtitle: range,
              lat: coords.lat,
              lng: coords.lng,
              isSegmentHub: true,
            ));
          }
        }
      }
      return pts;
    }

    // Fallback when no segments are defined: iterate days and stops/locations.
    for (var d = 0; d < trip.days.length; d++) {
      final day = trip.days[d];
      final active = day.stops.where((s) => !s.skipped).toList();
      var addedStop = false;
      for (final stop in active) {
        final place = tripPlace(stop);
        if (place == null) continue;
        addedStop = true;
        pts.add(_MapPoint(
          id: 'stop_${d}_${stop.id}',
          title: place.name,
          subtitle: 'Day ${d + 1}${day.location != null ? ' · ${day.location}' : ''}',
          lat: place.lat,
          lng: place.lng,
        ));
      }
      if (!addedStop && day.location != null) {
        final coords = tripRegionCoords(day.regionId, day.location);
        if (coords != null) {
          pts.add(_MapPoint(
            id: 'day_$d',
            title: day.location!,
            subtitle: 'Day ${d + 1}',
            lat: coords.lat,
            lng: coords.lng,
            isSegmentHub: true,
          ));
        }
      }
    }
    return pts;
  }

  List<_MapPoint> _pointsForDay(int dayIndex) {
    if (dayIndex < 0 || dayIndex >= widget.trip.days.length) return const [];
    final day = widget.trip.days[dayIndex];
    final active = day.stops.where((s) => !s.skipped).toList();
    final pts = <_MapPoint>[];
    for (var i = 0; i < active.length; i++) {
      final place = tripPlace(active[i]);
      if (place == null) continue;
      pts.add(_MapPoint(
        id: 'day_${dayIndex}_${active[i].id}',
        title: '${pts.length + 1}. ${place.name}',
        subtitle: '${tripFmtTime(active[i].time)} · ${place.type}',
        lat: place.lat,
        lng: place.lng,
      ));
    }
    if (pts.isEmpty) {
      final loc = widget.trip.effectiveLocation(dayIndex);
      final reg = widget.trip.effectiveRegionId(dayIndex);
      final coords = tripRegionCoords(reg, loc);
      if (coords != null && loc != null) {
        pts.add(_MapPoint(
          id: 'day_hub_$dayIndex',
          title: loc,
          subtitle: 'Day ${dayIndex + 1} area',
          lat: coords.lat,
          lng: coords.lng,
          isSegmentHub: true,
        ));
      }
    }
    return pts;
  }

  String? _gmapsUrl(List<_MapPoint> pts) {
    if (_selectedDayIndex != null) {
      final day = widget.trip.days[_selectedDayIndex!];
      final active = day.stops.where((s) => !s.skipped).toList();
      final dayRoute = tripDayGmaps(active);
      if (dayRoute != null) return dayRoute;
    }
    if (pts.isEmpty) return null;
    if (pts.length == 1) {
      final p = pts.first;
      return 'https://www.google.com/maps/search/?api=1&query=${p.lat},${p.lng}';
    }
    final o = pts.first;
    final d = pts.last;
    final middle = pts.sublist(1, pts.length - 1);
    final sampled = middle.length <= 8
        ? middle
        : [
            for (var i = 0; i < 8; i++)
              middle[(i * (middle.length - 1) / 7).round()],
          ];
    final way = sampled.map((p) => '${p.lat},${p.lng}').join('|');
    return 'https://www.google.com/maps/dir/?api=1&origin=${o.lat},${o.lng}'
        '&destination=${d.lat},${d.lng}'
        '${way.isNotEmpty ? '&waypoints=${Uri.encodeComponent(way)}' : ''}&travelmode=driving';
  }

  void _fitCamera() {
    final pts = _selectedDayIndex == null
        ? _pointsForWholeTrip()
        : _pointsForDay(_selectedDayIndex!);
    if (_map == null) return;
    if (pts.isEmpty) {
      _map!.moveCamera(CameraUpdate.newLatLngZoom(_sriLankaCenter, 7.2));
      return;
    }
    if (pts.length == 1) {
      _map!.moveCamera(
        CameraUpdate.newLatLngZoom(LatLng(pts.first.lat, pts.first.lng), 12.5),
      );
      return;
    }
    var sw = LatLng(pts.first.lat, pts.first.lng);
    var ne = sw;
    for (final p in pts) {
      sw = LatLng(math.min(sw.latitude, p.lat), math.min(sw.longitude, p.lng));
      ne = LatLng(math.max(ne.latitude, p.lat), math.max(ne.longitude, p.lng));
    }
    _map!.moveCamera(
      CameraUpdate.newLatLngBounds(LatLngBounds(southwest: sw, northeast: ne), 52),
    );
  }

  @override
  Widget build(BuildContext context) {
    final text = Theme.of(context).textTheme;
    final pts = _selectedDayIndex == null
        ? _pointsForWholeTrip()
        : _pointsForDay(_selectedDayIndex!);
    final gmaps = _gmapsUrl(pts);

    final markers = <Marker>{
      for (var i = 0; i < pts.length; i++)
        Marker(
          markerId: MarkerId(pts[i].id),
          position: LatLng(pts[i].lat, pts[i].lng),
          icon: BitmapDescriptor.defaultMarkerWithHue(
            pts[i].isSegmentHub
                ? BitmapDescriptor.hueAzure
                : BitmapDescriptor.hueRose,
          ),
          infoWindow: InfoWindow(
            title: _selectedDayIndex == null ? '${i + 1}. ${pts[i].title}' : pts[i].title,
            snippet: pts[i].subtitle,
          ),
        ),
    };

    final polylines = <Polyline>{
      if (pts.length >= 2)
        Polyline(
          polylineId: const PolylineId('trip_route'),
          points: [for (final p in pts) LatLng(p.lat, p.lng)],
          color: SpottoColors.primary,
          width: 4,
          patterns: _selectedDayIndex == null
              ? [PatternItem.dash(18), PatternItem.gap(10)]
              : const [],
        ),
    };

    return Column(
      children: [
        // Scope pills: Whole trip + Day 1..N
        SizedBox(
          height: 44,
          child: ListView(
            scrollDirection: Axis.horizontal,
            padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 6),
            children: [
              _scopeChip(
                label: 'Whole trip',
                selected: _selectedDayIndex == null,
                onTap: () {
                  setState(() => _selectedDayIndex = null);
                  WidgetsBinding.instance.addPostFrameCallback((_) => _fitCamera());
                },
              ),
              for (var i = 0; i < widget.trip.days.length; i++) ...[
                const SizedBox(width: 8),
                _scopeChip(
                  label: 'Day ${i + 1}${widget.trip.effectiveLocation(i) != null ? ' · ${widget.trip.effectiveLocation(i)}' : ''}',
                  selected: _selectedDayIndex == i,
                  onTap: () {
                    setState(() => _selectedDayIndex = i);
                    WidgetsBinding.instance.addPostFrameCallback((_) => _fitCamera());
                  },
                ),
              ],
            ],
          ),
        ),
        Expanded(
          child: Padding(
            padding: const EdgeInsets.fromLTRB(16, 4, 16, 12),
            child: ClipRRect(
              borderRadius: BorderRadius.circular(20),
              child: Stack(
                children: [
                  GoogleMap(
                    initialCameraPosition: CameraPosition(
                      target: pts.isNotEmpty
                          ? LatLng(pts.first.lat, pts.first.lng)
                          : _sriLankaCenter,
                      zoom: pts.isNotEmpty ? 9.0 : 7.2,
                    ),
                    markers: markers,
                    polylines: polylines,
                    zoomControlsEnabled: false,
                    mapToolbarEnabled: false,
                    myLocationButtonEnabled: false,
                    compassEnabled: false,
                    onMapCreated: (c) {
                      _map = c;
                      Future.delayed(const Duration(milliseconds: 250), _fitCamera);
                    },
                  ),
                  if (pts.isEmpty)
                    Center(
                      child: Container(
                        margin: const EdgeInsets.all(24),
                        padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 12),
                        decoration: BoxDecoration(
                          color: Colors.white.withValues(alpha: 0.94),
                          borderRadius: BorderRadius.circular(14),
                          border: Border.all(color: SpottoColors.line),
                        ),
                        child: Text(
                          'Add area segments or stops to see your route on the map.',
                          textAlign: TextAlign.center,
                          style: text.bodySmall?.copyWith(color: SpottoColors.muted),
                        ),
                      ),
                    ),
                ],
              ),
            ),
          ),
        ),
        // Bottom route card + Open in Google Maps
        Container(
          margin: const EdgeInsets.fromLTRB(16, 0, 16, 12),
          padding: const EdgeInsets.all(14),
          decoration: BoxDecoration(
            color: Colors.white,
            borderRadius: BorderRadius.circular(18),
            border: Border.all(color: SpottoColors.line),
          ),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            mainAxisSize: MainAxisSize.min,
            children: [
              Row(
                children: [
                  Expanded(
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Text(
                          _selectedDayIndex == null
                              ? 'Island route · ${widget.trip.segments.isNotEmpty ? '${widget.trip.segments.length} areas' : '${widget.trip.days.length} days'}'
                              : 'Day ${_selectedDayIndex! + 1} route',
                          style: text.titleSmall?.copyWith(fontWeight: FontWeight.w800),
                        ),
                        const SizedBox(height: 2),
                        Text(
                          pts.isEmpty
                              ? 'No mapped stops yet'
                              : '${pts.length} ${pts.length == 1 ? 'point' : 'points'} plotted',
                          style: text.bodySmall?.copyWith(color: SpottoColors.muted),
                        ),
                      ],
                    ),
                  ),
                  if (gmaps != null)
                    FilledButton.icon(
                      onPressed: () => launchUrl(
                        Uri.parse(gmaps),
                        mode: LaunchMode.externalApplication,
                      ),
                      icon: const Icon(Icons.directions_rounded, size: 18),
                      label: const Text('Open in Google Maps'),
                      style: FilledButton.styleFrom(
                        backgroundColor: SpottoColors.primary,
                        foregroundColor: Colors.white,
                        padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 10),
                        textStyle: const TextStyle(fontSize: 12.5, fontWeight: FontWeight.w700),
                      ),
                    ),
                ],
              ),
              if (pts.isNotEmpty) ...[
                const SizedBox(height: 10),
                SizedBox(
                  height: 30,
                  child: ListView.separated(
                    scrollDirection: Axis.horizontal,
                    itemCount: pts.length,
                    separatorBuilder: (_, _) => const Padding(
                      padding: EdgeInsets.symmetric(horizontal: 4),
                      child: Icon(Icons.arrow_forward_rounded, size: 14, color: SpottoColors.muted),
                    ),
                    itemBuilder: (_, i) => Container(
                      padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 5),
                      decoration: BoxDecoration(
                        color: SpottoColors.sand,
                        borderRadius: BorderRadius.circular(10),
                      ),
                      child: Text(
                        pts[i].title,
                        style: text.labelSmall?.copyWith(
                          color: SpottoColors.ink,
                          fontWeight: FontWeight.w600,
                        ),
                      ),
                    ),
                  ),
                ),
              ],
            ],
          ),
        ),
      ],
    );
  }

  Widget _scopeChip({
    required String label,
    required bool selected,
    required VoidCallback onTap,
  }) {
    return GestureDetector(
      onTap: onTap,
      child: Container(
        padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 6),
        decoration: BoxDecoration(
          color: selected ? SpottoColors.primary : Colors.white,
          borderRadius: BorderRadius.circular(999),
          border: Border.all(color: selected ? SpottoColors.primary : SpottoColors.line),
        ),
        child: Text(
          label,
          style: TextStyle(
            fontSize: 12,
            fontWeight: FontWeight.w700,
            color: selected ? Colors.white : SpottoColors.ink,
          ),
        ),
      ),
    );
  }
}
