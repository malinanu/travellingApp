// Responses of the trip layer's server endpoints: the day planner
// (POST /api/v1/trip-plan/day), route ideas (POST /api/v1/trip-ideas) and a
// trip day's events (GET /me/trips/{id}/events). Parsing is defensive: an
// unknown or missing field never throws, only a body that isn't the expected
// shape at all does (callers then fall back to what the app did before).

import 'models.dart';

/// One suggested place in a day-plan slot (a /match result).
class TripPick {
  final Place place;
  final int percent;
  final double distanceKm;
  final String? label;

  /// Why it fits, best first.
  final List<String> reasons;

  const TripPick({
    required this.place,
    required this.percent,
    required this.distanceKm,
    this.label,
    this.reasons = const [],
  });

  /// Null when the result has no usable place.
  static TripPick? tryParse(Object? raw) {
    if (raw is! Map) return null;
    final placeJson = raw['place'];
    if (placeJson is! Map) return null;
    final Place place;
    try {
      place = Place.fromJson(Map<String, dynamic>.from(placeJson));
    } catch (_) {
      return null;
    }
    if (place.id.isEmpty) return null;
    return TripPick(
      place: place,
      percent: (raw['matchPercent'] as num?)?.toInt() ?? 0,
      distanceKm: (raw['distanceKm'] as num?)?.toDouble() ?? 0,
      label: raw['label'] is String ? raw['label'] as String : null,
      reasons: [
        for (final t in (raw['reasonTexts'] is List ? raw['reasonTexts'] as List : const []))
          if (t is String && t.isNotEmpty) t,
      ],
    );
  }
}

/// One slot of a planned day (morning, lunch, ...), with up to 3 picks.
class DayPlanSlot {
  /// Server slot id, e.g. "slot_morning".
  final String slot;

  /// "HH:mm".
  final String time;
  final String? occasion;
  final List<TripPick> picks;

  const DayPlanSlot({required this.slot, required this.time, this.occasion, this.picks = const []});

  /// [time] as minutes since midnight (09:00 when unreadable).
  int get minutes => parseHhMm(time) ?? 9 * 60;

  static DayPlanSlot? tryParse(Object? raw) {
    if (raw is! Map) return null;
    final slot = raw['slot'];
    if (slot is! String || slot.isEmpty) return null;
    return DayPlanSlot(
      slot: slot,
      time: raw['time'] is String ? raw['time'] as String : '',
      occasion: raw['occasion'] is String ? raw['occasion'] as String : null,
      picks: [
        for (final p in (raw['picks'] is List ? raw['picks'] as List : const []))
          ?TripPick.tryParse(p),
      ],
    );
  }
}

/// A day planner response.
class DayPlan {
  final String date;
  final String? destinationId;
  final List<DayPlanSlot> slots;
  final Map<String, dynamic>? weather;

  const DayPlan({required this.date, this.destinationId, this.slots = const [], this.weather});

  /// Throws on a body that isn't a day plan (no `slots` list).
  factory DayPlan.fromJson(Object? body) {
    final m = body as Map;
    final slots = m['slots'] as List;
    return DayPlan(
      date: m['date'] is String ? m['date'] as String : '',
      destinationId: m['destinationId'] is String ? m['destinationId'] as String : null,
      slots: [for (final s in slots) ?DayPlanSlot.tryParse(s)],
      weather: m['weather'] is Map ? Map<String, dynamic>.from(m['weather'] as Map) : null,
    );
  }

  bool get hasPicks => slots.any((s) => s.picks.isNotEmpty);
}

/// One stop of a suggested route.
typedef RouteStop = ({String destinationId, int nights});

/// A suggested route for a new trip (POST /api/v1/trip-ideas).
class TripRouteIdea {
  final String title;
  final List<RouteStop> stops;
  final String why;

  const TripRouteIdea({required this.title, required this.stops, this.why = ''});

  int get nights => stops.fold(0, (a, s) => a + s.nights);

