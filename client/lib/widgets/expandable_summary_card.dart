import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import '../core/models.dart';
import '../core/summary_reader.dart';
import '../design/design_tokens.dart';
import '../design/motion_physics.dart';

/// Expandable intelligence summary card (Fluent Expander on Desktop / M3 Tonal Card on Mobile).
/// Supports controlled expand state (for desktop `Space` shortcut) and inline copy feedback.
class ExpandableSummaryCard extends StatefulWidget {
  const ExpandableSummaryCard({
    super.key,
    required this.event,
    required this.expanded,
    required this.onToggleExpanded,
    required this.reducedMotion,
    this.isDesktop = false,
  });

  final IntelEvent event;
  final bool expanded;
  final VoidCallback onToggleExpanded;
  final bool reducedMotion;
  final bool isDesktop;

  @override
  State<ExpandableSummaryCard> createState() => _ExpandableSummaryCardState();
}

class _ExpandableSummaryCardState extends State<ExpandableSummaryCard> {
  bool _copied = false;
  Timer? _copyTimer;

  @override
  void dispose() {
    _copyTimer?.cancel();
    super.dispose();
  }

  Future<void> _copySummary() async {
    final text = widget.event.summary.trim().isNotEmpty
        ? '${widget.event.zhTitle}\n\n${widget.event.summary.trim()}'
        : widget.event.zhTitle;
    await Clipboard.setData(ClipboardData(text: text));
    if (!widget.isDesktop) IntelHaptics.light();
    if (!mounted) return;
    setState(() => _copied = true);
    _copyTimer?.cancel();
    _copyTimer = Timer(const Duration(milliseconds: 1500), () {
      if (mounted) setState(() => _copied = false);
    });
  }

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final raw = widget.event.summary.trim();
    final paragraphs = splitIntoReadableParagraphs(raw);
    final isLong = raw.length > 160 || paragraphs.length > 2;
    final showExpanded = !isLong || widget.expanded;

    final duration = MotionPhysics.resolve(
      widget.isDesktop ? MotionPhysics.winuiExpander : MotionPhysics.m3SheetMorph,
      reducedMotion: widget.reducedMotion,
    );

