// Drag-and-drop for the day itinerary: long-press a stop and drop it on
// another stop to reorder the day, or on the previous/next-day arrows to move
// it to that day. Pure Flutter gestures, so it behaves the same on Android
// and iPhone, and it adds no buttons.

import 'package:flutter/material.dart';

import '../../../../core/theme/palette.dart';

/// Wraps one stop so it can be long-press dragged, and can take another
/// stop dropped on it. The data carried is the stop's id.
class DraggableStop extends StatelessWidget {
  final String stopId;
  final Widget child;

  /// Called with the dragged stop's id when one is dropped on this stop.
  final ValueChanged<String> onDropHere;

  const DraggableStop({
    super.key,
    required this.stopId,
    required this.child,
    required this.onDropHere,
  });

  @override
  Widget build(BuildContext context) {
    return LayoutBuilder(
      builder: (context, c) => DragTarget<String>(
        onWillAcceptWithDetails: (d) => d.data != stopId,
        onAcceptWithDetails: (d) => onDropHere(d.data),
        builder: (context, candidates, _) {
          final hovering = candidates.isNotEmpty;
          return LongPressDraggable<String>(
            data: stopId,
            hapticFeedbackOnStart: true,
            feedback: Material(
              color: Colors.transparent,
              child: SizedBox(
                width: c.maxWidth.isFinite ? c.maxWidth : 320,
                child: Opacity(opacity: 0.92, child: child),
              ),
            ),
            childWhenDragging: Opacity(opacity: 0.3, child: child),
            // Drawn over the card, so the layout doesn't shift on hover.
            child: Container(
              foregroundDecoration: hovering
                  ? BoxDecoration(
                      borderRadius: BorderRadius.circular(24),
                      border: Border.all(color: SpottoColors.accent, width: 2),
                    )
                  : null,
              child: child,
            ),
          );
        },
      ),
    );
  }
}

/// Makes [child] (a day arrow) a drop target for a dragged stop; it lights
/// up while a stop hovers over it.
class StopDayDropTarget extends StatelessWidget {
  final Widget child;
  final bool enabled;
  final ValueChanged<String> onDrop;

  const StopDayDropTarget({
    super.key,
    required this.child,
    required this.onDrop,
    this.enabled = true,
  });

  @override
  Widget build(BuildContext context) {
    if (!enabled) return child;
    return DragTarget<String>(
      onAcceptWithDetails: (d) => onDrop(d.data),
      builder: (context, candidates, _) => AnimatedScale(
        duration: const Duration(milliseconds: 120),
        scale: candidates.isNotEmpty ? 1.2 : 1,
        child: child,
      ),
    );
  }
}
