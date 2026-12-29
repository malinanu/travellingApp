// Just-now overrides and the offer to make them permanent (Matching &
// Onboarding Spec, section 9).
//
// - A change made on the home screen lasts 3 hours ("Just now"), shown as a
//   "Just for now · until 6:40 PM" chip with ✕ (moment_override.dart keeps
//   the state; JustNowOverrideChips draws it).
// - Changes that have a home in the match profile (budget tier, company,
//   dietary, energy) are field overrides. Signed in, each use is reported
//   per app session (POST /me/override-events); a session is an app open
//   after at least 30 minutes idle.
// - When the same override is used in 3 of the last 5 sessions the server
//   suggests it (GET /me/override-suggestion) and OverrideSuggestionBanner
//   asks: "Yes, update" writes it into the profile, "No thanks" snoozes that
//   field for 30 days. Signed out there is no banner; the 3-hour expiry
//   still applies on the device.

import 'dart:async';
import 'dart:math';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../core/storage/local_store.dart';
import '../core/theme/palette.dart';
import '../data/repositories/match_profile_repository.dart';
import '../data/repositories/repositories.dart';
import '../data/repositories/spotto_taxonomy_repository.dart';
import 'engine_events.dart';
import '../features/traveller/vibe/ask_again_prompts.dart';
import '../features/traveller/vibe/finish_vibe.dart';
import 'moment_override.dart';
import 'package:spotto/core/api/api_error.dart';

/// How long a Just-now override lasts.
const kJustNowDuration = Duration(hours: 3);

/// Idle time after which the next app open is a new session.
const kOverrideSessionIdle = Duration(minutes: 30);

const kOverrideEventsPath = '/me/override-events';
const kOverrideSuggestionPath = '/me/override-suggestion';

/// The clock for override expiry and sessions, so tests can move time.
final overrideClockProvider = Provider<DateTime Function()>((ref) => DateTime.now);

/// Override keys (server internal/overridememory).
abstract final class OverrideKey {
  static const budgetTier = 'budget_tier'; // "1".."4"
  static const company = 'company'; // comp_*
  static const dietary = 'dietary'; // diet_*
  static const energy = 'energy'; // quiet / lively
}

/// One profile field changed just for now.
@immutable
class FieldOverride {
  final String key;
  final String value;
  const FieldOverride(this.key, this.value);

  factory FieldOverride.fromJson(Map<String, dynamic> j) =>
      FieldOverride(j['key'] as String? ?? '', j['value'] as String? ?? '');

  Map<String, dynamic> toJson() => {'key': key, 'value': value};

  @override
  bool operator ==(Object other) => other is FieldOverride && other.key == key && other.value == value;

  @override
  int get hashCode => Object.hash(key, value);

  @override
  String toString() => '$key=$value';
}

final _wordRe = RegExp(r'[a-z0-9]+(?:-[a-z0-9]+)*');

