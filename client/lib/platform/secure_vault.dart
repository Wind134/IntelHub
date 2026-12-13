import 'dart:io';

import 'package:flutter/foundation.dart';
import 'package:flutter/services.dart';
import 'package:shared_preferences/shared_preferences.dart';

/// Hardware/OS-backed local encrypted credential vault:
/// - Windows 11: Win32 DPAPI (`CryptProtectData` / `CryptUnprotectData` bound to current Windows user)
/// - Android: Android Keystore AES-256-GCM hardware-backed key
/// Stores ONLY ciphertext in SharedPreferences so session tokens never sit in plaintext on disk.
class SecureVault {
  SecureVault._();
  static final SecureVault instance = SecureVault._();

  static const MethodChannel _channel = MethodChannel('io.intelhub.client/secure');
  static const String _prefix = 'enc_v1:';

  /// Optional in-memory backend for unit tests where native channels are absent.
  @visibleForTesting
  static Map<String, String>? debugMemoryStore;

  Future<bool> write(String key, String value) async {
    final mem = debugMemoryStore;
    if (mem != null) {
      if (value.isEmpty) {
        mem.remove(key);
      } else {
        mem[key] = value;
      }
      return true;
    }

    final prefs = await SharedPreferences.getInstance();
    if (value.isEmpty) {
      await prefs.remove('vault_$key');
      return true;
    }
    if (Platform.isWindows || Platform.isAndroid) {
      try {
        final encrypted = await _channel.invokeMethod<String>('encrypt', {'plain': value});
        if (encrypted != null && encrypted.isNotEmpty) {
          return await prefs.setString('vault_$key', '$_prefix$encrypted');
        }
        debugPrint('[SecureVault] native encrypt returned empty ($key)');
        return false;
      } on MissingPluginException {
        debugPrint('[SecureVault] native encrypt plugin unavailable ($key); refusing plaintext fallback');
        return false;
      } catch (e) {
        debugPrint('[SecureVault] native encrypt failed ($key): $e');
        return false;
      }
    }
    debugPrint('[SecureVault] unsupported platform for encrypted storage ($key)');
    return false;
  }

  Future<String> read(String key) async {
    final mem = debugMemoryStore;
    if (mem != null) {
      return mem[key] ?? '';
    }

    final prefs = await SharedPreferences.getInstance();
    final stored = prefs.getString('vault_$key') ?? '';
    if (stored.isEmpty) return '';
    if (stored.startsWith(_prefix)) {
      final cipher = stored.substring(_prefix.length);
      if (cipher.isEmpty) return '';
      try {
        if (Platform.isWindows || Platform.isAndroid) {
          final plain = await _channel.invokeMethod<String>('decrypt', {'cipher': cipher});
          if (plain != null && plain.isNotEmpty) return plain;
        }
      } catch (e) {
        debugPrint('[SecureVault] native decrypt failed ($key): $e');
      }
      return '';
    }
    return stored;
  }

  Future<void> delete(String key) async {
    final mem = debugMemoryStore;
    if (mem != null) {
      mem.remove(key);
      return;
    }
    final prefs = await SharedPreferences.getInstance();
    await prefs.remove('vault_$key');
  }
}
