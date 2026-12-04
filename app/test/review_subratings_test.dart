import 'package:flutter_test/flutter_test.dart';
import 'package:spotto/core/utils/review_subratings.dart';
import 'package:spotto/data/models/models.dart';

void main() {
  group('subRatingDimensionsForCategory', () {
    test('coffee includes wifi, food, atmosphere, service, value', () {
      final dims = subRatingDimensionsForCategory('coffee').map((d) => d.id).toList();
      expect(dims, ['wifi', 'food', 'atmosphere', 'service', 'value']);
    });

    test('restaurants includes food, service, atmosphere, value (no wifi)', () {
      final dims = subRatingDimensionsForCategory('restaurants').map((d) => d.id).toList();
      expect(dims, ['food', 'service', 'atmosphere', 'value']);
    });

    test('unknown category falls back to atmosphere, service, value', () {
      final dims = subRatingDimensionsForCategory('surf').map((d) => d.id).toList();
      expect(dims, ['atmosphere', 'service', 'value']);
    });

    test('subRatingLabel formats known and unknown dimensions', () {
      expect(subRatingLabel('wifi'), 'Wi-Fi');
      expect(subRatingLabel('food'), 'Food & Drink');
      expect(subRatingLabel('clean_rooms'), 'Clean Rooms');
    });
  });

  group('Place.subRatings & Review.subRatings JSON parsing', () {
    test('parses Place.subRatings when present and defaults to empty', () {
      final place = Place.fromJson({
        'id': 'p1',
        'name': 'Cafe',
        'type': 'coffee',
        'subRatings': [
          {'dimension': 'wifi', 'avg': 4.5, 'count': 8},
          {'dimension': 'food', 'avg': 4.0, 'count': 5},
        ],
      });
      expect(place.subRatings.length, 2);
      expect(place.subRatings[0].dimension, 'wifi');
      expect(place.subRatings[0].avg, 4.5);
      expect(place.subRatings[0].count, 8);

      final empty = Place.fromJson({'id': 'p2', 'name': 'Spot', 'type': 'coffee'});
      expect(empty.subRatings, isEmpty);
    });

    test('parses Review.subRatings when present and defaults to empty', () {
      final rev = Review.fromJson({
        'id': 'r1',
        'placeId': 'p1',
        'rating': 5,
        'subRatings': {'wifi': 5, 'atmosphere': 4},
        'text': 'Great!',
        'createdAt': '2026-12-04T00:00:00Z',
      });
      expect(rev.subRatings, {'wifi': 5, 'atmosphere': 4});

      final empty = Review.fromJson({'id': 'r2', 'placeId': 'p1', 'rating': 4});
      expect(empty.subRatings, isEmpty);
    });
  });
}
