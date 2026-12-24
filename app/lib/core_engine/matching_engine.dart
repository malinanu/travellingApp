// Core Engine 6/9: Matching Engine.
//
// Filters and scores Place candidates against UserProfile, TravelContext,
// and the active Moment, returning a match percentage (0-100), label, and
// human-readable reasons.

import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../data/catalog/sri_lanka_areas.dart';
import '../data/catalog/tag_taxonomy.dart';
import '../data/models/core_engine_models.dart';
import '../data/models/models.dart';
import 'moment_predictor.dart';
import 'package:spotto/core/brand.g.dart';

/// Optional hard-filter criteria applied before/during matching.
class MatchingFilter {
  final bool onlyOpenNow;
  final double? maxDistanceKm;
  final List<String> requiredTags;
  final List<String> excludedTags;
  final BudgetTier? budgetTier;
  final double? minRating;
  final String? areaId;

  const MatchingFilter({
    this.onlyOpenNow = false,
    this.maxDistanceKm,
    this.requiredTags = const [],
    this.excludedTags = const [],
    this.budgetTier,
    this.minRating,
    this.areaId,
  });
}

/// Output of scoring a [Place] with [MatchingEngine].
class MatchResult {
  final Place place;
  final int matchPercent;
  final double score;
  final String label;
  final List<String> reasons;
  final bool filteredOut;
  final String? filterReason;

  const MatchResult({
    required this.place,
    required this.matchPercent,
    required this.score,
    required this.label,
    required this.reasons,
    this.filteredOut = false,
    this.filterReason,
  });
}

/// Scores and ranks [Place]s for a traveller's profile, context, and active [Moment].
class MatchingEngine {
  const MatchingEngine();

