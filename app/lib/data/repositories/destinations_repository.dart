// Trip destinations (Kandy, Ella, Mirissa, ...) from GET /api/v1/destinations,
// managed by admins in the admin panel. Starts from the last good response
// on this device, else the bundled catalog (SriLankaAreas.all), then
// refreshes with a conditional GET on launch and on resume once the copy
// is older than kDestinationsFreshFor. A failed or malformed fetch keeps
// whatever is loaded, so the app works offline on the bundled list.
//
// Whatever is loaded is also handed to SriLankaAreas.useRemote, so the
// static lookups (resolve, nearest, byRegion) see admin changes too.

import 'dart:async';

import 'package:dio/dio.dart';
import 'package:flutter/foundation.dart';
import 'package:flutter/widgets.dart' show AppLifecycleListener;
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../core/storage/local_store.dart';
import '../catalog/sri_lanka_areas.dart';
import 'repositories.dart';
import 'package:spotto/core/api/api_error.dart';

const kDestinationsFreshFor = Duration(hours: 6);
const kDestinationsPath = '/api/v1/destinations';

/// Parses a GET /api/v1/destinations body. Server fields win, including
/// aliases, signature tags and showInWeather (Settings > Areas); a body from
/// an older server without aliases/signatureTags keeps the bundled ones for
/// ids the app already knows (the server's coarse `tags` are for trip
/// ideas). Returns null for an empty or malformed body so the caller keeps
/// its list.
List<SriLankaArea>? parseDestinations(Object? data) {
  if (data is! Map) return null;
  final raw = data['destinations'];
  if (raw is! List) return null;
  final out = <SriLankaArea>[];
  final seen = <String>{};
  for (final item in raw) {
    if (item is! Map) continue;
    final json = item.cast<String, dynamic>();
    final id = (json['id'] as String?)?.trim().toLowerCase() ?? '';
    final name = (json['name'] as String?)?.trim() ?? '';
    final lat = (json['lat'] as num?)?.toDouble();
    final lng = (json['lng'] as num?)?.toDouble();
    if (id.isEmpty || name.isEmpty || lat == null || lng == null || !seen.add(id)) continue;
    final parsed = SriLankaArea.fromJson(json);
    final bundled = SriLankaAreas.all.where((a) => a.id == id).firstOrNull;
    out.add(SriLankaArea(
      id: id,
      name: name,
      region: parsed.region,
      lat: lat,
      lng: lng,
      radiusKm: parsed.radiusKm,
      aliases: json['aliases'] is List ? parsed.aliases : bundled?.aliases ?? const [],
      bestMonths: parsed.bestMonths,
      signatureTags: json['signatureTags'] is List ? parsed.signatureTags : bundled?.signatureTags ?? const [],
      showInWeather: parsed.showInWeather,
    ));
  }
  return out.isEmpty ? null : out;
}

class DestinationsNotifier extends Notifier<List<SriLankaArea>> {
  AppLifecycleListener? _lifecycleListener;

  @override
  List<SriLankaArea> build() {
    ref.onDispose(() => _lifecycleListener?.dispose());
    _lifecycleListener = AppLifecycleListener(onResume: _refreshIfStale);
    Future.microtask(_refreshIfStale);
    final cached = parseDestinations(ref.read(localStoreProvider).getJson(StoreKeys.destinations));
    if (cached != null) SriLankaAreas.useRemote(cached);
    return cached ?? SriLankaAreas.all;
  }

  Future<void> _refreshIfStale() async {
    final at = int.tryParse(ref.read(localStoreProvider).getString(StoreKeys.destinationsAt) ?? '');
    if (freshFor(at, kDestinationsFreshFor) != null) return;
    await refresh();
  }

  Future<void> refresh() async {
    try {
      final store = ref.read(localStoreProvider);
      // Only send the ETag when the cached body it belongs to is still there.
      final hasCache = store.getJson(StoreKeys.destinations) != null;
      final etag = hasCache ? store.getString(StoreKeys.destinationsEtag) : null;
      final res = await ref
          .read(apiProvider)
          .dio
          .get(
            kDestinationsPath,
            options: Options(
              headers: etag != null ? {'If-None-Match': etag} : null,
              validateStatus: (s) => s != null && ((s >= 200 && s < 300) || s == 304),
            ),
          );
      final now = '${DateTime.now().millisecondsSinceEpoch}';
      if (res.statusCode == 304) {
        await store.setString(StoreKeys.destinationsAt, now);
        return;
      }
      final parsed = parseDestinations(res.data);
      if (parsed == null) return;
      if (!ref.mounted) return;
      SriLankaAreas.useRemote(parsed);
      state = parsed;
      await store.setJson(StoreKeys.destinations, (res.data as Map).cast<String, dynamic>());
      await store.setString(StoreKeys.destinationsAt, now);
      final newEtag = res.headers.value('etag');
      if (newEtag != null && newEtag.isNotEmpty) {
        await store.setString(StoreKeys.destinationsEtag, newEtag);
      }
    } catch (e) {
      logFailure('destinationsProvider refresh', e);
    }
  }
}

final destinationsProvider = NotifierProvider<DestinationsNotifier, List<SriLankaArea>>(DestinationsNotifier.new);
