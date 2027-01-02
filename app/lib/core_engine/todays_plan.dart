// Today's plan: once a day the app asks "What's the plan today?" (drinks
// with friends, a dinner date, a family dinner...). The answer drives the
// Discover vibe circle (spots within a few km that fit the plan, each with
// a match %), and the optional travel alerts for matching spots nearby.
//
// The answer is per day: a plan from an earlier day reads as unanswered, so
// the question comes back the next morning.

import 'dart:async';
import 'dart:math' as math;

import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../core/storage/local_store.dart';
import '../data/catalog/discovery.dart';
import '../data/catalog/sri_lanka_areas.dart';
import '../data/catalog/tag_taxonomy.dart';
import '../data/models/core_engine_models.dart';
import '../data/models/models.dart';
import '../data/repositories/repositories.dart';
import 'engine_events.dart';
import 'matching_engine.dart';
import 'moment_override.dart';
import 'moment_predictor.dart';
import 'override_memory.dart';
import 'post_visit_feedback.dart';
import 'sponsored_slots.dart';
import 'voice_search.dart';

/// A way to narrow today's matches ("Strong Wi-Fi", "Deals"...).
enum RefineKind { tag, seaView, strongWifi, openNow, deals }

class RefineChip {
  final String id;
  final RefineKind kind;

  /// Canonical taxonomy tag, for [RefineKind.tag].
  final String? tag;

  const RefineChip(this.id, this.kind, [this.tag]);

  bool test(Place p, Set<String> placeTags) => switch (kind) {
        RefineKind.tag => tag != null && placeTags.contains(tag),
        RefineKind.seaView => p.seaView,
        RefineKind.strongWifi => p.wifi.score >= 4.0,
        RefineKind.openNow => p.openNow,
        RefineKind.deals => p.deal.active,
      };
}

const _deals = RefineChip('deals', RefineKind.deals);
const _openNow = RefineChip('open_now', RefineKind.openNow);

/// One answer to "What's the plan today?".
class Occasion {
  final String id;

  /// Feeds the matching engine and the Discover moment card.
  final Moment moment;

  /// Vendor categories that fit, whatever their tags (a bar for drinks).
  final Set<String> categoryIds;

  final List<RefineChip> refines;

  const Occasion({required this.id, required this.moment, required this.categoryIds, required this.refines});
}

Moment _moment(String id, String title, String subtitle, List<String> tags, List<String> slots) => Moment(
      id: 'occasion_$id',
      title: title,
      subtitle: subtitle,
      areaId: 'island',
      tags: tags,
      bestTimeSlots: slots,
      relevanceScore: 1.0,
    );

final List<Occasion> kOccasions = [
  Occasion(
    id: 'drinks_friends',
    moment: _moment('drinks_friends', 'Drinks with friends', 'Bars, cocktails and live music',
        ['craft-cocktails', 'nightlife', 'social'], [MomentTimeSlots.evening]),
    categoryIds: {'bars', 'nightlife', 'live-music', 'bar-tours'},
    refines: const [
      RefineChip('live_music', RefineKind.tag, 'nightlife'),
      RefineChip('cocktails', RefineKind.tag, 'craft-cocktails'),
      _deals,
    ],
  ),
  Occasion(
    id: 'dinner_date',
    moment: _moment('dinner_date', 'Dinner date', 'Romantic tables, sea views and sunsets',
        ['romantic', 'fine-dining', 'sunset-spot', 'seafood'], [MomentTimeSlots.evening]),
    categoryIds: {'restaurants'},
    refines: const [
      RefineChip('sea_view', RefineKind.seaView),
      RefineChip('romantic', RefineKind.tag, 'romantic'),
      _deals,
    ],
  ),
  Occasion(
    id: 'family_dinner',
    moment: _moment('family_dinner', 'Family dinner', 'Relaxed places the whole family enjoys',
        ['family-friendly', 'sri-lankan-local', 'rice-and-curry'], [MomentTimeSlots.evening, MomentTimeSlots.afternoon]),
    categoryIds: {'restaurants'},
    refines: const [
      RefineChip('kid_friendly', RefineKind.tag, 'family-friendly'),
      RefineChip('local_food', RefineKind.tag, 'sri-lankan-local'),
      _deals,
    ],
  ),
  Occasion(
    id: 'coffee_work',
    moment: _moment('coffee_work', 'Coffee & work', 'Quiet cafés with good Wi-Fi',
        ['specialty-coffee', 'coworking', 'quiet'], [MomentTimeSlots.morning, MomentTimeSlots.afternoon]),
    categoryIds: {'coffee'},
    refines: const [
      RefineChip('work_friendly', RefineKind.tag, 'coworking'),
      RefineChip('strong_wifi', RefineKind.strongWifi),
      _deals,
    ],
  ),
  Occasion(
    id: 'live_music',
    moment: _moment('live_music', 'Live music & events', "What's on near you tonight",
        ['nightlife', 'social'], [MomentTimeSlots.evening]),
    categoryIds: {'live-music', 'events', 'nightlife'},
    refines: const [_openNow, _deals],
  ),
  Occasion(
    id: 'explore',
    moment: _moment('explore', 'Explore & sights', 'Temples, viewpoints and hidden gems',
        ['heritage-temple', 'hidden-gem', 'sunset-spot'], [MomentTimeSlots.morning, MomentTimeSlots.afternoon]),
    categoryIds: {'attractions', 'museums', 'parks', 'city-tours'},
    refines: const [
      RefineChip('hidden_gems', RefineKind.tag, 'hidden-gem'),
      _openNow,
      _deals,
    ],
  ),
];

