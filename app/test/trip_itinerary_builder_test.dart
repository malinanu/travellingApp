// Trip itinerary builder: organise places into days. Dragging a stop to
// any day (hold it over a day arrow to turn the page, then drop it among
// that day's stops or on "Add a stop"), removing a day, adding a saved
// place to the day shown, and trip edits made offline reaching the server
// on the next start.

import 'dart:convert';

import 'package:dio/dio.dart';
import 'package:flutter/gestures.dart' show kLongPressTimeout;
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'package:spotto/core/api/api_client.dart';
import 'package:spotto/core/storage/local_store.dart';
import 'package:spotto/data/catalog/trip_catalog.dart';
import 'package:spotto/data/models/models.dart';
import 'package:spotto/data/repositories/repositories.dart';
import 'package:spotto/features/traveller/trip/trip_screen.dart';
import 'package:spotto/features/traveller/trip/widgets/stop_drag.dart';

void _mockSecureStorage({bool signedIn = false}) {
  const channel = MethodChannel('plugins.it_nomads.com/flutter_secure_storage');
  TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger.setMockMethodCallHandler(channel, (call) async {
    switch (call.method) {
      case 'read':
        return signedIn && call.arguments['key'] == StoreKeys.token ? 'token' : null;
      case 'readAll':
        return <String, String>{};
      case 'containsKey':
        return false;
      default:
        return null;
    }
  });
}

Future<LocalStore> _store([Map<String, Object> saved = const {}, bool signedIn = false]) async {
  SharedPreferences.setMockInitialValues(saved);
  _mockSecureStorage(signedIn: signedIn);
  return LocalStore.init();
}

TripStop _stop(String id, String name, int time) =>
    TripStop(id: id, placeId: '', time: time, by: 'me', custom: CustomStopInfo(name: name));

Trip _trip({List<TripSegment> segments = const []}) => Trip(
  name: 'South coast',
  code: 'TRP-ABC',
  startDate: '2027-02-10',
  collaborators: const [],
  segments: segments,
  days: [
    TripDay(id: 'd0', stops: [_stop('a', 'Galle Fort', 9 * 60), _stop('b', 'Jungle Beach', 13 * 60)]),
    TripDay(id: 'd1', stops: [_stop('c', 'Mirissa Bay', 10 * 60), _stop('d', 'Coconut Hill', 17 * 60)]),
    const TripDay(id: 'd2', stops: []),
  ],
);

/// No /places or location lookups in the widget test.
class _NoPlaces extends PlacesNotifier {
  @override
  List<Place> build() => const [];
}

