import 'dart:io';

import 'package:flutter/material.dart';
import 'package:url_launcher/url_launcher.dart';

import '../core/markdown_view.dart';
import '../core/updater.dart';
import '../design/design_tokens.dart';
import '../platform/native_notifier.dart';

/// Unified OTA update dialog supporting:
/// - Windows: download Setup .exe -> launch in-place installer (auto-replaces existing install)
/// - Android: in-app download .apk -> launch system installer via FileProvider (with browser fallback)
Future<void> showOtaUpdateDialog(BuildContext context, ReleaseInfo info) async {
  await showDialog<void>(
    context: context,
    barrierDismissible: true,
    builder: (ctx) => _OtaUpdateDialog(info: info),
  );
}

class _OtaUpdateDialog extends StatefulWidget {
  const _OtaUpdateDialog({required this.info});

  final ReleaseInfo info;

  @override
  State<_OtaUpdateDialog> createState() => _OtaUpdateDialogState();
}

class _OtaUpdateDialogState extends State<_OtaUpdateDialog> {
  bool _downloading = false;
  double _progress = 0;
  String? _downloadedPath;
  String? _statusText;
  String? _errorText;

  Future<void> _startDownloadAndInstall() async {
    if (_downloading) return;
    setState(() {
      _downloading = true;
      _progress = 0;
      _errorText = null;
      _statusText = '正在下载 ${widget.info.assetName ?? widget.info.tagName}…';
    });

    try {
      if (Platform.isWindows) {
        final path = await AppUpdater.downloadWindowsInstaller(
          release: widget.info,
          onProgress: (p) {
            if (mounted) setState(() => _progress = p);
          },
        );
        if (!mounted) return;
        setState(() {
          _downloadedPath = path;
          _downloading = false;
          _statusText = '下载完成，正在拉起覆盖安装程序…';
        });
        await Process.start(path, const [], mode: ProcessStartMode.detached);
        if (mounted) Navigator.of(context).pop();
      } else if (Platform.isAndroid) {
        final cachePath = await NativeNotifier.instance.getAndroidOtaCacheDir();
        if (cachePath == null || cachePath.isEmpty) {
          throw const FileSystemException('无法访问应用更新缓存目录');
        }
        final path = await AppUpdater.downloadAndroidApk(
          release: widget.info,
          destDir: Directory(cachePath),
          onProgress: (p) {
            if (mounted) setState(() => _progress = p);
          },
        );
        if (!mounted) return;
        setState(() {
          _downloadedPath = path;
          _downloading = false;
          _statusText = 'APK 下载完成，正在呼起系统安装器…';
        });
        await _triggerAndroidInstall(path);
      } else {
        await _openInBrowser();
      }
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _downloading = false;
        _errorText = '下载失败：$e';
      });
    }
  }

  Future<void> _triggerAndroidInstall(String path) async {
    final res = await NativeNotifier.instance.installAndroidApk(path);
    if (!mounted) return;
    if (res == 'need_permission') {
      setState(() {
        _statusText = '请在系统设置中允许「安装未知应用」权限，返回后点击「继续安装」即可覆盖升级。';
      });
    } else if (res == 'launched') {
      setState(() {
        _statusText = '已呼起系统安装界面，确认后将保留所有配置与登录态原地升级。';
      });
    } else {
      setState(() {
        _errorText = '呼起系统安装器失败，可点击「浏览器下载」手动安装。';
      });
    }
  }

  Future<void> _openInBrowser() async {
    final target = widget.info.assetDownloadUrl ?? widget.info.htmlUrl;
    final uri = Uri.tryParse(target);
    if (uri != null) {
      await launchUrl(uri, mode: LaunchMode.externalApplication);
    }
  }

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final sizeMb = widget.info.assetSizeBytes > 0
        ? '${(widget.info.assetSizeBytes / (1024 * 1024)).toStringAsFixed(1)} MB'
        : '';

    return AlertDialog(
      backgroundColor: t.cardBg,
      shape: RoundedRectangleBorder(
        borderRadius: BorderRadius.circular(t.isDesktop ? 8 : 24),
        side: BorderSide(color: t.borderSubtle),
      ),
      title: Row(
        children: [
          Icon(Icons.system_update_rounded, color: t.accent, size: 20),
          const SizedBox(width: 8),
          Expanded(
            child: Text(
              '发现新版本 ${widget.info.tagName}',
              style: TextStyle(fontSize: 16, fontWeight: FontWeight.w700, color: t.textPrimary),
            ),
          ),
        ],
      ),
      content: SizedBox(
        width: (MediaQuery.sizeOf(context).width - 64).clamp(280.0, 500.0),
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Text(
              '当前版本 v$kAppVersion → 最新版本 ${widget.info.tagName}${sizeMb.isNotEmpty ? ' · $sizeMb' : ''}',
              style: TextStyle(fontSize: 12.5, color: t.textSecondary),
            ),
            const SizedBox(height: 10),
            ConstrainedBox(
              constraints: const BoxConstraints(maxHeight: 220),
              child: Container(
                width: double.infinity,
                padding: const EdgeInsets.all(12),
                decoration: BoxDecoration(
                  color: t.layerBg,
                  borderRadius: BorderRadius.circular(t.isDesktop ? 6 : 14),
                  border: Border.all(color: t.borderSubtle),
                ),
                child: SingleChildScrollView(
                  child: IntelMarkdownView(data: widget.info.bodyMd),
                ),
              ),
            ),
            if (_downloading) ...[
              const SizedBox(height: 12),
              LinearProgressIndicator(
                value: _progress > 0 ? _progress : null,
                borderRadius: BorderRadius.circular(999),
                color: t.accent,
                backgroundColor: t.accentSoft,
              ),
              const SizedBox(height: 6),
              Text(
                '${(_progress * 100).toStringAsFixed(0)}% · ${_statusText ?? ''}',
                style: TextStyle(fontSize: 12, color: t.textSecondary),
              ),
            ],
            if (!_downloading && _statusText != null) ...[
              const SizedBox(height: 10),
              Text(_statusText!, style: TextStyle(fontSize: 12.5, color: t.green)),
            ],
            if (_errorText != null) ...[
              const SizedBox(height: 10),
              Text(_errorText!, style: TextStyle(fontSize: 12.5, color: t.danger)),
            ],
          ],
        ),
      ),
      actions: [
        TextButton(
          onPressed: _downloading ? null : () => Navigator.of(context).pop(),
          child: const Text('稍后'),
        ),
        TextButton(
          onPressed: _downloading ? null : _openInBrowser,
          child: const Text('浏览器下载'),
        ),
        if (_downloadedPath != null && Platform.isAndroid)
          FilledButton.icon(
            onPressed: () => _triggerAndroidInstall(_downloadedPath!),
            icon: const Icon(Icons.install_mobile_rounded, size: 17),
            label: const Text('继续安装'),
          )
        else
          FilledButton.icon(
            onPressed: _downloading || widget.info.assetDownloadUrl == null ? null : _startDownloadAndInstall,
            icon: const Icon(Icons.download_rounded, size: 17),
            label: Text(_downloading ? '下载中…' : '立即覆盖更新'),
          ),
      ],
    );
  }
}