Occasion? occasionById(String? id) => kOccasions.where((o) => o.id == id).firstOrNull;

/// The occasions to lift to the front at [now]: drinks first on a Friday
/// or Saturday evening, dinner first on other evenings, coffee and work
/// first in the day.
List<String> _leadOccasionIds(DateTime now) {
  final evening = now.hour >= 16;
  final weekend = now.weekday == DateTime.friday || now.weekday == DateTime.saturday;
  if (evening && weekend) return ['drinks_friends', 'dinner_date', 'live_music'];
  if (evening) return ['dinner_date', 'family_dinner', 'drinks_friends'];
  return ['coffee_work', 'explore', 'family_dinner'];
}

/// The occasions in the order to offer them at [now] (the bundled list,
/// used until the admin's list arrives).
List<Occasion> occasionsForDay(DateTime now) {
  final first = _leadOccasionIds(now);
  return [
    for (final id in first) occasionById(id)!,
    for (final o in kOccasions)
      if (!first.contains(o.id)) o,
  ];
}

/// The admin's Today's-plan options in the order to offer them at [now]:
/// dated ones (a festival, a Poya day) first in the admin's order, then the
/// built-in plans that suit the time of day, then the rest in the admin's
/// order.
List<DiscoveryItem> planItemsForDay(List<DiscoveryItem> items, DateTime now) {
  final first = _leadOccasionIds(now);
  final dated = [for (final it in items) if (it.scheduled) it];
  final rest = [for (final it in items) if (!it.scheduled) it];
  final lead = [
    for (final id in first) ...rest.where((it) => it.builtIn && it.key == id),
  ];
  return [
    ...dated,
    ...lead,
    for (final it in rest)
      if (!lead.contains(it)) it,
  ];
}

/// The local calendar day of [t], as "2026-12-11".
String dayKey(DateTime t) =>
    '${t.year.toString().padLeft(4, '0')}-${t.month.toString().padLeft(2, '0')}-${t.day.toString().padLeft(2, '0')}';

/// Today's answer.
class TodaysPlan {
  final String day;
  final String? occasionId;

  /// Typed or spoken ("Something else").
  final String? customQuery;

  final Set<String> refines;

  /// "Skip today": no plan, and don't ask again until tomorrow.
  final bool skipped;

  /// The admin's option it came from (discovery list), if any.
  final String? itemKey;

  /// The admin's wording for it, or a short title for a typed or spoken
  /// request ("Dinner in Colombo"), shown instead of the raw words.
  final String? label;

  /// The town a typed or spoken request asked for ("dinner in Jaffna"):
  /// the circle and the map go there instead of where the traveller is.
  final SearchArea? area;

  const TodaysPlan({
    required this.day,
    this.occasionId,
    this.customQuery,
    this.refines = const {},
    this.skipped = false,
    this.itemKey,
    this.label,
    this.area,
  });

  bool get isActive => occasionId != null || (customQuery?.isNotEmpty ?? false);

  Occasion? get occasion => occasionById(occasionId);

  TodaysPlan withRefines(Set<String> r) => TodaysPlan(
      day: day,
      occasionId: occasionId,
      customQuery: customQuery,
      refines: r,
      skipped: skipped,
      itemKey: itemKey,
      label: label,
      area: area);

  Map<String, dynamic> toJson() => {
        'day': day,
        'occasionId': ?occasionId,
        'customQuery': ?customQuery,
        'refines': refines.toList(),
        'skipped': skipped,
        'itemKey': ?itemKey,
        'label': ?label,
        if (area case final a?) 'area': {'name': a.name, 'lat': a.lat, 'lng': a.lng},
      };

  factory TodaysPlan.fromJson(Map<String, dynamic> j) => TodaysPlan(
        day: j['day'] is String ? j['day'] as String : '',
        occasionId: j['occasionId'] is String ? j['occasionId'] as String : null,
        customQuery: j['customQuery'] is String ? j['customQuery'] as String : null,
        refines: {for (final r in (j['refines'] is List ? j['refines'] as List : const [])) if (r is String) r},
        skipped: j['skipped'] == true,
        itemKey: j['itemKey'] is String ? j['itemKey'] as String : null,
        label: j['label'] is String && (j['label'] as String).isNotEmpty ? j['label'] as String : null,
        area: _planAreaFromJson(j['area']),
      );
}

SearchArea? _planAreaFromJson(Object? v) {
  if (v is! Map) return null;
  final name = v['name'], lat = v['lat'], lng = v['lng'];
  if (name is! String || name.isEmpty || lat is! num || lng is! num) return null;
  if (!lat.isFinite || !lng.isFinite) return null;
  return (name: name, lat: lat.toDouble(), lng: lng.toDouble());
}

