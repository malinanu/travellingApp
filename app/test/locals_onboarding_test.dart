// Locals onboarding U0–U8 (features/traveller/onboarding/
// locals_onboarding_screen.dart) and the slider formula mirror
// (data/catalog/match_profile_math.dart), against the bundled taxonomy and
// a fake /me/match-profile.

import 'dart:convert';
import 'dart:io';

import 'package:dio/dio.dart';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:go_router/go_router.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'package:spotto/app/router.dart';
import 'package:spotto/core/api/api_client.dart';
import 'package:spotto/core/storage/local_store.dart';
import 'package:spotto/data/catalog/match_profile_math.dart';
import 'package:spotto/data/catalog/spotto_taxonomy.dart';
import 'package:spotto/data/repositories/match_profile_repository.dart';
import 'package:spotto/data/repositories/repositories.dart';
import 'package:spotto/data/repositories/spotto_taxonomy_repository.dart';
import 'package:spotto/features/traveller/onboarding/locals_onboarding_screen.dart';

final _rawTaxonomy = File('assets/taxonomy/taxonomy.json').readAsStringSync();
final SpottoTaxonomy _tx = SpottoTaxonomy.tryParse(_rawTaxonomy)!;

class _Harness {
  final LocalStore store;
  final List<Map<String, dynamic>> puts;
  _Harness(this.store, this.puts);
}

Future<_Harness> _store({bool signedIn = true, Map<String, Object> prefs = const {}}) async {
  SharedPreferences.setMockInitialValues({StoreKeys.installed: true, ...prefs});
  TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger.setMockMethodCallHandler(
    const MethodChannel('plugins.it_nomads.com/flutter_secure_storage'),
    (call) async => signedIn && call.method == 'read' && call.arguments['key'] == StoreKeys.token ? 'token' : null,
  );
  return _Harness(await LocalStore.init(), []);
}

Widget _app(_Harness h, {bool editing = false}) {
  final api = ApiClient(h.store);
  api.dio.interceptors.add(
    InterceptorsWrapper(
      onRequest: (options, handler) {
        if (options.path == kMatchProfilePath && options.method == 'PUT') {
          final body = (options.data as Map).cast<String, dynamic>();
          h.puts.add(jsonDecode(jsonEncode(body)) as Map<String, dynamic>);
          handler.resolve(
            Response(
              requestOptions: options,
              statusCode: 200,
              data: {'exists': true, 'onboarding_completed_at': '2026-12-23T10:00:00Z', 'answers': body['answers']},
            ),
          );
          return;
        }
        handler.reject(DioException(requestOptions: options, message: 'offline (test)'));
      },
    ),
  );
  final router = GoRouter(
    initialLocation: '/start',
    routes: [
      GoRoute(
        path: '/start',
        builder: (_, _) => LocalsOnboardingScreen(editing: editing),
      ),
      GoRoute(
        path: '/t',
        builder: (_, _) => const Scaffold(body: Text('Home')),
      ),
      GoRoute(
        path: '/t/profile',
        builder: (_, _) => const Scaffold(body: Text('Profile')),
      ),
    ],
  );
  return ProviderScope(
    overrides: [
      localStoreProvider.overrideWithValue(h.store),
      apiProvider.overrideWithValue(api),
      bundledTaxonomyLoaderProvider.overrideWithValue(() async => _tx),
      // Kandy town centre.
      onboardingLocationProvider.overrideWithValue(() async => (lat: 7.2936, lng: 80.6350)),
    ],
    child: MaterialApp.router(routerConfig: router),
  );
}

Future<void> _tap(WidgetTester tester, Finder f) async {
  await tester.ensureVisible(f);
  await tester.tap(f);
  await tester.pumpAndSettle();
}