/// Reads the profile-field overrides out of a typed or spoken request, as
/// spec section 9 describes: "cheap"/"budget" -> tier 1; "fancy", "treat",
/// "splurge", "anniversary" -> the active tier + 1 (max 4); "luxury", "best
/// in town" -> tier 4; who's coming -> company ("4 of us" is friends, 8 or
/// more a big group); food needs -> dietary; "quiet"/"lively" -> energy.
/// One value per field; the last mention wins.
List<FieldOverride> parseFieldOverrides(String raw, {int activeBudgetTier = 2}) {
  final text = raw.toLowerCase();
  final words = _wordRe.allMatches(text).map((m) => m.group(0)!).toList();
  final has = words.toSet();
  final out = <String, String>{};

  // Budget.
  if (has.contains('luxury') || text.contains('best in town')) {
    out[OverrideKey.budgetTier] = '4';
  } else if (const {'fancy', 'treat', 'splurge', 'anniversary', 'upscale'}.any(has.contains)) {
    out[OverrideKey.budgetTier] = '${min(activeBudgetTier + 1, 4)}';
  } else if (const {'cheap', 'budget', 'affordable'}.any(has.contains)) {
    out[OverrideKey.budgetTier] = '1';
  }

  // Company.
  final groupSize = RegExp(r'(\d+)\s+of\s+us').firstMatch(text);
  final n = groupSize == null ? null : int.tryParse(groupSize.group(1)!);
  if ((n != null && n >= 8) || text.contains('big group')) {
    out[OverrideKey.company] = 'comp_large_group';
  } else if (const {'kids', 'children', 'family'}.any(has.contains)) {
    out[OverrideKey.company] = 'comp_family_kids';
  } else if (const {'colleagues', 'coworkers', 'co-workers', 'team'}.any(has.contains)) {
    out[OverrideKey.company] = 'comp_colleagues';
  } else if (const {'partner', 'date', 'anniversary', 'girlfriend', 'boyfriend', 'wife', 'husband'}.any(has.contains)) {
    out[OverrideKey.company] = 'comp_couple';
  } else if (const {'friends', 'mates', 'buddies'}.any(has.contains) || (n != null && n >= 3)) {
    out[OverrideKey.company] = 'comp_friends';
  } else if (const {'solo', 'alone', 'myself'}.any(has.contains) || text.contains('just me')) {
    out[OverrideKey.company] = 'comp_solo';
  }

  // Dietary (only the clear words; one per request).
  if (has.contains('vegan')) {
    out[OverrideKey.dietary] = 'diet_vegan';
  } else if (has.contains('vegetarian') || has.contains('veggie')) {
    out[OverrideKey.dietary] = 'diet_vegetarian';
  } else if (has.contains('halal')) {
    out[OverrideKey.dietary] = 'diet_halal';
  } else if (has.contains('gluten-free') || text.contains('gluten free')) {
    out[OverrideKey.dietary] = 'diet_gluten_free';
  }

  // Energy.
  if (const {'quiet', 'calm', 'peaceful'}.any(has.contains)) {
    out[OverrideKey.energy] = 'quiet';
  } else if (const {'lively', 'buzzing', 'loud', 'packed'}.any(has.contains)) {
    out[OverrideKey.energy] = 'lively';
  }

  return [for (final e in out.entries) FieldOverride(e.key, e.value)];
}

/// The profile's budget tier (default 2), for "fancy" = one tier up.
int profileBudgetTier(Ref ref) {
  final t = ref.read(matchProfileProvider).profile?['budget_tier'];
  return t is num && t >= 1 && t <= 4 ? t.toInt() : 2;
}

// --- Sessions ---------------------------------------------------------------

const _kSessionKey = 'spotto_override_session'; // {id, last} (ms epoch)

String _newSessionId() {
  final r = Random.secure();
  return List.generate(16, (_) => r.nextInt(256).toRadixString(16).padLeft(2, '0')).join();
}

/// The current app session's id. A new one starts when the app opens or
/// comes back after [kOverrideSessionIdle] without use; signed in, each new
/// session is reported (an empty report) so it counts towards "the last 5".
class OverrideSessionNotifier extends Notifier<String> {
  LocalStore get _store => ref.read(localStoreProvider);
  DateTime _now() => ref.read(overrideClockProvider)();
  final Set<FieldOverride> _reported = {};

  @override
  String build() {
    final saved = _store.getJson(_kSessionKey);
    final id = saved?['id'] as String?;
    final last = (saved?['last'] as num?)?.toInt();
    final now = _now();
    if (id != null && last != null && now.difference(DateTime.fromMillisecondsSinceEpoch(last)) < kOverrideSessionIdle) {
      _save(id, now);
      return id;
    }
    final fresh = _newSessionId();
    _save(fresh, now);
    Future.microtask(() => _report(fresh, const []));
    return fresh;
  }

  /// The app came back to the foreground. Returns true when that started a
  /// new session.
  bool resumed() {
    final saved = _store.getJson(_kSessionKey);
    final last = (saved?['last'] as num?)?.toInt();
    final now = _now();
    if (last != null && now.difference(DateTime.fromMillisecondsSinceEpoch(last)) < kOverrideSessionIdle) {
      _save(state, now);
      return false;
    }
    final fresh = _newSessionId();
    _reported.clear();
    state = fresh;
    _save(fresh, now);
    unawaited(_report(fresh, const []));
    return true;
  }

  /// Marks the app as in use now (on pause, and on each override).
  void touch() => _save(state, _now());

  /// Reports overrides used in this session (each once per session).
  void recordUse(List<FieldOverride> fields) {
    touch();
    final fresh = [for (final f in fields) if (_reported.add(f)) f];
    if (fresh.isEmpty) return;
    unawaited(_report(state, fresh));
  }

