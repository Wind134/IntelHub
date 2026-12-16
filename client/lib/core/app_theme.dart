import 'package:flutter/material.dart';

import '../design/design_tokens.dart';
import '../platform/font_service.dart';

/// Unified Light & Dark theme builder wired to platform-specific IntelDesignTokens:
/// - Windows/Desktop -> WinUI 3 (Fluent 2 Mica + Layering)
/// - Android/Mobile  -> Material 3 Expressive (Tonal Elevation + Large Radius)
class AppTheme {
  static const PageTransitionsTheme _pageTransitions = PageTransitionsTheme(
    builders: {
      TargetPlatform.android: PredictiveBackPageTransitionsBuilder(),
      TargetPlatform.windows: FadeUpwardsPageTransitionsBuilder(),
    },
  );

  static TextTheme _buildTextTheme(
    IntelDesignTokens t,
    String? fontFamily,
    List<String>? fontFallback,
  ) {
    final base = TextStyle(
      fontFamily: fontFamily,
      fontFamilyFallback: fontFallback,
      letterSpacing: 0,
      color: t.textPrimary,
    );
    return TextTheme(
      headlineSmall: base.copyWith(fontSize: 20, fontWeight: t.wSemiBold, fontVariations: t.varSemiBold, height: 1.38),
      titleLarge: base.copyWith(fontSize: 18, fontWeight: t.wSemiBold, fontVariations: t.varSemiBold, height: 1.38),
      titleMedium: base.copyWith(fontSize: 15, fontWeight: t.wSemiBold, fontVariations: t.varSemiBold, height: 1.42),
      titleSmall: base.copyWith(fontSize: 14, fontWeight: t.wSemiBold, fontVariations: t.varSemiBold, height: 1.42),
      bodyLarge: base.copyWith(fontSize: 14, fontWeight: t.wRegular, fontVariations: t.varRegular, height: 1.66),
      bodyMedium: base.copyWith(fontSize: 14, fontWeight: t.wRegular, fontVariations: t.varRegular, height: 1.6),
      bodySmall: base.copyWith(
        fontSize: 12.5,
        fontWeight: t.wRegular,
        fontVariations: t.varRegular,
        height: 1.5,
        color: t.textSecondary,
      ),
      labelLarge: base.copyWith(fontSize: 13, fontWeight: t.wMedium, fontVariations: t.varMedium),
      labelMedium: base.copyWith(fontSize: 12, fontWeight: t.wMedium, fontVariations: t.varMedium, color: t.textSecondary),
      labelSmall: base.copyWith(fontSize: 11.5, fontWeight: t.wMedium, fontVariations: t.varMedium, color: t.textSecondary),
    );
  }

