// "You're at Galle Fort — play the audio guide?"
//
// Two halves, both behind the traveller's Nearby alerts switch (Profile >
// Privacy) and the admin's guide_proximity feature switch:
//  - App open: a dismissible banner in the traveller shell, from a
//    foreground-only position check (on resume and every few minutes while
//    the app is on screen). It never asks for location permission.
//  - App closed: the nearest guides join the saved places the phone already
//    watches with its own region monitoring (core/location/nearby_alerts.dart,
//    data/repositories/nearby_alerts_repository.dart), so no new kind of
//    background location is used.
// The matching runs on the phone; the location isn't sent anywhere.

import 'dart:async';
import 'dart:math' as math;

import 'package:flutter/foundation.dart';
import 'package:flutter/widgets.dart' show AppLifecycleListener;
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:geolocator/geolocator.dart';

import '../../data/models/content.dart';
import '../../data/repositories/nearby_alerts_repository.dart';
import '../../data/repositories/repositories.dart';
import '../location/nearby_alerts.dart';
import '../remote_config/remote_app_config.dart';
import 'package:spotto/core/api/api_error.dart';

/// A located place of a guide, by catalog place id.
typedef GuidePlaceCoord = ({String name, double lat, double lng});

class NearbyGuideMatch {
  final ContentItem item;
  final double distanceMeters;

  /// What the traveller is at: the guide's place, else its region.
  final String placeName;

  const NearbyGuideMatch({
    required this.item,
    required this.distanceMeters,
    this.placeName = '',
  });

