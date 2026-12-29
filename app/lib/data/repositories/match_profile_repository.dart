// The locals onboarding answers and the matching profile (GET/PUT
// /me/match-profile). The server computes the profile (defaults for skipped
// questions, sliders, affinity, completion); the app keeps the last
// response on the device so the router knows onboarding is done and
// "Edit your vibe" opens with the user's picks.
//
// Onboarding runs before sign-in on a first launch, so answers given while
// signed out are kept as a pending PUT body and sent once there is an
// account (syncAfterSignIn). A returning account that already has a
// profile keeps it.

import 'dart:async';

import 'package:dio/dio.dart';
import 'package:flutter/foundation.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../core/storage/local_store.dart';
import 'repositories.dart';
import 'package:spotto/core/api/api_error.dart';

const kMatchProfilePath = '/me/match-profile';

/// Who the profile is for (server matchprofile.KindLocal / KindVisitor):
/// the first onboarding question, "Are you living in Sri Lanka or visiting?".
const kUserKindLocal = 'local';
const kUserKindVisitor = 'visitor';

/// A visitor's last day as the server stores it (visit_until, YYYY-MM-DD).
String visitDateString(DateTime d) =>
    '${d.year.toString().padLeft(4, '0')}-${d.month.toString().padLeft(2, '0')}-${d.day.toString().padLeft(2, '0')}';

/// Parses a visit_until value; null for anything that isn't YYYY-MM-DD.
DateTime? parseVisitDate(Object? v) {
  if (v is! String) return null;
  final m = RegExp(r'^(\d{4})-(\d{2})-(\d{2})$').firstMatch(v.trim());
  if (m == null) return null;
  final d = DateTime(int.parse(m.group(1)!), int.parse(m.group(2)!), int.parse(m.group(3)!));
  return visitDateString(d) == v.trim() ? d : null;
}

/// Question IDs (server internal/matchprofile).
abstract final class OnboardingQuestion {
  static const area = 'U1';
  static const company = 'U2';
  static const photos = 'U3';
  static const thisOrThat = 'U4';
  static const budget = 'U5';
  static const food = 'U6';
  static const interests = 'U7';
  static const energyPair = 'U4.energy';
  static const stylePair = 'U4.style';
  static const crowdPair = 'U4.crowd';
  static const dietary = 'U6.dietary';
  static const alcohol = 'U6.alcohol';

  static const all = [area, company, photos, thisOrThat, budget, food, interests];
}

/// The user's onboarding answers; null fields were not answered.
@immutable
class MatchAnswers {
  final String? homeArea;
  final String? workArea; // "" = works from home
  final List<String>? company;
  final List<String>? photoTiles;
  final Map<String, String> thisOrThat; // slider -> left/right/both
  final int? budgetTier;
  final List<String>? dietary;
  final String? alcohol;
  final List<String>? interests;

  const MatchAnswers({
    this.homeArea,
    this.workArea,
    this.company,
    this.photoTiles,
    this.thisOrThat = const {},
    this.budgetTier,
    this.dietary,
    this.alcohol,
    this.interests,
  });

  static List<String>? _list(Object? v) => v is List
      ? [
          for (final e in v)
            if (e is String) e,
        ]
      : null;

  factory MatchAnswers.fromJson(Map<String, dynamic>? j) {
    if (j == null) return const MatchAnswers();
    final tot = j['this_or_that'];
    return MatchAnswers(
      homeArea: j['home_area'] as String?,
      workArea: j['work_area'] as String?,
      company: _list(j['company']),
      photoTiles: _list(j['photo_tiles']),
      thisOrThat: tot is Map
          ? {
              for (final e in tot.entries)
                if (e.value is String) '${e.key}': e.value as String,
            }
          : const {},
      budgetTier: (j['budget_tier'] as num?)?.toInt(),
      dietary: _list(j['dietary']),
      alcohol: j['alcohol'] as String?,
      interests: _list(j['interests']),
    );
  }

