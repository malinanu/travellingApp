// Drag-and-drop for the day itinerary: long-press a stop and drop it on
// another stop to put it there, on "Add a stop" to put it at the end of the
// day, or on the previous/next-day arrows to move it to that day. Holding it
// over an arrow turns the page, so a stop can be carried to any day and
// dropped among that day's stops. Pure Flutter gestures, so it behaves the
// same on Android and iPhone, and it adds no buttons.

import 'dart:async';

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

/// How long a dragged stop has to hover over a day arrow before the day
/// view turns to that day, so the stop can be carried to any day.
const kDayArrowSpringDelay = Duration(milliseconds: 700);

/// Makes [child] (a day arrow) a drop target for a dragged stop; it lights
/// up while a stop hovers over it. Dropping calls [onDrop]. Hovering for
/// [kDayArrowSpringDelay] calls [onSpring] (turn the page), and again after
/// each further delay while the stop stays there.
class StopDayDropTarget extends StatefulWidget {
  final Widget child;
  final bool enabled;
  final ValueChanged<String> onDrop;
  final VoidCallback? onSpring;

  /// Whether dropping the stop with this id here would do anything; null
  /// takes every stop.
  final bool Function(String stopId)? willAccept;

  const StopDayDropTarget({
    super.key,
    required this.child,
    required this.onDrop,
    this.onSpring,
    this.willAccept,
    this.enabled = true,
  });

  @override
  State<StopDayDropTarget> createState() => _StopDayDropTargetState();
}

class _StopDayDropTargetState extends State<StopDayDropTarget> {
  Timer? _spring;

  void _arm() {
    _spring?.cancel();
    if (widget.onSpring == null) return;
    _spring = Timer(kDayArrowSpringDelay, () {
      if (!mounted || !widget.enabled) return;
      widget.onSpring?.call();
      _arm();
    });
  }

  void _disarm() {
    _spring?.cancel();
    _spring = null;
  }

  @override
  void didUpdateWidget(StopDayDropTarget old) {
    super.didUpdateWidget(old);
    if (!widget.enabled) _disarm();
  }

  @override
  void dispose() {
    _disarm();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    if (!widget.enabled) return widget.child;
    return DragTarget<String>(
      onWillAcceptWithDetails: (d) {
        _arm();
        return widget.willAccept?.call(d.data) ?? true;
      },
      onLeave: (_) => _disarm(),
      onAcceptWithDetails: (d) {
        _disarm();
        widget.onDrop(d.data);
      },
      builder: (context, candidates, _) => AnimatedScale(
        duration: const Duration(milliseconds: 120),
        scale: candidates.isNotEmpty ? 1.2 : 1,
        child: widget.child,
      ),
    );
  }
}

/// Makes [child] (the day's "Add a stop" row) take a dragged stop: it goes
/// to the end of the day shown. Outlined while a stop hovers over it.
class StopEndDropZone extends StatelessWidget {
  final Widget child;
  final ValueChanged<String> onDrop;

  const StopEndDropZone({super.key, required this.child, required this.onDrop});

  @override
  Widget build(BuildContext context) => DragTarget<String>(
        onAcceptWithDetails: (d) => onDrop(d.data),
        builder: (context, candidates, _) => Container(
          foregroundDecoration: candidates.isNotEmpty
              ? BoxDecoration(
                  color: SpottoColors.accent.withValues(alpha: 0.08),
                  borderRadius: BorderRadius.circular(24),
                )
              : null,
          child: child,
        ),
      );
}
