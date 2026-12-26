// The shared Spotto tag list (Matching & Onboarding Spec, section 3): every
// tag, occasion, time block, budget tier and area ID that onboarding, the
// vendor portal, matching and analytics use. The server owns it
// (server/internal/taxonomy/taxonomy.json, served at GET /api/v1/taxonomy);
// assets/taxonomy/taxonomy.json is a byte-for-byte copy bundled for offline
// use (scripts/sync-taxonomy.sh). Screens show labels from here and store
// IDs, never hard-coded labels. See spottoTaxonomyProvider for the live copy.
//
// The older TagTaxonomyConfig (tag_taxonomy.dart) still feeds the traveller
// engine and is separate.

import 'dart:convert';
import 'dart:math' as math;

import 'package:flutter/services.dart' show AssetBundle, rootBundle;

/// Asset path of the bundled copy.
const kSpottoTaxonomyAsset = 'assets/taxonomy/taxonomy.json';

/// What an ID is, from its prefix.
enum TaxonomyKind {
  timeBlock('tb'),
  occasion('occ'),
  company('comp'),
  vibe('vibe'),
  fact('feat'),
  cuisine('cui'),
  dietary('diet'),
  value('val'),
  tripFocus('trip'),
  area('area');

  final String prefix;
  const TaxonomyKind(this.prefix);

  /// The kind an ID's prefix names (tb_, occ_, comp_, ...), or null. Goes by
  /// prefix only; use [SpottoTaxonomy.has] to check the ID exists.
  static TaxonomyKind? of(String id) {
    final i = id.indexOf('_');
    if (i <= 0) return null;
    final p = id.substring(0, i);
    for (final k in values) {
      if (k.prefix == p) return k;
    }
    return null;
  }
}

/// Fact level: a place fact holds for the whole venue, a mode fact only
/// while that vendor mode is active.
enum FactLevel {
  place,
  mode;

  static FactLevel? parse(Object? v) => switch (v) {
        'place' => FactLevel.place,
        'mode' => FactLevel.mode,
        _ => null,
      };
}

List<String> _strings(Object? v) => v is List ? v.whereType<String>().toList(growable: false) : const [];
double _double(Object? v, [double fallback = 0]) => v is num ? v.toDouble() : fallback;
Map<String, String> _stringMap(Object? v) =>
    v is Map ? {for (final e in v.entries) if (e.value is String) '${e.key}': e.value as String} : const {};

/// An ID with its label; [vendorLabel] is the vendor portal's wording when
/// it differs.
class TaxonomyItem {
  final String id;
  final String label;
  final String? vendorLabel;
  const TaxonomyItem({required this.id, required this.label, this.vendorLabel});

  factory TaxonomyItem.fromJson(Map<String, dynamic> j) => TaxonomyItem(
        id: j['id'] as String? ?? '',
        label: j['label'] as String? ?? '',
        vendorLabel: j['vendor_label'] as String?,
      );
}

/// A part of the day in Sri Lanka time; [end] before [start] wraps past
/// midnight (tb_late).
class TimeBlock {
  final String id;
  final String label;
  final String start; // "HH:MM"
  final String end; // "HH:MM", exclusive
  const TimeBlock({required this.id, required this.label, required this.start, required this.end});

  factory TimeBlock.fromJson(Map<String, dynamic> j) => TimeBlock(
        id: j['id'] as String? ?? '',
        label: j['label'] as String? ?? '',
        start: j['start'] as String? ?? '',
        end: j['end'] as String? ?? '',
      );

  int? get startMinute => _minutes(start);
  int? get endMinute => _minutes(end);

  static int? _minutes(String hhmm) {
    final parts = hhmm.split(':');
    if (parts.length != 2) return null;
    final h = int.tryParse(parts[0]), m = int.tryParse(parts[1]);
    if (h == null || m == null || h < 0 || h > 23 || m < 0 || m > 59) return null;
    return h * 60 + m;
  }

  bool covers(int minuteOfDay) {
    final s = startMinute, e = endMinute;
    if (s == null || e == null) return false;
    return s <= e ? minuteOfDay >= s && minuteOfDay < e : minuteOfDay >= s || minuteOfDay < e;
  }
}

class Occasion {
  final String id;
  final String label;
  final List<String> allowedTimeBlocks; // vendor side
  final List<String> adjacent; // partial matches in scoring
  const Occasion({required this.id, required this.label, this.allowedTimeBlocks = const [], this.adjacent = const []});

  factory Occasion.fromJson(Map<String, dynamic> j) => Occasion(
        id: j['id'] as String? ?? '',
        label: j['label'] as String? ?? '',
        allowedTimeBlocks: _strings(j['allowed_time_blocks']),
        adjacent: _strings(j['adjacent']),
      );
}

