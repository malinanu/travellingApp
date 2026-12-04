// Core Engine 5/9: Home / Discover MomentBar widget.
//
// Displays the currently predicted (or user-overridden) Moment in a compact
// Sunny Postcard card with quick-switch chips and a "Something else" trigger.

import 'package:flutter/material.dart';

import '../core/theme/palette.dart';
import '../core/widgets/press_scale.dart';
import '../data/models/core_engine_models.dart';
import 'moment_predictor.dart';

/// Compact home/discover bar presenting the traveller's active [Moment]
/// along with secondary suggestions and a "Something else" override trigger.
class MomentBar extends StatelessWidget {
  final Moment activeMoment;
  final List<Moment> alternatives;
  final bool isOverridden;
  final ValueChanged<Moment>? onSelectMoment;
  final VoidCallback? onSomethingElse;
  final VoidCallback? onClearOverride;

  const MomentBar({
    super.key,
    required this.activeMoment,
    this.alternatives = const [],
    this.isOverridden = false,
    this.onSelectMoment,
    this.onSomethingElse,
    this.onClearOverride,
  });

  @override
  Widget build(BuildContext context) {
    final text = Theme.of(context).textTheme;
    final timeSlot = activeMoment.metadata['timeSlot'] as String? ??
        (activeMoment.bestTimeSlots.isNotEmpty ? activeMoment.bestTimeSlots.first : null);
    final badgeText = isOverridden
        ? 'Your vibe'
        : timeSlot != null
            ? '${MomentTimeSlots.label(timeSlot)} moment'
            : 'Right now';

    final visibleAlternatives = alternatives
        .where((m) => m.id != activeMoment.id)
        .take(3)
        .toList(growable: false);

    return Container(
      key: const Key('core_engine_moment_bar'),
      padding: const EdgeInsets.fromLTRB(14, 10, 12, 10),
      decoration: BoxDecoration(
        color: Colors.white,
        borderRadius: BorderRadius.circular(18),
        border: Border.all(
          color: isOverridden ? SpottoColors.accent.withValues(alpha: 0.45) : SpottoColors.line,
          width: isOverridden ? 1.4 : 1.0,
        ),
        boxShadow: const [
          BoxShadow(color: SpottoColors.inkShadow, blurRadius: 12, offset: Offset(0, 4)),
        ],
      ),
      child: Column(
        mainAxisSize: MainAxisSize.min,
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Container(
                width: 34,
                height: 34,
                decoration: BoxDecoration(
                  color: isOverridden ? SpottoColors.accent : SpottoColors.accentTint,
                  borderRadius: BorderRadius.circular(10),
                ),
                child: Icon(
                  isOverridden ? Icons.tune_rounded : Icons.auto_awesome_rounded,
                  size: 18,
                  color: isOverridden ? Colors.white : SpottoColors.accent,
                ),
              ),
              const SizedBox(width: 10),
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Row(
                      children: [
                        Container(
                          padding: const EdgeInsets.symmetric(horizontal: 7, vertical: 2),
                          decoration: BoxDecoration(
                            color: isOverridden ? SpottoColors.accentTint : SpottoColors.sand,
                            borderRadius: BorderRadius.circular(999),
                          ),
                          child: Text(
                            badgeText,
                            style: text.labelSmall?.copyWith(
                              color: isOverridden ? SpottoColors.accent : SpottoColors.muted,
                              fontWeight: FontWeight.w700,
                              fontSize: 10,
                            ),
                          ),
                        ),
                        if (isOverridden && onClearOverride != null) ...[
                          const SizedBox(width: 6),
                          GestureDetector(
                            key: const Key('moment_bar_reset_override'),
                            onTap: onClearOverride,
                            child: Text(
                              'Reset',
                              style: text.labelSmall?.copyWith(
                                color: SpottoColors.coral,
                                fontWeight: FontWeight.w700,
                                fontSize: 11,
                              ),
                            ),
                          ),
                        ],
                      ],
                    ),
                    const SizedBox(height: 2),
                    Text(
                      activeMoment.title,
                      style: text.labelLarge?.copyWith(
                        color: SpottoColors.ink,
                        fontWeight: FontWeight.w700,
                      ),
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                    ),
                    if (activeMoment.subtitle != null && activeMoment.subtitle!.isNotEmpty)
                      Text(
                        activeMoment.subtitle!,
                        style: text.bodySmall?.copyWith(color: SpottoColors.muted),
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                      ),
                  ],
                ),
              ),
              const SizedBox(width: 8),
              if (onSomethingElse != null)
                PressScale(
                  key: const Key('moment_bar_something_else'),
                  scale: 0.96,
                  onTap: onSomethingElse,
                  child: Container(
                    padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 7),
                    decoration: BoxDecoration(
                      color: SpottoColors.sand,
                      borderRadius: BorderRadius.circular(999),
                      border: Border.all(color: SpottoColors.line),
                    ),
                    child: Row(
                      mainAxisSize: MainAxisSize.min,
                      children: [
                        const Icon(Icons.mic_none_rounded, size: 14, color: SpottoColors.accent),
                        const SizedBox(width: 4),
                        Text(
                          'Something else',
                          style: text.labelSmall?.copyWith(
                            color: SpottoColors.ink,
                            fontWeight: FontWeight.w700,
                          ),
                        ),
                      ],
                    ),
                  ),
                ),
            ],
          ),
          if (visibleAlternatives.isNotEmpty) ...[
            const SizedBox(height: 8),
            SingleChildScrollView(
              scrollDirection: Axis.horizontal,
              child: Row(
                children: [
                  for (final alt in visibleAlternatives)
                    Padding(
                      padding: const EdgeInsets.only(right: 6),
                      child: PressScale(
                        scale: 0.96,
                        onTap: onSelectMoment != null ? () => onSelectMoment!(alt) : null,
                        child: Container(
                          padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 5),
                          decoration: BoxDecoration(
                            color: SpottoColors.sand,
                            borderRadius: BorderRadius.circular(999),
                            border: Border.all(color: SpottoColors.line),
                          ),
                          child: Text(
                            alt.title,
                            style: text.labelSmall?.copyWith(
                              color: SpottoColors.inkSoft,
                              fontWeight: FontWeight.w600,
                            ),
                          ),
                        ),
                      ),
                    ),
                ],
              ),
            ),
          ],
        ],
      ),
    );
  }
}
