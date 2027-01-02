// Today's plan on Discover: the once-a-day question sheet, the plan chip
// with its refine chips, and the "N spots match your vibe" card.

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';

import '../../../core/analytics/place_events.dart';
import '../../../core/api/api_client.dart';
import '../../../core/location/nearby_alerts.dart';
import '../../../core/l10n/app_language.dart';
import '../../../core/l10n/app_strings.dart';
import '../../../core/l10n/l10n_provider.dart';
import '../../../core/theme/palette.dart';
import '../../../core/widgets/illustration.dart';
import '../../../core/widgets/press_scale.dart';
import '../../../core/widgets/progressive_image.dart';
import '../../../core/widgets/sheet_scaffold.dart';
import '../../../core_engine/discovery_slots.dart';
import '../../../core_engine/moment_override.dart';
import '../../../core_engine/speech_input.dart';
import '../../../core_engine/todays_plan.dart';
import '../../../core_engine/voice_search.dart';
import '../../../data/catalog/discovery.dart';
import '../../../data/catalog/trip_catalog.dart' show tripFmtTime;
import '../../../data/models/models.dart';
import '../../../data/models/trip_plan_models.dart';
import '../../../data/repositories/nearby_alerts_repository.dart';
import '../../../data/repositories/repositories.dart';
import '../../../data/repositories/trip_planner_repository.dart';
import '../ads/ad_tile.dart' show SponsoredLabel;
import '../inspiration/nearby_alerts_ui.dart';
import '../place_detail/business_drawer.dart';
import 'for_you_card.dart';
import 'voice_search_sheet.dart';

String occasionLabel(AppStrings l, String id) => switch (id) {
      'drinks_friends' => l.occDrinksFriends,
      'dinner_date' => l.occDinnerDate,
      'family_dinner' => l.occFamilyDinner,
      'coffee_work' => l.occCoffeeWork,
      'live_music' => l.occLiveMusic,
      'explore' => l.occExplore,
      _ => id,
    };

IconData occasionIcon(String id) => switch (id) {
      'drinks_friends' => Icons.local_bar_outlined,
      'dinner_date' => Icons.favorite_border_rounded,
      'family_dinner' => Icons.family_restroom_rounded,
      'coffee_work' => Icons.local_cafe_outlined,
      'live_music' => Icons.music_note_outlined,
      'explore' => Icons.explore_outlined,
      _ => Icons.auto_awesome_outlined,
    };

String refineLabel(AppStrings l, String id) => switch (id) {
      'live_music' => l.refineLiveMusic,
      'cocktails' => l.refineCocktails,
      'deals' => l.refineDeals,
      'sea_view' => l.refineSeaView,
      'romantic' => l.refineRomantic,
      'kid_friendly' => l.refineKidFriendly,
      'local_food' => l.refineLocalFood,
      'work_friendly' => l.refineWorkFriendly,
      'strong_wifi' => l.refineStrongWifi,
      'open_now' => l.refineOpenNow,
      'hidden_gems' => l.refineHiddenGems,
      _ => id,
    };

/// A match card's label (spec section 8).
String matchLabelText(AppStrings l, MatchLabel label) => switch (label) {
      MatchLabel.great => l.matchLabelGreat,
      MatchLabel.good => l.matchLabelGood,
      MatchLabel.worthALook => l.matchLabelWorthALook,
      MatchLabel.closest => l.matchLabelClosest,
    };

/// The plan's name as the traveller sees it.
String planLabel(AppStrings l, TodaysPlan plan) =>
    plan.label ?? (plan.occasionId != null ? occasionLabel(l, plan.occasionId!) : (plan.customQuery ?? ''));

/// Whether it's evening enough to say "tonight".
bool isEveningNow(DateTime now) => now.hour >= 16;

/// Asks "What's the plan today?". Resolves once the traveller answers,
/// skips or dismisses the sheet.
Future<void> showTodaysPlanSheet(BuildContext context) => showModalBottomSheet<void>(
      context: context,
      isScrollControlled: true,
      backgroundColor: Colors.transparent,
      builder: (_) => const TodaysPlanSheet(),
    );

