import 'dart:io';

import 'package:flutter/material.dart';

import '../design/design_tokens.dart';

/// Unified Light & Dark theme builder wired to platform-specific IntelDesignTokens:
/// - Windows/Desktop -> WinUI 3 (Fluent 2 Mica + Layering)
/// - Android/Mobile  -> Material 3 Expressive (Tonal Elevation + Large Radius)
class AppTheme {
  static String? get _fontFamily => Platform.isWindows ? 'Noto Sans SC' : null;
  static List<String>? get _fontFallback => Platform.isWindows
      ? const ['Segoe UI Variable', 'Microsoft YaHei UI', 'Segoe UI', 'Segoe UI Emoji']
      : null;

  static const PageTransitionsTheme _pageTransitions = PageTransitionsTheme(
    builders: {
      TargetPlatform.android: PredictiveBackPageTransitionsBuilder(),
      TargetPlatform.windows: FadeUpwardsPageTransitionsBuilder(),
    },
  );

  static TextTheme _buildTextTheme(Color primary, Color secondary) {
    final base = TextStyle(
      fontFamily: _fontFamily,
      fontFamilyFallback: _fontFallback,
      letterSpacing: 0,
      color: primary,
    );
    // On Windows 11, Noto Sans SC Variable Font supports continuous wght axes (440/520/650),
    // eliminating Skia grayscale AA thinness while degrading cleanly to YaHei UI on Win10.
    final winRegularVar = Platform.isWindows ? const [FontVariation.weight(440)] : null;
    final winMediumVar = Platform.isWindows ? const [FontVariation.weight(520)] : null;
    final winSemiBoldVar = Platform.isWindows ? const [FontVariation.weight(650)] : null;
    return TextTheme(
      headlineSmall: base.copyWith(fontSize: 20, fontWeight: FontWeight.w600, fontVariations: winSemiBoldVar, height: 1.38),
      titleLarge: base.copyWith(fontSize: 18, fontWeight: FontWeight.w600, fontVariations: winSemiBoldVar, height: 1.38),
      titleMedium: base.copyWith(fontSize: 15, fontWeight: FontWeight.w600, fontVariations: winSemiBoldVar, height: 1.42),
      titleSmall: base.copyWith(fontSize: 14, fontWeight: FontWeight.w600, fontVariations: winSemiBoldVar, height: 1.42),
      bodyLarge: base.copyWith(fontSize: 14, fontWeight: FontWeight.w400, fontVariations: winRegularVar, height: 1.66),
      bodyMedium: base.copyWith(fontSize: 14, fontWeight: FontWeight.w400, fontVariations: winRegularVar, height: 1.6),
      bodySmall: base.copyWith(fontSize: 12.5, fontWeight: FontWeight.w400, fontVariations: winRegularVar, height: 1.5, color: secondary),
      labelLarge: base.copyWith(fontSize: 13, fontWeight: FontWeight.w500, fontVariations: winMediumVar),
      labelMedium: base.copyWith(fontSize: 12, fontWeight: FontWeight.w500, fontVariations: winMediumVar, color: secondary),
      labelSmall: base.copyWith(fontSize: 11.5, fontWeight: FontWeight.w500, fontVariations: winMediumVar, color: secondary),
    );
  }

