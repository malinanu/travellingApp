// Immutable Core Engine data models with JSON serialization:
// UserProfile, TravelContext, Moment, and VendorMode.

import 'dart:collection';

bool _listEquals<T>(List<T> a, List<T> b) {
  if (identical(a, b)) return true;
  if (a.length != b.length) return false;
  for (var i = 0; i < a.length; i++) {
    if (a[i] != b[i]) return false;
  }
  return true;
}

bool _mapEquals<K, V>(Map<K, V> a, Map<K, V> b) {
  if (identical(a, b)) return true;
  if (a.length != b.length) return false;
  for (final entry in a.entries) {
    if (!b.containsKey(entry.key) || b[entry.key] != entry.value) {
      return false;
    }
  }
  return true;
}

List<String> _parseStringList(dynamic raw) {
  if (raw is List) {
    return List<String>.unmodifiable(raw.whereType<String>());
  }
  if (raw is String && raw.isNotEmpty) {
    return List<String>.unmodifiable([raw]);
  }
  return const [];
}

Map<String, double> _parseDoubleMap(dynamic raw) {
  if (raw is Map) {
    final result = <String, double>{};
    for (final entry in raw.entries) {
      final key = entry.key?.toString();
      final value = entry.value;
      if (key != null && value is num) {
        result[key] = value.toDouble();
      }
    }
    return UnmodifiableMapView(result);
  }
  return const {};
}

Map<String, dynamic> _parseDynamicMap(dynamic raw) {
  if (raw is Map) {
    return UnmodifiableMapView(
      Map<String, dynamic>.fromEntries(
        raw.entries.map((e) => MapEntry(e.key.toString(), e.value)),
      ),
    );
  }
  return const {};
}

/// Traveller spending preference tier.
enum BudgetTier {
  budget('budget'),
  midRange('mid_range'),
  luxury('luxury');

  final String wireName;
  const BudgetTier(this.wireName);

  static BudgetTier fromWireName(String? value) {
    final norm = value?.trim().toLowerCase();
    for (final tier in BudgetTier.values) {
      if (tier.wireName == norm || tier.name.toLowerCase() == norm) {
        return tier;
      }
    }
    return BudgetTier.midRange;
  }
}

/// Traveller daily itinerary pace preference.
enum PacePreference {
  relaxed('relaxed'),
  balanced('balanced'),
  packed('packed');

  final String wireName;
  const PacePreference(this.wireName);

  static PacePreference fromWireName(String? value) {
    final norm = value?.trim().toLowerCase();
    for (final pace in PacePreference.values) {
      if (pace.wireName == norm || pace.name.toLowerCase() == norm) {
        return pace;
      }
    }
    return PacePreference.balanced;
  }
}

/// Who the traveller is currently travelling with.
enum PartyType {
  solo('solo'),
  couple('couple'),
  friends('friends'),
  family('family');

  final String wireName;
  const PartyType(this.wireName);

  static PartyType fromWireName(String? value) {
    final norm = value?.trim().toLowerCase();
    for (final party in PartyType.values) {
      if (party.wireName == norm || party.name.toLowerCase() == norm) {
        return party;
      }
    }
    return PartyType.solo;
  }
}

/// How a vendor or place can be engaged/booked by a traveller.
enum VendorModeType {
  walkIn('walk_in', 'Walk-in'),
  reservation('reservation', 'Table / Spot Reservation'),
  sessionBooking('session_booking', 'Session Booking'),
  stayBooking('stay_booking', 'Stay Booking'),
  rental('rental', 'Rental'),
  delivery('delivery', 'Delivery / Takeout'),
  experience('experience', 'Guided Experience');

  final String wireName;
  final String label;
  const VendorModeType(this.wireName, this.label);

  static VendorModeType fromWireName(String? value) {
    final norm = value?.trim().toLowerCase();
    for (final mode in VendorModeType.values) {
      if (mode.wireName == norm || mode.name.toLowerCase() == norm) {
        return mode;
      }
    }
    return VendorModeType.walkIn;
  }
}

/// Persistent traveller profile used by the Core Engine for personalization.
class UserProfile {
  final String id;
  final String displayName;
  final String? homeCountry;
  final List<String> travelStyles;
  final List<String> preferredTags;
  final List<String> avoidedTags;
  final BudgetTier budgetTier;
  final PacePreference pace;
  final Map<String, double> tagWeights;
  final DateTime? updatedAt;

