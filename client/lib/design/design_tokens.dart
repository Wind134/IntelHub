import 'dart:io';

import 'package:flutter/material.dart';

/// Semantic design tokens shared across Windows (WinUI 3 / Fluent 2) and Android (Material 3 Expressive).
/// Components consume only semantic tokens here so desktop and mobile stay visually native without duplicating logic.
@immutable
class IntelDesignTokens extends ThemeExtension<IntelDesignTokens> {
  final bool isDesktopWinUI;
  final Color bgCanvas;
  final Color surfaceLayer;
  final Color surfaceCard;
  final Color surfaceCardHover;
  final Color surfaceCardSelected;
  final Color surfaceLow;
  final Color surfaceInfoBar;
  final Color accent;
  final Color onAccent;
  final Color accentContainer;
  final Color onAccentContainer;
  final Color amber;
  final Color onAmber;
  final Color amberSoft;
  final Color neutralBadgeBg;
  final Color neutralBadgeFg;
  final Color green;
  final Color greenSoft;
  final Color danger;
  final Color textPrimary;
  final Color textSecondary;
  final Color textFaint;
  final Color textReadTitle;
  final Color borderSubtle;
  final Color borderStrongBottom;
  final double panelRadius;
  final double cardRadius;
  final double sheetRadius;
  final bool useVariableFontAxis;
  final int fontWeightBoost;

  const IntelDesignTokens({
    required this.isDesktopWinUI,
    required this.bgCanvas,
    required this.surfaceLayer,
    required this.surfaceCard,
    required this.surfaceCardHover,
    required this.surfaceCardSelected,
    required this.surfaceLow,
    required this.surfaceInfoBar,
    required this.accent,
    required this.onAccent,
    required this.accentContainer,
    required this.onAccentContainer,
    required this.amber,
    required this.onAmber,
    required this.amberSoft,
    required this.neutralBadgeBg,
    required this.neutralBadgeFg,
    required this.green,
    required this.greenSoft,
    required this.danger,
    required this.textPrimary,
    required this.textSecondary,
    required this.textFaint,
    required this.textReadTitle,
    required this.borderSubtle,
    required this.borderStrongBottom,
    required this.panelRadius,
    required this.cardRadius,
    required this.sheetRadius,
    this.useVariableFontAxis = false,
    this.fontWeightBoost = 0,
  });

  static bool get useWinUIPlatform => Platform.isWindows || Platform.isMacOS || Platform.isLinux;

  static IntelDesignTokens of(BuildContext context) {
    final ext = Theme.of(context).extension<IntelDesignTokens>();
    if (ext != null) return ext;
    final dark = Theme.of(context).brightness == Brightness.dark;
    return forPlatform(isDark: dark);
  }

  static IntelDesignTokens forPlatform({
    required bool isDark,
    bool? desktopOverride,
    bool? useVariableFontAxis,
    int fontWeightBoost = 0,
  }) {
    final desktop = desktopOverride ?? useWinUIPlatform;
    final base = desktop ? (isDark ? winuiDark : winuiLight) : (isDark ? m3Dark : m3Light);
    final varAxis = useVariableFontAxis ?? desktop;
    final boost = fontWeightBoost.clamp(0, 1);
    if (base.useVariableFontAxis == varAxis && base.fontWeightBoost == boost) {
      return base;
    }
    return base.copyWith(useVariableFontAxis: varAxis, fontWeightBoost: boost);
  }

