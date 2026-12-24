// Multi-trip sync with the server's trips API (GET/POST/PUT/DELETE
// /me/trips). The device keeps every trip in full (LocalStore, see
// SavedTripsNotifier); the server holds each trip's details, its stops (the
// areas it visits) and its items (what's planned each day), so trips follow
// the user to another device. The current trip still syncs whole through
// /me/trip (TripNotifier), so it is never created here.
//
// Everything here is best effort: when the server doesn't have these
// endpoints yet (404/405) or can't be reached, the app keeps working from
// the device copy exactly as before.

import 'package:dio/dio.dart';

import '../catalog/sri_lanka_areas.dart';
import '../catalog/trip_catalog.dart';
import '../models/trip_plan_models.dart' show slotForMinutes, parseHhMm;

/// Where the trips API may live. The first one that answers is kept.
const kTripsPaths = ['/me/trips', '/api/v1/me/trips'];

/// The day planner, then its other possible mount point.
const kTripPlanDayPaths = ['/api/v1/trip-plan/day', '/trip-plan/day'];

/// Route ideas for a new trip.
const kTripIdeasPaths = ['/api/v1/trip-ideas', '/trip-ideas'];

/// True when the server doesn't have the endpoint (yet).
bool isMissingEndpoint(Object e) =>
    e is DioException && (e.response?.statusCode == 404 || e.response?.statusCode == 405);

/// POSTs [data] to the first of [paths] the server has. Rethrows the last
/// error (a missing endpoint on every path, or any other failure at once).
Future<Response<dynamic>> postFirstFound(Dio dio, List<String> paths, Object? data) async {
  Object? last;
  for (final p in paths) {
    try {
      return await dio.post(p, data: data);
    } catch (e) {
      if (!isMissingEndpoint(e)) rethrow;
      last = e;
    }
  }
  throw last ?? StateError('no path');
}

String isoDate(DateTime d) =>
    '${d.year.toString().padLeft(4, '0')}-${d.month.toString().padLeft(2, '0')}-${d.day.toString().padLeft(2, '0')}';

DateTime? _parseDay(Object? v) {
  if (v is! String || v.length < 10) return null;
  final d = DateTime.tryParse(v.substring(0, 10));
  return d == null ? null : DateTime(d.year, d.month, d.day);
}

/// Whole days from [from] to [to].
int _daysBetween(DateTime from, DateTime to) =>
    DateTime.utc(to.year, to.month, to.day).difference(DateTime.utc(from.year, from.month, from.day)).inDays;

/// The trip's last day, yyyy-MM-dd.
String tripEndDate(Trip t) => isoDate(tripDayDate(t.startDate, (t.days.length - 1).clamp(0, 9999)));

/// The area a trip day is in: a canonical destination where one matches.
({String destinationId, String label, double lat, double lng})? tripDayDestination(Trip t, int dayIndex) {
  final rid = (t.effectiveRegionId(dayIndex) ?? '').trim();
  final loc = (t.effectiveLocation(dayIndex) ?? '').trim();
  if (rid.isEmpty && loc.isEmpty) return null;
  final area = SriLankaAreas.resolve(rid) ?? SriLankaAreas.resolve(loc);
  if (area != null) {
    return (destinationId: area.id, label: loc.isNotEmpty ? loc : area.name, lat: area.lat, lng: area.lng);
  }
  final c = tripRegionCoords(rid, loc);
  if (c == null) return null;
  final id = rid.isNotEmpty ? rid.toLowerCase() : loc.toLowerCase().replaceAll(RegExp(r'[^a-z0-9]+'), '-');
  return (destinationId: id, label: loc.isNotEmpty ? loc : rid, lat: c.lat, lng: c.lng);
}

/// The trip's stops for the server: one per run of days in the same area.
List<Map<String, dynamic>> serverStopsFor(Trip t) {
  final out = <Map<String, dynamic>>[];
  String? runId;
  for (var i = 0; i < t.days.length; i++) {
    final d = tripDayDestination(t, i);
    final date = isoDate(tripDayDate(t.startDate, i));
    if (d == null) {
      runId = null;
      continue;
    }
    if (runId == d.destinationId && out.isNotEmpty) {
      out.last['endDate'] = date;
      continue;
    }
    runId = d.destinationId;
    out.add({
      'id': 'st_${i + 1}_${d.destinationId}',
      'destinationId': d.destinationId,
      'lat': d.lat,
      'lng': d.lng,
      'startDate': date,
      'endDate': date,
      'baseLabel': d.label,
    });
  }
  return out;
}

/// A stop's custom name, from the app's or the server's shape.
String _customName(Object? custom) {
  if (custom is Map) return (custom['name'] as String?) ?? '';
  if (custom is String) return custom;
  return '';
}

