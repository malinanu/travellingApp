import 'package:flutter/material.dart';

import '../brand.g.dart';
import '../theme/palette.dart';
import 'pill.dart';

/// Shown when someone taps the "Verified by Spotto" badge.
const kVerifiedBadgeLabel = 'Verified by $kBrandName';
const kVerifiedExplanation = "$kBrandName's team checked this place's details.";
const kVerifiedFactsNote = 'Details with a tick were confirmed by our team.';

/// Explains the badge in a small dialog.
Future<void> showVerifiedExplanation(BuildContext context) {
  return showDialog<void>(
    context: context,
    builder: (ctx) => AlertDialog(
      title: const Row(
        children: [
          Icon(Icons.verified_rounded, color: SpottoColors.accent),
          SizedBox(width: 8),
          Expanded(child: Text(kVerifiedBadgeLabel)),
        ],
      ),
      content: const Column(
        mainAxisSize: MainAxisSize.min,
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(kVerifiedExplanation),
          SizedBox(height: 8),
          Text(kVerifiedFactsNote),
        ],
      ),
      actions: [
        TextButton(onPressed: () => Navigator.of(ctx).pop(), child: const Text('Got it')),
      ],
    ),
  );
}

/// "Verified by Spotto" badge for a place whose details the field team
/// checked (Place.verified). Tapping it explains what that means.
///
/// [compact] shows only the tick icon, for tight spots like place cards.
class VerifiedBadge extends StatelessWidget {
  final bool compact;
  const VerifiedBadge({super.key, this.compact = false});

  @override
  Widget build(BuildContext context) {
    final Widget child = compact
        ? const Padding(
            padding: EdgeInsets.all(2),
            child: Icon(Icons.verified_rounded, size: 15, color: SpottoColors.accent),
          )
        : Container(
            padding: const EdgeInsets.symmetric(horizontal: 9, vertical: 4),
            decoration: BoxDecoration(
              color: Colors.white,
              borderRadius: BorderRadius.circular(999),
            ),
            child: Row(
              mainAxisSize: MainAxisSize.min,
              children: [
                const Icon(Icons.verified_rounded, size: 14, color: SpottoColors.accent),
                const SizedBox(width: 4),
                Text(
                  kVerifiedBadgeLabel,
                  style: Theme.of(context).textTheme.labelSmall?.copyWith(
                        color: SpottoColors.ink,
                        fontWeight: FontWeight.w800,
                      ),
                ),
              ],
            ),
          );
    return Semantics(
      button: true,
      label: kVerifiedBadgeLabel,
      excludeSemantics: true,
      child: Tooltip(
        message: kVerifiedBadgeLabel,
        child: GestureDetector(
          behavior: HitTestBehavior.opaque,
          onTap: () => showVerifiedExplanation(context),
          child: child,
        ),
      ),
    );
  }
}

/// A place's tag pill. Tags the field team verified get a small tick;
/// the rest are shown the same as before, without one.
class FactTagPill extends StatelessWidget {
  final String label;
  final bool verified;
  const FactTagPill({super.key, required this.label, this.verified = false});

  @override
  Widget build(BuildContext context) {
    return Semantics(
      label: verified ? '$label, checked by $kBrandName' : label,
      excludeSemantics: true,
      child: Pill(label: label, icon: verified ? Icons.check_circle_rounded : null),
    );
  }
}
