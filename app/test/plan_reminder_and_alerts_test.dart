import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'package:spotto/core/location/nearby_alerts.dart';
import 'package:spotto/core/plan/plan_reminder.dart';
import 'package:spotto/core/storage/local_store.dart';
import 'package:spotto/core_engine/todays_plan.dart';
import 'package:spotto/data/models/inspiration.dart';
import 'package:spotto/data/models/models.dart';
import 'package:spotto/data/repositories/inspiration_repository.dart';
import 'package:spotto/data/repositories/nearby_alerts_repository.dart';
import 'package:spotto/data/repositories/repositories.dart';

// The real ones refresh from the API in the background; nothing to load here.
class _NoLinks extends BoardLinksNotifier {
  @override
  List<BoardLink> build() => const [];
}

class _NoSaved extends SavedPlacesNotifier {
  @override
  List<SavedPlace> build() => const [];
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  group('planReminderTimes', () {
    test('an unanswered morning reminds at 4:30 pm today and the next two days', () {
      final times = planReminderTimes(DateTime(2026, 12, 11, 9), answeredToday: false);
      expect(times, [
        DateTime(2026, 12, 11, 16, 30),
        DateTime(2026, 12, 12, 16, 30),
        DateTime(2026, 12, 13, 16, 30),
      ]);
    });

    test('once answered (or after 4:30 pm) today is skipped', () {
      expect(planReminderTimes(DateTime(2026, 12, 11, 9), answeredToday: true).first, DateTime(2026, 12, 12, 16, 30));
      final evening = planReminderTimes(DateTime(2026, 12, 11, 17), answeredToday: false);
      expect(evening, [DateTime(2026, 12, 12, 16, 30), DateTime(2026, 12, 13, 16, 30)]);
    });

    test('crosses month ends', () {
      expect(planReminderTimes(DateTime(2026, 12, 31, 18), answeredToday: false).first, DateTime(2027, 1, 1, 16, 30));
    });
  });

  test('a plan match alert says how well it fits', () {
    final (title, body) = nearbyAlertText(const NearbySpot(
        id: 'plan_p1', name: 'Garden café', kind: 'plan', lat: 6, lng: 80, source: '94% match for Coffee & work'));
    expect(title, contains('Garden café'));
    expect(body, '94% match for Coffee & work');
  });

  test("today's plan adds its top matches to the watched spots, and removes them without a plan", () async {
    TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger.setMockMethodCallHandler(
      const MethodChannel('plugins.it_nomads.com/flutter_secure_storage'),
      (call) async => null,
    );
    SharedPreferences.setMockInitialValues({});
    final store = await LocalStore.init();
    final matches = [
      for (var i = 0; i < 14; i++)
        VibeMatch(
          place: Place.fromJson({'id': 'p$i', 'name': 'Spot $i', 'lat': 6.0 + i / 1000, 'lng': 80.25}),
          percent: 95 - i,
          distanceKm: i / 10,
        ),
    ];
    final c = ProviderContainer(overrides: [
      localStoreProvider.overrideWithValue(store),
      boardLinksProvider.overrideWith(_NoLinks.new),
      savedPlacesProvider.overrideWith(_NoSaved.new),
      planClockProvider.overrideWithValue(() => DateTime(2026, 12, 11, 18)),
      vibeMatchesProvider.overrideWithValue(VibeMatches(center: (lat: 6.0, lng: 80.25), radiusKm: 5, matches: matches)),
    ]);
    addTearDown(c.dispose);

    expect(c.read(nearbyAlertsProvider.notifier).currentSpots().where((s) => s.kind == 'plan'), isEmpty);

    c.read(todaysPlanProvider.notifier).choose(occasionById('coffee_work')!);
    final planSpots = c.read(nearbyAlertsProvider.notifier).currentSpots().where((s) => s.kind == 'plan').toList();
    expect(planSpots.length, kPlanAlertSpots);
    expect(planSpots.first.id, 'plan_p0');
    expect(planSpots.first.placeId, 'p0');
    expect(planSpots.first.source, '95% match for Coffee & work');

    // A typed plan is never put in the alert, which can show on a locked
    // screen.
    c.read(todaysPlanProvider.notifier).chooseCustom('dinner date with Anu');
    final custom = c.read(nearbyAlertsProvider.notifier).currentSpots().where((s) => s.kind == 'plan').toList();
    expect(custom, isNotEmpty);
    expect(custom.every((s) => s.source.endsWith('match for your plan')), isTrue);
    expect(custom.any((s) => s.source.contains('Anu')), isFalse);
  });
}
