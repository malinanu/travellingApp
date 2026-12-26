// Audio guide proximity prompt: matching by catalog place, the closed-app
// regions, the admin's limits, the cooldown, and the switches it obeys.

import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_secure_storage/flutter_secure_storage.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'package:spotto/core/audio/guide_proximity.dart';
import 'package:spotto/core/location/nearby_alerts.dart';
import 'package:spotto/core/remote_config/remote_app_config.dart';
import 'package:spotto/core/storage/local_store.dart';
import 'package:spotto/data/models/content.dart';
import 'package:spotto/data/repositories/nearby_alerts_repository.dart';
import 'package:spotto/data/repositories/repositories.dart';

// Galle Fort guide listed with ids only (as GET /content returns it).
const _galle = ContentItem(
  id: 'g_galle',
  kind: ContentKind.audio,
  title: 'Galle Fort Audio Walk',
  placeIds: ['plc_lighthouse', 'plc_unknown'],
);
const _kandy = ContentItem(
  id: 'g_kandy',
  kind: ContentKind.audio,
  title: 'Kandy Lake Walk',
  regionName: 'Kandy',
  regionLat: 7.2936,
  regionLng: 80.6413,
);
const _blog = ContentItem(id: 'b1', kind: ContentKind.blog, title: 'Cafes', placeIds: ['plc_lighthouse']);
const Map<String, GuidePlaceCoord> _coords = {
  'plc_lighthouse': (name: 'Galle Fort', lat: 6.0246, lng: 80.2194),
};

class _Config extends RemoteAppConfigNotifier {
  _Config(this.cfg);
  final RemoteAppConfig cfg;
  @override
  RemoteAppConfig build() => cfg;
}

class _Nearby extends NearbyAlertsNotifier {
  _Nearby(this.enabled);
  final bool enabled;
  @override
  NearbyAlertsState build() => NearbyAlertsState(enabled: enabled);
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  group('findNearestAudioGuide', () {
    test('locates list guides through the place catalog and names the place', () {
      final m = findNearestAudioGuide(lat: 6.0252, lng: 80.2194, items: const [_blog, _kandy, _galle], placeCoords: _coords);
      expect(m?.item.id, 'g_galle');
      expect(m!.atName, 'Galle Fort');
      expect(m.distanceMeters, lessThan(100));
    });

    test('follows the radius it is given', () {
      // ~670 m from the lighthouse.
      expect(findNearestAudioGuide(lat: 6.0306, lng: 80.2194, items: const [_galle], placeCoords: _coords), isNull);
      expect(
        findNearestAudioGuide(lat: 6.0306, lng: 80.2194, items: const [_galle], placeCoords: _coords, placeRadiusMeters: 1000),
        isNotNull,
      );
    });

    test('falls back to the region centre with the region name', () {
      final m = findNearestAudioGuide(lat: 7.2940, lng: 80.6413, items: const [_kandy]);
      expect(m?.atName, 'Kandy');
    });
  });

  group('guideSpotsToWatch', () {
    test('one region per guide, nearest first, capped, with the admin radius and story id', () {
      final spots = guideSpotsToWatch(
        items: const [_kandy, _blog, _galle],
        placeCoords: _coords,
        lat: 6.03,
        lng: 80.22,
        max: 1,
        placeRadiusMeters: 250,
      );
      expect(spots, hasLength(1));
      final s = spots.single;
      expect(s.id, 'guide_g_galle');
      expect(s.kind, kGuideSpotKind);
      expect(s.storyId, 'g_galle');
      expect(s.radiusMeters, 250);
      expect(nearbyGeofence(s).radiusMeters, 250);
      expect(nearbyAlertText(s), ('🎧 You\'re at Galle Fort', 'Play Galle Fort Audio Walk?'));
    });

    test('guides without a location are skipped; region guides use the region radius', () {
      const nowhere = ContentItem(id: 'g_x', kind: ContentKind.audio, title: 'X', placeIds: ['plc_unknown']);
      final spots = guideSpotsToWatch(items: const [nowhere, _kandy], max: 5, regionRadiusMeters: 900);
      expect(spots.map((s) => s.id), ['guide_g_kandy']);
      expect(spots.single.radiusMeters, 900);
    });

    test('a guide region survives the background isolate round trip', () {
      final s = guideSpotsToWatch(items: const [_galle], placeCoords: _coords, max: 1).single;
      final back = NearbySpot.fromJson(s.toJson());
      expect(back.storyId, 'g_galle');
      expect(back.radiusMeters, 300);
      // Saved places keep their kind's radius.
      expect(nearbyGeofence(NearbySpot.fromJson(const {'id': 'a', 'kind': 'eat', 'lat': 1, 'lng': 2})).radiusMeters, 250);
    });
  });

