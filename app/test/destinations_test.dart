import 'package:flutter_test/flutter_test.dart';
import 'package:spotto/data/catalog/sri_lanka_areas.dart';
import 'package:spotto/data/catalog/sri_lanka_locations.dart';
import 'package:spotto/data/repositories/destinations_repository.dart';

void main() {
  tearDown(() => SriLankaAreas.useRemote(SriLankaAreas.all));

  test('parses GET /api/v1/destinations, keeping bundled aliases and tags', () {
    final list = parseDestinations({
      'destinations': [
        {
          'id': 'kandy',
          'name': 'Kandy',
          'region': 'hill_country',
          'lat': 7.2906,
          'lng': 80.6337,
          'radiusKm': 16,
          'bestMonths': [1, 2, 3],
          'tags': ['heritage'],
          'areaIds': ['area_kandy'],
          'blurb': '',
          'imageUrl': '',
          'sort': 10,
        },
        {
          'id': 'knuckles',
          'name': 'Knuckles',
          'region': 'hill_country',
          'lat': 7.45,
          'lng': 80.79,
          'radiusKm': 15,
          'bestMonths': [],
          'tags': ['hiking'],
        },
        {'id': 'no-coords', 'name': 'Skipped'},
        {'name': 'no id'},
      ],
    });
    expect(list, isNotNull);
    expect(list!.map((a) => a.id), ['kandy', 'knuckles']);
    final kandy = list.first;
    expect(kandy.radiusKm, 16);
    expect(kandy.region, SriLankaRegion.hillCountry);
    expect(kandy.bestMonths, [1, 2, 3]);
    expect(kandy.aliases, contains('temple of the tooth'));
    expect(kandy.signatureTags, contains('heritage-temple'));
    expect(list.last.aliases, isEmpty);
  });

  test('an empty or malformed body is rejected so the app keeps its list', () {
    expect(parseDestinations(null), isNull);
    expect(parseDestinations({'destinations': []}), isNull);
    expect(parseDestinations([1, 2]), isNull);
    expect(parseDestinations({'destinations': 'nope'}), isNull);
  });

  test('lookups use the server list once loaded and fall back to the bundled one', () {
    expect(SriLankaAreas.current, equals(SriLankaAreas.all));
    expect(SriLankaAreas.resolve('knuckles'), isNull);

    final list = parseDestinations({
      'destinations': [
        {'id': 'knuckles', 'name': 'Knuckles', 'region': 'hill_country', 'lat': 7.45, 'lng': 80.79},
        {'id': 'kandy', 'name': 'Kandy', 'region': 'hill_country', 'lat': 7.2906, 'lng': 80.6337},
      ],
    })!;
    SriLankaAreas.useRemote(list);
    expect(SriLankaAreas.resolve('Knuckles')?.id, 'knuckles');
    expect(SriLankaAreas.resolve('temple of the tooth')?.id, 'kandy');
    expect(SriLankaAreas.nearest(7.46, 80.8).id, 'knuckles');
    expect(SriLankaAreas.byId('ella'), isNull);

    // An empty list never replaces what's loaded.
    SriLankaAreas.useRemote(const []);
    expect(SriLankaAreas.current.length, 2);
  });

  test('server aliases, signature tags and weather flag win over the bundled ones', () {
    final list = parseDestinations({
      'destinations': [
        {
          'id': 'galle',
          'name': 'Galle',
          'region': 'south_coast',
          'lat': 6.05,
          'lng': 80.22,
          'aliases': ['old town'],
          'signatureTags': ['walkable'],
          'showInWeather': false,
        },
        {
          'id': 'knuckles',
          'name': 'Knuckles',
          'region': 'hill_country',
          'lat': 7.45,
          'lng': 80.79,
          'aliases': ['riverston'],
          'signatureTags': ['hiking', 'eco-lodge'],
          'showInWeather': true,
        },
      ],
    })!;
    expect(list.first.aliases, ['old town']);
    expect(list.first.signatureTags, ['walkable']);
    expect(list.first.showInWeather, isFalse);
    expect(list.last.signatureTags, ['hiking', 'eco-lodge']);

    SriLankaAreas.useRemote(list);
    expect(SriLankaAreas.resolve('riverston')?.id, 'knuckles');
    final pins = sriLankaWeatherLocations();
    expect(pins.map((p) => p.name), ['Knuckles']);
    expect(pins.single.id, 'loc_knuckles');
  });

  test('weather picker keeps bundled ids and skips areas not marked for it', () {
    final pins = weatherLocationsFor(SriLankaAreas.all);
    final names = pins.map((p) => p.name).toSet();
    expect(names, contains('Arugam Bay'));
    expect(names, isNot(contains('Haputale')));
    expect(names, isNot(contains('Ahangama')));
    expect(pins.firstWhere((p) => p.name == 'Arugam Bay').id, 'loc_arugambay');
    expect(pins.firstWhere((p) => p.name == 'Nuwara Eliya').id, 'loc_nuwara_eliya');
  });

  test('an empty area list falls back to the bundled weather list', () {
    expect(weatherLocationsFor(const []), kSriLankaWeatherLocations);
  });
}
