// Ask-again prompts after an event (features/traveller/vibe/
// ask_again_prompts.dart): P3, the skipped this-or-that pairs after a
// post-visit feedback answer, and P4, "Usually out with Friends? Make it
// your default." on the override suggestion banner. Plus the shared rules:
// "Not now" hides for 14 days, 3 taps stop it, both admin-settable.

import 'dart:convert';

import 'package:dio/dio.dart';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'package:spotto/core/api/api_client.dart';
import 'package:spotto/core/remote_config/remote_app_config.dart';
import 'package:spotto/core/storage/local_store.dart';
import 'package:spotto/core_engine/override_memory.dart';
import 'package:spotto/data/repositories/match_profile_repository.dart';
import 'package:spotto/data/repositories/repositories.dart';
import 'package:spotto/features/traveller/vibe/ask_again_prompts.dart';
import 'package:spotto/features/traveller/vibe/finish_vibe.dart';

// Tuesday 23 Dec 2026, 10:00 in Colombo.
final _tuesday = DateTime.utc(2026, 12, 23, 4, 30);

Map<String, dynamic> _profile(List<String> skipped) => {
  'exists': true,
  'onboarding_completed_at': '2026-12-20T10:00:00Z',
  'profile_completion': 71,
  'skipped_questions': skipped,
  'answers': {
    'home_area': 'area_colombo_03',
    'this_or_that': {'style': 'left'},
    'interests': ['int_live_music'],
  },
};

class _Harness {
  final LocalStore store;
  final List<Map<String, dynamic>> puts = [];
  Map<String, dynamic>? suggestion;
  _Harness(this.store);
}

Future<_Harness> _harness({required List<String> skipped, int sessionsBefore = 3, Map<String, dynamic> extra = const {}}) async {
  SharedPreferences.setMockInitialValues({
    StoreKeys.installed: true,
    StoreKeys.matchProfile: jsonEncode(_profile(skipped)),
    if (sessionsBefore > 0)
      StoreKeys.finishVibe: jsonEncode({'sessions': sessionsBefore, 'first_session': 1, ...extra}),
  });
  TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger.setMockMethodCallHandler(
    const MethodChannel('plugins.it_nomads.com/flutter_secure_storage'),
    (call) async => call.method == 'read' && call.arguments['key'] == StoreKeys.token ? 'token' : null,
  );
  return _Harness(await LocalStore.init());
}

Widget _app(_Harness h, Widget home, {DateTime? now, AskAgainLimits limits = const AskAgainLimits()}) {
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
        if (options.path == kOverrideSuggestionPath && options.method == 'GET') {
          handler.resolve(Response(requestOptions: options, statusCode: 200, data: {'suggestion': h.suggestion}));
          return;
        }
        handler.reject(DioException(requestOptions: options, message: 'offline (test)'));
      },
    ),
  );
  return ProviderScope(
    overrides: [
      localStoreProvider.overrideWithValue(h.store),
      apiProvider.overrideWithValue(api),
      finishVibeClockProvider.overrideWithValue(() => now ?? _tuesday),
      askAgainLimitsProvider.overrideWithValue(limits),
    ],
    child: MaterialApp(home: Scaffold(body: home)),
  );
}