  // ==================== WinUI 3 / Fluent 2 Tokens ====================
  static const IntelDesignTokens winuiLight = IntelDesignTokens(
    isDesktopWinUI: true,
    bgCanvas: Color(0xFFF3F3F3),
    surfaceLayer: Color(0xFFFFFFFF),
    surfaceCard: Color(0xFFFFFFFF),
    surfaceCardHover: Color(0xFFF9F9F9),
    surfaceCardSelected: Color(0x110067C0),
    surfaceLow: Color(0xFFF6F6F6),
    surfaceInfoBar: Color(0xFFF0F6FC),
    accent: Color(0xFF0067C0),
    onAccent: Color(0xFFFFFFFF),
    accentContainer: Color(0xFFE5F1FB),
    onAccentContainer: Color(0xFF004E96),
    amber: Color(0xFF9D5D00),
    onAmber: Color(0xFFFFFFFF),
    amberSoft: Color(0xFFFFF4CE),
    neutralBadgeBg: Color(0xFFEDEDED),
    neutralBadgeFg: Color(0xFF5C5C5C),
    green: Color(0xFF0F7B0F),
    greenSoft: Color(0xFFDFF6DD),
    danger: Color(0xFFC42B1C),
    textPrimary: Color(0xFF161616),
    textSecondary: Color(0xFF4F5560),
    textFaint: Color(0xFF767D8A),
    textReadTitle: Color(0xFF3A3F47),
    borderSubtle: Color(0x14000000),
    borderStrongBottom: Color(0x29000000),
    panelRadius: 8,
    cardRadius: 8,
    sheetRadius: 12,
    useVariableFontAxis: true,
  );

  static const IntelDesignTokens winuiDark = IntelDesignTokens(
    isDesktopWinUI: true,
    bgCanvas: Color(0xFF202020),
    surfaceLayer: Color(0xFF2B2B2B),
    surfaceCard: Color(0xFF323232),
    surfaceCardHover: Color(0xFF383838),
    surfaceCardSelected: Color(0x1C4CC2FF),
    surfaceLow: Color(0xFF262626),
    surfaceInfoBar: Color(0x144CC2FF),
    accent: Color(0xFF4CC2FF),
    onAccent: Color(0xFF001C30),
    accentContainer: Color(0x264CC2FF),
    onAccentContainer: Color(0xFF8CD7FF),
    amber: Color(0xFFFCE100),
    onAmber: Color(0xFF1F1900),
    amberSoft: Color(0x21FCE100),
    neutralBadgeBg: Color(0xFF3A3A3A),
    neutralBadgeFg: Color(0xFFAAB2BF),
    green: Color(0xFF6CCB5F),
    greenSoft: Color(0x266CCB5F),
    danger: Color(0xFFFF6B6B),
    textPrimary: Color(0xF2FFFFFF),
    textSecondary: Color(0xB8FFFFFF),
    textFaint: Color(0x80FFFFFF),
    textReadTitle: Color(0xA3FFFFFF),
    borderSubtle: Color(0x17FFFFFF),
    borderStrongBottom: Color(0x2EFFFFFF),
    panelRadius: 8,
    cardRadius: 8,
    sheetRadius: 12,
    useVariableFontAxis: true,
  );

  // ==================== Android Material 3 Expressive Tokens ====================
  static const IntelDesignTokens m3Light = IntelDesignTokens(
    isDesktopWinUI: false,
    bgCanvas: Color(0xFFF5F7FA),
    surfaceLayer: Color(0xFFFFFFFF),
    surfaceCard: Color(0xFFFFFFFF),
    surfaceCardHover: Color(0xFFF2F5FA),
    surfaceCardSelected: Color(0x141A65D6),
    surfaceLow: Color(0xFFF0F3F8),
    surfaceInfoBar: Color(0xFFDBE8FF),
    accent: Color(0xFF1A65D6),
    onAccent: Color(0xFFFFFFFF),
    accentContainer: Color(0xFFDBE8FF),
    onAccentContainer: Color(0xFF0E3D8A),
    amber: Color(0xFFD95F02),
    onAmber: Color(0xFFFFFFFF),
    amberSoft: Color(0xFFFFEDE0),
    neutralBadgeBg: Color(0xFFEDF0F5),
    neutralBadgeFg: Color(0xFF5D697C),
    green: Color(0xFF0E8A4E),
    greenSoft: Color(0xFFE1F6EB),
    danger: Color(0xFFD92D20),
    textPrimary: Color(0xFF121826),
    textSecondary: Color(0xFF526077),
    textFaint: Color(0xFF8390A5),
    textReadTitle: Color(0xFF7B8698),
    borderSubtle: Color(0xFFE3E8F0),
    borderStrongBottom: Color(0xFFD5DCE8),
    panelRadius: 18,
    cardRadius: 18,
    sheetRadius: 24,
  );

