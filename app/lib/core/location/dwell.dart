// Dwell time for "Learn my taste" (server taste.go).
//
// The nearby-alert regions (nearby_alerts.dart) already tell the phone
// when the traveller walks up to a saved place. With "Learn my taste" on,
// the same regions also note when they walk away, and the phone works out
// how long they stayed. Only that length leaves the phone, as a "dwell"
// engine event: the place and the minutes, never a time of arrival, a
// position or a trail. A visit shorter than [kDwellMinMinutes] is sent as
// a "pass" (only the place), so the business can see a grouped count of
// travellers passing by (server passers_by.go).
//
// Like nearby_alerts.dart this runs in the background isolate, so it only
// uses SharedPreferences. The foreground app sends what was queued
// (drainDwellQueue, from the engine event tracker).

import 'dart:convert';

import 'package:shared_preferences/shared_preferences.dart';

/// The traveller's "Learn my taste" switch, mirrored from the server for
/// the background isolate.
const kTasteLearningKey = 'spotto_taste_learning';

/// Open stays (region id -> place and entry time) and finished stays
/// waiting to be sent.
const kDwellOpenKey = 'spotto_dwell_open';
const kDwellQueueKey = 'spotto_dwell_queue';

/// A stay shorter than this is a pass (walking past); a region
/// left open longer than [kDwellMaxOpen] (a missed exit, the phone off) is
/// forgotten. The server applies its own admin-set limits on top.
const kDwellMinMinutes = 5;
const kDwellMaxOpen = Duration(hours: 24);

/// At most this many finished stays wait on the phone.
const kDwellMaxQueue = 100;

/// One finished stay.
class DwellStay {
  const DwellStay({required this.placeId, required this.minutes, required this.endedAt});

  final String placeId;
  final int minutes;
  final DateTime endedAt;

  /// Shorter than a visit: the traveller only walked past.
  bool get isPass => minutes < kDwellMinMinutes;

  Map<String, Object?> toJson() => {'placeId': placeId, 'minutes': minutes, 'at': endedAt.toUtc().toIso8601String()};

  static DwellStay? fromJson(Map<String, dynamic> j) {
    final at = DateTime.tryParse(j['at'] as String? ?? '');
    final p = j['placeId'] as String? ?? '';
    final m = j['minutes'];
    if (at == null || p.isEmpty || m is! int) return null;
    return DwellStay(placeId: p, minutes: m, endedAt: at);
  }
}

/// The open stays and the queue, as kept in SharedPreferences.
class DwellLog {
  DwellLog({Map<String, ({String placeId, DateTime enteredAt})>? open, List<DwellStay>? queue})
    : open = open ?? {},
      queue = queue ?? [];

  final Map<String, ({String placeId, DateTime enteredAt})> open;
  final List<DwellStay> queue;

  /// The traveller walked into region [regionId] around [placeId].
  void enter(String regionId, String placeId, DateTime now) {
    _forgetStale(now);
    open.putIfAbsent(regionId, () => (placeId: placeId, enteredAt: now));
  }

  /// The traveller left region [regionId]: the stay is queued, as a pass
  /// when it was shorter than [kDwellMinMinutes]. Only one pass per place
  /// waits in the queue, so walking up and down a street sends one.
  void exit(String regionId, DateTime now) {
    _forgetStale(now);
    final o = open.remove(regionId);
    if (o == null) return;
    final minutes = now.difference(o.enteredAt).inMinutes.clamp(0, 1 << 20);
    if (minutes < kDwellMinMinutes && queue.any((s) => s.isPass && s.placeId == o.placeId)) return;
    queue.add(DwellStay(placeId: o.placeId, minutes: minutes, endedAt: now));
    if (queue.length > kDwellMaxQueue) queue.removeRange(0, queue.length - kDwellMaxQueue);
  }

  void _forgetStale(DateTime now) => open.removeWhere((_, o) => now.difference(o.enteredAt) > kDwellMaxOpen);

  Map<String, Object?> openJson() => {
    for (final e in open.entries)
      e.key: {'placeId': e.value.placeId, 'enteredAt': e.value.enteredAt.toUtc().toIso8601String()},
  };

  List<Object?> queueJson() => [for (final s in queue) s.toJson()];

  static DwellLog read(SharedPreferences prefs) {
    final open = <String, ({String placeId, DateTime enteredAt})>{};
    final queue = <DwellStay>[];
    try {
      final o = jsonDecode(prefs.getString(kDwellOpenKey) ?? '{}') as Map;
      for (final e in o.entries) {
        final v = (e.value as Map).cast<String, dynamic>();
        final at = DateTime.tryParse(v['enteredAt'] as String? ?? '');
        final p = v['placeId'] as String? ?? '';
        if (at != null && p.isNotEmpty) open[e.key as String] = (placeId: p, enteredAt: at);
      }
    } catch (_) {}
    try {
      for (final s in jsonDecode(prefs.getString(kDwellQueueKey) ?? '[]') as List) {
        final d = DwellStay.fromJson((s as Map).cast<String, dynamic>());
        if (d != null) queue.add(d);
      }
    } catch (_) {}
    return DwellLog(open: open, queue: queue);
  }

  Future<void> write(SharedPreferences prefs) async {
    await prefs.setString(kDwellOpenKey, jsonEncode(openJson()));
    await prefs.setString(kDwellQueueKey, jsonEncode(queueJson()));
  }
}

/// Forgets every open and queued stay (learning turned off or reset).
Future<void> clearDwell(SharedPreferences prefs) async {
  await prefs.remove(kDwellOpenKey);
  await prefs.remove(kDwellQueueKey);
}

/// Takes the finished stays off the phone's queue for sending. With
/// "Learn my taste" off it sends nothing and clears the queue.
Future<List<DwellStay>> drainDwellQueue(SharedPreferences prefs) async {
  await prefs.reload();
  if (!(prefs.getBool(kTasteLearningKey) ?? false)) {
    await clearDwell(prefs);
    return const [];
  }
  final log = DwellLog.read(prefs);
  if (log.queue.isEmpty) return const [];
  final out = List<DwellStay>.of(log.queue);
  await prefs.setString(kDwellQueueKey, '[]');
  return out;
}