/// Stands in for the post-visit card's "answered" moment.
class _AfterFeedback extends ConsumerWidget {
  const _AfterFeedback();
  @override
  Widget build(BuildContext context, WidgetRef ref) =>
      TextButton(onPressed: () => maybeAskThisOrThat(context, ref), child: const Text('feedback answered'));
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  group('rules', () {
    const later = FinishVibeState(session: 2, firstSession: 1);
    int ms(DateTime t) => t.millisecondsSinceEpoch;

    test('P3 and P4 follow the shared rules', () {
      expect(canAskVibePrompt(VibePrompt.thisOrThat, ['U4'], later, _tuesday), isTrue);
      expect(canAskVibePrompt(VibePrompt.thisOrThat, ['U4.crowd'], later, _tuesday), isTrue);
      expect(canAskVibePrompt(VibePrompt.thisOrThat, ['U5'], later, _tuesday), isFalse, reason: 'U4 answered');
      expect(
        canAskVibePrompt(VibePrompt.thisOrThat, ['U4'], const FinishVibeState(session: 1, firstSession: 1), _tuesday),
        isFalse,
        reason: 'never in the first session',
      );
      expect(
        canAskVibePrompt(VibePrompt.usualCompany, ['U2'], later.copyWith(shownThisSession: VibePrompt.interests), _tuesday),
        isFalse,
        reason: 'one per session',
      );
      expect(canAskVibePrompt(VibePrompt.usualCompany, ['U2'], later, _tuesday), isTrue);
      expect(canAskVibePrompt(VibePrompt.usualCompany, ['U2'], later.copyWith(notNow: {'U2': 3}), _tuesday), isFalse);
    });

    test('"Not now" hides a question for 14 days', () {
      final s = later.copyWith(
        notNow: {'U4': 1},
        notNowAt: {'U4': ms(_tuesday.subtract(const Duration(days: 13)))},
      );
      expect(canAskVibePrompt(VibePrompt.thisOrThat, ['U4'], s, _tuesday), isFalse);
      final s2 = s.copyWith(notNowAt: {'U4': ms(_tuesday.subtract(const Duration(days: 14)))});
      expect(canAskVibePrompt(VibePrompt.thisOrThat, ['U4'], s2, _tuesday), isTrue);
      // The place-sheet prompts too.
      final food = VibePromptContext(now: _tuesday, foodPlace: true);
      final hidden = later.copyWith(notNowAt: {'U6.dietary': ms(_tuesday.subtract(const Duration(days: 2)))});
      expect(pickVibePrompt(['U6'], hidden, food), isNull);
    });

    test('admin limits replace the defaults', () {
      const strict = AskAgainLimits(notNowSnooze: Duration(days: 30), maxNotNow: 1);
      final s = later.copyWith(notNow: {'U4': 1}, notNowAt: {'U4': ms(_tuesday.subtract(const Duration(days: 20)))});
      expect(canAskVibePrompt(VibePrompt.thisOrThat, ['U4'], s, _tuesday), isTrue);
      expect(canAskVibePrompt(VibePrompt.thisOrThat, ['U4'], s, _tuesday, limits: strict), isFalse);
      expect(
        canAskVibePrompt(VibePrompt.thisOrThat, ['U4'], later.copyWith(notNow: {'U4': 1}), _tuesday, limits: strict),
        isFalse,
      );
    });

    test('remote config reads the limits, falling back to the defaults', () {
      final c = RemoteAppConfig.fromJson({
        'askAgain': {'notNowSnoozeDays': 30, 'maxNotNow': 5},
      });
      final l = AskAgainLimits.fromConfig(c.askAgain);
      expect(l.notNowSnooze, const Duration(days: 30));
      expect(l.maxNotNow, 5);
      final bad = AskAgainConfig.fromJson({'notNowSnoozeDays': 0, 'maxNotNow': 99});
      expect((bad.notNowSnoozeDays, bad.maxNotNow), (14, 3));
      expect(const RemoteAppConfig().askAgain.notNowSnoozeDays, 14);
      expect(RemoteAppConfig.fromJson(c.toCacheJson()).askAgain.maxNotNow, 5);
    });

    test('skipped pairs and P4 copy', () {
      expect(skippedPairSliders(['U4']), ['energy', 'style', 'crowd']);
      expect(skippedPairSliders(['U4.crowd', 'U4.energy', 'U5']), ['energy', 'crowd']);
      expect(skippedPairSliders(['U2']), isEmpty);
      expect(usualCompanyPromptText('comp_friends', 'Friends'), 'Usually out with Friends? Make it your default.');
      expect(usualCompanyPromptText('comp_solo', 'Just me'), 'Usually out on your own? Make it your default.');
    });
  });

