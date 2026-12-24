// Trip planner models, catalog and distance helpers. Ported from
// Prototype/design/trip-data.jsx. `tripCatalog` is filled from real /places
// data by PlacesNotifier (mapped via TripCatalogItem.fromPlace).

import 'dart:math' as math;

import 'package:intl/intl.dart';

import '../models/models.dart' show Place;
import 'package:spotto/core/brand.g.dart';

class TripCatalogItem {
  final String id;
  final String? spottoId; // links to a Place for opening the business drawer
  final String name;
  final String type;
  final String icon;
  final double lat;
  final double lng;
  final int cost; // Rs
  final List<String> styles;
  final String hint; // suggested time "HH:mm"
  const TripCatalogItem({
    required this.id,
    this.spottoId,
    required this.name,
    required this.type,
    required this.icon,
    required this.lat,
    required this.lng,
    required this.cost,
    required this.styles,
    required this.hint,
  });

  /// Maps a real /places entry onto the trip-planner shape. `spottoId` is
  /// only set for `curated` places (the original Spotto businesses with a
  /// full menu/wifi/deal/reviews) — plain points of interest don't get a
  /// business-drawer link.
  factory TripCatalogItem.fromPlace(Place p) => TripCatalogItem(
        id: p.id,
        spottoId: p.curated ? p.id : null,
        name: p.name,
        type: p.type,
        icon: p.icon,
        lat: p.lat,
        lng: p.lng,
        cost: p.cost,
        styles: p.styles,
        hint: p.hint,
      );
}

/// A one-off stop typed in by the user (not in the catalog).
class CustomStopInfo {
  final String name;
  final String type;
  final String icon;
  final double lat;
  final double lng;
  final int cost;
  const CustomStopInfo({
    required this.name,
    this.type = 'Custom stop',
    this.icon = 'MapPin',
    this.lat = 5.9749,
    this.lng = 80.4293,
    this.cost = 0,
  });

  Map<String, dynamic> toJson() =>
      {'name': name, 'type': type, 'icon': icon, 'lat': lat, 'lng': lng, 'cost': cost};
  factory CustomStopInfo.fromJson(Map<String, dynamic> json) => CustomStopInfo(
        name: json['name'] as String,
        type: json['type'] as String? ?? 'Custom stop',
        icon: json['icon'] as String? ?? 'MapPin',
        lat: (json['lat'] as num?)?.toDouble() ?? 5.9749,
        lng: (json['lng'] as num?)?.toDouble() ?? 80.4293,
        cost: json['cost'] as int? ?? 0,
      );
}

class TripStop {
  /// [kind] for a stop that plays an audio guide story (see [contentId]).
  static const kindAudioGuide = 'audio_guide';

  final String id;
  final String placeId; // '' for custom stops
  final int time; // minutes since midnight
  final String? by; // collaborator who added it
  final CustomStopInfo? custom;
  final bool skipped;

  /// null for an ordinary place/event stop; [kindAudioGuide] for an audio
  /// guide story added from its story screen.
  final String? kind;

  /// The story (content item) an audio guide stop plays.
  final String? contentId;

  const TripStop({
    required this.id,
    required this.placeId,
    required this.time,
    this.by,
    this.custom,
    this.skipped = false,
    this.kind,
    this.contentId,
  });

  bool get isAudioGuide => kind == kindAudioGuide && (contentId ?? '').isNotEmpty;

  TripStop copyWith({String? id, String? placeId, int? time, String? by, bool? skipped}) => TripStop(
      id: id ?? this.id,
      placeId: placeId ?? this.placeId,
      time: time ?? this.time,
      by: by ?? this.by,
      custom: custom,
      skipped: skipped ?? this.skipped,
      kind: kind,
      contentId: contentId);

