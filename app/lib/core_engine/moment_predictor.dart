// Core Engine 5/9: Moment prediction service.
//
// Predicts contextual Sri Lanka travel Moments from the traveller's
// UserProfile, TravelContext (location/area, time, weather, party, active intent),
// and optional MomentOverride.

import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../data/catalog/sri_lanka_areas.dart';
import '../data/catalog/tag_taxonomy.dart';
import '../data/models/core_engine_models.dart';
import '../data/models/models.dart';
import '../data/repositories/repositories.dart';
import 'post_visit_feedback.dart';

/// Canonical time-of-day slots used across Core Engine predictions and places.
abstract final class MomentTimeSlots {
  static const morning = 'morning';
  static const afternoon = 'afternoon';
  static const evening = 'evening';
  static const night = 'night';

  /// Resolves a canonical time slot from an explicit [timeSlot] string or [hour].
  static String resolve({String? timeSlot, int? hour}) {
    final norm = timeSlot?.trim().toLowerCase();
    switch (norm) {
      case morning:
      case afternoon:
      case evening:
      case night:
        return norm!;
    }
    final h = hour ?? DateTime.now().hour;
    if (h >= 5 && h < 12) return morning;
    if (h >= 12 && h < 17) return afternoon;
    if (h >= 17 && h < 21) return evening;
    return night;
  }

  /// Human-readable label for a canonical time slot.
  static String label(String slot) {
    switch (slot) {
      case morning:
        return 'Morning';
      case afternoon:
        return 'Afternoon';
      case evening:
        return 'Evening';
      case night:
        return 'Night';
      default:
        return 'Right now';
    }
  }
}

class _MomentTemplate {
  final String id;
  final String title;
  final String subtitle;
  final List<String> tags;
  final List<String> bestTimeSlots;
  final VendorModeType vendorMode;
  final int estimatedDurationMinutes;
  final bool isBookable;
  final bool indoorFriendly;
  final bool outdoorPreferred;
  final List<PartyType> idealParties;

  const _MomentTemplate({
    required this.id,
    required this.title,
    required this.subtitle,
    required this.tags,
    required this.bestTimeSlots,
    this.vendorMode = VendorModeType.walkIn,
    this.estimatedDurationMinutes = 90,
    this.isBookable = false,
    this.indoorFriendly = false,
    this.outdoorPreferred = false,
    this.idealParties = const [],
  });
}

/// Predicts ranked, context-aware [Moment]s for a traveller in Sri Lanka.
class MomentPredictor {
  final DateTime Function() _clock;

  MomentPredictor({DateTime Function()? clock}) : _clock = clock ?? DateTime.now;