class TodaysPlanSheet extends ConsumerWidget {
  const TodaysPlanSheet({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final l = ref.watch(l10nProvider);
    final text = Theme.of(context).textTheme;
    final now = ref.watch(planClockProvider)();
    final plan = ref.watch(todaysPlanProvider);
    final nearby = ref.watch(nearbyAlertsProvider);
    final notifier = ref.read(todaysPlanProvider.notifier);
    // The admin's options (discovery list), else the bundled ones.
    final items = ref.watch(discoverySlotProvider(DiscoverySlot.todaysPlan));
    final lang = ref.watch(discoveryLanguageProvider);

    void chosen() {
      Navigator.of(context).pop();
      _askNotificationsOnce(ref);
    }

    Future<void> somethingElse() async {
      // This sheet closes first, so take what's needed from it beforehand.
      final container = ProviderScope.containerOf(context);
      final rootContext = Navigator.of(context, rootNavigator: true).context;
      final time = ref.read(timeFilterProvider);
      final current = ref.read(momentOverrideProvider);
      final speech = ref.read(speechRecognizerProvider);
      final sinhala = ref.read(appLanguageProvider) == AppLanguage.si;
      final conversation = ref.read(voiceConversationAvailableProvider);
      final textSearch = ref.read(typedVibeSearchProvider);
      Navigator.of(context).pop();
      if (!rootContext.mounted) return;
      final result = await showSomethingElseSheet(
        rootContext,
        currentOverride: current,
        timeSlot: time,
        speechRecognizer: speech,
        appInSinhala: sinhala,
        voiceConversation: conversation,
        textSearch: textSearch,
      );
      if (result == null || result.isCleared) return;
      if (result.startsConversation) {
        if (!rootContext.mounted) return;
        final outcome = await showVoiceSearchSheet(
          rootContext,
          firstUtterance: result.query ?? '',
          recognizer: speech,
          appInSinhala: sinhala,
        );
        if (outcome == null || outcome.query.isEmpty) return;
        final plan = container.read(todaysPlanProvider.notifier);
        if (outcome.hasResults) {
          plan.chooseVoiceResults(outcome.query, outcome.matches, label: outcome.label, area: outcome.area);
        } else {
          plan.chooseCustom(outcome.query, label: outcome.label, area: outcome.area);
        }
        return;
      }
      container
          .read(todaysPlanProvider.notifier)
          .chooseSearch(result.query ?? result.moment?.title ?? '', result.searchReply);
    }

    return SheetScaffold(
      padding: const EdgeInsets.fromLTRB(20, 4, 20, 20),
      child: SafeArea(
        top: false,
        // Scrolls when the screen is short (a phone held sideways).
        child: SingleChildScrollView(
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Text(
                isEveningNow(now) ? l.planQuestionTonight : l.planQuestionToday,
                style: text.titleLarge?.copyWith(fontWeight: FontWeight.w800, color: SpottoColors.ink),
              ),
              const SizedBox(height: 4),
              Text(l.planQuestionHint, style: text.bodyMedium?.copyWith(color: SpottoColors.muted)),
              const SizedBox(height: 16),
              // On a trip day the sheet opens on that day's plan.
              const TripTodaySection(),
              Wrap(
                spacing: 8,
                runSpacing: 8,
                children: [
                  if (items == null)
                    for (final o in occasionsForDay(now))
                      _OccasionChip(
                        key: Key('plan_occasion_${o.id}'),
                        icon: occasionIcon(o.id),
                        label: occasionLabel(l, o.id),
                        selected: plan?.occasionId == o.id,
                        onTap: () {
                          notifier.choose(o);
                          chosen();
                        },
                      )
                  else
                    for (final it in planItemsForDay(items, now))
                      _OccasionChip(
                        key: Key('plan_occasion_${it.key}'),
                        icon: it.untouchedBuiltIn ? occasionIcon(it.key) : discoveryIcon(it.icon),
                        label: it.untouchedBuiltIn ? occasionLabel(l, it.key) : it.labelFor(lang),
                        selected: plan != null &&
                            (plan.itemKey == it.key || (plan.itemKey == null && it.builtIn && plan.occasionId == it.key)),
                        onTap: () {
                          notifier.chooseItem(it, label: it.labelFor(lang));
                          chosen();
                        },
                      ),
                  _OccasionChip(
                    key: const Key('plan_something_else'),
                    icon: Icons.search_rounded,
                    label: l.planSomethingElse,
                    selected: plan?.customQuery != null,
                    onTap: somethingElse,
                  ),
                ],
              ),
              const SizedBox(height: 12),
              // Its own Material: the sheet's coloured background would hide
              // the tile's ink otherwise.
              Material(
                type: MaterialType.transparency,
                child: SwitchListTile.adaptive(
                  key: const Key('plan_travel_alerts'),
                  contentPadding: EdgeInsets.zero,
                  value: nearby.enabled,
                  activeThumbColor: SpottoColors.accent,
                  title: Text(l.vibeTravelAlerts, style: text.bodyMedium?.copyWith(fontWeight: FontWeight.w600)),
                  onChanged: (on) => on
                      ? enableNearbyAlertsFlow(context, ref)
                      : ref.read(nearbyAlertsProvider.notifier).disable(),
                ),
              ),
              Align(
                alignment: Alignment.centerRight,
                child: TextButton(
                  key: const Key('plan_skip'),
                  onPressed: () {
                    notifier.skip();
                    Navigator.of(context).pop();
                  },
                  child: Text(plan?.isActive == true ? l.planClear : l.planSkipToday),
                ),
              ),
            ],
          ),
        ),
      ),
    );
  }
}

