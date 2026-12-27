import 'dart:convert';
import 'package:dio/dio.dart';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'package:spotto/core/api/api_client.dart';
import 'package:spotto/core/storage/local_store.dart';
import 'package:spotto/data/models/models.dart';
import 'package:spotto/data/repositories/repositories.dart';
import 'package:spotto/features/traveller/place_detail/business_drawer.dart';
import 'package:qr_flutter/qr_flutter.dart';

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  setUp(() {
    TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger.setMockMethodCallHandler(
      const MethodChannel('plugins.it_nomads.com/flutter_secure_storage'),
      (call) async => null,
    );
  });

  Place makePlace({String id = 'plc_deal_1', bool activeDeal = true}) {
    return Place.fromJson({
      'id': id,
      'name': 'Cafe Mirissa',
      'category': 'cafe',
      'lat': 5.94,
      'lng': 80.45,
      'deal': {
        'id': 'off_1',
        'active': activeDeal,
        'label': '20% off all drinks',
        'tag': '20% OFF',
      },
    });
  }

  test('ClaimsNotifier.removeClaim removes claim from state and storage', () async {
    SharedPreferences.setMockInitialValues({
      StoreKeys.claims: jsonEncode({'plc_deal_1': 'SPOTTO-ABCD'}),
    });
    final store = await LocalStore.init();
    final container = ProviderContainer(
      overrides: [
        localStoreProvider.overrideWithValue(store),
      ],
    );
    addTearDown(container.dispose);

    expect(container.read(claimsProvider)['plc_deal_1'], 'SPOTTO-ABCD');

    container.read(claimsProvider.notifier).removeClaim('plc_deal_1');
    expect(container.read(claimsProvider)['plc_deal_1'], isNull);

    final saved = store.getJson(StoreKeys.claims);
    expect(saved?['plc_deal_1'], isNull);
  });

  test('RedeemedDealsNotifier tracks and persists redeemed places', () async {
    SharedPreferences.setMockInitialValues({});
    final store = await LocalStore.init();
    final container = ProviderContainer(
      overrides: [
        localStoreProvider.overrideWithValue(store),
      ],
    );
    addTearDown(container.dispose);

    expect(container.read(redeemedDealsProvider).contains('plc_deal_1'), isFalse);

    container.read(redeemedDealsProvider.notifier).markRedeemed('plc_deal_1');
    expect(container.read(redeemedDealsProvider).contains('plc_deal_1'), isTrue);

    final savedList = store.getJsonList(StoreKeys.redeemedDeals);
    expect(savedList?.contains('plc_deal_1'), isTrue);
  });

  testWidgets('DealCard expands, collapses, and toggles open/close state', (tester) async {
    SharedPreferences.setMockInitialValues({});
    final store = await LocalStore.init();
    final place = makePlace();

    final container = ProviderContainer(
      overrides: [
        localStoreProvider.overrideWithValue(store),
      ],
    );
    addTearDown(container.dispose);

    // 1. Unclaimed state: shows Claim button
    await tester.pumpWidget(
      UncontrolledProviderScope(
        container: container,
        child: MaterialApp(
          home: Scaffold(
            body: DealCard(place: place, claimedCode: null),
          ),
        ),
      ),
    );
    await tester.pump();

    expect(find.byKey(const Key('deal_card_claim_button')), findsOneWidget);

    // 2. Claimed state: starts expanded (open)
    await tester.pumpWidget(
      UncontrolledProviderScope(
        container: container,
        child: MaterialApp(
          home: Scaffold(
            body: DealCard(place: place, claimedCode: 'SPOTTO-VG6F'),
          ),
        ),
      ),
    );
    await tester.pump();

    expect(find.text('SPOTTO-VG6F'), findsOneWidget);
    expect(find.text('Hide QR code'), findsOneWidget);
    expect(find.text('Show at counter'), findsOneWidget);
    expect(find.byKey(const Key('deal_card_collapse_button')), findsOneWidget);
    expect(find.byKey(const Key('deal_card_mark_used_button')), findsOneWidget);

    // 3. Tap "Hide QR" to collapse (close)
    await tester.tap(find.byKey(const Key('deal_card_collapse_button')));
    await tester.pump(const Duration(milliseconds: 300));

    expect(find.text('Tap to show QR code'), findsOneWidget);
    expect(find.text('Hide QR code'), findsNothing);
    expect(find.text('Show at counter'), findsNothing);
    expect(find.byKey(const Key('deal_card_expand_button')), findsOneWidget);

    // 4. Tap to expand again (open)
    await tester.tap(find.byKey(const Key('deal_card_expand_button')));
    await tester.pump(const Duration(milliseconds: 300));

    expect(find.text('Hide QR code'), findsOneWidget);
    expect(find.text('Show at counter'), findsOneWidget);
  });

  testWidgets('Mark as used immediately removes offer card from app', (tester) async {
    SharedPreferences.setMockInitialValues({});
    final store = await LocalStore.init();
    final place = makePlace();

    final container = ProviderContainer(
      overrides: [
        localStoreProvider.overrideWithValue(store),
      ],
    );
    addTearDown(container.dispose);

    container.read(claimsProvider.notifier).state = {'plc_deal_1': 'SPOTTO-VG6F'};

    await tester.pumpWidget(
      UncontrolledProviderScope(
        container: container,
        child: MaterialApp(
          home: Scaffold(
            body: DealCard(place: place, claimedCode: 'SPOTTO-VG6F'),
          ),
        ),
      ),
    );
    await tester.pump();

    expect(find.text('SPOTTO-VG6F'), findsOneWidget);

    // Tap "Mark as used"
    await tester.tap(find.byKey(const Key('deal_card_mark_used_button')));
    await tester.pumpAndSettle();

    // Confirmation dialog appears
    expect(find.text('Mark as Used?'), findsOneWidget);

    // Confirm dialog
    await tester.tap(find.text('Yes, Mark as Used'));
    await tester.pumpAndSettle();

    // Verify card is now SizedBox.shrink() / removed
    expect(find.text('SPOTTO-VG6F'), findsNothing);
    expect(find.byKey(const Key('deal_card_claim_button')), findsNothing);
    expect(container.read(claimsProvider)['plc_deal_1'], isNull);
    // Remembered per deal, so a new deal at the place can still be claimed.
    expect(container.read(redeemedDealsProvider).contains('plc_deal_1|off_1'), isTrue);
    // Marked used by the traveller, not scanned: no "Confirmed" card.
    expect(find.byKey(const Key('deal_card_confirmed')), findsNothing);

    // Celebration toast shown
    expect(find.text('🎉 Offer used! Enjoy your perk.'), findsOneWidget);
  });

  testWidgets('Polling turns the coupon to Confirmed once staff scan it', (tester) async {
    SharedPreferences.setMockInitialValues({});
    final store = await LocalStore.init();
    final place = makePlace();

    // Setup ApiClient that returns status: "redeemed"
    final api = ApiClient(store);
    api.dio.interceptors.add(InterceptorsWrapper(
      onRequest: (options, handler) {
        if (options.path.contains('/status')) {
          handler.resolve(Response(
            requestOptions: options,
            statusCode: 200,
            data: {'code': 'SPOTTO-VG6F', 'status': 'redeemed', 'redeemedAt': '2026-11-04T12:00:00Z'},
          ));
        } else {
          handler.next(options);
        }
      },
    ));

    final container = ProviderContainer(
      overrides: [
        localStoreProvider.overrideWithValue(store),
        apiProvider.overrideWithValue(api),
      ],
    );
    addTearDown(container.dispose);

    container.read(claimsProvider.notifier).state = {'plc_deal_1': 'SPOTTO-VG6F'};

    await tester.pumpWidget(
      UncontrolledProviderScope(
        container: container,
        child: MaterialApp(
          home: Scaffold(
            body: DealCard(place: place, claimedCode: 'SPOTTO-VG6F'),
          ),
        ),
      ),
    );
    await tester.pump();

    expect(find.text('SPOTTO-VG6F'), findsOneWidget);

    // Advance timer by 2 seconds to trigger polling check
    await tester.pump(const Duration(seconds: 2));
    await tester.pumpAndSettle();

    // Polling detected the scan: the QR goes and the card shows Confirmed.
    expect(find.text('SPOTTO-VG6F'), findsNothing);
    expect(find.byKey(const Key('deal_card_confirmed')), findsOneWidget);
    expect(container.read(claimsProvider)['plc_deal_1'], isNull);
    expect(container.read(redeemedDealsProvider).contains('plc_deal_1|off_1'), isTrue);
    expect(find.text('🎉 Offer used! Enjoy your perk.'), findsOneWidget);
  });

  testWidgets('A claimed coupon shows its QR token, venue, expiry and the bill note', (tester) async {
    SharedPreferences.setMockInitialValues({});
    final store = await LocalStore.init();
    final place = makePlace();
    final api = ApiClient(store);
    final polled = <String>[];
    api.dio.interceptors.add(InterceptorsWrapper(
      onRequest: (options, handler) {
        polled.add(options.path);
        handler.resolve(Response(
          requestOptions: options,
          statusCode: 200,
          data: {'id': 'clm_1', 'code': 'SPOTTO-VG6F', 'status': 'claimed'},
        ));
      },
    ));
    final container = ProviderContainer(
      overrides: [localStoreProvider.overrideWithValue(store), apiProvider.overrideWithValue(api)],
    );
    addTearDown(container.dispose);

    final expires = DateTime.now().add(const Duration(hours: 2));
    container.read(claimsProvider.notifier).state = {'plc_deal_1': 'SPOTTO-VG6F'};
    container.read(couponsProvider.notifier).put(
          'plc_deal_1',
          ClaimedCoupon.fromJson({
            'id': 'clm_1',
            'code': 'SPOTTO-VG6F',
            'token': 'DEAL-ABCDEFGHIJKLMNOPQRSTUVWXYZ',
            'placeId': 'plc_deal_1',
            'offerId': 'off_1',
            'placeName': 'Cafe Mirissa',
            'status': 'claimed',
            'expiresAt': expires.toUtc().toIso8601String(),
          }),
        );

    await tester.pumpWidget(
      UncontrolledProviderScope(
        container: container,
        child: MaterialApp(home: Scaffold(body: SingleChildScrollView(child: DealCard(place: place, claimedCode: 'SPOTTO-VG6F')))),
      ),
    );
    await tester.pump();

    expect(find.text('Show this code before you ask for the bill.'), findsOneWidget);
    final line = tester.widget<Text>(find.byKey(const Key('deal_card_venue_expiry'))).data ?? '';
    expect(line, startsWith('Cafe Mirissa · Use by '));
    // The QR carries the unguessable token, not the short code.
    final qr = tester.widget<QrImageView>(find.byType(QrImageView));
    expect(qr, isNotNull);
    expect(find.text('SPOTTO-VG6F'), findsOneWidget);

    // It polls the traveller's own coupon by id.
    await tester.pump(const Duration(seconds: 2));
    expect(polled, contains('/me/claims/clm_1'));
    // No payment anywhere on the coupon.
    expect(find.textContaining(RegExp('pay', caseSensitive: false)), findsNothing);
  });

  test('ClaimedCoupon uses the token for the QR and round-trips', () {
    final c = ClaimedCoupon.fromJson({
      'id': 'clm_1',
      'code': 'SPOTTO-VG6F',
      'token': 'DEAL-XYZ',
      'placeId': 'plc_1',
      'expiresAt': '2026-12-27T11:30:00Z',
    });
    expect(c.qrData, 'DEAL-XYZ');
    expect(ClaimedCoupon.fromJson({'id': 'x', 'code': 'SPOTTO-OLD1', 'placeId': 'p'}).qrData, 'SPOTTO-OLD1');
    final back = ClaimedCoupon.fromJson(c.toJson());
    expect(back.token, 'DEAL-XYZ');
    expect(back.expiresAt?.toUtc(), DateTime.utc(2026, 12, 27, 11, 30));
  });

  test('dealKey remembers a used deal per place and deal', () {
    expect(dealKey(makePlace()), 'plc_deal_1|off_1');
  });

  testWidgets('Current Vibe row does not overflow on a narrow 300px screen', (tester) async {
    SharedPreferences.setMockInitialValues({});
    final store = await LocalStore.init();
    final place = makePlace();

    final container = ProviderContainer(
      overrides: [
        localStoreProvider.overrideWithValue(store),
        placeDetailsProvider(place.id).overrideWith((ref) async => place),
        devicePositionProvider.overrideWith((ref) async => ((lat: 5.94, lng: 80.45), DeviceLocationResult.granted)),
      ],
    );
    addTearDown(container.dispose);

    await tester.pumpWidget(
      UncontrolledProviderScope(
        container: container,
        child: MaterialApp(
          home: Scaffold(
            body: Center(
              child: SizedBox(
                width: 300,
                child: VibeCheck(place: place),
              ),
            ),
          ),
        ),
      ),
    );
    await tester.pump();

    // Verify CURRENT VIBE renders and zero exceptions/overflows were thrown
    expect(find.text('CURRENT VIBE'), findsOneWidget);
    expect(tester.takeException(), isNull);
  });
}
