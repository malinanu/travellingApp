// Finish your vibe: asking skipped onboarding questions later (Matching &
// Onboarding Spec section 11, "User skipped all of onboarding"; product
// scope 3A, "A skipped question is asked again later, at the moment it
// matters").
//
// Two ways back to a skipped question:
//  * a Home card (a slide in the "For you now" card) while the profile is
//    under 100% and has skipped questions. It opens only the skipped
//    screens (LocalsOnboardingScreen.onlySteps). Dismiss snoozes it for
//    [kFinishVibeSnooze]; it never shows in the first session.
//  * one question asked in context, as a small prompt in a place's sheet
//    (VibeQuestionPrompt): dietary on a food place, interests on a
//    live-music place, company on a Friday evening, budget once the user
//    has opened [kPromptAfterPlacesViewed] places in a session.
//  * two asked after something happens (ask_again_prompts.dart): the U4
//    pairs right after a post-visit feedback answer (P3), and "Usually out
//    with Friends? Make it your default." when the same company was picked
//    in 3 of the last 5 sessions (P4, the server's override suggestion).
//
// All of them share the rules: never in the first session, at most one per
// session and per Sri Lanka day, "Not now" hides a question for
// [AskAgainLimits.notNowSnooze] (14 days) and [AskAgainLimits.maxNotNow]
// (3) taps stop it for good; both numbers come from the admin App config.
//
// The server owns skipped_questions and profile_completion (computed from
// the answers on every PUT /me/match-profile), so answering simply sends
// the answer and the question drops off the list. When each question was
// last asked, the "Not now" counts, the card snooze and the session count
// live on this device (LocalStore), not on the server.

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';

import '../../../core/remote_config/remote_app_config.dart';
import '../../../core/storage/local_store.dart';
import '../../../core/theme/palette.dart';
import '../../../core/widgets/pill.dart';
import '../../../core/widgets/press_scale.dart';
import '../../../data/catalog/spotto_taxonomy.dart';
import '../../../data/models/models.dart';
import '../../../data/repositories/match_profile_repository.dart';
import '../../../data/repositories/repositories.dart';
import '../../../data/repositories/spotto_taxonomy_repository.dart';
import '../../../data/vendor_categories.dart';

/// How long "Dismiss" hides the Home card.
const kFinishVibeSnooze = Duration(days: 7);

/// After this many "Not now" taps a question is never asked in context
/// again (product scope 3A). The Home card still offers it. The default;
/// admins can change it ([AskAgainLimits]).
const kMaxNotNow = 3;

/// How long "Not now" hides a question (spec section 4). The default;
/// admins can change it ([AskAgainLimits]).
const kNotNowSnooze = Duration(days: 14);

/// The ask-again numbers admins can tune on the App config page.
@immutable
class AskAgainLimits {
  final Duration notNowSnooze;
  final int maxNotNow;

  const AskAgainLimits({this.notNowSnooze = kNotNowSnooze, this.maxNotNow = kMaxNotNow});

  factory AskAgainLimits.fromConfig(AskAgainConfig c) =>
      AskAgainLimits(notNowSnooze: Duration(days: c.notNowSnoozeDays), maxNotNow: c.maxNotNow);
}

final askAgainLimitsProvider = Provider<AskAgainLimits>(
  (ref) => AskAgainLimits.fromConfig(ref.watch(remoteAppConfigProvider).askAgain),
);

/// The budget question waits until the user has opened this many places in
/// one session.
const kPromptAfterPlacesViewed = 3;

/// The onboarding screen (1–7) each skipped question or part lives on.
int? stepForQuestion(String q) {
  final m = RegExp(r'^U([1-7])(\.|$)').firstMatch(q.trim());
  return m == null ? null : int.parse(m.group(1)!);
}

/// The onboarding screens to reopen for these skipped questions, in order.
List<int> stepsForSkipped(Iterable<String> skipped) =>
    ({for (final q in skipped) ?stepForQuestion(q)}.toList()..sort());

/// Sri Lanka time (Asia/Colombo is UTC+05:30 all year, no DST). The
/// returned DateTime is UTC-flagged; read its fields as Colombo wall time.
DateTime colomboTime(DateTime now) => now.toUtc().add(const Duration(hours: 5, minutes: 30));

String _colomboDay(DateTime now) {
  final t = colomboTime(now);
  return '${t.year}-${t.month.toString().padLeft(2, '0')}-${t.day.toString().padLeft(2, '0')}';
}