  void _save(String id, DateTime at) {
    unawaited(_store.setJson(_kSessionKey, {'id': id, 'last': at.millisecondsSinceEpoch}));
  }

  Future<void> _report(String sessionId, List<FieldOverride> fields) async {
    if (!ref.mounted || !ref.read(authProvider)) return;
    try {
      await ref.read(apiProvider).dio.post(kOverrideEventsPath, data: {
        'session_id': sessionId,
        'overrides': [for (final f in fields) f.toJson()],
      });
    } catch (e) {
      logFailure('override events report', e);
    }
  }
}

final overrideSessionProvider = NotifierProvider<OverrideSessionNotifier, String>(OverrideSessionNotifier.new);

// --- Suggestion -------------------------------------------------------------

/// What the server suggests making permanent.
@immutable
class OverrideSuggestion {
  final String key;
  final String value;
  final String current;
  const OverrideSuggestion({required this.key, required this.value, this.current = ''});

  static OverrideSuggestion? tryParse(Object? j) {
    if (j is! Map) return null;
    final key = j['key'], value = j['value'];
    if (key is! String || value is! String || key.isEmpty || value.isEmpty) return null;
    return OverrideSuggestion(key: key, value: value, current: '${j['current'] ?? ''}');
  }
}

class OverrideSuggestionNotifier extends Notifier<OverrideSuggestion?> {
  @override
  OverrideSuggestion? build() {
    // Signing out hides it.
    ref.listen(authProvider, (_, signedIn) {
      if (!signedIn) state = null;
    });
    return null;
  }

  /// Asks the server whether there is something to suggest (signed in only).
  Future<void> refresh() async {
    if (!ref.read(authProvider)) {
      state = null;
      return;
    }
    try {
      final res = await ref.read(apiProvider).dio.get(kOverrideSuggestionPath);
      if (!ref.mounted) return;
      final data = res.data;
      final prev = state;
      state = data is Map ? OverrideSuggestion.tryParse(data['suggestion']) : null;
      final s = state;
      if (s != null && (prev?.key != s.key || prev?.value != s.value)) _log(EngineEventKind.promptShown, s);
    } catch (e) {
      logFailure('override suggestion fetch', e);
    }
  }

  /// "Yes, update": makes it the profile's usual. False when that failed.
  Future<bool> accept() async {
    final s = state;
    if (s == null) return false;
    try {
      final res = await ref.read(apiProvider).dio.post('$kOverrideSuggestionPath/accept', data: {'key': s.key, 'value': s.value});
      if (!ref.mounted) return true;
      final data = res.data;
      if (data is Map) await ref.read(matchProfileProvider.notifier).applyServerProfile(data.cast<String, dynamic>());
      if (ref.mounted) {
        _log(EngineEventKind.promptAccepted, s);
        state = null;
      }
      return true;
    } catch (e) {
      logFailure('override suggestion accept', e);
      return false;
    }
  }

  /// Hidden on this device only, without telling the server (the ask-again
  /// "Not now", which has its own snooze on the device).
  void hideHere() => state = null;

  /// "No thanks": hidden now; the server doesn't ask about that field for
  /// 30 days.
  Future<void> decline() async {
    final s = state;
    if (s == null) return;
    state = null;
    _log(EngineEventKind.promptDismissed, s);
    try {
      await ref.read(apiProvider).dio.post('$kOverrideSuggestionPath/decline', data: {'key': s.key});
    } catch (e) {
      logFailure('override suggestion decline', e);
    }
  }

  /// Event log (engine_events.dart) for the "make it your usual?" banner.
  void _log(EngineEventKind kind, OverrideSuggestion s) => logEngineEvent(ref, kind,
      data: {'prompt': EnginePrompts.overrideSuggestion, 'key': s.key, 'value': s.value});
}

final overrideSuggestionProvider =
    NotifierProvider<OverrideSuggestionNotifier, OverrideSuggestion?>(OverrideSuggestionNotifier.new);

// --- Copy -------------------------------------------------------------------

