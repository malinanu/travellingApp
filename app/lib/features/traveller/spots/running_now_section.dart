// "Experiences & events · running now" on the Spots tab: one collapsed row
// that expands in place to list every bookable experience and live event
// that hasn't ended. It replaces the "Events nearby" card that used to sit
// on Discover, so dated things live next to the places they belong to.

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../../core/api/api_client.dart';
import '../../../core/l10n/l10n_provider.dart';
import '../../../core/theme/palette.dart';
import '../../../core/widgets/press_scale.dart';
import '../../../data/models/models.dart';
import '../../../data/repositories/repositories.dart';
import '../experiences/experiences_screen.dart' show ExperienceCard;
import '../place_detail/business_drawer.dart';

/// Experiences (GET /experiences) and live events (GET /events plus
/// /experiences?type=event) near the user, merged by service id, keeping
/// only those still running: an undated experience, or one whose next
/// date hasn't ended. Nearest first when the API gave a distance.
final runningExperiencesProvider = Provider.autoDispose<List<ExperienceListing>>((ref) {
  final pos = ref.watch(devicePositionProvider).value?.$1;
  final experiences = ref.watch(experiencesProvider((category: '', lat: pos?.lat, lng: pos?.lng))).value ?? const [];
  final events = ref.watch(eventsFeedProvider((lat: pos?.lat, lng: pos?.lng))).value ?? const [];
  return mergeRunningListings(experiences, events, DateTime.now());
});

/// Pure merge used by [runningExperiencesProvider] (kept separate to test).
List<ExperienceListing> mergeRunningListings(
  List<ExperienceListing> experiences,
  List<ExperienceListing> events,
  DateTime now,
) {
  final seen = <String>{};
  final out = <ExperienceListing>[
    for (final l in [...experiences, ...events])
      if (l.placeId.isNotEmpty &&
          (l.nextOccurrence == null || l.nextOccurrence!.end.isAfter(now)) &&
          seen.add(l.service.id))
        l,
  ];
  out.sort((a, b) => (a.distanceKm ?? double.infinity).compareTo(b.distanceKm ?? double.infinity));
  return out;
}

class RunningNowSection extends ConsumerStatefulWidget {
  const RunningNowSection({super.key});

  @override
  ConsumerState<RunningNowSection> createState() => _RunningNowSectionState();
}

class _RunningNowSectionState extends ConsumerState<RunningNowSection> {
  bool _expanded = false;
  bool _opening = false;

  @override
  Widget build(BuildContext context) {
    final items = ref.watch(runningExperiencesProvider);
    // Nothing running: no row at all, no placeholder.
    if (items.isEmpty) return const SizedBox.shrink();
    final l10n = ref.watch(l10nProvider);
    final text = Theme.of(context).textTheme;

    return Padding(
      padding: const EdgeInsets.fromLTRB(16, 0, 16, 14),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          PressScale(
            key: const Key('spots_running_now'),
            scale: 0.98,
            onTap: () => setState(() => _expanded = !_expanded),
            child: Container(
              padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 12),
              decoration: BoxDecoration(color: Colors.white, borderRadius: BorderRadius.circular(16)),
              child: Row(
                children: [
                  Container(
                    width: 34,
                    height: 34,
                    decoration: BoxDecoration(color: SpottoColors.accentTint, borderRadius: BorderRadius.circular(10)),
                    child: const Icon(Icons.celebration_outlined, size: 18, color: SpottoColors.accent),
                  ),
                  const SizedBox(width: 10),
                  Expanded(
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Text(l10n.experiencesTitle, style: text.labelLarge, maxLines: 1, overflow: TextOverflow.ellipsis),
                        Text('${items.length} running now', style: text.bodySmall, maxLines: 1, overflow: TextOverflow.ellipsis),
                      ],
                    ),
                  ),
                  AnimatedRotation(
                    turns: _expanded ? 0.5 : 0,
                    duration: const Duration(milliseconds: 200),
                    child: const Icon(Icons.expand_more, size: 20, color: SpottoColors.muted),
                  ),
                ],
              ),
            ),
          ),
          AnimatedSize(
            duration: const Duration(milliseconds: 220),
            curve: Curves.easeOut,
            alignment: Alignment.topCenter,
            child: !_expanded
                ? const SizedBox(width: double.infinity)
                : Padding(
                    padding: const EdgeInsets.only(top: 10),
                    child: Column(
                      children: [
                        for (final l in items) ...[
                          ExperienceCard(listing: l, onTap: _opening ? null : () => _open(l)),
                          const SizedBox(height: 10),
                        ],
                      ],
                    ),
                  ),
          ),
        ],
      ),
    );
  }

  /// Opens the host's place sheet, where the booking form lives (same as
  /// the Experiences & events screen).
  Future<void> _open(ExperienceListing listing) async {
    final messenger = ScaffoldMessenger.of(context);
    setState(() => _opening = true);
    try {
      final place = await ref.read(placeDetailsProvider(listing.placeId).future);
      if (mounted) await showBusinessDrawer(context, place);
    } catch (e) {
      messenger.showSnackBar(SnackBar(content: Text(ApiClient.errorMessage(e))));
    } finally {
      if (mounted) setState(() => _opening = false);
    }
  }
}
