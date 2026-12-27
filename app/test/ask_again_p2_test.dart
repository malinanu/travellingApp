// Ask-again P2 (features/traveller/vibe/ask_again_prompts.dart): when U7
// (interests) was skipped, back on the list after opening a live-music,
// party, drinks, sunset, brunch, work-café, dessert or activity place,
// "Want more nights like this? Tell us what you're into." with "Pick my
// interests", which opens U7 with that chip picked. Shares the ask-again
// rules: never in the first session, one per session, "Not now" hides it
// for 14 days and 3 taps stop it.

import 'dart:convert';
import 'dart:io';

import 'package:dio/dio.dart';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:go_router/go_router.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'package:spotto/core/analytics/place_events.dart';
import 'package:spotto/core/api/api_client.dart';
import 'package:spotto/core/storage/local_store.dart';
import 'package:spotto/core/widgets/pill.dart';
import 'package:spotto/core_engine/engine_events.dart';
import 'package:spotto/data/catalog/spotto_taxonomy.dart';
import 'package:spotto/data/models/models.dart';
import 'package:spotto/data/repositories/match_profile_repository.dart';
import 'package:spotto/data/repositories/repositories.dart';
import 'package:spotto/data/repositories/spotto_taxonomy_repository.dart';
import 'package:spotto/features/traveller/onboarding/locals_onboarding_screen.dart';
import 'package:spotto/features/traveller/place_detail/business_drawer.dart';
import 'package:spotto/features/traveller/vibe/ask_again_prompts.dart';
import 'package:spotto/features/traveller/vibe/finish_vibe.dart';

final _tx = SpottoTaxonomy.tryParse(File('assets/taxonomy/taxonomy.json').readAsStringSync())!;

// Tuesday 23 Dec 2026, 20:00 and 10:00 in Colombo.
final _evening = DateTime.utc(2026, 12, 23, 14, 30);
final _morning = DateTime.utc(2026, 12, 23, 4, 30);

Map<String, dynamic> _profile({List<String> skipped = const ['U7'], String kind = 'local'}) => {
  'exists': true,
  'onboarding_completed_at': '2026-12-20T10:00:00Z',
  'profile_completion': 86,
  'skipped_questions': skipped,
  'user_kind': kind,
  'answers': {
    'home_area': 'area_colombo_03',
    'company': ['comp_friends'],
  },
};

Place _place({String category = '', String type = 'Bar', List<String> tags = const []}) =>
    Place.fromJson({'id': 'plc_1', 'name': 'Harbour Spot', 'type': type, 'categoryId': category, 'tags': tags});

final _liveMusic = _place(category: 'live-music', tags: ['Live music Fridays']);

class _Harness {
  final LocalStore store;
  final List<Map<String, dynamic>> puts = [];
  final EngineEventTracker events = EngineEventTracker(send: (_) async {}, autoFlush: false);
  _Harness(this.store);

  List<String> get eventKinds => [for (final e in events.queued) e['kind'] as String];
}

Future<_Harness> _harness({
  Map<String, dynamic>? profile,
  int sessionsBefore = 3,
  Map<String, dynamic> extra = const {},
}) async {
  SharedPreferences.setMockInitialValues({
    StoreKeys.installed: true,
    StoreKeys.matchProfile: jsonEncode(profile ?? _profile()),
    if (sessionsBefore > 0)
      StoreKeys.finishVibe: jsonEncode({'sessions': sessionsBefore, 'first_session': 1, ...extra}),
  });
  TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger.setMockMethodCallHandler(
    const MethodChannel('plugins.it_nomads.com/flutter_secure_storage'),
    (call) async => call.method == 'read' && call.arguments['key'] == StoreKeys.token ? 'token' : null,
  );
  return _Harness(await LocalStore.init());
}

