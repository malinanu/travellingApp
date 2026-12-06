// Fetching ads and reporting what happened to them.
//
// The server only counts an impression or click for an ad it actually
// served to this user today, so these events can be sent best effort:
// they're queued, sent in batches, and dropped quietly on failure after a
// retry, never thrown into the UI.

import 'dart:async';

import 'package:flutter/widgets.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../models/ads.dart';
import 'repositories.dart';

/// What to ask GET /ads for.
typedef AdRequest = ({AdPlacement placement, String q, int limit});

/// Ads for one placement (and search query). Location is best effort: with
/// none, the server serves campaigns that target all of Sri Lanka and the
/// venues come back without distances. Any failure means no ads.
final adsProvider = FutureProvider.autoDispose.family<List<Ad>, AdRequest>((ref, req) async {
  final api = ref.read(apiProvider);
  if (ref.read(localStoreProvider).getToken() == null) return const [];
  // Kept for a few minutes so scrolling away and back doesn't re-fetch
  // (and use up the frequency cap).
  final link = ref.keepAlive();
  final timer = Timer(const Duration(minutes: 5), link.close);
  ref.onDispose(timer.cancel);
  try {
    final (pos, _) = await bestEffortPosition();
    final res = await api.dio.get('/ads', queryParameters: {
      'placement': req.placement.wire,
      'limit': req.limit,
      if (req.q.isNotEmpty) 'q': req.q,
      if (pos != null) 'lat': pos.latitude,
      if (pos != null) 'lng': pos.longitude,
    });
    final list = (res.data is Map ? (res.data as Map)['ads'] : null) as List? ?? const [];
    return list.whereType<Map>().map((m) => Ad.fromJson(m.cast<String, dynamic>())).where((a) => a.creative.imageUrl.isNotEmpty).toList();
  } catch (_) {
    return const [];
  }
});

enum AdEventKind {
  impression('impression'),
  click('click'),
  videoView('video_view'),

  /// A venue picked from a brand ad's venue list (after the ad tap itself
  /// counted as the click): per-venue results only.
  venueClick('venue_click');

  const AdEventKind(this.wire);
  final String wire;
}

typedef AdEventSender = Future<void> Function(List<Map<String, Object?>> events);

class AdEventsBatcher {
  AdEventsBatcher({required AdEventSender send, this.flushEvery = const Duration(seconds: 10), bool autoFlush = true})
      : _send = send {
    if (autoFlush) {
      _timer = Timer.periodic(flushEvery, (_) => flush());
      _lifecycle = AppLifecycleListener(onPause: flush, onHide: flush, onDetach: flush);
    }
  }

  final AdEventSender _send;
  final Duration flushEvery;
  static const _maxBatch = 100;
  static const _maxQueue = 300;

  final List<Map<String, Object?>> _queue = [];
  // One impression and one video view per campaign per app session's
  // serving; the server enforces the real limits.
  final Set<String> _seen = {};
  Timer? _timer;
  AppLifecycleListener? _lifecycle;
  bool _sending = false;
  int _failures = 0;

  int get pending => _queue.length;

  /// [serveKey] identifies one served copy of the ad on screen, so the
  /// same tile isn't counted twice while it scrolls in and out.
  void log(String campaignId, AdEventKind kind, {String vendorId = '', String serveKey = ''}) {
    if (campaignId.isEmpty) return;
    if (kind == AdEventKind.impression || kind == AdEventKind.videoView) {
      final key = '$campaignId|${kind.wire}|$serveKey';
      if (!_seen.add(key)) return;
    }
    _queue.add({'campaignId': campaignId, 'kind': kind.wire, if (vendorId.isNotEmpty) 'vendorId': vendorId});
    if (_queue.length > _maxQueue) _queue.removeRange(0, _queue.length - _maxQueue);
    if (kind != AdEventKind.impression) flush();
  }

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
          _failures = 0;
        } catch (_) {
          // Retry once on the next flush, then give up on this batch: the
          // server has already moved on to another day's serving soon.
          if (++_failures < 2) _queue.insertAll(0, batch);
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

final adEventsProvider = Provider<AdEventsBatcher>((ref) {
  final batcher = AdEventsBatcher(send: (events) async {
    if (ref.read(localStoreProvider).getToken() == null) return;
    await ref.read(apiProvider).dio.post('/ads/events', data: {'events': events});
  });
  ref.onDispose(batcher.dispose);
  return batcher;
});

/// Campaigns this user hid during this session, so they disappear at once
/// (the server stops serving them from the next fetch).
class HiddenAdsNotifier extends Notifier<Set<String>> {
  @override
  Set<String> build() => const {};

  Future<void> hide(String campaignId) async {
    state = {...state, campaignId};
    try {
      await ref.read(apiProvider).dio.post('/ads/$campaignId/hide');
    } catch (_) {}
  }
}

final hiddenAdsProvider = NotifierProvider<HiddenAdsNotifier, Set<String>>(HiddenAdsNotifier.new);

/// PUT /me/adult-confirmation: lets age-restricted (alcohol) ads be shown.
Future<void> setAdultConfirmed(WidgetRef ref, bool confirmed) async {
  await ref.read(apiProvider).dio.put('/me/adult-confirmation', data: {'confirmed': confirmed});
}
