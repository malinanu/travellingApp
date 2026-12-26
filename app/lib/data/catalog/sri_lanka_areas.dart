// Canonical Sri Lanka Areas catalog with coordinates, regions, seasonality,
// and signature taxonomy tags for Spotto's Core Engine.

import 'dart:math' as math;

import '../models/models.dart';

/// Broad geographic/travel regions of Sri Lanka.
enum SriLankaRegion {
  westCoast('west_coast', 'West Coast'),
  southCoast('south_coast', 'South Coast'),
  hillCountry('hill_country', 'Hill Country'),
  culturalTriangle('cultural_triangle', 'Cultural Triangle'),
  eastCoast('east_coast', 'East Coast'),
  north('north', 'North'),
  wildlifeAndSouthEast('wildlife_south_east', 'Wildlife & South-East');

  final String wireName;
  final String label;

  const SriLankaRegion(this.wireName, this.label);

  static SriLankaRegion fromWireName(String? value) {
    final normalized = value?.trim().toLowerCase();
    for (final region in SriLankaRegion.values) {
      if (region.wireName == normalized || region.name.toLowerCase() == normalized) {
        return region;
      }
    }
    return SriLankaRegion.westCoast;
  }
}

/// Immutable canonical Sri Lanka destination area.
class SriLankaArea {
  final String id;
  final String name;
  final SriLankaRegion region;
  final double lat;
  final double lng;
  final double radiusKm;
  final List<String> aliases;
  final List<int> bestMonths;
  final List<String> signatureTags;

  /// Listed in the weather location picker (admin: Settings > Areas).
  final bool showInWeather;

  const SriLankaArea({
    required this.id,
    required this.name,
    required this.region,
    required this.lat,
    required this.lng,
    this.radiusKm = 12.0,
    this.aliases = const [],
    this.bestMonths = const [],
    this.signatureTags = const [],
    this.showInWeather = true,
  });

  factory SriLankaArea.fromJson(Map<String, dynamic> json) {
    return SriLankaArea(
      id: json['id'] as String? ?? '',
      name: json['name'] as String? ?? '',
      region: SriLankaRegion.fromWireName(json['region'] as String?),
      lat: (json['lat'] as num?)?.toDouble() ?? 0.0,
      lng: (json['lng'] as num?)?.toDouble() ?? 0.0,
      radiusKm: (json['radiusKm'] as num?)?.toDouble() ?? 12.0,
      aliases: (json['aliases'] as List?)?.cast<String>() ?? const [],
      bestMonths: (json['bestMonths'] as List?)
              ?.map((e) => (e as num).toInt())
              .toList() ??
          const [],
      signatureTags: (json['signatureTags'] as List?)?.cast<String>() ?? const [],
      showInWeather: json['showInWeather'] as bool? ?? true,
    );
  }

  Map<String, dynamic> toJson() => {
        'id': id,
        'name': name,
        'region': region.wireName,
        'lat': lat,
        'lng': lng,
        'radiusKm': radiusKm,
        'aliases': aliases,
        'bestMonths': bestMonths,
        'signatureTags': signatureTags,
        'showInWeather': showInWeather,
      };

  /// Converts this area to a [PinnedLocation] for weather/location pickers.
  PinnedLocation toPinnedLocation() => PinnedLocation(
        id: 'loc_${id.replaceAll('-', '_')}',
        name: name,
        lat: lat,
        lng: lng,
      );

  @override
  bool operator ==(Object other) =>
      identical(this, other) ||
      other is SriLankaArea &&
          runtimeType == other.runtimeType &&
          id == other.id &&
          name == other.name &&
          region == other.region &&
          lat == other.lat &&
          lng == other.lng;

  @override
  int get hashCode => Object.hash(id, name, region, lat, lng);
}

/// Canonical Sri Lanka Areas registry and geospatial lookup helpers.
class SriLankaAreas {
  SriLankaAreas._();

  static const List<int> _westSouthPeak = [11, 12, 1, 2, 3, 4];
  static const List<int> _hillPeak = [12, 1, 2, 3, 4, 7, 8];
  static const List<int> _eastPeak = [5, 6, 7, 8, 9];
  static const List<int> _culturalPeak = [1, 2, 3, 4, 7, 8, 9];

