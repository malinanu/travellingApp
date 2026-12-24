// The trip layer's server responses (day planner, route ideas, trip day
// events), the mapping between the app's trips and the server's
// (GET/POST/PUT /me/trips), and the offline copies.

import 'dart:convert';

import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'package:spotto/core/storage/local_store.dart';
import 'package:spotto/core_engine/todays_plan.dart';
import 'package:spotto/data/catalog/trip_catalog.dart';
import 'package:spotto/data/models/trip_plan_models.dart';
import 'package:spotto/data/repositories/repositories.dart';
import 'package:spotto/data/repositories/trip_planner_repository.dart';
import 'package:spotto/data/repositories/trips_sync.dart';

Future<LocalStore> _store([Map<String, Object> saved = const {}]) async {
  SharedPreferences.setMockInitialValues(saved);
  TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger.setMockMethodCallHandler(
    const MethodChannel('plugins.it_nomads.com/flutter_secure_storage'),
    (call) async => null,
  );
  return LocalStore.init();
}

Map<String, dynamic> _pick(String id, {int pct = 80}) => {
      'placeId': id,
      'matchPercent': pct,
      'distanceKm': 1.5,
      'label': 'good_match',
      'reasonTexts': ['Great at sunset', ''],
      'place': {'id': id, 'name': 'Place $id', 'lat': 7.29, 'lng': 80.63},
    };

Map<String, dynamic> _dayPlanBody() => {
      'date': '2027-01-10',
      'destinationId': 'kandy',
      'slots': [
        {
          'slot': 'slot_morning',
          'time': '09:00',
          'occasion': 'occ_heritage',
          'picks': [_pick('temple', pct: 91), _pick('museum'), {'placeId': 'broken'}],
        },
        {'slot': 'slot_lunch', 'time': '12:30', 'picks': <Object>[]},
        {'time': 'no slot id'},
        'junk',
      ],
      'weather': {'summary': 'Showers'},
    };

