// Core engine event logging (core_engine/engine_events.dart): the queue,
// and the events the occasion chips and Just-now overrides log.

import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'package:spotto/core/storage/local_store.dart';
import 'package:spotto/core_engine/engine_events.dart';
import 'package:spotto/core_engine/moment_override.dart';
import 'package:spotto/core_engine/override_memory.dart';
import 'package:spotto/core_engine/todays_plan.dart';
import 'package:spotto/data/repositories/repositories.dart';

void main() {
  group('EngineEventTracker', () {
    test('impressions are deduped per place; other kinds are not', () {
      var now = DateTime.utc(2026, 12, 26, 10);
      final t = EngineEventTracker(send: (_) async {}, clock: () => now, autoFlush: false);
      t.log(EngineEventKind.impression, placeId: 'a', matchPercent: 87);
      t.log(EngineEventKind.impression, placeId: 'a', matchPercent: 88);
      t.log(EngineEventKind.impression, placeId: 'b', matchPercent: 60);
      t.log(EngineEventKind.impression); // no place: dropped
      t.log(EngineEventKind.promptShown, data: {'prompt': 'x'});
      t.log(EngineEventKind.promptShown, data: {'prompt': 'x'});
      expect(t.pending, 4);
      expect(t.queued.first, {'kind': 'impression', 'placeId': 'a', 'matchPercent': 87, 'at': '2026-12-26T10:00:00.000Z'});

      now = now.add(const Duration(minutes: 31));
      t.log(EngineEventKind.impression, placeId: 'a', matchPercent: 90);
      expect(t.pending, 5);
    });

    test('sends in batches and keeps what failed for the next flush', () async {
      final sent = <List<Map<String, Object?>>>[];
      var fail = true;
      final t = EngineEventTracker(
        send: (b) async {
          if (fail) throw Exception('offline');
          sent.add(b);
        },
        autoFlush: false,
        flushAt: 1000,
        maxBatch: 2,
      );
      for (var i = 0; i < 5; i++) {
        t.log(EngineEventKind.chipChange, data: {'to': '$i'});
      }
      await t.flush();
      expect(t.pending, 5);
      fail = false;
      await t.flush();
      expect(t.pending, 0);
      expect(sent.map((b) => b.length), [2, 2, 1]);
    });

    test('the queue is capped', () {
      final t = EngineEventTracker(send: (_) async {}, autoFlush: false, maxQueue: 3, flushAt: 1000);
      for (var i = 0; i < 5; i++) {
        t.log(EngineEventKind.chipChange, data: {'to': '$i'});
      }
      expect(t.pending, 3);
      expect((t.queued.first['data'] as Map)['to'], '2');
    });
  });

  group('logged by the engine', () {
    late EngineEventTracker tracker;

    Future<ProviderContainer> container() async {
      SharedPreferences.setMockInitialValues({});
      final store = await LocalStore.init();
      tracker = EngineEventTracker(send: (_) async {}, autoFlush: false, flushAt: 1000);
      final c = ProviderContainer(overrides: [
        localStoreProvider.overrideWithValue(store),
        planClockProvider.overrideWithValue(() => DateTime(2026, 12, 11, 18)),
        overrideClockProvider.overrideWithValue(() => DateTime(2026, 12, 11, 18)),
        engineEventsProvider.overrideWithValue(tracker),
      ]);
      addTearDown(c.dispose);
      return c;
    }

    List<Map<String, Object?>> ofKind(String kind) => [for (final e in tracker.queued) if (e['kind'] == kind) e];

    test('occasion chip changes, from and to, with the engine occasion', () async {
      final c = await container();
      final plan = c.read(todaysPlanProvider.notifier);
      plan.choose(occasionById('drinks_friends')!);
      plan.choose(occasionById('drinks_friends')!); // same chip: no change
      plan.choose(occasionById('dinner_date')!);
      final chips = ofKind('chip_change');
      expect(chips.map((e) => e['data']), [
        {'from': null, 'to': 'drinks_friends', 'occasion': 'occ_drinks'},
        {'from': 'drinks_friends', 'to': 'dinner_date', 'occasion': 'occ_date_night'},
      ]);
      // Picking an occasion is a chip change, not a Just-now override.
      expect(ofKind('override_set'), isEmpty);
    });

    test('"Something else" text with what it was parsed into, and the overrides it set and removed', () async {
      final c = await container();
      final o = c.read(momentOverrideProvider.notifier);
      o.applyCustomText('quiet vegan café, 10 of us');

      final q = ofKind('something_else_query').single['data'] as Map;
      expect(q['text'], 'quiet vegan café, 10 of us');
      expect(q['source'], 'text');
      final parsed = q['parsed'] as Map;
      expect(parsed['fields'], containsAll([
        {'key': 'dietary', 'value': 'diet_vegan'},
        {'key': 'energy', 'value': 'quiet'},
      ]));
      final set = ofKind('override_set').single['data'] as Map;
      expect((set['fields'] as List).length, (parsed['fields'] as List).length);

      o.removeField('energy');
      final removed = ofKind('override_removed').single['data'] as Map;
      expect(removed, {'fields': [{'key': 'energy', 'value': 'quiet'}], 'reason': 'removed'});

      o.clear();
      expect(ofKind('override_removed').last['data'], containsPair('reason', 'cleared'));

      // Restoring after a restart isn't a new query.
      o.applyCustomText('cheap eats', restore: true);
      expect(ofKind('something_else_query'), hasLength(1));
    });
  });
}