  test('GuideProximityConfig reads admin values and ignores out-of-range ones', () {
    final c = GuideProximityConfig.fromJson(const {'placeRadiusMeters': 150, 'regionRadiusMeters': 99999, 'maxWatched': 3, 'cooldownHours': 6});
    expect(c.placeRadiusMeters, 150);
    expect(c.regionRadiusMeters, 800);
    expect(c.maxWatched, 3);
    expect(c.cooldown, const Duration(hours: 6));
    final cfg = RemoteAppConfig.fromJson(RemoteAppConfig(guideProximity: c).toCacheJson());
    expect(cfg.guideProximity.cooldown, const Duration(hours: 6));
  });

  test('quietGuideIds keeps a guide quiet for the cooldown only', () {
    final t0 = DateTime(2026, 12, 26, 9);
    final h = {'g1': t0.millisecondsSinceEpoch};
    expect(quietGuideIds(h, const Duration(hours: 24), t0.add(const Duration(hours: 23))), {'g1'});
    expect(quietGuideIds(h, const Duration(hours: 24), t0.add(const Duration(hours: 25))), isEmpty);
  });

  group('nearbyAudioGuideProvider', () {
    late LocalStore store;
    setUp(() async {
      SharedPreferences.setMockInitialValues({});
      store = LocalStore(await SharedPreferences.getInstance(), const FlutterSecureStorage(), null);
    });

    ProviderContainer make({required bool nearbyOn, bool flagOn = true, LatLngAt? pos = (lat: 6.0250, lng: 80.2194)}) {
      final c = ProviderContainer(overrides: [
        localStoreProvider.overrideWithValue(store),
        remoteAppConfigProvider.overrideWith(() => _Config(RemoteAppConfig(flags: {AppFlags.guideProximity: flagOn}))),
        nearbyAlertsProvider.overrideWith(() => _Nearby(nearbyOn)),
        guidePositionReaderProvider.overrideWithValue(() async => pos),
        audioGuidesFeedProvider.overrideWith((ref) async => const [_galle, _kandy]),
        guidePlaceCoordsProvider.overrideWithValue(_coords),
      ]);
      addTearDown(c.dispose);
      return c;
    }

    Future<NearbyGuideMatch?> settle(ProviderContainer c) async {
      final sub = c.listen(nearbyAudioGuideProvider, (_, _) {});
      addTearDown(sub.close);
      await c.read(audioGuidesFeedProvider.future);
      for (var i = 0; i < 5; i++) {
        await Future<void>.delayed(Duration.zero);
      }
      return c.read(nearbyAudioGuideProvider);
    }

    test('offers the guide when Nearby alerts are on', () async {
      final c = make(nearbyOn: true);
      expect((await settle(c))?.atName, 'Galle Fort');
    });

    test('stays quiet, without reading location, when Nearby alerts are off', () async {
      final c = make(nearbyOn: false);
      expect(await settle(c), isNull);
      expect(c.read(guidePositionProvider), isNull);
    });

    test('stays quiet when the admin switches it off', () async {
      expect(await settle(make(nearbyOn: true, flagOn: false)), isNull);
    });

    test('stays quiet without a real position (no permission)', () async {
      expect(await settle(make(nearbyOn: true, pos: null)), isNull);
    });

    test('a dismissed guide stays quiet across restarts', () async {
      final c = make(nearbyOn: true);
      expect(await settle(c), isNotNull);
      await c.read(guidePromptHistoryProvider.notifier).dismiss('g_galle');
      expect(c.read(nearbyAudioGuideProvider), isNull);
      // A new app start reads the same phone storage.
      expect(await settle(make(nearbyOn: true)), isNull);
    });
  });
}
