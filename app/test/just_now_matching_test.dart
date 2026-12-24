import 'dart:convert';

import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'package:spotto/core/storage/local_store.dart';
import 'package:spotto/core_engine/moment_override.dart';
import 'package:spotto/core_engine/override_memory.dart';
import 'package:spotto/core_engine/todays_plan.dart';
import 'package:spotto/data/models/core_engine_models.dart';
import 'package:spotto/data/repositories/repositories.dart';

// "Just this once" changes (budget, company, dietary, energy) reach the match
// request while their 3 hours last, and stop when they run out.

final t0 = DateTime(2026, 12, 11, 19);

MomentOverrideState overrideWith(List<FieldOverride> fields, {DateTime? at}) {
  final set = at ?? t0;
  return MomentOverrideState(
    activeMoment: buildCustomMomentFromQuery('fancy dinner'),
    customQuery: 'fancy dinner',
    source: MomentOverrideSource.text,
    createdAt: set,
    expiresAt: set.add(kJustNowDuration),
    fields: fields,
  );
}

const allFour = [
  FieldOverride(OverrideKey.budgetTier, '3'),
  FieldOverride(OverrideKey.company, 'comp_couple'),
  FieldOverride(OverrideKey.dietary, 'diet_vegan'),
  FieldOverride(OverrideKey.energy, 'quiet'),
];

void main() {
  group('justNowFieldsOf', () {
    test('reads each field while the override lasts', () {
      final f = justNowFieldsOf(overrideWith(allFour), t0.add(const Duration(hours: 2)));
      expect(f, (budgetTier: 3, company: 'comp_couple', dietary: 'diet_vegan', energy: 'quiet'));
    });

    test('is empty once the 3 hours are up, with no override, or with no fields', () {
      expect(justNowFieldsOf(overrideWith(allFour), t0.add(kJustNowDuration)), kNoJustNowFields);
      expect(justNowFieldsOf(MomentOverrideState.empty, t0), kNoJustNowFields);
      expect(justNowFieldsOf(overrideWith(const []), t0), kNoJustNowFields);
    });

    test('drops values the server would refuse', () {
      final f = justNowFieldsOf(
          overrideWith(const [FieldOverride(OverrideKey.budgetTier, '9'), FieldOverride(OverrideKey.energy, 'loud')]),
          t0);
      expect(f, kNoJustNowFields);
    });
  });

  test('the match body carries only the fields that are set', () {
    expect(serverMatchBody((occasion: 'occ_date_night', lat: 6.9, lng: 79.86, justNow: kNoJustNowFields)),
        {'lat': 6.9, 'lng': 79.86, 'occasion': 'occ_date_night'});
    expect(
      serverMatchBody((
        occasion: 'occ_date_night',
        lat: 6.9,
        lng: 79.86,
        justNow: (budgetTier: 3, company: 'comp_couple', dietary: 'diet_vegan', energy: 'quiet'),
      )),
      {
        'lat': 6.9,
        'lng': 79.86,
        'occasion': 'occ_date_night',
        'budgetTier': 3,
        'company': 'comp_couple',
        'dietary': ['diet_vegan'],
        'energy': 'quiet',
      },
    );
  });

  test('the on-device ranking takes a Just-now budget', () {
    final p = UserProfile(id: 'u', displayName: 'U');
    JustNowFields tier(int? t) => (budgetTier: t, company: null, dietary: null, energy: null);
    expect(withJustNowBudget(p, kNoJustNowFields).budgetTier, BudgetTier.midRange);
    expect(withJustNowBudget(p, tier(1)).budgetTier, BudgetTier.budget);
    expect(withJustNowBudget(p, tier(3)).budgetTier, BudgetTier.midRange);
    expect(withJustNowBudget(p, tier(4)).budgetTier, BudgetTier.luxury);
  });

  test('the server query carries the active override, and drops it when it runs out', () async {
    var now = t0;
    SharedPreferences.setMockInitialValues({
      kTodaysPlanKey: '{"day":"2026-12-11","occasionId":"dinner_date","refines":[]}',
      kMomentOverrideKey: jsonEncode(overrideWith(allFour).toJson()),
    });
    final store = await LocalStore.init();
    final c = ProviderContainer(overrides: [
      localStoreProvider.overrideWithValue(store),
      planClockProvider.overrideWithValue(() => now),
      overrideClockProvider.overrideWithValue(() => now),
      devicePositionProvider
          .overrideWith((ref) async => ((lat: 6.9, lng: 79.86), DeviceLocationResult.granted)),
    ]);
    addTearDown(c.dispose);
    await c.read(devicePositionProvider.future);

    expect(c.read(serverMatchQueryProvider), (
      occasion: 'occ_date_night',
      lat: 6.9,
      lng: 79.86,
      justNow: (budgetTier: 3, company: 'comp_couple', dietary: 'diet_vegan', energy: 'quiet'),
    ));

    now = t0.add(kJustNowDuration);
    c.read(momentOverrideProvider.notifier).expireIfDue();
    expect(c.read(serverMatchQueryProvider)?.justNow, kNoJustNowFields);
  });
}
