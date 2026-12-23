import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'package:spotto/core/storage/local_store.dart';
import 'package:spotto/core_engine/todays_plan.dart';
import 'package:spotto/data/models/models.dart';
import 'package:spotto/data/repositories/nearby_alerts_repository.dart';
import 'package:spotto/data/repositories/repositories.dart';
import 'package:spotto/features/traveller/discover/todays_plan_ui.dart';

class _FakeNearby extends NearbyAlertsNotifier {
  bool enableCalled = false;

  @override
  NearbyAlertsState build() => const NearbyAlertsState();

  @override
  Future<NearbyEnableResult> enable() async {
    enableCalled = true;
    state = const NearbyAlertsState(enabled: true);
    return NearbyEnableResult.enabled;
  }
}

Place _place(String id, {bool deal = false, String? dealLabel}) => Place.fromJson({
      'id': id,
      'name': 'Spot $id',
      'lat': 6.01,
      'lng': 80.25,
      'deal': {'active': deal, 'label': dealLabel},
    });

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  setUp(() {
    TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger.setMockMethodCallHandler(
      const MethodChannel('plugins.it_nomads.com/flutter_secure_storage'),
      (call) async => null,
    );
  });

  // A Friday evening.
  final friday = DateTime(2026, 12, 11, 19);

  Future<(ProviderContainer, _FakeNearby)> container({VibeMatches? vibe}) async {
    SharedPreferences.setMockInitialValues({});
    final store = await LocalStore.init();
    final fake = _FakeNearby();
    final c = ProviderContainer(overrides: [
      localStoreProvider.overrideWithValue(store),
      planClockProvider.overrideWithValue(() => friday),
      nearbyAlertsProvider.overrideWith(() => fake),
      if (vibe != null) vibeMatchesProvider.overrideWithValue(vibe),
    ]);
    return (c, fake);
  }

  Widget host(ProviderContainer c, Widget child) => UncontrolledProviderScope(
        container: c,
        child: MaterialApp(home: Scaffold(body: Align(alignment: Alignment.bottomCenter, child: child))),
      );

  testWidgets('the daily question offers Friday-evening occasions first and saves the answer', (tester) async {
    final (c, fake) = await container();
    addTearDown(c.dispose);
    await tester.pumpWidget(host(
      c,
      Builder(builder: (context) => TextButton(onPressed: () => showTodaysPlanSheet(context), child: const Text('open'))),
    ));
    await tester.tap(find.text('open'));
    await tester.pumpAndSettle();

    expect(find.text("What's the plan tonight?"), findsOneWidget);
    final chips = tester.widgetList<Widget>(find.byWidgetPredicate((w) => w.key is ValueKey<String> &&
        (w.key as ValueKey<String>).value.startsWith('plan_occasion_')));
    expect((chips.first.key as ValueKey<String>).value, 'plan_occasion_drinks_friends');

    // Travel alerts can be switched on from here.
    await tester.tap(find.byKey(const Key('plan_travel_alerts')));
    await tester.pumpAndSettle();
    // The same explained opt-in as saved-place alerts, then the switch.
    expect(find.textContaining("today's plan"), findsOneWidget);
    await tester.tap(find.text('Turn on'));
    await tester.pumpAndSettle();
    expect(fake.enableCalled, isTrue);

    await tester.tap(find.byKey(const Key('plan_occasion_drinks_friends')));
    await tester.pumpAndSettle();
    expect(find.text("What's the plan tonight?"), findsNothing, reason: 'the sheet closes on an answer');
    expect(c.read(todaysPlanProvider)?.occasionId, 'drinks_friends');
  });

  testWidgets('"Not today" skips the question for the day', (tester) async {
    final (c, _) = await container();
    addTearDown(c.dispose);
    await tester.pumpWidget(host(
      c,
      Builder(builder: (context) => TextButton(onPressed: () => showTodaysPlanSheet(context), child: const Text('open'))),
    ));
    await tester.tap(find.text('open'));
    await tester.pumpAndSettle();
    await tester.tap(find.byKey(const Key('plan_skip')));
    await tester.pumpAndSettle();
    final plan = c.read(todaysPlanProvider)!;
    expect(plan.skipped, isTrue);
    expect(plan.isActive, isFalse);
  });

  testWidgets('the plan chip asks the question, then shows the plan and its refine chips', (tester) async {
    final (c, _) = await container();
    addTearDown(c.dispose);
    var opened = 0;
    await tester.pumpWidget(host(c, PlanChipsRow(onOpenSheet: () => opened++)));
    expect(find.text("What's the plan tonight?"), findsOneWidget);
    await tester.tap(find.byKey(const Key('plan_chip')));
    expect(opened, 1);

    c.read(todaysPlanProvider.notifier).choose(occasionById('coffee_work')!);
    await tester.pump();
    expect(find.text('Tonight: Coffee & work'), findsOneWidget);
    expect(find.text('Strong Wi-Fi'), findsOneWidget);
    await tester.tap(find.byKey(const Key('plan_refine_strong_wifi')));
    await tester.pump();
    expect(c.read(todaysPlanProvider)!.refines, {'strong_wifi'});
  });

  testWidgets('the matches card counts the matches, highlights the best deal and changes the radius', (tester) async {
    final vibe = VibeMatches(
      center: (lat: 6.0, lng: 80.25),
      centerIsDevice: true,
      radiusKm: 5,
      matches: [
        VibeMatch(place: _place('garden', deal: true, dealLabel: 'Free croissant with coffee'), percent: 94, distanceKm: 0.6, isBestDeal: true),
        VibeMatch(place: _place('harbour'), percent: 89, distanceKm: 1.2),
        VibeMatch(
            place: _place('corner'),
            percent: 81,
            distanceKm: 2.4,
            reasons: const ['Live music', '15% off till 7 pm', 'Great for sunset spot', '8 min away']),
        VibeMatch(place: _place('far'), percent: 41, distanceKm: 4.4, label: MatchLabel.closest),
      ],
    );
    final (c, _) = await container(vibe: vibe);
    addTearDown(c.dispose);
    Place? opened;
    await tester.pumpWidget(host(
      c,
      VibeMatchesCard(
        timeLabel: 'evening',
        onChangePlan: () {},
        onOpenPlace: (p) => opened = p,
      ),
    ));
    expect(find.text('4 spots match your vibe'), findsOneWidget);
    expect(find.text('Within 5 km · evening'), findsOneWidget);
    // Each card shows its match %, its label and up to 3 reasons.
    expect(find.text('94% vibe match · 0.6 km · Great match'), findsOneWidget);
    expect(find.text('81% vibe match · 2.4 km · Good match'), findsOneWidget);
    expect(find.text('Live music · 15% off till 7 pm · Great for sunset spot'), findsOneWidget);
    expect(find.text('Free croissant with coffee'), findsOneWidget);

    await tester.tap(find.byKey(const Key('vibe_match_garden')));
    expect(opened?.id, 'garden');

    await tester.tap(find.byKey(const Key('vibe_radius_10')));
    await tester.pump();
    expect(c.read(vibeRadiusProvider), 10.0);

    await tester.scrollUntilVisible(find.byKey(const Key('vibe_match_far')), 40, scrollable: find.byType(Scrollable).last);
    expect(find.text('41% vibe match · 4.4 km · Closest option'), findsOneWidget);
  });

  testWidgets('the For you slide summarises the matches and opens the full list', (tester) async {
    final vibe = VibeMatches(
      center: (lat: 6.0, lng: 80.25),
      centerIsDevice: true,
      radiusKm: 5,
      matches: [
        VibeMatch(place: _place('garden', deal: true, dealLabel: 'Free croissant'), percent: 94, distanceKm: 0.6, isBestDeal: true),
        VibeMatch(place: _place('harbour'), percent: 89, distanceKm: 1.2),
      ],
    );
    final (c, _) = await container(vibe: vibe);
    addTearDown(c.dispose);
    await tester.pumpWidget(host(
      c,
      Builder(
        builder: (context) => VibeSummarySlide(
          timeLabel: 'evening',
          onTap: () => showVibeMatchesSheet(context, timeLabel: 'evening', onChangePlan: () {}, onOpenPlace: (_) {}),
        ),
      ),
    ));
    expect(find.text('2 spots match your vibe'), findsOneWidget);
    expect(find.textContaining('Best deal: Spot garden'), findsOneWidget);

    await tester.tap(find.text('2 spots match your vibe'));
    await tester.pumpAndSettle();
    expect(find.byKey(const Key('vibe_matches_card')), findsOneWidget);
    // "Show all spots" is shared with the map.
    expect(c.read(vibeShowAllProvider), isFalse);
    await tester.tap(find.byKey(const Key('vibe_show_all')));
    await tester.pump();
    expect(c.read(vibeShowAllProvider), isTrue);
  });

  testWidgets('with no matches the card offers a wider radius', (tester) async {
    final (c, _) = await container(vibe: const VibeMatches(center: (lat: 6.0, lng: 80.25), radiusKm: 5));
    addTearDown(c.dispose);
    await tester.pumpWidget(host(
      c,
      VibeMatchesCard(timeLabel: 'evening', onChangePlan: () {}, onOpenPlace: (_) {}),
    ));
    expect(find.text('No spots match within 5 km'), findsOneWidget);
    await tester.tap(find.byKey(const Key('vibe_try_wider')));
    await tester.pump();
    expect(c.read(vibeRadiusProvider), 10.0);
  });
}
