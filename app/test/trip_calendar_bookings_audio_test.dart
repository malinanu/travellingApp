// Trip calendar, day by day: reservations land on their trip days (cancelled
// and lapsed ones hidden, stays across every night), audio guide stories
// are stored as `audio_guide` stops, and the month grid / Trip tab show
// both apart from ordinary stops.

import 'dart:convert';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'package:spotto/core/storage/local_store.dart';
import 'package:spotto/data/catalog/trip_catalog.dart';
import 'package:spotto/data/models/models.dart';
import 'package:spotto/data/repositories/repositories.dart';
import 'package:spotto/features/traveller/trip/trip_calendar_items.dart';
import 'package:spotto/features/traveller/trip/trip_screen.dart';
import 'package:spotto/features/traveller/trip/widgets/calendar_month.dart';

void _mockSecureStorage() {
  const channel = MethodChannel('plugins.it_nomads.com/flutter_secure_storage');
  TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger.setMockMethodCallHandler(channel, (call) async {
    switch (call.method) {
      case 'readAll':
        return <String, String>{};
      case 'containsKey':
        return false;
      default:
        return null;
    }
  });
}

Future<LocalStore> _store([Map<String, Object> saved = const {}]) async {
  SharedPreferences.setMockInitialValues(saved);
  _mockSecureStorage();
  return LocalStore.init();
}

/// Local wall-clock ISO (no zone) so the test reads the same anywhere.
String _at(int y, int m, int d, [int h = 10, int min = 0]) => DateTime(y, m, d, h, min).toIso8601String();

Booking _booking(
  String id,
  String start, {
  String status = 'confirmed',
  String type = 'experience',
  String? end,
  String name = 'Surf lesson',
}) => Booking(
  id: id,
  code: 'BOOK-$id',
  vendorId: 'v1',
  serviceId: 'svc-$id',
  type: type,
  placeId: '',
  startAt: start,
  endAt: end ?? start,
  status: status,
  serviceName: name,
  vendorName: 'Weligama Surf Co',
);

Trip _trip({List<TripDay>? days}) => Trip(
  name: 'South coast',
  code: 'TRP-ABC',
  startDate: '2027-02-10',
  collaborators: const [],
  days: days ?? [for (var i = 0; i < 4; i++) TripDay(id: 'd$i', stops: const [])],
);

/// No /places or location lookups in the widget test.
class _NoPlaces extends PlacesNotifier {
  @override
  List<Place> build() => const [];
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  group('tripBookingsByDay', () {
    test('puts a reservation on the trip day it starts on', () {
      final byDay = tripBookingsByDay(_trip(), [_booking('a', _at(2027, 2, 11, 7, 30))]);
      expect(byDay.keys, [1]);
      expect(byDay[1]!.single.id, 'a');
    });

    test('hides cancelled bookings and lapsed holds, keeps awaiting payment', () {
      final byDay = tripBookingsByDay(_trip(), [
        _booking('cancelled', _at(2027, 2, 10), status: 'cancelled'),
        _booking('expired', _at(2027, 2, 10), status: 'expired'),
        _booking('pending', _at(2027, 2, 10), status: 'awaiting_payment'),
      ]);
      expect(byDay[0]!.map((b) => b.id), ['pending']);
    });

    test('leaves out reservations outside the trip dates', () {
      final byDay = tripBookingsByDay(_trip(), [
        _booking('before', _at(2027, 2, 9)),
        _booking('after', _at(2027, 2, 14)),
        _booking('last', _at(2027, 2, 13, 20)),
      ]);
      expect(byDay.keys, [3]);
      expect(byDay[3]!.single.id, 'last');
    });

    test('a stay shows on each day from check-in to check-out, once in the trip list', () {
      final stay = _booking('stay', _at(2027, 2, 10, 14), type: 'stay', end: _at(2027, 2, 12, 11), name: 'Villa');
      final byDay = tripBookingsByDay(_trip(), [stay]);
      expect(byDay.keys.toList()..sort(), [0, 1, 2]);
      expect(tripBookings(_trip(), [stay]).length, 1);
    });

    test('sorts a day by start time', () {
      final byDay = tripBookingsByDay(_trip(), [
        _booking('late', _at(2027, 2, 10, 18)),
        _booking('early', _at(2027, 2, 10, 6)),
      ]);
      expect(byDay[0]!.map((b) => b.id), ['early', 'late']);
    });
  });

  group('audio guide stops', () {
    test('round-trip through the trip JSON with kind and contentId', () {
      const stop = TripStop(
        id: 'ag_1',
        placeId: '',
        time: 600,
        kind: TripStop.kindAudioGuide,
        contentId: 'story-42',
        custom: CustomStopInfo(name: 'Galle Fort walk', type: 'Audio guide', icon: 'Headphones'),
      );
      final json = jsonDecode(jsonEncode(stop.toJson())) as Map<String, dynamic>;
      expect(json['kind'], 'audio_guide');
      expect(json['contentId'], 'story-42');
      final back = TripStop.fromJson(json);
      expect(back.isAudioGuide, isTrue);
      expect(back.copyWith(time: 700).isAudioGuide, isTrue);
      // Ordinary stops are unchanged on the wire.
      expect(const TripStop(id: 's', placeId: 'p', time: 1).toJson().containsKey('kind'), isFalse);
    });

    test('addAudioGuideStop stores it on the day once', () async {
      final store = await _store();
      final c = ProviderContainer(overrides: [localStoreProvider.overrideWithValue(store)]);
      addTearDown(c.dispose);
      c.read(tripProvider.notifier).update(_trip());

      final n = c.read(tripProvider.notifier);
      expect(n.addAudioGuideStop(2, contentId: 'story-42', title: 'Galle Fort walk', lat: 6.03, lng: 80.21), isTrue);
      expect(n.addAudioGuideStop(2, contentId: 'story-42', title: 'Galle Fort walk'), isFalse);

      final day = c.read(tripProvider).days[2];
      expect(day.stops.length, 1);
      final s = day.stops.single;
      expect(s.isAudioGuide, isTrue);
      expect(s.contentId, 'story-42');
      expect(s.custom!.icon, 'Headphones');
      expect(s.custom!.lat, 6.03);
      expect(audioGuideCount(day), 1);
      // Saved locally in the same shape that goes to PUT /me/trip.
      final saved = Trip.fromJson(store.getJson(StoreKeys.trip)!);
      expect(saved.days[2].stops.single.isAudioGuide, isTrue);
    });
  });