const kTodaysPlanKey = 'spotto_todays_plan';
const kVibeRadiusKey = 'spotto_vibe_radius_km';
const kVibeRadiusOptions = [2.0, 5.0, 10.0];

/// The clock, so tests can pin "today".
final planClockProvider = Provider<DateTime Function()>((ref) => DateTime.now);

/// Today's plan; null until the traveller answers or skips today.
class TodaysPlanNotifier extends Notifier<TodaysPlan?> {
  LocalStore get _store => ref.read(localStoreProvider);
  String get _today => dayKey(ref.read(planClockProvider)());

  @override
  TodaysPlan? build() {
    final saved = _store.getJson(kTodaysPlanKey);
    if (saved == null) return null;
    final plan = TodaysPlan.fromJson(saved);
    if (plan.day != _today) return null;
    // Bring the Discover moment card back in step after a restart.
    if (plan.isActive) Future.microtask(() => _applyMoment(plan, restore: true));
    return plan;
  }

  /// Re-reads the plan, e.g. when the app comes back on a new day.
  void refreshDay() {
    if (state != null && state!.day != _today) state = null;
  }

  void choose(Occasion occasion) {
    final from = state?.occasionId;
    if (from != occasion.id) {
      // Event log (engine_events.dart): which occasion chip, from which.
      _logChipChange(from, occasion.id);
    }
    _set(TodaysPlan(day: _today, occasionId: occasion.id));
  }

  /// Event log (engine_events.dart): which occasion chip, from which, with
  /// the engine's occasion id so learning can count it.
  void _logChipChange(String? from, String to) {
    logEngineEvent(ref, EngineEventKind.chipChange, data: {
      'from': from,
      'to': to,
      'occasion': ?kServerOccasions[to],
    });
  }

  /// An option from the admin's list. One that reuses a built-in plan
  /// matches exactly like it (server matching included); a typed one runs
  /// its phrase as if the traveller had typed it. [label] is its wording in
  /// the app's language; an untouched built-in keeps the app's own.
  void chooseItem(DiscoveryItem item, {String? label}) {
    final shown = item.untouchedBuiltIn ? null : label ?? item.label;
    final occasion = occasionById(item.moment);
    if (occasion != null) {
      if (state?.occasionId != occasion.id) _logChipChange(state?.occasionId, occasion.id);
      _set(TodaysPlan(day: _today, occasionId: occasion.id, itemKey: item.key, label: shown));
      return;
    }
    final phrase = item.planPhrase.trim();
    if (phrase.isEmpty) return;
    _set(TodaysPlan(day: _today, customQuery: phrase, itemKey: item.key, label: shown));
  }

  /// A typed or spoken request ("find me a dinner place"). Its matches show
  /// on the Discover map like an occasion's. When the request names a time
  /// of day ("dinner", "tonight", "breakfast"), the map's time switch moves
  /// there first, so a dinner request isn't ranked against morning hours.
  ///
  /// [label] is the AI search's short title for it; without one the chip
  /// gets a short title read from the words, else the words themselves.
  /// [area] is the town it asked for (from the AI, else read from the
  /// words): the circle goes there.
  void chooseCustom(String query, {String? label, SearchArea? area}) {
    final q = query.trim();
    if (q.isEmpty) return;
    final slot = timeSlotForQuery(q);
    if (slot != null) ref.read(timeFilterProvider.notifier).state = slot;
    final where = area ?? areaNamedIn(q);
    final title = (label?.trim().isNotEmpty ?? false) ? label!.trim() : shortLabelFor(q, area: where);
    _set(TodaysPlan(day: _today, customQuery: q, label: title, area: where));
  }

  /// Voice search found [matches] for [query]: they become today's plan and
  /// show on the map as they are (the server ranked them).
  void chooseVoiceResults(String query, List<VibeMatch> matches, {String? label, SearchArea? area}) {
    final q = query.trim();
    if (q.isEmpty) return;
    ref.read(voiceSearchResultsProvider.notifier).set(VoiceSearchResults(query: q, matches: matches));
    chooseCustom(q, label: label, area: area);
  }

  /// What the Something else sheet handed back, as today's plan: the AI
  /// search's places when it found some, else the words ranked here.
  void chooseSearch(String query, VoiceSearchReply? reply) {
    if (reply != null && reply.matches.isNotEmpty) {
      chooseVoiceResults(query, reply.matches, label: reply.label, area: reply.area);
    } else {
      chooseCustom(query, label: reply?.label, area: reply?.area);
    }
  }

  void skip() {
    _set(TodaysPlan(day: _today, skipped: true));
    ref.read(momentOverrideProvider.notifier).clear();
  }

  void toggleRefine(String id) {
    final p = state;
    if (p == null || !p.isActive) return;
    final next = {...p.refines};
    if (!next.remove(id)) next.add(id);
    _save(p.withRefines(next));
  }

  void _set(TodaysPlan plan) {
    _save(plan);
    if (plan.isActive) _applyMoment(plan);
  }

  void _save(TodaysPlan plan) {
    state = plan;
    unawaited(_store.setJson(kTodaysPlanKey, plan.toJson()));
  }

