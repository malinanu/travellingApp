// The trip layer's server calls for screens: a trip day's plan from the day
// planner (POST /api/v1/trip-plan/day), route ideas for a new trip (POST
// /api/v1/trip-ideas), a trip day's events (GET /me/trips/{id}/events) and
// feedback on suggestions (POST /me/trips/{id}/feedback).
//
// The last day plan for each trip day is kept on the device and used when
// the server can't be reached. When there's neither, providers answer null
// (or empty) and the screens keep what they showed before.

import 'dart:async';

import 'package:flutter/foundation.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../core/storage/local_store.dart';
import '../../core_engine/todays_plan.dart' show dayKey, planClockProvider;
import '../catalog/sri_lanka_areas.dart';
import '../catalog/trip_catalog.dart';
import '../models/models.dart';
import '../models/trip_plan_models.dart';
import 'match_profile_repository.dart';
import 'repositories.dart';
import 'trips_sync.dart';
import 'package:spotto/core/api/api_error.dart';

/// What a trip day's plan is asked for. Plain values only, so equal
/// questions share one request.
typedef TripDayQuery = ({
  String tripCode,
  String? tripId,
  String date,
  String destinationId,
  double lat,
  double lng,
  String party,
  String pace,
  String interests,
  int budgetTier,
  String exclude,
});

/// The question for [dayIndex] of [trip] (on [date] when given, else that
/// day's own date), or null when the day has no destination.
TripDayQuery? tripDayQueryFor(Trip trip, int dayIndex, {String? date}) {
  if (dayIndex < 0 || dayIndex >= trip.days.length) return null;
  final dest = tripDayDestination(trip, dayIndex);
  if (dest == null) return null;
  final exclude = {
    for (final d in trip.days)
      for (final s in d.stops)
        if (s.placeId.isNotEmpty && !s.placeId.startsWith('gplace_')) s.placeId,
  }.toList()
    ..sort();
  return (
    tripCode: trip.code,
    tripId: trip.serverId,
    date: date ?? isoDate(tripDayDate(trip.startDate, dayIndex)),
    destinationId: dest.destinationId,
    lat: dest.lat,
    lng: dest.lng,
    party: trip.party ?? '',
    pace: trip.pace ?? '',
    interests: trip.interests.join(','),
    budgetTier: trip.budgetTier ?? 0,
    exclude: exclude.join(','),
  );
}

List<String> _split(String s) => [for (final p in s.split(',')) if (p.isNotEmpty) p];

/// The day planner's request body (spec: POST /trip-plan/day).
Map<String, dynamic> dayPlanRequestBody(TripDayQuery q) => {
      'date': q.date,
      'destinationId': q.destinationId,
      'lat': q.lat,
      'lng': q.lng,
      if (q.party.isNotEmpty) 'party': q.party,
      if (q.interests.isNotEmpty) 'interests': _split(q.interests),
      if (q.budgetTier > 0) 'budgetTier': q.budgetTier,
      if (q.pace.isNotEmpty) 'pace': q.pace,
      if (q.exclude.isNotEmpty) 'excludePlaceIds': _split(q.exclude),
      'tripId': ?q.tripId,
    };

/// A day plan, and whether it is the device's saved copy (offline).
class DayPlanResult {
  final DayPlan plan;
  final bool fromCache;
  const DayPlanResult(this.plan, {this.fromCache = false});
}

const _kMaxCachedDayPlans = 40;

/// Keeps [body] as the last plan for one trip day ([key]), dropping the
/// oldest entries past [_kMaxCachedDayPlans].
Future<void> cacheDayPlan(LocalStore store, String key, Object? body, {DateTime? now}) async {
  if (body is! Map) return;
  final all = Map<String, dynamic>.from(store.getJson(StoreKeys.tripDayPlans) ?? const {});
  all[key] = {'at': (now ?? DateTime.now()).millisecondsSinceEpoch, 'body': body};
  if (all.length > _kMaxCachedDayPlans) {
    int at(Object? v) => v is Map && v['at'] is num ? (v['at'] as num).toInt() : 0;
    final keys = all.keys.toList()..sort((a, b) => at(all[a]).compareTo(at(all[b])));
    for (final k in keys.take(all.length - _kMaxCachedDayPlans)) {
      all.remove(k);
    }
  }
  try {
    await store.setJson(StoreKeys.tripDayPlans, all);
  } catch (e) {
    logFailure('day plan cache write', e);
  }
}

/// The saved plan for one trip day, or null.
DayPlan? readCachedDayPlan(LocalStore store, String key) {
  final entry = store.getJson(StoreKeys.tripDayPlans)?[key];
  if (entry is! Map) return null;
  try {
    return DayPlan.fromJson(entry['body']);
  } catch (_) {
    return null;
  }
}

String dayPlanCacheKey(TripDayQuery q) => '${q.tripCode}|${q.date}';

/// POSTs to the first of [paths] the server has; once none is there, stops
/// asking for the rest of the session.
Future<Object?> Function(Map<String, dynamic> body) _postToFirst(Ref ref, List<String> paths) {
  final dio = ref.watch(apiProvider).dio;
  var missing = false;
  return (body) async {
    if (missing) throw StateError('not on this server yet');
    try {
      return (await postFirstFound(dio, paths, body)).data;
    } catch (e) {
      if (isMissingEndpoint(e)) missing = true;
      rethrow;
    }
  };
}

/// Calls the day planner; overridable in tests.
final dayPlanFetcherProvider =
    Provider<Future<Object?> Function(Map<String, dynamic> body)>((ref) => _postToFirst(ref, kTripPlanDayPaths));