  static const List<_MomentTemplate> _templates = [
    _MomentTemplate(
      id: 'dawn_surf',
      title: 'Dawn Patrol Surf',
      subtitle: 'Catch clean morning swells before the wind picks up',
      tags: ['surf', 'beach-lounging', 'healthy-bowls'],
      bestTimeSlots: [MomentTimeSlots.morning],
      vendorMode: VendorModeType.rental,
      estimatedDurationMinutes: 120,
      outdoorPreferred: true,
      idealParties: [PartyType.solo, PartyType.friends],
    ),
    _MomentTemplate(
      id: 'specialty_coffee_work',
      title: 'Coffee & Deep Work',
      subtitle: 'Fast Wi-Fi, specialty espresso, and a calm corner',
      tags: ['cafe', 'coworking', 'quiet', 'digital-nomad'],
      bestTimeSlots: [MomentTimeSlots.morning, MomentTimeSlots.afternoon],
      vendorMode: VendorModeType.walkIn,
      estimatedDurationMinutes: 150,
      indoorFriendly: true,
      idealParties: [PartyType.solo, PartyType.couple],
    ),
    _MomentTemplate(
      id: 'heritage_walk',
      title: 'Heritage & Temple Walk',
      subtitle: 'Explore historic architecture while the light is soft',
      tags: ['heritage-temple', 'architecture', 'photography', 'walkable'],
      bestTimeSlots: [MomentTimeSlots.morning, MomentTimeSlots.afternoon],
      vendorMode: VendorModeType.walkIn,
      estimatedDurationMinutes: 90,
      outdoorPreferred: true,
      idealParties: [PartyType.solo, PartyType.couple, PartyType.family],
    ),
    _MomentTemplate(
      id: 'local_rice_curry',
      title: 'Authentic Rice & Curry',
      subtitle: 'Freshly cooked Sri Lankan clay-pot lunch nearby',
      tags: ['local-food', 'rice-and-curry', 'budget'],
      bestTimeSlots: [MomentTimeSlots.afternoon],
      vendorMode: VendorModeType.walkIn,
      estimatedDurationMinutes: 60,
      indoorFriendly: true,
      idealParties: [PartyType.solo, PartyType.couple, PartyType.friends, PartyType.family],
    ),
    _MomentTemplate(
      id: 'rainy_day_wellness',
      title: 'Rainy Day Tea & Spa',
      subtitle: 'Stay dry with Ceylon tea, Ayurveda, or a cozy lounge',
      tags: ['ayurveda-wellness', 'tea-experience', 'quiet', 'cafe'],
      bestTimeSlots: [MomentTimeSlots.morning, MomentTimeSlots.afternoon, MomentTimeSlots.evening],
      vendorMode: VendorModeType.sessionBooking,
      estimatedDurationMinutes: 90,
      isBookable: true,
      indoorFriendly: true,
      idealParties: [PartyType.solo, PartyType.couple],
    ),
    _MomentTemplate(
      id: 'golden_hour_sunset',
      title: 'Golden Hour Sunset',
      subtitle: 'Ocean breeze, coastal views, and sundowner drinks',
      tags: ['sunset', 'beach-lounging', 'scenic-viewpoint', 'romantic'],
      bestTimeSlots: [MomentTimeSlots.evening],
      vendorMode: VendorModeType.walkIn,
      estimatedDurationMinutes: 90,
      outdoorPreferred: true,
      idealParties: [PartyType.couple, PartyType.friends, PartyType.solo],
    ),
    _MomentTemplate(
      id: 'seafood_dinner',
      title: 'Coastal Seafood Dinner',
      subtitle: 'Grilled catch of the day in a relaxed evening setting',
      tags: ['seafood', 'sunset', 'romantic'],
      bestTimeSlots: [MomentTimeSlots.evening, MomentTimeSlots.night],
      vendorMode: VendorModeType.reservation,
      estimatedDurationMinutes: 90,
      isBookable: true,
      indoorFriendly: true,
      idealParties: [PartyType.couple, PartyType.friends, PartyType.family],
    ),
    _MomentTemplate(
      id: 'nightlife_music',
      title: 'Live Music & Nightlife',
      subtitle: 'Social beach bars, acoustic sets, and late-night vibes',
      tags: ['nightlife', 'social', 'live-music'],
      bestTimeSlots: [MomentTimeSlots.night, MomentTimeSlots.evening],
      vendorMode: VendorModeType.walkIn,
      estimatedDurationMinutes: 120,
      indoorFriendly: true,
      idealParties: [PartyType.friends, PartyType.solo],
    ),
    _MomentTemplate(
      id: 'wildlife_safari',
      title: 'Wildlife & Nature Safari',
      subtitle: 'Spot leopards, elephants, and birds in peak hours',
      tags: ['safari', 'eco-friendly', 'photography'],
      bestTimeSlots: [MomentTimeSlots.morning, MomentTimeSlots.afternoon],
      vendorMode: VendorModeType.experience,
      estimatedDurationMinutes: 240,
      isBookable: true,
      outdoorPreferred: true,
      idealParties: [PartyType.couple, PartyType.family, PartyType.friends],
    ),
  ];

