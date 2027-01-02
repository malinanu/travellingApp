import 'package:flutter/material.dart';

import '../theme/palette.dart';

/// Bottom-sheet body with the prototype's grab handle + rounded top.
/// Use inside showModalBottomSheet.
class SheetScaffold extends StatelessWidget {
  final Widget child;
  final EdgeInsetsGeometry padding;

  const SheetScaffold({super.key, required this.child, this.padding = EdgeInsets.zero});

  @override
  Widget build(BuildContext context) {
    return ClipRRect(
      borderRadius: const BorderRadius.vertical(top: Radius.circular(28)),
      child: Container(
        color: SpottoColors.sand,
        child: Column(
          mainAxisSize: MainAxisSize.min,
          children: [
            const SheetHandle(margin: EdgeInsets.only(top: 10, bottom: 6)),
            Flexible(child: Padding(padding: padding, child: child)),
          ],
        ),
      ),
    );
  }
}

/// The one grab handle every Spotto bottom sheet shows. Sheets that use the
/// built-in `showDragHandle` get the same size and colour from the theme
/// (see [kSheetHandleSize]).
const kSheetHandleSize = Size(44, 5);

class SheetHandle extends StatelessWidget {
  final EdgeInsetsGeometry margin;
  const SheetHandle({super.key, this.margin = EdgeInsets.zero});

  @override
  Widget build(BuildContext context) {
    return Center(
      child: Container(
        margin: margin,
        width: kSheetHandleSize.width,
        height: kSheetHandleSize.height,
        decoration: BoxDecoration(
          color: SpottoColors.line,
          borderRadius: BorderRadius.circular(999),
        ),
      ),
    );
  }
}
