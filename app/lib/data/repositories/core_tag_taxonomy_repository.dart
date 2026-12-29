// The Core Engine tags (TagTaxonomyConfig) from GET /api/v1/taxonomy/tags,
// which admins edit (synonyms, new tags, merges) under Settings > Core
// Engine tags. Starts from the last good response on this device, else the
// compiled TagTaxonomyConfig.canonicalTags, then refreshes with a
// conditional GET on launch and on resume once the copy is older than
// kCoreTagsFreshFor. A failed or malformed fetch keeps whatever is loaded,
// so matching works offline on the compiled list.
//
// The state is the list's version ('bundled' for the compiled one); the
// tags themselves live in TagTaxonomyConfig, which every Core Engine
// lookup already goes through.

import 'dart:async';

import 'package:dio/dio.dart';
import 'package:flutter/foundation.dart';
import 'package:flutter/widgets.dart' show AppLifecycleListener;
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../core/storage/local_store.dart';
import '../catalog/tag_taxonomy.dart';
import 'repositories.dart';
import 'package:spotto/core/api/api_error.dart';

const kCoreTagsFreshFor = Duration(hours: 1);
const kCoreTagsPath = '/api/v1/taxonomy/tags';
const kCoreTagsBundledVersion = 'bundled';

class CoreTagTaxonomyNotifier extends Notifier<String> {
  AppLifecycleListener? _lifecycleListener;

  @override
  String build() {
    ref.onDispose(() => _lifecycleListener?.dispose());
    _lifecycleListener = AppLifecycleListener(onResume: _refreshIfStale);
    final cached = ref.read(localStoreProvider).getJson(StoreKeys.coreTags);
    final tags = TagTaxonomyConfig.parseDocument(cached);
    if (tags != null) {
      TagTaxonomyConfig.apply(tags);
    } else {
      TagTaxonomyConfig.resetToBundled();
    }
    Future.microtask(_refreshIfStale);
    return tags != null ? _versionOf(cached) : kCoreTagsBundledVersion;
  }

  static String _versionOf(Object? doc) =>
      doc is Map && doc['version'] is String ? doc['version'] as String : 'server';

  Future<void> _refreshIfStale() async {
    final at = int.tryParse(ref.read(localStoreProvider).getString(StoreKeys.coreTagsAt) ?? '');
    if (freshFor(at, kCoreTagsFreshFor) != null) return;
    await refresh();
  }

  /// Fetches the server copy (conditional on the cached ETag).
  Future<void> refresh() async {
    try {
      final store = ref.read(localStoreProvider);
      // Only send the ETag when the cached body it belongs to is still there.
      final hasCache = store.getJson(StoreKeys.coreTags) != null;
      final etag = hasCache ? store.getString(StoreKeys.coreTagsEtag) : null;
      final res = await ref
          .read(apiProvider)
          .dio
          .get(
            kCoreTagsPath,
            options: Options(
              headers: etag != null ? {'If-None-Match': etag} : null,
              validateStatus: (s) => s != null && ((s >= 200 && s < 300) || s == 304),
            ),
          );
      final now = '${DateTime.now().millisecondsSinceEpoch}';
      if (res.statusCode == 304) {
        await store.setString(StoreKeys.coreTagsAt, now);
        return;
      }
      final tags = TagTaxonomyConfig.parseDocument(res.data);
      if (tags == null || res.data is! Map) return;
      if (!ref.mounted) return;
      TagTaxonomyConfig.apply(tags);
      state = _versionOf(res.data);
      await store.setJson(StoreKeys.coreTags, (res.data as Map).cast<String, dynamic>());
      await store.setString(StoreKeys.coreTagsAt, now);
      final newEtag = res.headers.value('etag');
      if (newEtag != null && newEtag.isNotEmpty) {
        await store.setString(StoreKeys.coreTagsEtag, newEtag);
      }
    } catch (e) {
      logFailure('coreTagTaxonomyProvider refresh', e);
    }
  }
}

/// The version of the Core Engine tag list in use. Read once at start
/// (main.dart) so the server's synonyms reach matching.
final coreTagTaxonomyProvider = NotifierProvider<CoreTagTaxonomyNotifier, String>(CoreTagTaxonomyNotifier.new);