  static const IntelDesignTokens m3Dark = IntelDesignTokens(
    isDesktopWinUI: false,
    bgCanvas: Color(0xFF0F131A),
    surfaceLayer: Color(0xFF1A202B),
    surfaceCard: Color(0xFF1A202B),
    surfaceCardHover: Color(0xFF212937),
    surfaceCardSelected: Color(0x266AA7FF),
    surfaceLow: Color(0xFF151A24),
    surfaceInfoBar: Color(0xFF1B365D),
    accent: Color(0xFF6AA7FF),
    onAccent: Color(0xFF071B36),
    accentContainer: Color(0xFF1B365D),
    onAccentContainer: Color(0xFFCFE2FF),
    amber: Color(0xFFFB923C),
    onAmber: Color(0xFF2B1200),
    amberSoft: Color(0x2EFB923C),
    neutralBadgeBg: Color(0xFF262F3F),
    neutralBadgeFg: Color(0xFF9AA7BC),
    green: Color(0xFF34D399),
    greenSoft: Color(0x2434D399),
    danger: Color(0xFFF87171),
    textPrimary: Color(0xFFF1F5F9),
    textSecondary: Color(0xFF9AA7BC),
    textFaint: Color(0xFF6D7A90),
    textReadTitle: Color(0xFF738096),
    borderSubtle: Color(0xFF242D3D),
    borderStrongBottom: Color(0xFF2F3B50),
    panelRadius: 18,
    cardRadius: 18,
    sheetRadius: 24,
  );

  /// Uniform border compatible with BorderRadius across all Flutter render backends.
  /// Pair with [cardShadows] on desktop for the WinUI 3 subtle darker bottom bevel.
  Border cardBorder({bool selected = false}) {
    if (selected) {
      return Border.all(color: accent.withValues(alpha: isDesktopWinUI ? 0.18 : 0.45), width: 1);
    }
    return Border.all(color: borderSubtle, width: 1);
  }

  /// Avoid zero-blur BoxShadow on Windows ANGLE D3D11 (triggers Intel Arc/Xe diagonal seam artifacts).
  List<BoxShadow>? cardShadows({bool selected = false}) => null;

  // Concise semantic getters shared by Desktop WinUI & Mobile M3 widgets
  bool get isDesktop => isDesktopWinUI;
  Color get micaBg => bgCanvas;
  Color get layerBg => surfaceLayer;
  Color get cardBg => surfaceCard;
  Color get hoverBg => surfaceCardHover;
  Color get selectedBg => surfaceCardSelected;
  Color get chipBg => surfaceLow;
  Color get accentSoft => accentContainer;
  Color get accentOnContainer => onAccentContainer;
  Color get borderStrong => borderStrongBottom;
  Color get textTertiary => textFaint;
  Color get readTitle => textReadTitle;
  // WinUI 3 prototype uses soft amber pill + border on desktop; M3 uses solid amber pill on mobile
  Color get scoreHighBg => isDesktopWinUI ? amberSoft : amber;
  Color get scoreHighFg => isDesktopWinUI ? amber : onAmber;
  Color get scoreHighBorder => isDesktopWinUI ? amber.withValues(alpha: 0.28) : Colors.transparent;
  Color get scoreMidBg => accentContainer;
  Color get scoreMidFg => onAccentContainer;
  Color get scoreLowBg => neutralBadgeBg;
  Color get scoreLowFg => neutralBadgeFg;
  Color get surfaceSubtle => isDesktopWinUI
      ? (bgCanvas.computeLuminance() > 0.5 ? const Color(0x09000000) : const Color(0x0DFFFFFF))
      : surfaceLow;
  Color get surfaceSubtleHover => isDesktopWinUI
      ? (bgCanvas.computeLuminance() > 0.5 ? const Color(0x0E000000) : const Color(0x16FFFFFF))
      : surfaceCardHover;
  Color get borderControl => isDesktopWinUI
      ? (bgCanvas.computeLuminance() > 0.5 ? const Color(0x17000000) : const Color(0x17FFFFFF))
      : borderSubtle;
  Color get borderControlBottom => isDesktopWinUI
      ? (bgCanvas.computeLuminance() > 0.5 ? const Color(0x38000000) : const Color(0x29FFFFFF))
      : borderStrongBottom;
  Color get amberBar => bgCanvas.computeLuminance() > 0.5 ? const Color(0xFFD97706) : const Color(0xFFF59E0B);
  Color get infoBarBorder => accent.withValues(alpha: bgCanvas.computeLuminance() > 0.5 ? 0.16 : 0.22);