const _tierFallback = {1: 'Budget', 2: 'Mid-range', 3: 'Premium', 4: 'Luxury'};
const _labelFallback = {
  'comp_solo': 'Just me',
  'comp_couple': 'Partner / date',
  'comp_friends': 'Friends',
  'comp_family_kids': 'Family with kids',
  'comp_colleagues': 'Colleagues',
  'comp_large_group': 'Big group (8+)',
  'diet_vegetarian': 'Vegetarian',
  'diet_vegan': 'Vegan',
  'diet_halal': 'Halal',
  'diet_no_beef': 'No beef',
  'diet_no_pork': 'No pork',
  'diet_gluten_free': 'Gluten-free',
};
const _companyChip = {
  'comp_solo': 'Just me',
  'comp_couple': 'With partner',
  'comp_friends': 'With friends',
  'comp_family_kids': 'With the kids',
  'comp_colleagues': 'With colleagues',
  'comp_large_group': 'Big group',
};
const _companyPhrase = {
  'comp_solo': 'going out on your own',
  'comp_couple': 'out with your partner',
  'comp_friends': 'out with friends',
  'comp_family_kids': 'out with the kids',
  'comp_colleagues': 'out with colleagues',
  'comp_large_group': 'out with a big group',
};

/// Labels from the shared taxonomy, falling back to the spec's own words
/// before it has loaded.
class OverrideLabels {
  final String Function(String id) label;
  final String Function(int tier) tier;
  const OverrideLabels({required this.label, required this.tier});

  static OverrideLabels of(WidgetRef ref) {
    final tx = ref.watch(spottoTaxonomyProvider).value;
    return OverrideLabels(
      label: (id) => tx?.label(id) ?? _labelFallback[id] ?? id,
      tier: (n) => tx?.budgetTier(n)?.label ?? _tierFallback[n] ?? 'tier $n',
    );
  }

  static const fallback = OverrideLabels(label: _fallbackLabel, tier: _fallbackTier);
  static String _fallbackLabel(String id) => _labelFallback[id] ?? id;
  static String _fallbackTier(int n) => _tierFallback[n] ?? 'tier $n';
}

/// The chip for a field override, e.g. "Splurge · now", "With partner".
String fieldOverrideChipLabel(FieldOverride f, OverrideLabels labels, {int profileTier = 2}) {
  switch (f.key) {
    case OverrideKey.budgetTier:
      final t = int.tryParse(f.value) ?? profileTier;
      if (t > profileTier) return 'Splurge · now';
      if (t < profileTier) return '${labels.tier(t)} · now';
      return labels.tier(t);
    case OverrideKey.company:
      return _companyChip[f.value] ?? labels.label(f.value);
    case OverrideKey.dietary:
      return labels.label(f.value);
    case OverrideKey.energy:
      return f.value == 'quiet' ? 'Quiet' : 'Lively';
  }
  return f.value;
}

/// The banner's question (spec section 9: "Looks like you're treating
/// yourself lately. Make Premium your usual?"; the other fields follow the
/// same pattern).
String overrideSuggestionText(OverrideSuggestion s, OverrideLabels labels) {
  switch (s.key) {
    case OverrideKey.budgetTier:
      final t = int.tryParse(s.value) ?? 2;
      final cur = int.tryParse(s.current) ?? 2;
      final lead = t >= cur ? 'treating yourself' : 'keeping it budget-friendly';
      return 'Looks like you\'re $lead lately. Make ${labels.tier(t)} your usual?';
    case OverrideKey.company:
      final phrase = _companyPhrase[s.value] ?? 'out with ${labels.label(s.value)}';
      return 'Looks like you\'re often $phrase lately. Make ${labels.label(s.value)} your usual company?';
    case OverrideKey.dietary:
      final l = labels.label(s.value);
      return 'Looks like you\'re often choosing ${l.toLowerCase()} lately. Add $l to your food needs?';
    case OverrideKey.energy:
      return s.value == 'quiet'
          ? 'Looks like you\'re after quieter places lately. Make quiet spots your usual?'
          : 'Looks like you\'re after livelier places lately. Make lively spots your usual?';
  }
  return 'Make this your usual?';
}

// --- Widgets ----------------------------------------------------------------

String _clockTime(BuildContext context, DateTime t) {
  final loc = MaterialLocalizations.of(context);
  return loc.formatTimeOfDay(
    TimeOfDay.fromDateTime(t),
    alwaysUse24HourFormat: MediaQuery.maybeAlwaysUse24HourFormatOf(context) ?? false,
  );
}