  // restore: bringing the plan back after a restart, not a new choice, so
  // it isn't counted as another use of its overrides.
  void _applyMoment(TodaysPlan plan, {bool restore = false}) {
    if (!ref.mounted) return;
    final o = plan.occasion;
    final overrides = ref.read(momentOverrideProvider.notifier);
    if (o != null) {
      final label = plan.label;
      overrides.applyPreset(
        label == null
            ? o.moment
            : Moment(
                id: o.moment.id,
                title: label,
                subtitle: o.moment.subtitle,
                areaId: o.moment.areaId,
                tags: o.moment.tags,
                bestTimeSlots: o.moment.bestTimeSlots,
                relevanceScore: o.moment.relevanceScore,
              ),
        restore: restore,
      );
    } else if (plan.customQuery != null) {
      overrides.applyCustomText(plan.customQuery!, timeSlot: ref.read(timeFilterProvider), restore: restore);
    }
  }
}

final todaysPlanProvider = NotifierProvider<TodaysPlanNotifier, TodaysPlan?>(TodaysPlanNotifier.new);

/// The vibe circle's radius, km: 2, 5 (default) or 10, remembered per device.
class VibeRadiusNotifier extends Notifier<double> {
  @override
  double build() {
    final saved = double.tryParse(ref.read(localStoreProvider).getString(kVibeRadiusKey) ?? '');
    return kVibeRadiusOptions.contains(saved) ? saved! : 5.0;
  }

  void set(double km) {
    if (!kVibeRadiusOptions.contains(km)) return;
    state = km;
    unawaited(ref.read(localStoreProvider).setString(kVibeRadiusKey, km.toString()));
  }
}

final vibeRadiusProvider = NotifierProvider<VibeRadiusNotifier, double>(VibeRadiusNotifier.new);

/// Where Discover's map is looking: the circle's centre when the device's
/// location isn't available.
class MapCenterNotifier extends Notifier<LatLngAt?> {
  @override
  LatLngAt? build() => null;

  void set(LatLngAt center) => state = center;
}

final mapCenterProvider = NotifierProvider<MapCenterNotifier, LatLngAt?>(MapCenterNotifier.new);

/// The match label on a card (spec section 8): 85+ Great match, 70–84
/// Good match, 55–69 Worth a look. Under 55 only shows as a Closest option
/// when fewer than [kMinShownMatches] cards would show.
enum MatchLabel {
  great('great_match'),
  good('good_match'),
  worthALook('worth_a_look'),
  closest('closest_option');

  const MatchLabel(this.id);

  /// The server's id for it (POST /api/v1/match `label`).
  final String id;

  static MatchLabel forPercent(int percent) => percent >= 85
      ? great
      : percent >= 70
          ? good
          : percent >= kWorthALookMin
              ? worthALook
              : closest;

  static MatchLabel? fromId(Object? id) => values.where((l) => l.id == id).firstOrNull;
}

/// Under this % a match only shows as a Closest option.
const kWorthALookMin = 55;

/// Fewer cards than this and the best under [kWorthALookMin] fill in.
const kMinShownMatches = 3;

/// At most this many reason chips on a card.
const kMaxMatchReasons = 3;

/// A spot inside the circle that fits today's plan.
class VibeMatch {
  final Place place;
  final int percent;
  final double distanceKm;
  final bool isBestDeal;
  final MatchLabel label;

  /// Why it matches, best first (at most [kMaxMatchReasons]).
  final List<String> reasons;

  VibeMatch({
    required this.place,
    required this.percent,
    required this.distanceKm,
    this.isBestDeal = false,
    MatchLabel? label,
    this.reasons = const [],
  }) : label = label ?? MatchLabel.forPercent(percent);

  VibeMatch copyWith({bool? isBestDeal}) => VibeMatch(
      place: place,
      percent: percent,
      distanceKm: distanceKm,
      isBestDeal: isBestDeal ?? this.isBestDeal,
      label: label,
      reasons: reasons);
}

/// Keeps the matches (sorted best first) worth showing: everything at
/// [kWorthALookMin] or more, topped up to [kMinShownMatches] with the best
/// of the rest as Closest options.
List<VibeMatch> shownMatches(List<VibeMatch> sorted) {
  final shown = [
    for (final m in sorted)
      if (m.percent >= kWorthALookMin) m,
  ];
  for (final m in sorted) {
    if (shown.length >= kMinShownMatches) break;
    if (m.percent < kWorthALookMin) shown.add(m);
  }
  return shown;
}

class VibeMatches {
  /// Null when there's no plan or no centre yet.
  final LatLngAt? center;

  /// Whether [center] is the traveller's own position (else the map's).
  final bool centerIsDevice;

  final double radiusKm;

  /// The ranked list: organic matches only, by match % then distance.
  final List<VibeMatch> matches;

  /// The plan's one sponsored slot, kept out of [matches] and always shown
  /// with a "Sponsored" label (build spec section 8, product scope 19.4).
  final VibeMatch? sponsored;

  const VibeMatches({
    this.center,
    this.centerIsDevice = false,
    required this.radiusKm,
    this.matches = const [],
    this.sponsored,
  });

