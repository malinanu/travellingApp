import 'package:flutter_test/flutter_test.dart';
import 'package:spotto/data/catalog/sri_lanka_areas.dart';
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
}