/// A trip day's plan: the server's, else the saved copy, else null (the
/// day view then suggests places as it did before).
final tripDayPlanProvider = FutureProvider.autoDispose.family<DayPlanResult?, TripDayQuery>((ref, q) async {
  final store = ref.read(localStoreProvider);
  final key = dayPlanCacheKey(q);
  try {
    final body = await ref.read(dayPlanFetcherProvider)(dayPlanRequestBody(q));
    final plan = DayPlan.fromJson(body);
    unawaited(cacheDayPlan(store, key, body));
    return DayPlanResult(plan);
  } catch (e) {
    final cached = readCachedDayPlan(store, key);
    return cached == null ? null : DayPlanResult(cached, fromCache: true);
  }
});

typedef TripEventsQuery = ({String tripId, String date});

/// Events running at a trip day's stop; empty when there are none or the
/// server can't say.
final tripDayEventsProvider =
    FutureProvider.autoDispose.family<List<ExperienceListing>, TripEventsQuery>((ref, q) async {
  if (!ref.read(authProvider)) return const [];
  try {
    return parseTripEvents(await ref.read(tripsApiProvider).events(q.tripId, q.date));
  } catch (_) {
    return const [];
  }
});

/// What route ideas are asked for.
typedef TripIdeasQuery = ({int days, int month, String party, String interests});

/// Calls the route ideas endpoint; overridable in tests.
final tripIdeasFetcherProvider =
    Provider<Future<Object?> Function(Map<String, dynamic> body)>((ref) => _postToFirst(ref, kTripIdeasPaths));

/// Up to three route ideas for a new trip; empty when the server has none
/// or can't be reached.
final tripIdeasProvider = FutureProvider.autoDispose.family<List<TripRouteIdea>, TripIdeasQuery>((ref, q) async {
  try {
    final body = await ref.read(tripIdeasFetcherProvider)({
      'days': q.days,
      'month': q.month,
      if (q.party.isNotEmpty) 'party': q.party,
      'interests': _split(q.interests),
    });
    return parseTripIdeas(body).take(3).toList();
  } catch (_) {
    return const [];
  }
});

/// A route idea as the trip's area segments, over [totalDays] days: each
/// stop takes its nights, and the last stop runs to the end of the trip.
List<TripSegment> segmentsForRoute(TripRouteIdea idea, int totalDays) {
  final out = <TripSegment>[];
  var day = 1;
  for (final (i, s) in idea.stops.indexed) {
    if (day > totalDays) break;
    final last = i == idea.stops.length - 1;
    final end = last ? totalDays : (day + s.nights - 1).clamp(day, totalDays);
    final name = destinationName(s.destinationId);
    out.add(TripSegment(id: 'seg_${day}_${s.destinationId}', location: name, regionId: s.destinationId, startDay: day, endDay: end));
    day = end + 1;
  }
  return out;
}

/// A destination id as a place name ("nuwara-eliya" -> "Nuwara Eliya").
String destinationName(String id) {
  final area = SriLankaAreas.byId(id);
  if (area != null) return area.name;
  return id
      .split(RegExp(r'[-_]'))
      .where((w) => w.isNotEmpty)
      .map((w) => '${w[0].toUpperCase()}${w.substring(1)}')
      .join(' ');
}

/// Tells the server what the traveller did with a suggestion (pick, skip
/// or swap). Only for a trip the server knows, when signed in; never fails.
Future<void> sendTripFeedback(
  WidgetRef ref, {
  required Trip trip,
  required String placeId,
  required String action,
  required String slot,
  required String date,
}) async {
  final id = trip.serverId;
  if (id == null || !ref.read(authProvider)) return;
  try {
    await ref.read(tripsApiProvider).feedback(id, placeId: placeId, action: action, slot: slot, date: date);
  } catch (e) {
    debugPrint('trip feedback not sent: ${describeError(e)}');
  }
}

/// Whether the match profile says the user is visiting (piece E adds
/// `user_kind`; older servers don't send it).
bool isVisitorProfile(Map<String, dynamic>? profile) {
  final answers = profile?['answers'];
  final kind = profile?['user_kind'] ?? profile?['userKind'] ?? (answers is Map ? answers['user_kind'] : null);
  return kind is String && kind.toLowerCase() == 'visitor';
}

/// The trip day Discover's Today's plan opens on.
typedef TripToday = ({Trip trip, int dayIndex, String date});

/// Today's day of the current trip, when the trip covers today; for a
/// visitor whose trip hasn't started yet, its first day's stop (planned for
/// today). Null otherwise, or when that day has no destination.
final tripTodayProvider = Provider<TripToday?>((ref) {
  final trip = ref.watch(tripProvider);
  if (trip.days.isEmpty) return null;
  final start = DateTime.tryParse(trip.startDate);
  if (start == null) return null;
  final now = ref.watch(planClockProvider)();
  final ix = DateTime.utc(now.year, now.month, now.day).difference(DateTime.utc(start.year, start.month, start.day)).inDays;
  int? dayIndex;
  if (ix >= 0 && ix < trip.days.length) {
    dayIndex = ix;
  } else if (ix < 0 && isVisitorProfile(ref.watch(matchProfileProvider).profile)) {
    dayIndex = 0;
  }
  if (dayIndex == null || tripDayDestination(trip, dayIndex) == null) return null;
  return (trip: trip, dayIndex: dayIndex, date: dayKey(now));
});