  /// Scores a single [place] against [profile], [context], [moment], and [filter].
  MatchResult scorePlace(
    Place place, {
    UserProfile? profile,
    TravelContext? context,
    Moment? moment,
    MatchingFilter? filter,
  }) {
    final placeTags = _extractPlaceTags(place);

    // 1. Hard filters
    final avoidedTags = TagTaxonomyConfig.normalizeAll([
      ...?profile?.avoidedTags,
      ...?filter?.excludedTags,
    ]).toSet();
    final hitAvoided = placeTags.where(avoidedTags.contains).toList();
    if (hitAvoided.isNotEmpty) {
      final tagLabel = TagTaxonomyConfig.resolve(hitAvoided.first)?.label ?? hitAvoided.first;
      return MatchResult(
        place: place,
        matchPercent: 0,
        score: 0.0,
        label: 'Filtered',
        reasons: ['Excluded due to $tagLabel'],
        filteredOut: true,
        filterReason: 'Matches avoided tag: $tagLabel',
      );
    }

    if (filter?.onlyOpenNow == true && !place.openNow) {
      return MatchResult(
        place: place,
        matchPercent: 0,
        score: 0.0,
        label: 'Filtered',
        reasons: const ['Currently closed'],
        filteredOut: true,
        filterReason: 'Closed right now',
      );
    }

    if (filter?.minRating != null && place.rating < filter!.minRating!) {
      return MatchResult(
        place: place,
        matchPercent: 0,
        score: 0.0,
        label: 'Filtered',
        reasons: ['Below ${filter.minRating!.toStringAsFixed(1)}★ minimum'],
        filteredOut: true,
        filterReason: 'Below minimum rating',
      );
    }

    final resolvedDistKm = _resolveDistanceKm(place, context);
    final maxDist = filter?.maxDistanceKm ?? context?.maxRadiusKm;
    if (maxDist != null && resolvedDistKm != null && resolvedDistKm > maxDist) {
      return MatchResult(
        place: place,
        matchPercent: 0,
        score: 0.0,
        label: 'Filtered',
        reasons: ['Outside ${maxDist.toStringAsFixed(0)} km radius'],
        filteredOut: true,
        filterReason: 'Beyond distance limit',
      );
    }

    if (filter != null && filter.requiredTags.isNotEmpty) {
      final reqNorm = TagTaxonomyConfig.normalizeAll(filter.requiredTags);
      final missing = reqNorm.any((t) => !placeTags.contains(t));
      if (missing) {
        return MatchResult(
          place: place,
          matchPercent: 0,
          score: 0.0,
          label: 'Filtered',
          reasons: const ['Missing required filter tags'],
          filteredOut: true,
          filterReason: 'Missing required tags',
        );
      }
    }

    if (filter?.areaId != null && filter!.areaId!.isNotEmpty) {
      final targetArea = SriLankaAreas.resolve(filter.areaId!);
      final placeRegion = place.regionId.toLowerCase();
      final matchesRegion = placeRegion == filter.areaId!.toLowerCase() ||
          (targetArea != null && placeRegion == targetArea.id.toLowerCase());
      if (!matchesRegion && resolvedDistKm != null && targetArea != null) {
        final areaDist = SriLankaAreas.distanceKm(place.lat, place.lng, targetArea.lat, targetArea.lng);
        if (areaDist > targetArea.radiusKm) {
          return MatchResult(
            place: place,
            matchPercent: 0,
            score: 0.0,
            label: 'Filtered',
            reasons: ['Outside ${targetArea.name}'],
            filteredOut: true,
            filterReason: 'Outside selected area',
          );
        }
      } else if (!matchesRegion && (place.lat == 0 && place.lng == 0)) {
        return MatchResult(
          place: place,
          matchPercent: 0,
          score: 0.0,
          label: 'Filtered',
          reasons: const ['Outside selected area'],
          filteredOut: true,
          filterReason: 'Outside selected area',
        );
      }
    }

    // 2. Weighted scoring components (sum of weights = 1.0)
    final weightedReasons = <({double weight, String text})>[];

    // A. Moment + active intent tag overlap (0.35)
    final targetMomentTags = TagTaxonomyConfig.normalizeAll([
      ...?moment?.tags,
      ...?context?.activeIntentTags,
    ]).toSet();
    double momentScore = 0.5;
    if (targetMomentTags.isNotEmpty) {
      final matchedMomentTags = placeTags.where(targetMomentTags.contains).toList();
      final ratio = matchedMomentTags.length / targetMomentTags.length.clamp(1, 3);
      momentScore = (0.2 + ratio * 0.8).clamp(0.0, 1.0);
      if (matchedMomentTags.isNotEmpty) {
        final labels = matchedMomentTags
            .take(2)
            .map((id) => TagTaxonomyConfig.resolve(id)?.label ?? id)
            .join(' & ');
        weightedReasons.add((
          weight: 0.35 * momentScore,
          text: moment != null ? 'Fits ${moment.title} ($labels)' : 'Matches $labels',
        ));
      }
    }

    // B. UserProfile preference + tagWeights alignment (0.25)
    final profileTags = TagTaxonomyConfig.normalizeAll([
      ...?profile?.preferredTags,
      ...?profile?.travelStyles,
    ]).toSet();
    double profileScore = 0.55;
    if (profileTags.isNotEmpty || (profile?.tagWeights.isNotEmpty ?? false)) {
      final matchedProfileTags = placeTags.where(profileTags.contains).toList();
      double weightBoost = 0.0;
      for (final tag in placeTags) {
        weightBoost += profile?.tagWeights[tag] ?? 0.0;
      }
      final overlapRatio = profileTags.isEmpty
          ? 0.0
          : matchedProfileTags.length / profileTags.length.clamp(1, 3);
      profileScore = (0.25 + overlapRatio * 0.65 + weightBoost * 0.15).clamp(0.0, 1.0);
      if (matchedProfileTags.isNotEmpty) {
        final labels = matchedProfileTags
            .take(2)
            .map((id) => TagTaxonomyConfig.resolve(id)?.label ?? id)
            .join(' & ');
        weightedReasons.add((
          weight: 0.25 * profileScore,
          text: 'Matches your $labels taste',
        ));
      }
    }

    // C. Time-of-day & Open Now fit (0.15)
    final activeTimeSlot = MomentTimeSlots.resolve(
      timeSlot: context?.timeSlot ??
          (moment != null && moment.bestTimeSlots.isNotEmpty ? moment.bestTimeSlots.first : null),
      hour: context?.timestamp?.hour,
    );
    double timeScore = 0.5;
    if (place.bestTimes.any((t) => t.toLowerCase() == activeTimeSlot)) {
      timeScore += 0.35;
      weightedReasons.add((
        weight: 0.14,
        text: 'Ideal for ${MomentTimeSlots.label(activeTimeSlot).toLowerCase()}',
      ));
    }
    if (place.openNow) {
      timeScore += 0.15;
      weightedReasons.add((weight: 0.10, text: 'Open now'));
    } else {
      timeScore -= 0.25;
    }
    timeScore = timeScore.clamp(0.0, 1.0);

    // D. Budget tier alignment (0.10)
    final targetBudget = filter?.budgetTier ?? profile?.budgetTier;
    final budgetScore = _scoreBudget(place, targetBudget);
    if (targetBudget != null && budgetScore >= 0.85) {
      weightedReasons.add((
        weight: 0.09,
        text: 'Fits your ${_budgetLabel(targetBudget)} budget',
      ));
    }

    // E. Weather, proximity, and quality signal (0.15)
    double contextQualityScore = 0.5;
    if (place.rating >= 4.5) {
      contextQualityScore += 0.25;
      weightedReasons.add((
        weight: 0.11,
        text: 'Highly rated (${place.rating.toStringAsFixed(1)}★)',
      ));
    } else if (place.rating >= 4.0) {
      contextQualityScore += 0.12;
    }

    final weather = context?.weatherCondition?.toLowerCase() ?? '';
    if (weather.contains('rain') || weather.contains('storm')) {
      if (place.indoor) {
        contextQualityScore += 0.2;
        weightedReasons.add((weight: 0.12, text: 'Indoor-friendly for the rain'));
      } else {
        contextQualityScore -= 0.2;
      }
    } else if ((weather.contains('sun') || weather.contains('clear')) && place.seaView) {
      contextQualityScore += 0.15;
      weightedReasons.add((weight: 0.09, text: 'Great ocean view in clear weather'));
    }

    if (resolvedDistKm != null) {
      if (resolvedDistKm <= 2.0) {
        contextQualityScore += 0.15;
        weightedReasons.add((
          weight: 0.11,
          text: '${resolvedDistKm.toStringAsFixed(1)} km away',
        ));
      } else if (resolvedDistKm <= 8.0) {
        contextQualityScore += 0.05;
      } else {
        contextQualityScore -= 0.1;
      }
    }
    contextQualityScore = contextQualityScore.clamp(0.0, 1.0);

    final totalScore = (momentScore * 0.35 +
            profileScore * 0.25 +
            timeScore * 0.15 +
            budgetScore * 0.10 +
            contextQualityScore * 0.15)
        .clamp(0.0, 1.0);

    final matchPercent = (totalScore * 100).round().clamp(0, 100);
    final label = labelForPercent(matchPercent);

    weightedReasons.sort((a, b) => b.weight.compareTo(a.weight));
    final reasons = <String>[];
    final seen = <String>{};
    for (final r in weightedReasons) {
      if (seen.add(r.text)) {
        reasons.add(r.text);
        if (reasons.length >= 4) break;
      }
    }
    if (reasons.isEmpty) {
      reasons.add(place.region.isNotEmpty ? 'Popular spot in ${place.region}' : 'Curated $kBrandName pick');
    }

    return MatchResult(
      place: place,
      matchPercent: matchPercent,
      score: totalScore,
      label: label,
      reasons: List<String>.unmodifiable(reasons),
    );
  }

