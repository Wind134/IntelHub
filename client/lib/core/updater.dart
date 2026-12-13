import 'dart:async';
import 'dart:convert';
import 'dart:io';
import 'dart:typed_data';

import 'package:crypto/crypto.dart';
import 'package:http/http.dart' as http;

const String kAppVersion = String.fromEnvironment('APP_VERSION', defaultValue: '1.0.0');
const String kDefaultGithubRepo = String.fromEnvironment('GITHUB_REPO', defaultValue: 'Wind134/IntelHub');
const String kDefaultServerUrl = String.fromEnvironment('DEFAULT_SERVER_URL', defaultValue: '');

class _DigestSink implements Sink<Digest> {
  Digest? value;

  @override
  void add(Digest data) => value = data;

  @override
  void close() {}
}

class ReleaseInfo {
  final String tagName;
  final String version;
  final String name;
  final String bodyMd;
  final String htmlUrl;
  final String? assetName;
  final String? assetDownloadUrl;
  final String? sha256DownloadUrl;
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
    this.sha256DownloadUrl,
    required this.assetSizeBytes,
    required this.hasUpdate,
  });
}

class AppUpdater {
  static final RegExp _repoSlugRe = RegExp(r'^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$');
  static final RegExp _sha256LineRe = RegExp(r'^\s*([0-9a-fA-F]{64})(?:\s|$)', multiLine: true);
  static const int _maxRedirects = 5;
  static const int _maxSha256FileBytes = 4096;

  static const Set<String> allowedDownloadHosts = {
    'github.com',
    'api.github.com',
    'objects.githubusercontent.com',
    'release-assets.githubusercontent.com',
    'github-releases.githubusercontent.com',
    'codeload.github.com',
  };

  static bool isValidRepoSlug(String raw) {
    final slug = raw.trim();
    if (!_repoSlugRe.hasMatch(slug)) return false;
    final parts = slug.split('/');
    return parts.length == 2 &&
        parts[0] != '.' &&
        parts[0] != '..' &&
        parts[1] != '.' &&
        parts[1] != '..';
  }

  static bool isAllowedDownloadUri(Uri? uri) {
    if (uri == null || !uri.hasScheme || !uri.hasAuthority) return false;
    if (uri.scheme.toLowerCase() != 'https') return false;
    if (uri.userInfo.isNotEmpty || uri.host.isEmpty) return false;
    return allowedDownloadHosts.contains(uri.host.toLowerCase());
  }

  static String? parseSha256Text(String raw) {
    final m = _sha256LineRe.firstMatch(raw);
    return m?.group(1)?.toLowerCase();
  }

  /// Derives a safe local installer filename strictly from [tagName] and [extension],
  /// never trusting remote asset names for filesystem path construction.
  static String sanitizeLocalFilename({
    required String tagName,
    required String extension,
  }) {
    final cleanExt = extension.startsWith('.') ? extension.toLowerCase() : '.${extension.toLowerCase()}';
    if (!RegExp(r'^\.[a-z0-9]{1,8}$').hasMatch(cleanExt)) {
      throw ArgumentError.value(extension, 'extension', 'Unsupported file extension');
    }
    var safeTag = tagName.trim().replaceAll(RegExp(r'[^A-Za-z0-9._-]'), '_');
    safeTag = safeTag.replaceAll(RegExp(r'\.{2,}'), '_').replaceAll(RegExp(r'^[._-]+|[._-]+$'), '');
    if (safeTag.isEmpty) safeTag = 'latest';
    if (safeTag.length > 48) safeTag = safeTag.substring(0, 48);
    return 'informationHub-$safeTag$cleanExt';
  }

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

  static String? _pickAssetUrl(Map<String, dynamic> asset, String githubToken) {
    final rawUrl = Platform.isAndroid
        ? (asset['browser_download_url'] as String?) ?? (asset['url'] as String?)
        : (githubToken.trim().isNotEmpty
            ? (asset['url'] as String?) ?? (asset['browser_download_url'] as String?)
            : (asset['browser_download_url'] as String?));
    if (rawUrl == null || rawUrl.trim().isEmpty) return null;
    final parsed = Uri.tryParse(rawUrl.trim());
    return isAllowedDownloadUri(parsed) ? rawUrl.trim() : null;
  }

