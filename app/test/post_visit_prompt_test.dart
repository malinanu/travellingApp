// The post-visit card shows on app open when the server lists a visit
// (a redeemed QR code or a reservation at least an hour ago), and is asked
// at most once per visit.

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'package:spotto/core/analytics/place_events.dart';
import 'package:spotto/core/storage/local_store.dart';
import 'package:spotto/core_engine/deal_used_prompt.dart';
import 'package:spotto/core_engine/post_visit_feedback.dart';
import 'package:spotto/core_engine/post_visit_prompt.dart';
import 'package:spotto/data/models/core_engine_models.dart';
import 'package:spotto/data/repositories/repositories.dart';

void _mockSecureStorage() {
  const channel = MethodChannel('plugins.it_nomads.com/flutter_secure_storage');
  TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger.setMockMethodCallHandler(channel, (call) async {
    switch (call.method) {
      case 'readAll':
        return <String, String>{};
      case 'containsKey':
        return false;
      default:
        return null;
    }
  });
}

/// The server side: it keeps listing a visit until it's answered or
/// dismissed, unless [forgetful] (a dismissal that never arrived).
class _FakeApi implements VisitFeedbackApi {
  _FakeApi(this.visits, {this.forgetful = false});
  final List<PendingVisit> visits;
  final bool forgetful;
  int pendingCalls = 0;
  final answers = <Map<String, dynamic>>[];
  final dismissed = <String>[];

  @override
  Future<List<PendingVisit>> pending() async {
    pendingCalls++;
    return List.of(visits);
  }

  @override
  Future<void> answer(PostVisitFeedback feedback) async {
    answers.add(feedback.toJson());
    visits.removeWhere((v) => v.ref == feedback.visitRef);
  }

  @override
  Future<void> dismiss(PendingVisit visit) async {
    dismissed.add(visit.key);
    if (!forgetful) visits.remove(visit);
  }
}

/// The deal questions' server side.
class _FakeDealApi implements DealCheckApi {
  _FakeDealApi(this.checks);
  final List<PendingDealCheck> checks;
  int pendingCalls = 0;
  final answers = <String, bool?>{};

  @override
  Future<List<PendingDealCheck>> pending() async {
    pendingCalls++;
    return List.of(checks);
  }

  @override
  Future<void> answer(String claimId, bool? used) async {
    answers[claimId] = used;
    checks.removeWhere((c) => c.claimId == claimId);
  }
}