/// What identifies one planned item, on either side.
String tripItemKey(Map<String, dynamic> item) => [
      item['date'] ?? '',
      item['time'] is num ? (item['time'] as num).toInt() : '',
      item['placeId'] ?? '',
      item['contentId'] ?? '',
      _customName(item['custom']),
    ].join('|');

/// The trip's day stops as server items.
List<Map<String, dynamic>> serverItemsFor(Trip t) => [
      for (var i = 0; i < t.days.length; i++)
        for (final s in t.days[i].stops)
          {
            'date': isoDate(tripDayDate(t.startDate, i)),
            'slot': slotForMinutes(s.time),
            'time': s.time,
            if (s.placeId.isNotEmpty) 'placeId': s.placeId,
            if ((s.contentId ?? '').isNotEmpty) 'contentId': s.contentId,
            if (s.custom != null && s.placeId.isEmpty && (s.contentId ?? '').isEmpty) 'custom': s.custom!.toJson(),
            if (s.skipped) 'skipped': true,
          },
    ];

/// The trip's details for PUT /me/trips/{id}.
Map<String, dynamic> serverTripDetails(Trip t) => {
      'name': t.name,
      'startDate': t.startDate,
      'endDate': tripEndDate(t),
      'party': ?t.party,
      if (t.interests.isNotEmpty) 'interests': t.interests,
      'budgetTier': ?t.budgetTier,
      'pace': ?t.pace,
    };

/// What to change on the server so its items match [local]: the ones to
/// add, the server ids to delete, and skipped flags to patch.
({List<Map<String, dynamic>> add, List<String> delete, Map<String, bool> skip}) diffTripItems(
    List<Map<String, dynamic>> local, List<Map<String, dynamic>> server) {
  final byKey = <String, List<Map<String, dynamic>>>{};
  for (final s in server) {
    byKey.putIfAbsent(tripItemKey(s), () => []).add(s);
  }
  final add = <Map<String, dynamic>>[];
  final skip = <String, bool>{};
  for (final l in local) {
    final bucket = byKey[tripItemKey(l)];
    if (bucket == null || bucket.isEmpty) {
      add.add(l);
      continue;
    }
    final s = bucket.removeAt(0);
    final want = l['skipped'] == true;
    final id = s['id'];
    if ((s['skipped'] == true) != want && id is String) skip[id] = want;
  }
  final delete = [
    for (final rest in byKey.values)
      for (final s in rest)
        if (s['id'] is String) s['id'] as String,
  ];
  return (add: add, delete: delete, skip: skip);
}