void _bigScreen(WidgetTester tester) {
  tester.view.physicalSize = const Size(1000, 2200);
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  group('slider formula (mirrors server internal/matchprofile)', () {
    test('the spec example: T1, T5, T7, T9 with Both/left/left → 2.9 / 1.6 / 1.8', () {
      final s = computeSliders(
        _tx,
        ['T1', 'T5', 'T7', 'T9'],
        {'energy': kPairBoth, 'style': kPairLeft, 'crowd': kPairLeft},
      );
      expect(s, {'energy': 2.9, 'style': 1.6, 'crowd': 1.8});
      expect(vibeWords(_tx, s), ['Easy buzz', 'Casual', 'Local favourites']);
    });

    test('falls back to whichever answer exists, else 3.0', () {
      expect(sliderValue(5, null), 5);
      expect(sliderValue(null, 2.5), 2.5);
      expect(sliderValue(null, 11 / 3), 3.7);
      expect(sliderValue(null, null), 3.0);
      expect(vibeWords(_tx, computeSliders(_tx, const [], const {})), ['Easy buzz', 'Smart casual', 'Mixed crowd']);
    });
  });

  testWidgets('tapping Skip on every screen still finishes and posts a profile with defaults', (tester) async {
    _bigScreen(tester);
    final h = await _store();
    await tester.pumpWidget(_app(h));
    await tester.pumpAndSettle();

    // U0 has no Skip of its own beyond "Skip for now"; go through every screen.
    expect(find.text('Tell us your vibe. We\'ll find your spot.'), findsOneWidget);
    await _tap(tester, find.text('Let\'s go'));

    // The first question: two choices, no Skip.
    expect(find.text('Are you living in Sri Lanka or visiting?'), findsOneWidget);
    expect(find.text('Skip'), findsNothing);
    await _tap(tester, find.text('Living here'));

    // U1 is required (spec): no Skip, Continue waits for a home area.
    expect(find.text('Where do you spend most of your time?'), findsOneWidget);
    expect(find.text('Skip'), findsNothing);
    expect(tester.widget<FilledButton>(find.widgetWithText(FilledButton, 'Continue')).onPressed, isNull);
    await _tap(tester, find.text('Use my location'));
    expect(find.text('Kandy'), findsOneWidget);
    await _tap(tester, find.text('Continue'));

    for (final title in [
      'Who do you usually go out with?',
      'Tap the places you\'d love to be right now.',
      'Which sounds more like you?',
      'What do you usually spend per person when you go out?',
      'Anything we should know about food and drink?',
      'What are you into?',
    ]) {
      expect(find.text(title), findsOneWidget);
      await _tap(tester, find.text('Skip'));
    }

    // U8 with every slider at its 3.0 default.
    expect(find.text('Here\'s your vibe'), findsOneWidget);
    expect(find.text('Easy buzz · Smart casual · Mixed crowd'), findsOneWidget);
    expect(find.byKey(const Key('vibe-into')), findsNothing);
    await _tap(tester, find.text('Show me places'));

    expect(find.text('Home'), findsOneWidget);
    expect(h.puts, hasLength(1));
    final body = h.puts.single;
    expect(body['answers'], {'home_area': 'area_kandy'});
    expect(body['skipped_questions'], unorderedEquals(['U2', 'U3', 'U4', 'U5', 'U6', 'U7']));
    expect(body['complete'], isTrue);
    expect(body['user_kind'], 'local');
    expect(body.containsKey('visit_until'), isFalse);
    expect(body['location'], {'lat': 7.2936, 'lng': 80.6350});
    expect(h.store.getBool(StoreKeys.onboarded), isTrue);
    expect(h.store.getJson(StoreKeys.matchProfile)?['onboarding_completed_at'], isNotNull);
  });

  testWidgets('"Skip for now" on U0 asks only the area, then goes home', (tester) async {
    _bigScreen(tester);
    final h = await _store();
    await tester.pumpWidget(_app(h));
    await tester.pumpAndSettle();

    await _tap(tester, find.text('Skip for now'));
    await _tap(tester, find.text('Living here'));
    await _tap(tester, find.byIcon(Icons.search).first); // home area picker
    await _tap(tester, find.text('Colombo 3 (Kollupitiya)'));
    await _tap(tester, find.text('Continue'));

    expect(find.text('Home'), findsOneWidget);
    final body = h.puts.single;
    expect(body['answers'], {'home_area': 'area_colombo_03'});
    expect(body['skipped_questions'], unorderedEquals(['U2', 'U3', 'U4', 'U5', 'U6', 'U7']));
  });

  testWidgets('picking T1 + T4 + T7 and the this-or-that answers shows the expected words on U8', (tester) async {
    _bigScreen(tester);
    final h = await _store();
    await tester.pumpWidget(_app(h));
    await tester.pumpAndSettle();

    await _tap(tester, find.text('Let\'s go'));
    await _tap(tester, find.text('Living here'));
    await _tap(tester, find.text('Use my location'));
    await _tap(tester, find.text('Continue'));

    // U2: up to three, in the order tapped.
    await _tap(tester, find.text('Partner / date'));
    await _tap(tester, find.text('Friends'));
    await _tap(tester, find.text('Continue'));

    // U3: Continue needs three picks.
    await _tap(tester, find.byKey(const Key('tile-T1')));
    await _tap(tester, find.byKey(const Key('tile-T4')));
    expect(tester.widget<FilledButton>(find.widgetWithText(FilledButton, 'Continue')).onPressed, isNull);
    await _tap(tester, find.byKey(const Key('tile-T7')));
    await _tap(tester, find.text('Continue'));

    // U4: energy right (5), style Both (3), crowd left (1).
    await _tap(tester, find.text('A buzzing crowd'));
    await _tap(tester, find.byKey(const Key('pair-style-both')));
    await _tap(tester, find.text('Local favourite'));
    await _tap(tester, find.text('Continue'));

    // U5 budget, U6 food & drink.
    await _tap(tester, find.text('Under Rs 1,500'));
    await _tap(tester, find.text('Continue'));
    await _tap(tester, find.text('Vegetarian'));
    await _tap(tester, find.text('No'));
    await _tap(tester, find.text('Continue'));

    // U7.
    await _tap(tester, find.text('Live music'));
    await _tap(tester, find.text('Street food'));
    await _tap(tester, find.text('Continue'));

    // energy 0.6×5 + 0.4×11/3 = 4.5 → Lively; style 0.6×3 + 0.4×5/3 = 2.5
    // → Smart casual; crowd 0.6×1 + 0.4×7/3 = 1.5 → Local favourites.
    expect(find.text('Lively · Smart casual · Local favourites'), findsOneWidget);
    expect(find.text('Into: Live music, Street food'), findsOneWidget);
    await _tap(tester, find.text('Show me places'));

    final a = h.puts.single['answers'] as Map<String, dynamic>;
    expect(a['company'], ['comp_couple', 'comp_friends']);
    expect(a['photo_tiles'], ['T1', 'T4', 'T7']);
    expect(a['this_or_that'], {'energy': 'right', 'style': 'both', 'crowd': 'left'});
    expect(a['budget_tier'], 1);
    expect(a['dietary'], ['diet_vegetarian']);
    expect(a['alcohol'], 'no');
    expect(a['interests'], ['int_live_music', 'int_street_food']);
    expect(h.puts.single['skipped_questions'], isEmpty);
  });

  testWidgets('Back returns to the previous question', (tester) async {
    _bigScreen(tester);
    final h = await _store();
    await tester.pumpWidget(_app(h));
    await tester.pumpAndSettle();
    await _tap(tester, find.text('Let\'s go'));
    await _tap(tester, find.text('Living here'));
    await _tap(tester, find.text('Use my location'));
    await _tap(tester, find.text('Continue'));
    expect(find.text('Who do you usually go out with?'), findsOneWidget);
    await _tap(tester, find.byTooltip('Back'));
    expect(find.text('Where do you spend most of your time?'), findsOneWidget);
    expect(find.text('Kandy'), findsOneWidget); // the answer is kept
  });

  testWidgets('Edit your vibe reopens with the saved answers and saves them back', (tester) async {
    _bigScreen(tester);
    final h = await _store(
      prefs: {
        StoreKeys.matchProfile: jsonEncode({
          'exists': true,
          'onboarding_completed_at': '2026-12-20T10:00:00Z',
          'answers': {
            'home_area': 'area_galle',
            'photo_tiles': ['T1', 'T5', 'T7', 'T9'],
            'this_or_that': {'energy': 'both', 'style': 'left', 'crowd': 'left'},
            'budget_tier': 3,
          },
        }),
      },
    );
    await tester.pumpWidget(_app(h, editing: true));
    await tester.pumpAndSettle();

    // Starts at the first question with the saved kind (local by default).
    expect(find.text('Are you living in Sri Lanka or visiting?'), findsOneWidget);
    await _tap(tester, find.text('Living here'));
    expect(find.text('Galle'), findsOneWidget);
    await _tap(tester, find.text('Continue'));
    for (var i = 0; i < 6; i++) {
      await _tap(tester, find.text('Skip')); // keeps each answer when editing
    }
    expect(find.text('Easy buzz · Casual · Local favourites'), findsOneWidget);
    await _tap(tester, find.text('Save my vibe'));

    expect(find.text('Profile'), findsOneWidget);
    final body = h.puts.single;
    expect(body['answers']['home_area'], 'area_galle');
    expect(body['answers']['budget_tier'], 3);
    expect(body['answers']['photo_tiles'], ['T1', 'T5', 'T7', 'T9']);
    expect(body['skipped_questions'], isEmpty);
    expect(body['user_kind'], 'local');
  });

  group('visiting', () {
    testWidgets('skips the home area, asks the last day and trip interests, saves user_kind visitor', (tester) async {
      _bigScreen(tester);
      final h = await _store();
      await tester.pumpWidget(_app(h));
      await tester.pumpAndSettle();

      await _tap(tester, find.text('Let\'s go'));
      await _tap(tester, find.text('Visiting'));

      // Last day: optional (Skip shown, Continue waits for a date).
      expect(find.text('When does your trip end?'), findsOneWidget);
      expect(find.text('Where do you spend most of your time?'), findsNothing);
      expect(find.text('Skip'), findsOneWidget);
      expect(tester.widget<FilledButton>(find.widgetWithText(FilledButton, 'Continue')).onPressed, isNull);
      await _tap(tester, find.byKey(const Key('visit-until')));
      await _tap(tester, find.text('OK')); // the date picker's initial day: today
      await _tap(tester, find.text('Continue'));

      // Trip interests: the visitor chips when the taxonomy has them.
      expect(find.text('What do you want to do on your trip?'), findsOneWidget);
      final chip = visitorInterestChips(_tx.interestChips).first;
      await _tap(tester, find.text(chip.label));
      await _tap(tester, find.text('Continue'));

      expect(find.textContaining('Visiting Sri Lanka until'), findsOneWidget);
      await _tap(tester, find.text('Show me places'));

      expect(find.text('Home'), findsOneWidget);
      final body = h.puts.single;
      final now = DateTime.now();
      expect(body['user_kind'], 'visitor');
      expect(body['visit_until'], visitDateString(DateTime(now.year, now.month, now.day)));
      expect((body['answers'] as Map).containsKey('home_area'), isFalse);
      expect(body['answers']['interests'], [chip.id]);
    });

    testWidgets('"Skip for now" then Visiting goes straight home', (tester) async {
      _bigScreen(tester);
      final h = await _store();
      await tester.pumpWidget(_app(h));
      await tester.pumpAndSettle();

      await _tap(tester, find.text('Skip for now'));
      await _tap(tester, find.text('Visiting'));

      expect(find.text('Home'), findsOneWidget);
      final body = h.puts.single;
      expect(body['user_kind'], 'visitor');
      expect(body.containsKey('visit_until'), isFalse);
      expect(body['answers'], isEmpty);
      expect(body['skipped_questions'], unorderedEquals(['U2', 'U3', 'U4', 'U5', 'U6', 'U7']));
    });

    test('visitor chips come from the taxonomy, else the usual chips', () {
      const usual = [InterestChip(id: 'int_coffee', label: 'Coffee', tags: [])];
      expect(visitorInterestChips(usual).map((c) => c.id), ['int_coffee']);
      const mixed = [
        InterestChip(id: 'int_coffee', label: 'Coffee', tags: []),
        InterestChip(id: 'int_wildlife', label: 'Wildlife', tags: []),
      ];
      expect(visitorInterestChips(mixed).map((c) => c.id), ['int_wildlife']);
    });
  });

  group('MatchProfileState.userKind', () {
    test('profiles from before the question are locals', () {
      expect(const MatchProfileState().userKind, kUserKindLocal);
      expect(const MatchProfileState(profile: {'exists': true}).userKind, kUserKindLocal);
      expect(const MatchProfileState(profile: {'user_kind': 'alien'}).isVisitor, isFalse);
    });

    test('reads user_kind and visit_until from the server profile', () {
      const s = MatchProfileState(profile: {'user_kind': 'visitor', 'visit_until': '2027-01-31'});
      expect(s.userKind, kUserKindVisitor);
      expect(s.isVisitor, isTrue);
      expect(s.visitUntil, DateTime(2027, 1, 31));
    });

    test('pending answers win; a local has no visit date', () {
      const s = MatchProfileState(
        profile: {'user_kind': 'local'},
        pending: {'user_kind': 'visitor', 'visit_until': '2027-02-01'},
      );
      expect(s.userKind, kUserKindVisitor);
      expect(s.visitUntil, DateTime(2027, 2, 1));
      const l = MatchProfileState(profile: {'user_kind': 'local', 'visit_until': '2027-02-01'});
      expect(l.visitUntil, isNull);
    });

    test('visit dates round-trip as YYYY-MM-DD; bad ones are null', () {
      expect(visitDateString(DateTime(2027, 3, 5)), '2027-03-05');
      expect(parseVisitDate('2027-03-05'), DateTime(2027, 3, 5));
      expect(parseVisitDate('2027-02-30'), isNull);
      expect(parseVisitDate('05/03/2027'), isNull);
      expect(parseVisitDate(null), isNull);
    });
  });

  group('existing users are not sent through it again', () {
    Future<ProviderContainer> container(Map<String, Object> prefs) async {
      final h = await _store(prefs: prefs);
      final c = ProviderContainer(overrides: [localStoreProvider.overrideWithValue(h.store)]);
      addTearDown(c.dispose);
      return c;
    }

    test('an account that finished the old traveller onboarding', () async {
      final c = await container({
        StoreKeys.prefs: jsonEncode({
          'styles': ['surf'],
          'interests': ['coffee'],
        }),
      });
      expect(c.read(onboardingDoneProvider), isTrue);
      expect(startRedirect(signedIn: true, profileReady: c.read(onboardingDoneProvider), onboarded: true), isNull);
    });

    test('an account whose locals onboarding is on the server', () async {
      final c = await container({
        StoreKeys.matchProfile: jsonEncode({'exists': true, 'onboarding_completed_at': '2026-12-20T10:00:00Z'}),
      });
      expect(c.read(onboardingDoneProvider), isTrue);
      expect(startRedirect(signedIn: true, profileReady: true, onboarded: false), isNull);
    });

    test('a new account with neither gets the questions', () async {
      final c = await container({});
      expect(c.read(onboardingDoneProvider), isFalse);
      expect(
        startRedirect(signedIn: true, profileReady: c.read(onboardingDoneProvider), onboarded: false),
        '/t/onboarding',
      );
    });
  });
}