  Map<String, dynamic> toJson() => {
        'id': id,
        'placeId': placeId,
        'time': time,
        if (by != null) 'by': by,
        if (custom != null) 'custom': custom!.toJson(),
        if (skipped) 'skipped': true,
        if (kind != null) 'kind': kind,
        if (contentId != null) 'contentId': contentId,
      };
  factory TripStop.fromJson(Map<String, dynamic> json) => TripStop(
        id: json['id'] as String,
        placeId: json['placeId'] as String? ?? '',
        time: json['time'] as int,
        by: json['by'] as String?,
        custom: json['custom'] == null
            ? null
            : CustomStopInfo.fromJson(json['custom'] as Map<String, dynamic>),
        skipped: json['skipped'] as bool? ?? false,
        kind: json['kind'] as String?,
        contentId: json['contentId'] as String?,
      );
}

class TripDay {
  final String id;
  final List<TripStop> stops;
  final String? location; // e.g. "Ella"
  final String? regionId; // e.g. "ella"
  final bool skipped;

  const TripDay({
    required this.id,
    required this.stops,
    this.location,
    this.regionId,
    this.skipped = false,
  });

  TripDay copyWith({
    List<TripStop>? stops,
    String? location,
    String? regionId,
    bool clearLocation = false,
    bool? skipped,
  }) =>
      TripDay(
        id: id,
        stops: stops ?? this.stops,
        location: clearLocation ? null : (location ?? this.location),
        regionId: clearLocation ? null : (regionId ?? this.regionId),
        skipped: skipped ?? this.skipped,
      );

  Map<String, dynamic> toJson() => {
        'id': id,
        'stops': stops.map((s) => s.toJson()).toList(),
        if (location != null) 'location': location,
        if (regionId != null) 'regionId': regionId,
        if (skipped) 'skipped': true,
      };

  factory TripDay.fromJson(Map<String, dynamic> json) => TripDay(
        id: json['id'] as String,
        stops: (json['stops'] as List).map((s) => TripStop.fromJson(s as Map<String, dynamic>)).toList(),
        location: json['location'] as String?,
        regionId: json['regionId'] as String?,
        skipped: json['skipped'] as bool? ?? false,
      );
}

/// A saved social-inspiration link attached to a trip.
/// Supports Instagram, TikTok, YouTube, and any generic website URL.
class InspirationLink {
  final String id;
  final String url;
  final String title; // user-entered label (auto-extracted from hostname on add)
  final String platform; // 'instagram' | 'tiktok' | 'youtube' | 'web'
  final String note; // optional personal note
  final String addedAt; // ISO-8601
  const InspirationLink({
    required this.id,
    required this.url,
    required this.title,
    required this.platform,
    this.note = '',
    required this.addedAt,
  });

  InspirationLink copyWith({String? note, String? title}) => InspirationLink(
        id: id,
        url: url,
        title: title ?? this.title,
        platform: platform,
        note: note ?? this.note,
        addedAt: addedAt,
      );

  Map<String, dynamic> toJson() => {
        'id': id,
        'url': url,
        'title': title,
        'platform': platform,
        'note': note,
        'addedAt': addedAt,
      };

  factory InspirationLink.fromJson(Map<String, dynamic> json) => InspirationLink(
        id: json['id'] as String,
        url: json['url'] as String,
        title: json['title'] as String? ?? '',
        platform: json['platform'] as String? ?? 'web',
        note: json['note'] as String? ?? '',
        addedAt: json['addedAt'] as String? ?? '',
      );

  /// Infer the platform from the URL hostname.
  static String platformOf(String url) {
    final lower = url.toLowerCase();
    if (lower.contains('instagram.com')) return 'instagram';
    if (lower.contains('tiktok.com')) return 'tiktok';
    if (lower.contains('youtube.com') || lower.contains('youtu.be')) return 'youtube';
    return 'web';
  }

  /// Extract a display title from the URL hostname.
  static String titleOf(String url) {
    try {
      final uri = Uri.parse(url);
      final host = uri.host.replaceFirst('www.', '');
      if (host.contains('instagram.com')) return 'Instagram post';
      if (host.contains('tiktok.com')) return 'TikTok video';
      if (host.contains('youtube.com') || host.contains('youtu.be')) return 'YouTube video';
      return host.isNotEmpty ? host : url;
    } catch (_) {
      return url;
    }
  }
}

