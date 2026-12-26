// Sponsored places are labelled wherever they are shown as paid, and kept
// out of lists ranked by match (build spec section 8, product scope 19.4).

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'package:spotto/core/storage/local_store.dart';
import 'package:spotto/core/widgets/map_marker.dart';
import 'package:spotto/core_engine/sponsored_slots.dart';
import 'package:spotto/core_engine/todays_plan.dart';
import 'package:spotto/data/models/models.dart';
import 'package:spotto/data/repositories/repositories.dart';
import 'package:spotto/features/traveller/discover/todays_plan_ui.dart';

const center = (lat: 6.0100, lng: 80.2500);

Place place(
  String id, {
  double dLat = 0.005,
  String category = 'bars',
  List<String> tags = const [],
  bool deal = false,
  double rating = 4.5,
  bool sponsored = false,
  DateTime? boostedUntil,
}) =>
    Place.fromJson({
      'id': id,
      'name': 'Place $id',
      'lat': center.lat + dLat,
      'lng': center.lng,
      'categoryId': category,
      'tags': tags,
      'openNow': true,
      'rating': rating,
      'bestTimes': ['evening'],
      'deal': {'active': deal, 'label': deal ? '20% off' : null},
      'isSponsored': sponsored,
      if (boostedUntil != null) ...{'isBoosted': true, 'boostedUntil': boostedUntil.toUtc().toIso8601String()},
    });

Widget _wrap(Widget child) => MaterialApp(home: Scaffold(body: Center(child: child)));