  /// Predicts a ranked list of [Moment]s for the given context and profile.
  List<Moment> predict({
    UserProfile? profile,
    TravelContext? context,
    int limit = 4,
  }) {
    final now = context?.timestamp ?? _clock();
    final timeSlot = MomentTimeSlots.resolve(timeSlot: context?.timeSlot, hour: now.hour);
    final area = _resolveArea(context);
    final areaId = area?.id ?? context?.currentAreaId ?? 'island';
    final areaName = area?.name;

    final isRainy = _isRainyWeather(context?.weatherCondition);
    final isClear = _isClearWeather(context?.weatherCondition);

    final preferredTags = TagTaxonomyConfig.normalizeAll([
      ...?profile?.preferredTags,
      ...?profile?.travelStyles,
    ]).toSet();
    final avoidedTags = TagTaxonomyConfig.normalizeAll(profile?.avoidedTags ?? const []).toSet();
    final intentTags = TagTaxonomyConfig.normalizeAll(context?.activeIntentTags ?? const []).toSet();
    final areaTags = TagTaxonomyConfig.normalizeAll(area?.signatureTags ?? const []).toSet();

    final scored = <({Moment moment, double score})>[];

    for (final tpl in _templates) {
      final normTags = TagTaxonomyConfig.normalizeAll(tpl.tags);
      if (normTags.any(avoidedTags.contains)) {
        continue;
      }

      double score = 0.25; // baseline

      // Time-of-day alignment (strongest contextual signal)
      if (tpl.bestTimeSlots.contains(timeSlot)) {
        score += tpl.bestTimeSlots.first == timeSlot ? 0.32 : 0.22;
      } else {
        score -= 0.12;
      }

      // Weather alignment
      if (isRainy) {
        if (tpl.indoorFriendly) score += 0.25;
        if (tpl.outdoorPreferred) score -= 0.25;
      } else if (isClear && tpl.outdoorPreferred) {
        score += 0.12;
      }

      // Active intent tags (from user override or quick filter)
      if (intentTags.isNotEmpty) {
        final intentMatches = normTags.where(intentTags.contains).length;
        score += intentMatches * 0.28;
      }

      // Profile preference + learned tagWeights
      for (final tag in normTags) {
        if (preferredTags.contains(tag)) score += 0.12;
        final weight = profile?.tagWeights[tag] ?? 0.0;
        score += weight * 0.10;
      }

      // Area signature tags
      final areaMatches = normTags.where(areaTags.contains).length;
      score += areaMatches * 0.08;

      // Party type fit
      if (context != null && tpl.idealParties.contains(context.partyType)) {
        score += 0.08;
      }

      final clamped = score.clamp(0.05, 1.0);
      final subtitle = areaName != null ? '${tpl.subtitle} · $areaName' : tpl.subtitle;

      scored.add((
        score: clamped,
        moment: Moment(
          id: tpl.id,
          title: tpl.title,
          subtitle: subtitle,
          areaId: areaId,
          tags: normTags,
          bestTimeSlots: tpl.bestTimeSlots,
          vendorMode: tpl.vendorMode,
          lat: context?.lat ?? area?.lat,
          lng: context?.lng ?? area?.lng,
          estimatedDurationMinutes: tpl.estimatedDurationMinutes,
          relevanceScore: double.parse(clamped.toStringAsFixed(3)),
          isBookable: tpl.isBookable,
          metadata: {
            'timeSlot': timeSlot,
            if (areaName != null) 'areaName': areaName,
            if (context?.weatherCondition != null) 'weather': context!.weatherCondition,
          },
        ),
      ));
    }

    scored.sort((a, b) => b.score.compareTo(a.score));

    // Fallback if all templates were excluded by avoidedTags.
    if (scored.isEmpty) {
      return [
        Moment(
          id: 'explore_nearby',
          title: 'Explore Nearby',
          subtitle: areaName != null ? 'Curated spots around $areaName' : 'Curated spots nearby',
          areaId: areaId,
          tags: const ['walkable'],
          bestTimeSlots: [timeSlot],
          lat: context?.lat ?? area?.lat,
          lng: context?.lng ?? area?.lng,
          relevanceScore: 0.5,
          metadata: {'timeSlot': timeSlot},
        ),
      ];
    }

    return scored.take(limit.clamp(1, scored.length)).map((e) => e.moment).toList(growable: false);
  }

  /// Returns the single top predicted [Moment] for the current context.
  Moment predictPrimary({
    UserProfile? profile,
    TravelContext? context,
  }) {
    return predict(profile: profile, context: context, limit: 1).first;
  }

  SriLankaArea? _resolveArea(TravelContext? context) {
    if (context == null) return null;
    if (context.currentAreaId != null && context.currentAreaId!.isNotEmpty) {
      final byId = SriLankaAreas.resolve(context.currentAreaId!);
      if (byId != null) return byId;
    }
    if (context.lat != null && context.lng != null) {
      return SriLankaAreas.nearest(context.lat!, context.lng!);
    }
    return null;
  }

  bool _isRainyWeather(String? condition) {
    if (condition == null) return false;
    final lower = condition.toLowerCase();
    return lower.contains('rain') ||
        lower.contains('storm') ||
        lower.contains('thunder') ||
        lower.contains('drizzle') ||
        lower.contains('shower');
  }

  bool _isClearWeather(String? condition) {
    if (condition == null) return false;
    final lower = condition.toLowerCase();
    return lower.contains('sun') || lower.contains('clear') || lower.contains('fair');
  }
}

/// Converts legacy [UserPrefs] + [me] map into a Core Engine [UserProfile].
/// [tagWeights] are the taste weights learned from post-visit feedback.
UserProfile userProfileFromPrefs(
  UserPrefs? prefs, {
  Map<String, dynamic>? me,
  Map<String, double> tagWeights = const {},
}) {
  return UserProfile(
    id: (me?['id'] as String?) ?? 'local_user',
    displayName: (me?['name'] as String?) ?? 'Traveller',
    travelStyles: prefs?.styles ?? const [],
    preferredTags: TagTaxonomyConfig.normalizeAll([
      ...?prefs?.styles,
      ...?prefs?.interests,
    ]),
    tagWeights: tagWeights,
  );
}

final momentPredictorProvider = Provider<MomentPredictor>((ref) => MomentPredictor());

/// Reactive list of predicted [Moment]s for the current user, time, and weather.
final predictedMomentsProvider = Provider<List<Moment>>((ref) {
  final predictor = ref.watch(momentPredictorProvider);
  final prefs = ref.watch(prefsProvider);
  final me = ref.watch(meProvider);
  final timeSlot = ref.watch(timeFilterProvider);
  final weather = ref.watch(currentWeatherProvider).value ?? ref.watch(cachedWeatherProvider);

  final profile = userProfileFromPrefs(prefs, me: me, tagWeights: ref.watch(learnedTagWeightsProvider));
  final context = TravelContext(
    timeSlot: timeSlot,
    weatherCondition: weather?.now.conditionLabel,
  );
  return predictor.predict(profile: profile, context: context, limit: 4);
});