    return Container(
      width: double.infinity,
      decoration: BoxDecoration(
        color: t.cardBg,
        borderRadius: BorderRadius.circular(widget.isDesktop ? 8 : 20),
        border: widget.isDesktop ? t.cardBorder() : Border.all(color: t.borderSubtle, width: 1),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Padding(
            padding: EdgeInsets.fromLTRB(
              widget.isDesktop ? 14 : 16,
              widget.isDesktop ? 10 : 12,
              widget.isDesktop ? 10 : 12,
              8,
            ),
            child: Row(
              children: [
                Icon(Icons.article_outlined, size: 16, color: t.textSecondary),
                const SizedBox(width: 6),
                Text(
                  '中文情报摘要',
                  style: TextStyle(
                    fontSize: 13,
                    fontWeight: FontWeight.w700,
                    color: t.textPrimary,
                  ),
                ),
                const SizedBox(width: 8),
                if (raw.isNotEmpty)
                  Text(
                    '${raw.length} 字',
                    style: TextStyle(fontSize: 11.5, color: t.textTertiary),
                  ),
                const Spacer(),
                InkWell(
                  borderRadius: BorderRadius.circular(6),
                  onTap: _copySummary,
                  child: Padding(
                    padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 4),
                    child: Row(
                      mainAxisSize: MainAxisSize.min,
                      children: [
                        Icon(
                          _copied ? Icons.check_rounded : Icons.content_copy_rounded,
                          size: 13.5,
                          color: _copied ? t.green : t.textSecondary,
                        ),
                        const SizedBox(width: 4),
                        Text(
                          _copied ? '已复制 ✓' : '复制',
                          style: TextStyle(
                            fontSize: 12,
                            fontWeight: FontWeight.w500,
                            color: _copied ? t.green : t.textSecondary,
                          ),
                        ),
                      ],
                    ),
                  ),
                ),
                if (isLong) ...[
                  const SizedBox(width: 4),
                  InkWell(
                    borderRadius: BorderRadius.circular(6),
                    onTap: widget.onToggleExpanded,
                    child: Padding(
                      padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 4),
                      child: Row(
                        mainAxisSize: MainAxisSize.min,
                        children: [
                          Text(
                            showExpanded ? '收起' : '展开全文',
                            style: TextStyle(
                              fontSize: 12,
                              fontWeight: FontWeight.w600,
                              color: t.accent,
                            ),
                          ),
                          const SizedBox(width: 2),
                          Icon(
                            showExpanded ? Icons.keyboard_arrow_up_rounded : Icons.keyboard_arrow_down_rounded,
                            size: 16,
                            color: t.accent,
                          ),
                        ],
                      ),
                    ),
                  ),
                ],
              ],
            ),
          ),
          Divider(height: 1, thickness: 1, color: t.borderSubtle),
          AnimatedSize(
            duration: duration,
            curve: MotionPhysics.fluentStandard,
            alignment: Alignment.topCenter,
            child: Padding(
              padding: EdgeInsets.all(widget.isDesktop ? 14 : 16),
              child: raw.isEmpty
                  ? Text('暂无补充摘要。', style: TextStyle(fontSize: 13.5, color: t.textTertiary))
                  : showExpanded
                      ? Column(
                          crossAxisAlignment: CrossAxisAlignment.start,
                          children: [
                            for (var i = 0; i < paragraphs.length; i++) ...[
                              SelectableText(
                                paragraphs[i],
                                style: TextStyle(
                                  fontSize: widget.isDesktop ? 14 : 15,
                                  height: widget.isDesktop ? 1.72 : 1.78,
                                  color: t.textPrimary,
                                ),
                              ),
                              if (i < paragraphs.length - 1) const SizedBox(height: 10),
                            ],
                            if (isLong) ...[
                              const SizedBox(height: 12),
                              Align(
                                alignment: Alignment.centerRight,
                                child: TextButton.icon(
                                  onPressed: widget.onToggleExpanded,
                                  icon: const Icon(Icons.keyboard_arrow_up_rounded, size: 16),
                                  label: const Text('收起正文'),
                                  style: TextButton.styleFrom(
                                    visualDensity: VisualDensity.compact,
                                    foregroundColor: t.accent,
                                  ),
                                ),
                              ),
                            ],
                          ],
                        )
                      : Column(
                          crossAxisAlignment: CrossAxisAlignment.start,
                          children: [
                            Text(
                              paragraphs.take(2).join('\n'),
                              maxLines: 3,
                              overflow: TextOverflow.ellipsis,
                              style: TextStyle(
                                fontSize: widget.isDesktop ? 14 : 15,
                                height: widget.isDesktop ? 1.68 : 1.72,
                                color: t.textPrimary,
                              ),
                            ),
                            const SizedBox(height: 10),
                            InkWell(
                              borderRadius: BorderRadius.circular(6),
                              onTap: widget.onToggleExpanded,
                              child: Padding(
                                padding: const EdgeInsets.symmetric(vertical: 4),
                                child: Row(
                                  mainAxisSize: MainAxisSize.min,
                                  children: [
                                    Text(
                                      widget.isDesktop ? '展开全文（空格键 Space）' : '点击展开全文',
                                      style: TextStyle(
                                        fontSize: 12.5,
                                        fontWeight: FontWeight.w600,
                                        color: t.accent,
                                      ),
                                    ),
                                    const SizedBox(width: 4),
                                    Icon(Icons.expand_more_rounded, size: 16, color: t.accent),
                                  ],
                                ),
                              ),
                            ),
                          ],
                        ),
            ),
          ),
        ],
      ),
    );
  }
}
