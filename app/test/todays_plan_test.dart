import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'package:spotto/core/storage/local_store.dart';
import 'package:spotto/core_engine/moment_override.dart';
import 'package:spotto/core_engine/todays_plan.dart';
import 'package:spotto/data/models/models.dart';
import 'package:spotto/data/repositories/repositories.dart';

// Unawatuna-ish centre; 0.009 deg lat ~ 1 km.
const center = (lat: 6.0100, lng: 80.2500);

Place place(
  String id, {
  double dLat = 0.005,
  String category = '',
  List<String> tags = const [],
  bool deal = false,
  double wifi = 0,
  bool openNow = true,
  double rating = 4.5,
  bool seaView = false,
}) =>
    Place.fromJson({
      'id': id,
      'name': 'Place $id',
      'lat': center.lat + dLat,
      'lng': center.lng,
      'categoryId': category,
      'tags': tags,
      'openNow': openNow,
      'rating': rating,
      'seaView': seaView,
      'bestTimes': ['evening'],
      'wifi': {'score': wifi},
      'deal': {'active': deal, 'label': deal ? '20% off' : null},
    });

class _LocalPlaces extends PlacesNotifier {
  @override
  List<Place> build() => [place('local_bar', category: 'bars')];
}

void main() {
  group('occasionsForDay', () {
    test('Friday evening puts drinks with friends first', () {
      final friday = DateTime(2026, 12, 11, 19); // a Friday
      expect(occasionsForDay(friday).first.id, 'drinks_friends');
    });

    test('a weekday evening puts dinner first', () {
      final wednesday = DateTime(2026, 12, 9, 19);
      expect(occasionsForDay(wednesday).first.id, 'dinner_date');
      expect(occasionsForDay(wednesday)[1].id, 'family_dinner');
    });

    test('the morning puts coffee and work first, and every occasion is offered once', () {
      final morning = DateTime(2026, 12, 9, 9);
      final list = occasionsForDay(morning);
      expect(list.first.id, 'coffee_work');
      expect(list.map((o) => o.id).toSet().length, kOccasions.length);
      expect(list.length, kOccasions.length);
    });
  });

  group('computeVibeMatches', () {
    final drinks = occasionById('drinks_friends')!;

    test('keeps fitting spots inside the radius, measured from the centre', () {
      final matches = computeVibeMatches(
        places: [
          place('bar_near', category: 'bars', dLat: 0.01), // ~1.1 km
          place('bar_far', category: 'bars', dLat: 0.08), // ~8.9 km
          place('cafe_near', category: 'coffee', dLat: 0.01), // doesn't fit drinks
        ],
        center: center,
        radiusKm: 5,
        occasion: drinks,
        timeSlot: 'evening',
      );
      expect(matches.map((m) => m.place.id), ['bar_near']);
      expect(matches.single.distanceKm, closeTo(1.1, 0.1));

      final wider = computeVibeMatches(
        places: [place('bar_near', category: 'bars', dLat: 0.01), place('bar_far', category: 'bars', dLat: 0.08)],
        center: center,
        radiusKm: 10,
        occasion: drinks,
        timeSlot: 'evening',
      );
      expect(wider.map((m) => m.place.id), containsAll(['bar_near', 'bar_far']));
    });

    test('a tag fits as well as a category, and ranking is by match %', () {
      final matches = computeVibeMatches(
        places: [
          place('lounge', tags: ['craft-cocktails', 'nightlife', 'social']),
          place('plain_bar', category: 'bars', rating: 3.5, openNow: false),
        ],
        center: center,
        radiusKm: 5,
        occasion: drinks,
        timeSlot: 'evening',
      );
      expect(matches.map((m) => m.place.id), ['lounge', 'plain_bar']);
      expect(matches.first.percent, greaterThan(matches.last.percent));
      expect(matches.every((m) => m.percent >= kVibeMinPercent && m.percent <= 99), isTrue);
    });

    test('refine chips narrow the matches, and the best deal is the top match with a deal', () {
      final coffee = occasionById('coffee_work')!;
      final places = [
        place('slow_wifi', category: 'coffee', wifi: 2),
        place('fast_wifi_deal', category: 'coffee', wifi: 4.5, deal: true),
        place('fast_wifi', category: 'coffee', wifi: 4.8, tags: ['quiet', 'specialty-coffee']),
      ];
      final all = computeVibeMatches(places: places, center: center, radiusKm: 5, occasion: coffee, timeSlot: 'afternoon');
      expect(all.length, 3);
      expect(all.where((m) => m.isBestDeal).single.place.id, 'fast_wifi_deal');

      final strongWifi = computeVibeMatches(
          places: places, center: center, radiusKm: 5, occasion: coffee, timeSlot: 'afternoon', refines: {'strong_wifi'});
      expect(strongWifi.map((m) => m.place.id).toSet(), {'fast_wifi_deal', 'fast_wifi'});

      final deals = computeVibeMatches(
          places: places, center: center, radiusKm: 5, occasion: coffee, timeSlot: 'afternoon', refines: {'deals'});
      expect(deals.map((m) => m.place.id), ['fast_wifi_deal']);
    });

    test('places with no or broken coordinates are ignored', () {
      final matches = computeVibeMatches(
        places: [
          Place.fromJson({'id': 'zero', 'name': 'Zero', 'lat': 0, 'lng': 0, 'categoryId': 'bars'}),
          Place.fromJson({'id': 'nan', 'name': 'NaN', 'lat': double.nan, 'lng': 80.25, 'categoryId': 'bars'}),
          place('ok', category: 'bars'),
        ],
        center: center,
        radiusKm: 5,
        occasion: drinks,
      );
      expect(matches.map((m) => m.place.id), ['ok']);
    });

    test('no occasion and no custom moment means no matches', () {
      expect(computeVibeMatches(places: [place('x', category: 'bars')], center: center, radiusKm: 5), isEmpty);
    });
  });

  group('todaysPlanProvider', () {
    Future<ProviderContainer> containerAt(DateTime Function() clock, [Map<String, Object> prefs = const {}]) async {
      SharedPreferences.setMockInitialValues(prefs);
      final store = await LocalStore.init();
      return ProviderContainer(overrides: [
        localStoreProvider.overrideWithValue(store),
        planClockProvider.overrideWithValue(clock),
      ]);
    }

    test('choosing an occasion saves it for today and sets the moment card', () async {
      var now = DateTime(2026, 12, 11, 18);
      final c = await containerAt(() => now);
      addTearDown(c.dispose);
      expect(c.read(todaysPlanProvider), isNull);

      c.read(todaysPlanProvider.notifier).choose(occasionById('drinks_friends')!);
      final plan = c.read(todaysPlanProvider)!;
      expect(plan.isActive, isTrue);
      expect(plan.day, '2026-12-11');
      expect(c.read(momentOverrideProvider).activeMoment?.id, 'occasion_drinks_friends');

      c.read(todaysPlanProvider.notifier).toggleRefine('deals');
      expect(c.read(todaysPlanProvider)!.refines, {'deals'});
      c.read(todaysPlanProvider.notifier).toggleRefine('deals');
      expect(c.read(todaysPlanProvider)!.refines, isEmpty);

      // The next day the question comes back.
      now = DateTime(2026, 12, 12, 8);
      c.read(todaysPlanProvider.notifier).refreshDay();
      expect(c.read(todaysPlanProvider), isNull);
    });

    test("yesterday's saved plan reads as unanswered; today's is restored", () async {
      final yesterday = await containerAt(() => DateTime(2026, 12, 11, 9), {
        kTodaysPlanKey: '{"day":"2026-12-10","occasionId":"dinner_date"}',
      });
      addTearDown(yesterday.dispose);
      expect(yesterday.read(todaysPlanProvider), isNull);

      final today = await containerAt(() => DateTime(2026, 12, 11, 9), {
        kTodaysPlanKey: '{"day":"2026-12-11","occasionId":"dinner_date","refines":["sea_view"]}',
      });
      addTearDown(today.dispose);
      final plan = today.read(todaysPlanProvider)!;
      expect(plan.occasionId, 'dinner_date');
      expect(plan.refines, {'sea_view'});
    });

    test('skipping keeps the question away for today with no plan', () async {
      final c = await containerAt(() => DateTime(2026, 12, 11, 9));
      addTearDown(c.dispose);
      c.read(todaysPlanProvider.notifier).skip();
      final plan = c.read(todaysPlanProvider)!;
      expect(plan.skipped, isTrue);
      expect(plan.isActive, isFalse);
    });

    test('the radius defaults to 5 km and only takes the offered values', () async {
      final c = await containerAt(() => DateTime(2026, 12, 11, 9));
      addTearDown(c.dispose);
      expect(c.read(vibeRadiusProvider), 5.0);
      c.read(vibeRadiusProvider.notifier).set(10);
      expect(c.read(vibeRadiusProvider), 10.0);
      c.read(vibeRadiusProvider.notifier).set(7);
      expect(c.read(vibeRadiusProvider), 10.0);
    });
  });

  group('server matches', () {
    Future<ProviderContainer> containerWith(Future<List<VibeMatch>> Function(ServerMatchQuery) fetch,
        {String plan = '{"day":"2026-12-11","occasionId":"drinks_friends","refines":[]}'}) async {
      SharedPreferences.setMockInitialValues({kTodaysPlanKey: plan});
      final store = await LocalStore.init();
      return ProviderContainer(overrides: [
        localStoreProvider.overrideWithValue(store),
        planClockProvider.overrideWithValue(() => DateTime(2026, 12, 11, 19)),
        devicePositionProvider.overrideWith((ref) async => ((lat: center.lat, lng: center.lng), DeviceLocationResult.granted)),
        placesProvider.overrideWith(_LocalPlaces.new),
        matchFetcherProvider.overrideWithValue(fetch),
      ]);
    }

    test('parses the server response', () {
      final got = parseServerMatches({
        'results': [
          {
            'placeId': 'a',
            'matchPercent': 86,
            'distanceKm': 1.2,
            'deal': {'id': 'o1'},
            'label': 'great_match',
            'reasonTexts': ['15% off till 7 pm', 'Great for sunset spot', 'Your vibe: easy buzz, mixed crowd', 'extra'],
            'place': {'id': 'a', 'name': 'A'},
          },
          {'placeId': 'b', 'matchPercent': 64, 'distanceKm': 0.4, 'place': {'id': 'b', 'name': 'B'}},
        ],
      });
      expect(got.map((m) => (m.place.id, m.percent, m.distanceKm, m.isBestDeal)).toList(),
          [('a', 86, 1.2, true), ('b', 64, 0.4, false)]);
      expect(got.first.label, MatchLabel.great);
      expect(got.first.reasons, ['15% off till 7 pm', 'Great for sunset spot', 'Your vibe: easy buzz, mixed crowd']);
      // No label from the server: worked out from the %.
      expect(got.last.label, MatchLabel.worthALook);
      expect(got.last.reasons, isEmpty);
      expect(() => parseServerMatches({'nope': 1}), throwsA(anything));
    });

    test('the home results come from the server, asked with the plan occasion and the rounded centre', () async {
      final asked = <ServerMatchQuery>[];
      final c = await containerWith((q) async {
        asked.add(q);
        return [
          VibeMatch(place: place('srv_a'), percent: 86, distanceKm: 1.2, isBestDeal: true),
          VibeMatch(place: place('srv_b'), percent: 64, distanceKm: 0.4, isBestDeal: true),
        ];
      });
      addTearDown(c.dispose);
      await c.read(devicePositionProvider.future);
      await c.read(serverVibeMatchesProvider.future);
      final got = c.read(vibeMatchesProvider);
      expect(asked, [(occasion: 'occ_drinks', lat: 6.01, lng: 80.25, justNow: kNoJustNowFields)]);
      expect(got.matches.map((m) => m.place.id), ['srv_a', 'srv_b']);
      expect(got.matches.map((m) => m.percent), [86, 64]);
      expect(got.bestDeal?.place.id, 'srv_a', reason: 'only the first deal is the best one');
    });

    test('the refine chips still apply to the server results', () async {
      final c = await containerWith(
        (q) async => [
          VibeMatch(place: place('no_deal'), percent: 90, distanceKm: 1),
          VibeMatch(place: place('deal', deal: true), percent: 70, distanceKm: 1, isBestDeal: true),
        ],
        plan: '{"day":"2026-12-11","occasionId":"drinks_friends","refines":["deals"]}',
      );
      addTearDown(c.dispose);
      await c.read(devicePositionProvider.future);
      await c.read(serverVibeMatchesProvider.future);
      expect(c.read(vibeMatchesProvider).matches.map((m) => m.place.id), ['deal']);
    });

    test('offline or on an error the app ranks its own places', () async {
      final c = await containerWith((q) async => throw Exception('offline'));
      addTearDown(c.dispose);
      await c.read(devicePositionProvider.future);
      expect(await c.read(serverVibeMatchesProvider.future), isNull);
      expect(c.read(vibeMatchesProvider).matches.map((m) => m.place.id), ['local_bar']);
    });
  });

  group('typed or spoken requests', () {
    test('a dinner request names the evening and any restaurant fits', () {
      expect(timeSlotForQuery('Can you find me a dinner place for tomorrow?'), 'evening');
      expect(timeSlotForQuery('breakfast near the beach'), 'morning');
      expect(timeSlotForQuery('somewhere quiet'), isNull);
      expect(categoriesForQuery('Can you find me a dinner place'), {'restaurants'});

      final dinner = buildCustomMomentFromQuery('Can you find me a dinner place', timeSlot: 'evening');
      final matches = computeVibeMatches(
        places: [place('rest', category: 'restaurants'), place('bar', category: 'bars')],
        center: center,
        radiusKm: 5,
        custom: dinner,
        timeSlot: 'evening',
      );
      expect(matches.map((m) => m.place.id), ['rest'], reason: 'an untagged restaurant still fits a dinner request');
    });

    test('choosing a request moves the time switch and shows voice results as they came', () async {
      SharedPreferences.setMockInitialValues({});
      final store = await LocalStore.init();
      final c = ProviderContainer(overrides: [
        localStoreProvider.overrideWithValue(store),
        planClockProvider.overrideWithValue(() => DateTime(2026, 12, 11, 9)),
        devicePositionProvider.overrideWith((ref) async => ((lat: center.lat, lng: center.lng), DeviceLocationResult.granted)),
        placesProvider.overrideWith(_LocalPlaces.new),
      ]);
      addTearDown(c.dispose);
      await c.read(devicePositionProvider.future);
      c.read(timeFilterProvider.notifier).state = 'morning';

      c.read(todaysPlanProvider.notifier).chooseVoiceResults('a dinner place for tomorrow', [
        VibeMatch(place: place('srv_rest', category: 'restaurants'), percent: 91, distanceKm: 0.6),
      ]);
      expect(c.read(timeFilterProvider), 'evening');
      expect(c.read(todaysPlanProvider)!.customQuery, 'a dinner place for tomorrow');
      final got = c.read(vibeMatchesProvider);
      expect(got.matches.map((m) => (m.place.id, m.percent)), [('srv_rest', 91)]);

      // Another request: its own words are ranked, not the old voice results.
      c.read(todaysPlanProvider.notifier).chooseCustom('drinks tonight');
      expect(c.read(vibeMatchesProvider).matches.map((m) => m.place.id), ['local_bar']);
    });
  });

  group('match labels', () {
    test('labels follow the spec bands', () {
      expect([100, 85, 84, 70, 69, 55, 54, 0].map(MatchLabel.forPercent), [
        MatchLabel.great,
        MatchLabel.great,
        MatchLabel.good,
        MatchLabel.good,
        MatchLabel.worthALook,
        MatchLabel.worthALook,
        MatchLabel.closest,
        MatchLabel.closest,
      ]);
      expect(MatchLabel.fromId('closest_option'), MatchLabel.closest);
      expect(MatchLabel.fromId('nope'), isNull);
    });

    VibeMatch m(String id, int pct) => VibeMatch(place: place(id), percent: pct, distanceKm: 1);

    test('under 55 is hidden unless fewer than 3 would show, then the best fill in as closest options', () {
      final enough = shownMatches([m('a', 90), m('b', 72), m('c', 60), m('d', 54), m('e', 40)]);
      expect(enough.map((x) => x.place.id), ['a', 'b', 'c']);
      final few = shownMatches([m('a', 88), m('d', 50), m('e', 45), m('f', 41)]);
      expect(few.map((x) => (x.place.id, x.label)),
          [('a', MatchLabel.great), ('d', MatchLabel.closest), ('e', MatchLabel.closest)]);
    });

    test('at most 10 cards, each with reasons from the on-device engine', () {
      final places = [for (var i = 0; i < 15; i++) place('bar_$i', category: 'bars', dLat: 0.001 * i)];
      final matches = computeVibeMatches(
          places: places, center: center, radiusKm: 5, occasion: occasionById('drinks_friends')!, timeSlot: 'evening');
      expect(matches.length, kVibeMaxMatches);
      expect(kVibeMaxMatches, 10);
      expect(matches.every((x) => x.reasons.isNotEmpty && x.reasons.length <= kMaxMatchReasons), isTrue);
    });
  });
}
