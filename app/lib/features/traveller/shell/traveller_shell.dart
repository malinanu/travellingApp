// Traveller shell: 3 bottom tabs (Discover / Spots / Trip), the story
// mini-player above them while audio is loaded, and the floating Guide FAB.
// Guides and stories are found through search (/t/search).

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';

import '../../../core/audio/guide_proximity.dart';
import '../../../core/l10n/l10n_provider.dart';
import '../../../core/theme/palette.dart';
import '../../../core_engine/post_visit_prompt.dart';
import '../profile/legal_pages.dart';
import '../stories/story_player.dart';

class TravellerShell extends ConsumerStatefulWidget {
  final StatefulNavigationShell shell;

  /// The current route, so the mini-player can hide on the story it plays.
  final String location;
  const TravellerShell({super.key, required this.shell, required this.location});

  @override
  ConsumerState<TravellerShell> createState() => _TravellerShellState();
}

class _TravellerShellState extends ConsumerState<TravellerShell> {
  Offset _fabPosition = const Offset(300, 500);

  @override
  Widget build(BuildContext context) {
    final l10n = ref.watch(l10nProvider);
    final nearbyGuide = ref.watch(nearbyAudioGuideProvider);
    final hideNearbyPrompt = nearbyGuide == null ||
        widget.location.startsWith('/story/${nearbyGuide.item.id}');

    return PopScope(
      canPop: widget.shell.currentIndex == 0,
      onPopInvokedWithResult: (didPop, result) {
        if (didPop) return;
        if (widget.shell.currentIndex != 0) {
          widget.shell.goBranch(0);
        }
      },
      child: Scaffold(
        body: Stack(
          children: [
            // Asks "How was …?" on app open after a redeem or reservation.
            // Asks to accept a newly published Terms version (legal_pages.dart).
            PostVisitFeedbackPrompt(child: LegalAcceptPrompt(child: widget.shell)),
            if (!hideNearbyPrompt)
              Positioned(
                top: MediaQuery.of(context).padding.top + 8,
                left: 16,
                right: 16,
                child: Material(
                  elevation: 6,
                  borderRadius: BorderRadius.circular(16),
                  color: SpottoColors.ink,
                  child: Padding(
                    padding: const EdgeInsets.fromLTRB(14, 10, 8, 10),
                    child: Row(
                      children: [
                        const Icon(Icons.headphones_rounded, color: SpottoColors.sun, size: 22),
                        const SizedBox(width: 10),
                        Expanded(
                          child: Column(
                            crossAxisAlignment: CrossAxisAlignment.start,
                            mainAxisSize: MainAxisSize.min,
                            children: [
                              Text(
                                'Near ${nearbyGuide.item.title}',
                                maxLines: 1,
                                overflow: TextOverflow.ellipsis,
                                style: const TextStyle(
                                  color: Colors.white,
                                  fontWeight: FontWeight.w800,
                                  fontSize: 13,
                                ),
                              ),
                              Text(
                                '${nearbyGuide.distanceMeters.round()}m away · Audio guide ready',
                                style: const TextStyle(
                                  color: Colors.white70,
                                  fontSize: 11.5,
                                ),
                              ),
                            ],
                          ),
                        ),
                        TextButton(
                          onPressed: () {
                            final id = nearbyGuide.item.id;
                            ref.read(dismissedProximityGuidesProvider.notifier).update(
                                  (s) => {...s, id},
                                );
                            context.push('/story/$id');
                          },
                          child: const Text(
                            'Listen',
                            style: TextStyle(
                              color: SpottoColors.sun,
                              fontWeight: FontWeight.w800,
                            ),
                          ),
                        ),
                        IconButton(
                          tooltip: 'Dismiss',
                          icon: const Icon(Icons.close_rounded, color: Colors.white70, size: 18),
                          onPressed: () {
                            final id = nearbyGuide.item.id;
                            ref.read(dismissedProximityGuidesProvider.notifier).update(
                                  (s) => {...s, id},
                                );
                          },
                        ),
                      ],
                    ),
                  ),
                ),
              ),
            Positioned(
              left: _fabPosition.dx,
              top: _fabPosition.dy,
              child: GestureDetector(
                onPanUpdate: (details) {
                  setState(() {
                    _fabPosition += details.delta;
                  });
                },
                child: Container(
                  width: 58,
                  height: 58,
                  decoration: BoxDecoration(
                    shape: BoxShape.circle,
                    gradient: const LinearGradient(
                      begin: Alignment.topLeft,
                      end: Alignment.bottomRight,
                      colors: [SpottoColors.accent2, SpottoColors.accent],
                    ),
                    border: Border.all(color: Colors.white, width: 3),
                    boxShadow: const [BoxShadow(color: SpottoColors.inkShadow, blurRadius: 12, offset: Offset(0, 5))],
                  ),
                  child: Material(
                    color: Colors.transparent,
                    shape: const CircleBorder(),
                    child: InkWell(
                      customBorder: const CircleBorder(),
                      onTap: () => context.push('/t/guide'),
                      child: const Icon(Icons.emoji_objects_outlined, color: Colors.white, size: 26),
                    ),
                  ),
                ),
              ),
            ),
          ],
        ),
        bottomNavigationBar: Column(
          mainAxisSize: MainAxisSize.min,
          children: [
            StoryMiniPlayer(location: widget.location),
            NavigationBar(
              selectedIndex: widget.shell.currentIndex,
              onDestinationSelected: (i) => widget.shell.goBranch(i, initialLocation: i == widget.shell.currentIndex),
              backgroundColor: Colors.white,
              indicatorColor: SpottoColors.accentTint,
              destinations: [
                NavigationDestination(
                  icon: const Icon(Icons.explore_outlined),
                  selectedIcon: const Icon(Icons.explore),
                  label: l10n.navDiscover,
                ),
                NavigationDestination(
                  icon: const Icon(Icons.place_outlined),
                  selectedIcon: const Icon(Icons.place),
                  label: l10n.navSpots,
                ),
                NavigationDestination(
                  icon: const Icon(Icons.route_outlined),
                  selectedIcon: const Icon(Icons.route),
                  label: l10n.navTrip,
                ),
              ],
            ),
          ],
        ),
      ),
    );
  }
}