Trip _trip({List<TripDay>? days, List<TripSegment> segments = const [], String? serverId}) => Trip(
      name: 'Hill country',
      code: 'TRP-ABC',
      startDate: '2027-01-10',
      collaborators: const [],
      days: days ??
          const [
            TripDay(id: 'd1', stops: [], location: 'Kandy', regionId: 'kandy'),
            TripDay(id: 'd2', stops: [], location: 'Kandy', regionId: 'kandy'),
            TripDay(id: 'd3', stops: [], location: 'Ella', regionId: 'ella'),
          ],
      segments: segments,
      serverId: serverId,
    );

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  group('day planner response', () {
    test('parses slots and picks, skipping what it can not read', () {
      final plan = DayPlan.fromJson(_dayPlanBody());
      expect(plan.date, '2027-01-10');
      expect(plan.destinationId, 'kandy');
      expect(plan.slots.map((s) => s.slot), ['slot_morning', 'slot_lunch']);
      final morning = plan.slots.first;
      expect(morning.minutes, 9 * 60);
      expect(morning.occasion, 'occ_heritage');
      expect(morning.picks.map((p) => (p.place.id, p.percent)), [('temple', 91), ('museum', 80)]);
      expect(morning.picks.first.reasons, ['Great at sunset']);
      expect(morning.picks.first.label, 'good_match');
      expect(plan.slots[1].minutes, 12 * 60 + 30);
      expect(plan.hasPicks, isTrue);
      expect(plan.weather?['summary'], 'Showers');
    });

    test('a body that is not a day plan throws', () {
      expect(() => DayPlan.fromJson({'nope': 1}), throwsA(anything));
      expect(() => DayPlan.fromJson(null), throwsA(anything));
      expect(() => DayPlan.fromJson('<html>'), throwsA(anything));
    });

    test('an unreadable slot time falls back to 09:00', () {
      expect(const DayPlanSlot(slot: 'slot_x', time: 'soon').minutes, 9 * 60);
      expect(parseHhMm('17:45'), 17 * 60 + 45);
      expect(parseHhMm('25:00'), isNull);
    });

    test('slot labels and slots for a time of day', () {
      expect(slotLabel('slot_sunset'), 'Sunset');
      expect(slotLabel('slot_late_night'), 'Late night');
      expect(slotForMinutes(6 * 60 + 30), 'slot_early');
      expect(slotForMinutes(9 * 60), 'slot_morning');
      expect(slotForMinutes(12 * 60 + 30), 'slot_lunch');
      expect(slotForMinutes(15 * 60), 'slot_afternoon');
      expect(slotForMinutes(17 * 60 + 45), 'slot_sunset');
      expect(slotForMinutes(19 * 60 + 30), 'slot_dinner');
    });
  });

  group('route ideas and events', () {
    test('parses route ideas, skipping routes without stops', () {
      final ideas = parseTripIdeas({
        'routes': [
          {
            'title': 'Hills and coast',
            'stops': [
              {'destinationId': 'kandy', 'nights': 2},
              {'destinationId': 'ella', 'nights': 0},
              {'nights': 3},
            ],
            'why': 'Tea country in January',
          },
          {'title': 'Empty', 'stops': <Object>[]},
        ],
      });
      expect(ideas.length, 1);
      expect(ideas.first.title, 'Hills and coast');
      expect(ideas.first.stops, [(destinationId: 'kandy', nights: 2), (destinationId: 'ella', nights: 1)]);
      expect(ideas.first.nights, 3);
      expect(ideas.first.why, 'Tea country in January');
      expect(() => parseTripIdeas({'ideas': <Object>[]}), throwsA(anything));
    });

    test('a route idea becomes area segments over the trip days', () {
      final idea = TripRouteIdea.tryParse({
        'title': 'x',
        'stops': [
          {'destinationId': 'kandy', 'nights': 2},
          {'destinationId': 'nuwara-eliya', 'nights': 2},
          {'destinationId': 'ella', 'nights': 2},
        ],
      })!;
      final segs = segmentsForRoute(idea, 7);
      expect(segs.map((s) => (s.regionId, s.startDay, s.endDay)), [('kandy', 1, 2), ('nuwara-eliya', 3, 4), ('ella', 5, 7)]);
      expect(segs.first.location, 'Kandy');
      // A shorter trip than the route: later stops are cut.
      expect(segmentsForRoute(idea, 3).map((s) => (s.regionId, s.startDay, s.endDay)), [('kandy', 1, 2), ('nuwara-eliya', 3, 3)]);
      expect(destinationName('some-new-place'), 'Some New Place');
    });

    test('parses trip day events in either shape', () {
      final events = parseTripEvents({
        'events': [
          {'id': 'e1', 'title': 'Kandy Perahera', 'venueName': 'Temple of the Tooth', 'startsAt': '2027-01-10T19:00:00Z'},
          {
            'service': {'id': 's1', 'name': 'Cooking class', 'type': 'experience'},
            'vendorName': 'Spice garden',
            'placeId': 'p1',
          },
          {'id': 'e1', 'title': 'Kandy Perahera again'},
          {'id': 'e2'},
          'junk',
        ],
      });
      expect(events.map((e) => e.service.name), ['Kandy Perahera', 'Cooking class']);
      expect(events.first.vendorName, 'Temple of the Tooth');
      expect(events.first.nextOccurrence, isNotNull);
      expect(events[1].placeId, 'p1');
      expect(() => parseTripEvents(null), throwsA(anything));
    });
  });

  group('trips and the server', () {
    test('a trip keeps its server link and trip style through JSON; old JSON still loads', () {
      final t = _trip(serverId: 'srv1').copyWith(
        party: 'couple',
        pace: 'relaxed',
        interests: ['int_wildlife'],
        budgetTier: 2,
        serverUpdatedAt: '2027-01-01T00:00:00Z',
      );
      final back = Trip.fromJson(jsonDecode(jsonEncode(t.toJson())) as Map<String, dynamic>);
      expect(back.serverId, 'srv1');
      expect(back.serverUpdatedAt, '2027-01-01T00:00:00Z');
      expect(back.party, 'couple');
      expect(back.pace, 'relaxed');
      expect(back.interests, ['int_wildlife']);
      expect(back.budgetTier, 2);

      final old = Trip.fromJson({
        'name': 'Old',
        'code': 'TRP-OLD',
        'startDate': '2026-06-01',
        'collaborators': <String>[],
        'days': [
          {'id': 'd1', 'stops': <Object>[]},
        ],
      });
      expect(old.serverId, isNull);
      expect(old.interests, isEmpty);
      expect(old.party, isNull);
    });

    test('stops are one per run of days in the same area', () {
      final stops = serverStopsFor(_trip());
      expect(stops.map((s) => (s['destinationId'], s['startDate'], s['endDate'])), [
        ('kandy', '2027-01-10', '2027-01-11'),
        ('ella', '2027-01-12', '2027-01-12'),
      ]);
      expect(stops.first['lat'], closeTo(7.29, 0.01));
      expect(stops.first['baseLabel'], 'Kandy');
    });

    test('day stops become items, and the diff says what to add, delete and patch', () {
      final t = _trip(days: const [
        TripDay(id: 'd1', stops: [
          TripStop(id: 's1', placeId: 'temple', time: 540),
          TripStop(id: 's2', placeId: '', time: 780, custom: CustomStopInfo(name: 'Lunch at Amma\'s')),
        ]),
        TripDay(id: 'd2', stops: [TripStop(id: 's3', placeId: 'lake', time: 1050, skipped: true)]),
      ]);
      final items = serverItemsFor(t);
      expect(items.map((i) => (i['date'], i['slot'], i['time'], i['placeId'])), [
        ('2027-01-10', 'slot_morning', 540, 'temple'),
        ('2027-01-10', 'slot_lunch', 780, null),
        ('2027-01-11', 'slot_sunset', 1050, 'lake'),
      ]);
      expect((items[1]['custom'] as Map)['name'], 'Lunch at Amma\'s');
      expect(items[2]['skipped'], isTrue);

      final diff = diffTripItems(items, [
        {'id': 'i1', 'date': '2027-01-10', 'time': 540, 'placeId': 'temple'},
        {'id': 'i2', 'date': '2027-01-11', 'time': 1050, 'placeId': 'lake'},
        {'id': 'i3', 'date': '2027-01-11', 'time': 600, 'placeId': 'gone'},
      ]);
      expect(diff.add.map((a) => a['time']), [780]);
      expect(diff.delete, ['i3']);
      expect(diff.skip, {'i2': true});
    });

    test('a server trip becomes an app trip, keeping the device copy\'s code', () {
      final base = _trip(serverId: 'srv1');
      final t = tripFromServer({
        'id': 'srv1',
        'name': 'Hills',
        'startDate': '2027-01-10',
        'endDate': '2027-01-13',
        'party': 'family',
        'pace': 'packed',
        'interests': ['int_hiking'],
        'budgetTier': 3,
        'stops': [
          {'id': 'st1', 'destinationId': 'kandy', 'lat': 7.29, 'lng': 80.63, 'startDate': '2027-01-10', 'endDate': '2027-01-11'},
          {'id': 'st2', 'destinationId': 'ella', 'lat': 6.87, 'lng': 81.05, 'startDate': '2027-01-12', 'endDate': '2027-01-13', 'baseLabel': 'Ella town'},
        ],
        'items': [
          {'id': 'i1', 'date': '2027-01-10', 'slot': 'slot_morning', 'time': 540, 'placeId': 'temple', 'by': 'me'},
          {'id': 'i2', 'date': '2027-01-12', 'slot': 'slot_lunch', 'time': '12:30', 'custom': 'Picnic'},
          {'id': 'i3', 'date': '2027-02-01', 'placeId': 'outside'},
          {'id': 'i4', 'date': '2027-01-11'},
        ],
        'updatedAt': '2027-01-05T10:00:00Z',
      }, base: base)!;
      expect(t.code, 'TRP-ABC');
      expect(t.serverId, 'srv1');
      expect(t.serverUpdatedAt, '2027-01-05T10:00:00Z');
      expect(t.days.length, 4);
      expect(t.name, 'Hills');
      expect((t.party, t.pace, t.budgetTier), ('family', 'packed', 3));
      expect(t.interests, ['int_hiking']);
      expect(t.segments.map((s) => (s.location, s.startDay, s.endDay)), [('Kandy', 1, 2), ('Ella town', 3, 4)]);
      expect(t.days.map((d) => d.regionId), ['kandy', 'kandy', 'ella', 'ella']);
      expect(t.days[0].stops.single.placeId, 'temple');
      expect(t.days[2].stops.single.custom?.name, 'Picnic');
      expect(t.days[2].stops.single.time, 12 * 60 + 30);
      expect(t.days[1].stops, isEmpty);
      expect(tripFromServer({'name': 'no id', 'startDate': '2027-01-10'}), isNull);
    });

    test('merging the server list into the device trips', () {
      final current = _trip().copyWith(name: 'Current');
      final edited = Trip(
          name: 'Edited here', code: 'TRP-EDT', startDate: '2027-02-01', collaborators: const [], days: const [], serverId: 'e1', serverUpdatedAt: 'old');
      final stale = Trip(
          name: 'Stale', code: 'TRP-STL', startDate: '2027-03-01', collaborators: const [], days: const [], serverId: 's1', serverUpdatedAt: 'old');
      final goneElsewhere = Trip(
          name: 'Gone', code: 'TRP-GON', startDate: '2027-04-01', collaborators: const [], days: const [], serverId: 'g1');
      final localOnly = Trip(name: 'Local only', code: 'TRP-LOC', startDate: '2027-05-01', collaborators: const [], days: const []);
      final namesake = Trip(name: 'Same name', code: 'TRP-SAM', startDate: '2027-06-01', collaborators: const [], days: const []);

      final merged = mergeServerTrips(
        [current, edited, stale, goneElsewhere, localOnly, namesake],
        [
          {'id': 'e1', 'name': 'Server copy', 'startDate': '2027-02-01', 'updatedAt': 'new'},
          {'id': 's1', 'name': 'Stale, renamed elsewhere', 'startDate': '2027-03-01', 'updatedAt': 'new'},
          {'id': 'n1', 'name': 'Made on the web', 'startDate': '2027-07-01', 'endDate': '2027-07-02'},
          {'id': 'm1', 'name': 'Same name', 'startDate': '2027-06-01'},
        ],
        currentCode: current.code,
        dirty: {'TRP-EDT'},
      );
      String nameOf(String code) => merged.trips.firstWhere((t) => t.code == code).name;
      expect(nameOf('TRP-ABC'), 'Current');
      expect(nameOf('TRP-EDT'), 'Edited here', reason: 'local edits not sent yet win');
      expect(nameOf('TRP-STL'), 'Stale, renamed elsewhere');
      expect(merged.trips.any((t) => t.code == 'TRP-GON'), isFalse, reason: 'deleted on another device');
      expect(merged.trips.firstWhere((t) => t.code == 'TRP-SAM').serverId, 'm1');
      final web = merged.trips.firstWhere((t) => t.serverId == 'n1');
      expect(web.days.length, 2);
      expect(merged.push, {'TRP-EDT', 'TRP-LOC', 'TRP-SAM'});
    });
  });

  group('trip day plan', () {
    test('the request carries the day, its destination, the trip style and the places already planned', () {
      final t = _trip(
        serverId: 'srv1',
        days: const [
          TripDay(id: 'd1', stops: [TripStop(id: 's1', placeId: 'temple', time: 540)], location: 'Kandy', regionId: 'kandy'),
          TripDay(id: 'd2', stops: [TripStop(id: 's2', placeId: 'gplace_x', time: 540), TripStop(id: 's3', placeId: 'lake', time: 600)], location: 'Ella', regionId: 'ella'),
        ],
      ).copyWith(party: 'couple', pace: 'relaxed', interests: ['int_hiking', 'int_viewpoints'], budgetTier: 2);
      final q = tripDayQueryFor(t, 1)!;
      expect(q.date, '2027-01-11');
      expect(q.destinationId, 'ella');
      final body = dayPlanRequestBody(q);
      expect(body['date'], '2027-01-11');
      expect(body['destinationId'], 'ella');
      expect(body['lat'], closeTo(6.87, 0.01));
      expect(body['party'], 'couple');
      expect(body['pace'], 'relaxed');
      expect(body['budgetTier'], 2);
      expect(body['interests'], ['int_hiking', 'int_viewpoints']);
      expect(body['excludePlaceIds'], ['lake', 'temple']);
      expect(body['tripId'], 'srv1');
      expect(tripDayQueryFor(t, 1, date: '2027-01-20')!.date, '2027-01-20');

      final bare = dayPlanRequestBody(tripDayQueryFor(_trip(), 0)!);
      expect(bare.containsKey('party'), isFalse);
      expect(bare.containsKey('excludePlaceIds'), isFalse);
      expect(bare.containsKey('tripId'), isFalse);
      // A day with no destination has no plan to ask for.
      expect(tripDayQueryFor(_trip(days: const [TripDay(id: 'd', stops: [])]), 0), isNull);
    });

    test('the day plan comes from the server, then from the saved copy when offline, else null', () async {
      final store = await _store();
      var online = true;
      final c = ProviderContainer(
        retry: (_, _) => null,
        overrides: [
          localStoreProvider.overrideWithValue(store),
          dayPlanFetcherProvider.overrideWithValue((body) async {
            if (!online) throw Exception('offline');
            return _dayPlanBody();
          }),
        ],
      );
      addTearDown(c.dispose);
      final q = tripDayQueryFor(_trip(), 0)!;
      final otherDay = tripDayQueryFor(_trip(), 2)!;
      // Keep the auto-disposed providers alive while the test reads them.
      c.listen(tripDayPlanProvider(q), (_, _) {});

      final first = await c.read(tripDayPlanProvider(q).future);
      expect(first?.fromCache, isFalse);
      expect(first?.plan.slots.first.picks.first.place.id, 'temple');
      await Future<void>.delayed(Duration.zero); // let the cache write land

      online = false;
      c.invalidate(tripDayPlanProvider(q));
      final offline = await c.read(tripDayPlanProvider(q).future);
      expect(offline?.fromCache, isTrue);
      expect(offline?.plan.slots.first.picks.first.place.id, 'temple');

      c.listen(tripDayPlanProvider(otherDay), (_, _) {});
      expect(await c.read(tripDayPlanProvider(otherDay).future), isNull);
    });

    test('the saved copies keep only the newest trip days', () async {
      final store = await _store();
      for (var i = 0; i < 45; i++) {
        await cacheDayPlan(store, 'TRP|day$i', _dayPlanBody(), now: DateTime(2027, 1, 1).add(Duration(minutes: i)));
      }
      expect(readCachedDayPlan(store, 'TRP|day0'), isNull);
      expect(readCachedDayPlan(store, 'TRP|day44'), isNotNull);
      expect(store.getJson(StoreKeys.tripDayPlans)!.length, 40);
    });

    test('a visitor is told apart by user_kind, which older servers leave out', () {
      expect(isVisitorProfile({'user_kind': 'visitor'}), isTrue);
      expect(isVisitorProfile({'userKind': 'Visitor'}), isTrue);
      expect(isVisitorProfile({'answers': {'user_kind': 'visitor'}}), isTrue);
      expect(isVisitorProfile({'user_kind': 'local'}), isFalse);
      expect(isVisitorProfile({}), isFalse);
      expect(isVisitorProfile(null), isFalse);
    });
  });

  group('Today\'s plan offline', () {
    test('the server\'s saved answer stands in offline, before the device ranks anything', () async {
      final store = await _store();
      const q = (occasion: 'occ_drinks', lat: 6.01, lng: 80.25, justNow: kNoJustNowFields);
      expect(cachedServerMatches(store, q), isNull);
      await cacheServerMatches(store, q, {
        'results': [
          {'placeId': 'a', 'matchPercent': 86, 'distanceKm': 1.2, 'place': {'id': 'a', 'name': 'A'}},
        ],
      });
      expect(cachedServerMatches(store, q)?.map((m) => m.place.id), ['a']);
      expect(cachedServerMatches(store, (occasion: 'occ_drinks', lat: 6.02, lng: 80.25, justNow: kNoJustNowFields)), isNull);
      expect(cachedServerMatches(store, q, now: DateTime.now().add(const Duration(days: 4))), isNull, reason: 'too old');
    });
  });
}