  /// Scores and sorts [places] from highest to lowest match score.
  List<MatchResult> rankPlaces(
    Iterable<Place> places, {
    UserProfile? profile,
    TravelContext? context,
    Moment? moment,
    MatchingFilter? filter,
    bool includeFiltered = false,
  }) {
    final results = <MatchResult>[];
    for (final place in places) {
      final scored = scorePlace(
        place,
        profile: profile,
        context: context,
        moment: moment,
        filter: filter,
      );
      if (!scored.filteredOut || includeFiltered) {
        results.add(scored);
      }
    }
    results.sort((a, b) {
      if (a.filteredOut != b.filteredOut) {
        return a.filteredOut ? 1 : -1;
      }
      final byScore = b.score.compareTo(a.score);
      if (byScore != 0) return byScore;
      final byRating = b.place.rating.compareTo(a.place.rating);
      if (byRating != 0) return byRating;
      return b.place.reviews.compareTo(a.place.reviews);
    });
    return results;
  }

  /// Maps a 0-100 match percentage to the spec's match label (section 8):
  /// under 55 is only ever shown as a Closest option.
  static String labelForPercent(int percent) {
    if (percent >= 85) return 'Great match';
    if (percent >= 70) return 'Good match';
    if (percent >= 55) return 'Worth a look';
    return 'Closest option';
  }

