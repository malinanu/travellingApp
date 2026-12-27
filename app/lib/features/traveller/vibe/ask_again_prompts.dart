// Ask-again prompts that follow an event rather than a place's sheet (task
// "Core engine 9/9", spec section 4, "Asking skipped questions later"):
//
//  * P2, when U7 (interests) was skipped: back on the list after opening a
//    place from live music, party, drinks... results, "Want more nights
//    like this? Tell us what you're into." (maybeAskMoreLikeThis, below).
//  * P3, when the U4 pairs were skipped: right after a post-visit feedback
//    answer, "One more thing: which sounds more like you?" with the pairs
//    still unanswered (ThisOrThatPromptSheet).
//  * P4, when U2 (company) was skipped: once the server suggests the company
//    the user picked in 3 of their last 5 sessions, the suggestion banner
//    reads "Usually out with Friends? Make it your default." (the banner is
//    OverrideSuggestionBanner; the wording and the rule check live here).
//
// Both go through FinishVibeNotifier.claim, so they share the rules of the
// other ask-again prompts (finish_vibe.dart).

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';

import '../../../core/analytics/place_events.dart';
import '../../../core/theme/palette.dart';
import '../../../core/widgets/pill.dart';
import '../../../core_engine/engine_events.dart';
import '../../../core_engine/todays_plan.dart';
import '../../../data/catalog/match_profile_math.dart';
import '../../../data/catalog/spotto_taxonomy.dart';
import '../../../data/models/models.dart';
import '../../../data/repositories/match_profile_repository.dart';
import '../../../data/repositories/repositories.dart';
import '../../../data/repositories/spotto_taxonomy_repository.dart';
import '../onboarding/locals_onboarding_screen.dart';
import 'finish_vibe.dart';

/// The U4 sliders still unanswered in [skipped] ("U4" means all three).
List<String> skippedPairSliders(Iterable<String> skipped) {
  final all = skipped.contains('U4');
  return [
    for (final (slider, _, _) in kThisOrThatPairs)
      if (all || skipped.contains('U4.$slider')) slider,
  ];
}

/// P3: after a post-visit feedback answer, asks the skipped U4 pairs when
/// the ask-again rules allow it (signed in, profile computed by the server).
Future<void> maybeAskThisOrThat(BuildContext context, WidgetRef ref) async {
  if (!ref.read(authProvider)) return;
  final profile = ref.read(matchProfileProvider);
  if (profile.completion == null) return;
  final sliders = skippedPairSliders(profile.skippedQuestions);
  if (sliders.isEmpty) return;
  if (!ref.read(finishVibeProvider.notifier).claim(VibePrompt.thisOrThat, profile.skippedQuestions)) return;
  if (!context.mounted) return;
  final answered = await showModalBottomSheet<bool>(
    context: context,
    isScrollControlled: true,
    useSafeArea: true,
    showDragHandle: true,
    builder: (_) => ThisOrThatPromptSheet(sliders: sliders),
  );
  // Closed without an answer (Not now, a swipe or the back button).
  if (answered != true) await ref.read(finishVibeProvider.notifier).notNow(VibePrompt.thisOrThat);
}

/// The P3 sheet. Pops true once saved.
class ThisOrThatPromptSheet extends ConsumerStatefulWidget {
  final List<String> sliders;
  const ThisOrThatPromptSheet({super.key, required this.sliders});

  @override
  ConsumerState<ThisOrThatPromptSheet> createState() => _ThisOrThatPromptSheetState();
}

class _ThisOrThatPromptSheetState extends ConsumerState<ThisOrThatPromptSheet> {
  final Map<String, String> _picked = {};
  bool _saving = false;
  String? _error;

  Future<void> _save() async {
    setState(() {
      _saving = true;
      _error = null;
    });
    final current = ref.read(matchProfileProvider).answers;
    final err = await ref
        .read(matchProfileProvider.notifier)
        .save(answers: current.copyWith(thisOrThat: {...current.thisOrThat, ..._picked}));
    if (!mounted) return;
    if (err == null) {
      Navigator.of(context).pop(true);
      return;
    }
    setState(() {
      _saving = false;
      _error = err;
    });
  }

