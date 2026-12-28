import 'package:flutter_test/flutter_test.dart';
import 'package:spotto/core/remote_config/remote_app_config.dart';
import 'package:spotto/data/models/models.dart';
import 'package:spotto/data/repositories/map_tiles.dart';

void main() {
  test('tile x/y match the Web Mercator scheme Google Maps uses', () {
    // Colombo at zoom 12.
    expect(tileX(79.8612, 12), 2956);
    expect(tileY(6.9271, 12), 1968);
    expect(tileX(-180, 0), 0);
    expect(tileY(0, 1), 1);
  });

  test('a view at its own zoom asks for a handful of tiles', () {
    final tiles = tilesForView(south: 6.90, west: 79.84, north: 6.95, east: 79.88, zoom: 14.5, minZoom: 5, maxZoom: 16);
    expect(tiles, isNotEmpty);
    expect(tiles.length, lessThanOrEqualTo(kMaxTilesPerView));
    expect(tiles.every((t) => t.z == 14), isTrue);
  });

  test('zoomed far out, the tile level steps down so one view stays small', () {
    // All of Sri Lanka at zoom 14 would be thousands of tiles.
    final tiles = tilesForView(south: 5.9, west: 79.5, north: 9.9, east: 81.9, zoom: 14, minZoom: 5, maxZoom: 16);
    expect(tiles.length, lessThanOrEqualTo(kMaxTilesPerView));
    expect(tiles.first.z, lessThan(14));
  });

  test('zoom is kept between the server min and max', () {
    expect(tilesForView(south: 6.9, west: 79.8, north: 6.91, east: 79.81, zoom: 19, minZoom: 5, maxZoom: 16).first.z, 16);
    expect(tilesForView(south: -60, west: -170, north: 60, east: 170, zoom: 2, minZoom: 5, maxZoom: 16).first.z, 5);
  });

  test('a view across the antimeridian wraps', () {
    final tiles = tilesForView(south: -1, west: 179.5, north: 1, east: -179.5, zoom: 8, minZoom: 5, maxZoom: 16);
    final xs = tiles.map((t) => t.x).toSet();
    expect(xs, contains(0));
    expect(xs, contains((1 << tiles.first.z) - 1));
  });

  test('list spots come first and tile spots fill in without duplicates', () {
    final a = _place('a'), b = _place('b'), c = _place('c');
    expect(mergeMapPlaces([a, b], [b, c]).map((p) => p.id), ['a', 'b', 'c']);
    expect(mergeMapPlaces([a], const []).map((p) => p.id), ['a']);
  });

  test('places settings read from /config with safe fallbacks', () {
    final s = PlacesSettings.fromJson({'pageSize': 50, 'mapTileMinZoom': 6, 'mapTileMaxZoom': 15});
    expect([s.pageSize, s.mapTileMinZoom, s.mapTileMaxZoom], [50, 6, 15]);
    final d = PlacesSettings.fromJson({'pageSize': 0, 'mapTileMinZoom': 18, 'mapTileMaxZoom': 4});
    expect([d.pageSize, d.mapTileMinZoom, d.mapTileMaxZoom], [30, 5, 16]);
    expect(PlacesSettings.fromJson(null).pageSize, 30);
  });
}

Place _place(String id) => Place.fromJson({'id': id, 'name': id, 'lat': 6.9, 'lng': 79.8});
