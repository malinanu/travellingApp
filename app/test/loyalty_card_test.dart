import 'package:dio/dio.dart';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:qr_flutter/qr_flutter.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'package:spotto/core/api/api_client.dart';
import 'package:spotto/core/storage/local_store.dart';
import 'package:spotto/data/models/models.dart';
import 'package:spotto/data/repositories/repositories.dart';
import 'package:spotto/features/traveller/place_detail/loyalty_card.dart';

/// A signed-in traveller.
class _SignedIn extends AuthNotifier {
  @override
  bool build() => true;
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  setUp(() {
    TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger.setMockMethodCallHandler(
      const MethodChannel('plugins.it_nomads.com/flutter_secure_storage'),
      (call) async => null,
    );
  });

  test('PlaceLoyalty reads the program and the traveller\'s card', () {
    final p = PlaceLoyalty.fromJson({
      'program': {'stampsNeeded': 8, 'reward': 'Free coffee'},
      'card': {'id': 'lyc_1', 'stamps': 3, 'stampsNeeded': 8, 'reward': 'Free coffee', 'status': 'collecting'},
      'qrSeconds': 90,
    });
    expect(p.offered, isTrue);
    expect(p.stamps, 3);
    expect(p.needed, 8);
    expect(p.qrSeconds, 90);
    expect(p.rewardReady, isFalse);

    // Card switched off, but a reward still waits: still shown.
    final waiting = PlaceLoyalty.fromJson({
      'program': null,
      'card': {'id': 'lyc_1', 'stamps': 8, 'stampsNeeded': 8, 'reward': 'Free coffee', 'status': 'reward_ready'},
    });
    expect(waiting.offered, isFalse);
    expect(waiting.visible, isTrue);
    expect(waiting.rewardReady, isTrue);

    expect(PlaceLoyalty.fromJson({'program': null, 'card': null}).visible, isFalse);
  });

  Future<(ProviderContainer, List<String>)> setUpApi(List<Map<String, dynamic>> loyaltyStates) async {
    SharedPreferences.setMockInitialValues({});
    final store = await LocalStore.init();
    final api = ApiClient(store);
    final calls = <String>[];
    var gets = 0;
    var tokens = 0;
    api.dio.interceptors.add(InterceptorsWrapper(
      onRequest: (options, handler) {
        calls.add('${options.method} ${options.path}');
        if (options.method == 'POST' && options.path.endsWith('/qr')) {
          tokens++;
          handler.resolve(Response(requestOptions: options, statusCode: 200, data: {
            ...loyaltyStates[(gets - 1).clamp(0, loyaltyStates.length - 1)],
            'token': 'LOYAL-TOKEN$tokens',
          }));
          return;
        }
        // The first GET loads the card; each later one is a check.
        gets++;
        handler.resolve(Response(
          requestOptions: options,
          statusCode: 200,
          data: loyaltyStates[(gets - 1).clamp(0, loyaltyStates.length - 1)],
        ));
      },
    ));
    final container = ProviderContainer(overrides: [
      localStoreProvider.overrideWithValue(store),
      apiProvider.overrideWithValue(api),
      authProvider.overrideWith(_SignedIn.new),
    ]);
    return (container, calls);
  }

  Map<String, dynamic> loyalty(int stamps, {String status = 'collecting', String id = 'lyc_1'}) => {
        'program': {'stampsNeeded': 3, 'reward': 'Free coffee'},
        'card': stamps == 0 && status == 'collecting'
            ? null
            : {'id': id, 'stamps': stamps, 'stampsNeeded': 3, 'reward': 'Free coffee', 'status': status},
        'qrSeconds': 120,
      };

  testWidgets('A place with no loyalty card shows nothing', (tester) async {
    final (container, _) = await setUpApi([
      {'program': null, 'card': null, 'qrSeconds': 120},
    ]);
    addTearDown(container.dispose);
    await tester.pumpWidget(UncontrolledProviderScope(
      container: container,
      child: const MaterialApp(home: Scaffold(body: LoyaltyCardSection(placeId: 'plc_1'))),
    ));
    await tester.pump(const Duration(milliseconds: 50));
    expect(find.byKey(const Key('loyalty_card')), findsNothing);
    await tester.pump(const Duration(seconds: 1));
  });

  testWidgets('Show card shows a personal QR and a stamp moments after the scan', (tester) async {
    final (container, calls) = await setUpApi([loyalty(1), loyalty(2)]);
    addTearDown(container.dispose);
    await tester.pumpWidget(UncontrolledProviderScope(
      container: container,
      child: const MaterialApp(home: Scaffold(body: SingleChildScrollView(child: LoyaltyCardSection(placeId: 'plc_1')))),
    ));
    await tester.pump(const Duration(milliseconds: 50));
    expect(find.text('Loyalty card · 1 of 3 stamps'), findsOneWidget);
    expect(find.text('Reward: Free coffee'), findsOneWidget);
    expect(find.byKey(const Key('loyalty_card_qr')), findsNothing);

    await tester.tap(find.byKey(const Key('loyalty_card_toggle')));
    await tester.pump(const Duration(milliseconds: 50));
    final qr = tester.widget<QrImageView>(find.byType(QrImageView));
    expect(qr, isNotNull);
    expect(calls, contains('POST /me/loyalty/plc_1/qr'));
    expect(find.textContaining('screenshot'), findsOneWidget);

    // Staff scan: the next check sees the stamp and shows a new QR.
    await tester.pump(const Duration(seconds: 3));
    await tester.pump(const Duration(milliseconds: 50));
    await tester.pump(const Duration(milliseconds: 50));
    expect(find.text('Loyalty card · 2 of 3 stamps'), findsOneWidget);
    expect(find.text('Stamp added!'), findsOneWidget);
    expect(calls.where((c) => c.startsWith('POST')).length, 2);

    // Hide stops the checks.
    await tester.tap(find.byKey(const Key('loyalty_card_toggle')));
    await tester.pump();
    expect(find.byKey(const Key('loyalty_card_qr')), findsNothing);
    await tester.pumpWidget(const SizedBox());
    await tester.pump(const Duration(seconds: 5));
  });

  testWidgets('A full card shows the reward', (tester) async {
    final (container, _) = await setUpApi([loyalty(3, status: 'reward_ready')]);
    addTearDown(container.dispose);
    await tester.pumpWidget(UncontrolledProviderScope(
      container: container,
      child: const MaterialApp(home: Scaffold(body: SingleChildScrollView(child: LoyaltyCardSection(placeId: 'plc_1')))),
    ));
    await tester.pump(const Duration(milliseconds: 50));
    expect(find.text('Reward ready: Free coffee'), findsOneWidget);
    await tester.tap(find.byKey(const Key('loyalty_card_toggle')));
    await tester.pump(const Duration(milliseconds: 50));
    expect(find.text('Show this to staff when they give you your reward.'), findsOneWidget);
    await tester.pumpWidget(const SizedBox());
    await tester.pump(const Duration(seconds: 5));
  });
}