  @override
  Widget build(BuildContext context) {
    final text = Theme.of(context).textTheme;
    final pairs = [
      for (final p in kThisOrThatPairs)
        if (widget.sliders.contains(p.$1)) p,
    ];
    return Padding(
      key: const Key('this_or_that_prompt'),
      padding: const EdgeInsets.fromLTRB(20, 0, 20, 20),
      child: Column(
        mainAxisSize: MainAxisSize.min,
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text('One more thing: which sounds more like you?', style: text.titleMedium),
          const SizedBox(height: 14),
          for (final (slider, left, right) in pairs) ...[
            Wrap(
              spacing: 8,
              runSpacing: 8,
              children: [
                for (final (side, label) in [(kPairLeft, left), (kPairRight, right), (kPairBoth, 'Both')])
                  Pill(
                    key: Key('this_or_that_${slider}_$side'),
                    label: label,
                    selected: _picked[slider] == side,
                    onTap: _saving ? null : () => setState(() => _picked[slider] = side),
                  ),
              ],
            ),
            const SizedBox(height: 12),
          ],
          if (_error != null) ...[
            Text(_error!, style: text.bodySmall?.copyWith(color: SpottoColors.coral)),
            const SizedBox(height: 6),
          ],
          Row(
            mainAxisAlignment: MainAxisAlignment.end,
            children: [
              TextButton(
                key: const Key('this_or_that_not_now'),
                onPressed: _saving ? null : () => Navigator.of(context).pop(false),
                child: const Text('Not now'),
              ),
              const SizedBox(width: 4),
              FilledButton(
                key: const Key('this_or_that_save'),
                onPressed: _picked.isEmpty || _saving ? null : _save,
                child: const Text('Save'),
              ),
            ],
          ),
        ],
      ),
    );
  }
}

/// P4's question, e.g. "Usually out with Friends? Make it your default."
/// [companyId] is the suggested comp_* value, [companyLabel] its label.
String usualCompanyPromptText(String companyId, String companyLabel) => companyId == 'comp_solo'
    ? 'Usually out on your own? Make it your default.'
    : 'Usually out with $companyLabel? Make it your default.';

// ---------------------------------------------------------------------------
// P2: "Want more nights like this? Tell us what you're into."
//
// When U7 (interests) was skipped: after the user opens a place from live
// music, party, drinks, sunset, brunch, work café, dessert or activity
// results and comes back to the list, a small sheet offers "Pick my
// interests", which opens U7 with that occasion's chip already picked.
// "nights" in the evening and late time blocks, "spots" the rest of the day.
// It goes through FinishVibeNotifier.claim like P3 and P4, so it shares
// their rules (first session, one per session, "Not now" snooze and cap).

/// The result occasions P2 follows (taxonomy occ_* IDs), in priority order.
const kMoreLikeThisOccasions = [
  'occ_live_music',
  'occ_party',
  'occ_drinks',
  'occ_sunset',
  'occ_brunch',
  'occ_work_cafe',
  'occ_dessert',
  'occ_activity',
];

/// Time blocks where P2 says "nights".
const kNightTimeBlocks = {'tb_evening', 'tb_late'};

/// Categories that are an activity (server matching's fallback occasions).
const _activityCategories = {
  'attractions',
  'parks',
  'museums',
  'art',
  'gyms',
  'surf',
  'cooking',
  'workshops',
  'whale-watching',
  'boat-trips',
  'safari-wildlife',
  'city-tours',
  'wild-camping',
};

final _partyWords = RegExp(r'\b(?:party|parties|dj|djs|club|clubs|clubbing|dancing)\b');
final _drinksWords = RegExp(r'\b(?:bars?|pubs?|cocktails?|craft-cocktails|brewery|taproom|wine|nightlife)\b');
final _workWords = RegExp(r'\b(?:cowork\w*|work-friendly|laptop\w*|remote work)\b');
final _dessertWords = RegExp(r'\b(?:desserts?|ice[- ]cream|gelato|cakes?|pastr\w*|sweets?)\b');

/// The P2 occasion for a place opened from results: the results' own
/// occasion when it is one P2 follows (Today's plan), else one guessed from
/// the place's tags and category. Null when none fits.
String? moreLikeThisOccasion(Place place, {String? resultsOccasion}) {
  if (resultsOccasion != null && kMoreLikeThisOccasions.contains(resultsOccasion)) return resultsOccasion;
  final cat = place.categoryId;
  final text = [...place.tags, ...place.verifiedTags, place.popularFor, place.special, place.type]
      .join(' ')
      .toLowerCase()
      .replaceAll('_', '-');
  if (cat == 'live-music' || isLiveMusicPlace(place)) return 'occ_live_music';
  if (cat == 'nightlife' || _partyWords.hasMatch(text)) return 'occ_party';
  if (cat == 'bars' || cat == 'bar-tours' || _drinksWords.hasMatch(text)) return 'occ_drinks';
  if (text.contains('sunset')) return 'occ_sunset';
  if (text.contains('brunch')) return 'occ_brunch';
  if (_workWords.hasMatch(text)) return 'occ_work_cafe';
  if (_dessertWords.hasMatch(text)) return 'occ_dessert';
  if (_activityCategories.contains(cat)) return 'occ_activity';
  return null;
}