/// Today's slots from the day planner, when the current trip covers today
/// (or a visitor's trip is coming up). Tapping a pick opens the place;
/// tapping the header opens that day in the Trip tab. Shows nothing when
/// there's no trip day or no plan for it.
class TripTodaySection extends ConsumerWidget {
  const TripTodaySection({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final today = ref.watch(tripTodayProvider);
    if (today == null) return const SizedBox.shrink();
    final q = tripDayQueryFor(today.trip, today.dayIndex, date: today.date);
    if (q == null) return const SizedBox.shrink();
    final result = ref.watch(tripDayPlanProvider(q)).value;
    final slots = [
      for (final s in result?.plan.slots ?? const <DayPlanSlot>[])
        if (s.picks.isNotEmpty) s,
    ];
    if (slots.isEmpty) return const SizedBox.shrink();
    final where = today.trip.effectiveLocation(today.dayIndex) ?? destinationName(q.destinationId);

    void openTripDay() {
      final router = GoRouter.of(context);
      ref.read(tripFocusDayProvider.notifier).focus(today.dayIndex);
      Navigator.of(context).pop();
      router.go('/t/trip');
    }

    void openPlace(Place p) {
      final rootContext = Navigator.of(context, rootNavigator: true).context;
      Navigator.of(context).pop();
      if (rootContext.mounted) showBusinessDrawer(rootContext, p, source: PlaceEventSource.trip);
    }

    return Container(
      key: const Key('plan_trip_today'),
      margin: const EdgeInsets.only(bottom: 14),
      padding: const EdgeInsets.fromLTRB(12, 8, 12, 8),
      decoration: BoxDecoration(
        color: SpottoColors.accentTint,
        borderRadius: BorderRadius.circular(16),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          InkWell(
            onTap: openTripDay,
            child: Padding(
              padding: const EdgeInsets.symmetric(vertical: 4),
              child: Row(
                children: [
                  const Icon(Icons.luggage_outlined, size: 17, color: SpottoColors.accent),
                  const SizedBox(width: 6),
                  Expanded(
                    child: Text(
                      'Your trip today · $where',
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: const TextStyle(fontSize: 14, fontWeight: FontWeight.w800, color: SpottoColors.ink),
                    ),
                  ),
                  const Icon(Icons.chevron_right_rounded, size: 18, color: SpottoColors.accent),
                ],
              ),
            ),
          ),
          for (final s in slots.take(5))
            InkWell(
              key: Key('plan_trip_slot_${s.slot}'),
              onTap: () => openPlace(s.picks.first.place),
              child: Padding(
                padding: const EdgeInsets.symmetric(vertical: 5),
                child: Row(
                  children: [
                    SizedBox(
                      width: 112,
                      child: Text(
                        '${tripFmtTime(s.minutes)} ${slotLabel(s.slot)}',
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: const TextStyle(fontSize: 11.5, fontWeight: FontWeight.w800, color: SpottoColors.accent),
                      ),
                    ),
                    Expanded(
                      child: Text(
                        s.picks.first.place.name,
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: const TextStyle(fontSize: 13, fontWeight: FontWeight.w700, color: SpottoColors.ink),
                      ),
                    ),
                  ],
                ),
              ),
            ),
        ],
      ),
    );
  }
}