/// A multi-day area stay within a [Trip] (e.g. Days 1-3 Colombo, Days 4-7 Galle).
/// [startDay] and [endDay] are 1-based inclusive day numbers.
class TripSegment {
  final String id;
  final String location;
  final String? regionId;
  final int startDay;
  final int endDay;

  const TripSegment({
    required this.id,
    required this.location,
    this.regionId,
    required this.startDay,
    required this.endDay,
  });

  bool containsDayIndex(int dayIndex) {
    final dayNumber = dayIndex + 1;
    return dayNumber >= startDay && dayNumber <= endDay;
  }

  TripSegment copyWith({
    String? id,
    String? location,
    String? regionId,
    bool clearRegionId = false,
    int? startDay,
    int? endDay,
  }) =>
      TripSegment(
        id: id ?? this.id,
        location: location ?? this.location,
        regionId: clearRegionId ? null : (regionId ?? this.regionId),
        startDay: startDay ?? this.startDay,
        endDay: endDay ?? this.endDay,
      );

  Map<String, dynamic> toJson() => {
        'id': id,
        'location': location,
        if (regionId != null) 'regionId': regionId,
        'startDay': startDay,
        'endDay': endDay,
      };

  factory TripSegment.fromJson(Map<String, dynamic> json) => TripSegment(
        id: json['id'] as String? ?? 'seg_${json['startDay']}_${json['endDay']}',
        location: json['location'] as String,
        regionId: json['regionId'] as String?,
        startDay: (json['startDay'] as num).toInt(),
        endDay: (json['endDay'] as num).toInt(),
      );
}

class Trip {
  final String name;
  final String code;
  final String startDate; // yyyy-MM-dd
  final List<String> collaborators;
  final List<TripDay> days;
  final List<TripSegment> segments;
  final List<InspirationLink> inspirations;

  /// The trip's id on the server (GET/POST /me/trips), once it has one.
  final String? serverId;

  /// The server's updatedAt for this trip when it was last synced, so a
  /// newer copy from another device can be told apart.
  final String? serverUpdatedAt;

  /// Trip context for the day planner: solo | couple | family | friends.
  final String? party;

  /// relaxed | balanced | packed.
  final String? pace;

  /// Visitor interest ids (int_*).
  final List<String> interests;

  /// 1-4, or null when not set.
  final int? budgetTier;

  const Trip({
    required this.name,
    required this.code,
    required this.startDate,
    required this.collaborators,
    required this.days,
    this.segments = const [],
    this.inspirations = const [],
    this.serverId,
    this.serverUpdatedAt,
    this.party,
    this.pace,
    this.interests = const [],
    this.budgetTier,
  });

  TripSegment? segmentForDay(int dayIndex) {
    for (final s in segments) {
      if (s.containsDayIndex(dayIndex)) return s;
    }
    return null;
  }

  String? effectiveLocation(int dayIndex) {
    final seg = segmentForDay(dayIndex);
    if (seg != null && seg.location.trim().isNotEmpty) return seg.location;
    if (dayIndex >= 0 && dayIndex < days.length) return days[dayIndex].location;
    return null;
  }

  String? effectiveRegionId(int dayIndex) {
    final seg = segmentForDay(dayIndex);
    if (seg != null && (seg.regionId ?? '').trim().isNotEmpty) return seg.regionId;
    if (dayIndex >= 0 && dayIndex < days.length) return days[dayIndex].regionId;
    return null;
  }

