import 'package:flutter_test/flutter_test.dart';
import 'package:spotto/data/catalog/signup_options.dart';
import 'package:spotto/data/catalog/tag_taxonomy.dart';

void main() {
  test('bundled list mirrors the server seed: 4 travel styles and every taxonomy tag', () {
    final b = SignupOptions.bundled;
    expect(b.travelStyles.map((o) => o.slug), ['nomad', 'surf', 'luxury', 'backpacker']);
    expect(b.travelStyles.first.label, 'Digital Nomad');
    expect(b.interests.length, TagTaxonomyConfig.canonicalTags.length);
    expect(b.interestCategories, TagCategory.values);
  });

  test('parses GET /signup-options and falls back to English labels', () {
    final o = SignupOptions.tryParse({
      'travelStyles': [
        {
          'slug': 'family',
          'label': 'Family Traveler',
          'blurb': 'Kid-friendly stays.',
          'icon': 'Users',
          'translations': {
            'de': {'label': 'Familienreisende', 'blurb': ''},
          },
        },
        {'label': 'no slug, skipped'},
      ],
      'interests': [
        {'slug': 'wellness', 'label': 'Wellness', 'category': 'vibe'},
        {'slug': 'tuk-tuk', 'label': 'Tuk-tuk', 'category': 'transport', 'icon': 'Car'},
      ],
    });
    expect(o, isNotNull);
    expect(o!.travelStyles.single.slug, 'family');
    expect(o.travelStyles.single.labelFor('de'), 'Familienreisende');
    expect(o.travelStyles.single.blurbFor('de'), 'Kid-friendly stays.');
    expect(o.travelStyles.single.labelFor('fr'), 'Family Traveler');
    expect(o.interestCategories, [TagCategory.vibe, TagCategory.transport]);
    expect(o.interestsIn(TagCategory.vibe).map((i) => i.slug), ['wellness']);
    expect(o.travelStyle('family')?.label, 'Family Traveler');
    expect(o.travelStyle('nope'), isNull);
  });

  test('an empty or malformed body is rejected so the app keeps its list', () {
    expect(SignupOptions.tryParse(null), isNull);
    expect(SignupOptions.tryParse({'travelStyles': [], 'interests': []}), isNull);
    expect(SignupOptions.tryParse([1, 2]), isNull);
  });

  test('stored interests normalize aliases but keep admin-added slugs', () {
    expect(normalizeInterestIds(['wellness-retreat-xyz', 'wellness-retreat-xyz']), ['wellness-retreat-xyz']);
    final canonical = TagTaxonomyConfig.canonicalTags.first.id;
    expect(normalizeInterestIds([canonical, 'brand-new']), [canonical, 'brand-new']);
  });
}