/// Friday 17:00–22:30 Sri Lanka time: the spec's weekend starts Friday at
/// 17:00 and its evening block ends at 22:30.
bool isFridayEvening(DateTime now) {
  final t = colomboTime(now);
  final m = t.hour * 60 + t.minute;
  return t.weekday == DateTime.friday && m >= 17 * 60 && m < 22 * 60 + 30;
}

final _foodWords = RegExp(
  r'\b(?:restaurants?|caf[eé]s?|coffee|bakery|bakeries|food|kottu|bars?|pubs?|desserts?|dining|eatery)(?![a-z])',
  caseSensitive: false,
);

/// A place where food or drink is the point (dietary needs matter).
bool isFoodPlace(Place p) {
  if (categoryById(p.categoryId)?.segment == VendorSegment.foodAndDrink) return true;
  return _foodWords.hasMatch('${p.type} ${p.categoryId}');
}

/// A place known for live music (scope 3A's "Want more nights like this?").
bool isLiveMusicPlace(Place p) {
  final t = [...p.tags, p.popularFor, p.special].join(' ').toLowerCase();
  return t.contains('live music') || t.contains('live_music') || t.contains('live band');
}

/// The skipped questions that can be asked in context, in priority order.
enum VibePrompt {
  dietary('U6.dietary', {'U6', 'U6.dietary'}),
  interests('U7', {'U7'}),
  company('U2', {'U2'}),
  budget('U5', {'U5'}),

  /// P3: the U4 pairs, after a post-visit feedback answer.
  thisOrThat('U4', {'U4', 'U4.energy', 'U4.style', 'U4.crowd'}),

  /// P4: make the company picked in 3 of the last 5 sessions the default.
  /// Shares the company question's "Not now" count.
  usualCompany('U2', {'U2'});

  /// The key its "Not now" count is stored under.
  final String key;

  /// Skipped-question IDs that mean this question is still open.
  final Set<String> skippedIds;

  const VibePrompt(this.key, this.skippedIds);

  bool openIn(Iterable<String> skipped) => skipped.any(skippedIds.contains);
}

/// What the user is looking at when a prompt could be asked.
@immutable
class VibePromptContext {
  final bool foodPlace;
  final bool liveMusicPlace;
  final int placesViewedThisSession;
  final DateTime now;

  const VibePromptContext({
    required this.now,
    this.foodPlace = false,
    this.liveMusicPlace = false,
    this.placesViewedThisSession = 0,
  });
}

/// Device-side bookkeeping for the card and the in-context prompts.
@immutable
class FinishVibeState {
  /// This app session (one per app start), counted from 1.
  final int session;

  /// The session this feature first ran in (onboarding's session for a new
  /// user). Nothing is shown during it.
  final int firstSession;

  /// The Home card stays hidden until then.
  final DateTime? cardSnoozedUntil;

  /// Sri Lanka day (yyyy-mm-dd) an in-context prompt was last shown.
  final String? lastPromptDay;

  /// VibePrompt.key -> "Not now" taps.
  final Map<String, int> notNow;

  /// VibePrompt.key -> when it was last shown (ms epoch).
  final Map<String, int> lastAsked;

  /// VibePrompt.key -> when "Not now" was last tapped (ms epoch).
  final Map<String, int> notNowAt;

  /// The prompt already shown this session (at most one per session).
  final VibePrompt? shownThisSession;

  /// Places opened this session (for the budget trigger).
  final int placesViewed;

  const FinishVibeState({
    this.session = 1,
    this.firstSession = 1,
    this.cardSnoozedUntil,
    this.lastPromptDay,
    this.notNow = const {},
    this.lastAsked = const {},
    this.notNowAt = const {},
    this.shownThisSession,
    this.placesViewed = 0,
  });

  bool get firstSessionNow => session <= firstSession;

  FinishVibeState copyWith({
    DateTime? cardSnoozedUntil,
    String? lastPromptDay,
    Map<String, int>? notNow,
    Map<String, int>? lastAsked,
    Map<String, int>? notNowAt,
    VibePrompt? shownThisSession,
    int? placesViewed,
  }) => FinishVibeState(
    session: session,
    firstSession: firstSession,
    cardSnoozedUntil: cardSnoozedUntil ?? this.cardSnoozedUntil,
    lastPromptDay: lastPromptDay ?? this.lastPromptDay,
    notNow: notNow ?? this.notNow,
    lastAsked: lastAsked ?? this.lastAsked,
    notNowAt: notNowAt ?? this.notNowAt,
    shownThisSession: shownThisSession ?? this.shownThisSession,
    placesViewed: placesViewed ?? this.placesViewed,
  );