  static const none = VibeMatches(radiusKm: 5);

  VibeMatch? get bestDeal => matches.where((m) => m.isBestDeal).firstOrNull;
}

/// Matches below this are left off the map and list.
const kVibeMinPercent = 40;

/// At most this many spots in the circle: cards, and pins for the same.
const kVibeMaxMatches = 10;

/// The ranked matches and the separate sponsored slot for a plan.
typedef VibeMatchSlots = ({List<VibeMatch> ranked, VibeMatch? sponsored});

/// Splits scored matches (already sorted by match %, then distance) into
/// the organic ranked list and one sponsored slot. Sponsorship never
/// changes a score or an organic position: sponsored spots are taken out
/// of the ranking, and the best-scoring one that still fits the plan
/// fills the labelled slot (a live profile boost first). The best deal is picked from the ranked list.
VibeMatchSlots splitSponsoredMatches(List<VibeMatch> sorted,
    {int maxRanked = kVibeMaxMatches, bool trim = true, DateTime? now}) {
  final organic = [for (final m in sorted) if (!m.place.isSponsored) m];
  final ranked = (trim ? shownMatches(organic) : organic).take(maxRanked).toList();
  final sponsoredMatches = sorted.where((m) => m.place.isSponsored);
  final sponsored = sponsoredMatches.where((m) => isBoosted(m.place, now: now)).firstOrNull ??
      sponsoredMatches.firstOrNull;
  if (!ranked.any((m) => m.isBestDeal)) {
    final bestDealIdx = ranked.indexWhere((m) => m.place.deal.active);
    if (bestDealIdx >= 0) ranked[bestDealIdx] = ranked[bestDealIdx].copyWith(isBestDeal: true);
  }
  return (ranked: ranked, sponsored: sponsored);
}

/// The spots within [radiusKm] of [center] that fit [occasion] (or the
/// [custom] moment), ranked by match % — organic spots only; see
/// [computeVibeMatchSlots] for the sponsored slot.
List<VibeMatch> computeVibeMatches({
  required Iterable<Place> places,
  required LatLngAt center,
  required double radiusKm,
  Occasion? occasion,
  Moment? custom,
  Set<String> refines = const {},
  String? timeSlot,
  UserProfile? profile,
  MatchingEngine engine = const MatchingEngine(),
}) =>
    computeVibeMatchSlots(
      places: places,
      center: center,
      radiusKm: radiusKm,
      occasion: occasion,
      custom: custom,
      refines: refines,
      timeSlot: timeSlot,
      profile: profile,
      engine: engine,
    ).ranked;

/// The spots within [radiusKm] of [center] that fit [occasion] (or the
/// [custom] moment), ranked by match %, plus the one sponsored spot that
/// fits, in its own slot. A spot fits when its category is one of the
/// occasion's, or it shares a tag with it; every refine chip in [refines]
/// must also hold. Scoring never looks at sponsorship.
VibeMatchSlots computeVibeMatchSlots({
  required Iterable<Place> places,
  required LatLngAt center,
  required double radiusKm,
  Occasion? occasion,
  Moment? custom,
  Set<String> refines = const {},
  String? timeSlot,
  UserProfile? profile,
  MatchingEngine engine = const MatchingEngine(),
}) {
  final moment = occasion?.moment ?? custom;
  if (moment == null || !center.lat.isFinite || !center.lng.isFinite) return (ranked: const <VibeMatch>[], sponsored: null);
  final momentTags = TagTaxonomyConfig.normalizeAll(moment.tags).toSet();
  final rawQuery = occasion == null ? moment.metadata['rawQuery'] : null;
  final customCategories = rawQuery is String ? categoriesForQuery(rawQuery) : const <String>{};
  final chips = [
    for (final c in occasion?.refines ?? const <RefineChip>[_openNow, _deals])
      if (refines.contains(c.id)) c,
  ];
  final context = TravelContext(lat: center.lat, lng: center.lng, timeSlot: timeSlot, maxRadiusKm: radiusKm);

  final out = <VibeMatch>[];
  for (final p in places) {
    if (!p.lat.isFinite || !p.lng.isFinite || (p.lat == 0 && p.lng == 0)) continue;
    final km = SriLankaAreas.distanceKm(center.lat, center.lng, p.lat, p.lng);
    if (km > radiusKm) continue;
    final tags = engine.tagsOf(p);
    final categoryHit = occasion != null
        ? occasion.categoryIds.contains(p.categoryId) || occasion.categoryIds.contains(p.type)
        : customCategories.contains(p.categoryId) || customCategories.contains(p.type);
    final tagHit = tags.any(momentTags.contains);
    if (!categoryHit && !tagHit) continue;
    if (!chips.every((c) => c.test(p, tags))) continue;
    // Score from where the traveller is, not wherever the fetch was sorted
    // from, so drop the place's own distance.
    final scored = engine.scorePlace(p, profile: profile, context: context, moment: moment);
    if (scored.filteredOut) continue;
    // A bar is a fit for drinks even when nobody tagged it: give a category
    // match the credit a tag match would have earned.
    final percent = (scored.matchPercent + (categoryHit && !tagHit ? 10 : 0)).clamp(0, 99);
    if (percent < kVibeMinPercent) continue;
    out.add(VibeMatch(
        place: p, percent: percent, distanceKm: km, reasons: scored.reasons.take(kMaxMatchReasons).toList()));
  }
  out.sort((a, b) {
    final byPct = b.percent.compareTo(a.percent);
    return byPct != 0 ? byPct : a.distanceKm.compareTo(b.distanceKm);
  });
  return splitSponsoredMatches(out);
}