/// A results list with one row; tapping the row stands in for opening the
/// place's sheet and closing it again (the drawer calls maybeAskMoreLikeThis
/// once it has closed).
Widget _app(
  _Harness h, {
  required Place place,
  DateTime? now,
  PlaceEventSource source = PlaceEventSource.list,
  bool realDrawer = false,
}) {
  final api = ApiClient(h.store);
  api.dio.interceptors.add(
    InterceptorsWrapper(
      onRequest: (options, handler) {
        if (options.path == kMatchProfilePath && options.method == 'PUT') {
          final body = jsonDecode(jsonEncode(options.data)) as Map<String, dynamic>;
          h.puts.add(body);
          final before = h.store.getJson(StoreKeys.matchProfile)!;
          handler.resolve(
            Response(
              requestOptions: options,
              statusCode: 200,
              data: {...before, 'answers': body['answers'], 'skipped_questions': <String>[], 'profile_completion': 100},
            ),
          );
          return;
        }
        handler.reject(DioException(requestOptions: options, message: 'offline (test)'));
      },
    ),
  );
  final router = GoRouter(
    initialLocation: '/t',
    routes: [
      GoRoute(
        path: '/t',
        builder: (context, _) => Scaffold(
          body: Column(
            children: [
              const Text('Results'),
              TextButton(
                key: const Key('result_row'),
                onPressed: () => realDrawer
                    ? showBusinessDrawer(context, place, source: source)
                    : maybeAskMoreLikeThis(context, ProviderScope.containerOf(context), place, source: source),
                child: Text(place.name),
              ),
            ],
          ),
        ),
      ),
      // Mirrors app/router.dart's /t/vibe/finish.
      GoRoute(
        path: '/t/vibe/finish',
        builder: (context, state) {
          final q = state.uri.queryParameters;
          final steps = [for (final s in (q['steps'] ?? '').split(',')) ?int.tryParse(s)];
          final pick = [
            for (final id in (q['pick'] ?? '').split(','))
              if (id.isNotEmpty) id,
          ];
          return LocalsOnboardingScreen(onlySteps: steps, pickInterests: pick);
        },
      ),
    ],
  );
  return ProviderScope(
    overrides: [
      localStoreProvider.overrideWithValue(h.store),
      apiProvider.overrideWithValue(api),
      bundledTaxonomyLoaderProvider.overrideWithValue(() async => _tx),
      finishVibeClockProvider.overrideWithValue(() => now ?? _evening),
      engineEventsProvider.overrideWithValue(h.events),
    ],
    child: MaterialApp.router(routerConfig: router),
  );
}

Future<void> _backOnList(WidgetTester tester) async {
  await tester.tap(find.byKey(const Key('result_row')));
  await tester.pumpAndSettle();
}