  group('P3 after post-visit feedback', () {
    testWidgets('asks only the skipped pairs and saves them with the rest', (tester) async {
      final h = await _harness(skipped: ['U4.energy', 'U4.crowd']);
      await tester.pumpWidget(_app(h, const _AfterFeedback()));
      await tester.pump(const Duration(milliseconds: 100));
      await tester.tap(find.text('feedback answered'));
      await tester.pumpAndSettle();
      expect(find.text('One more thing: which sounds more like you?'), findsOneWidget);
      expect(find.text('A quiet corner'), findsOneWidget);
      expect(find.text('Local favourite'), findsOneWidget);
      expect(find.text('Rice & curry spot'), findsNothing, reason: 'style was answered');
      await tester.tap(find.byKey(const Key('this_or_that_energy_right')));
      await tester.pump();
      await tester.tap(find.byKey(const Key('this_or_that_save')));
      await tester.pumpAndSettle();
      expect(find.byKey(const Key('this_or_that_prompt')), findsNothing);
      expect(h.puts.single['answers']['this_or_that'], {'style': 'left', 'energy': 'right'});
      final saved = h.store.getJson(StoreKeys.finishVibe)!;
      expect(saved['last_prompt_day'], '2026-12-23');
      expect(saved['not_now'], isEmpty);
    });

    testWidgets('Not now hides it and starts the 14 days', (tester) async {
      final h = await _harness(skipped: ['U4']);
      await tester.pumpWidget(_app(h, const _AfterFeedback()));
      await tester.pump(const Duration(milliseconds: 100));
      await tester.tap(find.text('feedback answered'));
      await tester.pumpAndSettle();
      await tester.tap(find.byKey(const Key('this_or_that_not_now')));
      await tester.pumpAndSettle();
      expect(find.byKey(const Key('this_or_that_prompt')), findsNothing);
      expect(h.puts, isEmpty);
      final saved = h.store.getJson(StoreKeys.finishVibe)!;
      expect(saved['not_now'], {'U4': 1});
      expect(saved['not_now_at'], {'U4': _tuesday.millisecondsSinceEpoch});
    });

    testWidgets('not in the first session, and once per session', (tester) async {
      final first = await _harness(skipped: ['U4'], sessionsBefore: 0);
      await tester.pumpWidget(_app(first, const _AfterFeedback()));
      await tester.pump(const Duration(milliseconds: 100));
      await tester.tap(find.text('feedback answered'));
      await tester.pumpAndSettle();
      expect(find.byKey(const Key('this_or_that_prompt')), findsNothing);

      await tester.pumpWidget(const SizedBox());
      final h = await _harness(skipped: ['U4']);
      await tester.pumpWidget(_app(h, const _AfterFeedback()));
      await tester.pump(const Duration(milliseconds: 100));
      await tester.tap(find.text('feedback answered'));
      await tester.pumpAndSettle();
      await tester.tap(find.byKey(const Key('this_or_that_not_now')));
      await tester.pumpAndSettle();
      await tester.tap(find.text('feedback answered'));
      await tester.pumpAndSettle();
      expect(find.byKey(const Key('this_or_that_prompt')), findsNothing);
    });
  });

  group('P4 on the suggestion banner', () {
    testWidgets('skipped company: asks to make it the default; Not now stays on the device', (tester) async {
      final h = await _harness(skipped: ['U2']);
      h.suggestion = {'key': 'company', 'value': 'comp_friends', 'current': ''};
      await tester.pumpWidget(_app(h, const OverrideSuggestionBanner()));
      await tester.pumpAndSettle();
      expect(find.text('Usually out with Friends? Make it your default.'), findsOneWidget);
      expect(find.text('Make it default'), findsOneWidget);
      await tester.tap(find.byKey(const Key('override_suggestion_decline')));
      await tester.pumpAndSettle();
      expect(find.byKey(const Key('override_suggestion_banner')), findsNothing);
      final saved = h.store.getJson(StoreKeys.finishVibe)!;
      expect(saved['not_now'], {'U2': 1});
      expect(saved['last_prompt_day'], '2026-12-23');

      // Next app start, 5 days on: still hidden for the 14 days.
      await tester.pumpWidget(const SizedBox());
      await tester.pumpWidget(_app(h, const OverrideSuggestionBanner(), now: _tuesday.add(const Duration(days: 5))));
      await tester.pumpAndSettle();
      expect(find.byKey(const Key('override_suggestion_banner')), findsNothing);
      // 15 days on: back.
      await tester.pumpWidget(const SizedBox());
      await tester.pumpWidget(_app(h, const OverrideSuggestionBanner(), now: _tuesday.add(const Duration(days: 15))));
      await tester.pumpAndSettle();
      expect(find.text('Usually out with Friends? Make it your default.'), findsOneWidget);
    });

    testWidgets('never in the first session', (tester) async {
      final h = await _harness(skipped: ['U2'], sessionsBefore: 0);
      h.suggestion = {'key': 'company', 'value': 'comp_friends', 'current': ''};
      await tester.pumpWidget(_app(h, const OverrideSuggestionBanner()));
      await tester.pumpAndSettle();
      expect(find.byKey(const Key('override_suggestion_banner')), findsNothing);
    });

    testWidgets('company answered: the usual suggestion, unchanged', (tester) async {
      final h = await _harness(skipped: ['U5'], sessionsBefore: 0);
      h.suggestion = {'key': 'company', 'value': 'comp_friends', 'current': 'comp_solo'};
      await tester.pumpWidget(_app(h, const OverrideSuggestionBanner()));
      await tester.pumpAndSettle();
      expect(find.textContaining('Make Friends your usual company?'), findsOneWidget);
      expect(find.text('No thanks'), findsOneWidget);
    });
  });
}