  static ThemeData build({required Brightness brightness, bool? desktopOverride}) {
    final isDark = brightness == Brightness.dark;
    final tokens = IntelDesignTokens.forPlatform(isDark: isDark, desktopOverride: desktopOverride);
    final radius = tokens.isDesktopWinUI ? 6.0 : 14.0;

    final colorScheme = isDark
        ? ColorScheme.dark(
            primary: tokens.accent,
            onPrimary: tokens.onAccent,
            primaryContainer: tokens.accentContainer,
            onPrimaryContainer: tokens.onAccentContainer,
            secondary: tokens.green,
            surface: tokens.surfaceCard,
            onSurface: tokens.textPrimary,
            surfaceContainerLowest: tokens.bgCanvas,
            surfaceContainerLow: tokens.surfaceLow,
            surfaceContainer: tokens.surfaceLayer,
            outline: tokens.borderSubtle,
            outlineVariant: tokens.borderStrongBottom,
            error: tokens.danger,
          )
        : ColorScheme.light(
            primary: tokens.accent,
            onPrimary: tokens.onAccent,
            primaryContainer: tokens.accentContainer,
            onPrimaryContainer: tokens.onAccentContainer,
            secondary: tokens.green,
            surface: tokens.surfaceCard,
            onSurface: tokens.textPrimary,
            surfaceContainerLowest: tokens.bgCanvas,
            surfaceContainerLow: tokens.surfaceLow,
            surfaceContainer: tokens.surfaceLayer,
            outline: tokens.borderSubtle,
            outlineVariant: tokens.borderStrongBottom,
            error: tokens.danger,
          );

    return ThemeData(
      useMaterial3: true,
      brightness: brightness,
      fontFamily: _fontFamily,
      fontFamilyFallback: _fontFallback,
      pageTransitionsTheme: _pageTransitions,
      scaffoldBackgroundColor: tokens.bgCanvas,
      colorScheme: colorScheme,
      extensions: <ThemeExtension<dynamic>>[tokens],
      textTheme: _buildTextTheme(tokens.textPrimary, tokens.textSecondary),
      primaryTextTheme: _buildTextTheme(tokens.textPrimary, tokens.textSecondary),
      dividerColor: tokens.borderSubtle,
      tooltipTheme: tokens.isDesktopWinUI
          ? TooltipThemeData(
              decoration: BoxDecoration(
                color: tokens.surfaceCard,
                borderRadius: BorderRadius.circular(5),
                border: Border.all(color: tokens.borderControl),
                boxShadow: [
                  BoxShadow(
                    color: Colors.black.withValues(alpha: isDark ? 0.35 : 0.12),
                    blurRadius: 10,
                    offset: const Offset(0, 4),
                  ),
                ],
              ),
              textStyle: TextStyle(
                fontSize: 12,
                color: tokens.textPrimary,
                fontFamily: _fontFamily,
                fontFamilyFallback: _fontFallback,
              ),
              padding: const EdgeInsets.symmetric(horizontal: 9, vertical: 5),
              waitDuration: const Duration(milliseconds: 550),
            )
          : null,
      appBarTheme: AppBarTheme(
        backgroundColor: tokens.bgCanvas,
        foregroundColor: tokens.textPrimary,
        elevation: 0,
        scrolledUnderElevation: 0,
      ),
      cardTheme: CardThemeData(
        color: tokens.surfaceCard,
        elevation: 0,
        margin: EdgeInsets.zero,
        shape: RoundedRectangleBorder(
          borderRadius: BorderRadius.circular(tokens.cardRadius),
          side: BorderSide(color: tokens.borderSubtle, width: 1),
        ),
      ),
      inputDecorationTheme: InputDecorationTheme(
        filled: true,
        fillColor: tokens.isDesktopWinUI ? tokens.surfaceCard : tokens.surfaceLow,
        contentPadding: const EdgeInsets.symmetric(horizontal: 12, vertical: 10),
        border: OutlineInputBorder(
          borderRadius: BorderRadius.circular(radius),
          borderSide: BorderSide(color: tokens.borderSubtle),
        ),
        enabledBorder: OutlineInputBorder(
          borderRadius: BorderRadius.circular(radius),
          borderSide: BorderSide(color: tokens.borderSubtle),
        ),
        focusedBorder: OutlineInputBorder(
          borderRadius: BorderRadius.circular(radius),
          borderSide: BorderSide(color: tokens.accent, width: 1.5),
        ),
      ),
      filledButtonTheme: FilledButtonThemeData(
        style: FilledButton.styleFrom(
          backgroundColor: tokens.accent,
          foregroundColor: tokens.onAccent,
          shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(radius)),
          padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 10),
        ),
      ),
      outlinedButtonTheme: OutlinedButtonThemeData(
        style: OutlinedButton.styleFrom(
          foregroundColor: tokens.textPrimary,
          side: BorderSide(color: tokens.borderStrongBottom),
          shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(radius)),
          padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 9),
        ),
      ),
    );
  }

  static ThemeData light({bool? desktopOverride}) =>
      build(brightness: Brightness.light, desktopOverride: desktopOverride);

  static ThemeData dark({bool? desktopOverride}) =>
      build(brightness: Brightness.dark, desktopOverride: desktopOverride);
}
