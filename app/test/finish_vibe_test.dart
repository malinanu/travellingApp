// Finish your vibe (features/traveller/vibe/finish_vibe.dart): the Home card
// for skipped onboarding questions, opening only the skipped screens, and
// one skipped question asked later in a place's sheet.

import 'dart:convert';
import 'dart:io';

import 'package:dio/dio.dart';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:go_router/go_router.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'package:spotto/core/api/api_client.dart';
import 'package:spotto/core/storage/local_store.dart';
import 'package:spotto/data/catalog/spotto_taxonomy.dart';
import 'package:spotto/data/models/models.dart';
import 'package:spotto/data/repositories/match_profile_repository.dart';
import 'package:spotto/data/repositories/repositories.dart';
import 'package:spotto/data/repositories/spotto_taxonomy_repository.dart';
import 'package:spotto/features/traveller/onboarding/locals_onboarding_screen.dart';
import 'package:spotto/features/traveller/vibe/finish_vibe.dart';

final _tx = SpottoTaxonomy.tryParse(File('assets/taxonomy/taxonomy.json').readAsStringSync())!;

// Tuesday 23 Dec 2026, 10:00 in Colombo.
final _tuesday = DateTime.utc(2026, 12, 23, 4, 30);
// Friday 25 Dec 2026, 19:00 in Colombo.
final _fridayEvening = DateTime.utc(2026, 12, 25, 13, 30);

const _answers = {
  'home_area': 'area_colombo_03',
  'company': ['comp_friends'],
  'photo_tiles': ['T1', 'T5', 'T7'],
  'this_or_that': {'energy': 'both', 'style': 'left', 'crowd': 'left'},
  'alcohol': 'sometimes',
  'interests': ['int_live_music'],
};

Map<String, dynamic> _profile({int completion = 71, List<String> skipped = const ['U5', 'U6.dietary']}) => {
  'exists': true,
  'onboarding_completed_at': '2026-12-20T10:00:00Z',
  'profile_completion': completion,
  'skipped_questions': skipped,
  'answers': _answers,
};

class _Harness {
  final LocalStore store;
  final List<Map<String, dynamic>> puts = [];
  _Harness(this.store);
}

/// [sessionsBefore] is how many app sessions already ran (0 = this is the first).
Future<_Harness> _harness({
  Map<String, dynamic>? profile,
  int sessionsBefore = 3,
  int firstSession = 1,
  Map<String, dynamic> extra = const {},
}) async {
  SharedPreferences.setMockInitialValues({
    StoreKeys.installed: true,
    StoreKeys.matchProfile: jsonEncode(profile ?? _profile()),
    if (sessionsBefore > 0)
      StoreKeys.finishVibe: jsonEncode({'sessions': sessionsBefore, 'first_session': firstSession, ...extra}),
  });
  TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger.setMockMethodCallHandler(
    const MethodChannel('plugins.it_nomads.com/flutter_secure_storage'),
    (call) async => call.method == 'read' && call.arguments['key'] == StoreKeys.token ? 'token' : null,
  );
  return _Harness(await LocalStore.init());
}

/// The server's answer to a PUT: recompute skipped/completion the simple
/// way (every question answered in this test drops off).
Map<String, dynamic> _serverAnswer(Map<String, dynamic> body, Map<String, dynamic> before) {
  final a = (body['answers'] as Map).cast<String, dynamic>();
  final skipped = [
    for (final q in (before['skipped_questions'] as List).cast<String>())
      if (!switch (q) {
        'U5' => a.containsKey('budget_tier'),
        'U6.dietary' => a.containsKey('dietary'),
        'U2' => a.containsKey('company'),
        'U7' => a.containsKey('interests'),
        _ => false,
      })
        q,
  ];
  return {...before, 'answers': a, 'skipped_questions': skipped, 'profile_completion': skipped.isEmpty ? 100 : 86};
}