/// The active Just-now override under the moment bar: "Just for now · until
/// 6:40 PM ✕" (✕ cancels it), then one chip per field it changes, each
/// with its own ✕. Nothing when there's no active override.
class JustNowOverrideChips extends ConsumerWidget {
  const JustNowOverrideChips({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final s = ref.watch(momentOverrideProvider);
    final now = ref.watch(overrideClockProvider)();
    final until = s.expiresAt;
    if (!s.hasOverride || until == null || !now.isBefore(until)) return const SizedBox.shrink();
    final labels = OverrideLabels.of(ref);
    final t = ref.watch(matchProfileProvider).profile?['budget_tier'];
    final tier = t is num ? t.toInt() : 2;
    final notifier = ref.read(momentOverrideProvider.notifier);
    return Padding(
      padding: const EdgeInsets.only(top: 8),
      child: Wrap(
        spacing: 6,
        runSpacing: 6,
        children: [
          _OverrideChip(
            key: const Key('just_now_chip'),
            icon: Icons.schedule_rounded,
            label: 'Just for now · until ${_clockTime(context, until)}',
            removeKey: const Key('just_now_cancel'),
            removeTooltip: 'Cancel this change',
            onRemove: notifier.clear,
          ),
          for (final f in s.fields)
            _OverrideChip(
              key: Key('override_field_${f.key}'),
              label: fieldOverrideChipLabel(f, labels, profileTier: tier),
              removeKey: Key('override_field_remove_${f.key}'),
              removeTooltip: 'Remove',
              onRemove: () => notifier.removeField(f.key),
            ),
        ],
      ),
    );
  }
}

class _OverrideChip extends StatelessWidget {
  final IconData? icon;
  final String label;
  final Key removeKey;
  final String removeTooltip;
  final VoidCallback onRemove;

  const _OverrideChip({
    super.key,
    this.icon,
    required this.label,
    required this.removeKey,
    required this.removeTooltip,
    required this.onRemove,
  });

  @override
  Widget build(BuildContext context) {
    final text = Theme.of(context).textTheme;
    return Container(
      padding: const EdgeInsets.only(left: 10),
      decoration: BoxDecoration(
        color: SpottoColors.accentTint,
        borderRadius: BorderRadius.circular(999),
        border: Border.all(color: SpottoColors.accent.withValues(alpha: 0.35)),
      ),
      child: Row(
        mainAxisSize: MainAxisSize.min,
        children: [
          if (icon != null) ...[
            Icon(icon, size: 13, color: SpottoColors.accent),
            const SizedBox(width: 4),
          ],
          Text(
            label,
            style: text.labelSmall?.copyWith(color: SpottoColors.ink, fontWeight: FontWeight.w700),
          ),
          Semantics(
            button: true,
            label: removeTooltip,
            child: InkResponse(
              key: removeKey,
              onTap: onRemove,
              radius: 18,
              child: const Padding(
                padding: EdgeInsets.fromLTRB(4, 6, 8, 6),
                child: Icon(Icons.close_rounded, size: 14, color: SpottoColors.inkSoft),
              ),
            ),
          ),
        ],
      ),
    );
  }
}

/// "Make it your usual?" under the moment bar, when the server has a
/// suggestion (signed in only). Also keeps the app session up to date: a
/// return after 30 minutes idle starts a new session, and an override past
/// its 3 hours is dropped.
class OverrideSuggestionBanner extends ConsumerStatefulWidget {
  const OverrideSuggestionBanner({super.key});

  @override
  ConsumerState<OverrideSuggestionBanner> createState() => _OverrideSuggestionBannerState();
}

class _OverrideSuggestionBannerState extends ConsumerState<OverrideSuggestionBanner> {
  late final AppLifecycleListener _lifecycle;
  bool _busy = false;

  // P4 (ask-again, finish_vibe.dart): the suggestion the rules were last
  // checked for ("key=value"), and whether it may show.
  String? _askAgainFor;
  bool _askAgainAllowed = false;

  /// A company suggestion while U2 (company) is still skipped is the P4
  /// ask-again prompt.
  bool _isUsualCompanyPrompt(OverrideSuggestion s) =>
      s.key == OverrideKey.company && VibePrompt.usualCompany.openIn(ref.read(matchProfileProvider).skippedQuestions);

