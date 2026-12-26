// Canonical Sri Lanka tag taxonomy configuration for Spotto's Core Engine.
// Covers activity, vibe, food, stay, and transport tags with normalization
// and lookup helpers.
//
// The live list comes from the server (GET /api/v1/taxonomy/tags, edited by
// admins under Settings > Core Engine tags) and is swapped in with
// [TagTaxonomyConfig.apply] by coreTagTaxonomyProvider. [canonicalTags] is
// the bundled fallback the app starts on; it is also the seed of the
// server's core_tags table (migration 186), and a server test keeps the two
// in step.

/// Top-level classification for every canonical tag in the Sri Lanka taxonomy.
enum TagCategory {
  activity('activity', 'Activity'),
  vibe('vibe', 'Vibe'),
  food('food', 'Food & Drink'),
  stay('stay', 'Stay'),
  transport('transport', 'Transport');

  final String wireName;
  final String label;

  const TagCategory(this.wireName, this.label);

  static TagCategory fromWireName(String? value) {
    final normalized = value?.trim().toLowerCase();
    for (final category in TagCategory.values) {
      if (category.wireName == normalized || category.name == normalized) {
        return category;
      }
    }
    return TagCategory.activity;
  }
}

/// Immutable definition of a canonical tag in the Sri Lanka taxonomy.
class TagDefinition {
  final String id;
  final String label;
  final TagCategory category;
  final List<String> aliases;
  final List<String> relatedTags;
  final String? description;

  const TagDefinition({
    required this.id,
    required this.label,
    required this.category,
    this.aliases = const [],
    this.relatedTags = const [],
    this.description,
  });

  factory TagDefinition.fromJson(Map<String, dynamic> json) {
    return TagDefinition(
      id: json['id'] as String? ?? '',
      label: json['label'] as String? ?? '',
      category: TagCategory.fromWireName(json['category'] as String?),
      aliases: (json['aliases'] as List?)?.cast<String>() ?? const [],
      relatedTags: (json['relatedTags'] as List?)?.cast<String>() ?? const [],
      description: json['description'] as String?,
    );
  }

  Map<String, dynamic> toJson() => {
        'id': id,
        'label': label,
        'category': category.wireName,
        'aliases': aliases,
        'relatedTags': relatedTags,
        if (description != null) 'description': description,
      };

  @override
  bool operator ==(Object other) =>
      identical(this, other) ||
      other is TagDefinition &&
          runtimeType == other.runtimeType &&
          id == other.id &&
          label == other.label &&
          category == other.category;

  @override
  int get hashCode => Object.hash(id, label, category);
}

/// Canonical Sri Lanka tag taxonomy config and lookup utilities.
class TagTaxonomyConfig {
  TagTaxonomyConfig._();

  static const List<TagCategory> categories = TagCategory.values;

