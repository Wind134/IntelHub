import 'dart:io';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

/// Describes a selectable system font family on the host OS.
class SystemFontInfo {
  const SystemFontInfo({
    required this.name,
    required this.supportsCjk,
    this.displayLabel,
  });

  final String name;
  final bool supportsCjk;
  final String? displayLabel;

  String get label => displayLabel ?? name;
}

/// Enumerates host system fonts and classifies variable-font support so custom fonts
/// always render crisply without broken weight axes or SimSun fallback glitches.
class FontService {
  FontService._();
  static final FontService instance = FontService._();

  static const MethodChannel _channel = MethodChannel('io.intelhub.client/fonts');
  List<SystemFontInfo>? _cachedFonts;

  static const List<String> _preferredCjkKeywords = [
    'noto sans sc',
    'harmonyos sans',
    'misans',
    'pingfang',
    'source han sans',
    '思源黑体',
    'sarasa',
    '更纱黑体',
    'lxgw',
    '霞鹜',
    'microsoft yahei ui',
    'microsoft yahei',
    'dengxian',
    'noto serif sc',
  ];

  /// Returns true when [family] is known to be an OpenType Variable Font supporting `wght` axis.
  static bool isVariableFont(String? family, {bool? isWindowsOverride}) {
    final f = (family ?? '').trim().toLowerCase();
    if (f.isEmpty) return isWindowsOverride ?? Platform.isWindows;
    return f == 'noto sans sc' ||
        f == 'noto serif sc' ||
        f == 'segoe ui variable' ||
        f.contains('variable') ||
        f.endsWith(' vf') ||
        f == 'inter' ||
        f.startsWith('inter ');
  }

  /// Resolves the primary font family for the current OS and user preference.
  static String? resolvePrimaryFamily(String customFamily, {bool? isWindowsOverride}) {
    final trimmed = customFamily.trim();
    if (trimmed.isNotEmpty) return trimmed;
    final isWin = isWindowsOverride ?? Platform.isWindows;
    return isWin ? 'Noto Sans SC' : null;
  }

  /// Builds a CJK-safe fallback chain so pure-Latin fonts (e.g. Inter / Segoe UI / JetBrains Mono)
  /// never degrade to SimSun when rendering Chinese headlines or summaries.
  static List<String>? resolveFallbackChain(String customFamily, {bool? isWindowsOverride}) {
    final isWin = isWindowsOverride ?? Platform.isWindows;
    if (!isWin) return null;
    final trimmed = customFamily.trim();
    final lower = trimmed.toLowerCase();
    return <String>[
      if (lower != 'noto sans sc') 'Noto Sans SC',
      if (lower != 'microsoft yahei ui') 'Microsoft YaHei UI',
      if (lower != 'segoe ui variable') 'Segoe UI Variable',
      if (lower != 'segoe ui') 'Segoe UI',
      'Segoe UI Emoji',
    ];
  }

  static List<SystemFontInfo> sortSystemFonts(List<SystemFontInfo> raw) {
    int priorityOf(SystemFontInfo f) {
      final lower = f.name.toLowerCase();
      for (var i = 0; i < _preferredCjkKeywords.length; i++) {
        if (lower.contains(_preferredCjkKeywords[i])) return i;
      }
      return f.supportsCjk ? 100 : 200;
    }

    final copy = [...raw];
    copy.sort((a, b) {
      final pa = priorityOf(a);
      final pb = priorityOf(b);
      if (pa != pb) return pa.compareTo(pb);
      return a.name.toLowerCase().compareTo(b.name.toLowerCase());
    });
    return copy;
  }

  Future<List<SystemFontInfo>> listSystemFonts({bool forceRefresh = false}) async {
    if (!forceRefresh && _cachedFonts != null) return _cachedFonts!;

    if (Platform.isAndroid) {
      _cachedFonts = const [
        SystemFontInfo(name: 'sans-serif', supportsCjk: true, displayLabel: '系统无衬线 (Sans-serif)'),
        SystemFontInfo(name: 'serif', supportsCjk: true, displayLabel: '系统衬线体 (Serif)'),
        SystemFontInfo(name: 'monospace', supportsCjk: true, displayLabel: '等宽字体 (Monospace)'),
      ];
      return _cachedFonts!;
    }

    if (Platform.isWindows) {
      try {
        final raw = await _channel.invokeMethod<List<dynamic>>('listSystemFonts');
        if (raw != null && raw.isNotEmpty) {
          final parsed = <SystemFontInfo>[];
          for (final item in raw) {
            if (item is Map) {
              final name = item['name']?.toString().trim() ?? '';
              final cjk = item['cjk'] == true;
              if (name.isNotEmpty) {
                parsed.add(SystemFontInfo(name: name, supportsCjk: cjk));
              }
            }
          }
          if (parsed.isNotEmpty) {
            _cachedFonts = sortSystemFonts(parsed);
            return _cachedFonts!;
          }
        }
      } catch (e) {
        debugPrint('[FontService] native listSystemFonts fallback: $e');
      }
      _cachedFonts = const [
        SystemFontInfo(name: 'Noto Sans SC', supportsCjk: true),
        SystemFontInfo(name: 'Microsoft YaHei UI', supportsCjk: true),
        SystemFontInfo(name: 'Microsoft YaHei', supportsCjk: true),
        SystemFontInfo(name: 'DengXian', supportsCjk: true),
        SystemFontInfo(name: 'Segoe UI Variable', supportsCjk: false),
        SystemFontInfo(name: 'Segoe UI', supportsCjk: false),
      ];
      return _cachedFonts!;
    }

    _cachedFonts = const [];
    return _cachedFonts!;
  }
}