class SliderWord {
  final double min;
  final double max;
  final String word;
  const SliderWord({required this.min, required this.max, required this.word});

  factory SliderWord.fromJson(Map<String, dynamic> j) =>
      SliderWord(min: _double(j['min']), max: _double(j['max']), word: j['word'] as String? ?? '');
}

/// One of the three 1–5 vibe sliders. [labels] are keyed "1", "3", "5".
class VibeSlider {
  final String id;
  final double defaultValue;
  final Map<String, String> labels;
  final String vendorQuestion;
  final Map<String, String> vendorLabels;
  final List<SliderWord> summary;
  const VibeSlider({
    required this.id,
    this.defaultValue = 3,
    this.labels = const {},
    this.vendorQuestion = '',
    this.vendorLabels = const {},
    this.summary = const [],
  });

  factory VibeSlider.fromJson(Map<String, dynamic> j) => VibeSlider(
        id: j['id'] as String? ?? '',
        defaultValue: _double(j['default'], 3),
        labels: _stringMap(j['labels']),
        vendorQuestion: j['vendor_question'] as String? ?? '',
        vendorLabels: _stringMap(j['vendor_labels']),
        summary: [
          for (final w in (j['summary'] as List? ?? const []))
            if (w is Map) SliderWord.fromJson(w.cast<String, dynamic>()),
        ],
      );

  /// The U8 summary word for [value]: each word covers values up to its
  /// max; anything above the last max gets the last word.
  String wordFor(double value) {
    if (summary.isEmpty) return '';
    for (final w in summary) {
      if (value <= w.max) return w.word;
    }
    return summary.last.word;
  }
}

/// A yes/no fact. [eventTag] facts can also come from a vendor Event;
/// [auto] facts are set by the system (happy hour), not ticked by vendors.
class TaxonomyFact {
  final String id;
  final String label;
  final FactLevel level;
  final bool eventTag;
  final bool auto;
  const TaxonomyFact({required this.id, required this.label, required this.level, this.eventTag = false, this.auto = false});

  static TaxonomyFact? fromJson(Map<String, dynamic> j) {
    final level = FactLevel.parse(j['level']);
    if (level == null) return null;
    return TaxonomyFact(
      id: j['id'] as String? ?? '',
      label: j['label'] as String? ?? '',
      level: level,
      eventTag: j['event_tag'] == true,
      auto: j['auto'] == true,
    );
  }
}

/// Phase-2 trip focus and the tags it boosts while a trip is active.
class TripFocus {
  final String id;
  final String label;
  final List<String> boostedTags;
  const TripFocus({required this.id, required this.label, this.boostedTags = const []});

  factory TripFocus.fromJson(Map<String, dynamic> j) => TripFocus(
        id: j['id'] as String? ?? '',
        label: j['label'] as String? ?? '',
        boostedTags: _strings(j['boosted_tags']),
      );
}

/// A spend-per-person band; [minLkr] inclusive, [maxLkr] exclusive (null
/// for the top tier).
class BudgetTier {
  final int tier;
  final String label;
  final String rangeLabel;
  final int minLkr;
  final int? maxLkr;
  const BudgetTier({required this.tier, required this.label, required this.rangeLabel, required this.minLkr, this.maxLkr});

  factory BudgetTier.fromJson(Map<String, dynamic> j) => BudgetTier(
        tier: (j['tier'] as num?)?.toInt() ?? 0,
        label: j['label'] as String? ?? '',
        rangeLabel: j['range_label'] as String? ?? '',
        minLkr: (j['min_lkr'] as num?)?.toInt() ?? 0,
        maxLkr: (j['max_lkr'] as num?)?.toInt(),
      );
}

class TaxonomyArea {
  final String id;
  final String name;
  final double lat;
  final double lng;
  final double radiusKm;
  const TaxonomyArea({required this.id, required this.name, required this.lat, required this.lng, required this.radiusKm});

  factory TaxonomyArea.fromJson(Map<String, dynamic> j) => TaxonomyArea(
        id: j['id'] as String? ?? '',
        name: j['name'] as String? ?? '',
        lat: _double(j['lat']),
        lng: _double(j['lng']),
        radiusKm: _double(j['radius_km']),
      );

  /// Straight-line distance in km from this area's centre.
  double distanceKm(double lat2, double lng2) {
    const r = 6371.0;
    const rad = math.pi / 180;
    final dLat = (lat2 - lat) * rad, dLng = (lng2 - lng) * rad;
    final a = math.sin(dLat / 2) * math.sin(dLat / 2) +
        math.cos(lat * rad) * math.cos(lat2 * rad) * math.sin(dLng / 2) * math.sin(dLng / 2);
    return 2 * r * math.asin(math.sqrt(a));
  }
}

