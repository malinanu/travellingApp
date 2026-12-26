// Ask-again prompts that follow an event rather than a place's sheet (task
// "Core engine 9/9", spec section 4, "Asking skipped questions later"):
//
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

import '../../../core/theme/palette.dart';
import '../../../core/widgets/pill.dart';
import '../../../data/catalog/match_profile_math.dart';
import '../../../data/repositories/match_profile_repository.dart';
import '../../../data/repositories/repositories.dart';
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
