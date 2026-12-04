// Foreground proximity prompt for geotagged audio guides.
// Watches devicePositionProvider and published audio guides, surfacing a
// dismissible prompt when the traveller is near a guide's place or region.

import 'dart:math' as math;

import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_riverpod/legacy.dart';

import '../../data/models/content.dart';
import '../../data/repositories/content_repository.dart';
import '../../data/repositories/repositories.dart';

class NearbyGuideMatch {
  final ContentItem item;
  final double distanceMeters;

  const NearbyGuideMatch({
    required this.item,
    required this.distanceMeters,
  });
}

/// Haversine distance in meters between two lat/lng coordinates.
double haversineMeters(double lat1, double lng1, double lat2, double lng2) {
  const r = 6371000.0;
  final dLat = (lat2 - lat1) * math.pi / 180.0;
  final dLng = (lng2 - lng1) * math.pi / 180.0;
  final a = math.sin(dLat / 2) * math.sin(dLat / 2) +
      math.cos(lat1 * math.pi / 180.0) *
          math.cos(lat2 * math.pi / 180.0) *
          math.sin(dLng / 2) *
          math.sin(dLng / 2);
  return 2 * r * math.atan2(math.sqrt(a), math.sqrt(1 - a));
}

/// Pure matcher so proximity logic is easy to unit-test without GPS hardware.
NearbyGuideMatch? findNearestAudioGuide({
  required double lat,
  required double lng,
  required List<ContentItem> items,
  Set<String> dismissedIds = const {},
  double placeRadiusMeters = 300,
  double regionRadiusMeters = 800,
}) {
  NearbyGuideMatch? best;
  for (final item in items) {
    if (item.kind != ContentKind.audio) continue;
    if (dismissedIds.contains(item.id)) continue;

    double? minDist;
    for (final p in item.places) {
      if (p.lat == 0 && p.lng == 0) continue;
      final d = haversineMeters(lat, lng, p.lat, p.lng);
      if (d <= placeRadiusMeters && (minDist == null || d < minDist)) {
        minDist = d;
      }
    }
    if (minDist == null && item.regionLat != null && item.regionLng != null) {
      final d = haversineMeters(lat, lng, item.regionLat!, item.regionLng!);
      if (d <= regionRadiusMeters) {
        minDist = d;
      }
    }

    if (minDist != null && (best == null || minDist < best.distanceMeters)) {
      best = NearbyGuideMatch(item: item, distanceMeters: minDist);
    }
  }
  return best;
}

final dismissedProximityGuidesProvider =
    StateProvider<Set<String>>((ref) => const {});

final nearbyAudioGuideProvider = Provider<NearbyGuideMatch?>((ref) {
  final pos = ref.watch(devicePositionProvider).value?.$1;
  final stories = ref.watch(storiesFeedProvider).value;
  if (pos == null || stories == null) return null;
  final dismissed = ref.watch(dismissedProximityGuidesProvider);
  return findNearestAudioGuide(
    lat: pos.lat,
    lng: pos.lng,
    items: stories,
    dismissedIds: dismissed,
  );
});