  Trip copyWith({
    String? name,
    String? startDate,
    List<String>? collaborators,
    List<TripDay>? days,
    List<TripSegment>? segments,
    List<InspirationLink>? inspirations,
    String? serverId,
    String? serverUpdatedAt,
    String? party,
    String? pace,
    List<String>? interests,
    int? budgetTier,
  }) =>
      Trip(
        name: name ?? this.name,
        code: code,
        startDate: startDate ?? this.startDate,
        collaborators: collaborators ?? this.collaborators,
        days: days ?? this.days,
        segments: segments ?? this.segments,
        inspirations: inspirations ?? this.inspirations,
        serverId: serverId ?? this.serverId,
        serverUpdatedAt: serverUpdatedAt ?? this.serverUpdatedAt,
        party: party ?? this.party,
        pace: pace ?? this.pace,
        interests: interests ?? this.interests,
        budgetTier: budgetTier ?? this.budgetTier,
      );

  Map<String, dynamic> toJson() => {
        'name': name,
        'code': code,
        'startDate': startDate,
        'collaborators': collaborators,
        'days': days.map((d) => d.toJson()).toList(),
        if (segments.isNotEmpty) 'segments': segments.map((s) => s.toJson()).toList(),
        'inspirations': inspirations.map((l) => l.toJson()).toList(),
        if (serverId != null) 'serverId': serverId,
        if (serverUpdatedAt != null) 'serverUpdatedAt': serverUpdatedAt,
        if (party != null) 'party': party,
        if (pace != null) 'pace': pace,
        if (interests.isNotEmpty) 'interests': interests,
        if (budgetTier != null) 'budgetTier': budgetTier,
      };
  factory Trip.fromJson(Map<String, dynamic> json) => Trip(
        name: json['name'] as String,
        code: json['code'] as String,
        startDate: json['startDate'] as String,
        collaborators: (json['collaborators'] as List).cast<String>(),
        days: (json['days'] as List).map((d) => TripDay.fromJson(d as Map<String, dynamic>)).toList(),
        segments: json['segments'] == null
            ? const []
            : (json['segments'] as List)
                .map((s) => TripSegment.fromJson(s as Map<String, dynamic>))
                .toList(),
        inspirations: json['inspirations'] == null
            ? const []
            : (json['inspirations'] as List)
                .map((l) => InspirationLink.fromJson(l as Map<String, dynamic>))
                .toList(),
        serverId: json['serverId'] is String ? json['serverId'] as String : null,
        serverUpdatedAt: json['serverUpdatedAt'] is String ? json['serverUpdatedAt'] as String : null,
        party: json['party'] is String ? json['party'] as String : null,
        pace: json['pace'] is String ? json['pace'] as String : null,
        interests: [
          for (final i in (json['interests'] is List ? json['interests'] as List : const []))
            if (i is String) i,
        ],
        budgetTier: (json['budgetTier'] is num) ? (json['budgetTier'] as num).toInt() : null,
      );
}

class Leg {
  final double km;
  final String dist;
  final int mins;
  final String mode; // 'Walk' | 'Tuk-tuk' | 'Drive'
  final String icon; // 'Footprints' | 'CarTaxiFront' | 'Car'
  final String gmaps;
  const Leg({
    required this.km,
    required this.dist,
    required this.mins,
    required this.mode,
    required this.icon,
    required this.gmaps,
  });
}

/// Places the trip planner can add as stops. Starts empty and is filled
/// from real /places data by PlacesNotifier (via TripCatalogItem.fromPlace).
var tripCatalog = <TripCatalogItem>[];

/// The sample trip older app builds gave every new user (code WLG-7QF).
/// Its stops pointed at made-up places, so [cleanLegacySampleTrip] strips
/// them from any copy that's still saved on a phone.
const _legacySampleTripCode = 'WLG-7QF';
const _legacySampleStopIds = {'s1', 's2', 's3', 's4', 's5', 's6', 's7'};
const _legacySampleCollaborators = {'theo', 'mia'};

/// Removes the old sample trip's made-up content (its name, fake
/// collaborators and sample stops) and keeps anything the user added.
/// Other trips come back unchanged.
Trip cleanLegacySampleTrip(Trip t) {
  if (t.code != _legacySampleTripCode) return t;
  return t.copyWith(
    name: t.name == 'Weligama Weekend' ? '$kBrandName Trip' : t.name,
    collaborators: t.collaborators.where((c) => !_legacySampleCollaborators.contains(c)).toList(),
    days: [
      for (final d in t.days)
        d.copyWith(
          stops: d.stops.where((s) => s.custom != null || !_legacySampleStopIds.contains(s.id)).toList(),
        ),
    ],
  );
}

