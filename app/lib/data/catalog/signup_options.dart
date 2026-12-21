// Sign-up options: the travel styles ("How do you travel?") and interests
// ("What are you into?") a traveller picks in onboarding and on their
// profile. Admins manage them in the admin panel and the app reads the
// active ones from GET /signup-options (see signupOptionsProvider). The
// bundled list below mirrors the server's seed (migration
// 079_signup_options.sql), so a first launch with no network still shows
// the same choices. Choices are stored on the account by slug, and a slug
// never changes, so archived options stay valid for travellers who picked
// them.

import 'package:flutter/material.dart';

import '../../core/widgets/spotto_icons.dart';
import 'app_options.dart' as data;
import 'tag_taxonomy.dart';

class SignupOptionTranslation {
  final String label;
  final String blurb;
  const SignupOptionTranslation({this.label = '', this.blurb = ''});

  factory SignupOptionTranslation.fromJson(Map<String, dynamic> j) => SignupOptionTranslation(
    label: (j['label'] as String?)?.trim() ?? '',
    blurb: (j['blurb'] as String?)?.trim() ?? '',
  );
}

class SignupOption {
  final String slug;
  final String label;
  final String blurb;

  /// Lucide icon name (see spottoIcon); empty for an interest means "use the
  /// category's icon".
  final String icon;

  /// Interest category wire name (activity, vibe, food, stay, transport);
  /// empty for a travel style.
  final String category;
  final Map<String, SignupOptionTranslation> translations;

  const SignupOption({
    required this.slug,
    required this.label,
    this.blurb = '',
    this.icon = '',
    this.category = '',
    this.translations = const {},
  });

  factory SignupOption.fromJson(Map<String, dynamic> j) {
    final rawTr = j['translations'];
    final tr = <String, SignupOptionTranslation>{};
    if (rawTr is Map) {
      rawTr.forEach((k, v) {
        if (k is String && v is Map) tr[k] = SignupOptionTranslation.fromJson(v.cast<String, dynamic>());
      });
    }
    return SignupOption(
      slug: (j['slug'] as String).trim(),
      label: (j['label'] as String).trim(),
      blurb: (j['blurb'] as String?)?.trim() ?? '',
      icon: (j['icon'] as String?)?.trim() ?? '',
      category: (j['category'] as String?)?.trim() ?? '',
      translations: tr,
    );
  }

  /// The label in [languageCode], falling back to English.
  String labelFor(String languageCode) {
    final t = translations[languageCode]?.label ?? '';
    return t.isNotEmpty ? t : label;
  }

  /// The description in [languageCode], falling back to English.
  String blurbFor(String languageCode) {
    final t = translations[languageCode]?.blurb ?? '';
    return t.isNotEmpty ? t : blurb;
  }

  TagCategory get tagCategory => TagCategory.fromWireName(category);

  /// The option's own icon, else its category's (interests).
  IconData get iconData => icon.isNotEmpty ? spottoIcon(icon) : iconForTagCategory(tagCategory);
}

/// Icon shown for an interest category pill, and for an interest with no
/// icon of its own.
IconData iconForTagCategory(TagCategory category) => switch (category) {
  TagCategory.activity => Icons.explore_outlined,
  TagCategory.vibe => Icons.auto_awesome_outlined,
  TagCategory.food => Icons.restaurant_outlined,
  TagCategory.stay => Icons.hotel_outlined,
  TagCategory.transport => Icons.directions_outlined,
};

class SignupOptions {
  final List<SignupOption> travelStyles;
  final List<SignupOption> interests;
  const SignupOptions({required this.travelStyles, required this.interests});

  /// Parses a GET /signup-options body. Unparseable entries are skipped;
  /// returns null when either list comes back empty, so the caller keeps
  /// what it has rather than showing an empty sign-up step.
  static SignupOptions? tryParse(Object? body) {
    if (body is! Map) return null;
    List<SignupOption> parse(Object? raw) {
      final out = <SignupOption>[];
      if (raw is! List) return out;
      for (final item in raw) {
        try {
          final o = SignupOption.fromJson((item as Map).cast<String, dynamic>());
          if (o.slug.isNotEmpty && o.label.isNotEmpty) out.add(o);
        } catch (_) {
          // skip
        }
      }
      return out;
    }

    final styles = parse(body['travelStyles']);
    final interests = parse(body['interests']);
    if (styles.isEmpty || interests.isEmpty) return null;
    return SignupOptions(travelStyles: styles, interests: interests);
  }

  /// Interest categories that have at least one option, in taxonomy order.
  List<TagCategory> get interestCategories {
    final present = {for (final o in interests) o.tagCategory};
    return [
      for (final c in TagCategory.values)
        if (present.contains(c)) c,
    ];
  }

  List<SignupOption> interestsIn(TagCategory? category) => category == null
      ? interests
      : [
          for (final o in interests)
            if (o.tagCategory == category) o,
        ];

  SignupOption? travelStyle(String? slug) {
    for (final o in travelStyles) {
      if (o.slug == slug) return o;
    }
    return null;
  }

  /// The bundled list, same as the server's seed.
  static final SignupOptions bundled = SignupOptions(
    travelStyles: [
      for (final s in data.travelStyles) SignupOption(slug: s.id, label: s.label, blurb: s.blurb, icon: s.icon),
    ],
    interests: [
      for (final t in TagTaxonomyConfig.canonicalTags)
        SignupOption(slug: t.id, label: t.label, category: t.category.wireName),
    ],
  );
}

/// Normalizes stored interest ids for display and saving: known aliases map
/// to their canonical tag (as onboarding has always done), and anything else
/// is kept as is, so an interest an admin added after this app version
/// shipped isn't dropped.
List<String> normalizeInterestIds(Iterable<String> raw) {
  final seen = <String>{};
  final out = <String>[];
  for (final r in raw) {
    final id = TagTaxonomyConfig.normalizeId(r) ?? r.trim().toLowerCase();
    if (id.isNotEmpty && seen.add(id)) out.add(id);
  }
  return out;
}