  static ThemeData build({
    required Brightness brightness,
    bool? desktopOverride,
    String customFontFamily = '',
    int fontWeightBoost = 0,
  }) {
    final isDark = brightness == Brightness.dark;
    final isDesktop = desktopOverride ?? IntelDesignTokens.useWinUIPlatform;
    final primaryFont = FontService.resolvePrimaryFamily(customFontFamily, isWindowsOverride: isDesktop);
    final fallbackFonts = FontService.resolveFallbackChain(customFontFamily, isWindowsOverride: isDesktop);
    final useVarAxis = isDesktop && FontService.isVariableFont(customFontFamily, isWindowsOverride: isDesktop);
    final tokens = IntelDesignTokens.forPlatform(
      isDark: isDark,
      desktopOverride: desktopOverride,
      useVariableFontAxis: useVarAxis,
      fontWeightBoost: fontWeightBoost,
    );
    final radius = tokens.isDesktopWinUI ? 6.0 : 14.0;
    final textTheme = _buildTextTheme(tokens, primaryFont, fallbackFonts);

    final colorScheme = isDark
        ? ColorScheme.dark(
            primary: tokens.accent,
            onPrimary: tokens.onAccent,
            primaryContainer: tokens.accentContainer,
            onPrimaryContainer: tokens.onAccentContainer,
            secondary: tokens.green,
            secondaryContainer: tokens.accentContainer,
            onSecondaryContainer: tokens.onAccentContainer,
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
            secondaryContainer: tokens.accentContainer,
            onSecondaryContainer: tokens.onAccentContainer,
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
      platform: tokens.isDesktopWinUI ? null : TargetPlatform.android,
      brightness: brightness,
      fontFamily: primaryFont,
      fontFamilyFallback: fallbackFonts,
      pageTransitionsTheme: _pageTransitions,
      scaffoldBackgroundColor: tokens.bgCanvas,
      colorScheme: colorScheme,
      extensions: <ThemeExtension<dynamic>>[tokens],
      textTheme: textTheme,
      primaryTextTheme: textTheme,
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
                fontFamily: primaryFont,
                fontFamilyFallback: fallbackFonts,
                fontWeight: tokens.wRegular,
                fontVariations: tokens.varRegular,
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
      chipTheme: tokens.isDesktopWinUI
          ? null
          : ChipThemeData(
              backgroundColor: tokens.surfaceCard,
              selectedColor: tokens.accentContainer,
              disabledColor: tokens.surfaceLow,
              side: BorderSide(color: tokens.borderSubtle, width: 1),
              shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(999)),
              labelStyle: TextStyle(fontSize: 12.5, fontWeight: FontWeight.w500, color: tokens.textPrimary),
              secondaryLabelStyle: TextStyle(fontSize: 12.5, fontWeight: FontWeight.w600, color: tokens.accentOnContainer),
              checkmarkColor: tokens.accentOnContainer,
              padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 6),
              showCheckmark: false,
            ),
      inputDecorationTheme: InputDecorationTheme(
        filled: true,
        fillColor: tokens.isDesktopWinUI ? tokens.surfaceCard : tokens.surfaceLow,
        contentPadding: EdgeInsets.symmetric(
          horizontal: tokens.isDesktopWinUI ? 12 : 14,
          vertical: tokens.isDesktopWinUI ? 10 : 13,
        ),
        floatingLabelStyle: TextStyle(fontSize: 12.5, fontWeight: FontWeight.w600, color: tokens.accent),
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
      popupMenuTheme: PopupMenuThemeData(
        color: tokens.surfaceCard,
        surfaceTintColor: Colors.transparent,
        elevation: tokens.isDesktopWinUI ? 8 : 4,
        menuPadding: const EdgeInsets.symmetric(vertical: 4),
        shape: RoundedRectangleBorder(
          borderRadius: BorderRadius.circular(tokens.isDesktopWinUI ? 8 : 16),
          side: BorderSide(color: tokens.borderControl),
        ),
        textStyle: textTheme.bodyMedium?.copyWith(fontSize: 13),
        labelTextStyle: WidgetStatePropertyAll(
          textTheme.bodyMedium?.copyWith(fontSize: 13),
        ),
      ),
      dialogTheme: DialogThemeData(
        backgroundColor: tokens.surfaceLayer,
        surfaceTintColor: Colors.transparent,
        shape: RoundedRectangleBorder(
          borderRadius: BorderRadius.circular(tokens.isDesktopWinUI ? 8 : tokens.sheetRadius),
          side: BorderSide(color: tokens.borderControl),
        ),
        titleTextStyle: textTheme.titleMedium?.copyWith(fontSize: 16.5),
        contentTextStyle: textTheme.bodyMedium?.copyWith(color: tokens.textSecondary),
      ),
    );
  }

  static ThemeData light({
    bool? desktopOverride,
    String customFontFamily = '',
    int fontWeightBoost = 0,
  }) =>
      build(
        brightness: Brightness.light,
        desktopOverride: desktopOverride,
        customFontFamily: customFontFamily,
        fontWeightBoost: fontWeightBoost,
      );

  static ThemeData dark({
    bool? desktopOverride,
    String customFontFamily = '',
    int fontWeightBoost = 0,
  }) =>
      build(
        brightness: Brightness.dark,
        desktopOverride: desktopOverride,
        customFontFamily: customFontFamily,
        fontWeightBoost: fontWeightBoost,
      );
}