  /// These answers with some replaced (a later answer to a skipped
  /// question; Finish your vibe).
  MatchAnswers copyWith({
    List<String>? company,
    Map<String, String>? thisOrThat,
    int? budgetTier,
    List<String>? dietary,
    String? alcohol,
    List<String>? interests,
  }) => MatchAnswers(
    homeArea: homeArea,
    workArea: workArea,
    company: company ?? this.company,
    photoTiles: photoTiles,
    thisOrThat: thisOrThat ?? this.thisOrThat,
    budgetTier: budgetTier ?? this.budgetTier,
    dietary: dietary ?? this.dietary,
    alcohol: alcohol ?? this.alcohol,
    interests: interests ?? this.interests,
  );

  Map<String, dynamic> toJson() => {
    'home_area': ?homeArea,
    'work_area': ?workArea,
    'company': ?company,
    'photo_tiles': ?photoTiles,
    if (thisOrThat.isNotEmpty) 'this_or_that': thisOrThat,
    'budget_tier': ?budgetTier,
    'dietary': ?dietary,
    'alcohol': ?alcohol,
    'interests': ?interests,
  };
}

@immutable
class MatchProfileState {
  /// The last GET/PUT response (server-computed profile), or null.
  final Map<String, dynamic>? profile;

  /// A PUT body saved while signed out, not sent yet.
  final Map<String, dynamic>? pending;

  const MatchProfileState({this.profile, this.pending});

  /// Onboarding finished (on the server, or on this device and waiting to
  /// be sent).
  bool get completed => pending != null || profile?['onboarding_completed_at'] != null;

  /// Questions (or parts, e.g. U4.style) the server lists as unanswered,
  /// from the last GET/PUT. Empty while only a pending body exists.
  List<String> get skippedQuestions {
    final v = profile?['skipped_questions'];
    return v is List
        ? [
            for (final e in v)
              if (e is String) e,
          ]
        : const [];
  }

  /// The server's profile_completion (0–100), or null before the first
  /// server response.
  int? get completion => (profile?['profile_completion'] as num?)?.toInt();

  /// 'local' or 'visitor': the pending answers first (saved while signed
  /// out), then the server's profile. Profiles from before the question
  /// existed are locals.
  String get userKind {
    for (final v in [pending?['user_kind'], profile?['user_kind']]) {
      if (v == kUserKindLocal || v == kUserKindVisitor) return v as String;
    }
    return kUserKindLocal;
  }

  bool get isVisitor => userKind == kUserKindVisitor;

  /// A visitor's last day in Sri Lanka, if they gave one (null for locals).
  DateTime? get visitUntil {
    if (!isVisitor) return null;
    final p = pending;
    if (p != null && p.containsKey('visit_until')) return parseVisitDate(p['visit_until']);
    return parseVisitDate(profile?['visit_until']);
  }

  /// The user's own answers, for reopening the questions.
  MatchAnswers get answers {
    final p = pending?['answers'];
    if (p is Map) return MatchAnswers.fromJson(p.cast<String, dynamic>());
    final a = profile?['answers'];
    return a is Map ? MatchAnswers.fromJson(a.cast<String, dynamic>()) : const MatchAnswers();
  }
}

class MatchProfileNotifier extends Notifier<MatchProfileState> {
  @override
  MatchProfileState build() {
    final store = ref.read(localStoreProvider);
    final s = MatchProfileState(
      profile: store.getJson(StoreKeys.matchProfile),
      pending: store.getJson(StoreKeys.pendingMatchProfile),
    );
    // Answers given offline (or before a sign-in that couldn't reach the
    // server): try again on launch.
    if (s.pending != null && ref.read(authProvider)) {
      Future.microtask(() => _syncing ? null : _sendPending());
    }
    return s;
  }

  // True while syncAfterSignIn runs, so the launch retry above doesn't send
  // the same answers a second time.
  bool _syncing = false;

