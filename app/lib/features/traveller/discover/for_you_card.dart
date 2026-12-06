// "For you now": the one card at the bottom of Discover. Swipe between the
// moment suggestion, a sponsored pick, events, the daily quest and
// experiences instead of stacking them over the map.

import 'package:flutter/material.dart';

import '../../../core/theme/palette.dart';
import '../../../core/widgets/press_scale.dart';

const kForYouCardHeight = 92.0;

class ForYouCard extends StatefulWidget {
  const ForYouCard({super.key, required this.slides});
  final List<Widget> slides;

  @override
  State<ForYouCard> createState() => _ForYouCardState();
}

class _ForYouCardState extends State<ForYouCard> {
  final _pages = PageController();
  int _page = 0;

  @override
  void dispose() {
    _pages.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final slides = widget.slides;
    final page = _page.clamp(0, slides.length - 1);
    return Column(
      key: const Key('discover_for_you'),
      mainAxisSize: MainAxisSize.min,
      children: [
        SizedBox(
          height: kForYouCardHeight,
          child: PageView(
            controller: _pages,
            onPageChanged: (i) => setState(() => _page = i),
            children: [
              for (final s in slides)
                Padding(
                  padding: const EdgeInsets.symmetric(horizontal: 2),
                  child: Align(alignment: Alignment.bottomCenter, child: _Surface(child: s)),
                ),
            ],
          ),
        ),
        if (slides.length > 1) ...[
          const SizedBox(height: 6),
          Row(
            mainAxisAlignment: MainAxisAlignment.center,
            children: [
              for (var i = 0; i < slides.length; i++)
                AnimatedContainer(
                  duration: const Duration(milliseconds: 200),
                  margin: const EdgeInsets.symmetric(horizontal: 2.5),
                  width: i == page ? 16 : 6,
                  height: 6,
                  decoration: BoxDecoration(
                    color: i == page ? SpottoColors.accent : Colors.white,
                    borderRadius: BorderRadius.circular(999),
                    boxShadow: const [BoxShadow(color: SpottoColors.inkShadow, blurRadius: 4)],
                  ),
                ),
            ],
          ),
        ],
      ],
    );
  }
}

/// Gives slides without their own card (an ad tile) the card look.
class _Surface extends StatelessWidget {
  const _Surface({required this.child});
  final Widget child;

  @override
  Widget build(BuildContext context) => ConstrainedBox(
        constraints: const BoxConstraints(maxHeight: kForYouCardHeight),
        child: child,
      );
}

/// A plain slide: icon, title, one line, chevron.
class ForYouSlide extends StatelessWidget {
  const ForYouSlide({
    super.key,
    required this.icon,
    required this.title,
    required this.subtitle,
    required this.onTap,
  });
  final IconData icon;
  final String title;
  final String subtitle;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final text = Theme.of(context).textTheme;
    return PressScale(
      scale: 0.98,
      onTap: onTap,
      child: Container(
        padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 14),
        decoration: BoxDecoration(
          color: Colors.white,
          borderRadius: BorderRadius.circular(18),
          boxShadow: const [BoxShadow(color: SpottoColors.inkShadow, blurRadius: 12, offset: Offset(0, 4))],
        ),
        child: Row(
          children: [
            Container(
              width: 34,
              height: 34,
              decoration: BoxDecoration(color: SpottoColors.accentTint, borderRadius: BorderRadius.circular(10)),
              child: Icon(icon, size: 18, color: SpottoColors.accent),
            ),
            const SizedBox(width: 10),
            Expanded(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                mainAxisSize: MainAxisSize.min,
                children: [
                  Text(title, style: text.labelLarge, maxLines: 1, overflow: TextOverflow.ellipsis),
                  Text(subtitle, style: text.bodySmall, maxLines: 1, overflow: TextOverflow.ellipsis),
                ],
              ),
            ),
            const Icon(Icons.chevron_right, size: 18, color: SpottoColors.muted),
          ],
        ),
      ),
    );
  }
}