  UserProfile({
    required this.id,
    required this.displayName,
    this.homeCountry,
    List<String> travelStyles = const [],
    List<String> preferredTags = const [],
    List<String> avoidedTags = const [],
    this.budgetTier = BudgetTier.midRange,
    this.pace = PacePreference.balanced,
    Map<String, double> tagWeights = const {},
    this.updatedAt,
  })  : travelStyles = List<String>.unmodifiable(travelStyles),
        preferredTags = List<String>.unmodifiable(preferredTags),
        avoidedTags = List<String>.unmodifiable(avoidedTags),
        tagWeights = UnmodifiableMapView(Map<String, double>.from(tagWeights));

  factory UserProfile.fromJson(Map<String, dynamic> json) {
    return UserProfile(
      id: json['id'] as String? ?? '',
      displayName: json['displayName'] as String? ?? '',
      homeCountry: json['homeCountry'] as String?,
      travelStyles: _parseStringList(json['travelStyles']),
      preferredTags: _parseStringList(json['preferredTags']),
      avoidedTags: _parseStringList(json['avoidedTags']),
      budgetTier: BudgetTier.fromWireName(json['budgetTier'] as String?),
      pace: PacePreference.fromWireName(json['pace'] as String?),
      tagWeights: _parseDoubleMap(json['tagWeights']),
      updatedAt: json['updatedAt'] is String
          ? DateTime.tryParse(json['updatedAt'] as String)
          : null,
    );
  }

  Map<String, dynamic> toJson() => {
        'id': id,
        'displayName': displayName,
        if (homeCountry != null) 'homeCountry': homeCountry,
        'travelStyles': travelStyles,
        'preferredTags': preferredTags,
        'avoidedTags': avoidedTags,
        'budgetTier': budgetTier.wireName,
        'pace': pace.wireName,
        'tagWeights': tagWeights,
        if (updatedAt != null) 'updatedAt': updatedAt!.toUtc().toIso8601String(),
      };

  UserProfile copyWith({
    String? id,
    String? displayName,
    String? homeCountry,
    List<String>? travelStyles,
    List<String>? preferredTags,
    List<String>? avoidedTags,
    BudgetTier? budgetTier,
    PacePreference? pace,
    Map<String, double>? tagWeights,
    DateTime? updatedAt,
  }) {
    return UserProfile(
      id: id ?? this.id,
      displayName: displayName ?? this.displayName,
      homeCountry: homeCountry ?? this.homeCountry,
      travelStyles: travelStyles ?? this.travelStyles,
      preferredTags: preferredTags ?? this.preferredTags,
      avoidedTags: avoidedTags ?? this.avoidedTags,
      budgetTier: budgetTier ?? this.budgetTier,
      pace: pace ?? this.pace,
      tagWeights: tagWeights ?? this.tagWeights,
      updatedAt: updatedAt ?? this.updatedAt,
    );
  }

  @override
  bool operator ==(Object other) =>
      identical(this, other) ||
      other is UserProfile &&
          runtimeType == other.runtimeType &&
          id == other.id &&
          displayName == other.displayName &&
          homeCountry == other.homeCountry &&
          _listEquals(travelStyles, other.travelStyles) &&
          _listEquals(preferredTags, other.preferredTags) &&
          _listEquals(avoidedTags, other.avoidedTags) &&
          budgetTier == other.budgetTier &&
          pace == other.pace &&
          _mapEquals(tagWeights, other.tagWeights) &&
          updatedAt == other.updatedAt;

  @override
  int get hashCode => Object.hash(
        id,
        displayName,
        homeCountry,
        Object.hashAll(travelStyles),
        Object.hashAll(preferredTags),
        Object.hashAll(avoidedTags),
        budgetTier,
        pace,
        Object.hashAll(tagWeights.entries.map((e) => Object.hash(e.key, e.value))),
        updatedAt,
      );
}

/// Ephemeral or trip-scoped context describing where/when/how the user is travelling.
class TravelContext {
  final String? currentAreaId;
  final double? lat;
  final double? lng;
  final DateTime? timestamp;
  final String? timeSlot;
  final PartyType partyType;
  final int partySize;
  final String? weatherCondition;
  final String? transportMode;
  final double? maxRadiusKm;
  final List<String> activeIntentTags;