const _kPlanNotifAskedKey = 'spotto_plan_notif_asked';

/// The first time a plan is chosen, asks to show notifications, so the
/// evening reminder (and travel alerts) can appear. Asked once only.
void _askNotificationsOnce(WidgetRef ref) {
  final store = ref.read(localStoreProvider);
  if (store.getBool(_kPlanNotifAskedKey)) return;
  store.setBool(_kPlanNotifAskedKey, true);
  requestNearbyNotificationPermission().catchError((_) => false);
}

class _OccasionChip extends StatelessWidget {
  const _OccasionChip({super.key, required this.icon, required this.label, required this.selected, required this.onTap});
  final IconData icon;
  final String label;
  final bool selected;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    return PressScale(
      scale: 0.96,
      onTap: onTap,
      child: Container(
        padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 11),
        decoration: BoxDecoration(
          color: selected ? SpottoColors.accent : Colors.white,
          borderRadius: BorderRadius.circular(999),
          border: Border.all(color: selected ? SpottoColors.accent : SpottoColors.line),
        ),
        child: Row(
          mainAxisSize: MainAxisSize.min,
          children: [
            Icon(icon, size: 18, color: selected ? Colors.white : SpottoColors.accent),
            const SizedBox(width: 6),
            Text(
              label,
              style: TextStyle(
                fontSize: 14,
                fontWeight: FontWeight.w700,
                color: selected ? Colors.white : SpottoColors.ink,
              ),
            ),
          ],
        ),
      ),
    );
  }
}

/// Under the search pill: the active plan ("Tonight: Drinks with friends")
/// and its refine chips; or, with no plan yet, a chip asking the question.
class PlanChipsRow extends ConsumerWidget {
  const PlanChipsRow({super.key, required this.onOpenSheet});
  final VoidCallback onOpenSheet;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final l = ref.watch(l10nProvider);
    final plan = ref.watch(todaysPlanProvider);
    final now = ref.watch(planClockProvider)();
    final active = plan != null && plan.isActive;
    return SizedBox(
      height: 38,
      child: ListView(
        scrollDirection: Axis.horizontal,
        clipBehavior: Clip.none,
        children: [
          _Pill(
            key: const Key('plan_chip'),
            selected: active,
            onTap: onOpenSheet,
            child: Row(
              mainAxisSize: MainAxisSize.min,
              children: [
                Icon(
                  active ? occasionIcon(plan.occasionId ?? '') : Icons.auto_awesome_outlined,
                  size: 16,
                  color: active ? Colors.white : SpottoColors.accent,
                ),
                const SizedBox(width: 6),
                Text(
                  !active
                      ? (isEveningNow(now) ? l.planQuestionTonight : l.planQuestionToday)
                      : (isEveningNow(now) ? l.planChipTonight(planLabel(l, plan)) : l.planChipToday(planLabel(l, plan))),
                  style: TextStyle(
                    fontSize: 13,
                    fontWeight: FontWeight.w700,
                    color: active ? Colors.white : SpottoColors.ink,
                  ),
                ),
                Icon(Icons.expand_more_rounded, size: 18, color: active ? Colors.white : SpottoColors.muted),
              ],
            ),
          ),
          if (active)
            for (final chip in refineChipsFor(plan)) ...[
              const SizedBox(width: 8),
              _Pill(
                key: Key('plan_refine_${chip.id}'),
                selected: plan.refines.contains(chip.id),
                onTap: () => ref.read(todaysPlanProvider.notifier).toggleRefine(chip.id),
                child: Text(
                  refineLabel(l, chip.id),
                  style: TextStyle(
                    fontSize: 13,
                    fontWeight: FontWeight.w700,
                    color: plan.refines.contains(chip.id) ? Colors.white : SpottoColors.ink,
                  ),
                ),
              ),
            ],
        ],
      ),
    );
  }
}

