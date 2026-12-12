import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import '../core/models.dart';
import '../core/summary_reader.dart';
import '../design/design_tokens.dart';
import '../design/motion_physics.dart';

/// Expandable intelligence summary card matching `.article-expander` on Desktop
/// and M3 expandable card on Mobile.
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
  bool _copyHover = false;
  bool _toggleHover = false;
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
    final isLong = raw.length > 150 || paragraphs.length > 2;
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
        boxShadow: widget.isDesktop ? t.cardShadows() : null,
      ),
      clipBehavior: Clip.antiAlias,
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          // Header
          Container(
            padding: EdgeInsets.symmetric(
              horizontal: widget.isDesktop ? 14 : 16,
              vertical: widget.isDesktop ? 9 : 11,
            ),
            decoration: BoxDecoration(
              border: Border(bottom: BorderSide(color: t.borderSubtle)),
            ),
            child: Row(
              children: [
                Text(
                  '正文摘要',
                  style: TextStyle(
                    fontSize: 13,
                    fontWeight: t.wSemiBold,
                    color: t.textPrimary,
                  ),
                ),
                if (raw.isNotEmpty) ...[
                  const SizedBox(width: 8),
                  Text(
                    '${paragraphs.length} 段 · ${raw.length} 字',
                    style: TextStyle(fontSize: 12, color: t.textTertiary),
                  ),
                ],
                const Spacer(),
                MouseRegion(
                  cursor: SystemMouseCursors.click,
                  onEnter: (_) => setState(() => _copyHover = true),
                  onExit: (_) => setState(() => _copyHover = false),
                  child: GestureDetector(
                    onTap: _copySummary,
                    child: Container(
                      height: 26,
                      padding: const EdgeInsets.symmetric(horizontal: 9),
                      decoration: BoxDecoration(
                        color: _copyHover ? t.surfaceSubtleHover : Colors.transparent,
                        borderRadius: BorderRadius.circular(4),
                      ),
                      child: Row(
                        mainAxisSize: MainAxisSize.min,
                        children: [
                          Icon(
                            _copied ? Icons.check_rounded : Icons.content_copy_rounded,
                            size: 13,
                            color: _copied ? t.green : t.textSecondary,
                          ),
                          const SizedBox(width: 5),
                          Text(
                            _copied ? '已复制 ✓' : '复制',
                            style: TextStyle(
                              fontSize: 12,
                              fontWeight: _copied ? FontWeight.w600 : FontWeight.w400,
                              color: _copied ? t.green : t.textSecondary,
                            ),
                          ),
                        ],
                      ),
                    ),
                  ),
                ),
              ],
            ),
          ),

          // Body
          AnimatedSize(
            duration: duration,
            curve: MotionPhysics.fluentStandard,
            alignment: Alignment.topCenter,
            child: Padding(
              padding: EdgeInsets.fromLTRB(
                widget.isDesktop ? 16 : 16,
                widget.isDesktop ? 14 : 16,
                widget.isDesktop ? 16 : 16,
                isLong ? 6 : 14,
              ),
              child: raw.isEmpty
                  ? Text('暂无补充摘要。', style: TextStyle(fontSize: 13.5, color: t.textTertiary))
                  : Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        for (var i = 0; i < (showExpanded ? paragraphs.length : paragraphs.length.clamp(0, 2)); i++) ...[
                          SelectableText(
                            paragraphs[i],
                            style: TextStyle(
                              fontSize: widget.isDesktop ? 14 : 15,
                              height: widget.isDesktop ? 1.75 : 1.78,
                              fontVariations: t.varRegular,
                              color: t.textPrimary,
                            ),
                          ),
                          if (i < (showExpanded ? paragraphs.length : paragraphs.length.clamp(0, 2)) - 1)
                            const SizedBox(height: 10),
                        ],
                      ],
                    ),
            ),
          ),

          // Footer toggle matching `.expander-footer`
          if (isLong)
            Padding(
              padding: const EdgeInsets.fromLTRB(8, 2, 16, 10),
              child: Row(
                children: [
                  MouseRegion(
                    cursor: SystemMouseCursors.click,
                    onEnter: (_) => setState(() => _toggleHover = true),
                    onExit: (_) => setState(() => _toggleHover = false),
                    child: GestureDetector(
                      onTap: widget.onToggleExpanded,
                      child: Container(
                        padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 5),
                        decoration: BoxDecoration(
                          color: _toggleHover ? t.accentSoft : Colors.transparent,
                          borderRadius: BorderRadius.circular(4),
                        ),
                        child: Row(
                          mainAxisSize: MainAxisSize.min,
                          children: [
                            Text(
                              showExpanded ? '收起正文' : '展开全文',
                              style: TextStyle(
                                fontSize: 12.5,
                                fontWeight: FontWeight.w600,
                                color: t.accent,
                              ),
                            ),
                            const SizedBox(width: 4),
                            AnimatedRotation(
                              turns: showExpanded ? 0.5 : 0.0,
                              duration: duration,
                              curve: MotionPhysics.fluentStandard,
                              child: Icon(Icons.keyboard_arrow_down_rounded, size: 16, color: t.accent),
                            ),
                          ],
                        ),
                      ),
                    ),
                  ),
                  const Spacer(),
                  if (widget.isDesktop)
                    Container(
                      padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 2),
                      decoration: BoxDecoration(
                        color: t.surfaceSubtle,
                        borderRadius: BorderRadius.circular(4),
                        border: Border.all(color: t.borderControl),
                      ),
                      child: Text(
                        'Space',
                        style: TextStyle(fontSize: 10.5, color: t.textTertiary, fontFamily: 'Consolas'),
                      ),
                    ),
                ],
              ),
            ),
        ],
      ),
    );
  }
}