  Map<String, dynamic> toJson() => {
    'sessions': session,
    'first_session': firstSession,
    if (cardSnoozedUntil != null) 'card_snoozed_until': cardSnoozedUntil!.millisecondsSinceEpoch,
    'last_prompt_day': ?lastPromptDay,
    'not_now': notNow,
    'last_asked': lastAsked,
    'not_now_at': notNowAt,
  };
}

/// Whether Home shows the Finish your vibe card.
bool showFinishVibeCard(MatchProfileState profile, FinishVibeState s, DateTime now) {
  final completion = profile.completion;
  if (completion == null || completion >= 100) return false;
  if (stepsForSkipped(profile.skippedQuestions).isEmpty) return false;
  if (s.firstSessionNow) return false;
  final until = s.cardSnoozedUntil;
  return until == null || !now.isBefore(until);
}

/// Whether any skipped question may be asked right now: not in the first
/// session, at most one per session and one per Sri Lanka day.
bool _askingAllowed(List<String> skipped, FinishVibeState s, DateTime now) =>
    skipped.isNotEmpty && !s.firstSessionNow && s.shownThisSession == null && s.lastPromptDay != _colomboDay(now);

/// Whether [p] itself may be asked: still skipped, under the "Not now" cap
/// and not hidden by a recent "Not now".
bool _promptAllowed(VibePrompt p, List<String> skipped, FinishVibeState s, DateTime now, AskAgainLimits limits) {
  if (!p.openIn(skipped) || (s.notNow[p.key] ?? 0) >= limits.maxNotNow) return false;
  final at = s.notNowAt[p.key];
  return at == null || !now.isBefore(DateTime.fromMillisecondsSinceEpoch(at).add(limits.notNowSnooze));
}

/// Whether an event-triggered prompt (P3, P4) may show now.
bool canAskVibePrompt(
  VibePrompt p,
  List<String> skipped,
  FinishVibeState s,
  DateTime now, {
  AskAgainLimits limits = const AskAgainLimits(),
}) => _askingAllowed(skipped, s, now) && _promptAllowed(p, skipped, s, now, limits);

/// Which skipped question to ask in a place's sheet now, if any: not in the
/// first session, at most one per session and one per Sri Lanka day, never
/// one hidden by "Not now" or past the "Not now" cap, and only when its
/// trigger fits.
VibePrompt? pickVibePrompt(
  List<String> skipped,
  FinishVibeState s,
  VibePromptContext c, {
  AskAgainLimits limits = const AskAgainLimits(),
}) {
  if (!_askingAllowed(skipped, s, c.now)) return null;
  for (final p in VibePrompt.values) {
    if (!_promptAllowed(p, skipped, s, c.now, limits)) continue;
    final fits = switch (p) {
      VibePrompt.dietary => c.foodPlace,
      VibePrompt.interests => c.liveMusicPlace,
      VibePrompt.company => isFridayEvening(c.now),
      VibePrompt.budget => c.placesViewedThisSession >= kPromptAfterPlacesViewed,
      // Asked after their own events, never from a place's sheet.
      VibePrompt.thisOrThat || VibePrompt.usualCompany => false,
    };
    if (fits) return p;
  }
  return null;
}

/// Overridable clock for tests.
final finishVibeClockProvider = Provider<DateTime Function()>((ref) => DateTime.now);

class FinishVibeNotifier extends Notifier<FinishVibeState> {
  static const _key = StoreKeys.finishVibe;

  @override
  FinishVibeState build() {
    final store = ref.read(localStoreProvider);
    final j = store.getJson(_key) ?? const {};
    Map<String, int> ints(Object? v) => v is Map
        ? {
            for (final e in v.entries)
              if (e.value is num) '${e.key}': (e.value as num).toInt(),
          }
        : <String, int>{};
    // Built once per app start, so each build is a new session.
    final session = ((j['sessions'] as num?)?.toInt() ?? 0) + 1;
    final snooze = (j['card_snoozed_until'] as num?)?.toInt();
    final s = FinishVibeState(
      session: session,
      firstSession: (j['first_session'] as num?)?.toInt() ?? session,
      cardSnoozedUntil: snooze == null ? null : DateTime.fromMillisecondsSinceEpoch(snooze),
      lastPromptDay: j['last_prompt_day'] as String?,
      notNow: ints(j['not_now']),
      lastAsked: ints(j['last_asked']),
      notNowAt: ints(j['not_now_at']),
    );
    store.setJson(_key, s.toJson());
    return s;
  }

