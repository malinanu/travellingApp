import 'dart:math' as math;

import 'package:flutter/material.dart';

/// Widest a page of text, forms or a list should get. Wider than this on a
/// tablet, lines get too long to read and fields stretch across the screen.
const double kReadableMaxWidth = 720;

/// For pages with a grid or calendar that still gain from some width.
const double kWideContentMaxWidth = 960;

/// Centres [child] in a column no wider than [maxWidth], filling the sides
/// with the page colour. On a phone (narrower than [maxWidth]) it does
/// nothing. The child sees the column's width in its MediaQuery, so screens
/// that size things from the screen width lay out for the column.
class ReadableWidth extends StatelessWidget {
  final Widget child;
  final double maxWidth;

  const ReadableWidth({super.key, required this.child, this.maxWidth = kReadableMaxWidth});

  @override
  Widget build(BuildContext context) {
    return LayoutBuilder(
      builder: (context, box) {
        if (!box.hasBoundedWidth || box.maxWidth <= maxWidth) return child;
        final media = MediaQuery.of(context);
        final side = (box.maxWidth - maxWidth) / 2;
        EdgeInsets inset(EdgeInsets e) =>
            e.copyWith(left: math.max(0, e.left - side), right: math.max(0, e.right - side));
        return ColoredBox(
          color: Theme.of(context).scaffoldBackgroundColor,
          child: Center(
            child: SizedBox(
              width: maxWidth,
              child: MediaQuery(
                data: media.copyWith(
                  size: Size(maxWidth, media.size.height),
                  padding: inset(media.padding),
                  viewPadding: inset(media.viewPadding),
                  viewInsets: inset(media.viewInsets),
                ),
                child: child,
              ),
            ),
          ),
        );
      },
    );
  }
}
