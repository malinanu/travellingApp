// The shared tag list (SpottoTaxonomy) from GET /api/v1/taxonomy. Starts
// from the last good response on this device, else the bundled
// assets/taxonomy/taxonomy.json, then refreshes with a conditional GET on
// launch and on resume once the copy is older than kTaxonomyFreshFor. A
// failed or malformed fetch keeps whatever is loaded, so the app works
// offline on the bundled copy.

import 'dart:async';

import 'package:dio/dio.dart';
import 'package:flutter/foundation.dart';
import 'package:flutter/widgets.dart' show AppLifecycleListener;
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../core/storage/local_store.dart';
import '../catalog/spotto_taxonomy.dart';
import 'repositories.dart';
import 'package:spotto/core/api/api_error.dart';

const kTaxonomyFreshFor = Duration(hours: 6);
const kTaxonomyPath = '/api/v1/taxonomy';

/// Loads the bundled copy; overridable in tests.
final bundledTaxonomyLoaderProvider = Provider<Future<SpottoTaxonomy> Function()>((ref) => SpottoTaxonomy.loadBundled);

class SpottoTaxonomyNotifier extends AsyncNotifier<SpottoTaxonomy> {
  AppLifecycleListener? _lifecycleListener;

  @override
  Future<SpottoTaxonomy> build() async {
    ref.onDispose(() => _lifecycleListener?.dispose());
    _lifecycleListener = AppLifecycleListener(onResume: _refreshIfStale);
    final cached = SpottoTaxonomy.tryParse(ref.read(localStoreProvider).getJson(StoreKeys.taxonomy));
    final initial = cached ?? await ref.read(bundledTaxonomyLoaderProvider)();
    Future.microtask(_refreshIfStale);
    return initial;
  }

  Future<void> _refreshIfStale() async {
    final at = int.tryParse(ref.read(localStoreProvider).getString(StoreKeys.taxonomyAt) ?? '');
    if (freshFor(at, kTaxonomyFreshFor) != null) return;
    await refresh();
  }

  /// Fetches the server copy (conditional on the cached ETag).
  Future<void> refresh() async {
    try {
      final store = ref.read(localStoreProvider);
      // Only send the ETag when the cached body it belongs to is still there.
      final hasCache = store.getJson(StoreKeys.taxonomy) != null;
      final etag = hasCache ? store.getString(StoreKeys.taxonomyEtag) : null;
      final res = await ref
          .read(apiProvider)
          .dio
          .get(
            kTaxonomyPath,
            options: Options(
              headers: etag != null ? {'If-None-Match': etag} : null,
              validateStatus: (s) => s != null && ((s >= 200 && s < 300) || s == 304),
            ),
          );
      final now = '${DateTime.now().millisecondsSinceEpoch}';
      if (res.statusCode == 304) {
        await store.setString(StoreKeys.taxonomyAt, now);
        return;
      }
      final parsed = SpottoTaxonomy.tryParse(res.data);
      if (parsed == null || res.data is! Map) return;
      if (!ref.mounted) return;
      state = AsyncData(parsed);
      await store.setJson(StoreKeys.taxonomy, (res.data as Map).cast<String, dynamic>());
      await store.setString(StoreKeys.taxonomyAt, now);
      final newEtag = res.headers.value('etag');
      if (newEtag != null && newEtag.isNotEmpty) {
        await store.setString(StoreKeys.taxonomyEtag, newEtag);
      }
    } catch (e) {
      logFailure('spottoTaxonomyProvider refresh', e);
    }
  }
}

/// The shared tag list. Loading only until the device or bundled copy is
/// read (a few ms); never an error once the bundled asset is in the app.
final spottoTaxonomyProvider =
    AsyncNotifierProvider<SpottoTaxonomyNotifier, SpottoTaxonomy>(SpottoTaxonomyNotifier.new);
