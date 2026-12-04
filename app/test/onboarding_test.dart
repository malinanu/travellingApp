import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:go_router/go_router.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'package:spotto/core/storage/local_store.dart';
import 'package:spotto/core_engine/core_engine.dart';
import 'package:spotto/data/repositories/nearby_alerts_repository.dart';
import 'package:spotto/data/repositories/repositories.dart';
import 'package:spotto/features/traveller/onboarding/onboarding_screen.dart';
import 'package:spotto/core/api/api_client.dart';

class _FakeNearbyAlertsNotifier extends NearbyAlertsNotifier {
  @override
  NearbyAlertsState build() => const NearbyAlertsState();
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  Future<LocalStore> initStore() async {
    SharedPreferences.setMockInitialValues({});
    const channel = MethodChannel('plugins.it_nomads.com/flutter_secure_storage');
    TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
        .setMockMethodCallHandler(channel, (call) async {
      switch (call.method) {
        case 'read':
          return null;
        case 'readAll':
          return <String, String>{};
        case 'containsKey':
          return false;
        default:
          return null;
      }
    });
    return LocalStore.init();
  }

  Widget buildApp(LocalStore store) {
    final client = ApiClient(store);
    final router = GoRouter(
      initialLocation: '/onboarding',
      routes: [
        GoRoute(
          path: '/onboarding',
          builder: (_, __) => const OnboardingScreen(),
        ),
        GoRoute(
          path: '/t',
          builder: (_, __) => const Scaffold(body: Text('Traveller Home')),
        ),
      ],
    );
    return ProviderScope(
      overrides: [
        localStoreProvider.overrideWithValue(store),
        apiProvider.overrideWithValue(client),
        nearbyAlertsProvider.overrideWith(() => _FakeNearbyAlertsNotifier()),
      ],
      child: MaterialApp.router(routerConfig: router),
    );
  }

  testWidgets('U0-U8 onboarding shows required vs optional indicators, validates required steps, and supports skipping optional steps', (tester) async {
    tester.view.physicalSize = const Size(900, 2400);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(tester.view.reset);

    final store = await initStore();
    await tester.pumpWidget(buildApp(store));
    await tester.pump(const Duration(milliseconds: 300));

    // U0: Welcome
    expect(find.text('Ayubowan 👋'), findsOneWidget);
    await tester.tap(find.text('Get Started'));
    await tester.pump(const Duration(milliseconds: 300));

    // U1: Travel style (Required)
    expect(find.text('U1 · Step 1 of 8'), findsOneWidget);
    expect(find.text('Required'), findsOneWidget);
    await tester.tap(find.text('Next'));
    await tester.pump(const Duration(milliseconds: 300));
    expect(find.text('Pick at least one travel style'), findsOneWidget);

    await tester.tap(find.text('Digital Nomad'));
    await tester.pump(const Duration(milliseconds: 300));
    await tester.tap(find.text('Next'));
    await tester.pump(const Duration(milliseconds: 300));

    // U2: Canonical tag taxonomy interests (Required)
    expect(find.text('U2 · Step 2 of 8'), findsOneWidget);
    expect(find.text('Required'), findsOneWidget);
    await tester.tap(find.text('Next'));
    await tester.pump(const Duration(milliseconds: 300));
    expect(find.text('Pick at least one interest'), findsOneWidget);

    await tester.tap(find.text('Surfing'));
    await tester.tap(find.text('Specialty Coffee'));
    await tester.pump(const Duration(milliseconds: 300));
    await tester.tap(find.text('Next'));
    await tester.pump(const Duration(milliseconds: 300));

    // U3: Sri Lanka Areas (Optional)
    expect(find.text('U3 · Step 3 of 8'), findsOneWidget);
    expect(find.text('Optional'), findsOneWidget);
    expect(find.text('Skip'), findsOneWidget);
    await tester.tap(find.text('Weligama'));
    await tester.pump(const Duration(milliseconds: 300));
    await tester.tap(find.text('Next'));
    await tester.pump(const Duration(milliseconds: 300));

    // U4: Budget Tier (Optional) -> Skip
    expect(find.text('U4 · Step 4 of 8'), findsOneWidget);
    expect(find.text('Optional'), findsOneWidget);
    await tester.tap(find.text('Skip'));
    await tester.pump(const Duration(milliseconds: 300));

    // U5: Daily Pace (Optional) -> Select Relaxed & Next
    expect(find.text('U5 · Step 5 of 8'), findsOneWidget);
    expect(find.text('Optional'), findsOneWidget);
    await tester.tap(find.text('Relaxed'));
    await tester.pump(const Duration(milliseconds: 300));
    await tester.tap(find.text('Next'));
    await tester.pump(const Duration(milliseconds: 300));

    // U6: Avoided Tags (Optional) -> Skip
    expect(find.text('U6 · Step 6 of 8'), findsOneWidget);
    expect(find.text('Optional'), findsOneWidget);
    await tester.tap(find.text('Skip'));
    await tester.pump(const Duration(milliseconds: 300));

    // U7: About You (Optional) -> Enter name & Next
    expect(find.text('U7 · Step 7 of 8'), findsOneWidget);
    expect(find.text('Optional'), findsOneWidget);
    await tester.enterText(find.byType(TextField).first, 'Maya');
    await tester.pump(const Duration(milliseconds: 300));
    await tester.tap(find.text('Next'));
    await tester.pump(const Duration(milliseconds: 300));

    // U8: Privacy & Permissions (Required) -> Finish
    expect(find.text('U8 · Step 8 of 8'), findsOneWidget);
    expect(find.text('Required'), findsOneWidget);
    expect(find.text('Privacy & Permissions'), findsOneWidget);
    await tester.tap(find.text('Get Started'));
    await tester.pump(const Duration(milliseconds: 300));

    expect(find.text('Traveller Home'), findsOneWidget);
    expect(store.getBool(StoreKeys.onboarded), isTrue);

    final profileJson = store.getJson(StoreKeys.userProfile);
    expect(profileJson, isNotNull);
    final profile = UserProfile.fromJson(profileJson!);
    expect(profile.displayName, 'Maya');
    expect(profile.travelStyles, ['nomad']);
    expect(profile.preferredTags, containsAll(['surf', 'specialty-coffee']));
    expect(profile.budgetTier, BudgetTier.midRange); // skipped U4 -> default
    expect(profile.pace, PacePreference.relaxed); // selected U5

    final areas = store.getJsonList(StoreKeys.preferredAreas);
    expect(areas, ['weligama']);
  });
}
