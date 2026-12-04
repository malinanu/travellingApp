import 'package:flutter_test/flutter_test.dart';
import 'package:spotto/core_engine/core_engine.dart';

void main() {
  group('TagTaxonomyConfig', () {
    test('covers all five canonical tag categories with unique IDs', () {
      final ids = <String>{};
      for (final category in TagCategory.values) {
        final tags = TagTaxonomyConfig.byCategory(category);
        expect(tags, isNotEmpty, reason: 'Category ${category.name} should have tags');
      }
      for (final tag in TagTaxonomyConfig.canonicalTags) {
        expect(ids.add(tag.id), isTrue, reason: 'Duplicate tag id: ${tag.id}');
        expect(tag.label, isNotEmpty);
      }
    });

    test('resolves canonical IDs, labels, and aliases case-insensitively', () {
      expect(TagTaxonomyConfig.normalizeId('surf'), 'surf');
      expect(TagTaxonomyConfig.normalizeId('  SURFING '), 'surf');
      expect(TagTaxonomyConfig.normalizeId('dawn_patrol'), 'surf');
      expect(TagTaxonomyConfig.normalizeId('TukTuk'), 'tuk-tuk');
      expect(TagTaxonomyConfig.normalizeId('three-wheeler'), 'tuk-tuk');
      expect(TagTaxonomyConfig.normalizeId('Rice & Curry'), 'rice-and-curry');
      expect(TagTaxonomyConfig.normalizeId('unknown-tag-xyz'), isNull);
    });

    test('normalizeAll deduplicates and preserves first-seen order', () {
      final normalized = TagTaxonomyConfig.normalizeAll([
        'surfing',
        'surf',
        'coffee',
        'unknown',
        'tuktuk',
        'specialty-coffee',
      ]);
      expect(normalized, ['surf', 'specialty-coffee', 'tuk-tuk']);
    });

    test('TagDefinition JSON roundtrip preserves fields', () {
      final tag = TagTaxonomyConfig.resolve('surf')!;
      final roundtrip = TagDefinition.fromJson(tag.toJson());
      expect(roundtrip, equals(tag));
      expect(roundtrip.aliases, tag.aliases);
      expect(roundtrip.relatedTags, tag.relatedTags);
    });
  });

  group('SriLankaAreas', () {
    test('has unique IDs, valid Sri Lanka coordinates, and valid signature tags', () {
      final ids = <String>{};
      for (final area in SriLankaAreas.all) {
        expect(ids.add(area.id), isTrue, reason: 'Duplicate area id: ${area.id}');
        expect(area.lat, inInclusiveRange(5.8, 10.0));
        expect(area.lng, inInclusiveRange(79.4, 82.0));
        expect(area.radiusKm, greaterThan(0));
        for (final tag in area.signatureTags) {
          expect(
            TagTaxonomyConfig.isValidTag(tag),
            isTrue,
            reason: 'Area ${area.id} has unknown signatureTag: $tag',
          );
        }
      }
    });

    test('resolves areas by id, name, alias, and region', () {
      expect(SriLankaAreas.byId('weligama')?.region, SriLankaRegion.southCoast);
      expect(SriLankaAreas.resolve('Galle Fort')?.id, 'galle');
      expect(SriLankaAreas.resolve('arugambay')?.id, 'arugam-bay');
      expect(SriLankaAreas.byRegion(SriLankaRegion.hillCountry), isNotEmpty);
      expect(SriLankaAreas.resolve('nonexistent'), isNull);
    });

    test('nearest returns closest area to given coordinates', () {
      // Coordinates right next to Ella
      final nearElla = SriLankaAreas.nearest(6.87, 81.04);
      expect(nearElla.id, 'ella');

      // Coordinates right next to Colombo
      final nearColombo = SriLankaAreas.nearest(6.93, 79.86);
      expect(nearColombo.id, 'colombo');
    });

    test('SriLankaArea JSON roundtrip and PinnedLocation conversion', () {
      final galle = SriLankaAreas.byId('galle')!;
      final roundtrip = SriLankaArea.fromJson(galle.toJson());
      expect(roundtrip, equals(galle));
      expect(roundtrip.bestMonths, galle.bestMonths);
      expect(roundtrip.signatureTags, galle.signatureTags);

      final pinned = galle.toPinnedLocation();
      expect(pinned.name, 'Galle');
      expect(pinned.lat, galle.lat);
      expect(pinned.lng, galle.lng);
    });
  });
}