  static TripRouteIdea? tryParse(Object? raw) {
    if (raw is! Map) return null;
    final stops = <RouteStop>[
      for (final s in (raw['stops'] is List ? raw['stops'] as List : const []))
        if (s is Map && s['destinationId'] is String && (s['destinationId'] as String).isNotEmpty)
          (destinationId: s['destinationId'] as String, nights: ((s['nights'] as num?)?.toInt() ?? 1).clamp(1, 60)),
    ];
    if (stops.isEmpty) return null;
    return TripRouteIdea(
      title: raw['title'] is String ? raw['title'] as String : '',
      stops: stops,
      why: raw['why'] is String ? raw['why'] as String : '',
    );
  }
}

/// Throws on a body that has no `routes` list.
List<TripRouteIdea> parseTripIdeas(Object? body) {
  final routes = (body as Map)['routes'] as List;
  return [for (final r in routes) ?TripRouteIdea.tryParse(r)];
}

/// A trip day's events (GET /me/trips/{id}/events). Each entry may be an
/// experience listing (with a `service`) or a plain event; entries that
/// can't be read are skipped. Throws on a body with no `events` list.
List<ExperienceListing> parseTripEvents(Object? body) {
  final events = (body as Map)['events'] as List;
  final out = <ExperienceListing>[];
  final seen = <String>{};
  for (final e in events) {
    if (e is! Map) continue;
    try {
      final json = Map<String, dynamic>.from(e);
      final item = json['service'] is Map ? ExperienceListing.fromJson(json) : ExperienceListing.fromEventJson(json);
      if (item.service.name.isEmpty) continue;
      if (item.service.id.isNotEmpty && !seen.add(item.service.id)) continue;
      out.add(item);
    } catch (_) {}
  }
  return out;
}

/// "09:30" -> 570; null when it isn't HH:mm.
int? parseHhMm(String s) {
  final parts = s.trim().split(':');
  if (parts.length < 2) return null;
  final h = int.tryParse(parts[0]);
  final m = int.tryParse(parts[1]);
  if (h == null || m == null || h < 0 || h > 23 || m < 0 || m > 59) return null;
  return h * 60 + m;
}

/// A slot id as the traveller reads it.
String slotLabel(String slot) => switch (slot) {
      'slot_early' => 'Early',
      'slot_morning' => 'Morning',
      'slot_lunch' => 'Lunch',
      'slot_afternoon' => 'Afternoon',
      'slot_sunset' => 'Sunset',
      'slot_dinner' => 'Dinner',
      _ => slot.startsWith('slot_') && slot.length > 5
          ? '${slot[5].toUpperCase()}${slot.substring(6).replaceAll('_', ' ')}'
          : slot,
    };

/// The slot a stop at [minutes] falls in (for trip items).
String slotForMinutes(int minutes) {
  if (minutes < 8 * 60) return 'slot_early';
  if (minutes < 11 * 60 + 30) return 'slot_morning';
  if (minutes < 14 * 60) return 'slot_lunch';
  if (minutes < 17 * 60) return 'slot_afternoon';
  if (minutes < 19 * 60) return 'slot_sunset';
  return 'slot_dinner';
}

/// Who's travelling (Trip.party), in the order the new-trip flow offers them.
const kTripParties = <(String, String)>[
  ('solo', 'Solo'),
  ('couple', 'Couple'),
  ('family', 'Family'),
  ('friends', 'Friends'),
];

/// Trip.pace values.
const kTripPaces = <(String, String)>[
  ('relaxed', 'Relaxed'),
  ('balanced', 'Balanced'),
  ('packed', 'Packed'),
];

/// Visitor interests (taxonomy `interest_chips`, int_*), with their labels.
const kVisitorInterests = <(String, String)>[
  ('int_heritage_temples', 'Temples & heritage'),
  ('int_wildlife', 'Wildlife'),
  ('int_beaches', 'Beaches'),
  ('int_hiking', 'Hiking'),
  ('int_surfing', 'Surfing'),
  ('int_tea_country', 'Tea country'),
  ('int_viewpoints', 'Viewpoints'),
  ('int_markets', 'Markets'),
  ('int_culture_shows', 'Culture shows'),
  ('int_wellness_ayurveda', 'Wellness & Ayurveda'),
  ('int_food_trails', 'Food trails'),
];