  /// Adaptive font weight & variable-font axes:
  /// - Variable fonts (e.g. Noto Sans SC, Segoe UI Variable) use smooth `wght` axes.
  /// - Static fonts (e.g. Microsoft YaHei UI, LXGW WenKai) never receive `FontVariation`
  ///   and step up standard `FontWeight` cleanly when weight boost is enabled.
  FontWeight get wRegular =>
      fontWeightBoost > 0 && !useVariableFontAxis ? FontWeight.w500 : FontWeight.w400;
  FontWeight get wMedium =>
      fontWeightBoost > 0 && !useVariableFontAxis ? FontWeight.w600 : FontWeight.w500;
  FontWeight get wSemiBold =>
      fontWeightBoost > 0 && !useVariableFontAxis ? FontWeight.w700 : FontWeight.w600;
  List<FontVariation>? get varRegular =>
      useVariableFontAxis ? [FontVariation.weight(fontWeightBoost > 0 ? 490 : 440)] : null;
  List<FontVariation>? get varMedium =>
      useVariableFontAxis ? [FontVariation.weight(fontWeightBoost > 0 ? 570 : 520)] : null;
  List<FontVariation>? get varSemiBold =>
      useVariableFontAxis ? [FontVariation.weight(fontWeightBoost > 0 ? 700 : 650)] : null;

  @override
  IntelDesignTokens copyWith({
    bool? isDesktopWinUI,
    Color? bgCanvas,
    Color? surfaceLayer,
    Color? surfaceCard,
    Color? surfaceCardHover,
    Color? surfaceCardSelected,
    Color? surfaceLow,
    Color? surfaceInfoBar,
    Color? accent,
    Color? onAccent,
    Color? accentContainer,
    Color? onAccentContainer,
    Color? amber,
    Color? onAmber,
    Color? amberSoft,
    Color? neutralBadgeBg,
    Color? neutralBadgeFg,
    Color? green,
    Color? greenSoft,
    Color? danger,
    Color? textPrimary,
    Color? textSecondary,
    Color? textFaint,
    Color? textReadTitle,
    Color? borderSubtle,
    Color? borderStrongBottom,
    double? panelRadius,
    double? cardRadius,
    double? sheetRadius,
    bool? useVariableFontAxis,
    int? fontWeightBoost,
  }) {
    return IntelDesignTokens(
      isDesktopWinUI: isDesktopWinUI ?? this.isDesktopWinUI,
      bgCanvas: bgCanvas ?? this.bgCanvas,
      surfaceLayer: surfaceLayer ?? this.surfaceLayer,
      surfaceCard: surfaceCard ?? this.surfaceCard,
      surfaceCardHover: surfaceCardHover ?? this.surfaceCardHover,
      surfaceCardSelected: surfaceCardSelected ?? this.surfaceCardSelected,
      surfaceLow: surfaceLow ?? this.surfaceLow,
      surfaceInfoBar: surfaceInfoBar ?? this.surfaceInfoBar,
      accent: accent ?? this.accent,
      onAccent: onAccent ?? this.onAccent,
      accentContainer: accentContainer ?? this.accentContainer,
      onAccentContainer: onAccentContainer ?? this.onAccentContainer,
      amber: amber ?? this.amber,
      onAmber: onAmber ?? this.onAmber,
      amberSoft: amberSoft ?? this.amberSoft,
      neutralBadgeBg: neutralBadgeBg ?? this.neutralBadgeBg,
      neutralBadgeFg: neutralBadgeFg ?? this.neutralBadgeFg,
      green: green ?? this.green,
      greenSoft: greenSoft ?? this.greenSoft,
      danger: danger ?? this.danger,
      textPrimary: textPrimary ?? this.textPrimary,
      textSecondary: textSecondary ?? this.textSecondary,
      textFaint: textFaint ?? this.textFaint,
      textReadTitle: textReadTitle ?? this.textReadTitle,
      borderSubtle: borderSubtle ?? this.borderSubtle,
      borderStrongBottom: borderStrongBottom ?? this.borderStrongBottom,
      panelRadius: panelRadius ?? this.panelRadius,
      cardRadius: cardRadius ?? this.cardRadius,
      sheetRadius: sheetRadius ?? this.sheetRadius,
      useVariableFontAxis: useVariableFontAxis ?? this.useVariableFontAxis,
      fontWeightBoost: fontWeightBoost ?? this.fontWeightBoost,
    );
  }

