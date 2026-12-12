import 'dart:io';

import 'package:flutter/foundation.dart';
import 'package:flutter/material.dart';
import 'package:flutter_acrylic/flutter_acrylic.dart';

/// Manages true Windows 11 DWM Mica backdrop via flutter_acrylic with safe fallback.
class WindowsMicaController {
  WindowsMicaController._();
  static final WindowsMicaController instance = WindowsMicaController._();

  bool _initialized = false;
  bool _micaActive = false;
  bool? _lastDark;

  bool get isMicaActive => _micaActive;

  Future<void> init() async {
    if (!Platform.isWindows || _initialized) return;
    try {
      await Window.initialize();
      _initialized = true;
    } catch (e) {
      debugPrint('[WindowsMica] init skipped: $e');
    }
  }

  Future<bool> apply({required bool dark}) async {
    if (!Platform.isWindows) return false;
    if (!_initialized) await init();
    if (!_initialized) return false;
    if (_micaActive && _lastDark == dark) return true;
    _lastDark = dark;
    try {
      await Window.setEffect(
        effect: WindowEffect.mica,
        dark: dark,
        color: dark ? const Color(0xCC202020) : const Color(0xCCF3F3F3),
      );
      _micaActive = true;
      return true;
    } catch (e) {
      debugPrint('[WindowsMica] mica fallback: $e');
      _micaActive = false;
      return false;
    }
  }
}