/// P2's question for the time block the user is in.
String moreLikeThisTitle(String timeBlock) =>
    'Want more ${kNightTimeBlocks.contains(timeBlock) ? 'nights' : 'spots'} like this?';

/// The U7 chip to pre-pick for [occasion]: the first of [chips] (the ones
/// U7 shows this user) that sets that occasion tag. Null when none does.
String? interestChipForOccasion(Iterable<InterestChip> chips, String occasion) =>
    chips.where((c) => c.tags.contains(occasion)).firstOrNull?.id;

/// The U7 chips this user sees (visitors get the trip chips).
List<InterestChip> u7ChipsFor(SpottoTaxonomy tx, {required bool visitor}) => visitor
    ? visitorInterestChips(tx.interestChips)
    : tx.interestChips.where((c) => !c.isForVisitors).toList();

/// Where a place was opened from counts as "results" for P2.
const kMoreLikeThisSources = {PlaceEventSource.map, PlaceEventSource.list, PlaceEventSource.search};

/// Opens U7 alone, with [pick] (an int_* chip) already picked.
void openInterestsWith(BuildContext context, String? pick) {
  final q = pick == null ? '' : '&pick=${Uri.encodeQueryComponent(pick)}';
  context.push('/t/vibe/finish?steps=7$q');
}

/// P2: called once a place's sheet has closed and the list shows again.
/// Asks when the rules allow it; does nothing otherwise.
Future<void> maybeAskMoreLikeThis(
  BuildContext context,
  ProviderContainer container,
  Place place, {
  PlaceEventSource source = PlaceEventSource.map,
}) async {
  if (!kMoreLikeThisSources.contains(source)) return;
  if (!container.read(authProvider)) return;
  final profile = container.read(matchProfileProvider);
  // Only for a profile the server has computed, with U7 skipped.
  if (profile.completion == null || !VibePrompt.interests.openIn(profile.skippedQuestions)) return;
  final plan = container.read(todaysPlanProvider);
  final occasion = moreLikeThisOccasion(
    place,
    resultsOccasion: plan != null && plan.isActive ? kServerOccasions[plan.occasionId] : null,
  );
  if (occasion == null) return;
  final SpottoTaxonomy tx;
  try {
    tx = await container.read(spottoTaxonomyProvider.future);
  } catch (_) {
    return;
  }
  if (!context.mounted) return;
  if (!container.read(finishVibeProvider.notifier).claim(VibePrompt.interests, profile.skippedQuestions)) return;
  if (!context.mounted) return;
  final pick = interestChipForOccasion(u7ChipsFor(tx, visitor: profile.isVisitor), occasion);
  final title = moreLikeThisTitle(tx.timeBlockAt(container.read(finishVibeClockProvider)()));
  final data = {'prompt': EnginePrompts.moreLikeThis, 'occasion': occasion};
  void log(EngineEventKind kind) {
    try {
      container.read(engineEventsProvider).log(kind, placeId: place.id, data: data);
    } catch (_) {}
  }

  log(EngineEventKind.promptShown);
  final accepted = await showModalBottomSheet<bool>(
    context: context,
    useSafeArea: true,
    showDragHandle: true,
    builder: (_) => MoreLikeThisPromptSheet(title: title),
  );
  if (accepted == true) {
    log(EngineEventKind.promptAccepted);
    if (context.mounted) openInterestsWith(context, pick);
    return;
  }
  // Closed without an answer (Not now, a swipe or the back button).
  log(EngineEventKind.promptDismissed);
  await container.read(finishVibeProvider.notifier).notNow(VibePrompt.interests);
}

/// The P2 sheet. Pops true for "Pick my interests", false for "Not now".
class MoreLikeThisPromptSheet extends StatelessWidget {
  final String title;
  const MoreLikeThisPromptSheet({super.key, required this.title});

  @override
  Widget build(BuildContext context) {
    final text = Theme.of(context).textTheme;
    return Padding(
      key: const Key('more_like_this_prompt'),
      padding: const EdgeInsets.fromLTRB(20, 0, 20, 20),
      child: Column(
        mainAxisSize: MainAxisSize.min,
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(title, style: text.titleMedium),
          const SizedBox(height: 4),
          Text('Tell us what you\'re into.', style: text.bodyMedium?.copyWith(color: SpottoColors.muted)),
          const SizedBox(height: 16),
          Row(
            mainAxisAlignment: MainAxisAlignment.end,
            children: [
              TextButton(
                key: const Key('more_like_this_not_now'),
                onPressed: () => Navigator.of(context).pop(false),
                child: const Text('Not now'),
              ),
              const SizedBox(width: 4),
              FilledButton(
                key: const Key('more_like_this_pick'),
                onPressed: () => Navigator.of(context).pop(true),
                child: const Text('Pick my interests'),
              ),
            ],
          ),
        ],
      ),
    );
  }
}
