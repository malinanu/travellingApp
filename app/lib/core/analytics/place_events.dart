// Place interaction events for vendor analytics: pin/card impressions,
// drawer opens, directions and contact taps. They're queued in memory and
// sent in batches to POST /analytics/events, which turns them into the
// numbers vendors see on their dashboard and weekly report.
//
// Best effort by design: a failed send keeps the events for the next
// flush, the queue is capped, and nothing here ever throws into the UI.
// The server decides whether to keep the user id (the "Usage analytics"
// privacy switch); counts are anonymous to vendors either way.

import 'dart:async';

import 'package:flutter/widgets.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../data/repositories/repositories.dart';

/// Kinds accepted by the server (domain.PlaceEventKinds).
enum PlaceEventKind {
  impression('impression'),
  profileView('profile_view'),
  directions('directions'),
  call('call'),
  website('website'),
  social('social');

  const PlaceEventKind(this.wire);
  final String wire;
}

/// Where in the app the place was seen (place_events.source).
enum PlaceEventSource {
  map('map'),
  list('list'),
  search('search'),
  guide('guide'),
  trip('trip'),
  link('link'),
  drawer('drawer');

  const PlaceEventSource(this.wire);
  final String wire;
}

typedef PlaceEventSender = Future<void> Function(List<Map<String, Object?>> events);

class PlaceEventTracker {
  PlaceEventTracker({
    required PlaceEventSender send,
    DateTime Function()? clock,
    this.flushEvery = const Duration(seconds: 30),
    this.flushAt = 50,
    this.maxQueue = 500,
    this.impressionDedupe = const Duration(minutes: 30),
    bool autoFlush = true,
  }) : _send = send,
       _clock = clock ?? DateTime.now {
    if (autoFlush) {
      _timer = Timer.periodic(flushEvery, (_) => flush());
      _lifecycle = AppLifecycleListener(onPause: flush, onDetach: flush, onHide: flush);
    }
  }

  final PlaceEventSender _send;
  final DateTime Function() _clock;
  final Duration flushEvery;

  /// Queue length that triggers an immediate send.
  final int flushAt;

  /// Oldest events are dropped beyond this, so a long offline stretch can't
  /// grow memory without bound.
  final int maxQueue;

  /// A pin that stays on screen while the user pans around is one
  /// impression, not one per camera move.
  final Duration impressionDedupe;

  /// The server accepts at most 100 events per request.
  static const _maxBatch = 100;

  final List<Map<String, Object?>> _queue = [];
  final Map<String, DateTime> _lastImpression = {};
  Timer? _timer;
  AppLifecycleListener? _lifecycle;
  bool _sending = false;

  int get pending => _queue.length;

  void log(String placeId, PlaceEventKind kind, PlaceEventSource source) {
    if (placeId.isEmpty) return;
    final now = _clock();
    if (kind == PlaceEventKind.impression) {
      final last = _lastImpression[placeId];
      if (last != null && now.difference(last) < impressionDedupe) return;
      _lastImpression[placeId] = now;
    }
    _queue.add({'placeId': placeId, 'kind': kind.wire, 'source': source.wire, 'at': now.toUtc().toIso8601String()});
    if (_queue.length > maxQueue) _queue.removeRange(0, _queue.length - maxQueue);
    if (_queue.length >= flushAt) flush();
  }

  /// Logs one impression per place in [placeIds] (deduped).
  void impressions(Iterable<String> placeIds, PlaceEventSource source) {
    for (final id in placeIds) {
      log(id, PlaceEventKind.impression, source);
    }
  }

  /// Sends everything queued, in batches of at most 100. On failure the
  /// unsent events go back to the front of the queue for the next try.
  Future<void> flush() async {
    if (_sending || _queue.isEmpty) return;
    _sending = true;
    try {
      while (_queue.isNotEmpty) {
        final n = _queue.length < _maxBatch ? _queue.length : _maxBatch;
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
    flush();
  }
}

final placeEventsProvider = Provider<PlaceEventTracker>((ref) {
  final tracker = PlaceEventTracker(
    send: (events) async {
      // Only signed-in users can post; a signed-out app just keeps nothing.
      if (ref.read(localStoreProvider).getToken() == null) return;
      await ref.read(apiProvider).dio.post('/analytics/events', data: {'events': events});
    },
  );
  ref.onDispose(tracker.dispose);
  return tracker;
});

/// For call sites with a BuildContext but no WidgetRef (e.g. top-level
/// helpers like showBusinessDrawer). Never throws: analytics must not break
/// navigation if the widget isn't under a ProviderScope.
void logPlaceEvent(BuildContext context, String placeId, PlaceEventKind kind, PlaceEventSource source) {
  try {
    ProviderScope.containerOf(context, listen: false).read(placeEventsProvider).log(placeId, kind, source);
  } catch (_) {}
}
