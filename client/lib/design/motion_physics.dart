import 'dart:io';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

/// Platform-tuned motion curves, durations, reduced-motion guard, and tactile haptics.
class MotionPhysics {
  /// Fluent 2 crisp deceleration (zero overshoot).
  static const Curve fluentDecel = Cubic(0.1, 0.9, 0.2, 1.0);
  static const Curve fluentStandard = fluentDecel;

  /// Material 3 Expressive container expand/slide curve.
  static const Curve m3Container = Cubic(0.2, 0.9, 0.25, 1.0);
  static const Curve m3Emphasized = m3Container;

  /// Material 3 Expressive light-spring pill/indicator curve.
  static const Curve m3Spring = Cubic(0.34, 1.35, 0.64, 1.0);

  static const Duration winuiNavIndicator = Duration(milliseconds: 160);
  static const Duration winuiSelectorSlide = Duration(milliseconds: 150);
  static const Duration winuiAiDrawer = Duration(milliseconds: 210);
  static const Duration winuiExpander = Duration(milliseconds: 180);
  static const Duration winuiDrillIn = Duration(milliseconds: 160);
  static const Duration m3CategorySlide = Duration(milliseconds: 240);
  static const Duration m3SheetMorph = Duration(milliseconds: 240);
  static const Duration m3DetailOpen = Duration(milliseconds: 260);

  static Duration resolve(Duration normal, {required bool reducedMotion}) {
    return reducedMotion ? Duration.zero : normal;
  }

  static bool isReduced(BuildContext context) {
    return MediaQuery.maybeDisableAnimationsOf(context) ?? false;
  }

  static Duration resolveIn(BuildContext context, Duration normal) {
    return isReduced(context) ? Duration.zero : normal;
  }

  static Duration resolveWithContext(
    BuildContext context,
    Duration normal, {
    required bool userReducedMotion,
  }) {
    final disabled = userReducedMotion || isReduced(context);
    return disabled ? Duration.zero : normal;
  }
}

/// Unified dialog transition matching Fluent 2 (crisp fade+scale, zero overshoot) on desktop
/// and Material 3 Expressive (emphasized fade+scale+lift) on mobile, honoring reducedMotion.
Future<T?> showIntelDialog<T>({
  required BuildContext context,
  required WidgetBuilder builder,
  bool isDesktop = true,
  bool barrierDismissible = true,
  Color? barrierColor,
}) {
  final dur = MotionPhysics.resolveIn(
    context,
    isDesktop ? MotionPhysics.winuiDrillIn : MotionPhysics.m3SheetMorph,
  );
  final curve = isDesktop ? MotionPhysics.fluentStandard : MotionPhysics.m3Emphasized;
  final effectiveBarrier = barrierColor ?? Colors.black.withValues(alpha: isDesktop ? 0.32 : 0.38);

  return showGeneralDialog<T>(
    context: context,
    barrierDismissible: barrierDismissible,
    barrierLabel: MaterialLocalizations.of(context).modalBarrierDismissLabel,
    barrierColor: effectiveBarrier,
    transitionDuration: dur,
    pageBuilder: (ctx, _, __) => builder(ctx),
    transitionBuilder: (ctx, animation, _, child) {
      if (dur == Duration.zero) return child;
      final isRev = animation.status == AnimationStatus.reverse;
      final curved = animation.drive(CurveTween(curve: isRev ? Curves.easeInCubic : curve));
      final fade = FadeTransition(opacity: curved, child: child);
      if (isDesktop) {
        return ScaleTransition(
          scale: Tween<double>(begin: 0.965, end: 1.0).animate(curved),
          child: fade,
        );
      }
      return SlideTransition(
        position: Tween<Offset>(begin: const Offset(0, 0.03), end: Offset.zero).animate(curved),
        child: ScaleTransition(
          scale: Tween<double>(begin: 0.94, end: 1.0).animate(curved),
          child: fade,
        ),
      );
    },
  );
}

/// Unified bottom sheet transition with Material 3 Expressive timing, light haptics,
/// and global reducedMotion support.
Future<T?> showIntelBottomSheet<T>({
  required BuildContext context,
  required WidgetBuilder builder,
  bool isScrollControlled = true,
  bool useSafeArea = true,
  bool isDismissible = true,
  bool enableDrag = true,
  bool haptic = true,
  Color? backgroundColor,
  Color? barrierColor,
  ShapeBorder? shape,
}) {
  if (haptic) IntelHaptics.light();
  final reduced = MotionPhysics.isReduced(context);
  return showModalBottomSheet<T>(
    context: context,
    isScrollControlled: isScrollControlled,
    useSafeArea: useSafeArea,
    isDismissible: isDismissible,
    enableDrag: enableDrag,
    backgroundColor: backgroundColor ?? Colors.transparent,
    barrierColor: barrierColor ?? Colors.black.withValues(alpha: 0.36),
    shape: shape,
    sheetAnimationStyle: AnimationStyle(
      duration: reduced ? Duration.zero : MotionPhysics.m3SheetMorph,
      reverseDuration: reduced ? Duration.zero : const Duration(milliseconds: 190),
      curve: MotionPhysics.m3Emphasized,
      reverseCurve: Curves.easeInCubic,
    ),
    builder: builder,
  );
}

class IntelHaptics {
  static void light() {
    if (Platform.isAndroid || Platform.isIOS) {
      HapticFeedback.lightImpact();
    }
  }

  static void selection() {
    if (Platform.isAndroid || Platform.isIOS) {
      HapticFeedback.selectionClick();
    }
  }

  static void medium() {
    if (Platform.isAndroid || Platform.isIOS) {
      HapticFeedback.mediumImpact();
    }
  }
}