  @override
  void initState() {
    super.initState();
    _lifecycle = AppLifecycleListener(
      onResume: () {
        if (!mounted) return;
        ref.read(momentOverrideProvider.notifier).expireIfDue();
        if (ref.read(overrideSessionProvider.notifier).resumed()) {
          ref.read(overrideSuggestionProvider.notifier).refresh();
        }
      },
      onPause: () {
        if (mounted) ref.read(overrideSessionProvider.notifier).touch();
      },
    );
    Future.microtask(() {
      if (!mounted) return;
      ref.read(overrideSessionProvider); // starts (or continues) the session
      ref.read(overrideSuggestionProvider.notifier).refresh();
    });
  }

  @override
  void dispose() {
    _lifecycle.dispose();
    super.dispose();
  }

  /// P4 "Not now": hidden on this device for the ask-again snooze (14 days
  /// by default) and counted towards its cap, instead of the server's
  /// 30-day "No thanks".
  void _usualCompanyNotNow() {
    ref.read(finishVibeProvider.notifier).notNow(VibePrompt.usualCompany);
    setState(() => _askAgainAllowed = false); // also if it comes back this session
    ref.read(overrideSuggestionProvider.notifier).hideHere();
  }

  Future<void> _accept() async {
    setState(() => _busy = true);
    final ok = await ref.read(overrideSuggestionProvider.notifier).accept();
    if (!mounted) return;
    setState(() => _busy = false);
    ScaffoldMessenger.maybeOf(context)?.showSnackBar(
      SnackBar(content: Text(ok ? 'Updated your usual. Change it any time in My vibe.' : 'Couldn\'t update that. Try again.')),
    );
  }

  @override
  Widget build(BuildContext context) {
    if (!ref.watch(authProvider)) return const SizedBox.shrink();
    final s = ref.watch(overrideSuggestionProvider);
    if (s == null) return const SizedBox.shrink();
    ref.watch(matchProfileProvider);
    final usualCompany = _isUsualCompanyPrompt(s);
    if (usualCompany) {
      final id = '${s.key}=${s.value}';
      if (_askAgainFor != id) {
        // Checked once per suggestion, after this frame (claiming it updates
        // finishVibeProvider, which can't change during a build).
        WidgetsBinding.instance.addPostFrameCallback((_) {
          if (!mounted || _askAgainFor == id) return;
          final allowed = ref
              .read(finishVibeProvider.notifier)
              .claim(VibePrompt.usualCompany, ref.read(matchProfileProvider).skippedQuestions);
          setState(() {
            _askAgainFor = id;
            _askAgainAllowed = allowed;
          });
        });
        return const SizedBox.shrink();
      }
      if (!_askAgainAllowed) return const SizedBox.shrink();
    }
    final labels = OverrideLabels.of(ref);
    final text = Theme.of(context).textTheme;
    return Container(
      key: const Key('override_suggestion_banner'),
      margin: const EdgeInsets.only(top: 8),
      padding: const EdgeInsets.fromLTRB(14, 12, 10, 6),
      decoration: BoxDecoration(
        color: SpottoColors.sand,
        borderRadius: BorderRadius.circular(16),
        border: Border.all(color: SpottoColors.line),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        mainAxisSize: MainAxisSize.min,
        children: [
          Text(
            usualCompany ? usualCompanyPromptText(s.value, labels.label(s.value)) : overrideSuggestionText(s, labels),
            style: text.bodyMedium?.copyWith(color: SpottoColors.ink, fontWeight: FontWeight.w600),
          ),
          Row(
            mainAxisAlignment: MainAxisAlignment.end,
            children: [
              TextButton(
                key: const Key('override_suggestion_decline'),
                onPressed: _busy
                    ? null
                    : usualCompany
                    ? _usualCompanyNotNow
                    : () => ref.read(overrideSuggestionProvider.notifier).decline(),
                child: Text(usualCompany ? 'Not now' : 'No thanks'),
              ),
              const SizedBox(width: 4),
              FilledButton(
                key: const Key('override_suggestion_accept'),
                onPressed: _busy ? null : _accept,
                style: FilledButton.styleFrom(backgroundColor: SpottoColors.accent),
                child: Text(usualCompany ? 'Make it default' : 'Yes, update'),
              ),
            ],
          ),
        ],
      ),
    );
  }
}
