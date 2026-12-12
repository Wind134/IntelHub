import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import '../core/markdown_view.dart';
import '../core/models.dart';
import '../core/summary_reader.dart';
import '../design/design_tokens.dart';
import '../design/motion_physics.dart';
import '../state/workspace_store.dart';

/// Unified intelligence reader card shared by WinUI Desktop & Material 3 Mobile:
/// - Default mode: clean expandable summary (`摘要`)
/// - Full Article mode: on-demand Readability Markdown + proxied rounded images + lightbox zoom
/// - Foreign articles: one-click AI Simplified Chinese translation (`中文精译`) with bilingual toggle
class ExpandableSummaryCard extends StatefulWidget {
  const ExpandableSummaryCard({
    super.key,
    required this.event,
    required this.expanded,
    required this.onToggleExpanded,
    required this.reducedMotion,
    this.isDesktop = false,
    this.store,
    this.onOpenExternal,
  });

  final IntelEvent event;
  final bool expanded;
  final VoidCallback onToggleExpanded;
  final bool reducedMotion;
  final bool isDesktop;
  final IntelWorkspaceStore? store;
  final VoidCallback? onOpenExternal;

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

  String _currentCopyableText(ArticleReadState? artState) {
    final art = artState?.article;
    if (artState != null && artState.showFullMode && art != null && art.isOk) {
      final body = artState.showTranslated && art.hasTranslation ? art.translatedMd : art.contentMd;
      final heading = art.title.isNotEmpty ? art.title : widget.event.zhTitle;
      return '$heading\n\n$body';
    }
    return widget.event.summary.trim().isNotEmpty
        ? '${widget.event.zhTitle}\n\n${widget.event.summary.trim()}'
        : widget.event.zhTitle;
  }

