// Discovery merchandising in the app: parsing GET /api/v1/discovery, which
// items show on which day and where, the Today's-plan order, what choosing
// an admin's option does, and the sheet using the admin's list.

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'package:spotto/core/storage/local_store.dart';
import 'package:spotto/core_engine/discovery_slots.dart';
import 'package:spotto/core_engine/moment_override.dart';
import 'package:spotto/core_engine/todays_plan.dart';
import 'package:spotto/data/catalog/discovery.dart';
import 'package:spotto/data/repositories/discovery_repository.dart';
import 'package:spotto/data/repositories/nearby_alerts_repository.dart';
import 'package:spotto/data/repositories/repositories.dart';
import 'package:spotto/features/traveller/discover/todays_plan_ui.dart';

class _FakeDiscovery extends DiscoveryNotifier {
  _FakeDiscovery(this.feed);
  final DiscoveryFeed? feed;

  @override
  DiscoveryFeed? build() => feed;
}

class _FakeNearby extends NearbyAlertsNotifier {
  @override
  NearbyAlertsState build() => const NearbyAlertsState();
}

Map<String, dynamic> _body() => {
      'today': '2027-01-13',
      'tzOffsetMinutes': 330,
      'slots': {
        'todays_plan': [
          {
            'key': 'poya_temples',
            'label': 'Poya day temples',
            'icon': 'temple',
            'moment': 'explore',
            'startsOn': '2027-01-13',
            'endsOn': '2027-01-13',
            'areas': [
              {'id': 'area_kandy', 'name': 'Kandy', 'lat': 7.2936, 'lng': 80.6413, 'radiusKm': 10},
            ],
            'translations': {
              'si': {'label': 'පොහොය දින පන්සල්'},
            },
            'builtIn': false,
            'edited': true,
          },
          {'key': 'drinks_friends', 'label': 'Drinks with friends', 'moment': 'drinks_friends', 'builtIn': true, 'edited': false},
          {'key': 'dinner_date', 'label': "Valentine's dinner", 'moment': 'dinner_date', 'builtIn': true, 'edited': true},
          {'key': 'coffee_work', 'label': 'Coffee & work', 'moment': 'coffee_work', 'builtIn': true, 'edited': false},
          {'key': 'nye_parties', 'label': "New Year's Eve parties", 'query': 'party', 'tags': ['nightlife', 'dj'], 'builtIn': false, 'edited': true},
          {'key': 'broken', 'label': ''},
          {
            'key': 'nowhere',
            'label': 'Nowhere',
            'areas': [
              {'id': 'x'},
            ],
          },
        ],
        'search_suggestion': [
          {'key': 'perahera', 'label': 'Esala Perahera', 'query': 'perahera', 'icon': 'festival', 'startsOn': '2027-08-01', 'endsOn': '2027-08-10'},
          {'key': 'galle', 'label': 'Galle', 'query': 'Galle', 'icon': 'fort', 'builtIn': true},
        ],
        'guide_prompt': [
          {'key': 'deals_now', 'label': 'Any deals on right now?', 'builtIn': true},
        ],
      },
    };

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  setUp(() {
    TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger.setMockMethodCallHandler(
      const MethodChannel('plugins.it_nomads.com/flutter_secure_storage'),
      (call) async => null,
    );
  });

  final feed = DiscoveryFeed.tryParse(_body())!;
  // 00:15 on 13 Jan in Sri Lanka (still the 12th in UTC).
  final poyaNight = DateTime.utc(2027, 1, 12, 18, 45);
  const kandy = (lat: 7.2950, lng: 80.6350);
  const galle = (lat: 6.0240, lng: 80.2196);

  group('DiscoveryFeed', () {
    test('parses items and skips broken ones; missing slots stay missing', () {
      final plan = feed.slots[DiscoverySlot.todaysPlan]!;
      expect(plan.map((i) => i.key), ['poya_temples', 'drinks_friends', 'dinner_date', 'coffee_work', 'nye_parties']);
      expect(plan.first.areas.single.id, 'area_kandy');
      expect(plan.first.labelFor('si'), 'පොහොය දින පන්සල්');
      expect(plan.first.labelFor('de'), 'Poya day temples');
      expect(plan[4].planPhrase, 'party nightlife dj');
      expect(feed.slots.containsKey(DiscoverySlot.guidePromptRainy), isFalse);
      expect(feed.visible(DiscoverySlot.guidePromptRainy, poyaNight), isNull, reason: 'older server: keep the bundled list');
      expect(DiscoveryFeed.tryParse({'nope': 1}), isNull);
    });

    test('dates follow the Sri Lanka calendar', () {
      expect(feed.dayAt(poyaNight), '2027-01-13');
      final keys = feed.visible(DiscoverySlot.todaysPlan, poyaNight, lat: kandy.lat, lng: kandy.lng)!.map((i) => i.key);
      expect(keys, contains('poya_temples'));
      final dayBefore = DateTime.utc(2027, 1, 12, 18, 0); // 23:30 on the 12th in SL
      expect(feed.visible(DiscoverySlot.todaysPlan, dayBefore, lat: kandy.lat, lng: kandy.lng)!.map((i) => i.key),
          isNot(contains('poya_temples')));
      expect(feed.visible(DiscoverySlot.searchSuggestion, poyaNight)!.map((i) => i.key), ['galle'],
          reason: 'the Perahera search waits for August');
      expect(feed.visible(DiscoverySlot.searchSuggestion, DateTime.utc(2027, 8, 5))!.first.key, 'perahera');
    });

    test('area-targeted items show only inside their areas', () {
      List<String> at(({double lat, double lng})? p) => feed
          .visible(DiscoverySlot.todaysPlan, poyaNight, lat: p?.lat, lng: p?.lng)!
          .map((i) => i.key)
          .toList();
      expect(at(kandy), contains('poya_temples'));
      expect(at(galle), isNot(contains('poya_temples')));
      expect(at(null), isNot(contains('poya_temples')), reason: 'no position: not shown');
      expect(at(galle), contains('drinks_friends'));
    });
  });

  test('planItemsForDay: dated first, then the time-of-day plans, then the rest in admin order', () {
    final items = feed.slots[DiscoverySlot.todaysPlan]!;
    final fridayEvening = DateTime(2027, 1, 15, 19);
    expect(planItemsForDay(items, fridayEvening).map((i) => i.key),
        ['poya_temples', 'drinks_friends', 'dinner_date', 'coffee_work', 'nye_parties']);
    final morning = DateTime(2027, 1, 13, 9);
    expect(planItemsForDay(items, morning).map((i) => i.key),
        ['poya_temples', 'coffee_work', 'drinks_friends', 'dinner_date', 'nye_parties']);
  });

  test('TodaysPlan keeps the option and its wording across a restart', () {
    const p = TodaysPlan(day: '2027-01-13', occasionId: 'explore', itemKey: 'poya_temples', label: 'Poya day temples');
    final back = TodaysPlan.fromJson(p.toJson());
    expect(back.itemKey, 'poya_temples');
    expect(back.label, 'Poya day temples');
    expect(back.withRefines({'deals'}).label, 'Poya day temples');
  });

  Future<ProviderContainer> container({DiscoveryFeed? discovery, DateTime? now}) async {
    SharedPreferences.setMockInitialValues({});
    final store = await LocalStore.init();
    return ProviderContainer(overrides: [
      localStoreProvider.overrideWithValue(store),
      planClockProvider.overrideWithValue(() => now ?? poyaNight),
      nearbyAlertsProvider.overrideWith(_FakeNearby.new),
      discoveryProvider.overrideWith(() => _FakeDiscovery(discovery)),
      mapCenterProvider.overrideWith(() => _FixedCenter(kandy)),
      devicePositionProvider.overrideWith((ref) async => ((lat: 0.0, lng: 0.0), DeviceLocationResult.unavailable)),
    ]);
  }

  group('choosing an admin option', () {
    test('one that reuses a plan matches like it, under its own name', () async {
      final c = await container(discovery: feed);
      addTearDown(c.dispose);
      final poya = feed.slots[DiscoverySlot.todaysPlan]!.first;
      c.read(todaysPlanProvider.notifier).chooseItem(poya, label: poya.labelFor('en'));
      await Future<void>.delayed(Duration.zero);
      final plan = c.read(todaysPlanProvider)!;
      expect(plan.occasionId, 'explore');
      expect(plan.occasion?.id, 'explore', reason: 'server matching and refine chips come from the plan');
      expect(plan.itemKey, 'poya_temples');
      expect(plan.label, 'Poya day temples');
      expect(c.read(momentOverrideProvider).activeMoment?.title, 'Poya day temples');
    });

    test('an untouched built-in keeps the app wording', () async {
      final c = await container(discovery: feed);
      addTearDown(c.dispose);
      final drinks = feed.slots[DiscoverySlot.todaysPlan]![1];
      c.read(todaysPlanProvider.notifier).chooseItem(drinks, label: drinks.label);
      expect(c.read(todaysPlanProvider)!.label, isNull);
      expect(c.read(todaysPlanProvider)!.occasionId, 'drinks_friends');
    });

    test('a typed one runs its phrase', () async {
      final c = await container(discovery: feed);
      addTearDown(c.dispose);
      final nye = feed.slots[DiscoverySlot.todaysPlan]![4];
      c.read(todaysPlanProvider.notifier).chooseItem(nye, label: nye.label);
      final plan = c.read(todaysPlanProvider)!;
      expect(plan.occasionId, isNull);
      expect(plan.customQuery, 'party nightlife dj');
      expect(plan.isActive, isTrue);
      expect(plan.label, "New Year's Eve parties");
    });
  });

  test('discoverySlotProvider: null without a list, else today\'s items where the traveller is', () async {
    final none = await container();
    addTearDown(none.dispose);
    expect(none.read(discoverySlotProvider(DiscoverySlot.todaysPlan)), isNull);

    final c = await container(discovery: feed);
    addTearDown(c.dispose);
    final keys = c.read(discoverySlotProvider(DiscoverySlot.todaysPlan))!.map((i) => i.key);
    expect(keys, contains('poya_temples'), reason: 'the map centre is in Kandy');
  });

  testWidgets('the plan sheet shows the admin options, translated wording and all', (tester) async {
    final c = await container(discovery: feed);
    addTearDown(c.dispose);
    await tester.pumpWidget(UncontrolledProviderScope(
      container: c,
      child: MaterialApp(
        home: Scaffold(
          body: Builder(
            builder: (context) => TextButton(onPressed: () => showTodaysPlanSheet(context), child: const Text('open')),
          ),
        ),
      ),
    ));
    await tester.tap(find.text('open'));
    await tester.pumpAndSettle();
    expect(find.text('Poya day temples'), findsOneWidget);
    expect(find.text("Valentine's dinner"), findsOneWidget);
    expect(find.text('Drinks with friends'), findsOneWidget, reason: 'untouched built-in: app wording');
    expect(find.byKey(const Key('plan_occasion_family_dinner')), findsNothing, reason: 'not in the admin list');
    await tester.tap(find.byKey(const Key('plan_occasion_poya_temples')));
    await tester.pumpAndSettle();
    expect(c.read(todaysPlanProvider)?.itemKey, 'poya_temples');
    await tester.pump(const Duration(milliseconds: 100));
  });
}

class _FixedCenter extends MapCenterNotifier {
  _FixedCenter(this.at);
  final LatLngAt at;

  @override
  LatLngAt? build() => at;
}