double tripHaversineKm(TripCatalogItem a, TripCatalogItem b) {
  const r = 6371.0;
  double rad(double d) => d * math.pi / 180;
  final dLat = rad(b.lat - a.lat), dLng = rad(b.lng - a.lng);
  final h = math.pow(math.sin(dLat / 2), 2) +
      math.cos(rad(a.lat)) * math.cos(rad(b.lat)) * math.pow(math.sin(dLng / 2), 2);
  return 2 * r * math.asin(math.sqrt(h));
}

/// "45 min", "2 h", "11 h 15 min".
String tripDuration(int mins) {
  if (mins < 60) return '$mins min';
  final h = mins ~/ 60, m = mins % 60;
  return m == 0 ? '$h h' : '$h h $m min';
}

/// Leg between two catalog places: walk if short, tuk-tuk across town, and
/// a drive (at open-road pace beyond the first 25 km) once it's too far for
/// a tuk-tuk, so a longer leg never shows a shorter time.
Leg tripLeg(TripCatalogItem from, TripCatalogItem to) {
  final km = tripHaversineKm(from, to);
  final walk = km <= 1.2;
  final drive = km > 25;
  final mins = math.max(1, (walk ? km * 14 : (drive ? 79 + (km - 25) * 1.6 : km * 3 + 4)).round());
  final dist = km < 1 ? '${(km * 1000).round()} m' : '${km.toStringAsFixed(1)} km';
  return Leg(
    km: km,
    dist: dist,
    mins: mins,
    mode: walk ? 'Walk' : (drive ? 'Drive' : 'Tuk-tuk'),
    icon: walk ? 'Footprints' : (drive ? 'Car' : 'CarTaxiFront'),
    gmaps: 'https://www.google.com/maps/dir/?api=1&origin=${from.lat},${from.lng}'
        '&destination=${to.lat},${to.lng}&travelmode=${walk ? 'walking' : 'driving'}',
  );
}

TripCatalogItem? tripPlace(TripStop stop) {
  final c = stop.custom;
  if (c != null) {
    return TripCatalogItem(
        id: stop.id,
        name: c.name,
        type: c.type,
        icon: c.icon,
        lat: c.lat,
        lng: c.lng,
        cost: c.cost,
        styles: const [],
        hint: '9:00');
  }
  for (final p in tripCatalog) {
    if (p.id == stop.placeId) return p;
  }
  return null;
}

/// Whole-day route in Google Maps (origin → waypoints → destination).
String? tripDayGmaps(List<TripStop> stops) {
  final pts = stops.map(tripPlace).whereType<TripCatalogItem>().toList();
  if (pts.length < 2) return null;
  final o = pts.first, d = pts.last;
  final way = pts.sublist(1, pts.length - 1).map((p) => '${p.lat},${p.lng}').join('|');
  return 'https://www.google.com/maps/dir/?api=1&origin=${o.lat},${o.lng}'
      '&destination=${d.lat},${d.lng}'
      '${way.isNotEmpty ? '&waypoints=${Uri.encodeComponent(way)}' : ''}&travelmode=driving';
}

String tripFmtTime(int mins) {
  var h = mins ~/ 60;
  final m = mins % 60;
  final ap = h >= 12 ? 'PM' : 'AM';
  h = h % 12;
  if (h == 0) h = 12;
  return '$h:${m.toString().padLeft(2, '0')} $ap';
}

String tripFmtRs(int n) {
  if (n == 0) return 'Free';
  return 'Rs ${NumberFormat('#,##0', 'en_US').format(n)}';
}

/// Date for day index [i], derived from the trip's start date.
DateTime tripDayDate(String startDate, int i) =>
    DateTime.parse(startDate).add(Duration(days: i));

