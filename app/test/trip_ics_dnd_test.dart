import 'dart:convert';

import 'package:flutter/gestures.dart' show kLongPressTimeout;
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'package:spotto/core/storage/local_store.dart';
import 'package:spotto/data/catalog/trip_catalog.dart';
import 'package:spotto/data/repositories/repositories.dart';
import 'package:spotto/features/traveller/trip/trip_ics.dart';
import 'package:spotto/features/traveller/trip/widgets/stop_drag.dart';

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

  group('tripToIcs', () {
    const galle = TripCatalogItem(
        id: 'p_galle', name: 'Galle Fort, Lighthouse', type: 'Heritage', icon: 'Landmark',
        lat: 6.0261, lng: 80.2170, cost: 0, styles: [], hint: '9:00');
    const beach = TripCatalogItem(
        id: 'p_beach', name: 'Unawatuna Beach', type: 'Beach', icon: 'Waves',
        lat: 6.0100, lng: 80.2490, cost: 0, styles: [], hint: '14:00');
    TripCatalogItem? placeOf(TripStop s) => {'p_galle': galle, 'p_beach': beach}[s.placeId];

    Trip trip() => const Trip(
          name: 'South coast; week',
          code: 'TRP-ABC',
          startDate: '2027-01-30',
          collaborators: [],
          segments: [
            TripSegment(id: 'seg1', location: 'Colombo', startDay: 1, endDay: 2),
            TripSegment(id: 'seg2', location: 'Galle', startDay: 3, endDay: 3),
          ],
          days: [
            TripDay(id: 'd1', stops: []),
            TripDay(id: 'd2', skipped: true, stops: [TripStop(id: 's_skipday', placeId: 'p_beach', time: 600)]),
            TripDay(id: 'd3', stops: [
              TripStop(id: 's2', placeId: 'p_beach', time: 14 * 60),
              TripStop(id: 's1', placeId: 'p_galle', time: 9 * 60 + 30),
              TripStop(id: 's_skip', placeId: 'p_beach', time: 12 * 60, skipped: true),
              TripStop(id: 's3', placeId: '', time: 23 * 60 + 30, custom: CustomStopInfo(name: 'Night market')),
            ]),
          ],
        );

    String unfold(String ics) => ics.replaceAll('\r\n ', '');

    test('is a valid calendar with CRLF lines no longer than 75 octets', () {
      final ics = tripToIcs(trip(), now: DateTime.utc(2027, 1, 1, 8), placeOf: placeOf);
      expect(ics, startsWith('BEGIN:VCALENDAR\r\nVERSION:2.0\r\n'));
      expect(ics, endsWith('END:VCALENDAR\r\n'));
      for (final line in ics.split('\r\n')) {
        expect(utf8.encode(line).length, lessThanOrEqualTo(75), reason: line);
      }
      expect(ics, contains('DTSTAMP:20270101T080000Z'));
      expect(ics, contains('TZID:Asia/Colombo'));
      expect('BEGIN:VEVENT'.allMatches(ics).length, 5); // 2 segments + 3 stops
    });

    test('segments are all-day events with an exclusive end date', () {
      final ics = unfold(tripToIcs(trip(), placeOf: placeOf));
      expect(ics, contains('UID:TRP-ABC-seg1@spotto.app'));
      expect(ics, contains('DTSTART;VALUE=DATE:20270130\r\nDTEND;VALUE=DATE:20270201'));
      expect(ics, contains('DTSTART;VALUE=DATE:20270201\r\nDTEND;VALUE=DATE:20270202'));
      expect(ics, contains('Days 1-2 of your'));
      expect(ics, contains('SUMMARY:Galle · South coast\\; week'));
    });

    test('stops are Colombo-time events in time order; skipped ones are left out', () {
      final ics = unfold(tripToIcs(trip(), placeOf: placeOf));
      expect(ics, isNot(contains('s_skip')));
      expect(ics, isNot(contains('s_skipday')));
      // Galle Fort 09:30 runs until the cap (2 h) since the beach is at 14:00.
      expect(ics, contains('UID:TRP-ABC-s1@spotto.app'));
      expect(ics, contains('DTSTART;TZID=Asia/Colombo:20270201T093000\r\nDTEND;TZID=Asia/Colombo:20270201T113000'));
      expect(ics, contains('SUMMARY:Galle Fort\\, Lighthouse'));
      expect(ics, contains('GEO:6.026100;80.217000'));
      expect(ics, contains('Day 3 · Galle\\nHeritage\\nhttps://www.google.com/maps/search/?api=1&query=6.0261%2C80.217'));
      // Beach 14:00 runs to the next stop's start would be 23:30 → capped at 2 h.
      expect(ics, contains('DTSTART;TZID=Asia/Colombo:20270201T140000\r\nDTEND;TZID=Asia/Colombo:20270201T160000'));
      // Last stop of the day: default hour, crossing midnight into the next day.
      expect(ics, contains('SUMMARY:Night market'));
      expect(ics, contains('DTSTART;TZID=Asia/Colombo:20270201T233000\r\nDTEND;TZID=Asia/Colombo:20270202T003000'));
      expect(ics.indexOf('-s1@'), lessThan(ics.indexOf('-s2@')));
    });

    test('a short gap to the next stop ends the event at that stop', () {
      const t = Trip(name: 'T', code: 'C', startDate: '2027-03-01', collaborators: [], days: [
        TripDay(id: 'd', stops: [
          TripStop(id: 'a', placeId: 'p_galle', time: 600),
          TripStop(id: 'b', placeId: 'p_beach', time: 645),
        ]),
      ]);
      final ics = unfold(tripToIcs(t, placeOf: placeOf));
      expect(ics, contains('DTSTART;TZID=Asia/Colombo:20270301T100000\r\nDTEND;TZID=Asia/Colombo:20270301T104500'));
    });

    test('long and non-ASCII text folds without splitting characters', () {
      final t = trip().copyWith(name: 'ශ්‍රී ලංකා ගමන ' * 6);
      final ics = tripToIcs(t, placeOf: placeOf);
      for (final line in ics.split('\r\n')) {
        expect(utf8.encode(line).length, lessThanOrEqualTo(75));
      }
      expect(unfold(ics), contains('X-WR-CALNAME:${'ශ්‍රී ලංකා ගමන ' * 6}'));
    });

    test('tripHasCalendarItems and file name', () {
      expect(tripHasCalendarItems(trip()), isTrue);
      const empty = Trip(name: '  ', code: 'C', startDate: '2027-03-01', collaborators: [], days: [
        TripDay(id: 'd', stops: [TripStop(id: 'a', placeId: 'p', time: 600, skipped: true)]),
      ]);
      expect(tripHasCalendarItems(empty), isFalse);
      expect(tripIcsFileName(empty), 'trip.ics');
      expect(tripIcsFileName(trip()), 'South_coast_week.ics');
    });
  });

  group('TripNotifier.reorderStop (drag and drop)', () {
    test('moves a stop and keeps the day\'s time slots in order', () async {
      final c = await _makeContainer();
      final notifier = c.read(tripProvider.notifier);
      notifier.addCustomStop(0, 'A');
      notifier.addCustomStop(0, 'B');
      notifier.addCustomStop(0, 'C');
      final before = c.read(tripProvider).days[0].stops;
      final times = before.map((s) => s.time).toList();

      notifier.reorderStop(0, 2, 0);
      final after = c.read(tripProvider).days[0].stops;
      expect(after.map((s) => s.custom!.name).toList(), ['C', 'A', 'B']);
      expect(after.map((s) => s.time).toList(), times);
      expect(after.map((s) => s.id).toSet(), before.map((s) => s.id).toSet());
    });

    test('ignores out-of-range and same-index moves', () async {
      final c = await _makeContainer();
      final notifier = c.read(tripProvider.notifier);
      notifier.addCustomStop(0, 'A');
      notifier.addCustomStop(0, 'B');
      final before = c.read(tripProvider);
      notifier.reorderStop(0, 0, 0);
      notifier.reorderStop(0, 0, 5);
      notifier.reorderStop(9, 0, 1);
      expect(identical(c.read(tripProvider), before), isTrue);
    });
  });

  group('Drag and drop widgets', () {
    testWidgets('long-press dragging one stop onto another reports the drop', (tester) async {
      String? dropped;
      String? dayDrop;
      Widget card(String label) => Container(height: 80, color: Colors.white, child: Text(label));
      await tester.pumpWidget(MaterialApp(
        home: Scaffold(
          body: Column(children: [
            StopDayDropTarget(onDrop: (id) => dayDrop = id, child: const SizedBox(width: 40, height: 40, child: Text('next'))),
            DraggableStop(stopId: 'a', onDropHere: (_) {}, child: card('Stop A')),
            DraggableStop(stopId: 'b', onDropHere: (id) => dropped = id, child: card('Stop B')),
          ]),
        ),
      ));

      var g = await tester.startGesture(tester.getCenter(find.text('Stop A')));
      await tester.pump(kLongPressTimeout + const Duration(milliseconds: 100));
      await g.moveTo(tester.getCenter(find.text('Stop B').first));
      await tester.pump();
      await g.up();
      await tester.pumpAndSettle();
      expect(dropped, 'a');

      g = await tester.startGesture(tester.getCenter(find.text('Stop B')));
      await tester.pump(kLongPressTimeout + const Duration(milliseconds: 100));
      await g.moveTo(tester.getCenter(find.text('next')));
      await tester.pump();
      await g.up();
      await tester.pumpAndSettle();
      expect(dayDrop, 'b');
    });
  });
}