/// A U3 onboarding photo and the hidden values a pick adds.
class PhotoTile {
  final String id;
  final String shows;
  final String? image;
  final double energy;
  final double style;
  final double crowd;
  final List<String> tags;
  const PhotoTile({
    required this.id,
    required this.shows,
    this.image,
    required this.energy,
    required this.style,
    required this.crowd,
    this.tags = const [],
  });

  factory PhotoTile.fromJson(Map<String, dynamic> j) => PhotoTile(
        id: j['id'] as String? ?? '',
        shows: j['shows'] as String? ?? '',
        image: j['image'] as String?,
        energy: _double(j['energy'], 3),
        style: _double(j['style'], 3),
        crowd: _double(j['crowd'], 3),
        tags: _strings(j['tags']),
      );
}

/// A U7 onboarding interest chip and the tags it sets.
class InterestChip {
  final String id;
  final String label;
  final List<String> tags;

  /// "visitor" for the trip layer's chips (beaches, tea country...); empty
  /// for chips meant for everyone.
  final String audience;
  const InterestChip({required this.id, required this.label, this.tags = const [], this.audience = ''});

  bool get isForVisitors => audience == 'visitor';

  factory InterestChip.fromJson(Map<String, dynamic> j) => InterestChip(
        id: j['id'] as String? ?? '',
        label: j['label'] as String? ?? '',
        tags: _strings(j['tags']),
        audience: j['audience'] as String? ?? '',
      );
}

/// Sri Lanka is UTC+05:30 all year (no daylight saving), so taxonomy times
/// convert with a fixed offset and need no time zone database.
const kSriLankaOffset = Duration(hours: 5, minutes: 30);

class SpottoTaxonomy {
  final String version;
  final String timeBlockFallback;
  final List<TimeBlock> timeBlocks;
  final List<Occasion> occasions;
  final List<TaxonomyItem> company;
  final List<VibeSlider> sliders;
  final List<TaxonomyItem> vibeTags;
  final List<TaxonomyFact> facts;
  final List<TaxonomyItem> cuisines;
  final List<TaxonomyItem> dietary;
  final List<TaxonomyItem> values;
  final double tripFocusBoostMin;
  final List<TripFocus> tripFocus;
  final List<BudgetTier> budgetTiers;
  final List<TaxonomyArea> areas;
  final List<PhotoTile> photoTiles;
  final List<InterestChip> interestChips;

  final Map<String, String> _labels;
  final Map<String, Occasion> _occasions;
  final Map<String, TaxonomyFact> _facts;
  final Map<String, TaxonomyArea> _areas;
  final Map<String, VibeSlider> _sliders;

  SpottoTaxonomy._({
    required this.version,
    required this.timeBlockFallback,
    required this.timeBlocks,
    required this.occasions,
    required this.company,
    required this.sliders,
    required this.vibeTags,
    required this.facts,
    required this.cuisines,
    required this.dietary,
    required this.values,
    required this.tripFocusBoostMin,
    required this.tripFocus,
    required this.budgetTiers,
    required this.areas,
    required this.photoTiles,
    required this.interestChips,
  })  : _labels = {
          for (final b in timeBlocks) b.id: b.label,
          for (final o in occasions) o.id: o.label,
          for (final l in [company, vibeTags, cuisines, dietary, values])
            for (final i in l) i.id: i.label,
          for (final f in facts) f.id: f.label,
          for (final t in tripFocus) t.id: t.label,
          for (final a in areas) a.id: a.name,
        },
        _occasions = {for (final o in occasions) o.id: o},
        _facts = {for (final f in facts) f.id: f},
        _areas = {for (final a in areas) a.id: a},
        _sliders = {for (final s in sliders) s.id: s};

