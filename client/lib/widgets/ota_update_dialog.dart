import 'dart:io';

import 'package:flutter/material.dart';
import 'package:url_launcher/url_launcher.dart';

import '../core/markdown_view.dart';
import '../core/updater.dart';
import '../desktop/winui_controls.dart';
import '../design/design_tokens.dart';
import '../platform/native_notifier.dart';

/// Platform-native OTA update UI:
/// - Windows: WinUI 3 ContentDialog with WinButton actions
/// - Android: Material 3 rounded floating bottom sheet with M3 buttons
Future<void> showOtaUpdateDialog(BuildContext context, ReleaseInfo info) async {
  final isDesktop = context.intelTokens.isDesktop;
  if (isDesktop) {
    await showDialog<void>(
      context: context,
      barrierColor: Colors.black.withValues(alpha: 0.32),
      barrierDismissible: true,
      builder: (_) => _OtaUpdateDialog(info: info, isDesktop: true),
    );
    return;
  }
  await showModalBottomSheet<void>(
    context: context,
    isScrollControlled: true,
    backgroundColor: Colors.transparent,
    barrierColor: Colors.black.withValues(alpha: 0.36),
    builder: (_) => _OtaUpdateDialog(info: info, isDesktop: false),
  );
}

class _OtaUpdateDialog extends StatefulWidget {
  const _OtaUpdateDialog({required this.info, required this.isDesktop});

  final ReleaseInfo info;
  final bool isDesktop;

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

    final bodyContent = Column(
      mainAxisSize: MainAxisSize.min,
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text(
          '当前版本 v$kAppVersion → 最新版本 ${widget.info.tagName}${sizeMb.isNotEmpty ? ' · $sizeMb' : ''}',
          style: TextStyle(fontSize: 12.5, color: t.textSecondary),
        ),
        const SizedBox(height: 10),
        ConstrainedBox(
          constraints: const BoxConstraints(maxHeight: 230),
          child: Container(
            width: double.infinity,
            padding: const EdgeInsets.all(12),
            decoration: BoxDecoration(
              color: widget.isDesktop ? t.surfaceLow : t.surfaceLow,
              borderRadius: BorderRadius.circular(widget.isDesktop ? 6 : 14),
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
    );

    if (widget.isDesktop) {
      return Dialog(
        backgroundColor: Colors.transparent,
        elevation: 0,
        child: ConstrainedBox(
          constraints: const BoxConstraints(maxWidth: 500),
          child: Container(
            decoration: BoxDecoration(
              color: t.layerBg,
              borderRadius: BorderRadius.circular(8),
              border: Border.all(color: t.borderControl),
            ),
            clipBehavior: Clip.antiAlias,
            child: Column(
              mainAxisSize: MainAxisSize.min,
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                Padding(
                  padding: const EdgeInsets.fromLTRB(20, 16, 20, 16),
                  child: Column(
                    mainAxisSize: MainAxisSize.min,
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Row(
                        children: [
                          Icon(Icons.system_update_rounded, color: t.accent, size: 18),
                          const SizedBox(width: 8),
                          Expanded(
                            child: Text(
                              '发现新版本 ${widget.info.tagName}',
                              style: TextStyle(
                                fontSize: 16,
                                fontWeight: t.wSemiBold,
                                fontVariations: t.varSemiBold,
                                color: t.textPrimary,
                              ),
                            ),
                          ),
                        ],
                      ),
                      const SizedBox(height: 10),
                      bodyContent,
                    ],
                  ),
                ),
                Container(
                  padding: const EdgeInsets.symmetric(horizontal: 20, vertical: 12),
                  decoration: BoxDecoration(
                    color: t.micaBg,
                    border: Border(top: BorderSide(color: t.borderSubtle)),
                  ),
                  child: Row(
                    mainAxisAlignment: MainAxisAlignment.end,
                    children: [
                      WinButton(
                        label: '稍后',
                        onPressed: _downloading ? null : () => Navigator.of(context).pop(),
                      ),
                      const SizedBox(width: 8),
                      WinButton(
                        label: '浏览器下载',
                        onPressed: _downloading ? null : _openInBrowser,
                      ),
                      const SizedBox(width: 8),
                      WinButton(
                        variant: WinButtonVariant.accent,
                        icon: Icons.download_rounded,
                        label: _downloading ? '下载中…' : '立即覆盖更新',
                        onPressed: _downloading || widget.info.assetDownloadUrl == null
                            ? null
                            : _startDownloadAndInstall,
                      ),
                    ],
                  ),
                ),
              ],
            ),
          ),
        ),
      );
    }

    // Android Material 3 Expressive rounded floating bottom sheet
    return SafeArea(
      top: false,
      child: Container(
        margin: const EdgeInsets.fromLTRB(10, 0, 10, 10),
        padding: const EdgeInsets.fromLTRB(18, 10, 18, 16),
        decoration: BoxDecoration(
          color: t.cardBg,
          borderRadius: BorderRadius.circular(24),
          border: Border.all(color: t.borderSubtle),
        ),
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Center(
              child: Container(
                width: 36,
                height: 4,
                margin: const EdgeInsets.only(bottom: 12),
                decoration: BoxDecoration(
                  color: t.borderStrong,
                  borderRadius: BorderRadius.circular(99),
                ),
              ),
            ),
            Row(
              children: [
                Icon(Icons.system_update_rounded, color: t.accent, size: 20),
                const SizedBox(width: 8),
                Expanded(
                  child: Text(
                    '发现新版本 ${widget.info.tagName}',
                    style: TextStyle(fontSize: 16.5, fontWeight: FontWeight.w700, color: t.textPrimary),
                  ),
                ),
                IconButton(
                  visualDensity: VisualDensity.compact,
                  icon: Icon(Icons.close_rounded, size: 20, color: t.textSecondary),
                  onPressed: _downloading ? null : () => Navigator.of(context).pop(),
                ),
              ],
            ),
            const SizedBox(height: 6),
            bodyContent,
            const SizedBox(height: 14),
            Row(
              children: [
                OutlinedButton(
                  onPressed: _downloading ? null : _openInBrowser,
                  child: const Text('浏览器下载'),
                ),
                const SizedBox(width: 10),
                Expanded(
                  child: _downloadedPath != null && Platform.isAndroid
                      ? FilledButton.icon(
                          onPressed: () => _triggerAndroidInstall(_downloadedPath!),
                          icon: const Icon(Icons.install_mobile_rounded, size: 17),
                          label: const Text('继续安装'),
                        )
                      : FilledButton.icon(
                          onPressed: _downloading || widget.info.assetDownloadUrl == null
                              ? null
                              : _startDownloadAndInstall,
                          icon: const Icon(Icons.download_rounded, size: 17),
                          label: Text(_downloading ? '下载中…' : '立即覆盖更新'),
                        ),
                ),
              ],
            ),
          ],
        ),
      ),
    );
  }
}