  /// The canonical taxonomy tags a place carries: its own tags and styles,
  /// its category (with the hints below), strong Wi-Fi and a sea view.
  Set<String> tagsOf(Place place) => _extractPlaceTags(place);

  Set<String> _extractPlaceTags(Place place) {
    final raw = <String>[
      ...place.tags,
      ...place.styles,
      if (place.categoryId.isNotEmpty) place.categoryId,
      if (place.type.isNotEmpty) place.type,
      ...?_categoryTagHints[place.categoryId],
      ...?_categoryTagHints[place.type],
      if (place.wifi.score >= 3.0) 'coworking',
      if (place.seaView) 'beach-lounging',
    ];
    return TagTaxonomyConfig.normalizeAll(raw).toSet();
  }

  /// Vendor-category ids (plural, e.g. "bars") that the taxonomy's aliases
  /// don't cover, mapped onto the tags they imply.
  static const Map<String, List<String>> _categoryTagHints = {
    'bars': ['craft-cocktails', 'nightlife'],
    'bar-tours': ['craft-cocktails', 'nightlife', 'social'],
    'museums': ['heritage-temple'],
    'city-tours': ['heritage-temple'],
    'parks': ['chill'],
  };

  double? _resolveDistanceKm(Place place, TravelContext? context) {
    if (place.distanceKm != null) return place.distanceKm;
    if (context?.lat != null && context?.lng != null && (place.lat != 0 || place.lng != 0)) {
      return SriLankaAreas.distanceKm(context!.lat!, context.lng!, place.lat, place.lng);
    }
    return null;
  }

  double _scoreBudget(Place place, BudgetTier? target) {
    if (target == null) return 0.7;
    final tier = _inferPlaceBudget(place);
    if (tier == null) return 0.65;
    if (tier == target) return 1.0;
    if ((tier.index - target.index).abs() == 1) return 0.55;
    return 0.2;
  }

  BudgetTier? _inferPlaceBudget(Place place) {
    final pl = place.priceLevel.trim();
    if (pl == r'$' || pl.toLowerCase() == 'budget') return BudgetTier.budget;
    if (pl == r'$$' || pl.toLowerCase() == 'mid_range') return BudgetTier.midRange;
    if (pl == r'$$$' || pl == r'$$$$' || pl.toLowerCase() == 'luxury') return BudgetTier.luxury;
    if (place.cost > 0) {
      if (place.cost <= 2500) return BudgetTier.budget;
      if (place.cost <= 8000) return BudgetTier.midRange;
      return BudgetTier.luxury;
    }
    return null;
  }

  String _budgetLabel(BudgetTier tier) {
    switch (tier) {
      case BudgetTier.budget:
        return 'budget';
      case BudgetTier.midRange:
        return 'mid-range';
      case BudgetTier.luxury:
        return 'luxury';
    }
  }
}

final matchingEngineProvider = Provider<MatchingEngine>((ref) => const MatchingEngine());