Widget _app(_Harness h, {DateTime? now, Widget? home}) {
  final api = ApiClient(h.store);
  api.dio.interceptors.add(
    InterceptorsWrapper(
      onRequest: (options, handler) {
        if (options.path == kMatchProfilePath && options.method == 'PUT') {
          final body = jsonDecode(jsonEncode(options.data)) as Map<String, dynamic>;
          h.puts.add(body);
          final before = h.store.getJson(StoreKeys.matchProfile)!;
          handler.resolve(Response(requestOptions: options, statusCode: 200, data: _serverAnswer(body, before)));
          return;
        }
        handler.reject(DioException(requestOptions: options, message: 'offline (test)'));
      },
    ),
  );
  late final GoRouter router;
  router = GoRouter(
    initialLocation: '/t',
    routes: [
      GoRoute(
        path: '/t',
        builder: (_, _) =>
            home ??
            Scaffold(
              body: Consumer(
                builder: (context, ref, _) => Column(
                  children: [const Text('Home'), if (ref.watch(finishVibeCardVisibleProvider)) const FinishVibeSlide()],
                ),
              ),
            ),
      ),
      // Mirrors app/router.dart's /t/vibe/finish.
      GoRoute(
        path: '/t/vibe/finish',
        builder: (context, state) => Consumer(
          builder: (context, ref, _) {
            final asked = [for (final s in (state.uri.queryParameters['steps'] ?? '').split(',')) ?int.tryParse(s)];
            final profile = ref.read(matchProfileProvider);
            final steps = asked.isNotEmpty
                ? asked
                : stepsForSkipped(profile.skippedQuestions, visitor: profile.isVisitor);
            return LocalsOnboardingScreen(onlySteps: steps);
          },
        ),
      ),
    ],
  );
  return ProviderScope(
    overrides: [
      localStoreProvider.overrideWithValue(h.store),
      apiProvider.overrideWithValue(api),
      bundledTaxonomyLoaderProvider.overrideWithValue(() async => _tx),
      finishVibeClockProvider.overrideWithValue(() => now ?? _tuesday),
    ],
    child: MaterialApp.router(routerConfig: router),
  );
}

void _bigScreen(WidgetTester tester) {
  tester.view.physicalSize = const Size(1000, 2200);
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);
}

Place _place({String type = 'Cafe', List<String> tags = const []}) =>
    Place.fromJson({'id': 'plc_1', 'name': 'Harbour Spot', 'type': type, 'tags': tags});