class _Pill extends StatelessWidget {
  const _Pill({super.key, required this.child, required this.onTap, this.selected = false});
  final Widget child;
  final VoidCallback onTap;
  final bool selected;

  @override
  Widget build(BuildContext context) {
    return PressScale(
      scale: 0.96,
      onTap: onTap,
      child: Container(
        height: 38,
        padding: const EdgeInsets.symmetric(horizontal: 14),
        alignment: Alignment.center,
        decoration: BoxDecoration(
          color: selected ? SpottoColors.accent : Colors.white,
          borderRadius: BorderRadius.circular(999),
          boxShadow: const [BoxShadow(color: SpottoColors.inkShadow, blurRadius: 10, offset: Offset(0, 3))],
        ),
        child: child,
      ),
    );
  }
}

/// "3 spots match your vibe · Within 5 km · this evening", the radius
/// choice, and the ranked list. Shown above the time switch while a plan is
/// active.
class VibeMatchesCard extends ConsumerWidget {
  const VibeMatchesCard({
    super.key,
    required this.timeLabel,
    required this.onOpenPlace,
    required this.onChangePlan,
    this.listMaxHeight = 196,
  });

  /// "evening", for the subtitle.
  final String timeLabel;
  final void Function(Place) onOpenPlace;
  final VoidCallback onChangePlan;
  final double listMaxHeight;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final l = ref.watch(l10nProvider);
    final text = Theme.of(context).textTheme;
    final vibe = ref.watch(vibeMatchesProvider);
    final km = vibe.radiusKm.round();
    final matches = vibe.matches;
    final where = vibe.centerIsDevice ? timeLabel : '$timeLabel · ${l.vibeAroundMap}';
    final showAll = ref.watch(vibeShowAllProvider);