  TravelContext({
    this.currentAreaId,
    this.lat,
    this.lng,
    this.timestamp,
    this.timeSlot,
    this.partyType = PartyType.solo,
    this.partySize = 1,
    this.weatherCondition,
    this.transportMode,
    this.maxRadiusKm,
    List<String> activeIntentTags = const [],
  }) : activeIntentTags = List<String>.unmodifiable(activeIntentTags);

  factory TravelContext.fromJson(Map<String, dynamic> json) {
    return TravelContext(
      currentAreaId: json['currentAreaId'] as String?,
      lat: (json['lat'] as num?)?.toDouble(),
      lng: (json['lng'] as num?)?.toDouble(),
      timestamp: json['timestamp'] is String
          ? DateTime.tryParse(json['timestamp'] as String)
          : null,
      timeSlot: json['timeSlot'] as String?,
      partyType: PartyType.fromWireName(json['partyType'] as String?),
      partySize: (json['partySize'] as num?)?.toInt() ?? 1,
      weatherCondition: json['weatherCondition'] as String?,
      transportMode: json['transportMode'] as String?,
      maxRadiusKm: (json['maxRadiusKm'] as num?)?.toDouble(),
      activeIntentTags: _parseStringList(json['activeIntentTags']),
    );
  }

  Map<String, dynamic> toJson() => {
        if (currentAreaId != null) 'currentAreaId': currentAreaId,
        if (lat != null) 'lat': lat,
        if (lng != null) 'lng': lng,
        if (timestamp != null) 'timestamp': timestamp!.toUtc().toIso8601String(),
        if (timeSlot != null) 'timeSlot': timeSlot,
        'partyType': partyType.wireName,
        'partySize': partySize,
        if (weatherCondition != null) 'weatherCondition': weatherCondition,
        if (transportMode != null) 'transportMode': transportMode,
        if (maxRadiusKm != null) 'maxRadiusKm': maxRadiusKm,
        'activeIntentTags': activeIntentTags,
      };

  TravelContext copyWith({
    String? currentAreaId,
    double? lat,
    double? lng,
    DateTime? timestamp,
    String? timeSlot,
    PartyType? partyType,
    int? partySize,
    String? weatherCondition,
    String? transportMode,
    double? maxRadiusKm,
    List<String>? activeIntentTags,
  }) {
    return TravelContext(
      currentAreaId: currentAreaId ?? this.currentAreaId,
      lat: lat ?? this.lat,
      lng: lng ?? this.lng,
      timestamp: timestamp ?? this.timestamp,
      timeSlot: timeSlot ?? this.timeSlot,
      partyType: partyType ?? this.partyType,
      partySize: partySize ?? this.partySize,
      weatherCondition: weatherCondition ?? this.weatherCondition,
      transportMode: transportMode ?? this.transportMode,
      maxRadiusKm: maxRadiusKm ?? this.maxRadiusKm,
      activeIntentTags: activeIntentTags ?? this.activeIntentTags,
    );
  }

  @override
  bool operator ==(Object other) =>
      identical(this, other) ||
      other is TravelContext &&
          runtimeType == other.runtimeType &&
          currentAreaId == other.currentAreaId &&
          lat == other.lat &&
          lng == other.lng &&
          timestamp == other.timestamp &&
          timeSlot == other.timeSlot &&
          partyType == other.partyType &&
          partySize == other.partySize &&
          weatherCondition == other.weatherCondition &&
          transportMode == other.transportMode &&
          maxRadiusKm == other.maxRadiusKm &&
          _listEquals(activeIntentTags, other.activeIntentTags);

  @override
  int get hashCode => Object.hash(
        currentAreaId,
        lat,
        lng,
        timestamp,
        timeSlot,
        partyType,
        partySize,
        weatherCondition,
        transportMode,
        maxRadiusKm,
        Object.hashAll(activeIntentTags),
      );
}

/// Operational mode describing how a vendor or place can be experienced/booked.
class VendorMode {
  final String id;
  final VendorModeType type;
  final String label;
  final bool isAvailableNow;
  final bool requiresAdvanceBooking;
  final int? leadTimeMinutes;
  final double? minPriceLkr;
  final double? maxPriceLkr;
  final List<String> supportedTags;
  final String? bookingUrl;