  /// Saves onboarding answers. Signed in, they go straight to the server;
  /// signed out (or offline), they wait on the device. Either way
  /// [MatchProfileState.completed] is true afterwards. Returns an error
  /// message only when the server refused the answers.
  Future<String?> save({
    required MatchAnswers answers,
    List<String> skipped = const [],
    ({double lat, double lng})? location,
    bool complete = true,
    String? userKind,
    String? visitUntil,
  }) async {
    final body = <String, dynamic>{
      'answers': answers.toJson(),
      'skipped_questions': skipped,
      if (location != null) 'location': {'lat': location.lat, 'lng': location.lng},
      'user_kind': ?userKind,
      'visit_until': ?visitUntil,
      'complete': complete,
    };
    if (!ref.read(authProvider)) {
      await _setPending(body);
      return null;
    }
    try {
      await _put(body);
      return null;
    } on DioException catch (e) {
      if (e.response?.statusCode == 400) return e.serverMessage ?? 'We couldn\'t save that. Please check your answers.';
      // Offline: keep it and send it later.
      await _setPending(body);
      return null;
    }
  }

  /// After a sign-in: a returning account that already has a profile keeps
  /// it (and the device's pending answers are dropped); a new account gets
  /// the answers given before sign-in. Best effort and bounded, so a slow
  /// server never holds up the sign-in.
  Future<void> syncAfterSignIn() async {
    _syncing = true;
    try {
      final res = await ref.read(apiProvider).dio.get(kMatchProfilePath).timeout(const Duration(seconds: 6));
      final data = res.data is Map ? (res.data as Map).cast<String, dynamic>() : null;
      if (data == null || !ref.mounted) return;
      if (data['exists'] == true && data['onboarding_completed_at'] != null) {
        await _setProfile(data);
        await _setPending(null);
        return;
      }
      if (state.pending != null) {
        await _sendPending();
      } else {
        await _setProfile(data);
      }
    } catch (e) {
      logFailure('matchProfile sync', e);
    } finally {
      _syncing = false;
    }
  }

  /// Keeps a profile the server returned from another endpoint (e.g.
  /// accepting a "make it your usual?" suggestion).
  Future<void> applyServerProfile(Map<String, dynamic> data) => _setProfile(data);

  /// Forgets the profile on this device (sign-out).
  Future<void> clear() async {
    final store = ref.read(localStoreProvider);
    await store.remove(StoreKeys.matchProfile);
    await store.remove(StoreKeys.pendingMatchProfile);
    state = const MatchProfileState();
  }

  Future<void> _sendPending() async {
    final body = state.pending;
    if (body == null || !ref.read(authProvider)) return;
    try {
      await _put(body);
    } on DioException catch (e) {
      // The server refused it (e.g. an ID dropped from the taxonomy since):
      // don't retry forever, the defaults apply until the user edits.
      if (e.response?.statusCode == 400) await _setPending(null);
    } catch (e) {
      logFailure('matchProfile pending send', e);
    }
  }

  Future<void> _put(Map<String, dynamic> body) async {
    final res = await ref.read(apiProvider).dio.put(kMatchProfilePath, data: body);
    final data = res.data is Map ? (res.data as Map).cast<String, dynamic>() : null;
    if (!ref.mounted) return;
    if (data != null) await _setProfile(data);
    await _setPending(null);
  }

  Future<void> _setProfile(Map<String, dynamic> data) async {
    await ref.read(localStoreProvider).setJson(StoreKeys.matchProfile, data);
    if (ref.mounted) state = MatchProfileState(profile: data, pending: state.pending);
  }

  Future<void> _setPending(Map<String, dynamic>? body) async {
    final store = ref.read(localStoreProvider);
    if (body == null) {
      await store.remove(StoreKeys.pendingMatchProfile);
    } else {
      await store.setJson(StoreKeys.pendingMatchProfile, body);
    }
    if (ref.mounted) state = MatchProfileState(profile: state.profile, pending: body);
  }
}

final matchProfileProvider = NotifierProvider<MatchProfileNotifier, MatchProfileState>(MatchProfileNotifier.new);

/// 'local' or 'visitor' (kUserKindLocal / kUserKindVisitor), for screens
/// that open differently for someone on a trip (e.g. Discover on the trip).
final userKindProvider = Provider<String>((ref) => ref.watch(matchProfileProvider).userKind);

/// Whether this user is past first-run onboarding: they finished the locals
/// onboarding, or they have the older traveller preferences (accounts that
/// went through the old questions are never sent through the new ones).
final onboardingDoneProvider = Provider<bool>(
  (ref) => ref.watch(prefsProvider) != null || ref.watch(matchProfileProvider).completed,
);