    return Container(
      key: const Key('vibe_matches_card'),
      decoration: BoxDecoration(
        color: Colors.white,
        borderRadius: BorderRadius.circular(22),
        boxShadow: const [BoxShadow(color: SpottoColors.inkShadow, blurRadius: 16, offset: Offset(0, 6))],
      ),
      padding: const EdgeInsets.fromLTRB(16, 14, 16, 10),
      child: Column(
        mainAxisSize: MainAxisSize.min,
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(
                      matches.isEmpty
                          ? l.vibeNoMatches(km)
                          : matches.length == 1
                              ? l.vibeOneMatch
                              : l.vibeMatchCount(matches.length),
                      key: const Key('vibe_matches_title'),
                      style: text.titleMedium?.copyWith(fontWeight: FontWeight.w800, color: SpottoColors.ink),
                    ),
                    const SizedBox(height: 2),
                    Text(l.vibeWithin(km, where), style: text.bodySmall?.copyWith(color: SpottoColors.muted)),
                  ],
                ),
              ),
              TextButton(
                key: const Key('vibe_show_all'),
                onPressed: () => ref.read(vibeShowAllProvider.notifier).toggle(),
                style: TextButton.styleFrom(visualDensity: VisualDensity.compact),
                child: Text(showAll ? l.vibeOnlyMatches : l.vibeShowAll),
              ),
            ],
          ),
          const SizedBox(height: 8),
          Row(
            children: [
              for (final r in kVibeRadiusOptions) ...[
                ChoiceChip(
                  key: Key('vibe_radius_${r.round()}'),
                  label: Text('${r.round()} km'),
                  selected: vibe.radiusKm == r,
                  visualDensity: VisualDensity.compact,
                  showCheckmark: false,
                  selectedColor: SpottoColors.accentTint,
                  onSelected: (_) => ref.read(vibeRadiusProvider.notifier).set(r),
                ),
                const SizedBox(width: 6),
              ],
            ],
          ),
          const SizedBox(height: 6),
          if (matches.isEmpty)
            Wrap(
              spacing: 8,
              children: [
                if (vibe.radiusKm < kVibeRadiusOptions.last)
                  OutlinedButton(
                    key: const Key('vibe_try_wider'),
                    onPressed: () => ref.read(vibeRadiusProvider.notifier).set(kVibeRadiusOptions.last),
                    child: Text(l.vibeTryWider(kVibeRadiusOptions.last.round())),
                  ),
                OutlinedButton(onPressed: onChangePlan, child: Text(l.vibeChangePlan)),
              ],
            )
          else
            ConstrainedBox(
              constraints: BoxConstraints(maxHeight: listMaxHeight),
              child: ListView.separated(
                shrinkWrap: true,
                padding: EdgeInsets.zero,
                itemCount: matches.length,
                separatorBuilder: (_, _) => const SizedBox(height: 8),
                itemBuilder: (_, i) => _MatchRow(match: matches[i], onTap: () => onOpenPlace(matches[i].place)),
              ),
            ),
          // The sponsored slot sits apart from the ranked list, labelled.
          if (vibe.sponsored case final s?) ...[
            const SizedBox(height: 10),
            _MatchRow(match: s, sponsored: true, onTap: () => onOpenPlace(s.place)),
          ],
        ],
      ),
    );
  }
}

class _MatchRow extends ConsumerWidget {
  const _MatchRow({required this.match, required this.onTap, this.sponsored = false});
  final VibeMatch match;
  final VoidCallback onTap;

  /// The plan's sponsored slot: labelled, outside the ranked list.
  final bool sponsored;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final l = ref.watch(l10nProvider);
    final p = match.place;
    final best = match.isBestDeal;
    return PressScale(
      scale: 0.98,
      onTap: onTap,
      child: Container(
        key: Key(sponsored ? 'vibe_sponsored_${p.id}' : 'vibe_match_${p.id}'),
        padding: const EdgeInsets.all(8),
        decoration: BoxDecoration(
          color: best ? const Color(0xFFFFF8E5) : SpottoColors.sand,
          borderRadius: BorderRadius.circular(16),
          border: Border.all(
            color: sponsored ? const Color(0xFFFFB300) : (best ? SpottoColors.sun : Colors.transparent),
            width: sponsored ? 1.5 : 2,
          ),
        ),
        child: Row(
          children: [
            ClipRRect(
              borderRadius: BorderRadius.circular(12),
              child: SizedBox(
                width: 52,
                height: 52,
                child: p.cover.isNotEmpty
                    ? ProgressiveImage(
                        url: resolveMediaUrl(p.coverThumb.isNotEmpty ? p.coverThumb : p.cover),
                        microThumb: p.coverMicro,
                        fit: BoxFit.cover,
                        errorBuilder: (_) => Illustration(kind: p.photo),
                      )
                    : Illustration(kind: p.photo),
              ),
            ),
            const SizedBox(width: 12),
            Expanded(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Row(
                    children: [
                      Flexible(
                        child: Text(
                          p.name,
                          maxLines: 1,
                          overflow: TextOverflow.ellipsis,
                          style: const TextStyle(fontSize: 15, fontWeight: FontWeight.w800, color: SpottoColors.ink),
                        ),
                      ),
                      if (sponsored) ...[
                        const SizedBox(width: 6),
                        const SponsoredLabel(onLight: true),
                      ],
                    ],
                  ),
                  const SizedBox(height: 2),
                  Text(
                    '${l.vibeMatchLine(match.percent, match.distanceKm.toStringAsFixed(1))} · ${matchLabelText(l, match.label)}',
                    key: Key('vibe_match_label_${p.id}'),
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: const TextStyle(fontSize: 12.5, fontWeight: FontWeight.w600, color: SpottoColors.accent),
                  ),
                  if (match.reasons.isNotEmpty) ...[
                    const SizedBox(height: 2),
                    Text(
                      match.reasons.take(kMaxMatchReasons).join(' · '),
                      key: Key('vibe_match_reasons_${p.id}'),
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: const TextStyle(fontSize: 11.5, fontWeight: FontWeight.w600, color: SpottoColors.muted),
                    ),
                  ],
                  if (p.deal.active && (p.deal.label?.isNotEmpty ?? false)) ...[
                    const SizedBox(height: 4),
                    Container(
                      padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 2),
                      decoration: BoxDecoration(
                        color: best ? SpottoColors.sun : SpottoColors.accentTint,
                        borderRadius: BorderRadius.circular(999),
                      ),
                      child: Text(
                        p.deal.label!,
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: const TextStyle(fontSize: 11.5, fontWeight: FontWeight.w800, color: SpottoColors.ink),
                      ),
                    ),
                  ],
                ],
              ),
            ),
          ],
        ),
      ),
    );
  }
}