List<String> _ids(TripDay d) => [for (final s in d.stops) s.id];

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  group('days', () {
    test('removing a day drops its stops, moves the later days up and keeps one day', () async {
      final store = await _store({StoreKeys.trip: jsonEncode(_trip().toJson())});
      final c = ProviderContainer(overrides: [localStoreProvider.overrideWithValue(store)]);
      addTearDown(c.dispose);
      final n = c.read(tripProvider.notifier);
      n.removeDay(1);
      var t = c.read(tripProvider);
      expect([for (final d in t.days) d.id], ['d0', 'd2']);
      expect(_ids(t.days[0]), ['a', 'b']);
      n.removeDay(5); // out of range: nothing
      n.removeDay(0);
      n.removeDay(0); // the last day stays
      t = c.read(tripProvider);
      expect([for (final d in t.days) d.id], ['d2']);
      // Saved on the device straight away.
      expect((store.getJson(StoreKeys.trip)!['days'] as List).length, 1);
    });

    test('area segments follow a removed day', () {
      const segs = [
        TripSegment(id: 'col', location: 'Colombo', startDay: 1, endDay: 2),
        TripSegment(id: 'gal', location: 'Galle', startDay: 3, endDay: 3),
        TripSegment(id: 'ell', location: 'Ella', startDay: 4, endDay: 6),
      ];
      String show(List<TripSegment> l) => [for (final s in l) '${s.id}:${s.startDay}-${s.endDay}'].join(' ');
      expect(show(segmentsWithoutDay(segs, 2)), 'col:1-2 ell:3-5'); // Galle's only day
      expect(show(segmentsWithoutDay(segs, 0)), 'col:1-1 gal:2-2 ell:3-5');
      expect(show(segmentsWithoutDay(segs, 4)), 'col:1-2 gal:3-3 ell:4-5');
    });

    test('a stop moved to another day keeps a time on that day\'s clock', () async {
      final trip = Trip(
        name: 'T',
        code: 'TRP-X',
        startDate: '2027-02-10',
        collaborators: const [],
        days: [
          TripDay(id: 'd0', stops: [_stop('a', 'A', 600)]),
          TripDay(id: 'd1', stops: [_stop('b', 'B', 20)]),
        ],
      );
      final store = await _store({StoreKeys.trip: jsonEncode(trip.toJson())});
      final c = ProviderContainer(overrides: [localStoreProvider.overrideWithValue(store)]);
      addTearDown(c.dispose);
      c.read(tripProvider.notifier).moveStopBetweenDays(0, 0, 1, 0);
      final moved = c.read(tripProvider).days[1].stops.first;
      expect(moved.id, 'a');
      expect(moved.time, 0);
      expect(tripStopLocation(c.read(tripProvider), 'a'), (day: 1, index: 0));
      expect(tripStopLocation(c.read(tripProvider), 'nope'), isNull);
    });
  });

  group('offline', () {
    test('edits made offline are sent first on the next start', () async {
      final store = await _store({StoreKeys.trip: jsonEncode(_trip().toJson())}, true);
      final calls = <String>[];
      var online = false;
      final api = ApiClient(store);
      api.dio.interceptors.add(
        InterceptorsWrapper(
          onRequest: (o, h) {
            if (o.path == '/me/trip') {
              calls.add('${o.method} ${o.path}');
              if (online) {
                h.resolve(Response(requestOptions: o, statusCode: 200, data: o.method == 'PUT' ? o.data : null));
                return;
              }
            }
            h.reject(DioException(requestOptions: o, message: 'offline (test)'));
          },
        ),
      );
      ProviderContainer start() {
        final c = ProviderContainer(
          overrides: [localStoreProvider.overrideWithValue(store), apiProvider.overrideWithValue(api)],
        );
        addTearDown(c.dispose);
        return c;
      }

      final first = start();
      first.read(tripProvider);
      await Future<void>.delayed(const Duration(milliseconds: 50));
      first.read(tripProvider.notifier).removeDay(2);
      await Future<void>.delayed(const Duration(milliseconds: 1000));
      expect(store.getBool(StoreKeys.tripPushPending), isTrue);
      first.dispose();

      // Next app start, online: the device copy goes up before any read.
      online = true;
      calls.clear();
      final second = start();
      expect(second.read(tripProvider).days, hasLength(2));
      await Future<void>.delayed(const Duration(milliseconds: 100));
      expect(calls, ['PUT /me/trip']);
      expect(store.getBool(StoreKeys.tripPushPending), isFalse);
    });
  });

  group('Trip tab day view', () {
    Future<ProviderContainer> pumpDay(WidgetTester tester, {Map<String, Object> extra = const {}}) async {
      final store = await _store({StoreKeys.trip: jsonEncode(_trip().toJson()), ...extra});
      await tester.binding.setSurfaceSize(const Size(1000, 1800));
      addTearDown(() => tester.binding.setSurfaceSize(null));
      final c = ProviderContainer(
        overrides: [localStoreProvider.overrideWithValue(store), placesProvider.overrideWith(_NoPlaces.new)],
      );
      addTearDown(c.dispose);
      c.read(tripFocusDayProvider.notifier).focus(0);
      await tester.pumpWidget(
        UncontrolledProviderScope(
          container: c,
          child: const MaterialApp(home: Scaffold(body: TripScreen())),
        ),
      );
      await tester.pumpAndSettle();
      return c;
    }

    Future<TestGesture> pickUp(WidgetTester tester, String name) async {
      final g = await tester.startGesture(tester.getCenter(find.text(name).first));
      await tester.pump(kLongPressTimeout + const Duration(milliseconds: 100));
      return g;
    }

    testWidgets('carry a stop over the next-day arrow and drop it between that day\'s stops', (tester) async {
      final c = await pumpDay(tester);
      expect(find.text('Galle Fort'), findsOneWidget);

      final g = await pickUp(tester, 'Galle Fort');
      await g.moveTo(tester.getCenter(find.byKey(const ValueKey('trip-next-day'))));
      await tester.pump();
      await tester.pump(kDayArrowSpringDelay + const Duration(milliseconds: 50));
      await tester.pump();
      // Day 2 is shown now, with the stop still being dragged.
      expect(find.text('Mirissa Bay'), findsOneWidget);
      await g.moveTo(tester.getCenter(find.text('Coconut Hill')));
      await tester.pump();
      await g.up();
      await tester.pumpAndSettle();

      final t = c.read(tripProvider);
      expect(_ids(t.days[0]), ['b']);
      expect(_ids(t.days[1]), ['c', 'a', 'd']);
      // It got a time between its neighbours.
      final a = t.days[1].stops[1];
      expect(a.time, greaterThan(10 * 60));
      expect(a.time, lessThan(17 * 60));
    });

    testWidgets('dropped on the arrow without waiting: the end of the next day', (tester) async {
      final c = await pumpDay(tester);
      final g = await pickUp(tester, 'Jungle Beach');
      await g.moveTo(tester.getCenter(find.byKey(const ValueKey('trip-next-day'))));
      await tester.pump();
      await g.up();
      await tester.pumpAndSettle();
      expect(_ids(c.read(tripProvider).days[1]), ['c', 'd', 'b']);
      expect(find.text('Moved to Day 2'), findsOneWidget);
    });

    testWidgets('carried two days on and dropped on the arrow: the day shown', (tester) async {
      final c = await pumpDay(tester);
      final g = await pickUp(tester, 'Galle Fort');
      await g.moveTo(tester.getCenter(find.byKey(const ValueKey('trip-next-day'))));
      await tester.pump();
      await tester.pump(kDayArrowSpringDelay + const Duration(milliseconds: 50));
      await tester.pump(kDayArrowSpringDelay + const Duration(milliseconds: 50));
      await tester.pump();
      await g.up();
      await tester.pumpAndSettle();
      expect(_ids(c.read(tripProvider).days[2]), ['a'], reason: 'Day 3 was shown, and has no stops');
    });

    testWidgets('dropped on "Add a stop": the end of the day', (tester) async {
      final c = await pumpDay(tester);
      final g = await pickUp(tester, 'Galle Fort');
      await g.moveTo(tester.getCenter(find.byKey(const ValueKey('trip-add-stop'))));
      await tester.pump();
      await g.up();
      await tester.pumpAndSettle();
      final day = c.read(tripProvider).days[0];
      expect(_ids(day), ['b', 'a']);
      // The day's time slots stay in order.
      expect(day.stops.map((s) => s.time).toList(), [9 * 60, 13 * 60]);
    });

    testWidgets('remove a day from the day menu, after a confirm when it has stops', (tester) async {
      final c = await pumpDay(tester);
      await tester.tap(find.byKey(const ValueKey('trip-day-menu')));
      await tester.pumpAndSettle();
      expect(find.text('Skip day'), findsOneWidget);
      await tester.tap(find.text('Remove day'));
      await tester.pumpAndSettle();
      expect(find.text('Remove Day 1?'), findsOneWidget);
      await tester.tap(find.byKey(const ValueKey('trip-remove-day-confirm')));
      await tester.pumpAndSettle();
      final t = c.read(tripProvider);
      expect([for (final d in t.days) d.id], ['d1', 'd2']);
      // The old Day 2 is Day 1 now, and shown.
      expect(find.text('Mirissa Bay'), findsOneWidget);
    });

    testWidgets('the day menu still skips a day', (tester) async {
      final c = await pumpDay(tester);
      await tester.tap(find.byKey(const ValueKey('trip-day-menu')));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Skip day'));
      await tester.pumpAndSettle();
      expect(c.read(tripProvider).days[0].skipped, isTrue);
    });

    testWidgets('"Add a stop" lists saved places and adds one to the day shown', (tester) async {
      final c = await pumpDay(
        tester,
        extra: {
          StoreKeys.savedPlaces: jsonEncode([
            {
              'id': 'sv1',
              'geoPlaceId': 'gp1',
              'createdAt': '2026-12-20T10:00:00Z',
              'geoPlace': {'id': 'gp1', 'name': 'Secret Beach', 'lat': 5.94, 'lng': 80.45, 'kind': 'see', 'city': 'Mirissa'},
            },
            {
              'id': 'sv2',
              'geoPlaceId': 'gp2',
              'createdAt': '2026-12-20T10:00:00Z',
              'geoPlace': {'id': 'gp2', 'name': 'Galle Fort', 'lat': 6.03, 'lng': 80.22, 'kind': 'see', 'city': 'Galle'},
            },
          ]),
        },
      );
      await tester.tap(find.text('Add a stop'));
      await tester.pumpAndSettle();
      expect(find.text('YOUR SAVED PLACES'), findsOneWidget);
      expect(find.byKey(const ValueKey('add-saved-sv1')), findsOneWidget);
      // Already on this day: not offered again.
      expect(find.byKey(const ValueKey('add-saved-sv2')), findsNothing);
      await tester.tap(find.byKey(const ValueKey('add-saved-sv1')));
      await tester.pumpAndSettle();
      final day = c.read(tripProvider).days[0];
      final added = day.stops.firstWhere((s) => s.custom?.name == 'Secret Beach');
      expect(added.custom!.lat, 5.94);
      expect(added.custom!.lng, 80.45);
    });
  });
}