Widget _sheet(Place p) => Scaffold(
  body: SingleChildScrollView(
    child: Column(
      children: [
        VibeQuestionPrompt(place: p),
        const Text('Place sheet'),
      ],
    ),
  ),
);

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  group('rules', () {
    test('skipped questions map to their screens', () {
      expect(stepsForSkipped(['U6.alcohol', 'U2', 'U4.style', 'U4.energy', 'U1.work']), [1, 2, 4, 6]);
      expect(stepsForSkipped(const []), isEmpty);
      // A visitor is never asked U1, so it is neither counted nor opened.
      expect(stepsForSkipped(['U1', 'U5'], visitor: true), [5]);
      expect(stepsForSkipped(['U1'], visitor: true), isEmpty);
    });

    test('Friday evening is 17:00–22:30 Sri Lanka time', () {
      expect(isFridayEvening(_fridayEvening), isTrue);
      expect(isFridayEvening(DateTime.utc(2026, 12, 25, 11, 29)), isFalse); // 16:59
      expect(isFridayEvening(DateTime.utc(2026, 12, 25, 17, 0)), isFalse); // 22:30
      expect(isFridayEvening(_tuesday), isFalse);
    });

    const later = FinishVibeState(session: 2, firstSession: 1);

    test('nothing in the first session', () {
      const first = FinishVibeState(session: 1, firstSession: 1);
      final c = VibePromptContext(now: _tuesday, foodPlace: true);
      expect(pickVibePrompt(['U6.dietary'], first, c), isNull);
      expect(pickVibePrompt(['U6.dietary'], later, c), VibePrompt.dietary);
    });

    test('each trigger asks its own question', () {
      const all = ['U2', 'U5', 'U6', 'U7'];
      expect(pickVibePrompt(all, later, VibePromptContext(now: _tuesday, foodPlace: true)), VibePrompt.dietary);
      // Interests is asked back on the list (ask-again P2), not in the sheet.
      expect(pickVibePrompt(['U7'], later, VibePromptContext(now: _tuesday, placesViewedThisSession: 5)), isNull);
      expect(pickVibePrompt(all, later, VibePromptContext(now: _fridayEvening)), VibePrompt.company);
      expect(pickVibePrompt(all, later, VibePromptContext(now: _tuesday, placesViewedThisSession: 2)), isNull);
      expect(
        pickVibePrompt(all, later, VibePromptContext(now: _tuesday, placesViewedThisSession: 3)),
        VibePrompt.budget,
      );
      // Only skipped questions are asked.
      expect(pickVibePrompt(['U5'], later, VibePromptContext(now: _tuesday, foodPlace: true)), isNull);
    });

    test('at most one per session and one per day; three "Not now" stops it', () {
      final c = VibePromptContext(now: _tuesday, foodPlace: true);
      expect(pickVibePrompt(['U6'], later.copyWith(shownThisSession: VibePrompt.budget), c), isNull);
      expect(pickVibePrompt(['U6'], later.copyWith(lastPromptDay: '2026-12-23'), c), isNull);
      expect(pickVibePrompt(['U6'], later.copyWith(lastPromptDay: '2026-12-22'), c), VibePrompt.dietary);
      expect(pickVibePrompt(['U6'], later.copyWith(notNow: {'U6.dietary': 2}), c), VibePrompt.dietary);
      expect(pickVibePrompt(['U6'], later.copyWith(notNow: {'U6.dietary': 3}), c), isNull);
    });

    test('food and live-music places', () {
      expect(isFoodPlace(_place(type: 'Café')), isTrue);
      expect(isFoodPlace(_place(type: 'Rooftop bar')), isTrue);
      expect(isFoodPlace(_place(type: 'Barber')), isFalse);
      expect(isLiveMusicPlace(_place(tags: ['Live music Fridays'])), isTrue);
      expect(isLiveMusicPlace(_place()), isFalse);
    });
  });

  group('Home card', () {
    testWidgets('shows completion while questions are skipped', (tester) async {
      final h = await _harness();
      await tester.pumpWidget(_app(h));
      await tester.pumpAndSettle();
      expect(find.byKey(const Key('finish_vibe_card')), findsOneWidget);
      expect(find.text('Finish your vibe for better matches'), findsOneWidget);
      expect(find.text('71% done · 2 quick questions left'), findsOneWidget);
    });

    testWidgets('a visitor\'s count leaves out U1, which they are never asked', (tester) async {
      final h = await _harness(profile: {..._profile(skipped: ['U1', 'U5']), 'user_kind': 'visitor'});
      await tester.pumpWidget(_app(h));
      await tester.pumpAndSettle();
      expect(find.text('71% done · 1 quick question left'), findsOneWidget);
    });

    testWidgets('uses the spec line when everything was skipped', (tester) async {
      final h = await _harness(profile: _profile(completion: 14, skipped: ['U2', 'U3', 'U4', 'U5', 'U6', 'U7']));
      await tester.pumpWidget(_app(h));
      await tester.pumpAndSettle();
      expect(find.text('Get better matches: tell us your vibe (30 sec)'), findsOneWidget);
    });

    testWidgets('hidden at 100%', (tester) async {
      final h = await _harness(profile: _profile(completion: 100, skipped: []));
      await tester.pumpWidget(_app(h));
      await tester.pumpAndSettle();
      expect(find.byKey(const Key('finish_vibe_card')), findsNothing);
    });

    testWidgets('never in the first session', (tester) async {
      final h = await _harness(sessionsBefore: 0);
      await tester.pumpWidget(_app(h));
      await tester.pumpAndSettle();
      expect(find.byKey(const Key('finish_vibe_card')), findsNothing);
    });

    testWidgets('Dismiss snoozes it for 7 days', (tester) async {
      final h = await _harness();
      await tester.pumpWidget(_app(h));
      await tester.pumpAndSettle();
      await tester.tap(find.byKey(const Key('finish_vibe_dismiss')));
      await tester.pumpAndSettle();
      expect(find.byKey(const Key('finish_vibe_card')), findsNothing);
      final saved = h.store.getJson(StoreKeys.finishVibe)!;
      expect(saved['card_snoozed_until'], _tuesday.add(kFinishVibeSnooze).millisecondsSinceEpoch);

      // Next app start, 6 days on: still hidden. 8 days on: back.
      await tester.pumpWidget(const SizedBox());
      await tester.pumpWidget(_app(h, now: _tuesday.add(const Duration(days: 6))));
      await tester.pumpAndSettle();
      expect(find.byKey(const Key('finish_vibe_card')), findsNothing);
      await tester.pumpWidget(const SizedBox());
      await tester.pumpWidget(_app(h, now: _tuesday.add(const Duration(days: 8))));
      await tester.pumpAndSettle();
      expect(find.byKey(const Key('finish_vibe_card')), findsOneWidget);
    });

    testWidgets('opens only the skipped screens, then saves', (tester) async {
      _bigScreen(tester);
      final h = await _harness();
      await tester.pumpWidget(_app(h));
      await tester.pumpAndSettle();
      await tester.tap(find.byKey(const Key('finish_vibe_card')));
      await tester.pumpAndSettle();

      // U5 first (budget), then U6 (food); nothing else.
      expect(find.text('What do you usually spend per person when you go out?'), findsOneWidget);
      await tester.tap(find.text(_tx.budgetTiers[0].rangeLabel));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Continue'));
      await tester.pumpAndSettle();
      expect(find.text('Anything we should know about food and drink?'), findsOneWidget);
      await tester.tap(find.text(_tx.label('diet_vegan')!));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Continue'));
      await tester.pumpAndSettle();
      expect(find.text('Here\'s your vibe'), findsOneWidget);
      await tester.tap(find.text('Save my vibe'));
      await tester.pumpAndSettle();

      expect(h.puts, hasLength(1));
      final body = h.puts.single;
      expect(body['skipped_questions'], isEmpty);
      final a = body['answers'] as Map;
      expect(a['budget_tier'], 1);
      expect(a['dietary'], ['diet_vegan']);
      // Earlier answers are kept.
      expect(a['company'], ['comp_friends']);
      expect(a['interests'], ['int_live_music']);
      // Back home, the card is gone at 100%.
      expect(find.text('Home'), findsOneWidget);
      expect(find.byKey(const Key('finish_vibe_card')), findsNothing);
    });
  });

  group('asked later in context', () {
    testWidgets('dietary on a food place saves and drops the question', (tester) async {
      final h = await _harness();
      await tester.pumpWidget(_app(h, home: _sheet(_place(type: 'Restaurant'))));
      await tester.pumpAndSettle();
      expect(find.byKey(const Key('vibe_prompt_dietary')), findsOneWidget);
      await tester.tap(find.text(_tx.label('diet_halal')!));
      await tester.pumpAndSettle();
      await tester.tap(find.byKey(const Key('vibe_prompt_save')));
      await tester.pumpAndSettle();
      expect(h.puts.single['answers']['dietary'], ['diet_halal']);
      expect(find.text('Thanks. Your matches just got better.'), findsOneWidget);
      expect(h.store.getJson(StoreKeys.matchProfile)!['skipped_questions'], ['U5']);
      // Counted as today's prompt.
      expect(h.store.getJson(StoreKeys.finishVibe)!['last_prompt_day'], '2026-12-23');
    });

    testWidgets('Not now hides it and is counted', (tester) async {
      final h = await _harness();
      await tester.pumpWidget(_app(h, home: _sheet(_place(type: 'Restaurant'))));
      await tester.pumpAndSettle();
      await tester.tap(find.byKey(const Key('vibe_prompt_not_now')));
      await tester.pumpAndSettle();
      expect(find.byKey(const Key('vibe_prompt')), findsNothing);
      expect(h.store.getJson(StoreKeys.finishVibe)!['not_now'], {'U6.dietary': 1});
      expect(h.puts, isEmpty);
    });

    testWidgets('not in the first session', (tester) async {
      final h = await _harness(sessionsBefore: 0);
      await tester.pumpWidget(_app(h, home: _sheet(_place(type: 'Restaurant'))));
      await tester.pumpAndSettle();
      expect(find.byKey(const Key('vibe_prompt')), findsNothing);
    });

    testWidgets('budget after viewing 3 places, one tap saves', (tester) async {
      // Three non-food places in one session (one ProviderScope).
      final h2 = await _harness(profile: _profile(skipped: ['U5']));
      final keyed = ValueNotifier(1);
      await tester.pumpWidget(
        _app(
          h2,
          home: ValueListenableBuilder<int>(
            valueListenable: keyed,
            builder: (_, n, _) => KeyedSubtree(
              key: ValueKey(n),
              child: _sheet(_place(type: 'Museum')),
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();
      expect(find.byKey(const Key('vibe_prompt')), findsNothing);
      keyed.value = 2;
      await tester.pumpAndSettle();
      expect(find.byKey(const Key('vibe_prompt')), findsNothing);
      keyed.value = 3;
      await tester.pumpAndSettle();
      expect(find.byKey(const Key('vibe_prompt_budget')), findsOneWidget);
      await tester.tap(find.byKey(const Key('vibe_prompt_budget_2')));
      await tester.pumpAndSettle();
      expect(h2.puts.single['answers']['budget_tier'], 2);
      expect(h2.store.getJson(StoreKeys.matchProfile)!['profile_completion'], 100);
    });
  });
}
