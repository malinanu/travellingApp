// "Learn my taste" dwell time (core/location/dwell.dart): stays are timed
// from the nearby regions' enter and exit, only with the switch on, and
// only the place and the minutes are sent. Shorter visits are sent once as
// a pass, with only the place.

import 'package:flutter_test/flutter_test.dart';
import 'package:native_geofence/native_geofence.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'package:spotto/core/location/dwell.dart';
import 'package:spotto/core/location/nearby_alerts.dart';
import 'package:spotto/core_engine/engine_events.dart';

NearbySpot spot(String id, {String? placeId, String kind = 'eat'}) =>
    NearbySpot(id: id, name: id, kind: kind, lat: 6.9, lng: 79.8, placeId: placeId, source: 'test');

void main() {
  final t0 = DateTime.utc(2026, 12, 29, 10);

  group('DwellLog', () {
    test('times a stay from enter to exit', () {
      final log = DwellLog();
      log.enter('r1', 'p1', t0);
      log.exit('r1', t0.add(const Duration(minutes: 42)));
      expect(log.open, isEmpty);
      expect(log.queue.single.toJson(), {'placeId': 'p1', 'minutes': 42, 'at': '2026-12-29T10:42:00.000Z'});
    });

    test('walking past is queued once as a pass', () {
      final log = DwellLog();
      log.enter('r1', 'p1', t0);
      log.exit('r1', t0.add(const Duration(minutes: kDwellMinMinutes - 1)));
      expect(log.queue.single.isPass, isTrue);
      // Walking back past the same place doesn't queue a second pass.
      log.enter('r1', 'p1', t0.add(const Duration(minutes: 10)));
      log.exit('r1', t0.add(const Duration(minutes: 11)));
      expect(log.queue.length, 1);
      // A real stay afterwards is still queued.
      log.enter('r1', 'p1', t0.add(const Duration(minutes: 20)));
      log.exit('r1', t0.add(const Duration(minutes: 50)));
      expect(log.queue.map((s) => s.isPass), [true, false]);
    });

    test('a second enter keeps the first time, an exit with no enter does nothing', () {
      final log = DwellLog();
      log.enter('r1', 'p1', t0);
      log.enter('r1', 'p1', t0.add(const Duration(minutes: 30)));
      log.exit('r2', t0.add(const Duration(minutes: 40)));
      log.exit('r1', t0.add(const Duration(minutes: 60)));
      expect(log.queue.single.minutes, 60);
    });

    test('a stay left open too long is forgotten', () {
      final log = DwellLog();
      log.enter('r1', 'p1', t0);
      log.exit('r1', t0.add(kDwellMaxOpen + const Duration(minutes: 1)));
      expect(log.queue, isEmpty);
      expect(log.open, isEmpty);
    });

    test('the queue is capped', () {
      final log = DwellLog();
      for (var i = 0; i < kDwellMaxQueue + 5; i++) {
        final at = t0.add(Duration(hours: i));
        log.enter('r', 'p$i', at);
        log.exit('r', at.add(const Duration(minutes: 30)));
      }
      expect(log.queue.length, kDwellMaxQueue);
      expect(log.queue.first.placeId, 'p5');
    });
  });

  group('recordDwell', () {
    final spots = {'s1': spot('s1', placeId: 'p1'), 'g1': spot('g1', placeId: 'p2', kind: kGuideSpotKind), 's2': spot('s2')};

    test('does nothing with "Learn my taste" off', () async {
      SharedPreferences.setMockInitialValues({});
      final prefs = await SharedPreferences.getInstance();
      await recordDwell(prefs, GeofenceEvent.enter, ['s1'], spots, t0);
      await recordDwell(prefs, GeofenceEvent.exit, ['s1'], spots, t0.add(const Duration(minutes: 30)));
      expect(DwellLog.read(prefs).queue, isEmpty);
      expect(prefs.getString(kDwellOpenKey), isNull);
    });

    test('with it on, times saved places but not audio guides or places with no id', () async {
      SharedPreferences.setMockInitialValues({kTasteLearningKey: true});
      final prefs = await SharedPreferences.getInstance();
      await recordDwell(prefs, GeofenceEvent.enter, ['s1', 'g1', 's2'], spots, t0);
      await recordDwell(prefs, GeofenceEvent.exit, ['s1', 'g1', 's2'], spots, t0.add(const Duration(minutes: 25)));
      final q = DwellLog.read(prefs).queue;
      expect(q.map((s) => s.placeId), ['p1']);
      expect(q.single.minutes, 25);
    });

    test('regions only ask for exits with the switch on, and never for guides', () {
      expect(nearbyGeofence(spot('s1', placeId: 'p1')).triggers, {GeofenceEvent.enter});
      expect(nearbyGeofence(spot('s1', placeId: 'p1'), learnTaste: true).triggers, {GeofenceEvent.enter, GeofenceEvent.exit});
      expect(nearbyGeofence(spot('g1', kind: kGuideSpotKind), learnTaste: true).triggers, {GeofenceEvent.enter});
    });
  });

  group('drainDwellQueue', () {
    test('sends nothing and clears the phone with the switch off', () async {
      SharedPreferences.setMockInitialValues({kDwellQueueKey: '[{"placeId":"p1","minutes":30,"at":"2026-12-29T10:30:00.000Z"}]'});
      final prefs = await SharedPreferences.getInstance();
      expect(await drainDwellQueue(prefs), isEmpty);
      expect(prefs.getString(kDwellQueueKey), isNull);
    });

    test('hands the stays over once with it on', () async {
      SharedPreferences.setMockInitialValues({
        kTasteLearningKey: true,
        kDwellQueueKey: '[{"placeId":"p1","minutes":30,"at":"2026-12-29T10:30:00.000Z"}, {"bad":1}]',
      });
      final prefs = await SharedPreferences.getInstance();
      final got = await drainDwellQueue(prefs);
      expect(got.single.placeId, 'p1');
      expect(await drainDwellQueue(prefs), isEmpty);
    });
  });

  test('the tracker adds collected stays to what it sends', () async {
    final sent = <Map<String, Object?>>[];
    final t = EngineEventTracker(
      send: (b) async => sent.addAll(b),
      collect: () async => [
        {'kind': EngineEventKind.dwell.wire, 'placeId': 'p1', 'data': {'minutes': 30}, 'at': '2026-12-29T10:30:00.000Z'},
      ],
      autoFlush: false,
    );
    await t.flush();
    expect(sent.single['kind'], 'dwell');
    expect(sent.single['data'], {'minutes': 30});
  });

  test('a pass is sent with only the place', () async {
    SharedPreferences.setMockInitialValues({
      kTasteLearningKey: true,
      kDwellQueueKey: '[{"placeId":"p1","minutes":2,"at":"2026-12-29T10:30:00.000Z"},{"placeId":"p2","minutes":30,"at":"2026-12-29T11:00:00.000Z"}]',
    });
    final prefs = await SharedPreferences.getInstance();
    final got = await drainDwellQueue(prefs);
    expect(got.map((d) => d.isPass), [true, false]);
    expect(EngineEventKind.pass.wire, 'pass');
  });
}