/// The first "For you" slide while a plan is on: how many spots match,
/// and the best deal. Tapping it opens the full list.
class VibeSummarySlide extends ConsumerWidget {
  const VibeSummarySlide({super.key, required this.timeLabel, required this.onTap});
  final String timeLabel;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final l = ref.watch(l10nProvider);
    final vibe = ref.watch(vibeMatchesProvider);
    final km = vibe.radiusKm.round();
    final n = vibe.matches.length;
    final best = vibe.bestDeal;
    return ForYouSlide(
      icon: Icons.radar_rounded,
      title: n == 0 ? l.vibeNoMatches(km) : (n == 1 ? l.vibeOneMatch : l.vibeMatchCount(n)),
      subtitle: [
        l.vibeWithin(km, timeLabel),
        if (best != null) '${l.vibeBestDeal}: ${best.place.name}',
      ].join(' · '),
      onTap: onTap,
    );
  }
}

/// The full list of today's matches, as a sheet over Discover.
Future<void> showVibeMatchesSheet(
  BuildContext context, {
  required String timeLabel,
  required VoidCallback onChangePlan,
  required void Function(Place) onOpenPlace,
}) =>
    showModalBottomSheet<void>(
      context: context,
      isScrollControlled: true,
      backgroundColor: Colors.transparent,
      builder: (sheetContext) => SafeArea(
        top: false,
        child: Padding(
          padding: const EdgeInsets.fromLTRB(12, 0, 12, 12),
          child: VibeMatchesCard(
            timeLabel: timeLabel,
            listMaxHeight: MediaQuery.sizeOf(sheetContext).height * 0.5,
            onChangePlan: () {
              Navigator.of(sheetContext).pop();
              onChangePlan();
            },
            onOpenPlace: (p) {
              Navigator.of(sheetContext).pop();
              onOpenPlace(p);
            },
          ),
        ),
      ),
    );

/// Today's matches side by side over the map, all at once: photo, name and
/// how well each one fits. Swipe along; tap one to open it. The sponsored
/// slot, when there is one, comes last with its label.
class VibeSpotStrip extends ConsumerWidget {
  const VibeSpotStrip({super.key, required this.onOpenPlace});
  final void Function(Place) onOpenPlace;

