// Core Engine 8/9: event logging (spec section 10).
//
// What only the app sees is logged here and sent in batches to
// POST /me/engine-events: match impressions with their match %, occasion
// chip changes (from and to), Just-now overrides set and removed, the
// "Something else" text with what it was parsed into, and prompts shown /
// accepted / dismissed. The server logs the rest where it happens (saves,
// reservations, QR redeems, post-visit answers, drawer opens, directions).
//
// Respects the "Usage analytics" privacy switch: with it off nothing is
// sent (and the server keeps nothing either). Best effort like the vendor
// analytics events: a failed send keeps the events for the next flush, the
// queue is capped, and nothing here ever throws into the UI.

import 'dart:async';

import 'package:flutter/widgets.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:shared_preferences/shared_preferences.dart';

import '../core/location/dwell.dart';
import '../data/repositories/repositories.dart';

/// Event kinds the app reports (domain.EngineClientKinds on the server).
enum EngineEventKind {
  impression('impression'),
  chipChange('chip_change'),
  overrideSet('override_set'),
  overrideRemoved('override_removed'),
  somethingElseQuery('something_else_query'),
  promptShown('prompt_shown'),
  promptAccepted('prompt_accepted'),
  promptDismissed('prompt_dismissed'),

  /// "Learn my taste": minutes spent at a saved place (core/location/dwell.dart).
  dwell('dwell'),

  /// "Learn my taste": walked past a saved place without stopping
  /// (core/location/dwell.dart), for the business's grouped passer-by count.
  pass('pass');

  const EngineEventKind(this.wire);
  final String wire;
}

/// Prompt names for the prompt_* events.
abstract final class EnginePrompts {
  static const postVisitFeedback = 'post_visit_feedback';
  static const dealUsed = 'deal_used';
  static const overrideSuggestion = 'override_suggestion';

  /// Ask-again P2, "Want more nights like this?".
  static const moreLikeThis = 'more_like_this';
}

const kEngineEventsPath = '/me/engine-events';

typedef EngineEventSender = Future<void> Function(List<Map<String, Object?>> events);

/// Events gathered elsewhere (the background isolate's dwell queue) and
/// added to the queue before each flush.
typedef EngineEventCollector = Future<List<Map<String, Object?>>> Function();

class EngineEventTracker {
  EngineEventTracker({
    required EngineEventSender send,
    EngineEventCollector? collect,
    DateTime Function()? clock,
    this.flushEvery = const Duration(seconds: 30),
    this.flushAt = 50,
    this.maxQueue = 500,
    this.maxBatch = 100,
    this.impressionDedupe = const Duration(minutes: 30),
    bool autoFlush = true,
  }) : _send = send,
       _collect = collect,
       _clock = clock ?? DateTime.now {
    if (autoFlush) {
      _timer = Timer.periodic(flushEvery, (_) => flush());
      try {
        _lifecycle = AppLifecycleListener(onPause: flush, onDetach: flush, onHide: flush);
      } catch (_) {
        // No widgets binding (plain unit tests): the timer still flushes.
      }
    }
  }

  final EngineEventSender _send;
  final EngineEventCollector? _collect;
  final DateTime Function() _clock;
  final Duration flushEvery;

  /// Queue length that triggers an immediate send.
  final int flushAt;

  /// Oldest events are dropped beyond this.
  final int maxQueue;

  /// Events per request (the server's ENGINE_EVENTS_MAX_BATCH default).
  final int maxBatch;

  /// A card that stays in view while the list rebuilds is one impression.
  final Duration impressionDedupe;

  final List<Map<String, Object?>> _queue = [];
  final Map<String, DateTime> _lastImpression = {};
  Timer? _timer;
  AppLifecycleListener? _lifecycle;
  bool _sending = false;

  int get pending => _queue.length;

  /// The queued events (for tests).
  List<Map<String, Object?>> get queued => List.unmodifiable(_queue);

  void log(EngineEventKind kind, {String? placeId, int? matchPercent, Map<String, Object?> data = const {}}) {
    final now = _clock();
    if (kind == EngineEventKind.impression) {
      if (placeId == null || placeId.isEmpty) return;
      final last = _lastImpression[placeId];
      if (last != null && now.difference(last) < impressionDedupe) return;
      _lastImpression[placeId] = now;
    }
    _queue.add({
      'kind': kind.wire,
      if (placeId != null && placeId.isNotEmpty) 'placeId': placeId,
      'matchPercent': ?matchPercent,
      if (data.isNotEmpty) 'data': data,
      'at': now.toUtc().toIso8601String(),
    });
    if (_queue.length > maxQueue) _queue.removeRange(0, _queue.length - maxQueue);
    if (_queue.length >= flushAt) flush();
  }

  /// Sends everything queued, in batches. On failure the unsent events go
  /// back to the front of the queue for the next try.
  Future<void> flush() async {
    if (_sending) return;
    _sending = true;
    try {
      final collect = _collect;
      if (collect != null) {
        try {
          _queue.addAll(await collect());
          if (_queue.length > maxQueue) _queue.removeRange(0, _queue.length - maxQueue);
        } catch (_) {}
      }
      while (_queue.isNotEmpty) {
        final n = _queue.length < maxBatch ? _queue.length : maxBatch;
        final batch = _queue.sublist(0, n);
        _queue.removeRange(0, n);
        try {
          await _send(batch);
        } catch (_) {
          _queue.insertAll(0, batch);
          if (_queue.length > maxQueue) _queue.removeRange(maxQueue, _queue.length);
          return;
        }
      }
    } finally {
      _sending = false;
    }
  }

  void dispose() {
    _timer?.cancel();
    _lifecycle?.dispose();
    unawaited(flush());
  }
}

final engineEventsProvider = Provider<EngineEventTracker>((ref) {
  final tracker = EngineEventTracker(
    collect: () async {
      final prefs = await SharedPreferences.getInstance();
      return [
        for (final d in await drainDwellQueue(prefs))
          if (d.isPass)
            {'kind': EngineEventKind.pass.wire, 'placeId': d.placeId, 'at': d.endedAt.toUtc().toIso8601String()}
          else
            {'kind': EngineEventKind.dwell.wire, 'placeId': d.placeId, 'data': {'minutes': d.minutes}, 'at': d.endedAt.toUtc().toIso8601String()},
      ];
    },
    send: (events) async {
      // Signed out, or "Usage analytics" off: nothing is kept.
      if (ref.read(localStoreProvider).getToken() == null) return;
      if (ref.read(meProvider)?['usageAnalytics'] == false) return;
      await ref.read(apiProvider).dio.post(kEngineEventsPath, data: {'events': events});
    },
  );
  ref.onDispose(tracker.dispose);
  return tracker;
});

/// Logs one event from a notifier or widget. Never throws: logging must
/// not break what the user is doing.
void logEngineEvent(
  Ref ref,
  EngineEventKind kind, {
  String? placeId,
  int? matchPercent,
  Map<String, Object?> data = const {},
}) {
  try {
    ref.read(engineEventsProvider).log(kind, placeId: placeId, matchPercent: matchPercent, data: data);
  } catch (_) {}
}

/// [logEngineEvent] for widgets (WidgetRef).
void logEngineEventW(
  WidgetRef ref,
  EngineEventKind kind, {
  String? placeId,
  int? matchPercent,
  Map<String, Object?> data = const {},
}) {
  try {
    ref.read(engineEventsProvider).log(kind, placeId: placeId, matchPercent: matchPercent, data: data);
  } catch (_) {}
}