  @override
  IntelDesignTokens lerp(ThemeExtension<IntelDesignTokens>? other, double t) {
    if (other is! IntelDesignTokens) return this;
    return IntelDesignTokens(
      isDesktopWinUI: t < 0.5 ? isDesktopWinUI : other.isDesktopWinUI,
      bgCanvas: Color.lerp(bgCanvas, other.bgCanvas, t)!,
      surfaceLayer: Color.lerp(surfaceLayer, other.surfaceLayer, t)!,
      surfaceCard: Color.lerp(surfaceCard, other.surfaceCard, t)!,
      surfaceCardHover: Color.lerp(surfaceCardHover, other.surfaceCardHover, t)!,
      surfaceCardSelected: Color.lerp(surfaceCardSelected, other.surfaceCardSelected, t)!,
      surfaceLow: Color.lerp(surfaceLow, other.surfaceLow, t)!,
      surfaceInfoBar: Color.lerp(surfaceInfoBar, other.surfaceInfoBar, t)!,
      accent: Color.lerp(accent, other.accent, t)!,
      onAccent: Color.lerp(onAccent, other.onAccent, t)!,
      accentContainer: Color.lerp(accentContainer, other.accentContainer, t)!,
      onAccentContainer: Color.lerp(onAccentContainer, other.onAccentContainer, t)!,
      amber: Color.lerp(amber, other.amber, t)!,
      onAmber: Color.lerp(onAmber, other.onAmber, t)!,
      amberSoft: Color.lerp(amberSoft, other.amberSoft, t)!,
      neutralBadgeBg: Color.lerp(neutralBadgeBg, other.neutralBadgeBg, t)!,
      neutralBadgeFg: Color.lerp(neutralBadgeFg, other.neutralBadgeFg, t)!,
      green: Color.lerp(green, other.green, t)!,
      greenSoft: Color.lerp(greenSoft, other.greenSoft, t)!,
      danger: Color.lerp(danger, other.danger, t)!,
      textPrimary: Color.lerp(textPrimary, other.textPrimary, t)!,
      textSecondary: Color.lerp(textSecondary, other.textSecondary, t)!,
      textFaint: Color.lerp(textFaint, other.textFaint, t)!,
      textReadTitle: Color.lerp(textReadTitle, other.textReadTitle, t)!,
      borderSubtle: Color.lerp(borderSubtle, other.borderSubtle, t)!,
      borderStrongBottom: Color.lerp(borderStrongBottom, other.borderStrongBottom, t)!,
      panelRadius: panelRadius + (other.panelRadius - panelRadius) * t,
      cardRadius: cardRadius + (other.cardRadius - cardRadius) * t,
      sheetRadius: sheetRadius + (other.sheetRadius - sheetRadius) * t,
      useVariableFontAxis: t < 0.5 ? useVariableFontAxis : other.useVariableFontAxis,
      fontWeightBoost: t < 0.5 ? fontWeightBoost : other.fontWeightBoost,
    );
  }
}

extension IntelDesignTokensContext on BuildContext {
  IntelDesignTokens get intelTokens => IntelDesignTokens.of(this);
}