void main() {
  group('map pins', () {
    testWidgets('a sponsored round pin has the Ad label drawn on it', (tester) async {
      await tester.pumpWidget(_wrap(const PlacePinMarker(
        color: Colors.teal,
        icon: Icons.local_bar,
        hasDeal: false,
        emphasized: true,
        isSponsored: true,
      )));
      expect(find.byKey(const Key('sponsored_pin_label')), findsOneWidget);
      expect(find.text(kSponsoredPinShortLabel), findsOneWidget);
    });

    testWidgets('an organic round pin has no sponsored label', (tester) async {
      await tester.pumpWidget(_wrap(const PlacePinMarker(
        color: Colors.teal,
        icon: Icons.local_bar,
        hasDeal: true,
        emphasized: true,
      )));
      expect(find.byKey(const Key('sponsored_pin_label')), findsNothing);
    });

    testWidgets('the gold sponsored banner says Sponsored, not "For you"', (tester) async {
      await tester.pumpWidget(_wrap(const SpotBannerMarker(
        name: 'Beach Bar',
        color: Colors.teal,
        icon: Icons.local_bar,
        matchesInterest: true,
        isSponsoredMatch: true,
      )));
      expect(find.text(kSponsoredPinLabel), findsOneWidget);
      expect(find.text('FOR YOU'), findsNothing);
    });

    testWidgets('an organic banner has no sponsored label', (tester) async {
      await tester.pumpWidget(_wrap(const SpotBannerMarker(
        name: 'Beach Bar',
        color: Colors.teal,
        icon: Icons.local_bar,
        matchesInterest: true,
      )));
      expect(find.byKey(const Key('sponsored_pin_label')), findsNothing);
    });

    testWidgets("the plan's sponsored % pin is labelled; ranked % pins are not", (tester) async {
      await tester.pumpWidget(_wrap(const VibePinMarker(percent: 81, sponsored: true)));
      expect(find.text('81%'), findsOneWidget);
      expect(find.text(kSponsoredPinLabel), findsOneWidget);

      await tester.pumpWidget(_wrap(const VibePinMarker(percent: 81)));
      expect(find.byKey(const Key('sponsored_pin_label')), findsNothing);
    });
  });

  group("today's plan ranking", () {
    final drinks = occasionById('drinks_friends')!;

    test('scoring ignores sponsorship', () {
      final organic = computeVibeMatchSlots(
          places: [place('a')], center: center, radiusKm: 5, occasion: drinks, timeSlot: 'evening');
      final paid = computeVibeMatchSlots(
          places: [place('a', sponsored: true)], center: center, radiusKm: 5, occasion: drinks, timeSlot: 'evening');
      expect(paid.sponsored!.percent, organic.ranked.single.percent);
    });

    test('a sponsored spot is kept out of the ranked list and shown in its own slot', () {
      final places = [
        place('top_sponsor', tags: ['craft-cocktails', 'nightlife', 'social'], sponsored: true),
        place('organic_1', tags: ['craft-cocktails', 'nightlife']),
        place('organic_2', rating: 3.5),
        place('weaker_sponsor', rating: 3.0, sponsored: true),
      ];
      final slots =
          computeVibeMatchSlots(places: places, center: center, radiusKm: 5, occasion: drinks, timeSlot: 'evening');

      expect(slots.ranked.map((m) => m.place.id), ['organic_1', 'organic_2']);
      expect(slots.ranked.any((m) => m.place.isSponsored), isFalse);
      expect(slots.sponsored?.place.id, 'top_sponsor', reason: 'the best-fitting sponsor fills the one slot');

      // The organic order is what it would be with no sponsors at all.
      final noSponsors = computeVibeMatches(
          places: organicOnly(places), center: center, radiusKm: 5, occasion: drinks, timeSlot: 'evening');
      expect(slots.ranked.map((m) => m.place.id), noSponsors.map((m) => m.place.id));
      expect(
        computeVibeMatches(places: places, center: center, radiusKm: 5, occasion: drinks, timeSlot: 'evening')
            .map((m) => m.place.id),
        ['organic_1', 'organic_2'],
      );
    });

    test('a sponsor never takes the best-deal badge in the ranked list', () {
      final slots = computeVibeMatchSlots(
        places: [
          place('sponsor_deal', deal: true, sponsored: true, tags: ['craft-cocktails', 'nightlife', 'social']),
          place('organic_deal', deal: true),
        ],
        center: center,
        radiusKm: 5,
        occasion: drinks,
        timeSlot: 'evening',
      );
      expect(slots.ranked.single.place.id, 'organic_deal');
      expect(slots.ranked.single.isBestDeal, isTrue);
      expect(slots.sponsored?.isBestDeal, isFalse);
    });

    test('a sponsor that does not fit the plan gets no slot', () {
      final slots = computeVibeMatchSlots(
        places: [place('organic'), place('cafe_sponsor', category: 'coffee', sponsored: true)],
        center: center,
        radiusKm: 5,
        occasion: drinks,
        timeSlot: 'evening',
      );
      expect(slots.sponsored, isNull);
      expect(slots.ranked.map((m) => m.place.id), ['organic']);
    });
  });

  group('Spots helpers', () {
    test('organicOnly drops sponsored places and keeps the order', () {
      final list = [place('a'), place('s1', sponsored: true), place('b'), place('s2', sponsored: true)];
      expect(organicOnly(list).map((p) => p.id), ['a', 'b']);
      expect(sponsoredSlot(list).map((p) => p.id), ['s1', 's2']);
      expect(sponsoredSlot(list, limit: 1).map((p) => p.id), ['s1']);
    });

    test('a sponsored place reaches the app from either server field', () {
      expect(Place.fromJson({'id': 'x', 'name': 'X', 'isSponsored': true}).isSponsored, isTrue);
      expect(Place.fromJson({'id': 'x', 'name': 'X', 'sponsored': true}).isSponsored, isTrue);
      expect(Place.fromJson({'id': 'x', 'name': 'X'}).isSponsored, isFalse);
    });
  });

  group('plan matches card', () {
    TestWidgetsFlutterBinding.ensureInitialized();
    setUp(() {
      TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger.setMockMethodCallHandler(
        const MethodChannel('plugins.it_nomads.com/flutter_secure_storage'),
        (call) async => null,
      );
    });

    testWidgets('shows the sponsored spot apart from the ranked rows, labelled', (tester) async {
      SharedPreferences.setMockInitialValues({});
      final store = await LocalStore.init();
      final vibe = VibeMatches(
        center: center,
        centerIsDevice: true,
        radiusKm: 5,
        matches: [
          VibeMatch(place: place('one'), percent: 90, distanceKm: 0.5),
          VibeMatch(place: place('two'), percent: 70, distanceKm: 0.8),
        ],
        sponsored: VibeMatch(place: place('paid', sponsored: true), percent: 75, distanceKm: 0.6),
      );
      final c = ProviderContainer(overrides: [
        localStoreProvider.overrideWithValue(store),
        vibeMatchesProvider.overrideWithValue(vibe),
      ]);
      addTearDown(c.dispose);

      await tester.pumpWidget(UncontrolledProviderScope(
        container: c,
        child: MaterialApp(
          home: Scaffold(
            body: SingleChildScrollView(
              child: VibeMatchesCard(timeLabel: 'evening', onOpenPlace: (_) {}, onChangePlan: () {}, listMaxHeight: 400),
            ),
          ),
        ),
      ));
      await tester.pumpAndSettle();

      expect(find.byKey(const Key('vibe_match_one')), findsOneWidget);
      expect(find.byKey(const Key('vibe_match_two')), findsOneWidget);
      expect(find.byKey(const Key('vibe_match_paid')), findsNothing, reason: 'not interleaved into the ranking');
      final slot = find.byKey(const Key('vibe_sponsored_paid'));
      expect(slot, findsOneWidget);
      expect(find.descendant(of: slot, matching: find.text('Sponsored')), findsOneWidget);
      // It sits after the ranked rows, not between them.
      expect(tester.getTopLeft(slot).dy, greaterThan(tester.getTopLeft(find.byKey(const Key('vibe_match_two'))).dy));
      // Ranked rows carry no sponsored label.
      expect(find.text('Sponsored'), findsOneWidget);
    });
  });

  group('profile boosts', () {
    final now = DateTime.utc(2026, 12, 24, 12);

    test('a live boost goes first in the sponsored slot', () {
      final places = [
        place('a', sponsored: true),
        place('b', sponsored: true, boostedUntil: now.add(const Duration(days: 3))),
        place('c'),
      ];
      expect(sponsoredSlot(places, now: now).map((p) => p.id), ['b', 'a']);
      expect(organicOnly(places).map((p) => p.id), ['c']);
    });

    test('an ended boost keeps the given order', () {
      final places = [
        place('a', sponsored: true),
        place('b', sponsored: true, boostedUntil: now.subtract(const Duration(hours: 1))),
      ];
      expect(sponsoredSlot(places, now: now).map((p) => p.id), ['a', 'b']);
    });

    test('the plan slot picks the boosted match but keeps the ranking', () {
      final sorted = [
        VibeMatch(place: place('one'), percent: 90, distanceKm: 0.5),
        VibeMatch(place: place('paid', sponsored: true), percent: 85, distanceKm: 0.4),
        VibeMatch(place: place('boosted', sponsored: true, boostedUntil: now.add(const Duration(days: 1))),
            percent: 60, distanceKm: 0.9),
      ];
      final slots = splitSponsoredMatches(sorted, trim: false, now: now);
      expect(slots.sponsored?.place.id, 'boosted');
      expect(slots.ranked.map((m) => m.place.id), ['one']);
    });
  });
}
