import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:shared_preferences/shared_preferences.dart';

import 'package:intel_hub_client/core/markdown_view.dart';
import 'package:intel_hub_client/core/updater.dart';
import 'package:intel_hub_client/core/url_safety.dart';
import 'package:intel_hub_client/platform/secure_vault.dart';

void main() {
  group('parseSafeExternalUri', () {
    test('blocks dangerous schemes, userinfo, and control characters', () {
      const blocked = [
        '',
        '   ',
        'file:///C:/Windows/System32/calc.exe',
        'ms-msdt:/id PCWDiagnostic /skip force',
        'intent://scan/#Intent;scheme=zxing;end',
        'javascript:alert(1)',
        'data:text/html,<script>alert(1)</script>',
        'tel:+123456789',
        'https://user:pass@example.com/path',
        'https://@example.com/path',
        'https://example.com/a b',
        'https://example.com/ok\r\nX-Inject: 1',
        'https:///no-host',
      ];
      for (final raw in blocked) {
        expect(parseSafeExternalUri(raw), isNull, reason: 'Expected blocked: $raw');
      }
    });

    test('allows https and enforces httpsOnly flag', () {
      final httpsUri = parseSafeExternalUri('https://example.com/news?id=1');
      expect(httpsUri, isNotNull);
      expect(httpsUri!.host, equals('example.com'));

      expect(parseSafeExternalUri('http://example.com/news'), isNotNull);
      expect(parseSafeExternalUri('http://example.com/news', httpsOnly: true), isNull);
      expect(parseSafeExternalUri('https://github.com/Wind134/IntelHub', httpsOnly: true), isNotNull);
    });
  });

  group('validateServerBaseUrl', () {
    test('enforces https for remote hosts and normalizes trailing slashes', () {
      expect(validateServerBaseUrl('https://intel.example.com/'), equals('https://intel.example.com'));
      expect(validateServerBaseUrl('https://intel.example.com:8443///'), equals('https://intel.example.com:8443'));
      expect(validateServerBaseUrl('http://example.com'), isNull);
      expect(validateServerBaseUrl('http://example.com', allowDebugLoopback: true), isNull);
      expect(validateServerBaseUrl('https://user:pass@example.com'), isNull);
      expect(validateServerBaseUrl('https://example.com?foo=bar'), isNull);
      expect(validateServerBaseUrl('https://example.com#frag'), isNull);
    });

    test('permits loopback http only when debug mode and allowDebugLoopback are both enabled', () {
      expect(
        validateServerBaseUrl('http://127.0.0.1:8787/', allowDebugLoopback: true, debugModeOverride: true),
        equals('http://127.0.0.1:8787'),
      );
      expect(
        validateServerBaseUrl('http://localhost:8787', allowDebugLoopback: true, debugModeOverride: true),
        equals('http://localhost:8787'),
      );
      expect(
        validateServerBaseUrl('http://[::1]:8787', allowDebugLoopback: true, debugModeOverride: true),
        equals('http://[::1]:8787'),
      );
      expect(
        validateServerBaseUrl('http://127.0.0.1:8787', allowDebugLoopback: true, debugModeOverride: false),
        isNull,
      );
      expect(
        validateServerBaseUrl('http://127.0.0.1:8787', allowDebugLoopback: false, debugModeOverride: true),
        isNull,
      );
    });
  });

  group('isValidEventCode', () {
    test('accepts strict alphanumeric/dash/underscore codes and rejects path traversal', () {
      expect(isValidEventCode('EVT-20261213-001'), isTrue);
      expect(isValidEventCode('event_42'), isTrue);
      expect(isValidEventCode(''), isFalse);
      expect(isValidEventCode('../admin'), isFalse);
      expect(isValidEventCode('EVT/123'), isFalse);
      expect(isValidEventCode('EVT?x=1'), isFalse);
      expect(isValidEventCode('a' * 65), isFalse);
    });
  });

  group('AppUpdater security helpers', () {
    test('isValidRepoSlug validates owner/repo format strictly', () {
      expect(AppUpdater.isValidRepoSlug('Wind134/IntelHub'), isTrue);
      expect(AppUpdater.isValidRepoSlug('my-org_1/app.v2'), isTrue);
      expect(AppUpdater.isValidRepoSlug('no-slash'), isFalse);
      expect(AppUpdater.isValidRepoSlug('owner/repo/extra'), isFalse);
      expect(AppUpdater.isValidRepoSlug('../secret'), isFalse);
      expect(AppUpdater.isValidRepoSlug('owner/..'), isFalse);
      expect(AppUpdater.isValidRepoSlug('owner/repo?x=1'), isFalse);
    });

    test('isAllowedDownloadUri enforces HTTPS and official GitHub hosts', () {
      expect(
        AppUpdater.isAllowedDownloadUri(Uri.parse('https://github.com/Wind134/IntelHub/releases/download/v2.1.0/a.exe')),
        isTrue,
      );
      expect(
        AppUpdater.isAllowedDownloadUri(Uri.parse('https://objects.githubusercontent.com/github-production-release-asset/1')),
        isTrue,
      );
      expect(
        AppUpdater.isAllowedDownloadUri(Uri.parse('https://release-assets.githubusercontent.com/file.apk')),
        isTrue,
      );
      expect(
        AppUpdater.isAllowedDownloadUri(Uri.parse('http://github.com/Wind134/IntelHub/releases/download/v2.1.0/a.exe')),
        isFalse,
      );
      expect(
        AppUpdater.isAllowedDownloadUri(Uri.parse('https://github.com.evil.com/a.exe')),
        isFalse,
      );
      expect(
        AppUpdater.isAllowedDownloadUri(Uri.parse('https://user@github.com/a.exe')),
        isFalse,
      );
    });

    test('parseSha256Text extracts normalized 64-hex digest', () {
      const hash = 'a1b2c3d4e5f60718293a4b5c6d7e8f901234567890abcdef1234567890abcdef';
      expect(AppUpdater.parseSha256Text('${hash.toUpperCase()}  informationHub-Setup.exe\n'), equals(hash));
      expect(AppUpdater.parseSha256Text('  $hash\r\n'), equals(hash));
      expect(AppUpdater.parseSha256Text('not-a-valid-hash'), isNull);
      expect(AppUpdater.parseSha256Text('abcd1234'), isNull);
    });

    test('sanitizeLocalFilename neutralizes path traversal and derives safe name', () {
      expect(
        AppUpdater.sanitizeLocalFilename(tagName: 'v2.1.0', extension: '.exe'),
        equals('informationHub-v2.1.0.exe'),
      );
      final traversal = AppUpdater.sanitizeLocalFilename(tagName: '../../evil/tag', extension: '.apk');
      expect(traversal, isNot(contains('..')));
      expect(traversal, isNot(contains('/')));
      expect(traversal, isNot(contains('\\')));
      expect(traversal.endsWith('.apk'), isTrue);
    });
  });

  group('SecureVault fail-closed behavior', () {
    test('refuses plaintext SharedPreferences fallback and never returns raw enc_v1 ciphertext', () async {
      TestWidgetsFlutterBinding.ensureInitialized();
      SecureVault.debugMemoryStore = null;
      SharedPreferences.setMockInitialValues({'vault_broken': 'enc_v1:opaque-ciphertext'});

      final written = await SecureVault.instance.write('auth_token', 'secret-token-value');
      expect(written, isFalse);

      final prefs = await SharedPreferences.getInstance();
      expect(prefs.getString('vault_auth_token'), isNull);

      final readBroken = await SecureVault.instance.read('broken');
      expect(readBroken, isEmpty);
    });

    test('supports debugMemoryStore in unit tests', () async {
      SecureVault.debugMemoryStore = {};
      addTearDown(() => SecureVault.debugMemoryStore = null);

      expect(await SecureVault.instance.write('auth_token', 'ihs_test'), isTrue);
      expect(await SecureVault.instance.read('auth_token'), equals('ihs_test'));
      await SecureVault.instance.delete('auth_token');
      expect(await SecureVault.instance.read('auth_token'), isEmpty);
    });
  });

  group('IntelMarkdownView third-party image privacy', () {
    testWidgets('collapses third-party images behind click-to-load card even when showImages is true', (tester) async {
      await tester.pumpWidget(
        const MaterialApp(
          home: Scaffold(
            body: IntelMarkdownView(
              data: '正文\n\n![tracking](https://tracker.evil.example/pixel.png)',
              baseUrl: 'https://intel.example.com',
              showImages: true,
            ),
          ),
        ),
      );
      expect(find.byType(Image), findsNothing);
      expect(find.textContaining('第三方外链图片'), findsOneWidget);
    });
  });
}