  static Future<ReleaseInfo> checkLatest({
    required String repoSlug,
    String githubToken = '',
  }) async {
    final slug = repoSlug.trim().replaceAll(RegExp(r'^https://github\.com/'), '').replaceAll(RegExp(r'/+$'), '');
    if (!isValidRepoSlug(slug)) {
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
    String? sha256DownloadUrl;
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
      downloadUrl = _pickAssetUrl(matchedAsset, githubToken);
      assetSize = (matchedAsset['size'] as num?)?.toInt() ?? 0;

      if (assetName.isNotEmpty) {
        final expectedShaName = '$assetName.sha256'.toLowerCase();
        for (final a in assets) {
          if (a is! Map<String, dynamic>) continue;
          final candidate = ((a['name'] as String?) ?? '').toLowerCase();
          if (candidate == expectedShaName) {
            sha256DownloadUrl = _pickAssetUrl(a, githubToken);
            break;
          }
        }
      }
    }

    final rawHtmlUrl = (data['html_url'] as String?)?.trim() ?? '';
    final safeHtmlUrl = isAllowedDownloadUri(Uri.tryParse(rawHtmlUrl))
        ? rawHtmlUrl
        : 'https://github.com/$slug/releases';

    return ReleaseInfo(
      tagName: tag,
      version: normalizeVersion(tag),
      name: (data['name'] as String?)?.isNotEmpty == true ? data['name'] as String : tag,
      bodyMd: (data['body'] as String?) ?? '包含常规体验优化与问题修复。',
      htmlUrl: safeHtmlUrl,
      assetName: assetName,
      assetDownloadUrl: downloadUrl,
      sha256DownloadUrl: sha256DownloadUrl,
      assetSizeBytes: assetSize,
      hasUpdate: isNewer(tag, kAppVersion),
    );
  }

  /// Manually follows redirects while enforcing HTTPS + official GitHub host allowlist
  /// on every hop, and stripping `Authorization` whenever redirecting to another host.
  static Future<http.StreamedResponse> _sendWithValidatedRedirects(
    http.Client client,
    Uri initialUri, {
    String githubToken = '',
  }) async {
    var currentUri = initialUri;
    final initialHost = initialUri.host.toLowerCase();
    final trimmedToken = githubToken.trim();

    for (var hop = 0; hop <= _maxRedirects; hop++) {
      if (!isAllowedDownloadUri(currentUri)) {
        throw HttpException('拒绝不受信任的更新下载源：${currentUri.scheme}://${currentUri.host}');
      }
      final req = http.Request('GET', currentUri)..followRedirects = false;
      req.headers['User-Agent'] = 'informationHub-Client/$kAppVersion';
      if (trimmedToken.isNotEmpty && currentUri.host.toLowerCase() == initialHost) {
        req.headers['Authorization'] = 'Bearer $trimmedToken';
        req.headers['Accept'] = 'application/octet-stream';
      }

      final resp = await client.send(req).timeout(const Duration(seconds: 20));
      final code = resp.statusCode;
      if (code == 301 || code == 302 || code == 303 || code == 307 || code == 308) {
        unawaited(resp.stream.drain<void>().catchError((_) {}));
        final location = resp.headers['location'];
        if (location == null || location.trim().isEmpty) {
          throw HttpException('更新下载重定向缺少目标地址 (HTTP $code)');
        }
        if (hop == _maxRedirects) {
          throw const HttpException('更新下载重定向次数过多');
        }
        currentUri = currentUri.resolve(location.trim());
        continue;
      }
      return resp;
    }
    throw const HttpException('更新下载重定向次数过多');
  }

  static Future<String> _fetchExpectedSha256(
    http.Client client,
    String sha256Url, {
    String githubToken = '',
  }) async {
    final uri = Uri.tryParse(sha256Url.trim());
    if (!isAllowedDownloadUri(uri)) {
      throw const HttpException('拒绝不受信任的校验文件来源');
    }
    final resp = await _sendWithValidatedRedirects(client, uri!, githubToken: githubToken);
    if (resp.statusCode != 200) {
      unawaited(resp.stream.drain<void>().catchError((_) {}));
      throw HttpException('下载校验文件失败：HTTP ${resp.statusCode}');
    }
    final buf = BytesBuilder(copy: false);
    await for (final chunk in resp.stream.timeout(const Duration(seconds: 15))) {
      if (buf.length + chunk.length > _maxSha256FileBytes) {
        throw const HttpException('校验文件体积异常，已中止安装');
      }
      buf.add(chunk);
    }
    final digest = parseSha256Text(utf8.decode(buf.takeBytes(), allowMalformed: true));
    if (digest == null) {
      throw const HttpException('校验文件格式无效，已中止安装');
    }
    return digest;
  }