  VendorMode({
    required this.id,
    required this.type,
    required this.label,
    this.isAvailableNow = true,
    this.requiresAdvanceBooking = false,
    this.leadTimeMinutes,
    this.minPriceLkr,
    this.maxPriceLkr,
    List<String> supportedTags = const [],
    this.bookingUrl,
  }) : supportedTags = List<String>.unmodifiable(supportedTags);

  factory VendorMode.fromJson(Map<String, dynamic> json) {
    return VendorMode(
      id: json['id'] as String? ?? '',
      type: VendorModeType.fromWireName(json['type'] as String?),
      label: json['label'] as String? ?? '',
      isAvailableNow: json['isAvailableNow'] as bool? ?? true,
      requiresAdvanceBooking: json['requiresAdvanceBooking'] as bool? ?? false,
      leadTimeMinutes: (json['leadTimeMinutes'] as num?)?.toInt(),
      minPriceLkr: (json['minPriceLkr'] as num?)?.toDouble(),
      maxPriceLkr: (json['maxPriceLkr'] as num?)?.toDouble(),
      supportedTags: _parseStringList(json['supportedTags']),
      bookingUrl: json['bookingUrl'] as String?,
    );
  }

  Map<String, dynamic> toJson() => {
        'id': id,
        'type': type.wireName,
        'label': label,
        'isAvailableNow': isAvailableNow,
        'requiresAdvanceBooking': requiresAdvanceBooking,
        if (leadTimeMinutes != null) 'leadTimeMinutes': leadTimeMinutes,
        if (minPriceLkr != null) 'minPriceLkr': minPriceLkr,
        if (maxPriceLkr != null) 'maxPriceLkr': maxPriceLkr,
        'supportedTags': supportedTags,
        if (bookingUrl != null) 'bookingUrl': bookingUrl,
      };

  VendorMode copyWith({
    String? id,
    VendorModeType? type,
    String? label,
    bool? isAvailableNow,
    bool? requiresAdvanceBooking,
    int? leadTimeMinutes,
    double? minPriceLkr,
    double? maxPriceLkr,
    List<String>? supportedTags,
    String? bookingUrl,
  }) {
    return VendorMode(
      id: id ?? this.id,
      type: type ?? this.type,
      label: label ?? this.label,
      isAvailableNow: isAvailableNow ?? this.isAvailableNow,
      requiresAdvanceBooking:
          requiresAdvanceBooking ?? this.requiresAdvanceBooking,
      leadTimeMinutes: leadTimeMinutes ?? this.leadTimeMinutes,
      minPriceLkr: minPriceLkr ?? this.minPriceLkr,
      maxPriceLkr: maxPriceLkr ?? this.maxPriceLkr,
      supportedTags: supportedTags ?? this.supportedTags,
      bookingUrl: bookingUrl ?? this.bookingUrl,
    );
  }

  @override
  bool operator ==(Object other) =>
      identical(this, other) ||
      other is VendorMode &&
          runtimeType == other.runtimeType &&
          id == other.id &&
          type == other.type &&
          label == other.label &&
          isAvailableNow == other.isAvailableNow &&
          requiresAdvanceBooking == other.requiresAdvanceBooking &&
          leadTimeMinutes == other.leadTimeMinutes &&
          minPriceLkr == other.minPriceLkr &&
          maxPriceLkr == other.maxPriceLkr &&
          _listEquals(supportedTags, other.supportedTags) &&
          bookingUrl == other.bookingUrl;

  @override
  int get hashCode => Object.hash(
        id,
        type,
        label,
        isAvailableNow,
        requiresAdvanceBooking,
        leadTimeMinutes,
        minPriceLkr,
        maxPriceLkr,
        Object.hashAll(supportedTags),
        bookingUrl,
      );
}

/// A contextual, time-and-place-anchored travel moment or recommendation.
class Moment {
  final String id;
  final String title;
  final String? subtitle;
  final String areaId;
  final String? placeId;
  final List<String> tags;
  final List<String> bestTimeSlots;
  final VendorModeType vendorMode;
  final double? lat;
  final double? lng;
  final int? estimatedDurationMinutes;
  final double? relevanceScore;
  final bool isBookable;
  final Map<String, dynamic> metadata;