  static const List<TagDefinition> canonicalTags = [
    // ── Activity ─────────────────────────────────────────────────────────────
    TagDefinition(
      id: 'surf',
      label: 'Surfing',
      category: TagCategory.activity,
      aliases: ['surfing', 'wave-riding', 'dawn-patrol', 'surf-break'],
      relatedTags: ['beach-lounging', 'surf-hostel', 'scooter-rental'],
    ),
    TagDefinition(
      id: 'diving-snorkeling',
      label: 'Diving & Snorkeling',
      category: TagCategory.activity,
      aliases: ['diving', 'snorkeling', 'scuba', 'reef'],
      relatedTags: ['beach-lounging', 'eco-friendly'],
    ),
    TagDefinition(
      id: 'whale-watching',
      label: 'Whale Watching',
      category: TagCategory.activity,
      aliases: ['whales', 'dolphin-watching', 'marine-safari'],
      relatedTags: ['ferry-boat', 'seafood'],
    ),
    TagDefinition(
      id: 'safari',
      label: 'Wildlife Safari',
      category: TagCategory.activity,
      aliases: ['wildlife', 'national-park', 'leopard-safari', 'elephant-safari'],
      relatedTags: ['eco-lodge', 'glamping', 'private-driver'],
    ),
    TagDefinition(
      id: 'hiking',
      label: 'Hiking & Trekking',
      category: TagCategory.activity,
      aliases: ['hike', 'trekking', 'nature-walk', 'ridge-walk'],
      relatedTags: ['tea-trail', 'eco-friendly'],
    ),
    TagDefinition(
      id: 'tea-trail',
      label: 'Tea Estate & Factory',
      category: TagCategory.activity,
      aliases: ['tea-plantation', 'tea-tasting', 'ceylon-tea-tour'],
      relatedTags: ['ceylon-tea', 'tea-bungalow', 'scenic-train'],
    ),
    TagDefinition(
      id: 'heritage-temple',
      label: 'Heritage & Temples',
      category: TagCategory.activity,
      aliases: ['temple', 'cultural-site', 'ancient-ruins', 'fort', 'museum'],
      relatedTags: ['quiet', 'bicycle', 'tuk-tuk'],
    ),
    TagDefinition(
      id: 'coworking',
      label: 'Coworking & Remote Work',
      category: TagCategory.activity,
      aliases: ['remote-work', 'wifi', 'laptop-friendly', 'workspace'],
      relatedTags: ['productive', 'specialty-coffee', 'coliving'],
    ),
    TagDefinition(
      id: 'yoga-wellness',
      label: 'Yoga & Ayurveda',
      category: TagCategory.activity,
      aliases: ['yoga', 'ayurveda', 'meditation', 'spa', 'wellness'],
      relatedTags: ['quiet', 'vegan', 'eco-lodge'],
    ),
    TagDefinition(
      id: 'kayaking-sup',
      label: 'Kayaking & Lagoon SUP',
      category: TagCategory.activity,
      aliases: ['kayaking', 'sup', 'paddleboarding', 'lagoon'],
      relatedTags: ['chill', 'eco-friendly'],
    ),
    TagDefinition(
      id: 'cooking-class',
      label: 'Cooking Class',
      category: TagCategory.activity,
      aliases: ['culinary-class', 'spice-tour'],
      relatedTags: ['rice-and-curry', 'sri-lankan-local'],
    ),
    TagDefinition(
      id: 'cycling',
      label: 'Cycling',
      category: TagCategory.activity,
      aliases: ['bike-tour', 'village-cycling'],
      relatedTags: ['bicycle', 'heritage-temple'],
    ),
    TagDefinition(
      id: 'train-journey',
      label: 'Scenic Train Ride',
      category: TagCategory.activity,
      aliases: ['hill-country-train', 'kandy-ella-train'],
      relatedTags: ['scenic-train', 'tea-trail'],
    ),
    TagDefinition(
      id: 'beach-lounging',
      label: 'Beach & Sunsets',
      category: TagCategory.activity,
      aliases: ['beach', 'beaches', 'sunbathing', 'swim'],
      relatedTags: ['sunset-spot', 'beach-shack', 'chill'],
    ),
    TagDefinition(
      id: 'nightlife',
      label: 'Nightlife & Live Music',
      category: TagCategory.activity,
      aliases: ['party', 'live-music', 'music', 'beach-party', 'club'],
      relatedTags: ['loud', 'social', 'craft-cocktails'],
    ),

    // ── Vibe ─────────────────────────────────────────────────────────────────
    TagDefinition(
      id: 'productive',
      label: 'Productive',
      category: TagCategory.vibe,
      aliases: ['focus', 'work-friendly', 'fast-wifi', 'outlets'],
      relatedTags: ['coworking', 'specialty-coffee'],
    ),
    TagDefinition(
      id: 'quiet',
      label: 'Quiet & Peaceful',
      category: TagCategory.vibe,
      aliases: ['quiet-zone', 'calm', 'serene', 'peaceful'],
      relatedTags: ['yoga-wellness', 'tea-bungalow'],
    ),
    TagDefinition(
      id: 'chill',
      label: 'Chill & Laid-back',
      category: TagCategory.vibe,
      aliases: ['relaxed', 'laid-back', 'slow-travel'],
      relatedTags: ['beach-lounging', 'beach-shack'],
    ),
    TagDefinition(
      id: 'social',
      label: 'Social & Community',
      category: TagCategory.vibe,
      aliases: ['community', 'meet-people', 'communal'],
      relatedTags: ['surf-hostel', 'coliving', 'nightlife'],
    ),
    TagDefinition(
      id: 'loud',
      label: 'Lively & Loud',
      category: TagCategory.vibe,
      aliases: ['energetic', 'buzzing', 'upbeat'],
      relatedTags: ['nightlife', 'craft-cocktails'],
    ),
    TagDefinition(
      id: 'crowded',
      label: 'Popular & Busy',
      category: TagCategory.vibe,
      aliases: ['busy', 'bustling', 'hotspot'],
    ),
    TagDefinition(
      id: 'romantic',
      label: 'Romantic',
      category: TagCategory.vibe,
      aliases: ['honeymoon', 'couples', 'intimate'],
      relatedTags: ['sunset-spot', 'fine-dining', 'boutique-hotel'],
    ),
    TagDefinition(
      id: 'luxury',
      label: 'Luxury',
      category: TagCategory.vibe,
      aliases: ['upscale', 'boutique-luxury', 'refined'],
      relatedTags: ['luxury-resort', 'fine-dining', 'private-driver'],
    ),
    TagDefinition(
      id: 'backpacker',
      label: 'Backpacker Friendly',
      category: TagCategory.vibe,
      aliases: ['budget', 'shoestring', 'cheap-eats'],
      relatedTags: ['surf-hostel', 'street-food', 'highway-bus'],
    ),
    TagDefinition(
      id: 'hidden-gem',
      label: 'Hidden Gem',
      category: TagCategory.vibe,
      aliases: ['offbeat', 'off-the-beaten-path', 'local-secret'],
    ),
    TagDefinition(
      id: 'sunset-spot',
      label: 'Sunset Spot',
      category: TagCategory.vibe,
      aliases: ['sunset', 'golden-hour', 'viewpoint'],
      relatedTags: ['beach-lounging', 'craft-cocktails'],
    ),
    TagDefinition(
      id: 'eco-friendly',
      label: 'Eco-Friendly',
      category: TagCategory.vibe,
      aliases: ['sustainable', 'eco', 'nature-first'],
      relatedTags: ['eco-lodge', 'vegan'],
    ),
    TagDefinition(
      id: 'family-friendly',
      label: 'Family Friendly',
      category: TagCategory.vibe,
      aliases: ['kids', 'family'],
      relatedTags: ['private-villa', 'private-driver'],
    ),

    // ── Food & Drink ─────────────────────────────────────────────────────────
    TagDefinition(
      id: 'sri-lankan-local',
      label: 'Sri Lankan Local',
      category: TagCategory.food,
      aliases: ['food', 'local-food', 'authentic-sri-lankan'],
      relatedTags: ['rice-and-curry', 'hoppers-kottu'],
    ),
    TagDefinition(
      id: 'rice-and-curry',
      label: 'Rice & Curry',
      category: TagCategory.food,
      aliases: ['rice-curry', 'clay-pot-curry'],
      relatedTags: ['sri-lankan-local', 'cooking-class'],
    ),
    TagDefinition(
      id: 'hoppers-kottu',
      label: 'Hoppers & Kottu',
      category: TagCategory.food,
      aliases: ['hoppers', 'appa', 'kottu', 'kottu-roti', 'egg-hopper'],
      relatedTags: ['street-food', 'sri-lankan-local'],
    ),
    TagDefinition(
      id: 'seafood',
      label: 'Fresh Seafood',
      category: TagCategory.food,
      aliases: ['fish-curry', 'crab', 'prawns', 'beach-bbq'],
      relatedTags: ['beach-shack', 'beach-lounging'],
    ),
    TagDefinition(
      id: 'specialty-coffee',
      label: 'Specialty Coffee',
      category: TagCategory.food,
      aliases: ['coffee', 'cafe', 'espresso', 'brunch'],
      relatedTags: ['productive', 'coworking'],
    ),
    TagDefinition(
      id: 'ceylon-tea',
      label: 'Ceylon Tea',
      category: TagCategory.food,
      aliases: ['tea', 'tea-house', 'high-tea'],
      relatedTags: ['tea-trail', 'tea-bungalow'],
    ),
    TagDefinition(
      id: 'street-food',
      label: 'Street Food',
      category: TagCategory.food,
      aliases: ['short-eats', 'isso-vade', 'roti'],
      relatedTags: ['backpacker', 'hoppers-kottu'],
    ),
    TagDefinition(
      id: 'vegan',
      label: 'Vegan & Plant-Based',
      category: TagCategory.food,
      aliases: ['plant-based', 'dairy-free'],
      relatedTags: ['yoga-wellness', 'eco-friendly'],
    ),
    TagDefinition(
      id: 'vegetarian',
      label: 'Vegetarian',
      category: TagCategory.food,
      aliases: ['veg', 'veggie'],
    ),
    TagDefinition(
      id: 'halal',
      label: 'Halal',
      category: TagCategory.food,
      aliases: ['halal-food'],
    ),
    TagDefinition(
      id: 'gluten-free',
      label: 'Gluten-Free',
      category: TagCategory.food,
      aliases: ['gf', 'celiac-friendly'],
    ),
    TagDefinition(
      id: 'fine-dining',
      label: 'Fine Dining',
      category: TagCategory.food,
      aliases: ['tasting-menu', 'gourmet'],
      relatedTags: ['luxury', 'romantic'],
    ),
    TagDefinition(
      id: 'beach-shack',
      label: 'Beach Shack & Grill',
      category: TagCategory.food,
      aliases: ['beach-bar', 'beach-cafe'],
      relatedTags: ['chill', 'seafood', 'sunset-spot'],
    ),
    TagDefinition(
      id: 'bakery-pastry',
      label: 'Bakery & Pastry',
      category: TagCategory.food,
      aliases: ['bakery', 'croissant', 'dessert'],
      relatedTags: ['specialty-coffee'],
    ),
    TagDefinition(
      id: 'craft-cocktails',
      label: 'Craft Cocktails & Arrack',
      category: TagCategory.food,
      aliases: ['cocktails', 'bar', 'arrack', 'sundowner'],
      relatedTags: ['sunset-spot', 'nightlife'],
    ),

    // ── Stay ─────────────────────────────────────────────────────────────────
    TagDefinition(
      id: 'boutique-hotel',
      label: 'Boutique Hotel',
      category: TagCategory.stay,
      aliases: ['boutique', 'design-hotel'],
      relatedTags: ['romantic', 'luxury'],
    ),
    TagDefinition(
      id: 'surf-hostel',
      label: 'Surf Hostel',
      category: TagCategory.stay,
      aliases: ['hostel', 'dorm', 'surf-camp'],
      relatedTags: ['surf', 'social', 'backpacker'],
    ),
    TagDefinition(
      id: 'eco-lodge',
      label: 'Eco Lodge',
      category: TagCategory.stay,
      aliases: ['treehouse', 'nature-lodge', 'jungle-cabin'],
      relatedTags: ['eco-friendly', 'safari', 'quiet'],
    ),
    TagDefinition(
      id: 'tea-bungalow',
      label: 'Planter\'s Tea Bungalow',
      category: TagCategory.stay,
      aliases: ['estate-bungalow', 'colonial-bungalow'],
      relatedTags: ['tea-trail', 'ceylon-tea', 'quiet'],
    ),
    TagDefinition(
      id: 'private-villa',
      label: 'Private Villa',
      category: TagCategory.stay,
      aliases: ['villa', 'pool-villa'],
      relatedTags: ['family-friendly', 'luxury'],
    ),
    TagDefinition(
      id: 'guesthouse',
      label: 'Homestay & Guesthouse',
      category: TagCategory.stay,
      aliases: ['homestay', 'guest-house', 'bnb'],
      relatedTags: ['sri-lankan-local', 'backpacker'],
    ),
    TagDefinition(
      id: 'heritage-fort-stay',
      label: 'Heritage Fort Stay',
      category: TagCategory.stay,
      aliases: ['fort-hotel', 'colonial-stay'],
      relatedTags: ['heritage-temple', 'boutique-hotel'],
    ),
    TagDefinition(
      id: 'luxury-resort',
      label: 'Luxury Resort',
      category: TagCategory.stay,
      aliases: ['resort', '5-star'],
      relatedTags: ['luxury', 'fine-dining'],
    ),
    TagDefinition(
      id: 'glamping',
      label: 'Safari Glamping',
      category: TagCategory.stay,
      aliases: ['tented-camp', 'luxury-camp'],
      relatedTags: ['safari', 'eco-friendly'],
    ),
    TagDefinition(
      id: 'coliving',
      label: 'Coliving',
      category: TagCategory.stay,
      aliases: ['nomad-house', 'co-living'],
      relatedTags: ['coworking', 'productive', 'social'],
    ),

    // ── Transport ────────────────────────────────────────────────────────────
    TagDefinition(
      id: 'tuk-tuk',
      label: 'Tuk-Tuk',
      category: TagCategory.transport,
      aliases: ['tuktuk', 'three-wheeler', 'pickme'],
    ),
    TagDefinition(
      id: 'scooter-rental',
      label: 'Scooter Rental',
      category: TagCategory.transport,
      aliases: ['scooter', 'motorbike', 'moped'],
      relatedTags: ['surf'],
    ),
    TagDefinition(
      id: 'scenic-train',
      label: 'Scenic Train',
      category: TagCategory.transport,
      aliases: ['train', 'railway', 'ella-odyssey'],
      relatedTags: ['train-journey'],
    ),
    TagDefinition(
      id: 'private-driver',
      label: 'Private Car & Driver',
      category: TagCategory.transport,
      aliases: ['driver', 'chauffeur', 'private-transfer'],
      relatedTags: ['luxury', 'family-friendly'],
    ),
    TagDefinition(
      id: 'highway-bus',
      label: 'Expressway & Local Bus',
      category: TagCategory.transport,
      aliases: ['bus', 'express-bus', 'intercity-bus'],
      relatedTags: ['backpacker'],
    ),
    TagDefinition(
      id: 'domestic-flight',
      label: 'Domestic Flight / Seaplane',
      category: TagCategory.transport,
      aliases: ['seaplane', 'cinnamon-air'],
      relatedTags: ['luxury'],
    ),
    TagDefinition(
      id: 'bicycle',
      label: 'Bicycle',
      category: TagCategory.transport,
      aliases: ['bike', 'push-bike'],
      relatedTags: ['cycling', 'heritage-temple'],
    ),
    TagDefinition(
      id: 'car-rental',
      label: 'Self-Drive Car Rental',
      category: TagCategory.transport,
      aliases: ['self-drive', 'rental-car'],
    ),
    TagDefinition(
      id: 'walkable',
      label: 'Walkable',
      category: TagCategory.transport,
      aliases: ['on-foot', 'walking'],
    ),
    TagDefinition(
      id: 'ferry-boat',
      label: 'Boat & Ferry',
      category: TagCategory.transport,
      aliases: ['boat', 'ferry', 'catamaran'],
      relatedTags: ['whale-watching'],
    ),
  ];

