import 'package:flutter/material.dart';

import 'palette.dart';
import 'typography.dart';

ThemeData spottoTheme() {
  final textTheme = spottoTextTheme();
  return ThemeData(
    useMaterial3: true,
    brightness: Brightness.light,
    scaffoldBackgroundColor: SpottoColors.sand,
    colorScheme: ColorScheme.fromSeed(
      seedColor: SpottoColors.accent,
      brightness: Brightness.light,
      primary: SpottoColors.accent,
      secondary: SpottoColors.accent2,
      surface: Colors.white,
      onSurface: SpottoColors.ink,
      outline: SpottoColors.line,
      error: SpottoColors.coral,
    ),
    textTheme: textTheme,
    // Screen changes: the platform's own feel on iPhone (slide from the right,
    // swipe back works) and a short fade-forward on Android. Both run on the
    // GPU and never hold up a tap; bookings open with the same transition.
    pageTransitionsTheme: const PageTransitionsTheme(
      builders: {
        // iOS is left out on purpose: Flutter then keeps the native
        // Cupertino slide with swipe-back.
        TargetPlatform.android: FadeForwardsPageTransitionsBuilder(),
      },
    ),
    cardTheme: const CardThemeData(
      color: Colors.white,
      elevation: 0,
      shape: RoundedRectangleBorder(borderRadius: BorderRadius.all(Radius.circular(20))),
      margin: EdgeInsets.zero,
    ),
    bottomSheetTheme: const BottomSheetThemeData(
      backgroundColor: SpottoColors.sand,
      shape: RoundedRectangleBorder(
        borderRadius: BorderRadius.vertical(top: Radius.circular(28)),
      ),
      showDragHandle: false,
      // Same grab handle as SheetHandle in core/widgets/sheet_scaffold.dart,
      // for sheets that use `showDragHandle: true`.
      dragHandleColor: SpottoColors.line,
      dragHandleSize: Size(44, 5),
    ),
    filledButtonTheme: FilledButtonThemeData(
      style: FilledButton.styleFrom(
        backgroundColor: SpottoColors.accent,
        foregroundColor: Colors.white,
        shape: const StadiumBorder(),
        padding: const EdgeInsets.symmetric(horizontal: 24, vertical: 14),
        textStyle: textTheme.labelLarge?.copyWith(fontSize: 16),
      ),
    ),
    outlinedButtonTheme: OutlinedButtonThemeData(
      style: OutlinedButton.styleFrom(
        foregroundColor: SpottoColors.accent,
        side: const BorderSide(color: SpottoColors.line, width: 1.5),
        shape: const StadiumBorder(),
        padding: const EdgeInsets.symmetric(horizontal: 24, vertical: 14),
      ),
    ),
    inputDecorationTheme: InputDecorationTheme(
      filled: true,
      fillColor: Colors.white,
      contentPadding: const EdgeInsets.symmetric(horizontal: 18, vertical: 15),
      border: OutlineInputBorder(
        borderRadius: BorderRadius.circular(16),
        borderSide: const BorderSide(color: SpottoColors.line, width: 1.5),
      ),
      enabledBorder: OutlineInputBorder(
        borderRadius: BorderRadius.circular(16),
        borderSide: const BorderSide(color: SpottoColors.line, width: 1.5),
      ),
      focusedBorder: OutlineInputBorder(
        borderRadius: BorderRadius.circular(16),
        borderSide: const BorderSide(color: SpottoColors.accent, width: 2),
      ),
      // Missing/invalid required fields (see core/widgets/field_glow.dart).
      errorBorder: OutlineInputBorder(
        borderRadius: BorderRadius.circular(16),
        borderSide: const BorderSide(color: SpottoColors.coral, width: 2),
      ),
      focusedErrorBorder: OutlineInputBorder(
        borderRadius: BorderRadius.circular(16),
        borderSide: const BorderSide(color: SpottoColors.coral, width: 2),
      ),
      errorStyle: textTheme.bodySmall?.copyWith(
        color: SpottoColors.coral,
        fontSize: 12.5,
        fontWeight: FontWeight.w600,
      ),
      hintStyle: textTheme.bodyMedium?.copyWith(color: SpottoColors.muted),
    ),
    dividerTheme: const DividerThemeData(color: SpottoColors.line, thickness: 1),
    chipTheme: ChipThemeData(
      backgroundColor: SpottoColors.accentTint,
      labelStyle: textTheme.labelMedium?.copyWith(color: SpottoColors.accent),
      shape: const StadiumBorder(),
      side: BorderSide.none,
    ),
  );
}