  /// Parses a taxonomy document (the decoded JSON of GET /api/v1/taxonomy
  /// or the bundled asset). Returns null for anything that isn't one, so
  /// the caller keeps the copy it has.
  static SpottoTaxonomy? tryParse(Object? json) {
    if (json is String) {
      try {
        json = jsonDecode(json);
      } catch (_) {
        return null;
      }
    }
    if (json is! Map) return null;
    final j = json.cast<String, dynamic>();
    final version = j['version'];
    if (version is! String || version.isEmpty) return null;
    List<T> list<T>(String key, T? Function(Map<String, dynamic>) f) => [
          for (final e in (j[key] is List ? j[key] as List : const []))
            if (e is Map)
              if (f(e.cast<String, dynamic>()) case final T v) v,
        ];
    final t = SpottoTaxonomy._(
      version: version,
      timeBlockFallback: j['time_block_fallback'] as String? ?? 'tb_late',
      timeBlocks: list('time_blocks', TimeBlock.fromJson),
      occasions: list('occasions', Occasion.fromJson),
      company: list('company', TaxonomyItem.fromJson),
      sliders: list('sliders', VibeSlider.fromJson),
      vibeTags: list('vibe_tags', TaxonomyItem.fromJson),
      facts: list('facts', TaxonomyFact.fromJson),
      cuisines: list('cuisines', TaxonomyItem.fromJson),
      dietary: list('dietary', TaxonomyItem.fromJson),
      values: list('values', TaxonomyItem.fromJson),
      tripFocusBoostMin: _double(j['trip_focus_boost_min'], 0.7),
      tripFocus: list('trip_focus', TripFocus.fromJson),
      budgetTiers: list('budget_tiers', BudgetTier.fromJson),
      areas: list('areas', TaxonomyArea.fromJson),
      photoTiles: list('photo_tiles', PhotoTile.fromJson),
      interestChips: list('interest_chips', InterestChip.fromJson),
    );
    // A document without the core lists is not usable.
    if (t.timeBlocks.isEmpty || t.occasions.isEmpty || t.budgetTiers.isEmpty) return null;
    return t;
  }

  /// Loads the copy bundled with the app.
  static Future<SpottoTaxonomy> loadBundled([AssetBundle? bundle]) async {
    final raw = await (bundle ?? rootBundle).loadString(kSpottoTaxonomyAsset);
    final t = tryParse(raw);
    if (t == null) throw StateError('bundled $kSpottoTaxonomyAsset is not a valid taxonomy');
    return t;
  }

  /// Whether [id] is in the taxonomy (any list, areas included).
  bool has(String id) => _labels.containsKey(id);

  /// What [id] is, from its prefix (see [TaxonomyKind.of]).
  TaxonomyKind? kind(String id) => TaxonomyKind.of(id);

  /// The label for [id], or null if it is unknown.
  String? label(String id) => _labels[id];

  /// Keeps the known IDs, in order, without duplicates. IDs not in the
  /// taxonomy are dropped (spec section 9).
  List<String> filterKnown(Iterable<String> ids) {
    final seen = <String>{};
    return [
      for (final raw in ids)
        if (raw.trim() case final id when has(id) && seen.add(id)) id,
    ];
  }

  /// The level of a fact ID, or null.
  FactLevel? factLevel(String id) => _facts[id]?.level;

  TaxonomyFact? fact(String id) => _facts[id];
  Occasion? occasion(String id) => _occasions[id];
  VibeSlider? slider(String id) => _sliders[id];

  /// Tier 1–4 for a typical spend per person (LKR). Each tier's minimum is
  /// inclusive: 1,500 is tier 2, 4,000 tier 3, 9,000 tier 4.
  int budgetTierForSpend(int lkr) {
    for (final t in budgetTiers) {
      if (lkr < t.minLkr) continue;
      if (t.maxLkr == null || lkr < t.maxLkr!) return t.tier;
    }
    return budgetTiers.isEmpty ? 0 : budgetTiers.first.tier;
  }

  BudgetTier? budgetTier(int tier) {
    for (final t in budgetTiers) {
      if (t.tier == tier) return t;
    }
    return null;
  }

  /// The time block for [t] in Sri Lanka time. 03:00–05:00 is in no block
  /// and maps to the fallback (tb_late).
  String timeBlockAt(DateTime t) {
    final lk = t.toUtc().add(kSriLankaOffset);
    final m = lk.hour * 60 + lk.minute;
    for (final b in timeBlocks) {
      if (b.covers(m)) return b.id;
    }
    return timeBlockFallback;
  }

  TaxonomyArea? area(String id) => _areas[id];

  /// The area whose centre is nearest (straight line); the radius is not
  /// checked. Null only if there are no areas.
  TaxonomyArea? nearestArea(double lat, double lng) {
    TaxonomyArea? best;
    var bestKm = double.infinity;
    for (final a in areas) {
      final d = a.distanceKm(lat, lng);
      if (d < bestKm) {
        best = a;
        bestKm = d;
      }
    }
    return best;
  }

  /// Occasions adjacent to [id] (partial matches); empty if none or unknown.
  List<String> adjacentOccasions(String id) => List.unmodifiable(_occasions[id]?.adjacent ?? const <String>[]);

  /// Occasions a vendor may pick for a mode active in [timeBlockIds].
  List<Occasion> occasionsAllowedIn(Iterable<String> timeBlockIds) {
    final blocks = timeBlockIds.toSet();
    return [
      for (final o in occasions)
        if (o.allowedTimeBlocks.any(blocks.contains)) o,
    ];
  }

  /// The U8 summary word for a slider value ("" for an unknown slider).
  String sliderWord(String sliderId, double value) => _sliders[sliderId]?.wordFor(value) ?? '';
}
