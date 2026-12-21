import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import '../core/api_client.dart';
import '../core/diag_reporter.dart';
import '../desktop/winui_controls.dart';
import '../design/design_tokens.dart';

/// Shared 24-hour diagnostic summary & Markdown export card for desktop and mobile settings.
class DiagSummaryCard extends StatefulWidget {
  const DiagSummaryCard({
    super.key,
    required this.api,
    required this.isDesktop,
    required this.onShowToast,
    this.initialSummary,
  });

  final IntelApiClient api;
  final bool isDesktop;
  final void Function(String message) onShowToast;
  final DiagSummaryPayload? initialSummary;

  @override
  State<DiagSummaryCard> createState() => _DiagSummaryCardState();
}

class _DiagSummaryCardState extends State<DiagSummaryCard> {
  DiagSummaryPayload? _summary;
  bool _loading = false;
  bool _copying = false;
  String? _error;

  @override
  void initState() {
    super.initState();
    _summary = widget.initialSummary;
    if (_summary == null) {
      unawaited(_refresh());
    }
  }

  Future<void> _refresh() async {
    if (_loading) return;
    setState(() {
      _loading = true;
      _error = null;
    });
    try {
      final sum = await widget.api.fetchDiagSummary(hours: 24);
      if (!mounted) return;
      setState(() => _summary = sum);
    } catch (e) {
      if (!mounted) return;
      setState(() => _error = '读取诊断摘要失败：$e');
    } finally {
      if (mounted) {
        setState(() => _loading = false);
      }
    }
  }

  Future<void> _copyMarkdown() async {
    if (_copying) return;
    setState(() => _copying = true);
    try {
      final md = await widget.api.fetchDiagSummaryMarkdown(hours: 24);
      await Clipboard.setData(ClipboardData(text: md));
      widget.onShowToast('已复制 24h Markdown 诊断报告到剪贴板');
    } catch (e) {
      widget.onShowToast('导出诊断报告失败：$e');
    } finally {
      if (mounted) {
        setState(() => _copying = false);
      }
    }
  }

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final sum = _summary;
    final topGroups = sum?.groups.take(5).toList() ?? const <DiagGroupSummary>[];

    return Container(
      padding: EdgeInsets.all(widget.isDesktop ? 16 : 14),
      decoration: BoxDecoration(
        color: t.cardBg,
        borderRadius: BorderRadius.circular(widget.isDesktop ? 8 : 14),
        border: widget.isDesktop ? t.cardBorder() : Border.all(color: t.borderSubtle),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Icon(Icons.monitor_heart_outlined, size: 17, color: t.accent),
              const SizedBox(width: 7),
              Expanded(
                child: Text(
                  '运行诊断与异常日志（24h）',
                  style: TextStyle(
                    fontSize: widget.isDesktop ? 13.5 : 14,
                    fontWeight: t.wSemiBold,
                    color: t.textPrimary,
                  ),
                ),
              ),
              if (_loading)
                const SizedBox(
                  width: 14,
                  height: 14,
                  child: CircularProgressIndicator(strokeWidth: 2),
                ),
            ],
          ),
          const SizedBox(height: 6),
          Text(
            '聚合服务端与双端客户端的结构化降级/异常（已强制脱敏，按天轮转保留 7 天）。',
            style: TextStyle(fontSize: 12, color: t.textSecondary, height: 1.4),
          ),
          const SizedBox(height: 10),
          if (_error != null)
            Text(_error!, style: TextStyle(fontSize: 12, color: t.danger))
          else if (sum != null) ...[
            Wrap(
              spacing: 8,
              runSpacing: 6,
              children: [
                _statBadge(
                  label: 'ERROR ${sum.errorCount}',
                  color: sum.errorCount > 0 ? t.danger : t.textSecondary,
                  bg: (sum.errorCount > 0 ? t.danger : t.textSecondary).withValues(alpha: 0.12),
                ),
                _statBadge(
                  label: 'WARN ${sum.warnCount}',
                  color: sum.warnCount > 0 ? t.amber : t.textSecondary,
                  bg: (sum.warnCount > 0 ? t.amber : t.textSecondary).withValues(alpha: 0.12),
                ),
                _statBadge(
                  label: '共 ${sum.groups.length} 类',
                  color: t.textSecondary,
                  bg: t.surfaceSubtle,
                ),
              ],
            ),
            const SizedBox(height: 10),
            if (topGroups.isEmpty)
              Text(
                '过去 24 小时未记录到异常或降级事件。',
                style: TextStyle(fontSize: 12, color: t.green),
              )
            else
              Column(
                children: [
                  for (final g in topGroups)
                    Padding(
                      padding: const EdgeInsets.only(bottom: 6),
                      child: Row(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          Container(
                            width: 6,
                            height: 6,
                            margin: const EdgeInsets.only(top: 6, right: 8),
                            decoration: BoxDecoration(
                              shape: BoxShape.circle,
                              color: g.level == 'ERROR' ? t.danger : t.amber,
                            ),
                          ),
                          Expanded(
                            child: Text(
                              '${g.source} · ${g.module} · ${g.code}',
                              style: TextStyle(
                                fontSize: 12,
                                fontWeight: t.wMedium,
                                color: t.textPrimary,
                              ),
                              maxLines: 2,
                              overflow: TextOverflow.ellipsis,
                            ),
                          ),
                          const SizedBox(width: 8),
                          Text(
                            '${g.count} 次',
                            style: TextStyle(
                              fontSize: 11.5,
                              color: t.textSecondary,
                              fontWeight: t.wMedium,
                            ),
                          ),
                        ],
                      ),
                    ),
                ],
              ),
          ] else
            Text(
              '正在读取 24h 异常诊断摘要…',
              style: TextStyle(fontSize: 12, color: t.textSecondary),
            ),
          const SizedBox(height: 10),
          Wrap(
            spacing: 8,
            runSpacing: 8,
            children: [
              if (widget.isDesktop) ...[
                WinButton(
                  variant: WinButtonVariant.standard,
                  height: 30,
                  icon: Icons.refresh_rounded,
                  label: '刷新',
                  onPressed: _loading ? null : _refresh,
                ),
                WinButton(
                  variant: WinButtonVariant.accent,
                  height: 30,
                  icon: Icons.copy_all_rounded,
                  label: _copying ? '导出中…' : '复制 24h Markdown 诊断报告',
                  onPressed: _copying ? null : _copyMarkdown,
                ),
              ] else ...[
                OutlinedButton.icon(
                  onPressed: _loading ? null : _refresh,
                  icon: const Icon(Icons.refresh_rounded, size: 16),
                  label: const Text('刷新'),
                ),
                FilledButton.tonalIcon(
                  onPressed: _copying ? null : _copyMarkdown,
                  icon: const Icon(Icons.copy_all_rounded, size: 16),
                  label: Text(_copying ? '导出中…' : '复制 24h Markdown 报告'),
                ),
              ],
            ],
          ),
        ],
      ),
    );
  }

  Widget _statBadge({required String label, required Color color, required Color bg}) {
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 3),
      decoration: BoxDecoration(
        color: bg,
        borderRadius: BorderRadius.circular(5),
      ),
      child: Text(
        label,
        style: TextStyle(fontSize: 11.5, fontWeight: FontWeight.w600, color: color),
      ),
    );
  }
}