  Moment({
    required this.id,
    required this.title,
    this.subtitle,
    required this.areaId,
    this.placeId,
    List<String> tags = const [],
    List<String> bestTimeSlots = const [],
    this.vendorMode = VendorModeType.walkIn,
    this.lat,
    this.lng,
    this.estimatedDurationMinutes,
    this.relevanceScore,
    this.isBookable = false,
    Map<String, dynamic> metadata = const {},
  })  : tags = List<String>.unmodifiable(tags),
        bestTimeSlots = List<String>.unmodifiable(bestTimeSlots),
        metadata = UnmodifiableMapView(Map<String, dynamic>.from(metadata));

  factory Moment.fromJson(Map<String, dynamic> json) {
    return Moment(
      id: json['id'] as String? ?? '',
      title: json['title'] as String? ?? '',
      subtitle: json['subtitle'] as String?,
      areaId: json['areaId'] as String? ?? '',
      placeId: json['placeId'] as String?,
      tags: _parseStringList(json['tags']),
      bestTimeSlots: _parseStringList(json['bestTimeSlots']),
      vendorMode: VendorModeType.fromWireName(json['vendorMode'] as String?),
      lat: (json['lat'] as num?)?.toDouble(),
      lng: (json['lng'] as num?)?.toDouble(),
      estimatedDurationMinutes:
          (json['estimatedDurationMinutes'] as num?)?.toInt(),
      relevanceScore: (json['relevanceScore'] as num?)?.toDouble(),
      isBookable: json['isBookable'] as bool? ?? false,
      metadata: _parseDynamicMap(json['metadata']),
    );
  }

  Map<String, dynamic> toJson() => {
        'id': id,
        'title': title,
        if (subtitle != null) 'subtitle': subtitle,
        'areaId': areaId,
        if (placeId != null) 'placeId': placeId,
        'tags': tags,
        'bestTimeSlots': bestTimeSlots,
        'vendorMode': vendorMode.wireName,
        if (lat != null) 'lat': lat,
        if (lng != null) 'lng': lng,
        if (estimatedDurationMinutes != null)
          'estimatedDurationMinutes': estimatedDurationMinutes,
        if (relevanceScore != null) 'relevanceScore': relevanceScore,
        'isBookable': isBookable,
        if (metadata.isNotEmpty) 'metadata': metadata,
      };

  Moment copyWith({
    String? id,
    String? title,
    String? subtitle,
    String? areaId,
    String? placeId,
    List<String>? tags,
    List<String>? bestTimeSlots,
    VendorModeType? vendorMode,
    double? lat,
    double? lng,
    int? estimatedDurationMinutes,
    double? relevanceScore,
    bool? isBookable,
    Map<String, dynamic>? metadata,
  }) {
    return Moment(
      id: id ?? this.id,
      title: title ?? this.title,
      subtitle: subtitle ?? this.subtitle,
      areaId: areaId ?? this.areaId,
      placeId: placeId ?? this.placeId,
      tags: tags ?? this.tags,
      bestTimeSlots: bestTimeSlots ?? this.bestTimeSlots,
      vendorMode: vendorMode ?? this.vendorMode,
      lat: lat ?? this.lat,
      lng: lng ?? this.lng,
      estimatedDurationMinutes:
          estimatedDurationMinutes ?? this.estimatedDurationMinutes,
      relevanceScore: relevanceScore ?? this.relevanceScore,
      isBookable: isBookable ?? this.isBookable,
      metadata: metadata ?? this.metadata,
    );
  }

  @override
  bool operator ==(Object other) =>
      identical(this, other) ||
      other is Moment &&
          runtimeType == other.runtimeType &&
          id == other.id &&
          title == other.title &&
          subtitle == other.subtitle &&
          areaId == other.areaId &&
          placeId == other.placeId &&
          _listEquals(tags, other.tags) &&
          _listEquals(bestTimeSlots, other.bestTimeSlots) &&
          vendorMode == other.vendorMode &&
          lat == other.lat &&
          lng == other.lng &&
          estimatedDurationMinutes == other.estimatedDurationMinutes &&
          relevanceScore == other.relevanceScore &&
          isBookable == other.isBookable &&
          _mapEquals(metadata, other.metadata);

  @override
  int get hashCode => Object.hash(
        id,
        title,
        subtitle,
        areaId,
        placeId,
        Object.hashAll(tags),
        Object.hashAll(bestTimeSlots),
        vendorMode,
        lat,
        lng,
        estimatedDurationMinutes,
        relevanceScore,
        isBookable,
        Object.hashAll(metadata.entries.map((e) => Object.hash(e.key, e.value))),
      );
}