/// The places a voice search found, kept for the request they answer so
/// the map shows the server's ranking for that plan. Not saved: after a
/// restart the plan's words are ranked on the device again.
class VoiceSearchResults {
  final String query;
  final List<VibeMatch> matches;
  const VoiceSearchResults({required this.query, required this.matches});
}

class VoiceSearchResultsNotifier extends Notifier<VoiceSearchResults?> {
  @override
  VoiceSearchResults? build() => null;

  void set(VoiceSearchResults? r) => state = r;
}

final voiceSearchResultsProvider =
    NotifierProvider<VoiceSearchResultsNotifier, VoiceSearchResults?>(VoiceSearchResultsNotifier.new);

const _kSlotWords = {
  'breakfast': MomentTimeSlots.morning,
  'brunch': MomentTimeSlots.morning,
  'morning': MomentTimeSlots.morning,
  'sunrise': MomentTimeSlots.morning,
  'lunch': MomentTimeSlots.afternoon,
  'afternoon': MomentTimeSlots.afternoon,
  'dinner': MomentTimeSlots.evening,
  'supper': MomentTimeSlots.evening,
  'evening': MomentTimeSlots.evening,
  'tonight': MomentTimeSlots.evening,
  'night': MomentTimeSlots.evening,
  'sunset': MomentTimeSlots.evening,
};

/// The Discover time switch (morning, afternoon, evening) a request names,
/// or null when it names none.
String? timeSlotForQuery(String query) {
  for (final w in queryWords(query)) {
    final slot = _kSlotWords[w];
    if (slot != null) return slot;
  }
  return null;
}

/// The server's matching engine (POST /api/v1/match, internal/matching).
const kMatchPath = '/api/v1/match';

/// The plan's occasions as the server's taxonomy names them.
const kServerOccasions = {
  'drinks_friends': 'occ_drinks',
  'dinner_date': 'occ_date_night',
  'family_dinner': 'occ_family_meal',
  'coffee_work': 'occ_work_cafe',
  'live_music': 'occ_live_music',
  'explore': 'occ_activity',
};

/// The Just-now profile changes a typed or spoken request made ("splurge
/// tonight", "4 of us", "vegan", "somewhere quiet"), while that override
/// lasts. Matching uses them for this request only; the saved profile stays
/// as it is.
typedef JustNowFields = ({int? budgetTier, String? company, String? dietary, String? energy});

const JustNowFields kNoJustNowFields = (budgetTier: null, company: null, dietary: null, energy: null);

/// [s]'s field changes if it still applies at [now], else none.
JustNowFields justNowFieldsOf(MomentOverrideState s, DateTime now) {
  if (s.fields.isEmpty || !s.isActiveAt(now)) return kNoJustNowFields;
  String? value(String key) => s.fields.where((f) => f.key == key).lastOrNull?.value;
  final tier = int.tryParse(value(OverrideKey.budgetTier) ?? '');
  final energy = value(OverrideKey.energy);
  return (
    budgetTier: tier != null && tier >= 1 && tier <= 4 ? tier : null,
    company: value(OverrideKey.company),
    dietary: value(OverrideKey.dietary),
    energy: energy == 'quiet' || energy == 'lively' ? energy : null,
  );
}

/// The active override's field changes. It rebuilds when the override
/// changes or its 3 hours run out (the notifier clears it then).
final justNowFieldsProvider = Provider<JustNowFields>(
    (ref) => justNowFieldsOf(ref.watch(momentOverrideProvider), ref.watch(overrideClockProvider)()));

/// The on-device ranking's profile with a Just-now budget applied (it only
/// knows three tiers: 1 budget, 2-3 mid-range, 4 luxury).
UserProfile withJustNowBudget(UserProfile p, JustNowFields f) => switch (f.budgetTier) {
      null => p,
      1 => p.copyWith(budgetTier: BudgetTier.budget),
      4 => p.copyWith(budgetTier: BudgetTier.luxury),
      _ => p.copyWith(budgetTier: BudgetTier.midRange),
    };

/// What to ask the server for. The centre is rounded to about 100 m so a
/// moving device doesn't send a request on every fix.
typedef ServerMatchQuery = ({String occasion, double lat, double lng, JustNowFields justNow});

/// The POST /api/v1/match body for [q].
Map<String, dynamic> serverMatchBody(ServerMatchQuery q) {
  final f = q.justNow;
  return {
    'lat': q.lat,
    'lng': q.lng,
    'occasion': q.occasion,
    'budgetTier': ?f.budgetTier,
    'company': ?f.company,
    if (f.dietary != null) 'dietary': [f.dietary],
    'energy': ?f.energy,
  };
}