  Future<void> _copyCurrentText(ArticleReadState? artState) async {
    await Clipboard.setData(ClipboardData(text: _currentCopyableText(artState)));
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
    final store = widget.store;
    final ev = widget.event;
    final artState = store?.articleStateFor(ev.eventCode);
    final art = artState?.article;
    final canFetchFull = store != null && ev.canonicalUrl.trim().isNotEmpty;
    final inFullMode = artState?.showFullMode == true;

    final raw = ev.summary.trim();
    final paragraphs = splitIntoReadableParagraphs(raw);
    final isLong = raw.length > 150 || paragraphs.length > 2;
    final showExpanded = !isLong || widget.expanded;

    final duration = MotionPhysics.resolve(
      widget.isDesktop ? MotionPhysics.winuiExpander : MotionPhysics.m3SheetMorph,
      reducedMotion: widget.reducedMotion,
    );

    final metaLabel = inFullMode && art != null && art.isOk
        ? '${art.charCount} 字${art.images.isNotEmpty ? " · ${art.images.length} 图" : ""}${art.cached ? " · 已缓存" : ""}'
        : (raw.isNotEmpty ? '${paragraphs.length} 段 · ${raw.length} 字' : '');

    return RepaintBoundary(
      child: Container(
        width: double.infinity,
        decoration: BoxDecoration(
          color: t.cardBg,
          borderRadius: BorderRadius.circular(widget.isDesktop ? 8 : 20),
          border: widget.isDesktop ? t.cardBorder() : Border.all(color: t.borderSubtle, width: 1),
        ),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            // Header
            Container(
              padding: EdgeInsets.symmetric(
                horizontal: widget.isDesktop ? 14 : 14,
                vertical: widget.isDesktop ? 8 : 10,
              ),
              decoration: BoxDecoration(
                border: Border(bottom: BorderSide(color: t.borderSubtle)),
              ),
              child: Wrap(
                spacing: 8,
                runSpacing: 6,
                crossAxisAlignment: WrapCrossAlignment.center,
                alignment: WrapAlignment.spaceBetween,
                children: [
                  Row(
                    mainAxisSize: MainAxisSize.min,
                    children: [
                      if (canFetchFull)
                        _ModePillSwitch(
                          inFullMode: inFullMode,
                          loading: artState?.loading == true,
                          onSelectSummary: () => store.toggleArticleViewMode(ev.eventCode, fullMode: false),
                          onSelectFull: () => store.loadEventArticle(ev),
                        )
                      else
                        Text(
                          '正文摘要',
                          style: TextStyle(
                            fontSize: 13,
                            fontWeight: t.wSemiBold,
                            fontVariations: t.varSemiBold,
                            color: t.textPrimary,
                          ),
                        ),
                      if (metaLabel.isNotEmpty) ...[
                        const SizedBox(width: 8),
                        Text(
                          metaLabel,
                          style: TextStyle(fontSize: 11.5, color: t.textTertiary),
                        ),
                      ],
                    ],
                  ),
                  Row(
                    mainAxisSize: MainAxisSize.min,
                    children: [
                      if (inFullMode && art != null && art.isOk) ...[
                        if (art.isForeignLanguage || art.hasTranslation)
                          _ActionChipButton(
                            icon: artState!.translating ? null : Icons.translate_rounded,
                            loading: artState.translating,
                            active: artState.showTranslated && art.hasTranslation,
                            label: artState.translating
                                ? '精译中…'
                                : (artState.showTranslated && art.hasTranslation ? '看原文' : '中文精译'),
                            onTap: artState.translating
                                ? null
                                : () {
                                    if (art.hasTranslation) {
                                      store!.toggleArticleViewMode(
                                        ev.eventCode,
                                        translated: !artState.showTranslated,
                                      );
                                    } else {
                                      store!.translateEventArticle(ev);
                                    }
                                  },
                          ),
                        const SizedBox(width: 4),
                        _ActionChipButton(
                          icon: Icons.refresh_rounded,
                          tooltip: '重新抓取原文',
                          onTap: artState!.loading ? null : () => store!.loadEventArticle(ev, refresh: true),
                        ),
                        const SizedBox(width: 4),
                      ],
                      MouseRegion(
                        cursor: SystemMouseCursors.click,
                        onEnter: (_) => setState(() => _copyHover = true),
                        onExit: (_) => setState(() => _copyHover = false),
                        child: GestureDetector(
                          onTap: () => _copyCurrentText(artState),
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
                                const SizedBox(width: 4),
                                Text(
                                  _copied ? '已复制' : '复制',
                                  style: TextStyle(
                                    fontSize: 12,
                                    fontWeight: _copied ? t.wSemiBold : t.wRegular,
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
                ],
              ),
            ),

            // Body: Full Article Mode OR Summary Mode
            if (inFullMode && store != null && artState != null)
              _buildFullArticleBody(context, t, store, ev, artState, paragraphs)
            else ...[
              AnimatedSize(
                duration: duration,
                curve: MotionPhysics.fluentStandard,
                alignment: Alignment.topCenter,
                child: Padding(
                  padding: EdgeInsets.fromLTRB(
                    16,
                    widget.isDesktop ? 14 : 16,
                    16,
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
                                  fontWeight: t.wRegular,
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
              if (isLong || canFetchFull)
                Padding(
                  padding: const EdgeInsets.fromLTRB(8, 2, 14, 10),
                  child: Row(
                    children: [
                      if (isLong)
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
                                    showExpanded ? '收起摘要' : '展开摘要',
                                    style: TextStyle(
                                      fontSize: 12.5,
                                      fontWeight: t.wSemiBold,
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
                      if (canFetchFull)
                        _ActionChipButton(
                          icon: Icons.article_outlined,
                          active: true,
                          label: art != null && art.isOk ? '阅读原文图文' : '站内拉取原文',
                          onTap: () => store.loadEventArticle(ev),
                        ),
                      if (widget.isDesktop && isLong) ...[
                        const SizedBox(width: 8),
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
                    ],
                  ),
                ),
            ],
          ],
        ),
      ),
    );
  }

  Widget _buildFullArticleBody(
    BuildContext context,
    IntelDesignTokens t,
    IntelWorkspaceStore store,
    IntelEvent ev,
    ArticleReadState artState,
    List<String> fallbackParagraphs,
  ) {
    final art = artState.article;

    if (artState.loading) {
      return Padding(
        padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 22),
        child: Row(
          children: [
            SizedBox(
              width: 16,
              height: 16,
              child: CircularProgressIndicator(strokeWidth: 2, color: t.accent),
            ),
            const SizedBox(width: 10),
            Expanded(
              child: Text(
                '正在从原站提取完整正文与配图并缓存…',
                style: TextStyle(fontSize: 13, color: t.textSecondary),
              ),
            ),
          ],
        ),
      );
    }

    if (art == null || !art.isOk) {
      final errText = artState.error ?? art?.errorMsg ?? '暂无法直接提取该网页全文';
      final isPaywall = art?.isPaywall == true;
      return Padding(
        padding: const EdgeInsets.all(16),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Container(
              padding: const EdgeInsets.all(12),
              decoration: BoxDecoration(
                color: isPaywall ? t.amberSoft : t.surfaceLow,
                borderRadius: BorderRadius.circular(8),
                border: Border.all(color: isPaywall ? t.amber.withValues(alpha: 0.25) : t.borderSubtle),
              ),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Row(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Icon(
                        isPaywall ? Icons.lock_outline_rounded : Icons.info_outline_rounded,
                        size: 16,
                        color: isPaywall ? t.amber : t.textSecondary,
                      ),
                      const SizedBox(width: 8),
                      Expanded(
                        child: Text(
                          errText,
                          style: TextStyle(fontSize: 12.5, height: 1.5, color: t.textPrimary),
                        ),
                      ),
                    ],
                  ),
                  const SizedBox(height: 10),
                  Wrap(
                    spacing: 8,
                    runSpacing: 6,
                    children: [
                      if (!isPaywall)
                        _ActionChipButton(
                          icon: Icons.refresh_rounded,
                          label: '重新尝试',
                          onTap: () => store.loadEventArticle(ev, refresh: true),
                        ),
                      if (widget.onOpenExternal != null)
                        _ActionChipButton(
                          icon: Icons.open_in_new_rounded,
                          active: true,
                          label: '在浏览器中查看原网页',
                          onTap: widget.onOpenExternal,
                        ),
                      _ActionChipButton(
                        icon: Icons.short_text_rounded,
                        label: '切回摘要',
                        onTap: () => store.toggleArticleViewMode(ev.eventCode, fullMode: false),
                      ),
                    ],
                  ),
                ],
              ),
            ),
            if (fallbackParagraphs.isNotEmpty) ...[
              const SizedBox(height: 14),
              for (var i = 0; i < fallbackParagraphs.length; i++) ...[
                SelectableText(
                  fallbackParagraphs[i],
                  style: TextStyle(
                    fontSize: widget.isDesktop ? 14 : 15,
                    height: 1.75,
                    fontWeight: t.wRegular,
                    fontVariations: t.varRegular,
                    color: t.textPrimary,
                  ),
                ),
                if (i < fallbackParagraphs.length - 1) const SizedBox(height: 10),
              ],
            ],
          ],
        ),
      );
    }

    final showingTranslated = artState.showTranslated && art.hasTranslation;
    final activeMarkdown = showingTranslated ? art.translatedMd : art.contentMd;
    final metaParts = <String>[
      if (art.siteName.isNotEmpty) art.siteName,
      if (art.byline.isNotEmpty) '作者：${art.byline}',
      if (showingTranslated) 'AI 简体中文精译',
      if (!showingTranslated && art.isForeignLanguage) '英文原版',
    ];

    return Padding(
      padding: const EdgeInsets.fromLTRB(16, 12, 16, 16),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          if (metaParts.isNotEmpty || artState.translating) ...[
            Row(
              children: [
                if (metaParts.isNotEmpty)
                  Expanded(
                    child: Text(
                      metaParts.join(' · '),
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: TextStyle(fontSize: 12, color: t.textTertiary),
                    ),
                  ),
                if (store.articleNoImageMode && art.images.isNotEmpty)
                  Text(
                    '无图省流中',
                    style: TextStyle(fontSize: 11, color: t.accent),
                  ),
              ],
            ),
            const SizedBox(height: 10),
          ],
          IntelMarkdownView(
            data: activeMarkdown,
            baseUrl: store.api.baseUrl,
            showImages: !store.articleNoImageMode,
          ),
        ],
      ),
    );
  }
}

class _ModePillSwitch extends StatelessWidget {
  const _ModePillSwitch({
    required this.inFullMode,
    required this.loading,
    required this.onSelectSummary,
    required this.onSelectFull,
  });