  static const List<SriLankaArea> all = [
    // ── West Coast ───────────────────────────────────────────────────────────
    SriLankaArea(
      id: 'colombo',
      name: 'Colombo',
      region: SriLankaRegion.westCoast,
      lat: 6.9271,
      lng: 79.8612,
      radiusKm: 18.0,
      aliases: ['cmb', 'colombo fort', 'cinnamon gardens', 'galle face'],
      bestMonths: _westSouthPeak,
      signatureTags: ['specialty-coffee', 'coworking', 'fine-dining', 'nightlife', 'tuk-tuk'],
    ),
    SriLankaArea(
      id: 'negombo',
      name: 'Negombo',
      region: SriLankaRegion.westCoast,
      lat: 7.2008,
      lng: 79.8737,
      radiusKm: 12.0,
      aliases: ['bia', 'katunayake', 'airport'],
      bestMonths: _westSouthPeak,
      signatureTags: ['seafood', 'beach-lounging', 'boutique-hotel', 'tuk-tuk'],
    ),
    SriLankaArea(
      id: 'mount-lavinia',
      name: 'Mount Lavinia',
      region: SriLankaRegion.westCoast,
      lat: 6.8344,
      lng: 79.8654,
      radiusKm: 8.0,
      aliases: ['mt lavinia', 'dehiwala'],
      bestMonths: _westSouthPeak,
      signatureTags: ['beach-shack', 'seafood', 'sunset-spot', 'tuk-tuk'],
    ),
    SriLankaArea(
      id: 'kalutara',
      name: 'Kalutara',
      region: SriLankaRegion.westCoast,
      lat: 6.5854,
      lng: 79.9607,
      radiusKm: 12.0,
      bestMonths: _westSouthPeak,
      signatureTags: ['luxury-resort', 'chill', 'heritage-temple', 'private-driver'],
    ),
    SriLankaArea(
      id: 'bentota',
      name: 'Bentota',
      region: SriLankaRegion.westCoast,
      lat: 6.4252,
      lng: 79.9984,
      radiusKm: 12.0,
      aliases: ['beruwala', 'aluthgama'],
      bestMonths: _westSouthPeak,
      signatureTags: ['kayaking-sup', 'luxury-resort', 'beach-lounging', 'private-villa'],
    ),
    SriLankaArea(
      id: 'kalpitiya',
      name: 'Kalpitiya',
      region: SriLankaRegion.westCoast,
      lat: 8.2333,
      lng: 79.7667,
      radiusKm: 18.0,
      aliases: ['palk bay'],
      bestMonths: [5, 6, 7, 8, 9, 12, 1, 2],
      signatureTags: ['kayaking-sup', 'eco-lodge', 'hidden-gem', 'whale-watching'],
      showInWeather: false,
    ),

    // ── South Coast ──────────────────────────────────────────────────────────
    SriLankaArea(
      id: 'hikkaduwa',
      name: 'Hikkaduwa',
      region: SriLankaRegion.southCoast,
      lat: 6.1394,
      lng: 80.1063,
      radiusKm: 10.0,
      aliases: ['hikka', 'dodanduwa'],
      bestMonths: _westSouthPeak,
      signatureTags: ['diving-snorkeling', 'surf', 'nightlife', 'beach-shack'],
    ),
    SriLankaArea(
      id: 'galle',
      name: 'Galle',
      region: SriLankaRegion.southCoast,
      lat: 6.0535,
      lng: 80.2210,
      radiusKm: 10.0,
      aliases: ['galle fort', 'fort'],
      bestMonths: _westSouthPeak,
      signatureTags: ['heritage-fort-stay', 'boutique-hotel', 'specialty-coffee', 'walkable'],
    ),
    SriLankaArea(
      id: 'unawatuna',
      name: 'Unawatuna',
      region: SriLankaRegion.southCoast,
      lat: 6.0174,
      lng: 80.2483,
      radiusKm: 8.0,
      aliases: ['una', 'thalpe', 'dalawella'],
      bestMonths: _westSouthPeak,
      signatureTags: ['beach-lounging', 'yoga-wellness', 'boutique-hotel', 'scooter-rental'],
    ),
    SriLankaArea(
      id: 'ahangama',
      name: 'Ahangama',
      region: SriLankaRegion.southCoast,
      lat: 5.9739,
      lng: 80.3622,
      radiusKm: 8.0,
      aliases: ['kabalana', 'midigama'],
      bestMonths: _westSouthPeak,
      signatureTags: ['surf', 'specialty-coffee', 'coworking', 'coliving', 'scooter-rental'],
      showInWeather: false,
    ),
    SriLankaArea(
      id: 'weligama',
      name: 'Weligama',
      region: SriLankaRegion.southCoast,
      lat: 5.9723,
      lng: 80.4287,
      radiusKm: 10.0,
      aliases: ['weligama bay'],
      bestMonths: _westSouthPeak,
      signatureTags: ['surf', 'surf-hostel', 'coworking', 'specialty-coffee', 'scooter-rental'],
    ),
    SriLankaArea(
      id: 'mirissa',
      name: 'Mirissa',
      region: SriLankaRegion.southCoast,
      lat: 5.9483,
      lng: 80.4552,
      radiusKm: 8.0,
      aliases: ['coconut tree hill'],
      bestMonths: _westSouthPeak,
      signatureTags: ['whale-watching', 'sunset-spot', 'seafood', 'beach-shack'],
    ),
    SriLankaArea(
      id: 'matara',
      name: 'Matara',
      region: SriLankaRegion.southCoast,
      lat: 5.9549,
      lng: 80.5550,
      radiusKm: 12.0,
      aliases: ['polhena', 'sk town'],
      bestMonths: _westSouthPeak,
      signatureTags: ['surf', 'sri-lankan-local', 'rice-and-curry', 'highway-bus'],
    ),
    SriLankaArea(
      id: 'hiriketiya',
      name: 'Hiriketiya',
      region: SriLankaRegion.southCoast,
      lat: 5.9647,
      lng: 80.7061,
      radiusKm: 7.0,
      aliases: ['hiri', 'dikwella'],
      bestMonths: _westSouthPeak,
      signatureTags: ['surf', 'chill', 'specialty-coffee', 'boutique-hotel', 'yoga-wellness'],
    ),
    SriLankaArea(
      id: 'tangalle',
      name: 'Tangalle',
      region: SriLankaRegion.southCoast,
      lat: 6.0242,
      lng: 80.7937,
      radiusKm: 14.0,
      aliases: ['rekawa', 'goyambokka'],
      bestMonths: _westSouthPeak,
      signatureTags: ['quiet', 'private-villa', 'beach-lounging', 'hidden-gem'],
    ),

    // ── Hill Country ─────────────────────────────────────────────────────────
    SriLankaArea(
      id: 'kandy',
      name: 'Kandy',
      region: SriLankaRegion.hillCountry,
      lat: 7.2906,
      lng: 80.6337,
      radiusKm: 15.0,
      aliases: ['peradeniya', 'temple of the tooth'],
      bestMonths: _hillPeak,
      signatureTags: ['heritage-temple', 'scenic-train', 'rice-and-curry', 'boutique-hotel'],
    ),
    SriLankaArea(
      id: 'nuwara-eliya',
      name: 'Nuwara Eliya',
      region: SriLankaRegion.hillCountry,
      lat: 6.9497,
      lng: 80.7891,
      radiusKm: 15.0,
      aliases: ['little england', 'nanu oya', 'horton plains'],
      bestMonths: _hillPeak,
      signatureTags: ['tea-trail', 'ceylon-tea', 'tea-bungalow', 'hiking'],
    ),
    SriLankaArea(
      id: 'ella',
      name: 'Ella',
      region: SriLankaRegion.hillCountry,
      lat: 6.8667,
      lng: 81.0466,
      radiusKm: 12.0,
      aliases: ['nine arch bridge', 'little adams peak'],
      bestMonths: _hillPeak,
      signatureTags: ['hiking', 'train-journey', 'scenic-train', 'eco-lodge', 'chill'],
    ),
    SriLankaArea(
      id: 'haputale',
      name: 'Haputale',
      region: SriLankaRegion.hillCountry,
      lat: 6.7689,
      lng: 80.9597,
      radiusKm: 12.0,
      aliases: ['lipton seat'],
      bestMonths: _hillPeak,
      signatureTags: ['tea-trail', 'hidden-gem', 'quiet', 'tea-bungalow'],
      showInWeather: false,
    ),
    SriLankaArea(
      id: 'badulla',
      name: 'Badulla',
      region: SriLankaRegion.hillCountry,
      lat: 6.9934,
      lng: 81.0550,
      radiusKm: 14.0,
      bestMonths: _hillPeak,
      signatureTags: ['scenic-train', 'hiking', 'sri-lankan-local'],
    ),
    SriLankaArea(
      id: 'ratnapura',
      name: 'Ratnapura',
      region: SriLankaRegion.hillCountry,
      lat: 6.6828,
      lng: 80.3992,
      radiusKm: 18.0,
      aliases: ['sinharaja', 'adams peak'],
      bestMonths: [12, 1, 2, 3, 4],
      signatureTags: ['hiking', 'eco-friendly', 'eco-lodge'],
    ),

    // ── Cultural Triangle ────────────────────────────────────────────────────
    SriLankaArea(
      id: 'dambulla',
      name: 'Dambulla',
      region: SriLankaRegion.culturalTriangle,
      lat: 7.8742,
      lng: 80.6511,
      radiusKm: 14.0,
      aliases: ['kandalama'],
      bestMonths: _culturalPeak,
      signatureTags: ['heritage-temple', 'eco-lodge', 'private-driver'],
    ),
    SriLankaArea(
      id: 'sigiriya',
      name: 'Sigiriya',
      region: SriLankaRegion.culturalTriangle,
      lat: 7.9570,
      lng: 80.7603,
      radiusKm: 14.0,
      aliases: ['pidurangala', 'habarana'],
      bestMonths: _culturalPeak,
      signatureTags: ['heritage-temple', 'hiking', 'safari', 'cycling', 'eco-lodge'],
    ),
    SriLankaArea(
      id: 'anuradhapura',
      name: 'Anuradhapura',
      region: SriLankaRegion.culturalTriangle,
      lat: 8.3114,
      lng: 80.4037,
      radiusKm: 18.0,
      aliases: ['mihintale'],
      bestMonths: _culturalPeak,
      signatureTags: ['heritage-temple', 'cycling', 'bicycle', 'quiet'],
    ),
    SriLankaArea(
      id: 'polonnaruwa',
      name: 'Polonnaruwa',
      region: SriLankaRegion.culturalTriangle,
      lat: 7.9403,
      lng: 81.0188,
      radiusKm: 16.0,
      bestMonths: _culturalPeak,
      signatureTags: ['heritage-temple', 'cycling', 'bicycle', 'rice-and-curry'],
    ),

    // ── East Coast ───────────────────────────────────────────────────────────
    SriLankaArea(
      id: 'trincomalee',
      name: 'Trincomalee',
      region: SriLankaRegion.eastCoast,
      lat: 8.5874,
      lng: 81.2152,
      radiusKm: 15.0,
      aliases: ['trinco', 'nilaveli', 'uppuveli', 'pigeon island'],
      bestMonths: _eastPeak,
      signatureTags: ['diving-snorkeling', 'whale-watching', 'beach-lounging', 'seafood'],
    ),
    SriLankaArea(
      id: 'pasikuda',
      name: 'Pasikuda',
      region: SriLankaRegion.eastCoast,
      lat: 7.9272,
      lng: 81.5645,
      radiusKm: 12.0,
      aliases: ['pasikudah', 'kalkudah'],
      bestMonths: _eastPeak,
      signatureTags: ['luxury-resort', 'beach-lounging', 'family-friendly', 'quiet'],
    ),
    SriLankaArea(
      id: 'batticaloa',
      name: 'Batticaloa',
      region: SriLankaRegion.eastCoast,
      lat: 7.7310,
      lng: 81.6747,
      radiusKm: 14.0,
      aliases: ['batti'],
      bestMonths: _eastPeak,
      signatureTags: ['kayaking-sup', 'hidden-gem', 'sri-lankan-local'],
    ),
    SriLankaArea(
      id: 'arugam-bay',
      name: 'Arugam Bay',
      region: SriLankaRegion.eastCoast,
      lat: 6.8417,
      lng: 81.8358,
      radiusKm: 12.0,
      aliases: ['ab', 'arugambay', 'pottuvil', 'peanut farm'],
      bestMonths: _eastPeak,
      signatureTags: ['surf', 'surf-hostel', 'social', 'scooter-rental', 'beach-shack'],
    ),

    // ── North ────────────────────────────────────────────────────────────────
    SriLankaArea(
      id: 'jaffna',
      name: 'Jaffna',
      region: SriLankaRegion.north,
      lat: 9.6615,
      lng: 80.0255,
      radiusKm: 20.0,
      aliases: ['nallur', 'delft island'],
      bestMonths: [1, 2, 3, 4, 5, 6, 7, 8, 9],
      signatureTags: ['sri-lankan-local', 'seafood', 'heritage-temple', 'bicycle'],
    ),

    // ── Wildlife & South-East ────────────────────────────────────────────────
    SriLankaArea(
      id: 'yala',
      name: 'Yala / Tissamaharama',
      region: SriLankaRegion.wildlifeAndSouthEast,
      lat: 6.2828,
      lng: 81.2872,
      radiusKm: 25.0,
      aliases: ['tissamaharama', 'tissa', 'kirinda'],
      bestMonths: [2, 3, 4, 5, 6, 7],
      signatureTags: ['safari', 'glamping', 'eco-lodge', 'private-driver'],
    ),
    SriLankaArea(
      id: 'udawalawe',
      name: 'Udawalawe',
      region: SriLankaRegion.wildlifeAndSouthEast,
      lat: 6.4428,
      lng: 80.8872,
      radiusKm: 20.0,
      bestMonths: _westSouthPeak,
      signatureTags: ['safari', 'eco-lodge', 'family-friendly', 'private-driver'],
    ),
  ];