final _prompt = find.byKey(const Key('more_like_this_prompt'));

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  group('rules', () {
    test('the occasion: the results\' own, else guessed from the place', () {
      // Today's plan results that P2 follows win over the place's own tags.
      expect(moreLikeThisOccasion(_liveMusic, resultsOccasion: 'occ_work_cafe'), 'occ_work_cafe');
      // Ones it doesn't follow (a dinner date) fall back to the place.
      expect(moreLikeThisOccasion(_liveMusic, resultsOccasion: 'occ_date_night'), 'occ_live_music');
      expect(moreLikeThisOccasion(_place(tags: ['Live band Saturdays'])), 'occ_live_music');
      expect(moreLikeThisOccasion(_place(category: 'nightlife')), 'occ_party');
      expect(moreLikeThisOccasion(_place(type: 'Club', tags: ['DJ nights'])), 'occ_party');
      expect(moreLikeThisOccasion(_place(category: 'bars')), 'occ_drinks');
      expect(moreLikeThisOccasion(_place(type: 'Lounge', tags: ['craft-cocktails'])), 'occ_drinks');
      expect(moreLikeThisOccasion(_place(type: 'Beach shack', tags: ['sunset-spot'])), 'occ_sunset');
      expect(moreLikeThisOccasion(_place(type: 'Cafe', tags: ['Weekend brunch'])), 'occ_brunch');
      expect(moreLikeThisOccasion(_place(type: 'Cafe', tags: ['coworking'])), 'occ_work_cafe');
      expect(moreLikeThisOccasion(_place(type: 'Gelato', tags: ['Ice cream'])), 'occ_dessert');
      expect(moreLikeThisOccasion(_place(category: 'museums', type: 'Museum')), 'occ_activity');
      expect(moreLikeThisOccasion(_place(category: 'restaurants', type: 'Restaurant')), isNull);
      expect(moreLikeThisOccasion(_place(category: 'pharmacies', type: 'Pharmacy')), isNull);
    });

    test('"nights" in the evening and late, "spots" the rest of the day', () {
      expect(moreLikeThisTitle(_tx.timeBlockAt(_evening)), 'Want more nights like this?');
      expect(moreLikeThisTitle(_tx.timeBlockAt(DateTime.utc(2026, 12, 23, 18, 0))), 'Want more nights like this?');
      expect(moreLikeThisTitle(_tx.timeBlockAt(_morning)), 'Want more spots like this?');
      // 17:30 is the sunset block: still "spots".
      expect(moreLikeThisTitle(_tx.timeBlockAt(DateTime.utc(2026, 12, 23, 12, 0))), 'Want more spots like this?');
    });

    test('the chip to pre-pick comes from the U7 chips this user sees', () {
      final local = u7ChipsFor(_tx, visitor: false);
      expect(interestChipForOccasion(local, 'occ_live_music'), 'int_live_music');
      expect(interestChipForOccasion(local, 'occ_party'), 'int_dj_dancing');
      expect(interestChipForOccasion(local, 'occ_work_cafe'), 'int_working_from_cafes');
      expect(interestChipForOccasion(local, 'occ_brunch'), 'int_brunch');
      expect(interestChipForOccasion(local, 'occ_sunset'), 'int_sunset_spots');
      expect(interestChipForOccasion(local, 'occ_dessert'), 'int_desserts');
      expect(interestChipForOccasion(local, 'occ_activity'), 'int_activities_classes');
      // No U7 chip sets drinks: U7 opens with nothing picked.
      expect(interestChipForOccasion(local, 'occ_drinks'), isNull);
      // Visitors see the trip chips.
      expect(interestChipForOccasion(u7ChipsFor(_tx, visitor: true), 'occ_sunset'), 'int_viewpoints');
    });

    test('shares the interests question\'s rules', () {
      const later = FinishVibeState(session: 2, firstSession: 1);
      expect(canAskVibePrompt(VibePrompt.interests, ['U7'], later, _evening), isTrue);
      expect(canAskVibePrompt(VibePrompt.interests, ['U5'], later, _evening), isFalse, reason: 'U7 answered');
      expect(
        canAskVibePrompt(VibePrompt.interests, ['U7'], const FinishVibeState(session: 1, firstSession: 1), _evening),
        isFalse,
        reason: 'never in the first session',
      );
      expect(canAskVibePrompt(VibePrompt.interests, ['U7'], later.copyWith(notNow: {'U7': 3}), _evening), isFalse);
    });
  });

  group('back on the list', () {
    testWidgets('skipped U7, a live-music place: asks, and opens U7 with Live music picked', (tester) async {
      final h = await _harness();
      await tester.pumpWidget(_app(h, place: _liveMusic));
      await tester.pumpAndSettle();
      await _backOnList(tester);
      expect(_prompt, findsOneWidget);
      expect(find.text('Want more nights like this?'), findsOneWidget);
      expect(find.text('Tell us what you\'re into.'), findsOneWidget);
      expect(h.eventKinds, ['prompt_shown']);
      expect(h.events.queued.single['data'], {'prompt': 'more_like_this', 'occasion': 'occ_live_music'});

      await tester.tap(find.byKey(const Key('more_like_this_pick')));
      await tester.pumpAndSettle();
      expect(find.text('What are you into?'), findsOneWidget);
      final live = tester.widget<Pill>(find.widgetWithText(Pill, 'Live music'));
      expect(live.selected, isTrue);
      expect(tester.widget<Pill>(find.widgetWithText(Pill, 'Brunch')).selected, isFalse);
      expect(h.eventKinds, ['prompt_shown', 'prompt_accepted']);
      // Counted as this session's prompt; no "Not now".
      final saved = h.store.getJson(StoreKeys.finishVibe)!;
      expect(saved['last_prompt_day'], '2026-12-23');
      expect(saved['not_now'], isEmpty);

      // Saving U7 answers it, so P2 is gone for good.
      await tester.tap(find.text('Continue'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Save my vibe'));
      await tester.pumpAndSettle();
      expect(h.puts.single['answers']['interests'], ['int_live_music']);
      expect(h.store.getJson(StoreKeys.matchProfile)!['skipped_questions'], isEmpty);
      await _backOnList(tester);
      expect(_prompt, findsNothing);
    });

    testWidgets('shows once the place sheet has closed, not on it', (tester) async {
      final h = await _harness();
      await tester.pumpWidget(_app(h, place: _liveMusic, realDrawer: true));
      await tester.pumpAndSettle();
      await tester.tap(find.byKey(const Key('result_row')));
      await tester.pumpAndSettle();
      expect(find.byType(BusinessDrawerBody), findsOneWidget);
      expect(_prompt, findsNothing);
      await tester.tapAt(const Offset(10, 10)); // closes the sheet
      await tester.pumpAndSettle();
      expect(find.byType(BusinessDrawerBody), findsNothing);
      expect(_prompt, findsOneWidget);
    });

    testWidgets('"spots" in the morning', (tester) async {
      final h = await _harness();
      await tester.pumpWidget(_app(h, place: _place(type: 'Cafe', tags: ['Weekend brunch']), now: _morning));
      await tester.pumpAndSettle();
      await _backOnList(tester);
      expect(find.text('Want more spots like this?'), findsOneWidget);
    });

    testWidgets('never in the first session', (tester) async {
      final h = await _harness(sessionsBefore: 0);
      await tester.pumpWidget(_app(h, place: _liveMusic));
      await tester.pumpAndSettle();
      await _backOnList(tester);
      expect(_prompt, findsNothing);
      expect(h.eventKinds, isEmpty);
    });

    testWidgets('not when U7 was answered, or for a place that fits none', (tester) async {
      final h = await _harness(profile: _profile(skipped: ['U5']));
      await tester.pumpWidget(_app(h, place: _liveMusic));
      await tester.pumpAndSettle();
      await _backOnList(tester);
      expect(_prompt, findsNothing);

      final h2 = await _harness();
      await tester.pumpWidget(const SizedBox());
      await tester.pumpWidget(_app(h2, place: _place(category: 'restaurants', type: 'Restaurant')));
      await tester.pumpAndSettle();
      await _backOnList(tester);
      expect(_prompt, findsNothing);
    });

    testWidgets('not from a trip or a shared link (not results)', (tester) async {
      final h = await _harness();
      await tester.pumpWidget(_app(h, place: _liveMusic, source: PlaceEventSource.trip));
      await tester.pumpAndSettle();
      await _backOnList(tester);
      expect(_prompt, findsNothing);
    });

    testWidgets('at most one prompt per session', (tester) async {
      final h = await _harness();
      await tester.pumpWidget(_app(h, place: _liveMusic));
      await tester.pumpAndSettle();
      await _backOnList(tester);
      await tester.tap(find.byKey(const Key('more_like_this_not_now')));
      await tester.pumpAndSettle();
      expect(_prompt, findsNothing);
      // Another live-music place in the same app session: not again.
      await _backOnList(tester);
      expect(_prompt, findsNothing);
    });

    testWidgets('one already shown this session (a place-sheet prompt) blocks it', (tester) async {
      final h = await _harness();
      await tester.pumpWidget(_app(h, place: _liveMusic));
      await tester.pumpAndSettle();
      final container = ProviderScope.containerOf(tester.element(find.text('Results')));
      // P3 (or a place-sheet prompt) took this session's turn.
      expect(container.read(finishVibeProvider.notifier).claim(VibePrompt.thisOrThat, ['U4', 'U7']), isTrue);
      await _backOnList(tester);
      expect(_prompt, findsNothing);
    });

    testWidgets('Not now hides it for 14 days; after 3 taps never again', (tester) async {
      final h = await _harness();
      Future<void> session(DateTime now, {required bool asks}) async {
        await tester.pumpWidget(const SizedBox());
        await tester.pumpWidget(_app(h, place: _liveMusic, now: now));
        await tester.pumpAndSettle();
        await _backOnList(tester);
        expect(_prompt, asks ? findsOneWidget : findsNothing, reason: 'session at $now');
        if (asks) {
          await tester.tap(find.byKey(const Key('more_like_this_not_now')));
          await tester.pumpAndSettle();
        }
      }

      await session(_evening, asks: true);
      expect(h.store.getJson(StoreKeys.finishVibe)!['not_now'], {'U7': 1});
      expect(h.eventKinds, ['prompt_shown', 'prompt_dismissed']);
      await session(_evening.add(const Duration(days: 13)), asks: false);
      await session(_evening.add(const Duration(days: 14)), asks: true);
      await session(_evening.add(const Duration(days: 28)), asks: true);
      expect(h.store.getJson(StoreKeys.finishVibe)!['not_now'], {'U7': 3});
      await session(_evening.add(const Duration(days: 60)), asks: false);
      await session(_evening.add(const Duration(days: 400)), asks: false);
    });

    testWidgets('a swipe away counts as Not now', (tester) async {
      final h = await _harness();
      await tester.pumpWidget(_app(h, place: _liveMusic));
      await tester.pumpAndSettle();
      await _backOnList(tester);
      await tester.tapAt(const Offset(10, 10)); // outside the sheet
      await tester.pumpAndSettle();
      expect(_prompt, findsNothing);
      expect(h.store.getJson(StoreKeys.finishVibe)!['not_now'], {'U7': 1});
    });

    testWidgets('a visitor gets the trip chip for a sunset place', (tester) async {
      final h = await _harness(profile: _profile(kind: 'visitor'));
      await tester.pumpWidget(_app(h, place: _place(type: 'Viewpoint', tags: ['sunset-spot']), now: _morning));
      await tester.pumpAndSettle();
      await _backOnList(tester);
      await tester.tap(find.byKey(const Key('more_like_this_pick')));
      await tester.pumpAndSettle();
      expect(find.text('What do you want to do on your trip?'), findsOneWidget);
      expect(tester.widget<Pill>(find.widgetWithText(Pill, 'Viewpoints')).selected, isTrue);
    });
  });
}