  final bool inFullMode;
  final bool loading;
  final VoidCallback onSelectSummary;
  final VoidCallback onSelectFull;

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    return Container(
      padding: const EdgeInsets.all(2),
      decoration: BoxDecoration(
        color: t.surfaceLow,
        borderRadius: BorderRadius.circular(6),
        border: Border.all(color: t.borderSubtle),
      ),
      child: Row(
        mainAxisSize: MainAxisSize.min,
        children: [
          _pill(t, label: '正文摘要', selected: !inFullMode, loading: false, onTap: onSelectSummary),
          _pill(t, label: '原文全文', selected: inFullMode, loading: loading, onTap: onSelectFull),
        ],
      ),
    );
  }

  Widget _pill(
    IntelDesignTokens t, {
    required String label,
    required bool selected,
    required bool loading,
    required VoidCallback onTap,
  }) {
    return MouseRegion(
      cursor: SystemMouseCursors.click,
      child: GestureDetector(
        onTap: onTap,
        child: Container(
          padding: const EdgeInsets.symmetric(horizontal: 9, vertical: 3.5),
          decoration: BoxDecoration(
            color: selected ? t.cardBg : Colors.transparent,
            borderRadius: BorderRadius.circular(4),
            border: Border.all(color: selected ? t.borderSubtle : Colors.transparent),
          ),
          child: Row(
            mainAxisSize: MainAxisSize.min,
            children: [
              if (loading) ...[
                SizedBox(
                  width: 10,
                  height: 10,
                  child: CircularProgressIndicator(strokeWidth: 1.6, color: t.accent),
                ),
                const SizedBox(width: 5),
              ],
              Text(
                label,
                style: TextStyle(
                  fontSize: 12,
                  fontWeight: selected ? t.wSemiBold : t.wRegular,
                  fontVariations: selected ? t.varSemiBold : t.varRegular,
                  color: selected ? t.accent : t.textSecondary,
                ),
              ),
            ],
          ),
        ),
      ),
    );
  }
}

