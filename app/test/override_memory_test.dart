// Just-now overrides (3 hours, kept across restarts), the per-session use
// reports and the "make it your usual?" banner (core_engine/
// moment_override.dart, core_engine/override_memory.dart), with a fake
// clock and a fake API.

import 'dart:convert';
import 'dart:io';

import 'package:dio/dio.dart';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_riverpod/misc.dart' show Override;
import 'package:flutter_test/flutter_test.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'package:spotto/core/api/api_client.dart';
import 'package:spotto/core/storage/local_store.dart';
import 'package:spotto/core_engine/moment_override.dart';
import 'package:spotto/core_engine/override_memory.dart';
import 'package:spotto/data/catalog/spotto_taxonomy.dart';
import 'package:spotto/data/repositories/match_profile_repository.dart';
import 'package:spotto/data/repositories/repositories.dart';
import 'package:spotto/data/repositories/spotto_taxonomy_repository.dart';

final SpottoTaxonomy _tx = SpottoTaxonomy.tryParse(File('assets/taxonomy/taxonomy.json').readAsStringSync())!;

class _Clock {
  DateTime now;
  _Clock(this.now);
  DateTime call() => now;
  void advance(Duration d) => now = now.add(d);
}

class _Api {
  final List<RequestOptions> calls = [];
  Map<String, dynamic>? suggestion;
  late final ApiClient client;

  _Api(LocalStore store) {
    client = ApiClient(store);
    client.dio.interceptors.add(
      InterceptorsWrapper(
        onRequest: (o, h) {
          calls.add(o);
          Response<dynamic> ok(Object? data, [int status = 200]) =>
              Response(requestOptions: o, statusCode: status, data: data);
          switch ('${o.method} ${o.path}') {
            case 'POST $kOverrideEventsPath':
            case 'POST $kOverrideSuggestionPath/decline':
              h.resolve(ok(null, 204));
            case 'GET $kOverrideSuggestionPath':
              h.resolve(ok({'suggestion': suggestion}));
            case 'POST $kOverrideSuggestionPath/accept':
              final body = (o.data as Map).cast<String, dynamic>();
              h.resolve(ok({
                'exists': true,
                'onboarding_completed_at': '2026-12-20T10:00:00Z',
                'budget_tier': int.parse(body['value'] as String),
                'answers': {'budget_tier': int.parse(body['value'] as String)},
              }));
            default:
              h.reject(DioException(requestOptions: o, message: 'offline (test)'));
          }
        },
      ),
    );
  }

  List<Map<String, dynamic>> bodies(String method, String path) => [
    for (final c in calls)
      if (c.method == method && c.path == path) jsonDecode(jsonEncode(c.data)) as Map<String, dynamic>,
  ];
}

Future<LocalStore> _store({bool signedIn = true, Map<String, Object> prefs = const {}}) async {
  SharedPreferences.setMockInitialValues({StoreKeys.installed: true, ...prefs});
  TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger.setMockMethodCallHandler(
    const MethodChannel('plugins.it_nomads.com/flutter_secure_storage'),
    (call) async => signedIn && call.method == 'read' && call.arguments['key'] == StoreKeys.token ? 'token' : null,
  );
  return LocalStore.init();
}

List<Override> _overrides(LocalStore store, _Clock clock, _Api api) => [
  localStoreProvider.overrideWithValue(store),
  apiProvider.overrideWithValue(api.client),
  overrideClockProvider.overrideWithValue(clock.call),
  bundledTaxonomyLoaderProvider.overrideWithValue(() async => _tx),
];

// Lets the API client's async interceptors run.
Future<void> _settle() => Future<void>.delayed(const Duration(milliseconds: 20));

