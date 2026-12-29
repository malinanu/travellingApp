// Map spots loaded by tile, the way Google Maps and Uber load their maps:
// the map asks only for the tiles it is showing (GET /places/tile?z&x&y,
// Web Mercator z/x/y), so its cost doesn't grow with the number of spots.
// Each tile holds at most a server-set number of spots spread over it, so
// zoomed out the map shows a few spots per area, and zooming in asks for
// smaller tiles with more detail.

import 'dart:math' as math;

import 'package:flutter/foundation.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../core/remote_config/remote_app_config.dart';
import '../models/models.dart';
import 'repositories.dart';
import 'package:spotto/core/api/api_error.dart';

typedef MapTile = ({int z, int x, int y});

/// The most tiles one view asks for. A phone or tablet screen covers about
/// 6 to 12 tiles at its own zoom; above this the tile level steps down.
const kMaxTilesPerView = 16;

/// How long a loaded tile is reused before it is asked for again.
const kMapTileTtl = Duration(minutes: 5);

/// How many tiles are kept in memory across views.
const kMaxCachedTiles = 160;

/// Web Mercator tile x for [lng] at zoom [z].
int tileX(double lng, int z) {
  final n = 1 << z;
  return ((lng + 180) / 360 * n).floor().clamp(0, n - 1);
}

/// Web Mercator tile y for [lat] at zoom [z].
int tileY(double lat, int z) {
  final n = 1 << z;
  final l = lat.clamp(-85.0511, 85.0511) * math.pi / 180;
  final y = (1 - math.log(math.tan(l) + 1 / math.cos(l)) / math.pi) / 2 * n;
  return y.floor().clamp(0, n - 1);
}

/// The tiles that cover the box from ([south], [west]) to ([north], [east])
/// at about [zoom], kept between [minZoom] and [maxZoom]. When that is more
/// than [maxTiles] tiles the level steps down, so one view never asks for
/// more than [maxTiles]. A box across the antimeridian (east < west) wraps.
List<MapTile> tilesForView({
  required double south,
  required double west,
  required double north,
  required double east,
  required double zoom,
  required int minZoom,
  required int maxZoom,
  int maxTiles = kMaxTilesPerView,
}) {
  var z = zoom.isFinite ? zoom.floor().clamp(minZoom, maxZoom) : minZoom;
  while (true) {
    final n = 1 << z;
    final x0 = tileX(west, z), x1 = tileX(east, z);
    final y0 = tileY(north, z), y1 = tileY(south, z);
    final xs = x1 >= x0 ? [for (var x = x0; x <= x1; x++) x] : [for (var x = x0; x < n; x++) x, for (var x = 0; x <= x1; x++) x];
    final count = xs.length * (y1 - y0 + 1);
    if (count <= maxTiles || z <= minZoom || z == 0) {
      return [
        for (final x in xs)
          for (var y = y0; y <= y1; y++) (z: z, x: x, y: y),
      ].take(maxTiles).toList();
    }
    z--;
  }
}

class _CachedTile {
  final List<Place> places;
  final DateTime at;
  _CachedTile(this.places, this.at);
}

/// The spots of the tiles the map is showing. The map calls [showView]
/// whenever it settles; the state is the spots of those tiles, deduped.
class MapTilePlacesNotifier extends Notifier<List<Place>> {
  final _cache = <MapTile, _CachedTile>{};
  final _inFlight = <MapTile, Future<List<Place>?>>{};
  List<MapTile> _view = const [];

  @override
  List<Place> build() => const [];

  Future<void> showView({
    required double south,
    required double west,
    required double north,
    required double east,
    required double zoom,
  }) async {
    final cfg = ref.read(remoteAppConfigProvider).places;
    final tiles = tilesForView(
      south: south,
      west: west,
      north: north,
      east: east,
      zoom: zoom,
      minZoom: cfg.mapTileMinZoom,
      maxZoom: cfg.mapTileMaxZoom,
    );
    _view = tiles;
    _publish(); // what's cached shows at once
    final now = DateTime.now();
    final stale = [
      for (final t in tiles)
        if (_cache[t] == null || now.difference(_cache[t]!.at) > kMapTileTtl) t,
    ];
    if (stale.isEmpty) return;
    await Future.wait(stale.map(_load));
    if (!ref.mounted || !identical(_view, tiles)) return;
    _publish();
  }

  Future<List<Place>?> _load(MapTile t) {
    return _inFlight[t] ??= () async {
      try {
        final res = await ref.read(apiProvider).dio.get(
          '/places/tile',
          queryParameters: {'z': t.z, 'x': t.x, 'y': t.y},
        );
        final raw = res.data;
        if (raw is! List) return null;
        final places = <Place>[];
        for (final p in raw) {
          try {
            places.add(Place.fromJson((p as Map).cast<String, dynamic>()));
          } catch (_) {
            // One bad spot never hides the rest of the tile.
          }
        }
        _cache[t] = _CachedTile(places, DateTime.now());
        _trim();
        return places;
      } catch (e) {
        debugPrint('mapTilePlacesProvider: tile ${t.z}/${t.x}/${t.y} failed: ${describeError(e)}');
        return null;
      } finally {
        _inFlight.remove(t);
      }
    }();
  }

  void _trim() {
    if (_cache.length <= kMaxCachedTiles) return;
    final keep = _view.toSet();
    final old = _cache.entries.where((e) => !keep.contains(e.key)).toList()
      ..sort((a, b) => a.value.at.compareTo(b.value.at));
    for (final e in old.take(_cache.length - kMaxCachedTiles)) {
      _cache.remove(e.key);
    }
  }

  void _publish() {
    final seen = <String>{};
    final out = <Place>[];
    for (final t in _view) {
      for (final p in _cache[t]?.places ?? const <Place>[]) {
        if (seen.add(p.id)) out.add(p);
      }
    }
    state = out;
  }
}

final mapTilePlacesProvider = NotifierProvider<MapTilePlacesNotifier, List<Place>>(MapTilePlacesNotifier.new);

/// The map's spots: the spot list's pages first (so a spot the list shows,
/// with its fresh distance, is the one drawn), then the tiles' spots that
/// the list hasn't loaded.
List<Place> mergeMapPlaces(List<Place> listPlaces, List<Place> tilePlaces) {
  if (tilePlaces.isEmpty) return listPlaces;
  final ids = {for (final p in listPlaces) p.id};
  return [
    ...listPlaces,
    for (final p in tilePlaces)
      if (!ids.contains(p.id)) p,
  ];
}
