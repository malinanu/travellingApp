import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'package:spotto/core/storage/local_store.dart';
import 'package:spotto/data/catalog/trip_catalog.dart';
import 'package:spotto/data/repositories/repositories.dart';

void _mockSecureStorage() {
  const channel = MethodChannel('plugins.it_nomads.com/flutter_secure_storage');
  TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
      .setMockMethodCallHandler(channel, (call) async {
    switch (call.method) {
      case 'read':
        return null;
      case 'readAll':
        return <String, String>{};
      case 'containsKey':
        return false;
      default:
        return null;
    }
  });
}

Future<ProviderContainer> _makeContainer() async {
  SharedPreferences.setMockInitialValues({});
  _mockSecureStorage();
  final store = await LocalStore.init();
  final container = ProviderContainer(overrides: [
    localStoreProvider.overrideWithValue(store),
  ]);
  addTearDown(container.dispose);
  return container;
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  group('TripSegment model & effective location fallback', () {
    test('TripSegment JSON round-trip preserves fields', () {
      const seg = TripSegment(
        id: 'seg_1',
        location: 'Colombo',
        regionId: 'colombo',
        startDay: 1,
        endDay: 3,
      );
      final trip = Trip(
        name: 'Island Loop',
        code: 'TRP-SEG',
        startDate: '2026-12-10',
        collaborators: const ['me'],
        days: List.generate(7, (i) => TripDay(id: 'd$i', stops: const [])),
        segments: const [
          seg,
          TripSegment(
            id: 'seg_2',
            location: 'Galle',
            regionId: 'galle',
            startDay: 4,
            endDay: 7,
          ),
        ],
      );

      final decoded = Trip.fromJson(trip.toJson());
      expect(decoded.segments, hasLength(2));
      expect(decoded.segments[0].id, 'seg_1');
      expect(decoded.segments[0].location, 'Colombo');
      expect(decoded.segments[0].regionId, 'colombo');
      expect(decoded.segments[0].startDay, 1);
      expect(decoded.segments[0].endDay, 3);
      expect(decoded.segments[1].location, 'Galle');
      expect(decoded.segments[1].startDay, 4);
      expect(decoded.segments[1].endDay, 7);
    });

    test('effectiveLocation and effectiveRegionId prefer segment and fall back to day', () {
      const trip = Trip(
        name: 'Fallback Test',
        code: 'TRP-FBK',
        startDate: '2026-12-10',
        collaborators: ['me'],
        days: [
          TripDay(id: 'd0', stops: [], location: 'Negombo', regionId: 'negombo'),
          TripDay(id: 'd1', stops: [], location: 'Kandy', regionId: 'kandy'),
          TripDay(id: 'd2', stops: []),
        ],
        segments: [
          TripSegment(
            id: 'seg_1',
            location: 'Colombo',
            regionId: 'colombo',
            startDay: 1,
            endDay: 1,
          ),
        ],
      );

      expect(trip.effectiveLocation(0), 'Colombo');
      expect(trip.effectiveRegionId(0), 'colombo');
      expect(trip.effectiveLocation(1), 'Kandy');
      expect(trip.effectiveRegionId(1), 'kandy');
      expect(trip.effectiveLocation(2), isNull);
      expect(trip.effectiveRegionId(2), isNull);
    });

    test('tripRegionCoords resolves known Sri Lanka regions', () {
      expect(tripRegionCoords('colombo', null), isNotNull);
      expect(tripRegionCoords(null, 'Galle'), isNotNull);
      expect(tripRegionCoords('unknown-id', 'Nowhere'), isNull);
    });
  });

  group('TripNotifier area segment management', () {
    test('upsertAreaSegment resolves overlaps, syncs days, and removeAreaSegment cleans up', () async {
      final container = await _makeContainer();
      final notifier = container.read(tripProvider.notifier);

      // Ensure we have at least 7 days.
      while (container.read(tripProvider).days.length < 7) {
        notifier.addDay();
      }

      notifier.upsertAreaSegment(
        id: 'seg_col',
        location: 'Colombo',
        regionId: 'colombo',
        startDay: 1,
        endDay: 3,
      );
      notifier.upsertAreaSegment(
        id: 'seg_gal',
        location: 'Galle',
        regionId: 'galle',
        startDay: 4,
        endDay: 7,
      );

      var trip = container.read(tripProvider);
      expect(trip.segments, hasLength(2));
      expect(trip.effectiveLocation(0), 'Colombo');
      expect(trip.effectiveLocation(2), 'Colombo');
      expect(trip.effectiveLocation(3), 'Galle');
      expect(trip.effectiveLocation(6), 'Galle');
      expect(trip.days[0].location, 'Colombo');
      expect(trip.days[4].regionId, 'galle');

      // Overlapping segment on days 3-5 trims Colombo to 1-2 and Galle to 6-7.
      notifier.upsertAreaSegment(
        id: 'seg_ell',
        location: 'Ella',
        regionId: 'ella',
        startDay: 3,
        endDay: 5,
      );

      trip = container.read(tripProvider);
      expect(trip.segments, hasLength(3));
      expect(trip.segments[0].startDay, 1);
      expect(trip.segments[0].endDay, 2);
      expect(trip.segments[1].location, 'Ella');
      expect(trip.segments[1].startDay, 3);
      expect(trip.segments[1].endDay, 5);
      expect(trip.segments[2].startDay, 6);
      expect(trip.segments[2].endDay, 7);

      notifier.removeAreaSegment('seg_ell');
      trip = container.read(tripProvider);
      expect(trip.segments.any((s) => s.id == 'seg_ell'), isFalse);
      expect(trip.days[2].location, isNull);
    });
  });
}