/// Builds the app's trip from a server trip. [base] is the device's copy of
/// the same trip (its code, collaborators and inspirations are kept).
/// Null when the server trip has no id or start date.
Trip? tripFromServer(Map<String, dynamic> j, {Trip? base}) {
  final id = j['id'];
  final start = _parseDay(j['startDate']);
  if (id is! String || id.isEmpty || start == null) return null;
  final stops = [for (final s in (j['stops'] is List ? j['stops'] as List : const [])) if (s is Map) s];
  final items = [for (final s in (j['items'] is List ? j['items'] as List : const [])) if (s is Map) s];

  final end = _parseDay(j['endDate']) ??
      [
        for (final s in stops) _parseDay(s['endDate']),
        for (final it in items) _parseDay(it['date']),
      ].fold<DateTime>(start, (a, d) => d != null && d.isAfter(a) ? d : a);
  final dayCount = (_daysBetween(start, end) + 1).clamp(1, 120);

  final segments = <TripSegment>[];
  for (final s in stops) {
    final from = _parseDay(s['startDate']);
    final to = _parseDay(s['endDate']) ?? from;
    if (from == null || to == null) continue;
    final a = (_daysBetween(start, from) + 1).clamp(1, dayCount);
    final b = (_daysBetween(start, to) + 1).clamp(a, dayCount);
    final destId = s['destinationId'] is String ? s['destinationId'] as String : '';
    final label = s['baseLabel'] is String && (s['baseLabel'] as String).isNotEmpty
        ? s['baseLabel'] as String
        : (SriLankaAreas.byId(destId)?.name ?? destId);
    if (label.isEmpty) continue;
    segments.add(TripSegment(
      id: s['id'] is String ? s['id'] as String : 'seg_${a}_$b',
      location: label,
      regionId: destId.isEmpty ? null : destId,
      startDay: a,
      endDay: b,
    ));
  }
  segments.sort((x, y) => x.startDay.compareTo(y.startDay));

  final dayStops = List.generate(dayCount, (_) => <TripStop>[]);
  for (final it in items) {
    final d = _parseDay(it['date']);
    if (d == null) continue;
    final ix = _daysBetween(start, d);
    if (ix < 0 || ix >= dayCount) continue;
    final placeId = it['placeId'] is String ? it['placeId'] as String : '';
    final contentId = it['contentId'] is String && (it['contentId'] as String).isNotEmpty ? it['contentId'] as String : null;
    final rawCustom = it['custom'];
    CustomStopInfo? custom;
    if (rawCustom is Map && rawCustom['name'] is String) {
      try {
        custom = CustomStopInfo.fromJson(Map<String, dynamic>.from(rawCustom));
      } catch (_) {
        custom = CustomStopInfo(name: rawCustom['name'] as String);
      }
    } else if (rawCustom is String && rawCustom.isNotEmpty) {
      custom = CustomStopInfo(name: rawCustom);
    }
    if (placeId.isEmpty && contentId == null && custom == null) continue;
    final rawTime = it['time'];
    final time = rawTime is num ? rawTime.toInt() : (rawTime is String ? parseHhMm(rawTime) : null) ?? 9 * 60;
    dayStops[ix].add(TripStop(
      id: it['id'] is String ? it['id'] as String : tripNewId('s'),
      placeId: placeId,
      time: time.clamp(0, 24 * 60 - 1),
      by: it['by'] is String ? it['by'] as String : null,
      custom: custom,
      skipped: it['skipped'] == true,
      kind: contentId != null ? TripStop.kindAudioGuide : null,
      contentId: contentId,
    ));
  }

  final baseDays = base?.days ?? const <TripDay>[];
  final days = <TripDay>[
    for (var i = 0; i < dayCount; i++)
      () {
        final seg = segments.where((s) => s.containsDayIndex(i)).firstOrNull;
        final stopsForDay = dayStops[i]..sort((a, b) => a.time.compareTo(b.time));
        final keep = i < baseDays.length ? baseDays[i] : null;
        return TripDay(
          id: keep?.id ?? tripNewId('d'),
          stops: stopsForDay,
          location: seg?.location,
          regionId: seg?.regionId,
          skipped: keep?.skipped ?? false,
        );
      }(),
  ];

  final interests = [
    for (final i in (j['interests'] is List ? j['interests'] as List : const []))
      if (i is String) i,
  ];
  return Trip(
    name: j['name'] is String && (j['name'] as String).trim().isNotEmpty ? j['name'] as String : (base?.name ?? 'Trip'),
    code: base?.code ?? newTripCode(),
    startDate: isoDate(start),
    collaborators: base?.collaborators ?? const [],
    days: days,
    segments: segments,
    inspirations: base?.inspirations ?? const [],
    serverId: id,
    serverUpdatedAt: j['updatedAt'] is String ? j['updatedAt'] as String : null,
    party: j['party'] is String ? j['party'] as String : base?.party,
    pace: j['pace'] is String ? j['pace'] as String : base?.pace,
    interests: interests.isNotEmpty ? interests : (base?.interests ?? const []),
    budgetTier: (j['budgetTier'] as num?)?.toInt() ?? base?.budgetTier,
  );
}

/// Folds the server's trips into the device's. The current trip is only
/// given its server id (it syncs through /me/trip); trips with local edits
/// not yet sent ([dirty]) are kept as they are; others take the server's
/// newer copy. Server trips the device doesn't have are added; synced trips
/// the server no longer has were deleted elsewhere and are dropped.
/// Returns the merged list and the codes of trips to send up.
({List<Trip> trips, Set<String> push}) mergeServerTrips(
  List<Trip> local,
  List<Map<String, dynamic>> server, {
  required String currentCode,
  Set<String> dirty = const {},
}) {
  final out = [...local];
  final push = <String>{};
  final seenIds = <String>{};
  for (final s in server) {
    final id = s['id'];
    if (id is! String || id.isEmpty) continue;
    seenIds.add(id);
    var ix = out.indexWhere((t) => t.serverId == id);
    if (ix < 0) {
      // A trip made on this device before it had a server id.
      ix = out.indexWhere((t) => t.serverId == null && t.name == s['name'] && t.startDate == s['startDate']);
      if (ix >= 0) {
        out[ix] = out[ix].copyWith(serverId: id);
        if (out[ix].code != currentCode) push.add(out[ix].code);
        continue;
      }
      final fresh = tripFromServer(s);
      if (fresh != null) out.add(fresh);
      continue;
    }
    final t = out[ix];
    if (t.code == currentCode || dirty.contains(t.code)) continue;
    if (s['updatedAt'] != null && s['updatedAt'] == t.serverUpdatedAt) continue;
    final next = tripFromServer(s, base: t);
    if (next != null) out[ix] = next;
  }
  out.removeWhere((t) =>
      t.serverId != null && !seenIds.contains(t.serverId) && t.code != currentCode && !dirty.contains(t.code));
  for (final t in out) {
    if (t.code == currentCode) continue;
    if (t.serverId == null || dirty.contains(t.code)) push.add(t.code);
  }
  return (trips: out, push: push);
}