final serverMatchQueryProvider = Provider<ServerMatchQuery?>((ref) {
  final plan = ref.watch(todaysPlanProvider);
  final occasion = kServerOccasions[plan?.occasion?.id];
  if (plan == null || !plan.isActive || occasion == null) return null;
  final device = ref.watch(devicePositionProvider).value;
  final deviceOk = device != null && device.$2 == DeviceLocationResult.granted;
  final center = deviceOk ? device.$1 : ref.watch(mapCenterProvider);
  if (center == null || !center.lat.isFinite || !center.lng.isFinite) return null;
  double round(double v) => (v * 1000).roundToDouble() / 1000;
  return (
    occasion: occasion,
    lat: round(center.lat),
    lng: round(center.lng),
    justNow: ref.watch(justNowFieldsProvider),
  );
});

/// The server's results as matches; throws on a malformed response.
List<VibeMatch> parseServerMatches(Object? body) {
  final results = (body as Map)['results'] as List;
  return [
    for (final r in results.cast<Map>())
      VibeMatch(
        place: Place.fromJson(Map<String, dynamic>.from(r['place'] as Map)),
        percent: (r['matchPercent'] as num).toInt(),
        distanceKm: (r['distanceKm'] as num).toDouble(),
        isBestDeal: r['deal'] != null,
        label: MatchLabel.fromId(r['label']),
        reasons: [
          for (final t in (r['reasonTexts'] as List? ?? const []).take(kMaxMatchReasons))
            if (t is String && t.isNotEmpty) t,
        ],
      ),
  ];
}

/// Saved server answers are used offline for this long.
const kServerMatchesMaxAge = Duration(days: 3);
const _kMaxCachedMatchQueries = 12;

String _matchCacheKey(ServerMatchQuery q) {
  final f = q.justNow;
  // Just-now changes give different matches, so they get their own entry.
  return '${q.occasion}|${q.lat}|${q.lng}|${f.budgetTier ?? ''}|${f.company ?? ''}|${f.dietary ?? ''}|${f.energy ?? ''}';
}

/// Keeps the server's answer to [q], so it can stand in offline.
Future<void> cacheServerMatches(LocalStore store, ServerMatchQuery q, Object? body, {DateTime? now}) async {
  if (body is! Map) return;
  final all = Map<String, dynamic>.from(store.getJson(StoreKeys.serverMatches) ?? const {});
  all[_matchCacheKey(q)] = {'at': (now ?? DateTime.now()).millisecondsSinceEpoch, 'body': body};
  if (all.length > _kMaxCachedMatchQueries) {
    int at(Object? v) => v is Map && v['at'] is num ? (v['at'] as num).toInt() : 0;
    final keys = all.keys.toList()..sort((a, b) => at(all[a]).compareTo(at(all[b])));
    for (final k in keys.take(all.length - _kMaxCachedMatchQueries)) {
      all.remove(k);
    }
  }
  try {
    await store.setJson(StoreKeys.serverMatches, all);
  } catch (_) {}
}

/// The saved server answer to [q] (no older than [kServerMatchesMaxAge]),
/// or null.
List<VibeMatch>? cachedServerMatches(LocalStore store, ServerMatchQuery q, {DateTime? now}) {
  final entry = store.getJson(StoreKeys.serverMatches)?[_matchCacheKey(q)];
  if (entry is! Map || entry['at'] is! num) return null;
  final age = (now ?? DateTime.now()).difference(DateTime.fromMillisecondsSinceEpoch((entry['at'] as num).toInt()));
  if (age > kServerMatchesMaxAge) return null;
  try {
    return parseServerMatches(entry['body']);
  } catch (_) {
    return null;
  }
}

/// Calls the server (and saves its answer for offline); overridable in
/// tests.
final matchFetcherProvider = Provider<Future<List<VibeMatch>> Function(ServerMatchQuery)>((ref) {
  final api = ref.watch(apiProvider);
  final store = ref.watch(localStoreProvider);
  return (q) async {
    final res = await api.dio.post(kMatchPath, data: serverMatchBody(q));
    final matches = parseServerMatches(res.data);
    unawaited(cacheServerMatches(store, q, res.data));
    return matches;
  };
});

/// The server's top matches for the plan; offline or on an error, its last
/// saved answer for the same plan and place. Null while loading, for a
/// typed plan (no occasion), or offline with nothing saved: only then does
/// the app rank the places it has with [computeVibeMatches].
final serverVibeMatchesProvider = FutureProvider<List<VibeMatch>?>((ref) async {
  final q = ref.watch(serverMatchQueryProvider);
  if (q == null) return null;
  try {
    return await ref.watch(matchFetcherProvider)(q);
  } catch (_) {
    return cachedServerMatches(ref.read(localStoreProvider), q);
  }
});

/// The server's matches with the plan's refine chips applied, and only the
/// first deal marked as the best one.
List<VibeMatch> refineServerMatches(List<VibeMatch> server, TodaysPlan plan,
    {MatchingEngine engine = const MatchingEngine()}) {
  final chips = [
    for (final c in refineChipsFor(plan))
      if (plan.refines.contains(c.id)) c,
  ];
  final out = <VibeMatch>[];
  var dealMarked = false;
  for (final m in server) {
    if (!chips.every((c) => c.test(m.place, engine.tagsOf(m.place)))) continue;
    final best = m.isBestDeal && !dealMarked;
    dealMarked = dealMarked || best;
    out.add(m.copyWith(isBestDeal: best));
  }
  return out;
}