  DateTime get _now => ref.read(finishVibeClockProvider)();

  AskAgainLimits get _limits => ref.read(askAgainLimitsProvider);

  void _markShown(VibePrompt p, DateTime now) => _set(
    state.copyWith(
      shownThisSession: p,
      lastPromptDay: _colomboDay(now),
      lastAsked: {...state.lastAsked, p.key: now.millisecondsSinceEpoch},
    ),
  );

  /// An event-triggered prompt (P3, P4) wants to show. True when the rules
  /// allow it now; it then counts as this session's (and today's) prompt.
  bool claim(VibePrompt p, List<String> skipped) {
    final now = _now;
    if (!canAskVibePrompt(p, skipped, state, now, limits: _limits)) return false;
    _markShown(p, now);
    return true;
  }

  Future<void> _set(FinishVibeState s) async {
    state = s;
    await ref.read(localStoreProvider).setJson(_key, s.toJson());
  }

  /// Dismiss on the Home card.
  Future<void> snoozeCard() => _set(state.copyWith(cardSnoozedUntil: _now.add(kFinishVibeSnooze)));

  /// A place sheet opened; returns the question to ask in it, if any, and
  /// counts it as this session's (and today's) prompt.
  VibePrompt? placeOpened(Place place, List<String> skipped) {
    final viewed = state.placesViewed + 1;
    final now = _now;
    final p = pickVibePrompt(
      skipped,
      state,
      VibePromptContext(
        now: now,
        foodPlace: isFoodPlace(place),
        liveMusicPlace: isLiveMusicPlace(place),
        placesViewedThisSession: viewed,
      ),
      limits: _limits,
    );
    if (p == null) {
      state = state.copyWith(placesViewed: viewed);
      return null;
    }
    state = state.copyWith(placesViewed: viewed);
    _markShown(p, now);
    return p;
  }

  /// "Not now" on a prompt: hides that question for a while and counts
  /// towards the cap.
  Future<void> notNow(VibePrompt p) => _set(
    state.copyWith(
      notNow: {...state.notNow, p.key: (state.notNow[p.key] ?? 0) + 1},
      notNowAt: {...state.notNowAt, p.key: _now.millisecondsSinceEpoch},
    ),
  );
}

final finishVibeProvider = NotifierProvider<FinishVibeNotifier, FinishVibeState>(FinishVibeNotifier.new);

/// Copy for the Home card: the spec's line when (almost) everything was
/// skipped, otherwise the scope doc's "Finish your vibe".
({String title, String subtitle}) finishVibeCopy(MatchProfileState profile) {
  final steps = stepsForSkipped(profile.skippedQuestions);
  final pct = profile.completion ?? 0;
  final left = steps.length == 1 ? '1 quick question left' : '${steps.length} quick questions left';
  // Every question after the required U1 skipped (or U1 too).
  final title = steps.length >= 6
      ? 'Get better matches: tell us your vibe (30 sec)'
      : 'Finish your vibe for better matches';
  return (title: title, subtitle: '$pct% done · $left');
}

/// Opens just the skipped onboarding screens.
void openFinishVibe(BuildContext context, {List<int>? steps}) {
  final q = steps == null || steps.isEmpty ? '' : '?steps=${steps.join(',')}';
  context.push('/t/vibe/finish$q');
}

