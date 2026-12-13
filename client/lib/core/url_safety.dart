import 'package:flutter/foundation.dart';
import 'package:url_launcher/url_launcher.dart';

final RegExp _controlCharRe = RegExp(r'[\x00-\x1F\x7F]');
final RegExp _whitespaceRe = RegExp(r'\s');
final RegExp _eventCodeRe = RegExp(r'^[A-Za-z0-9_-]{1,64}$');

bool _isLoopbackHost(String host) {
  final h = host.toLowerCase();
  return h == '127.0.0.1' || h == 'localhost' || h == '::1';
}

/// Parses and validates an untrusted external URL, rejecting dangerous schemes
/// (`file`, `ms-msdt`, `intent`, `javascript`, `data`, `tel`, etc.), control
/// characters, whitespace, and embedded `user:pass@` credentials.
Uri? parseSafeExternalUri(String raw, {bool httpsOnly = false}) {
  if (raw.isEmpty || _controlCharRe.hasMatch(raw)) return null;
  final trimmed = raw.trim();
  if (trimmed.isEmpty || _whitespaceRe.hasMatch(trimmed)) return null;

  final uri = Uri.tryParse(trimmed);
  if (uri == null || !uri.hasScheme || !uri.hasAuthority) return null;

  final scheme = uri.scheme.toLowerCase();
  if (httpsOnly ? scheme != 'https' : (scheme != 'https' && scheme != 'http')) {
    return null;
  }
  if (!trimmed.toLowerCase().startsWith('$scheme://')) return null;

  // Reject userinfo even for empty-credential `@host` tricks.
  final afterScheme = trimmed.substring(scheme.length + 3);
  final authorityEnd = afterScheme.indexOf(RegExp(r'[/?#]'));
  final rawAuthority = authorityEnd >= 0 ? afterScheme.substring(0, authorityEnd) : afterScheme;
  if (uri.userInfo.isNotEmpty || rawAuthority.contains('@') || rawAuthority.contains('\\')) {
    return null;
  }

  if (uri.host.isEmpty) return null;
  return uri;
}

Future<bool> safeLaunchExternalUrl(String raw, {bool httpsOnly = false}) async {
  final uri = parseSafeExternalUri(raw, httpsOnly: httpsOnly);
  if (uri == null) return false;
  return launchUrl(uri, mode: LaunchMode.externalApplication);
}

bool isValidEventCode(String code) => _eventCodeRe.hasMatch(code);

/// Validates and normalizes a server base URL (trailing slashes stripped).
/// Enforces `https://` with a valid host; allows `http://` only for loopback
/// hosts when running in debug mode with [allowDebugLoopback] enabled.
String? validateServerBaseUrl(
  String raw, {
  bool allowDebugLoopback = false,
  @visibleForTesting bool? debugModeOverride,
}) {
  final uri = parseSafeExternalUri(raw, httpsOnly: false);
  if (uri == null) return null;
  if (uri.hasQuery || uri.hasFragment) return null;

  final scheme = uri.scheme.toLowerCase();
  if (scheme != 'https') {
    final debugEnabled = debugModeOverride ?? kDebugMode;
    if (!(scheme == 'http' && debugEnabled && allowDebugLoopback && _isLoopbackHost(uri.host))) {
      return null;
    }
  }
  return raw.trim().replaceAll(RegExp(r'/+$'), '');
}
