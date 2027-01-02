// Traveller shell: 3 tabs (Discover / Spots / Trip), the story mini-player
// while audio is loaded, and the floating Guide FAB. The tabs sit in a bottom
// bar on phones and in a side rail on tablets and phones held sideways.
// Guides and stories are found through search (/t/search).

import 'dart:math' as math;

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

/// From this width the tabs move from the bottom bar to a side rail
/// (tablets, and phones held sideways, where the bar eats the short height).
const double kSideRailMinWidth = 600;

const double _fabSize = 58;

/// How far above the bottom of the screen the Guide button starts, so it
/// clears Discover's moment card and time-of-day bar.
const double _fabStartAboveBottom = 246;

class _TravellerShellState extends ConsumerState<TravellerShell> {
  /// Where the phone's Guide button was dragged to, as a share (0..1) of the
  /// room it can move in, so it stays on screen after the room changes.
  /// Null until it's dragged.
  Offset? _fab;

  void _goBranch(int i) => widget.shell.goBranch(i, initialLocation: i == widget.shell.currentIndex);

  @override
  Widget build(BuildContext context) {
    final l10n = ref.watch(l10nProvider);
    final nearbyGuide = ref.watch(nearbyAudioGuideProvider);
    final hideNearbyPrompt = nearbyGuide == null || widget.location.startsWith('/story/${nearbyGuide.item.id}');

    return PopScope(
      canPop: widget.shell.currentIndex == 0,
      onPopInvokedWithResult: (didPop, result) {
        if (didPop) return;
        if (widget.shell.currentIndex != 0) {
          widget.shell.goBranch(0);
        }
      },
      child: LayoutBuilder(
        builder: (context, box) {
          final rail = box.maxWidth >= kSideRailMinWidth;
          final content = Stack(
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
                                  "You're at ${nearbyGuide.atName}",
                                  maxLines: 1,
                                  overflow: TextOverflow.ellipsis,
                                  style: const TextStyle(
                                    color: Colors.white,
                                    fontWeight: FontWeight.w800,
                                    fontSize: 13,
                                  ),
                                ),
                                Text(
                                  'Play the audio guide "${nearbyGuide.item.title}"?',
                                  maxLines: 1,
                                  overflow: TextOverflow.ellipsis,
                                  style: const TextStyle(color: Colors.white70, fontSize: 11.5),
                                ),
                              ],
                            ),
                          ),
                          TextButton(
                            onPressed: () {
                              final id = nearbyGuide.item.id;
                              ref.read(guidePromptHistoryProvider.notifier).dismiss(id);
                              context.push('/story/$id');
                            },
                            child: const Text(
                              'Listen',
                              style: TextStyle(color: SpottoColors.sun, fontWeight: FontWeight.w800),
                            ),
                          ),
                          IconButton(
                            tooltip: 'Dismiss',
                            icon: const Icon(Icons.close_rounded, color: Colors.white70, size: 18),
                            onPressed: () {
                              final id = nearbyGuide.item.id;
                              ref.read(guidePromptHistoryProvider.notifier).dismiss(id);
                            },
                          ),
                        ],
                      ),
                    ),
                  ),
                ),
              if (!rail) _guideButton(),
            ],
          );
          final destinations = [
            (Icons.explore_outlined, Icons.explore, l10n.navDiscover),
            (Icons.place_outlined, Icons.place, l10n.navSpots),
            (Icons.route_outlined, Icons.route, l10n.navTrip),
          ];
          if (rail) {
            return Scaffold(
              body: Row(
                children: [
                  ColoredBox(
                    color: Colors.white,
                    child: SafeArea(
                      right: false,
                      child: NavigationRail(
                        selectedIndex: widget.shell.currentIndex,
                        onDestinationSelected: _goBranch,
                        backgroundColor: Colors.white,
                        indicatorColor: SpottoColors.accentTint,
                        labelType: NavigationRailLabelType.all,
                        groupAlignment: 0,
                        // On a tablet the Guide button sits in the rail
                        // rather than floating over the page.
                        leading: Padding(
                          padding: const EdgeInsets.only(top: 8, bottom: 16),
                          child: Tooltip(
                            message: l10n.localGuide,
                            child: _guideCircle(context, key: const Key('guide_fab'), size: 52),
                          ),
                        ),
                        destinations: [
                          for (final (icon, selected, label) in destinations)
                            NavigationRailDestination(
                              icon: Icon(icon),
                              selectedIcon: Icon(selected),
                              label: Text(label),
                            ),
                        ],
                      ),
                    ),
                  ),
                  const VerticalDivider(width: 1, thickness: 1, color: SpottoColors.line),
                  // The rail already keeps clear of a notch on the left.
                  Expanded(
                    child: MediaQuery.removePadding(context: context, removeLeft: true, child: content),
                  ),
                ],
              ),
              bottomNavigationBar: StoryMiniPlayer(location: widget.location),
            );
          }
          return Scaffold(
            body: content,
            bottomNavigationBar: Column(
              mainAxisSize: MainAxisSize.min,
              children: [
                StoryMiniPlayer(location: widget.location),
                NavigationBar(
                  selectedIndex: widget.shell.currentIndex,
                  onDestinationSelected: _goBranch,
                  backgroundColor: Colors.white,
                  indicatorColor: SpottoColors.accentTint,
                  destinations: [
                    for (final (icon, selected, label) in destinations)
                      NavigationDestination(icon: Icon(icon), selectedIcon: Icon(selected), label: label),
                  ],
                ),
              ],
            ),
          );
        },
      ),
    );
  }

  /// The draggable Guide button on phones. Its room is the body minus a
  /// margin and the status bar, so it can't be dragged off screen. It starts
  /// on the right, above Discover's moment card and time-of-day bar.
  Widget _guideButton() {
    return Positioned.fill(
      child: LayoutBuilder(
        builder: (context, box) {
          final pad = MediaQuery.paddingOf(context);
          final minX = 8 + pad.left;
          final maxX = math.max(minX, box.maxWidth - _fabSize - 16 - pad.right);
          final minY = 8 + pad.top;
          final maxY = math.max(minY, box.maxHeight - _fabSize - 24);
          final fab = _fab;
          final left = fab == null ? maxX : minX + fab.dx * (maxX - minX);
          final top = fab == null ? math.max(minY, maxY - _fabStartAboveBottom) : minY + fab.dy * (maxY - minY);
          return Stack(
            children: [
              Positioned(
                left: left,
                top: top,
                child: GestureDetector(
                  onPanUpdate: (details) {
                    setState(() {
                      _fab = Offset(
                        maxX > minX ? ((left + details.delta.dx - minX) / (maxX - minX)).clamp(0.0, 1.0) : 1,
                        maxY > minY ? ((top + details.delta.dy - minY) / (maxY - minY)).clamp(0.0, 1.0) : 1,
                      );
                    });
                  },
                  child: _guideCircle(context, key: const Key('guide_fab')),
                ),
              ),
            ],
          );
        },
      ),
    );
  }

  Widget _guideCircle(BuildContext context, {Key? key, double size = _fabSize}) {
    return Container(
      key: key,
      width: size,
      height: size,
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
        child: Tooltip(
          message: kGuideButtonLabel,
          child: Semantics(
            button: true,
            child: InkWell(
              customBorder: const CircleBorder(),
              onTap: () => context.push('/t/guide'),
              // A chat bubble with a sparkle: the usual sign for an AI helper
              // you can talk to, where the old lightbulb read as "tips".
              child: Icon(Icons.assistant_outlined, color: Colors.white, size: size * 0.45),
            ),
          ),
        ),
      ),
    );
  }
}

/// Shown on long press of the Guide button and read out by screen readers.
const kGuideButtonLabel = 'Ask your Local Guide';