void main() {
  group('parseFieldOverrides', () {
    test('spec example: cheap beers with live music, 4 of us', () {
      final f = parseFieldOverrides('cheap beers with live music, 4 of us');
      expect(f, containsAll(const [FieldOverride('budget_tier', '1'), FieldOverride('company', 'comp_friends')]));
    });

    test('fancy is one tier up from the profile, luxury is tier 4', () {
      expect(parseFieldOverrides('fancy dinner for our anniversary', activeBudgetTier: 2),
          containsAll(const [FieldOverride('budget_tier', '3'), FieldOverride('company', 'comp_couple')]));
      expect(parseFieldOverrides('treat', activeBudgetTier: 4), [const FieldOverride('budget_tier', '4')]);
      expect(parseFieldOverrides('best in town'), [const FieldOverride('budget_tier', '4')]);
      expect(parseFieldOverrides('nice place'), isEmpty);
    });

    test('dietary, energy and big groups', () {
      expect(parseFieldOverrides('quiet vegan café, 10 of us'), containsAll(const [
        FieldOverride('dietary', 'diet_vegan'),
        FieldOverride('energy', 'quiet'),
        FieldOverride('company', 'comp_large_group'),
      ]));
    });
  });

  group('Just-now override', () {
    test('lasts 3 hours, then clears itself (spec acceptance test)', () async {
      final store = await _store(signedIn: false);
      final clock = _Clock(DateTime(2026, 12, 23, 15, 40));
      final api = _Api(store);
      final c = ProviderContainer(overrides: _overrides(store, clock, api));
      addTearDown(c.dispose);

      c.read(momentOverrideProvider.notifier).applyCustomText('fancy dinner with my partner');
      var s = c.read(momentOverrideProvider);
      expect(s.hasOverride, isTrue);
      expect(s.expiresAt, DateTime(2026, 12, 23, 18, 40));
      expect(s.fields, containsAll(const [FieldOverride('budget_tier', '3'), FieldOverride('company', 'comp_couple')]));

      clock.advance(const Duration(hours: 2, minutes: 59));
      c.read(momentOverrideProvider.notifier).expireIfDue();
      expect(c.read(momentOverrideProvider).hasOverride, isTrue);

      clock.advance(const Duration(minutes: 1));
      c.read(momentOverrideProvider.notifier).expireIfDue();
      expect(c.read(momentOverrideProvider).hasOverride, isFalse);
      expect(store.getJson(kMomentOverrideKey), isNull);
      // Signed out: nothing was reported.
      expect(api.calls, isEmpty);
    });

    test('survives an app restart until its 3 hours are up', () async {
      final store = await _store(signedIn: false);
      final clock = _Clock(DateTime(2026, 12, 23, 12));
      final api = _Api(store);
      final first = ProviderContainer(overrides: _overrides(store, clock, api));
      first.read(momentOverrideProvider.notifier).applyCustomText('cheap eats with friends');
      first.dispose();

      clock.advance(const Duration(hours: 1));
      final second = ProviderContainer(overrides: _overrides(store, clock, api));
      final restored = second.read(momentOverrideProvider);
      expect(restored.customQuery, 'cheap eats with friends');
      expect(restored.expiresAt, DateTime(2026, 12, 23, 15));
      expect(restored.fields, contains(const FieldOverride('budget_tier', '1')));
      // Re-applying the same override (today's plan after a restart) doesn't extend it.
      second.read(momentOverrideProvider.notifier).applyCustomText('cheap eats with friends', restore: true);
      expect(second.read(momentOverrideProvider).expiresAt, DateTime(2026, 12, 23, 15));
      second.dispose();

      clock.advance(const Duration(hours: 2));
      final third = ProviderContainer(overrides: _overrides(store, clock, api));
      addTearDown(third.dispose);
      expect(third.read(momentOverrideProvider).hasOverride, isFalse);
    });

    test('removing one field keeps the rest', () async {
      final store = await _store(signedIn: false);
      final clock = _Clock(DateTime(2026, 12, 23, 12));
      final c = ProviderContainer(overrides: _overrides(store, clock, _Api(store)));
      addTearDown(c.dispose);
      c.read(momentOverrideProvider.notifier).applyCustomText('fancy dinner with my partner');
      c.read(momentOverrideProvider.notifier).removeField('company');
      final s = c.read(momentOverrideProvider);
      expect(s.hasOverride, isTrue);
      expect(s.fields, [const FieldOverride('budget_tier', '3')]);
    });
  });

  group('sessions', () {
    test('a new session starts after 30 minutes idle and uses are reported once per session', () async {
      final store = await _store();
      final clock = _Clock(DateTime(2026, 12, 23, 9));
      final api = _Api(store);
      final c = ProviderContainer(overrides: _overrides(store, clock, api));
      addTearDown(c.dispose);

      final first = c.read(overrideSessionProvider);
      await _settle();
      expect(api.bodies('POST', kOverrideEventsPath), [
        {'session_id': first, 'overrides': <Object>[]},
      ]);

      c.read(momentOverrideProvider.notifier).applyCustomText('fancy dinner');
      c.read(momentOverrideProvider.notifier).clear();
      c.read(momentOverrideProvider.notifier).applyCustomText('fancy dinner');
      await _settle();
      final reports = api.bodies('POST', kOverrideEventsPath);
      expect(reports, hasLength(2));
      expect(reports[1], {
        'session_id': first,
        'overrides': [
          {'key': 'budget_tier', 'value': '3'},
        ],
      });

      // 29 minutes away: same session.
      clock.advance(const Duration(minutes: 29));
      expect(c.read(overrideSessionProvider.notifier).resumed(), isFalse);
      expect(c.read(overrideSessionProvider), first);

      // 30 minutes away: a new one, reported.
      clock.advance(const Duration(minutes: 30));
      expect(c.read(overrideSessionProvider.notifier).resumed(), isTrue);
      final second = c.read(overrideSessionProvider);
      expect(second, isNot(first));
      await _settle();
      expect(api.bodies('POST', kOverrideEventsPath).last, {'session_id': second, 'overrides': <Object>[]});
    });
  });

  group('banner and chips', () {
    Future<(_Api, ProviderContainer)> pump(WidgetTester tester, {required bool signedIn, _Clock? clock}) async {
      final store = await _store(signedIn: signedIn);
      final api = _Api(store)
        ..suggestion = {'key': 'budget_tier', 'value': '3', 'current': '2', 'sessions': 3, 'of': 5};
      final c = ProviderContainer(overrides: _overrides(store, clock ?? _Clock(DateTime(2026, 12, 23, 15, 40)), api));
      addTearDown(c.dispose);
      await tester.pumpWidget(
        UncontrolledProviderScope(
          container: c,
          child: const MaterialApp(
            home: Scaffold(
              body: Column(children: [JustNowOverrideChips(), OverrideSuggestionBanner()]),
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();
      return (api, c);
    }

    testWidgets('the Just-now chip shows its end time and ✕ cancels it', (tester) async {
      final (_, c) = await pump(tester, signedIn: false);
      expect(find.byKey(const Key('just_now_chip')), findsNothing);
      c.read(momentOverrideProvider.notifier).applyCustomText('fancy dinner with my partner');
      await tester.pumpAndSettle();
      expect(find.text('Just for now · until 6:40 PM'), findsOneWidget);
      expect(find.text('Splurge · now'), findsOneWidget);
      expect(find.text('With partner'), findsOneWidget);

      await tester.tap(find.byKey(const Key('override_field_remove_company')));
      await tester.pumpAndSettle();
      expect(find.text('With partner'), findsNothing);
      expect(find.text('Splurge · now'), findsOneWidget);

      await tester.tap(find.byKey(const Key('just_now_cancel')));
      await tester.pumpAndSettle();
      expect(find.byKey(const Key('just_now_chip')), findsNothing);
      expect(c.read(momentOverrideProvider).hasOverride, isFalse);
    });

    testWidgets('signed out: no banner and no server calls', (tester) async {
      final (api, _) = await pump(tester, signedIn: false);
      expect(find.byKey(const Key('override_suggestion_banner')), findsNothing);
      expect(api.calls.where((o) => o.path.startsWith('/me/override')), isEmpty);
    });

    testWidgets('"Yes, update" makes it the profile\'s usual', (tester) async {
      final (api, c) = await pump(tester, signedIn: true);
      expect(find.text('Looks like you\'re treating yourself lately. Make Premium your usual?'), findsOneWidget);
      await tester.tap(find.byKey(const Key('override_suggestion_accept')));
      await tester.pumpAndSettle();
      expect(api.bodies('POST', '$kOverrideSuggestionPath/accept'), [
        {'key': 'budget_tier', 'value': '3'},
      ]);
      expect(c.read(matchProfileProvider).profile?['budget_tier'], 3);
      expect(find.byKey(const Key('override_suggestion_banner')), findsNothing);
    });

    testWidgets('"No thanks" hides it and snoozes that field', (tester) async {
      final (api, _) = await pump(tester, signedIn: true);
      expect(find.text('Yes, update'), findsOneWidget);
      await tester.tap(find.byKey(const Key('override_suggestion_decline')));
      await tester.pumpAndSettle();
      expect(api.bodies('POST', '$kOverrideSuggestionPath/decline'), [
        {'key': 'budget_tier'},
      ]);
      expect(find.byKey(const Key('override_suggestion_banner')), findsNothing);
    });
  });
}
