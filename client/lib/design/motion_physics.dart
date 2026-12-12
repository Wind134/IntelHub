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

  static Duration resolveWithContext(
    BuildContext context,
    Duration normal, {
    required bool userReducedMotion,
  }) {
    final disabled = userReducedMotion || (MediaQuery.maybeDisableAnimationsOf(context) ?? false);
    return disabled ? Duration.zero : normal;
  }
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