  static const height = 76.0;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final vibe = ref.watch(vibeMatchesProvider);
    final spots = [...vibe.matches, ?vibe.sponsored];
    if (spots.isEmpty) return const SizedBox.shrink();
    final calm = MediaQuery.disableAnimationsOf(context);
    return SizedBox(
      height: height,
      child: ListView.separated(
        key: const Key('vibe_spot_strip'),
        scrollDirection: Axis.horizontal,
        clipBehavior: Clip.none,
        itemCount: spots.length,
        separatorBuilder: (_, _) => const SizedBox(width: 8),
        itemBuilder: (_, i) {
          final m = spots[i];
          final card = _SpotCard(
            match: m,
            sponsored: identical(m, vibe.sponsored),
            onTap: () => onOpenPlace(m.place),
          );
          if (calm) return card;
          // A quick slide-in, one card a beat after the other; never holds
          // up a tap.
          return TweenAnimationBuilder<double>(
            key: ValueKey('spot_in_${m.place.id}'),
            tween: Tween(begin: 0, end: 1),
            duration: Duration(milliseconds: 140 + 30 * i.clamp(0, 5)),
            curve: Curves.easeOutCubic,
            builder: (_, v, child) => Opacity(
              opacity: v,
              child: Transform.translate(offset: Offset(16 * (1 - v), 0), child: child),
            ),
            child: card,
          );
        },
      ),
    );
  }
}

class _SpotCard extends ConsumerWidget {
  const _SpotCard({required this.match, required this.onTap, this.sponsored = false});
  final VibeMatch match;
  final VoidCallback onTap;
  final bool sponsored;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final p = match.place;
    final best = match.isBestDeal;
    return PressScale(
      scale: 0.97,
      onTap: onTap,
      child: Container(
        key: Key('vibe_spot_${p.id}'),
        width: 212,
        padding: const EdgeInsets.all(8),
        decoration: BoxDecoration(
          color: Colors.white,
          borderRadius: BorderRadius.circular(18),
          border: Border.all(
            color: sponsored ? const Color(0xFFFFB300) : (best ? SpottoColors.sun : SpottoColors.line),
            width: sponsored || best ? 1.5 : 1,
          ),
          boxShadow: const [BoxShadow(color: SpottoColors.inkShadow, blurRadius: 12, offset: Offset(0, 4))],
        ),
        child: Row(
          children: [
            ClipRRect(
              borderRadius: BorderRadius.circular(12),
              child: SizedBox(
                width: 58,
                height: 58,
                child: p.cover.isNotEmpty
                    ? ProgressiveImage(
                        url: resolveMediaUrl(p.coverThumb.isNotEmpty ? p.coverThumb : p.cover),
                        microThumb: p.coverMicro,
                        fit: BoxFit.cover,
                        errorBuilder: (_) => Illustration(kind: p.photo),
                      )
                    : Illustration(kind: p.photo),
              ),
            ),
            const SizedBox(width: 10),
            Expanded(
              child: Column(
                mainAxisAlignment: MainAxisAlignment.center,
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Text(
                    p.name,
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: const TextStyle(fontSize: 14, fontWeight: FontWeight.w800, color: SpottoColors.ink),
                  ),
                  const SizedBox(height: 4),
                  Row(
                    children: [
                      Container(
                        key: Key('vibe_spot_percent_${p.id}'),
                        padding: const EdgeInsets.symmetric(horizontal: 7, vertical: 2),
                        decoration: BoxDecoration(
                          color: SpottoColors.accentTint,
                          borderRadius: BorderRadius.circular(999),
                        ),
                        child: Text(
                          '${match.percent}%',
                          style: const TextStyle(fontSize: 12, fontWeight: FontWeight.w800, color: SpottoColors.accent),
                        ),
                      ),
                      const SizedBox(width: 6),
                      Flexible(
                        child: sponsored
                            ? const SponsoredLabel(onLight: true)
                            : Text(
                                '${match.distanceKm.toStringAsFixed(1)} km',
                                maxLines: 1,
                                overflow: TextOverflow.ellipsis,
                                style: const TextStyle(
                                    fontSize: 12, fontWeight: FontWeight.w600, color: SpottoColors.muted),
                              ),
                      ),
                    ],
                  ),
                ],
              ),
            ),
          ],
        ),
      ),
    );
  }
}
