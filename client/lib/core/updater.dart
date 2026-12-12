import 'dart:convert';
import 'dart:io';

import 'package:http/http.dart' as http;

const String kAppVersion = String.fromEnvironment('APP_VERSION', defaultValue: '1.0.0');
const String kDefaultGithubRepo = String.fromEnvironment('GITHUB_REPO', defaultValue: 'Wind134/IntelHub');
const String kDefaultServerUrl = String.fromEnvironment('DEFAULT_SERVER_URL', defaultValue: '');

class ReleaseInfo {
  final String tagName;
  final String version;
  final String name;
  final String bodyMd;
  final String htmlUrl;
  final String? assetName;
  final String? assetDownloadUrl;
  final int assetSizeBytes;
  final bool hasUpdate;

  const ReleaseInfo({
    required this.tagName,
    required this.version,
    required this.name,
    required this.bodyMd,
    required this.htmlUrl,
    required this.assetName,
    required this.assetDownloadUrl,
    required this.assetSizeBytes,
    required this.hasUpdate,
  });
}

class AppUpdater {
  static String normalizeVersion(String raw) {
    var v = raw.trim();
    if (v.startsWith('v') || v.startsWith('V')) {
      v = v.substring(1);
    }
    final plus = v.indexOf('+');
    if (plus >= 0) v = v.substring(0, plus);
    final dash = v.indexOf('-');
    if (dash >= 0) v = v.substring(0, dash);
    return v;
  }

  /// Returns true when remote SemVer is strictly newer than local SemVer.
  static bool isNewer(String remoteRaw, String localRaw) {
    final r = normalizeVersion(remoteRaw).split('.').map((e) => int.tryParse(e) ?? 0).toList();
    final l = normalizeVersion(localRaw).split('.').map((e) => int.tryParse(e) ?? 0).toList();
    final len = r.length > l.length ? r.length : l.length;
    for (var i = 0; i < len; i++) {
      final rv = i < r.length ? r[i] : 0;
      final lv = i < l.length ? l[i] : 0;
      if (rv != lv) return rv > lv;
    }
    return false;
  }

  static Future<ReleaseInfo> checkLatest({
    required String repoSlug,
    String githubToken = '',
  }) async {
    final slug = repoSlug.trim().replaceAll(RegExp(r'^https?://github\.com/'), '').replaceAll(RegExp(r'/+$'), '');
    if (!slug.contains('/')) {
      throw const FormatException('请填写格式为 owner/repo 的 GitHub 仓库名');
    }
    final uri = Uri.parse('https://api.github.com/repos/$slug/releases/latest');
    final headers = <String, String>{
      'Accept': 'application/vnd.github+json',
      'User-Agent': 'informationHub-Client/$kAppVersion',
      if (githubToken.trim().isNotEmpty) 'Authorization': 'Bearer ${githubToken.trim()}',
    };
    final resp = await http.get(uri, headers: headers).timeout(const Duration(seconds: 12));
    if (resp.statusCode == 404) {
      throw const HttpException('尚未发布任何 GitHub Release（或私有仓库未填访问 Token）');
    }
    if (resp.statusCode != 200) {
      throw HttpException('GitHub API HTTP ${resp.statusCode}');
    }

    final data = jsonDecode(resp.body) as Map<String, dynamic>;
    final tag = (data['tag_name'] as String?) ?? '';
    final assets = (data['assets'] as List?) ?? const [];

    String? assetName;
    String? downloadUrl;
    int assetSize = 0;

    Map<String, dynamic>? matchedAsset;
    if (Platform.isWindows) {
      for (final a in assets) {
        if (a is! Map<String, dynamic>) continue;
        final lower = ((a['name'] as String?) ?? '').toLowerCase();
        if (lower.endsWith('.exe') && lower.contains('setup')) {
          matchedAsset = a;
          break;
        }
      }
      if (matchedAsset == null) {
        for (final a in assets) {
          if (a is! Map<String, dynamic>) continue;
          final lower = ((a['name'] as String?) ?? '').toLowerCase();
          if (lower.endsWith('.exe')) {
            matchedAsset = a;
            break;
          }
        }
      }
    } else if (Platform.isAndroid) {
      for (final a in assets) {
        if (a is! Map<String, dynamic>) continue;
        final lower = ((a['name'] as String?) ?? '').toLowerCase();
        if (lower.endsWith('.apk')) {
          matchedAsset = a;
          break;
        }
      }
    }

    if (matchedAsset != null) {
      assetName = (matchedAsset['name'] as String?) ?? '';
      if (Platform.isAndroid) {
        downloadUrl = (matchedAsset['browser_download_url'] as String?) ?? (matchedAsset['url'] as String?);
      } else {
        downloadUrl = githubToken.trim().isNotEmpty
            ? (matchedAsset['url'] as String?) ?? (matchedAsset['browser_download_url'] as String?)
            : (matchedAsset['browser_download_url'] as String?);
      }
      assetSize = (matchedAsset['size'] as num?)?.toInt() ?? 0;
    }

    return ReleaseInfo(
      tagName: tag,
      version: normalizeVersion(tag),
      name: (data['name'] as String?)?.isNotEmpty == true ? data['name'] as String : tag,
      bodyMd: (data['body'] as String?) ?? '包含常规体验优化与问题修复。',
      htmlUrl: (data['html_url'] as String?) ?? 'https://github.com/$slug/releases',
      assetName: assetName,
      assetDownloadUrl: downloadUrl,
      assetSizeBytes: assetSize,
      hasUpdate: isNewer(tag, kAppVersion),
    );
  }