/// The Home card, as a slide of the "For you now" card.
class FinishVibeSlide extends ConsumerWidget {
  const FinishVibeSlide({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final profile = ref.watch(matchProfileProvider);
    final copy = finishVibeCopy(profile);
    final pct = (profile.completion ?? 0).clamp(0, 100);
    final text = Theme.of(context).textTheme;
    return PressScale(
      scale: 0.98,
      onTap: () => openFinishVibe(context),
      child: Container(
        key: const Key('finish_vibe_card'),
        padding: const EdgeInsets.fromLTRB(14, 12, 4, 12),
        decoration: BoxDecoration(
          color: Colors.white,
          borderRadius: BorderRadius.circular(18),
          boxShadow: const [BoxShadow(color: SpottoColors.inkShadow, blurRadius: 12, offset: Offset(0, 4))],
        ),
        child: Row(
          children: [
            SizedBox(
              width: 38,
              height: 38,
              child: Stack(
                alignment: Alignment.center,
                children: [
                  CircularProgressIndicator(
                    value: pct / 100,
                    strokeWidth: 3.5,
                    backgroundColor: SpottoColors.line,
                    valueColor: const AlwaysStoppedAnimation<Color>(SpottoColors.accent),
                  ),
                  Text('$pct%', style: text.labelSmall?.copyWith(fontSize: 10, fontWeight: FontWeight.w800)),
                ],
              ),
            ),
            const SizedBox(width: 10),
            Expanded(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                mainAxisSize: MainAxisSize.min,
                children: [
                  Text(copy.title, style: text.labelLarge, maxLines: 2, overflow: TextOverflow.ellipsis),
                  Text(copy.subtitle, style: text.bodySmall, maxLines: 1, overflow: TextOverflow.ellipsis),
                ],
              ),
            ),
            IconButton(
              key: const Key('finish_vibe_dismiss'),
              tooltip: 'Dismiss',
              visualDensity: VisualDensity.compact,
              icon: const Icon(Icons.close, size: 18, color: SpottoColors.muted),
              onPressed: () => ref.read(finishVibeProvider.notifier).snoozeCard(),
            ),
          ],
        ),
      ),
    );
  }
}

/// Whether Home should include [FinishVibeSlide] right now.
final finishVibeCardVisibleProvider = Provider<bool>((ref) {
  final profile = ref.watch(matchProfileProvider);
  final s = ref.watch(finishVibeProvider);
  return showFinishVibeCard(profile, s, ref.read(finishVibeClockProvider)());
});

/// One skipped question, asked inside a place's sheet when it fits. Shows
/// nothing for most places.
class VibeQuestionPrompt extends ConsumerStatefulWidget {
  final Place place;
  const VibeQuestionPrompt({super.key, required this.place});

  @override
  ConsumerState<VibeQuestionPrompt> createState() => _VibeQuestionPromptState();
}

class _VibeQuestionPromptState extends ConsumerState<VibeQuestionPrompt> {
  VibePrompt? _prompt;
  bool _done = false;
  bool _thanks = false;
  bool _saving = false;
  String? _error;
  final Set<String> _picked = {};
  bool _noRestrictions = false;