/// The trips API over [dio]. Remembers where it lives, and stops trying
/// for the session once the server shows it doesn't have it.
class TripsApi {
  TripsApi(this.dio);
  final Dio dio;

  String? _base;
  bool _missing = false;

  bool get unavailable => _missing;

  Map<String, dynamic>? _asMap(Object? v) => v is Map ? Map<String, dynamic>.from(v) : null;

  /// The user's trips, or null when the API isn't there.
  Future<List<Map<String, dynamic>>?> list() async {
    if (_missing) return null;
    for (final p in _base == null ? kTripsPaths : [_base!]) {
      try {
        final res = await dio.get(p);
        _base = p;
        final trips = _asMap(res.data)?['trips'];
        return [
          for (final t in (trips is List ? trips : const []))
            ?_asMap(t),
        ];
      } catch (e) {
        if (!isMissingEndpoint(e)) rethrow;
      }
    }
    _missing = true;
    return null;
  }

  Future<String?> _ensureBase() async {
    if (_base != null) return _base;
    await list();
    return _base;
  }

  /// Sends [t] up: creates it (when it has no server id) or updates its
  /// details and stops, and, with [items], its day items. Returns the trip
  /// with its server id and updatedAt, or null when nothing could be sent.
  Future<Trip?> push(Trip t, {bool items = true}) async {
    final base = await _ensureBase();
    if (base == null) return null;
    Map<String, dynamic>? doc;
    var id = t.serverId;
    if (id != null) {
      try {
        doc = _asMap((await dio.put('$base/$id', data: serverTripDetails(t))).data);
      } on DioException catch (e) {
        // Deleted on another device: make it again below.
        if (e.response?.statusCode != 404) rethrow;
        id = null;
      }
    }
    if (id == null) {
      if (!items) return null; // the current trip is never created here
      final created = _asMap((await dio.post(base, data: {
        'name': t.name,
        'startDate': t.startDate,
        'endDate': tripEndDate(t),
        'stops': serverStopsFor(t),
      }))
          .data);
      final newId = created?['id'];
      if (newId is! String || newId.isEmpty) return null;
      id = newId;
      doc = created;
      if (t.party != null || t.pace != null || t.interests.isNotEmpty || t.budgetTier != null) {
        doc = _asMap((await dio.put('$base/$id', data: serverTripDetails(t))).data) ?? doc;
      }
    }
    doc = _asMap((await dio.put('$base/$id/stops', data: {'stops': serverStopsFor(t)})).data) ?? doc;

    if (items) {
      final serverItems = [
        for (final it in (doc?['items'] is List ? doc!['items'] as List : const []))
          ?_asMap(it),
      ];
      final diff = diffTripItems(serverItemsFor(t), serverItems);
      var ops = 0;
      const maxOps = 80;
      for (final del in diff.delete) {
        if (++ops > maxOps) break;
        await dio.delete('$base/$id/items/$del');
      }
      for (final e in diff.skip.entries) {
        if (++ops > maxOps) break;
        await dio.patch('$base/$id/items/${e.key}', data: {'skipped': e.value});
      }
      for (final add in diff.add) {
        if (++ops > maxOps) break;
        await dio.post('$base/$id/items', data: add);
      }
      if (ops > 0) {
        try {
          doc = _asMap((await dio.get('$base/$id')).data) ?? doc;
        } catch (_) {}
      }
    }
    final updatedAt = doc?['updatedAt'];
    return t.copyWith(serverId: id, serverUpdatedAt: updatedAt is String ? updatedAt : null);
  }

  Future<void> delete(String serverId) async {
    final base = await _ensureBase();
    if (base == null) return;
    try {
      await dio.delete('$base/$serverId');
    } on DioException catch (e) {
      if (e.response?.statusCode != 404) rethrow;
    }
  }

  /// POST /me/trips/{id}/feedback: what the traveller did with a suggestion.
  Future<void> feedback(String serverId,
      {required String placeId, required String action, required String slot, required String date}) async {
    final base = await _ensureBase();
    if (base == null) return;
    await dio.post('$base/$serverId/feedback',
        data: {'placeId': placeId, 'action': action, 'slot': slot, 'date': date});
  }

  /// GET /me/trips/{id}/events?date=: the raw body.
  Future<Object?> events(String serverId, String date) async {
    final base = await _ensureBase();
    if (base == null) return null;
    final res = await dio.get('$base/$serverId/events', queryParameters: {'date': date});
    return res.data;
  }
}
