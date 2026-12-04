import 'package:flutter_test/flutter_test.dart';
import 'package:spotto/data/models/models.dart';

void main() {
  test('Place.fromJson parses storytelling fields and defaults to empty', () {
    final full = Place.fromJson({
      'id': 'p1',
      'name': 'Sunset Rooftop',
      'type': 'Bar',
      'special': 'Oceanfront deck',
      'popularFor': 'Sunset cocktails',
      'targetCustomer': 'Couples & nomads',
      'priceRange': r'$$',
      'reservationNote': 'Recommended',
    });

    expect(full.special, 'Oceanfront deck');
    expect(full.popularFor, 'Sunset cocktails');
    expect(full.targetCustomer, 'Couples & nomads');
    expect(full.priceRange, r'$$');
    expect(full.reservationNote, 'Recommended');

    final minimal = Place.fromJson({'id': 'p2', 'name': 'Plain', 'type': 'Cafe'});
    expect(minimal.special, isEmpty);
    expect(minimal.popularFor, isEmpty);
    expect(minimal.targetCustomer, isEmpty);
    expect(minimal.priceRange, isEmpty);
    expect(minimal.reservationNote, isEmpty);
  });
}