const _kottu = PendingVisit(
  kind: VisitKind.claim,
  ref: 'clm_1',
  placeId: 'plc_kottu',
  name: 'Kottu Corner',
  tags: ['street-food'],
);

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  late LocalStore store;

  setUp(() async {
    SharedPreferences.setMockInitialValues({});
    _mockSecureStorage();
    store = await LocalStore.init();
  });

  Future<void> openApp(WidgetTester tester, _FakeApi api,
      {bool active = true, _FakeDealApi? deals, bool dealsActive = false}) async {
    // A new key each time = a fresh app start with the same device storage.
    await tester.pumpWidget(ProviderScope(
      key: UniqueKey(),
      overrides: [
        localStoreProvider.overrideWithValue(store),
        visitFeedbackApiProvider.overrideWithValue(api),
        postVisitFeedbackActiveProvider.overrideWithValue(active),
        dealCheckApiProvider.overrideWithValue(deals ?? _FakeDealApi([])),
        dealUsedQuestionActiveProvider.overrideWithValue(dealsActive),
        postVisitFeedbackLoggerProvider.overrideWithValue(
          PostVisitFeedbackLogger(tracker: PlaceEventTracker(autoFlush: false, send: (_) async {})),
        ),
      ],
      child: const MaterialApp(home: Scaffold(body: PostVisitFeedbackPrompt(child: Text('Home')))),
    ));
    await tester.pumpAndSettle();
  }

  testWidgets('shows the card on app open when a visit is pending, and saves the answer', (tester) async {
    final api = _FakeApi([_kottu]);
    await openApp(tester, api);

    expect(api.pendingCalls, 1);
    expect(find.text('How was Kottu Corner?'), findsOneWidget);

    await tester.tap(find.byKey(const Key('feedback_vibe_quieter')));
    await tester.tap(find.byKey(const Key('feedback_return_yes')));
    await tester.tap(find.byKey(const Key('feedback_star_5')));
    await tester.pump();
    await tester.tap(find.byKey(const Key('feedback_submit_button')));
    await tester.pumpAndSettle();

    expect(find.text('How was Kottu Corner?'), findsNothing);
    expect(api.answers, [
      {'visitKind': 'claim', 'visitRef': 'clm_1', 'vibeAnswer': 'quieter', 'wouldReturn': true, 'rating': 5},
    ]);
    // The engine learned from it: the place's tags gained weight on the
    // stored profile that matching reads.
    final profile = UserProfile.fromJson(store.getJson(StoreKeys.userProfile)!);
    expect(profile.tagWeights.values, isNotEmpty);
    expect(profile.tagWeights.values.every((w) => w > 0), isTrue);
  });

  testWidgets('a closed card is dismissed and never shown twice for the same visit', (tester) async {
    // The server still lists the visit (its dismissal got lost): the
    // device still doesn't ask again.
    final api = _FakeApi([_kottu], forgetful: true);
    await openApp(tester, api);
    expect(find.text('How was Kottu Corner?'), findsOneWidget);

    await tester.tap(find.byKey(const Key('feedback_close_button')));
    await tester.pumpAndSettle();
    expect(api.dismissed, ['claim:clm_1']);

    await openApp(tester, api);
    expect(api.pendingCalls, 2);
    expect(find.text('How was Kottu Corner?'), findsNothing);
    expect(api.answers, isEmpty);
  });

  testWidgets('coming back to the app asks about a newer visit, one card per open', (tester) async {
    final api = _FakeApi([]);
    await openApp(tester, api);
    expect(find.byType(PostVisitFeedbackSheet), findsNothing);

    api.visits.addAll([
      const PendingVisit(kind: VisitKind.booking, ref: 'bkg_2', placeId: 'plc_bar', name: 'Sunset Bar'),
      _kottu,
    ]);
    for (final s in [AppLifecycleState.inactive, AppLifecycleState.hidden, AppLifecycleState.paused,
        AppLifecycleState.hidden, AppLifecycleState.inactive, AppLifecycleState.resumed]) {
      tester.binding.handleAppLifecycleStateChanged(s);
    }
    await tester.pumpAndSettle();

    expect(find.text('How was Sunset Bar?'), findsOneWidget);
    expect(find.text('How was Kottu Corner?'), findsNothing);
  });

  testWidgets('asks nothing when signed out or switched off', (tester) async {
    final api = _FakeApi([_kottu]);
    await openApp(tester, api, active: false);
    expect(api.pendingCalls, 0);
    expect(find.byType(PostVisitFeedbackSheet), findsNothing);
  });

  testWidgets('a visit with a deal asks "Did you use this deal?" inside the card: one prompt', (tester) async {
    final api = _FakeApi([
      const PendingVisit(
          kind: VisitKind.claim, ref: 'clm_1', placeId: 'plc_kottu', name: 'Kottu Corner',
          dealClaimId: 'clm_1', dealLabel: 'Free dessert'),
    ]);
    final deals = _FakeDealApi([const PendingDealCheck(claimId: 'clm_9', placeId: 'plc_x', name: 'Other')]);
    await openApp(tester, api, deals: deals, dealsActive: true);

    expect(find.text('Did you use this deal? (Free dessert)'), findsOneWidget);
    await tester.tap(find.byKey(const Key('feedback_vibe_as_expected')));
    await tester.tap(find.byKey(const Key('feedback_return_yes')));
    await tester.pump();
    // The deal question must be answered before sending.
    expect(tester.widget<FilledButton>(find.byKey(const Key('feedback_submit_button'))).onPressed, isNull);
    await tester.ensureVisible(find.byKey(const Key('feedback_deal_yes')));
    await tester.tap(find.byKey(const Key('feedback_deal_yes')));
    await tester.pump();
    await tester.tap(find.byKey(const Key('feedback_submit_button')));
    await tester.pumpAndSettle();

    expect(api.answers.single['dealUsed'], true);
    // One prompt per open: the standalone question waits.
    expect(deals.pendingCalls, 0);
    expect(find.byType(DealUsedSheet), findsNothing);
  });

  testWidgets('with no card to show, the deal question is asked on its own, once', (tester) async {
    final api = _FakeApi([]);
    final deals = _FakeDealApi([const PendingDealCheck(claimId: 'clm_5', placeId: 'plc_1', name: 'Galle Fort Café', dealLabel: '2 for 1')]);
    await openApp(tester, api, deals: deals, dealsActive: true);

    expect(find.text('Did you use this deal? (2 for 1)'), findsOneWidget);
    await tester.tap(find.byKey(const Key('deal_used_no')));
    await tester.pumpAndSettle();
    expect(deals.answers, {'clm_5': false});

    // Even if the server still listed it, the device doesn't ask again.
    deals.checks.add(const PendingDealCheck(claimId: 'clm_5', placeId: 'plc_1', name: 'Galle Fort Café'));
    await openApp(tester, api, deals: deals, dealsActive: true);
    expect(find.byType(DealUsedSheet), findsNothing);
  });

  testWidgets('closing the deal question closes it for good', (tester) async {
    final deals = _FakeDealApi([const PendingDealCheck(claimId: 'clm_6', placeId: 'plc_1', name: 'Galle Fort Café')]);
    await openApp(tester, _FakeApi([]), active: false, deals: deals, dealsActive: true);
    expect(find.text('Did you use this deal?'), findsOneWidget);
    await tester.tap(find.byKey(const Key('deal_used_close')));
    await tester.pumpAndSettle();
    expect(deals.answers.containsKey('clm_6'), isTrue);
    expect(deals.answers['clm_6'], isNull);
  });

  testWidgets('a tapped "How was …?" push opens that visit\'s card first', (tester) async {
    final api = _FakeApi([
      const PendingVisit(kind: VisitKind.booking, ref: 'bkg_new', placeId: 'plc_bar', name: 'Sunset Bar'),
      _kottu,
    ]);
    await openApp(tester, api, active: false); // nothing asked yet on this open
    // Same device storage, app now active: the push names the older visit.
    await tester.pumpWidget(ProviderScope(
      key: UniqueKey(),
      overrides: [
        localStoreProvider.overrideWithValue(store),
        visitFeedbackApiProvider.overrideWithValue(api),
        postVisitFeedbackActiveProvider.overrideWithValue(true),
        dealUsedQuestionActiveProvider.overrideWithValue(false),
        postVisitFeedbackLoggerProvider.overrideWithValue(
          PostVisitFeedbackLogger(tracker: PlaceEventTracker(autoFlush: false, send: (_) async {})),
        ),
      ],
      child: Consumer(builder: (context, ref, _) {
        ref.read(postVisitRequestProvider.notifier).request('claim:clm_1');
        return const MaterialApp(home: Scaffold(body: PostVisitFeedbackPrompt(child: Text('Home'))));
      }),
    ));
    await tester.pumpAndSettle();
    expect(find.text('How was Kottu Corner?'), findsOneWidget);
    expect(find.text('How was Sunset Bar?'), findsNothing);
  });

  test('visitKeyFromPush reads only well-formed "How was …?" pushes', () {
    expect(visitKeyFromPush({'type': 'visit_feedback', 'visitKind': 'booking', 'visitRef': 'bkg_1'}), 'booking:bkg_1');
    expect(visitKeyFromPush({'type': 'visit_feedback', 'visitKind': 'claim', 'visitRef': '../x'}), isNull);
    expect(visitKeyFromPush({'type': 'visit_feedback', 'visitKind': 'trip', 'visitRef': 'a'}), isNull);
    expect(visitKeyFromPush({'type': 'deal_confirmed', 'visitKind': 'claim', 'visitRef': 'a'}), isNull);
  });

  test('PendingVisit.fromJson reads the deal question', () {
    final v = PendingVisit.fromJson({
      'visitKind': 'claim',
      'visitRef': 'clm_1',
      'placeId': 'plc_1',
      'name': 'X',
      'dealClaimId': 'clm_1',
      'dealLabel': 'Free dessert',
    })!;
    expect(v.dealClaimId, 'clm_1');
    expect(v.dealLabel, 'Free dessert');
    final none = PendingVisit.fromJson({'visitKind': 'claim', 'visitRef': 'clm_2', 'placeId': 'plc_1'})!;
    expect(none.dealClaimId, isNull);
    expect(none.dealLabel, isNull);
  });

  test('PendingVisit.fromJson reads the server shape and drops bad rows', () {
    final v = PendingVisit.fromJson({
      'visitKind': 'booking',
      'visitRef': 'bkg_1',
      'visitTime': '2026-12-20T10:00:00Z',
      'placeId': 'plc_1',
      'name': 'Galle Fort Café',
      'tags': ['cafe', 3],
    })!;
    expect(v.key, 'booking:bkg_1');
    expect(v.tags, ['cafe']);
    expect(v.visitTime, DateTime.utc(2026, 12, 20, 10));
    expect(PendingVisit.fromJson({'visitKind': 'visit', 'visitRef': 'x', 'placeId': 'p'}), isNull);
    expect(PendingVisit.fromJson({'visitKind': 'claim', 'visitRef': '', 'placeId': 'p'}), isNull);
  });
}