  static List<TagDefinition> _tags = canonicalTags;
  static Map<String, TagDefinition> _byId = _indexById(canonicalTags);
  static Map<String, TagDefinition> _byAliasOrId = _indexByKey(canonicalTags);

  static Map<String, TagDefinition> _indexById(List<TagDefinition> tags) =>
      Map<String, TagDefinition>.unmodifiable({for (final tag in tags) tag.id: tag});

  static Map<String, TagDefinition> _indexByKey(List<TagDefinition> tags) {
    final map = <String, TagDefinition>{};
    for (final tag in tags) {
      map[_normalizeKey(tag.id)] = tag;
      map[_normalizeKey(tag.label)] = tag;
      for (final alias in tag.aliases) {
        map[_normalizeKey(alias)] = tag;
      }
    }
    return Map<String, TagDefinition>.unmodifiable(map);
  }

  // Must match coretags.NormalizeKey on the server.
  static String _normalizeKey(String raw) =>
      raw.trim().toLowerCase().replaceAll('_', '-').replaceAll(RegExp(r'\s+'), '-');

  /// The tags in use: the server's list once [apply]ed, else [canonicalTags].
  static List<TagDefinition> get tags => _tags;

  /// Switches every lookup ([resolve], [normalizeAll], ...) to [tags], e.g.
  /// the list from GET /api/v1/taxonomy/tags. An empty list is ignored.
  static void apply(List<TagDefinition> tags) {
    if (tags.isEmpty) return;
    _tags = identical(tags, canonicalTags) ? canonicalTags : List<TagDefinition>.unmodifiable(tags);
    _byId = _indexById(_tags);
    _byAliasOrId = _indexByKey(_tags);
  }

