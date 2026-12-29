// The discovery lists (Today's plan options, quick searches, Local Guide
// prompts) from GET /api/v1/discovery, managed by admins. Starts from the
// last good response on this device, else nothing (the screens then use
// their bundled lists), and refreshes with a conditional GET on launch and
// on resume once the copy is older than kDiscoveryFreshFor. A failed fetch
// keeps whatever is showing.

import 'dart:async';

import 'package:dio/dio.dart';
import 'package:flutter/foundation.dart';
import 'package:flutter/widgets.dart' show AppLifecycleListener;
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../core/storage/local_store.dart';
import '../catalog/discovery.dart';
import 'repositories.dart';
import 'package:spotto/core/api/api_error.dart';

const kDiscoveryPath = '/api/v1/discovery';
const kDiscoveryFreshFor = Duration(minutes: 30);

class DiscoveryNotifier extends Notifier<DiscoveryFeed?> {
  AppLifecycleListener? _lifecycleListener;

  @override
  DiscoveryFeed? build() {
    ref.onDispose(() => _lifecycleListener?.dispose());
    _lifecycleListener = AppLifecycleListener(onResume: _refreshIfStale);
    Future.microtask(_refreshIfStale);
    return DiscoveryFeed.tryParse(ref.read(localStoreProvider).getJson(StoreKeys.discovery));
  }

  Future<void> _refreshIfStale() async {
    if (!ref.mounted) return;
    final at = int.tryParse(ref.read(localStoreProvider).getString(StoreKeys.discoveryAt) ?? '');
    if (freshFor(at, kDiscoveryFreshFor) != null) return;
    await refresh();
  }

  Future<void> refresh() async {
    try {
      final store = ref.read(localStoreProvider);
      // Only send the ETag when the cached body it belongs to is still there.
      final hasCache = store.getJson(StoreKeys.discovery) != null;
      final etag = hasCache ? store.getString(StoreKeys.discoveryEtag) : null;
      final res = await ref.read(apiProvider).dio.get(
            kDiscoveryPath,
            options: Options(
              headers: etag != null ? {'If-None-Match': etag} : null,
              validateStatus: (s) => s != null && ((s >= 200 && s < 300) || s == 304),
            ),
          );
      final now = '${DateTime.now().millisecondsSinceEpoch}';
      if (res.statusCode == 304) {
        await store.setString(StoreKeys.discoveryAt, now);
        return;
      }
      final parsed = DiscoveryFeed.tryParse(res.data);
      if (parsed == null || !ref.mounted) return;
      state = parsed;
      await store.setJson(StoreKeys.discovery, (res.data as Map).cast<String, dynamic>());
      await store.setString(StoreKeys.discoveryAt, now);
      final newEtag = res.headers.value('etag');
      if (newEtag != null && newEtag.isNotEmpty) {
        await store.setString(StoreKeys.discoveryEtag, newEtag);
      }
    } catch (e) {
      logFailure('discoveryProvider refresh', e);
    }
  }
}

final discoveryProvider = NotifierProvider<DiscoveryNotifier, DiscoveryFeed?>(DiscoveryNotifier.new);