  @override
  void initState() {
    super.initState();
    // After the first frame: picking a prompt updates finishVibeProvider,
    // which can't change while the sheet is being built.
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted) return;
      final profile = ref.read(matchProfileProvider);
      // Only for a signed-in profile the server has computed.
      if (!ref.read(authProvider) || profile.completion == null) return;
      final p = ref.read(finishVibeProvider.notifier).placeOpened(widget.place, profile.skippedQuestions);
      if (p != null) setState(() => _prompt = p);
    });
  }

  Future<void> _save(MatchAnswers Function(MatchAnswers) change) async {
    setState(() {
      _saving = true;
      _error = null;
    });
    final current = ref.read(matchProfileProvider).answers;
    final err = await ref.read(matchProfileProvider.notifier).save(answers: change(current));
    if (!mounted) return;
    setState(() {
      _saving = false;
      _error = err;
      if (err == null) _thanks = true;
    });
  }

  void _notNow() {
    final p = _prompt;
    if (p != null) ref.read(finishVibeProvider.notifier).notNow(p);
    setState(() => _done = true);
  }

  @override
  Widget build(BuildContext context) {
    final p = _prompt;
    final tx = ref.watch(spottoTaxonomyProvider).value;
    if (p == null || _done || tx == null) return const SizedBox.shrink();
    final text = Theme.of(context).textTheme;
    if (_thanks) {
      return _frame(
        Row(
          children: [
            const Icon(Icons.check_circle, color: SpottoColors.accent, size: 18),
            const SizedBox(width: 8),
            Expanded(child: Text('Thanks. Your matches just got better.', style: text.bodyMedium)),
          ],
        ),
      );
    }
    final (title, subtitle, body) = switch (p) {
      VibePrompt.dietary => ('Any food needs?', 'We only show food places that fit these.', _dietary(tx)),
      VibePrompt.interests => ('Want more nights like this?', 'Tell us what you\'re into.', _interests()),
      VibePrompt.company => ('Who do you usually go out with?', 'Pick up to 3. We\'ll start with them.', _company(tx)),
      VibePrompt.budget => (
        'What do you usually spend per person?',
        'Food plus a drink. You can splurge any time.',
        _budget(tx),
      ),
      // Never picked for a place's sheet (pickVibePrompt).
      VibePrompt.thisOrThat || VibePrompt.usualCompany => ('', '', const SizedBox.shrink()),
    };
    return _frame(
      Column(
        key: Key('vibe_prompt_${p.name}'),
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Expanded(child: Text(title, style: text.titleSmall)),
              TextButton(
                key: const Key('vibe_prompt_not_now'),
                onPressed: _saving ? null : _notNow,
                child: const Text('Not now'),
              ),
            ],
          ),
          Text(subtitle, style: text.bodySmall?.copyWith(color: SpottoColors.muted)),
          const SizedBox(height: 10),
          body,
          if (_error != null) ...[
            const SizedBox(height: 6),
            Text(_error!, style: text.bodySmall?.copyWith(color: SpottoColors.coral)),
          ],
        ],
      ),
    );
  }

  Widget _frame(Widget child) => Padding(
    padding: const EdgeInsets.fromLTRB(16, 12, 16, 0),
    child: Container(
      key: const Key('vibe_prompt'),
      padding: const EdgeInsets.fromLTRB(14, 6, 6, 14),
      decoration: BoxDecoration(color: SpottoColors.accentTint, borderRadius: BorderRadius.circular(16)),
      child: child,
    ),
  );

  Widget _saveButton(bool enabled, VoidCallback onSave) => Align(
    alignment: Alignment.centerRight,
    child: Padding(
      padding: const EdgeInsets.only(top: 10, right: 8),
      child: FilledButton(
        key: const Key('vibe_prompt_save'),
        onPressed: enabled && !_saving ? onSave : null,
        child: const Text('Save'),
      ),
    ),
  );

  Widget _dietary(SpottoTaxonomy tx) => Column(
    crossAxisAlignment: CrossAxisAlignment.stretch,
    children: [
      Wrap(
        spacing: 8,
        runSpacing: 8,
        children: [
          for (final d in tx.dietary)
            Pill(
              label: d.label,
              selected: _picked.contains(d.id),
              onTap: () => setState(() {
                _picked.contains(d.id) ? _picked.remove(d.id) : _picked.add(d.id);
                if (_picked.isNotEmpty) _noRestrictions = false;
              }),
            ),
          Pill(
            label: 'No restrictions',
            selected: _noRestrictions,
            onTap: () => setState(() {
              _noRestrictions = !_noRestrictions;
              if (_noRestrictions) _picked.clear();
            }),
          ),
        ],
      ),
      _saveButton(
        _picked.isNotEmpty || _noRestrictions,
        () => _save(
          (a) => a.copyWith(
            dietary: _noRestrictions
                ? const []
                : [
                    for (final d in tx.dietary)
                      if (_picked.contains(d.id)) d.id,
                  ],
          ),
        ),
      ),
    ],
  );

  Widget _company(SpottoTaxonomy tx) => Column(
    crossAxisAlignment: CrossAxisAlignment.stretch,
    children: [
      Wrap(
        spacing: 8,
        runSpacing: 8,
        children: [
          for (final c in tx.company)
            Pill(
              label: c.label,
              selected: _picked.contains(c.id),
              onTap: () => setState(() {
                if (_picked.contains(c.id)) {
                  _picked.remove(c.id);
                } else if (_picked.length < 3) {
                  _picked.add(c.id);
                }
              }),
            ),
        ],
      ),
      // In the order tapped: the first is the default company.
      _saveButton(_picked.isNotEmpty, () => _save((a) => a.copyWith(company: _picked.toList()))),
    ],
  );

  Widget _budget(SpottoTaxonomy tx) => Wrap(
    spacing: 8,
    runSpacing: 8,
    children: [
      for (final b in tx.budgetTiers)
        Pill(
          key: Key('vibe_prompt_budget_${b.tier}'),
          label: b.rangeLabel,
          onTap: _saving ? null : () => _save((a) => a.copyWith(budgetTier: b.tier)),
        ),
    ],
  );

  // Interests is a long list, so it opens the U7 screen on its own.
  Widget _interests() => Align(
    alignment: Alignment.centerLeft,
    child: FilledButton(
      key: const Key('vibe_prompt_open_interests'),
      onPressed: () {
        setState(() => _done = true);
        openFinishVibe(context, steps: const [7]);
      },
      child: const Text('Pick interests'),
    ),
  );
}
