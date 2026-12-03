// PlaceEventTracker: impression dedupe, batching, retry on failure and the
// queue cap. The sender is faked, so no network or ProviderScope is needed.

import 'package:flutter_test/flutter_test.dart';
import 'package:spotto/core/analytics/place_events.dart';

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  late DateTime now;
  late List<List<Map<String, Object?>>> sent;
  late bool failSends;

  PlaceEventTracker tracker({int flushAt = 50, int maxQueue = 500}) => PlaceEventTracker(
    send: (events) async {
      if (failSends) throw Exception('offline');
      sent.add(events);
    },
    clock: () => now,
    flushAt: flushAt,
    maxQueue: maxQueue,
    autoFlush: false,
  );

  setUp(() {
    now = DateTime.utc(2026, 12, 2, 10);
    sent = [];
    failSends = false;
  });

  test('impressions are deduped per place for 30 minutes', () async {
    final t = tracker();
    t.impressions(['a', 'b', 'a'], PlaceEventSource.map);
    now = now.add(const Duration(minutes: 10));
    t.impressions(['a'], PlaceEventSource.map);
    expect(t.pending, 2);
    now = now.add(const Duration(minutes: 31));
    t.impressions(['a'], PlaceEventSource.map);
    expect(t.pending, 3);
  });

  test('other kinds are never deduped', () {
    final t = tracker();
    t.log('a', PlaceEventKind.profileView, PlaceEventSource.list);
    t.log('a', PlaceEventKind.profileView, PlaceEventSource.list);
    t.log('a', PlaceEventKind.directions, PlaceEventSource.drawer);
    expect(t.pending, 3);
  });

  test('flush sends the server payload shape and empties the queue', () async {
    final t = tracker();
    t.log('plc_1', PlaceEventKind.call, PlaceEventSource.drawer);
    await t.flush();
    expect(t.pending, 0);
    expect(sent.single.single, {
      'placeId': 'plc_1',
      'kind': 'call',
      'source': 'drawer',
      'at': '2026-12-02T10:00:00.000Z',
    });
  });

  test('batches are at most 100 events', () async {
    final t = tracker(flushAt: 1000);
    for (var i = 0; i < 250; i++) {
      t.log('p$i', PlaceEventKind.profileView, PlaceEventSource.map);
    }
    await t.flush();
    expect(sent.map((b) => b.length), [100, 100, 50]);
  });

  test('a failed send keeps the events for the next flush', () async {
    final t = tracker();
    t.log('a', PlaceEventKind.website, PlaceEventSource.drawer);
    failSends = true;
    await t.flush();
    expect(t.pending, 1);
    failSends = false;
    await t.flush();
    expect(t.pending, 0);
    expect(sent.single.single['kind'], 'website');
  });

  test('the queue drops the oldest events beyond its cap', () {
    final t = tracker(flushAt: 1000, maxQueue: 3);
    for (final id in ['a', 'b', 'c', 'd']) {
      t.log(id, PlaceEventKind.profileView, PlaceEventSource.map);
    }
    expect(t.pending, 3);
  });

  test('reaching flushAt sends immediately', () async {
    final t = tracker(flushAt: 2);
    t.log('a', PlaceEventKind.profileView, PlaceEventSource.map);
    expect(sent, isEmpty);
    t.log('b', PlaceEventKind.profileView, PlaceEventSource.map);
    await Future<void>.delayed(Duration.zero);
    expect(sent.single.length, 2);
  });
}