  static List<SriLankaArea> _live = all;
  static bool _remote = false;
  static Map<String, SriLankaArea> _byId = {
    for (final area in all) area.id: area,
  };

  /// The destinations in use: the server's list once destinationsProvider
  /// has loaded it (GET /api/v1/destinations), else the bundled [all].
  static List<SriLankaArea> get current => _live;

  /// Whether [current] is the server's list rather than the bundled one.
  static bool get isRemote => _remote;

  /// Replaces the destinations the lookups below use. An empty list is
  /// ignored so the bundled catalog stays as the fallback.
  static void useRemote(List<SriLankaArea> areas) {
    if (areas.isEmpty) return;
    _live = List.unmodifiable(areas);
    _byId = {for (final area in areas) area.id: area};
    _remote = true;
  }

  /// All canonical areas indexed by [SriLankaArea.id].
  static Map<String, SriLankaArea> get byIdMap => Map.unmodifiable(_byId);

  /// Looks up a canonical area by exact [id] (case-insensitive).
  static SriLankaArea? byId(String id) => _byId[id.trim().toLowerCase()];

  /// Resolves an area by [id], [name], or [SriLankaArea.aliases].
  static SriLankaArea? resolve(String query) {
    final norm = query.trim().toLowerCase();
    if (norm.isEmpty) return null;
    final direct = _byId[norm];
    if (direct != null) return direct;
    for (final area in _live) {
      if (area.name.toLowerCase() == norm) return area;
      for (final alias in area.aliases) {
        if (alias.toLowerCase() == norm) return area;
      }
    }
    return null;
  }