class _ActionChipButton extends StatefulWidget {
  const _ActionChipButton({
    this.icon,
    this.label,
    this.tooltip,
    this.active = false,
    this.loading = false,
    required this.onTap,
  });

  final IconData? icon;
  final String? label;
  final String? tooltip;
  final bool active;
  final bool loading;
  final VoidCallback? onTap;

  @override
  State<_ActionChipButton> createState() => _ActionChipButtonState();
}

class _ActionChipButtonState extends State<_ActionChipButton> {
  bool _hovered = false;

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final disabled = widget.onTap == null;
    final bg = widget.active
        ? t.accentSoft
        : (_hovered && !disabled ? t.surfaceSubtleHover : Colors.transparent);
    final fg = widget.active ? t.accent : (disabled ? t.textTertiary : t.textSecondary);

    Widget btn = MouseRegion(
      cursor: disabled ? SystemMouseCursors.basic : SystemMouseCursors.click,
      onEnter: (_) => setState(() => _hovered = true),
      onExit: (_) => setState(() => _hovered = false),
      child: GestureDetector(
        onTap: widget.onTap,
        child: Container(
          height: 26,
          padding: EdgeInsets.symmetric(horizontal: widget.label != null ? 9 : 6),
          decoration: BoxDecoration(
            color: bg,
            borderRadius: BorderRadius.circular(4),
            border: widget.active ? Border.all(color: t.infoBarBorder) : null,
          ),
          child: Row(
            mainAxisSize: MainAxisSize.min,
            children: [
              if (widget.loading)
                SizedBox(
                  width: 11,
                  height: 11,
                  child: CircularProgressIndicator(strokeWidth: 1.6, color: t.accent),
                )
              else if (widget.icon != null)
                Icon(widget.icon, size: 13.5, color: fg),
              if ((widget.icon != null || widget.loading) && widget.label != null) const SizedBox(width: 4),
              if (widget.label != null)
                Text(
                  widget.label!,
                  style: TextStyle(
                    fontSize: 12,
                    fontWeight: widget.active ? t.wSemiBold : t.wMedium,
                    color: fg,
                  ),
                ),
            ],
          ),
        ),
      ),
    );

    if (widget.tooltip != null) {
      btn = Tooltip(message: widget.tooltip!, child: btn);
    }
    return btn;
  }
}