  /// Downloads the Windows installer to %USERPROFILE%\Downloads and returns the saved file path.
  static Future<String> downloadWindowsInstaller({
    required ReleaseInfo release,
    String githubToken = '',
    required void Function(double progress) onProgress,
  }) async {
    final userProfile = Platform.environment['USERPROFILE'] ?? Directory.systemTemp.path;
    final downloadsDir = Directory('$userProfile${Platform.pathSeparator}Downloads');
    return downloadReleaseAsset(
      release: release,
      destDir: downloadsDir,
      fallbackFileName: 'informationHub-Setup-${release.tagName}-win64.exe',
      missingAssetMessage: '当前版本未找到 Windows .exe 安装包',
      githubToken: githubToken,
      onProgress: onProgress,
    );
  }

  /// Downloads the Android APK into [destDir] (usually app cache/ota) for FileProvider install.
  static Future<String> downloadAndroidApk({
    required ReleaseInfo release,
    required Directory destDir,
    String githubToken = '',
    required void Function(double progress) onProgress,
  }) async {
    return downloadReleaseAsset(
      release: release,
      destDir: destDir,
      fallbackFileName: 'informationHub-${release.tagName}-android-arm64.apk',
      missingAssetMessage: '当前版本未找到 Android .apk 安装包',
      githubToken: githubToken,
      onProgress: onProgress,
    );
  }

  static Future<String> downloadReleaseAsset({
    required ReleaseInfo release,
    required Directory destDir,
    required String fallbackFileName,
    required String missingAssetMessage,
    String githubToken = '',
    required void Function(double progress) onProgress,
  }) async {
    final url = release.assetDownloadUrl;
    if (url == null || url.isEmpty) {
      throw HttpException(missingAssetMessage);
    }
    if (!destDir.existsSync()) {
      destDir.createSync(recursive: true);
    }
    final fileName = release.assetName?.isNotEmpty == true ? release.assetName! : fallbackFileName;
    final destPath = '${destDir.path}${Platform.pathSeparator}$fileName';
    final destFile = File(destPath);
    final partFile = File('$destPath.part');

    final client = http.Client();
    IOSink? sink;
    var completed = false;
    try {
      final req = http.Request('GET', Uri.parse(url));
      req.headers['User-Agent'] = 'informationHub-Client/$kAppVersion';
      if (githubToken.trim().isNotEmpty) {
        req.headers['Authorization'] = 'Bearer ${githubToken.trim()}';
        req.headers['Accept'] = 'application/octet-stream';
      }
      final resp = await client.send(req).timeout(const Duration(seconds: 20));
      if (resp.statusCode >= 300) {
        throw HttpException('下载失败：HTTP ${resp.statusCode}');
      }
      final total = resp.contentLength ?? release.assetSizeBytes;
      var received = 0;
      sink = partFile.openWrite();
      await for (final chunk in resp.stream.timeout(const Duration(seconds: 30))) {
        sink.add(chunk);
        received += chunk.length;
        if (total > 0) {
          onProgress((received / total).clamp(0.0, 1.0));
        }
      }
      await sink.flush();
      await sink.close();
      sink = null;
      if (destFile.existsSync()) {
        destFile.deleteSync();
      }
      partFile.renameSync(destPath);
      completed = true;
      onProgress(1.0);
      return destPath;
    } finally {
      if (sink != null) {
        try {
          await sink.close();
        } catch (_) {}
      }
      if (!completed && partFile.existsSync()) {
        try {
          partFile.deleteSync();
        } catch (_) {}
      }
      client.close();
    }
  }
}