  /// Returns all areas belonging to [region].
  static List<SriLankaArea> byRegion(SriLankaRegion region) => [
        for (final area in _live)
          if (area.region == region) area,
      ];

  /// Returns the closest canonical area to ([lat], [lng]).
  static SriLankaArea nearest(double lat, double lng) {
    var best = _live.first;
    var bestDist = distanceKm(lat, lng, best.lat, best.lng);
    for (final area in _live.skip(1)) {
      final d = distanceKm(lat, lng, area.lat, area.lng);
      if (d < bestDist) {
        best = area;
        bestDist = d;
      }
    }
    return best;
  }

  /// Great-circle Haversine distance in kilometers.
  static double distanceKm(double lat1, double lng1, double lat2, double lng2) {
    const earthRadiusKm = 6371.0;
    final dLat = _degToRad(lat2 - lat1);
    final dLng = _degToRad(lng2 - lng1);
    final a = math.sin(dLat / 2) * math.sin(dLat / 2) +
        math.cos(_degToRad(lat1)) *
            math.cos(_degToRad(lat2)) *
            math.sin(dLng / 2) *
            math.sin(dLng / 2);
    final c = 2 * math.atan2(math.sqrt(a), math.sqrt(1 - a));
    return earthRadiusKm * c;
  }

  static double _degToRad(double deg) => deg * (math.pi / 180.0);
}