/// Where today's plan centres its circle, and whether that is the traveller
/// themselves: the town the request named when they're not already in it,
/// else the device, else the map's centre.
(LatLngAt, bool)? planCenter({
  required TodaysPlan plan,
  required LatLngAt? device,
  required LatLngAt? mapCenter,
  required double radiusKm,
}) {
  final area = plan.area;
  if (area != null) {
    final inside = device != null &&
        SriLankaAreas.distanceKm(device.lat, device.lng, area.lat, area.lng) <= math.max(radiusKm, kNamedAreaNearKm);
    if (!inside) return ((lat: area.lat, lng: area.lng), false);
  }
  if (device != null) return (device, true);
  if (mapCenter != null) return (mapCenter, false);
  return null;
}

/// Inside this distance of a named town, the traveller counts as already
/// there and the circle stays on them.
const kNamedAreaNearKm = 8.0;

/// Today's matches inside the circle, for Discover and the travel alerts:
/// the server's when it answered, else ranked on the device.
final vibeMatchesProvider = Provider<VibeMatches>((ref) {
  final radiusKm = ref.watch(vibeRadiusProvider);
  final plan = ref.watch(todaysPlanProvider);
  if (plan == null || !plan.isActive) return VibeMatches(radiusKm: radiusKm);

  final device = ref.watch(devicePositionProvider).value;
  final placed = planCenter(
    plan: plan,
    device: device != null && device.$2 == DeviceLocationResult.granted ? device.$1 : null,
    mapCenter: ref.watch(mapCenterProvider),
    radiusKm: radiusKm,
  );
  if (placed == null) return VibeMatches(radiusKm: radiusKm);
  final (center, deviceOk) = placed;

  // A voice search's own results for this request: the server ranked them.
  final voice = ref.watch(voiceSearchResultsProvider);
  if (plan.occasion == null && voice != null && voice.query == plan.customQuery?.trim()) {
    final slots = splitSponsoredMatches(refineServerMatches(voice.matches, plan), trim: false);
    return VibeMatches(
      center: center,
      centerIsDevice: deviceOk,
      radiusKm: radiusKm,
      matches: slots.ranked,
      sponsored: slots.sponsored,
    );
  }

  final serverAsync = ref.watch(serverVibeMatchesProvider);
  // While the server is asked, its saved answer (if any) stands in, so the
  // device's own ranking only shows when there's nothing from the server.
  final pendingQuery = serverAsync.isLoading ? ref.watch(serverMatchQueryProvider) : null;
  final server = serverAsync.value ??
      (pendingQuery == null ? null : cachedServerMatches(ref.read(localStoreProvider), pendingQuery));
  if (server != null) {
    // The server ranks; sponsored spots still leave the ranked list for
    // their own labelled slot.
    final slots = splitSponsoredMatches(refineServerMatches(server, plan), trim: false);
    return VibeMatches(
      center: center,
      centerIsDevice: deviceOk,
      radiusKm: radiusKm,
      matches: slots.ranked,
      sponsored: slots.sponsored,
    );
  }

  final timeSlot = ref.watch(timeFilterProvider);
  final override = ref.watch(momentOverrideProvider);
  final slots = computeVibeMatchSlots(
    places: ref.watch(placesProvider),
    center: center,
    radiusKm: radiusKm,
    occasion: plan.occasion,
    custom: plan.occasion == null ? override.activeMoment : null,
    refines: plan.refines,
    timeSlot: timeSlot,
    profile: withJustNowBudget(
      userProfileFromPrefs(
        ref.watch(prefsProvider),
        me: ref.watch(meProvider),
        tagWeights: ref.watch(learnedTagWeightsProvider),
      ),
      ref.watch(justNowFieldsProvider),
    ),
  );
  return VibeMatches(
    center: center,
    centerIsDevice: deviceOk,
    radiusKm: radiusKm,
    matches: slots.ranked,
    sponsored: slots.sponsored,
  );
});

/// The refine chips Discover offers for a plan (a typed plan gets the
/// generic ones).
List<RefineChip> refineChipsFor(TodaysPlan plan) => plan.occasion?.refines ?? const [_openNow, _deals];

/// Asks Discover to put today's question now (the evening reminder was
/// tapped). Discover listens and opens the sheet on each change.
class PlanSheetRequestNotifier extends Notifier<int> {
  @override
  int build() => 0;

  void request() => state++;
}

final planSheetRequestProvider = NotifierProvider<PlanSheetRequestNotifier, int>(PlanSheetRequestNotifier.new);

/// While a plan is on, Discover shows only its matches unless this is set.
class VibeShowAllNotifier extends Notifier<bool> {
  @override
  bool build() => false;

  void toggle() => state = !state;
}

final vibeShowAllProvider = NotifierProvider<VibeShowAllNotifier, bool>(VibeShowAllNotifier.new);
