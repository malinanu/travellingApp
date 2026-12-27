// "For you now": the one card at the bottom of Discover. Swipe between the
// moment suggestion, a sponsored pick, events, the daily quest and
// experiences instead of stacking them over the map.

import 'package:flutter/material.dart';
import 'package:flutter/rendering.dart';

import '../../../core/theme/palette.dart';
import '../../../core/widgets/press_scale.dart';

/// The card's height before a slide has been measured. The card then takes
/// the height of the slide it shows, so a larger text size, a Just-now chip
/// or a banner under the moment never spills out of a fixed box.
const kForYouCardHeight = 92.0;

/// The tallest the card may grow, as a share of the screen height. A slide
/// taller than that scrolls inside the card.
const kForYouCardMaxScreenShare = 0.4;

class ForYouCard extends StatefulWidget {
  const ForYouCard({super.key, required this.slides});
  final List<Widget> slides;

  @override
  State<ForYouCard> createState() => _ForYouCardState();
}

class _ForYouCardState extends State<ForYouCard> {
  final _pages = PageController();
  int _page = 0;

  /// Measured height of each slide, by index.
  final _heights = <int, double>{};

  @override
  void initState() {
    super.initState();
    // Blend between neighbouring slides' heights while swiping.
    _pages.addListener(_onScroll);
  }

  void _onScroll() => setState(() {});

  @override
  void didUpdateWidget(ForYouCard old) {
    super.didUpdateWidget(old);
    if (old.slides.length != widget.slides.length) _heights.clear();
  }

  @override
  void dispose() {
    _pages.removeListener(_onScroll);
    _pages.dispose();
    super.dispose();
  }

  void _measured(int index, double height) {
    if (!mounted || _heights[index] == height) return;
    setState(() => _heights[index] = height);
  }

  double _heightAt(int i) => _heights[i] ?? _heights[_page] ?? kForYouCardHeight;

  double _currentHeight(int count) {
    if (count == 0) return 0;
    final p = _pages.hasClients && _pages.position.hasContentDimensions
        ? (_pages.page ?? _page.toDouble())
        : _page.toDouble();
    final clamped = p.clamp(0.0, (count - 1).toDouble());
    final lo = clamped.floor(), hi = clamped.ceil();
    final t = clamped - lo;
    return _heightAt(lo) + (_heightAt(hi) - _heightAt(lo)) * t;
  }

  @override
  Widget build(BuildContext context) {
    final slides = widget.slides;
    if (slides.isEmpty) return const SizedBox.shrink();
    final page = _page.clamp(0, slides.length - 1);
    final maxHeight = MediaQuery.sizeOf(context).height * kForYouCardMaxScreenShare;
    final height = _currentHeight(slides.length).clamp(0.0, maxHeight);
    return Column(
      key: const Key('discover_for_you'),
      mainAxisSize: MainAxisSize.min,
      children: [
        SizedBox(
          height: height,
          child: PageView(
            controller: _pages,
            onPageChanged: (i) => setState(() => _page = i),
            children: [
              for (var i = 0; i < slides.length; i++)
                Padding(
                  padding: const EdgeInsets.symmetric(horizontal: 2),
                  child: LayoutBuilder(
                    builder: (context, box) => SingleChildScrollView(
                      // Several pages each own a vertical scroll view; none
                      // may take the PrimaryScrollController (iOS).
                      primary: false,
                      physics: const ClampingScrollPhysics(),
                      child: ConstrainedBox(
                        constraints: BoxConstraints(minHeight: box.maxHeight),
                        child: Align(
                          alignment: Alignment.bottomCenter,
                          child: _MeasureHeight(onHeight: (h) => _measured(i, h), child: slides[i]),
                        ),
                      ),
                    ),
                  ),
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

/// Reports its child's laid-out height after each layout that changes it.
class _MeasureHeight extends SingleChildRenderObjectWidget {
  const _MeasureHeight({required this.onHeight, required Widget super.child});
  final ValueChanged<double> onHeight;

  @override
  RenderObject createRenderObject(BuildContext context) => _RenderMeasureHeight(onHeight);

  @override
  void updateRenderObject(BuildContext context, _RenderMeasureHeight renderObject) => renderObject.onHeight = onHeight;
}

class _RenderMeasureHeight extends RenderProxyBox {
  _RenderMeasureHeight(this.onHeight);
  ValueChanged<double> onHeight;
  double? _last;

  @override
  void performLayout() {
    super.performLayout();
    final h = size.height;
    if (h == _last) return;
    _last = h;
    // Not during layout: the card rebuilds with the new height next frame.
    WidgetsBinding.instance.addPostFrameCallback((_) => onHeight(h));
  }
}

/// A plain slide: icon, title, one line, chevron.
class ForYouSlide extends StatelessWidget {
  const ForYouSlide({super.key, required this.icon, required this.title, required this.subtitle, required this.onTap});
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
