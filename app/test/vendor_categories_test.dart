import 'package:flutter_test/flutter_test.dart';
import 'package:spotto/core/utils/review_subratings.dart';
import 'package:spotto/data/vendor_categories.dart';

void main() {
  late List<VendorCategory> saved;
  setUp(() => saved = vendorCategories);
  tearDown(() => vendorCategories = saved);

  VendorCategory cat(Map<String, dynamic> json) => VendorCategory.fromJson(json);

  test('parses the server fields and keeps an unknown segment id', () {
    final c = cat({
      'id': 'night-market',
      'label': 'Night market',
      'segment': 'markets',
      'segmentLabel': 'Markets',
      'segmentSort': 35,
      'icon': 'Store',
      'reviewDimensions': ['value', 'cleanliness'],
      'sort': 2,
      'active': true,
    });
    expect(c.segment, 'markets');
    expect(c.segmentLabel, 'Markets');
    expect(c.segmentSort, 35);
    expect(c.reviewDimensions, ['value', 'cleanliness']);
    expect(c.sort, 2);
    expect(c.isListed, isTrue);

    final old = cat({'id': 'coffee', 'label': 'Coffee', 'segment': 'food_and_drink', 'icon': 'Coffee'});
    expect(old.reviewDimensions, isNull, reason: 'older cached list: use the built-in questions');
    expect(old.active, isTrue);
  });

  test('inactive, hidden-segment and future categories are not listed but still resolve', () {
    vendorCategories = [
      cat({'id': 'a', 'label': 'A', 'segment': 'food_and_drink', 'icon': 'Coffee', 'active': false}),
      cat({'id': 'b', 'label': 'B', 'segment': 'markets', 'icon': 'Store', 'segmentHidden': true}),
      cat({'id': 'c', 'label': 'C', 'segment': 'future', 'icon': 'Plane'}),
    ];
    expect([for (final c in vendorCategories) if (c.isListed) c.id], isEmpty);
    expect(categoryById('a')?.label, 'A');
    expect(segmentsFor(), isEmpty);
  });

  test('segment groups follow the server order and labels, with built-in fallbacks', () {
    vendorCategories = [
      cat({'id': 'shop', 'label': 'Shop', 'segment': 'shopping', 'segmentLabel': 'Shops', 'segmentSort': 30, 'icon': 'Store'}),
      cat({'id': 'market', 'label': 'Market', 'segment': 'markets', 'segmentLabel': 'Markets', 'segmentSort': 25, 'icon': 'Store'}),
      cat({'id': 'cafe', 'label': 'Cafe', 'segment': 'food_and_drink', 'icon': 'Coffee'}),
    ];
    final segs = segmentsFor();
    expect([for (final s in segs) s.id], ['food_and_drink', 'markets', 'shopping']);
    expect([for (final s in segs) s.label], ['Food & Drink', 'Markets', 'Shops']);
    expect(categoriesBySegment('markets').map((c) => c.id), ['market']);
  });

  test('review questions come from the category, else the built-in set', () {
    vendorCategories = [
      cat({'id': 'night-market', 'label': 'Night market', 'segment': 'markets', 'icon': 'Store', 'reviewDimensions': ['value', 'clean_stalls']}),
      cat({'id': 'kiosk', 'label': 'Kiosk', 'segment': 'shopping', 'icon': 'Store', 'reviewDimensions': <String>[]}),
    ];
    final dims = subRatingDimensionsForCategory('night-market');
    expect(dims.map((d) => d.id), ['value', 'clean_stalls']);
    expect(dims[1].label, 'Clean Stalls');
    expect(subRatingDimensionsForCategory('kiosk'), isEmpty);
    expect(subRatingDimensionsForCategory('coffee').map((d) => d.id), ['wifi', 'food', 'atmosphere', 'service', 'value']);
  });
}
