import 'package:flutter_test/flutter_test.dart';

import 'package:spotto/data/models/models.dart';
import 'package:spotto/features/traveller/place_detail/google_place_contact.dart';

void main() {
  test('parses the live contact and drops non-web links', () {
    final c = GooglePlaceContact.fromJson({'phone': ' +94 81 222 3333 ', 'website': 'https://example.lk/'});
    expect(c.phone, '+94 81 222 3333');
    expect(c.website, 'https://example.lk/');

    final bad = GooglePlaceContact.fromJson({'website': 'javascript:alert(1)'});
    expect(bad.phone, '');
    expect(bad.website, '');
  });

  test('a place lists only phone and website as live Google fields', () {
    final p = Place.fromJson({
      'id': 'plc_1',
      'name': 'Harbour Cafe',
      'lat': 5.94,
      'lng': 80.45,
      'googleContact': ['phone', 'website', 'email'],
    });
    expect(p.googleContact, ['phone', 'website']);
    expect(p.contact.isEmpty, isTrue);

    final none = Place.fromJson({'id': 'plc_2', 'name': 'Own Cafe', 'lat': 5.94, 'lng': 80.45});
    expect(none.googleContact, isEmpty);
  });
}