  /// "Galle Fort", falling back to the guide's own title.
  String get atName => placeName.isNotEmpty ? placeName : item.title;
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

/// The located places of [item]: its own (single-post responses carry
/// them) plus its placeIds found in [placeCoords] (list responses only
/// carry ids).
List<GuidePlaceCoord> _guidePlaces(ContentItem item, Map<String, GuidePlaceCoord> placeCoords) {
  final out = <GuidePlaceCoord>[];
  final seen = <String>{};
  for (final p in item.places) {
    if (p.lat == 0 && p.lng == 0) continue;
    seen.add(p.id);
    out.add((name: p.name, lat: p.lat, lng: p.lng));
  }
  for (final id in item.placeIds) {
    if (!seen.add(id)) continue;
    final c = placeCoords[id];
    if (c == null || (c.lat == 0 && c.lng == 0)) continue;
    out.add(c);
  }
  return out;
}

/// Pure matcher so proximity logic is easy to unit-test without GPS hardware.
NearbyGuideMatch? findNearestAudioGuide({
  required double lat,
  required double lng,
  required List<ContentItem> items,
  Set<String> dismissedIds = const {},
  double placeRadiusMeters = 300,
  double regionRadiusMeters = 800,
  Map<String, GuidePlaceCoord> placeCoords = const {},
}) {
  NearbyGuideMatch? best;
  for (final item in items) {
    if (item.kind != ContentKind.audio) continue;
    if (dismissedIds.contains(item.id)) continue;

    double? minDist;
    var name = '';
    for (final p in _guidePlaces(item, placeCoords)) {
      final d = haversineMeters(lat, lng, p.lat, p.lng);
      if (d <= placeRadiusMeters && (minDist == null || d < minDist)) {
        minDist = d;
        name = p.name;
      }
    }
    if (minDist == null && item.regionLat != null && item.regionLng != null) {
      final d = haversineMeters(lat, lng, item.regionLat!, item.regionLng!);
      if (d <= regionRadiusMeters) {
        minDist = d;
        name = item.regionName;
      }
    }

    if (minDist != null && (best == null || minDist < best.distanceMeters)) {
      best = NearbyGuideMatch(item: item, distanceMeters: minDist, placeName: name);
    }
  }
  return best;
}

/// Geofence id prefix for a guide.
const kGuideSpotPrefix = 'guide_';

/// The regions the phone watches for guides while the app is closed: one
/// per guide (its place nearest the traveller, else its region centre),
/// the [max] nearest first. Without a position, the first [max] guides.
List<NearbySpot> guideSpotsToWatch({
  required List<ContentItem> items,
  Map<String, GuidePlaceCoord> placeCoords = const {},
  double? lat,
  double? lng,
  required int max,
  double placeRadiusMeters = 300,
  double regionRadiusMeters = 800,
}) {
  final candidates = <(NearbySpot, double)>[];
  for (final item in items) {
    if (item.kind != ContentKind.audio) continue;
    GuidePlaceCoord? pick;
    var radius = placeRadiusMeters;
    var bestD = double.infinity;
    for (final p in _guidePlaces(item, placeCoords)) {
      final d = lat == null || lng == null ? 0.0 : haversineMeters(lat, lng, p.lat, p.lng);
      if (pick == null || d < bestD) {
        pick = p;
        bestD = d;
      }
    }
    if (pick == null && item.regionLat != null && item.regionLng != null) {
      pick = (name: item.regionName, lat: item.regionLat!, lng: item.regionLng!);
      radius = regionRadiusMeters;
      bestD = lat == null || lng == null ? 0.0 : haversineMeters(lat, lng, pick.lat, pick.lng);
    }
    if (pick == null) continue;
    candidates.add((
      NearbySpot(
        id: '$kGuideSpotPrefix${item.id}',
        name: pick.name.isNotEmpty ? pick.name : item.title,
        kind: kGuideSpotKind,
        lat: pick.lat,
        lng: pick.lng,
        source: item.title,
        storyId: item.id,
        radiusMeters: radius,
      ),
      bestD,
    ));
  }
  if (lat != null && lng != null) candidates.sort((a, b) => a.$2.compareTo(b.$2));
  return [for (final c in candidates.take(max)) c.$1];
}

// ---- providers ----

/// Published audio guides (newest 50), for matching. List responses carry
/// placeIds, which are located through the places catalog.
final audioGuidesFeedProvider = FutureProvider<List<ContentItem>>((ref) async {
  final res = await ref.read(apiProvider).dio.get('/content', queryParameters: {'type': ContentKind.audio.id, 'limit': 50});
  final data = res.data;
  final items = data is Map ? data['items'] : null;
  return [
    for (final v in items is List ? items : const [])
      if (v is Map<String, dynamic>) ContentItem.fromJson(v),
  ];
});

/// Catalog places by id, to locate a guide's placeIds.
final guidePlaceCoordsProvider = Provider<Map<String, GuidePlaceCoord>>((ref) => {
      for (final p in ref.watch(placesProvider))
        if (p.lat != 0 || p.lng != 0) p.id: (name: p.name, lat: p.lat, lng: p.lng),
    });

/// Whether guide prompts may show at all: the admin's feature switch and the
/// traveller's own Nearby alerts switch (Profile > Privacy).
final guideProximityAllowedProvider = Provider<bool>((ref) {
  if (!ref.watch(remoteAppConfigProvider).flagOn(AppFlags.guideProximity)) return false;
  return ref.watch(nearbyAlertsProvider).enabled;
});

/// Reads the phone's position for the banner without ever asking for
/// permission. Null when location isn't allowed or can't be read.
typedef GuidePositionReader = Future<LatLngAt?> Function();

Future<LatLngAt?> readGuidePosition() async {
  final override = serverDefaultLocation;
  if (override != null) return (lat: override.lat, lng: override.lng);
  try {
    final perm = await Geolocator.checkPermission();
    if (perm != LocationPermission.whileInUse && perm != LocationPermission.always) return null;
    Position? pos;
    try {
      pos = await Geolocator.getCurrentPosition(
        locationSettings: const LocationSettings(accuracy: LocationAccuracy.medium, timeLimit: Duration(seconds: 8)),
      );
    } catch (_) {
      pos = await Geolocator.getLastKnownPosition();
    }
    return pos == null ? null : (lat: pos.latitude, lng: pos.longitude);
  } catch (e) {
    logFailure('guide proximity: position', e);
    return null;
  }
}

final guidePositionReaderProvider = Provider<GuidePositionReader>((ref) => readGuidePosition);

/// How often the open app re-checks where the traveller is. Foreground
/// only: the timer stops while the app is in the background.
const kGuideForegroundRecheck = Duration(minutes: 2);

/// The traveller's position for the banner, while prompts are allowed and
/// the app is on screen.
class GuidePositionNotifier extends Notifier<LatLngAt?> {
  Timer? _timer;
  bool _reading = false;