  /// Goes back to the bundled [canonicalTags].
  static void resetToBundled() => apply(canonicalTags);

  /// The tags in a GET /api/v1/taxonomy/tags document, or null when [json]
  /// isn't one (not a map, no tags, or a tag without an id or label).
  static List<TagDefinition>? parseDocument(Object? json) {
    if (json is! Map) return null;
    final raw = json['tags'];
    if (raw is! List || raw.isEmpty) return null;
    final out = <TagDefinition>[];
    try {
      for (final t in raw) {
        if (t is! Map) return null;
        final def = TagDefinition.fromJson(t.cast<String, dynamic>());
        if (def.id.trim().isEmpty || def.label.trim().isEmpty) return null;
        out.add(def);
      }
    } catch (_) {
      return null;
    }
    return out;
  }

  /// All tags in use indexed by their canonical [TagDefinition.id].
  static Map<String, TagDefinition> get byId => _byId;

  /// Returns all tags in use in [category].
  static List<TagDefinition> byCategory(TagCategory category) => [
        for (final tag in _tags)
          if (tag.category == category) tag,
      ];

  /// Resolves a raw tag string (ID, label, or alias) to its [TagDefinition].
  static TagDefinition? resolve(String rawTag) {
    final key = _normalizeKey(rawTag);
    if (key.isEmpty) return null;
    return _byAliasOrId[key];
  }

  /// Normalizes a raw tag string to its canonical ID, or `null` if unknown.
  static String? normalizeId(String rawTag) => resolve(rawTag)?.id;

  /// Normalizes and deduplicates an iterable of raw tags, preserving order.
  static List<String> normalizeAll(Iterable<String> rawTags) {
    final seen = <String>{};
    final result = <String>[];
    for (final raw in rawTags) {
      final id = normalizeId(raw);
      if (id != null && seen.add(id)) {
        result.add(id);
      }
    }
    return result;
  }

  /// Whether [id] is an exact canonical tag ID.
  static bool isValidTag(String id) => _byId.containsKey(id);
}
