// Red glow + one-line message around a required field the user left empty
// (or filled in wrongly) when they tried to submit. Pair it with the
// RequiredFields mixin (core/utils/required_fields.dart), which decides
// which fields are in error and clears each one as soon as it's fixed.
//
// Works for any control: text fields (pass `inputError(...)` as the
// field's `InputDecoration.error` so its border turns coral too), star
// rows, chip groups, date/slot pickers, checkbox rows. Set `outline` for
// controls that have no border of their own.

import 'package:flutter/material.dart';

import '../theme/palette.dart';

class FieldGlow extends StatelessWidget {
  final bool error;
  final String? message;
  final double radius;
  final bool outline;
  final Widget child;

  const FieldGlow({
    super.key,
    required this.error,
    required this.child,
    this.message,
    this.radius = 16,
    this.outline = false,
  });

  @override
  Widget build(BuildContext context) {
    final instant = MediaQuery.maybeDisableAnimationsOf(context) ?? false;
    final duration = instant ? Duration.zero : const Duration(milliseconds: 160);
    final msg = message;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      mainAxisSize: MainAxisSize.min,
      children: [
        AnimatedContainer(
          duration: duration,
          curve: Curves.easeOut,
          decoration: BoxDecoration(
            borderRadius: BorderRadius.circular(radius),
            border: outline
                ? Border.all(color: error ? SpottoColors.coral : Colors.transparent, width: 1.5)
                : null,
            boxShadow: [
              BoxShadow(
                color: SpottoColors.coral.withValues(alpha: error ? 0.35 : 0),
                blurRadius: 14,
                spreadRadius: 1,
              ),
            ],
          ),
          child: child,
        ),
        if (error && msg != null && msg.isNotEmpty)
          Padding(
            padding: const EdgeInsets.only(top: 6, left: 4),
            child: Text(
              msg,
              style: Theme.of(context).textTheme.bodySmall?.copyWith(
                color: SpottoColors.coral,
                fontSize: 12.5,
                fontWeight: FontWeight.w600,
              ),
            ),
          ),
      ],
    );
  }
}

/// For `InputDecoration.error`: turns a text field's border coral without
/// printing the message twice (FieldGlow shows it underneath).
Widget? inputError(bool error) => error ? const SizedBox.shrink() : null;