  group('CalendarMonth', () {
    Widget host(Map<String, PlannedDay> planned) => MaterialApp(
      home: Scaffold(
        body: CalendarMonth(
          month: DateTime(2027, 2, 1),
          onPrevMonth: () {},
          onNextMonth: () {},
          planned: planned,
          onPickDay: (_) {},
        ),
      ),
    );

    testWidgets('marks reservation and audio guide days apart from stops', (tester) async {
      final k10 = CalendarMonth.keyOf(DateTime(2027, 2, 10));
      final k11 = CalendarMonth.keyOf(DateTime(2027, 2, 11));
      final k12 = CalendarMonth.keyOf(DateTime(2027, 2, 12));
      await tester.pumpWidget(
        host({
          k10: const PlannedDay(index: 0, stops: 0, bookings: 1),
          k11: const PlannedDay(index: 1, stops: 1, audioGuides: 1),
          k12: const PlannedDay(index: 2, stops: 2),
        }),
      );

      expect(find.byKey(ValueKey('cal-booking-$k10')), findsOneWidget);
      expect(find.text('1 booked'), findsOneWidget);
      expect(find.byKey(ValueKey('cal-audio-$k11')), findsOneWidget);
      expect(find.byKey(ValueKey('cal-booking-$k11')), findsNothing);
      expect(find.text('2 stops'), findsOneWidget);
      expect(find.byKey(ValueKey('cal-booking-$k12')), findsNothing);
      expect(find.byKey(ValueKey('cal-audio-$k12')), findsNothing);
    });
  });

  group('Trip tab', () {
    testWidgets('shows reservations on the calendar, hides cancelled, opens one on tap', (tester) async {
      final trip = _trip(
        days: [
          const TripDay(id: 'd0', stops: []),
          const TripDay(
            id: 'd1',
            stops: [
              TripStop(
                id: 'ag_1',
                placeId: '',
                time: 600,
                kind: TripStop.kindAudioGuide,
                contentId: 'story-42',
                custom: CustomStopInfo(name: 'Galle Fort walk', type: 'Audio guide', icon: 'Headphones'),
              ),
            ],
          ),
          const TripDay(id: 'd2', stops: []),
        ],
      );
      final store = await _store({
        StoreKeys.trip: jsonEncode(trip.toJson()),
        StoreKeys.bookings: jsonEncode([
          _booking('ok', _at(2027, 2, 10, 9), name: 'Surf lesson').toJson(),
          _booking('gone', _at(2027, 2, 12, 9), status: 'cancelled', name: 'Whale watching').toJson(),
        ]),
      });

      await tester.binding.setSurfaceSize(const Size(1000, 1600));
      addTearDown(() => tester.binding.setSurfaceSize(null));
      await tester.pumpWidget(
        ProviderScope(
          overrides: [localStoreProvider.overrideWithValue(store), placesProvider.overrideWith(_NoPlaces.new)],
          child: const MaterialApp(home: Scaffold(body: TripScreen())),
        ),
      );
      await tester.pump();

      final k10 = CalendarMonth.keyOf(DateTime(2027, 2, 10));
      final k11 = CalendarMonth.keyOf(DateTime(2027, 2, 11));
      final k12 = CalendarMonth.keyOf(DateTime(2027, 2, 12));
      expect(find.byKey(ValueKey('cal-booking-$k10')), findsOneWidget);
      expect(find.byKey(ValueKey('cal-audio-$k11')), findsOneWidget);
      expect(find.byKey(ValueKey('cal-booking-$k12')), findsNothing);

      expect(find.text('Reservations during this trip'), findsOneWidget);
      expect(find.text('Surf lesson'), findsOneWidget);
      expect(find.text('Whale watching'), findsNothing);

      await tester.tap(find.byKey(const ValueKey('trip-booking-ok')));
      await tester.pumpAndSettle();
      expect(find.text('Open in My Bookings'), findsOneWidget);
      expect(find.text('BOOK-ok'), findsOneWidget);

      // Close the sheet, then open the reservation's day.
      Navigator.of(tester.element(find.text('Open in My Bookings'))).pop();
      await tester.pumpAndSettle();
      await tester.tap(find.byKey(ValueKey('cal-booking-$k10')));
      await tester.pumpAndSettle();
      expect(find.text('Reservations'), findsOneWidget);
      expect(find.byKey(const ValueKey('trip-booking-ok')), findsOneWidget);

      // The next day holds the audio guide stop, with its headphones icon.
      await tester.tap(find.byIcon(Icons.chevron_right).last);
      await tester.pumpAndSettle();
      expect(find.text('Galle Fort walk'), findsOneWidget);
      expect(find.byIcon(Icons.headphones), findsOneWidget);
      expect(find.byKey(const ValueKey('trip-booking-ok')), findsNothing);
    });
  });
}