  @override
  LatLngAt? build() {
    final allowed = ref.watch(guideProximityAllowedProvider);
    if (!allowed) return null;
    final lifecycle = AppLifecycleListener(
      onResume: () {
        _read();
        _start();
      },
      onPause: () => _timer?.cancel(),
    );
    ref.onDispose(() {
      _timer?.cancel();
      _timer = null;
      lifecycle.dispose();
    });
    _start();
    Future.microtask(_read);
    return null;
  }

  void _start() {
    _timer?.cancel();
    _timer = Timer.periodic(kGuideForegroundRecheck, (_) => _read());
  }

  Future<void> _read() async {
    if (_reading || !ref.mounted) return;
    _reading = true;
    try {
      final pos = await ref.read(guidePositionReaderProvider)();
      if (ref.mounted) state = pos;
    } finally {
      _reading = false;
    }
  }
}

final guidePositionProvider = NotifierProvider<GuidePositionNotifier, LatLngAt?>(GuidePositionNotifier.new);

const kGuidePromptHistoryKey = 'spotto_guide_prompt_history';

/// When each guide was last dismissed or opened from the banner (ms since
/// epoch), so it stays quiet for the admin's cooldown, across restarts.
class GuidePromptHistoryNotifier extends Notifier<Map<String, int>> {
  @override
  Map<String, int> build() {
    final raw = ref.read(localStoreProvider).getJson(kGuidePromptHistoryKey) ?? const {};
    return {for (final e in raw.entries) if (e.value is num) e.key: (e.value as num).toInt()};
  }

  Future<void> dismiss(String guideId, {DateTime? now}) async {
    final ms = (now ?? DateTime.now()).millisecondsSinceEpoch;
    // Drop entries older than the longest cooldown an admin can set.
    final next = {
      for (final e in state.entries)
        if (ms - e.value < const Duration(hours: 168).inMilliseconds) e.key: e.value,
      guideId: ms,
    };
    state = next;
    await ref.read(localStoreProvider).setJson(kGuidePromptHistoryKey, next);
  }
}

final guidePromptHistoryProvider =
    NotifierProvider<GuidePromptHistoryNotifier, Map<String, int>>(GuidePromptHistoryNotifier.new);

/// Guides still inside their cooldown at [now].
Set<String> quietGuideIds(Map<String, int> history, Duration cooldown, DateTime now) {
  final ms = now.millisecondsSinceEpoch;
  return {
    for (final e in history.entries)
      if (ms - e.value >= 0 && ms - e.value < cooldown.inMilliseconds) e.key,
  };
}

/// The guide to offer in the banner right now, if any.
final nearbyAudioGuideProvider = Provider<NearbyGuideMatch?>((ref) {
  if (!ref.watch(guideProximityAllowedProvider)) return null;
  final pos = ref.watch(guidePositionProvider);
  if (pos == null) return null;
  final guides = ref.watch(audioGuidesFeedProvider).value;
  if (guides == null || guides.isEmpty) return null;
  final cfg = ref.watch(remoteAppConfigProvider).guideProximity;
  return findNearestAudioGuide(
    lat: pos.lat,
    lng: pos.lng,
    items: guides,
    dismissedIds: quietGuideIds(ref.watch(guidePromptHistoryProvider), cfg.cooldown, DateTime.now()),
    placeRadiusMeters: cfg.placeRadiusMeters,
    regionRadiusMeters: cfg.regionRadiusMeters,
    placeCoords: ref.watch(guidePlaceCoordsProvider),
  );
});