/// Local (not UTC) yyyy-MM-dd so the picker's "today" matches the default.
String todayIso() {
  final d = DateTime.now();
  return '${d.year}-${d.month.toString().padLeft(2, '0')}-${d.day.toString().padLeft(2, '0')}';
}

/// `TRP-` + 3 random base36 chars, like the prototype.
String newTripCode() {
  const chars = '0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ';
  final r = math.Random();
  return 'TRP-${List.generate(3, (_) => chars[r.nextInt(chars.length)]).join()}';
}

/// `GRP-` + 6 random base36 chars for a new travel group. The live-location
/// socket is keyed by this code, so it must not repeat across groups (the
/// server also swaps out a code that's already taken).
String newGroupCode() {
  const chars = '0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ';
  final r = math.Random.secure();
  return 'GRP-${List.generate(6, (_) => chars[r.nextInt(chars.length)]).join()}';
}

int _tripUid = 100;

/// Unique id for new stops/days (prototype's `newId`).
String tripNewId(String prefix) =>
    '$prefix${++_tripUid}_${DateTime.now().millisecondsSinceEpoch % 10000}';

/// An invitable person shown on the trip-share sheet — built from a real
/// GroupMember (see trip_share_sheet.dart), not a hardcoded contacts list.
class TripContact {
  final String id;
  final String name;
  final String sub; // email, shown under the name
  final String initial;
  final int color; // ARGB
  const TripContact({
    required this.id,
    required this.name,
    required this.sub,
    required this.initial,
    required this.color,
  });
}

/// Approximate center coordinates for Sri Lankan trip areas / regions, used to
/// plot island-level segment routes on the trip map before stops are added.
const Map<String, ({double lat, double lng})> kRegionCoordinates = {
  'colombo': (lat: 6.9271, lng: 79.8612),
  'negombo': (lat: 7.2008, lng: 79.8737),
  'galle': (lat: 6.0535, lng: 80.2210),
  'unawatuna': (lat: 6.0174, lng: 80.2489),
  'ahangama': (lat: 5.9736, lng: 80.3653),
  'weligama': (lat: 5.9750, lng: 80.4297),
  'mirissa': (lat: 5.9483, lng: 80.4716),
  'hiriketiya': (lat: 5.9638, lng: 80.7069),
  'tangalle': (lat: 6.0240, lng: 80.7911),
  'bentota': (lat: 6.4216, lng: 79.9956),
  'hikkaduwa': (lat: 6.1395, lng: 80.1063),
  'ella': (lat: 6.8667, lng: 81.0466),
  'kandy': (lat: 7.2906, lng: 80.6337),
  'nuwara-eliya': (lat: 6.9497, lng: 80.7891),
  'sigiriya': (lat: 7.9570, lng: 80.7603),
  'dambulla': (lat: 7.8742, lng: 80.6511),
  'anuradhapura': (lat: 8.3114, lng: 80.4037),
  'polonnaruwa': (lat: 7.9403, lng: 81.0188),
  'trincomalee': (lat: 8.5874, lng: 81.2152),
  'arugam-bay': (lat: 6.8406, lng: 81.8364),
  'pasikudah': (lat: 7.9261, lng: 81.5614),
  'yala': (lat: 6.3728, lng: 81.5169),
  'udawalawe': (lat: 6.4389, lng: 80.8886),
  'jaffna': (lat: 9.6615, lng: 80.0255),
};

({double lat, double lng})? tripRegionCoords(String? regionId, String? location) {
  final rid = (regionId ?? '').trim().toLowerCase();
  if (rid.isNotEmpty && kRegionCoordinates.containsKey(rid)) {
    return kRegionCoordinates[rid];
  }
  final loc = (location ?? '').trim().toLowerCase();
  if (loc.isEmpty) return null;
  for (final entry in kRegionCoordinates.entries) {
    final normalized = entry.key.replaceAll('-', ' ');
    if (loc == entry.key || loc == normalized || loc.contains(normalized)) {
      return entry.value;
    }
  }
  return null;
}