  /// Downloads the Windows installer into app-private `%LOCALAPPDATA%\informationHub\ota`.
  static Future<String> downloadWindowsInstaller({
    required ReleaseInfo release,
    String githubToken = '',
    required void Function(double progress) onProgress,
  }) async {
    final localAppData = Platform.environment['LOCALAPPDATA']?.trim() ?? '';
    final baseDir = localAppData.isNotEmpty ? localAppData : Directory.systemTemp.path;
    final otaDir = Directory(
      '$baseDir${Platform.pathSeparator}informationHub${Platform.pathSeparator}ota',
    );
    return downloadReleaseAsset(
      release: release,
      destDir: otaDir,
      extension: '.exe',
      missingAssetMessage: '当前版本未找到 Windows .exe 安装包',
      githubToken: githubToken,
      onProgress: onProgress,
    );
  }

  /// Downloads the Android APK into [destDir] (app cache/ota) for FileProvider install.
  static Future<String> downloadAndroidApk({
    required ReleaseInfo release,
    required Directory destDir,
    String githubToken = '',
    required void Function(double progress) onProgress,
  }) async {
    return downloadReleaseAsset(
      release: release,
      destDir: destDir,
      extension: '.apk',
      missingAssetMessage: '当前版本未找到 Android .apk 安装包',
      githubToken: githubToken,
      onProgress: onProgress,
    );
  }

  static Future<String> downloadReleaseAsset({
    required ReleaseInfo release,
    required Directory destDir,
    required String extension,
    required String missingAssetMessage,
    String githubToken = '',
    required void Function(double progress) onProgress,
  }) async {
    final url = release.assetDownloadUrl;
    if (url == null || url.isEmpty) {
      throw HttpException(missingAssetMessage);
    }
    final initialUri = Uri.tryParse(url.trim());
    if (!isAllowedDownloadUri(initialUri)) {
      throw const HttpException('拒绝不受信任的更新下载源');
    }
    if (!destDir.existsSync()) {
      destDir.createSync(recursive: true);
    }
    final fileName = sanitizeLocalFilename(tagName: release.tagName, extension: extension);
    final destPath = '${destDir.path}${Platform.pathSeparator}$fileName';
    final destFile = File(destPath);
    final partFile = File('$destPath.part');

    final client = http.Client();
    IOSink? sink;
    var completed = false;
    try {
      final resp = await _sendWithValidatedRedirects(
        client,
        initialUri!,
        githubToken: githubToken,
      );
      if (resp.statusCode != 200) {
        unawaited(resp.stream.drain<void>().catchError((_) {}));
        throw HttpException('下载失败：HTTP ${resp.statusCode}');
      }
      final total = resp.contentLength ?? release.assetSizeBytes;
      var received = 0;
      final digestSink = _DigestSink();
      final hashInput = sha256.startChunkedConversion(digestSink);
      sink = partFile.openWrite();
      await for (final chunk in resp.stream.timeout(const Duration(seconds: 30))) {
        sink.add(chunk);
        hashInput.add(chunk);
        received += chunk.length;
        if (total > 0) {
          onProgress((received / total).clamp(0.0, 1.0));
        }
      }
      hashInput.close();
      await sink.flush();
      await sink.close();
      sink = null;

      final shaUrl = release.sha256DownloadUrl;
      if (shaUrl != null && shaUrl.trim().isNotEmpty) {
        final expectedHash = await _fetchExpectedSha256(client, shaUrl, githubToken: githubToken);
        final actualHash = digestSink.value?.toString().toLowerCase() ?? '';
        if (actualHash != expectedHash) {
          if (partFile.existsSync()) partFile.deleteSync();
          if (destFile.existsSync()) destFile.deleteSync();
          throw const HttpException('安装包 SHA-256 完整性校验不匹配，已中止并删除文件');
        }
      }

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
