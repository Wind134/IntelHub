import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:url_launcher/url_launcher.dart';

import '../core/fluid_motion.dart';
import '../core/models.dart';
import '../design/design_tokens.dart';
import '../design/motion_physics.dart';
import '../state/workspace_store.dart';
import '../widgets/ai_thread_panel.dart';
import '../widgets/expandable_summary_card.dart';
import '../widgets/score_tier_badge.dart';
import '../widgets/structured_impact_card.dart';

/// WinUI 3 Desktop Detail Pane with:
/// - 0ms instant content switch
/// - Click-to-copy EventCode chip
/// - StructuredImpactCard + ExpandableSummaryCard + Entity chips + Related events
/// - In-pane stacked Entity Timeline Drill-Down (preserving exact scroll offset on Esc/Back)
/// - Compact 56px docked AI bar with Fluent 2px bottom accent focus underline -> expandable AiDrawer
class WinUIDetailPane extends StatefulWidget {
  const WinUIDetailPane({
    super.key,
    required this.store,
    required this.aiDrawerOpen,
    required this.onAiDrawerChanged,
    required this.aiInputFocusNode,
    required this.onToggleBookmark,
    required this.onOpenSource,
    required this.onShowToast,
  });

  final IntelWorkspaceStore store;
  final bool aiDrawerOpen;
  final ValueChanged<bool> onAiDrawerChanged;
  final FocusNode aiInputFocusNode;
  final ValueChanged<IntelEvent> onToggleBookmark;
  final ValueChanged<IntelEvent> onOpenSource;
  final void Function(String message, {String? actionLabel, VoidCallback? onAction}) onShowToast;

  @override
  State<WinUIDetailPane> createState() => _WinUIDetailPaneState();
}

class _WinUIDetailPaneState extends State<WinUIDetailPane> {
  final ScrollController _detailScrollCtrl = ScrollController();
  final ScrollController _aiScrollCtrl = ScrollController();
  final TextEditingController _aiCtrl = TextEditingController();

  String? _boundEventCode;
  bool _codeCopied = false;
  Timer? _codeCopyTimer;
  bool _inputFocused = false;

  @override
  void initState() {
    super.initState();
    widget.aiInputFocusNode.addListener(_onAiFocusChange);
    _syncDraftForCurrentEvent();
  }

  @override
  void didUpdateWidget(covariant WinUIDetailPane oldWidget) {
    super.didUpdateWidget(oldWidget);
    final curCode = widget.store.selectedEvent?.eventCode;
    if (curCode != _boundEventCode) {
      _syncDraftForCurrentEvent();
      if (_detailScrollCtrl.hasClients) {
        _detailScrollCtrl.jumpTo(0);
      }
    }
  }

  @override
  void dispose() {
    widget.aiInputFocusNode.removeListener(_onAiFocusChange);
    _codeCopyTimer?.cancel();
    _detailScrollCtrl.dispose();
    _aiScrollCtrl.dispose();
    _aiCtrl.dispose();
    super.dispose();
  }

  void _onAiFocusChange() {
    final focused = widget.aiInputFocusNode.hasFocus;
    if (_inputFocused != focused) {
      setState(() => _inputFocused = focused);
    }
    if (focused && !widget.aiDrawerOpen) {
      widget.onAiDrawerChanged(true);
    }
  }

  void _syncDraftForCurrentEvent() {
    final code = widget.store.selectedEvent?.eventCode;
    _boundEventCode = code;
    final draft = code != null ? widget.store.sessionFor(code).draft : '';
    if (_aiCtrl.text != draft) {
      _aiCtrl.value = TextEditingValue(
        text: draft,
        selection: TextSelection.collapsed(offset: draft.length),
      );
    }
  }

  Future<void> _copyCode(String code) async {
    await Clipboard.setData(ClipboardData(text: '#$code'));
    if (!mounted) return;
    setState(() => _codeCopied = true);
    _codeCopyTimer?.cancel();
    _codeCopyTimer = Timer(const Duration(milliseconds: 1500), () {
      if (mounted) setState(() => _codeCopied = false);
    });
  }

  void _submitAi(IntelEvent ev, [String? overrideQuestion]) {
    final q = (overrideQuestion ?? _aiCtrl.text).trim();
    if (q.isEmpty) return;
    if (!widget.aiDrawerOpen) widget.onAiDrawerChanged(true);
    _aiCtrl.clear();
    widget.store.updateAiDraft(ev.eventCode, '');
    widget.store.askEventAI(ev, q);
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (_aiScrollCtrl.hasClients) {
        _aiScrollCtrl.animateTo(
          _aiScrollCtrl.position.maxScrollExtent,
          duration: const Duration(milliseconds: 200),
          curve: Curves.easeOutCubic,
        );
      }
    });
  }

  void _popDrillAndRestore() {
    final popped = widget.store.popDrillDown();
    if (popped != null) {
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (_detailScrollCtrl.hasClients) {
          final target = popped.savedScrollOffset.clamp(0.0, _detailScrollCtrl.position.maxScrollExtent);
          _detailScrollCtrl.jumpTo(target);
        }
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final store = widget.store;
    final ev = store.selectedEvent;

    return Container(
      decoration: BoxDecoration(
        color: t.layerBg,
        borderRadius: BorderRadius.circular(8),
        border: Border.all(color: t.borderSubtle, width: 1),
      ),
      clipBehavior: Clip.antiAlias,
      child: ev == null
          ? Center(
              child: Column(
                mainAxisSize: MainAxisSize.min,
                children: [
                  Icon(Icons.article_outlined, size: 36, color: t.textTertiary),
                  const SizedBox(height: 10),
                  Text('从左侧选择一条情报以查看深度研判', style: TextStyle(fontSize: 13.5, color: t.textSecondary)),
                ],
              ),
            )
          : Stack(
              children: [
                Column(
                  children: [
                    // Main Detail Content (0ms switch)
                    Expanded(
                      child: FluidScrollArea(
                        controller: _detailScrollCtrl,
                        child: ListView(
                          controller: _detailScrollCtrl,
                          padding: const EdgeInsets.fromLTRB(24, 18, 24, 24),
                          children: [
                            _buildHeaderRow(ev, t),
                            const SizedBox(height: 12),
                            SelectableText(
                              ev.zhTitle,
                              style: TextStyle(
                                fontSize: 20,
                                fontWeight: FontWeight.w700,
                                height: 1.38,
                                color: t.textPrimary,
                              ),
                            ),
                            if (ev.rawTitle.isNotEmpty && ev.rawTitle != ev.zhTitle) ...[
                              const SizedBox(height: 5),
                              SelectableText(
                                ev.rawTitle,
                                style: TextStyle(fontSize: 12.5, height: 1.45, color: t.textTertiary),
                              ),
                            ],
                            const SizedBox(height: 16),
                            StructuredImpactCard(event: ev, isDesktop: true),
                            const SizedBox(height: 14),
                            ExpandableSummaryCard(
                              event: ev,
                              expanded: store.isSummaryExpanded(ev.id),
                              onToggleExpanded: () => store.toggleSummaryExpanded(ev.id),
                              reducedMotion: store.reducedMotion,
                              isDesktop: true,
                            ),
                            if (ev.entities.isNotEmpty) ...[
                              const SizedBox(height: 16),
                              _buildEntitiesSection(ev, t),
                            ],
                            if (store.selectedRelated.isNotEmpty) ...[
                              const SizedBox(height: 16),
                              _buildRelatedSection(store.selectedRelated, t),
                            ],
                          ],
                        ),
                      ),
                    ),

                    // Expandable WinUI AiDrawer + Compact 56px Docked Bar
                    _buildAiDockAndDrawer(ev, store.sessionFor(ev.eventCode), t),
                  ],
                ),

                // Stacked In-Pane Entity Timeline Drill-Down Overlay
                if (store.drillStack.isNotEmpty)
                  Positioned.fill(
                    child: _EntityDrillDownOverlay(
                      entry: store.drillStack.last,
                      reducedMotion: store.reducedMotion,
                      onBack: _popDrillAndRestore,
                      onSelectTimelineEvent: (target) {
                        store.clearDrillDown();
                        store.selectEvent(target);
                      },
                    ),
                  ),
              ],
            ),
    );
  }

  Widget _buildHeaderRow(IntelEvent ev, IntelDesignTokens t) {
    return Row(
      children: [
        ScoreTierBadge(score: ev.score),
        const SizedBox(width: 8),
        CategoryTagChip(label: ev.categoryLabel),
        if (ev.sourceName.isNotEmpty) ...[
          const SizedBox(width: 8),
          Flexible(
            child: Text(
              ev.sourceName,
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              style: TextStyle(fontSize: 12.5, color: t.textSecondary),
            ),
          ),
        ],
        const SizedBox(width: 8),
        InkWell(
          borderRadius: BorderRadius.circular(4),
          onTap: () => _copyCode(ev.eventCode),
          child: Container(
            padding: const EdgeInsets.symmetric(horizontal: 7, vertical: 2),
            decoration: BoxDecoration(
              color: _codeCopied ? t.greenSoft : t.chipBg,
              borderRadius: BorderRadius.circular(4),
              border: Border.all(color: _codeCopied ? t.green.withValues(alpha: 0.3) : t.borderSubtle),
            ),
            child: Text(
              _codeCopied ? '已复制 ✓' : '#${ev.eventCode}',
              style: TextStyle(
                fontSize: 11.5,
                fontFamily: 'Consolas',
                color: _codeCopied ? t.green : t.textSecondary,
              ),
            ),
          ),
        ),
        const SizedBox(width: 8),
        Text(
          formatExactTime(ev.publishedAt),
          style: TextStyle(fontSize: 12, color: t.textTertiary),
        ),
        const Spacer(),
        Tooltip(
          message: ev.isBookmarked ? '取消收藏 (B)' : '收藏情报 (B)',
          child: OutlinedButton.icon(
            onPressed: () => widget.onToggleBookmark(ev),
            icon: Icon(
              ev.isBookmarked ? Icons.bookmark_rounded : Icons.bookmark_border_rounded,
              size: 15,
              color: ev.isBookmarked ? t.amber : t.textSecondary,
            ),
            label: Text(
              ev.isBookmarked ? '已收藏' : '收藏',
              style: TextStyle(fontSize: 12.5, color: ev.isBookmarked ? t.amber : t.textPrimary),
            ),
            style: OutlinedButton.styleFrom(
              visualDensity: VisualDensity.compact,
              side: BorderSide(color: ev.isBookmarked ? t.amber.withValues(alpha: 0.5) : t.borderSubtle),
              shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(6)),
              padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 6),
            ),
          ),
        ),
        const SizedBox(width: 6),
        Tooltip(
          message: '查看原文链接 (O)',
          child: OutlinedButton.icon(
            onPressed: () => widget.onOpenSource(ev),
            icon: Icon(Icons.open_in_new_rounded, size: 14.5, color: t.textSecondary),
            label: Text('原文', style: TextStyle(fontSize: 12.5, color: t.textPrimary)),
            style: OutlinedButton.styleFrom(
              visualDensity: VisualDensity.compact,
              side: BorderSide(color: t.borderSubtle),
              shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(6)),
              padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 6),
            ),
          ),
        ),
      ],
    );
  }

  Widget _buildEntitiesSection(IntelEvent ev, IntelDesignTokens t) {
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Row(
          children: [
            Icon(Icons.hub_outlined, size: 15, color: t.textSecondary),
            const SizedBox(width: 6),
            Text(
              '涉及核心实体（点击查看时间线）',
              style: TextStyle(fontSize: 12.5, fontWeight: FontWeight.w600, color: t.textSecondary),
            ),
          ],
        ),
        const SizedBox(height: 8),
        Wrap(
          spacing: 6,
          runSpacing: 6,
          children: [
            for (final entity in ev.entities)
              ActionChip(
                label: Text(entity, style: TextStyle(fontSize: 12.5, color: t.textPrimary)),
                avatar: Icon(Icons.timeline_rounded, size: 14, color: t.accent),
                backgroundColor: t.cardBg,
                side: BorderSide(color: t.borderSubtle),
                shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(6)),
                visualDensity: VisualDensity.compact,
                onPressed: () {
                  final offset = _detailScrollCtrl.hasClients ? _detailScrollCtrl.offset : 0.0;
                  widget.store.openEntityDrillDown(
                    entity,
                    parentEvent: ev,
                    savedScrollOffset: offset,
                  );
                },
              ),
          ],
        ),
      ],
    );
  }

  Widget _buildRelatedSection(List<IntelEvent> related, IntelDesignTokens t) {
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Row(
          children: [
            Icon(Icons.link_rounded, size: 15, color: t.textSecondary),
            const SizedBox(width: 6),
            Text(
              '关联脉络情报',
              style: TextStyle(fontSize: 12.5, fontWeight: FontWeight.w600, color: t.textSecondary),
            ),
          ],
        ),
        const SizedBox(height: 8),
        for (final rel in related.take(5))
          Padding(
            padding: const EdgeInsets.only(bottom: 6),
            child: Material(
              color: t.cardBg,
              borderRadius: BorderRadius.circular(6),
              child: InkWell(
                borderRadius: BorderRadius.circular(6),
                hoverColor: t.hoverBg,
                onTap: () => widget.store.selectEvent(rel),
                child: Container(
                  padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 9),
                  decoration: BoxDecoration(
                    borderRadius: BorderRadius.circular(6),
                    border: Border.all(color: t.borderSubtle),
                  ),
                  child: Row(
                    children: [
                      ScoreTierBadge(score: rel.score, compact: true),
                      const SizedBox(width: 8),
                      Expanded(
                        child: Text(
                          rel.zhTitle,
                          maxLines: 1,
                          overflow: TextOverflow.ellipsis,
                          style: TextStyle(fontSize: 13, color: t.textPrimary),
                        ),
                      ),
                      const SizedBox(width: 8),
                      Text(
                        formatRelativeTime(rel.publishedAt),
                        style: TextStyle(fontSize: 11.5, color: t.textTertiary),
                      ),
                    ],
                  ),
                ),
              ),
            ),
          ),
      ],
    );
  }

  Widget _buildAiDockAndDrawer(IntelEvent ev, AiEventSession session, IntelDesignTokens t) {
    final duration = MotionPhysics.resolve(
      MotionPhysics.winuiAiDrawer,
      reducedMotion: widget.store.reducedMotion,
    );
    final drawerHeight = widget.aiDrawerOpen ? 310.0 : 0.0;

    return Container(
      decoration: BoxDecoration(
        color: t.cardBg,
        border: Border(top: BorderSide(color: t.borderSubtle, width: 1)),
      ),
      child: Column(
        mainAxisSize: MainAxisSize.min,
        children: [
          // Expandable AiDrawer
          AnimatedContainer(
            duration: duration,
            curve: MotionPhysics.fluentStandard,
            height: drawerHeight,
            clipBehavior: Clip.hardEdge,
            decoration: const BoxDecoration(),
            child: drawerHeight == 0
                ? const SizedBox.shrink()
                : Column(
                    children: [
                      Container(
                        height: 36,
                        padding: const EdgeInsets.symmetric(horizontal: 14),
                        decoration: BoxDecoration(
                          color: t.layerBg,
                          border: Border(bottom: BorderSide(color: t.borderSubtle)),
                        ),
                        child: Row(
                          children: [
                            Icon(Icons.auto_awesome_rounded, size: 14, color: t.accent),
                            const SizedBox(width: 6),
                            Text(
                              'AI 深度追问 · #${ev.eventCode}',
                              style: TextStyle(fontSize: 12.5, fontWeight: FontWeight.w600, color: t.textPrimary),
                            ),
                            if (session.asking) ...[
                              const SizedBox(width: 8),
                              SizedBox(
                                width: 11,
                                height: 11,
                                child: CircularProgressIndicator(strokeWidth: 1.8, color: t.accent),
                              ),
                              const SizedBox(width: 6),
                              Text('生成中…', style: TextStyle(fontSize: 11.5, color: t.accent)),
                            ],
                            const Spacer(),
                            Tooltip(
                              message: '收起抽屉 (Esc)',
                              child: InkWell(
                                borderRadius: BorderRadius.circular(4),
                                onTap: () => widget.onAiDrawerChanged(false),
                                child: Padding(
                                  padding: const EdgeInsets.all(4),
                                  child: Icon(Icons.keyboard_arrow_down_rounded, size: 18, color: t.textSecondary),
                                ),
                              ),
                            ),
                          ],
                        ),
                      ),
                      Expanded(
                        child: AiThreadPanel(
                          event: ev,
                          session: session,
                          strongModel: widget.store.strongModel,
                          scrollController: _aiScrollCtrl,
                          isDesktop: true,
                          onAskQuickPrompt: (q) => _submitAi(ev, q),
                        ),
                      ),
                    ],
                  ),
          ),

          // Compact 56px bottom AI bar
          Container(
            height: 56,
            padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 8),
            child: Row(
              children: [
                if (session.hasActivity && !widget.aiDrawerOpen) ...[
                  InkWell(
                    borderRadius: BorderRadius.circular(6),
                    onTap: () => widget.onAiDrawerChanged(true),
                    child: Container(
                      padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 6),
                      decoration: BoxDecoration(
                        color: t.accentSoft,
                        borderRadius: BorderRadius.circular(6),
                      ),
                      child: Row(
                        mainAxisSize: MainAxisSize.min,
                        children: [
                          if (session.asking)
                            SizedBox(
                              width: 12,
                              height: 12,
                              child: CircularProgressIndicator(strokeWidth: 1.8, color: t.accent),
                            )
                          else
                            Icon(Icons.forum_outlined, size: 14, color: t.accent),
                          const SizedBox(width: 5),
                          Text(
                            session.asking ? '回复中' : '${session.threads.length} 条对话',
                            style: TextStyle(fontSize: 12, fontWeight: FontWeight.w600, color: t.accent),
                          ),
                        ],
                      ),
                    ),
                  ),
                  const SizedBox(width: 8),
                ],
                Expanded(
                  child: Container(
                    decoration: BoxDecoration(
                      color: t.layerBg,
                      borderRadius: BorderRadius.circular(6),
                      border: Border(
                        top: BorderSide(color: t.borderSubtle),
                        left: BorderSide(color: t.borderSubtle),
                        right: BorderSide(color: t.borderSubtle),
                        bottom: BorderSide(
                          color: _inputFocused ? t.accent : t.borderStrong,
                          width: _inputFocused ? 2.0 : 1.0,
                        ),
                      ),
                    ),
                    alignment: Alignment.center,
                    child: TextField(
                      controller: _aiCtrl,
                      focusNode: widget.aiInputFocusNode,
                      style: TextStyle(fontSize: 13.5, color: t.textPrimary),
                      decoration: InputDecoration(
                        hintText: '针对本事件追问 AI…（按 / 聚焦）',
                        hintStyle: TextStyle(fontSize: 13, color: t.textTertiary),
                        border: InputBorder.none,
                        enabledBorder: InputBorder.none,
                        focusedBorder: InputBorder.none,
                        isDense: true,
                        filled: false,
                        contentPadding: const EdgeInsets.symmetric(horizontal: 12, vertical: 8),
                      ),
                      onChanged: (v) => widget.store.updateAiDraft(ev.eventCode, v),
                      onSubmitted: (_) => _submitAi(ev),
                    ),
                  ),
                ),
                const SizedBox(width: 8),
                Tooltip(
                  message: '开启联网实时检索补充研判',
                  child: InkWell(
                    borderRadius: BorderRadius.circular(6),
                    onTap: () => widget.store.toggleAiWebSearch(ev.eventCode),
                    child: Container(
                      height: 36,
                      padding: const EdgeInsets.symmetric(horizontal: 10),
                      decoration: BoxDecoration(
                        color: session.webSearch ? t.accentSoft : t.layerBg,
                        borderRadius: BorderRadius.circular(6),
                        border: Border.all(
                          color: session.webSearch ? t.accent.withValues(alpha: 0.45) : t.borderSubtle,
                        ),
                      ),
                      child: Row(
                        mainAxisSize: MainAxisSize.min,
                        children: [
                          Icon(
                            Icons.public_rounded,
                            size: 15,
                            color: session.webSearch ? t.accent : t.textSecondary,
                          ),
                          const SizedBox(width: 5),
                          Text(
                            '联网',
                            style: TextStyle(
                              fontSize: 12.5,
                              fontWeight: session.webSearch ? FontWeight.w600 : FontWeight.w400,
                              color: session.webSearch ? t.accent : t.textSecondary,
                            ),
                          ),
                        ],
                      ),
                    ),
                  ),
                ),
                const SizedBox(width: 8),
                FilledButton.icon(
                  onPressed: session.asking ? null : () => _submitAi(ev),
                  icon: const Icon(Icons.send_rounded, size: 14),
                  label: const Text('追问'),
                  style: FilledButton.styleFrom(
                    backgroundColor: t.accent,
                    foregroundColor: Colors.white,
                    minimumSize: const Size(74, 36),
                    padding: const EdgeInsets.symmetric(horizontal: 14),
                    shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(6)),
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

class _EntityDrillDownOverlay extends StatelessWidget {
  const _EntityDrillDownOverlay({
    required this.entry,
    required this.reducedMotion,
    required this.onBack,
    required this.onSelectTimelineEvent,
  });

  final DrillDownEntry entry;
  final bool reducedMotion;
  final VoidCallback onBack;
  final ValueChanged<IntelEvent> onSelectTimelineEvent;

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    return TweenAnimationBuilder<double>(
      tween: Tween(begin: reducedMotion ? 0.0 : 18.0, end: 0.0),
      duration: MotionPhysics.resolve(MotionPhysics.winuiDrillIn, reducedMotion: reducedMotion),
      curve: MotionPhysics.fluentStandard,
      builder: (ctx, dx, child) => Transform.translate(offset: Offset(dx, 0), child: child),
      child: Container(
        color: t.layerBg,
        child: Column(
          children: [
            Container(
              height: 46,
              padding: const EdgeInsets.symmetric(horizontal: 14),
              decoration: BoxDecoration(
                color: t.cardBg,
                border: Border(bottom: BorderSide(color: t.borderSubtle)),
              ),
              child: Row(
                children: [
                  TextButton.icon(
                    onPressed: onBack,
                    icon: const Icon(Icons.arrow_back_rounded, size: 16),
                    label: Text(
                      '返回：${entry.parentEvent.zhTitle}',
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                    ),
                    style: TextButton.styleFrom(
                      foregroundColor: t.accent,
                      visualDensity: VisualDensity.compact,
                    ),
                  ),
                  const SizedBox(width: 8),
                  Text('·', style: TextStyle(color: t.textTertiary)),
                  const SizedBox(width: 8),
                  Icon(Icons.timeline_rounded, size: 15, color: t.textSecondary),
                  const SizedBox(width: 5),
                  Expanded(
                    child: Text(
                      '实体时间线：${entry.entityName}',
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: TextStyle(fontSize: 13, fontWeight: FontWeight.w700, color: t.textPrimary),
                    ),
                  ),
                  Container(
                    padding: const EdgeInsets.symmetric(horizontal: 7, vertical: 2),
                    decoration: BoxDecoration(
                      color: t.chipBg,
                      borderRadius: BorderRadius.circular(4),
                    ),
                    child: Text(
                      'Esc 返回',
                      style: TextStyle(fontSize: 11, color: t.textTertiary, fontFamily: 'Consolas'),
                    ),
                  ),
                ],
              ),
            ),
            Expanded(
              child: entry.loading
                  ? Center(child: CircularProgressIndicator(color: t.accent))
                  : entry.error != null
                      ? Center(child: Text(entry.error!, style: TextStyle(color: t.danger)))
                      : entry.items.isEmpty
                          ? Center(child: Text('暂无与「${entry.entityName}」相关的历史脉络', style: TextStyle(color: t.textSecondary)))
                          : ListView.separated(
                              padding: const EdgeInsets.all(18),
                              itemCount: entry.items.length,
                              separatorBuilder: (_, __) => const SizedBox(height: 8),
                              itemBuilder: (_, i) {
                                final item = entry.items[i];
                                return Material(
                                  color: t.cardBg,
                                  borderRadius: BorderRadius.circular(8),
                                  child: InkWell(
                                    borderRadius: BorderRadius.circular(8),
                                    hoverColor: t.hoverBg,
                                    onTap: () => onSelectTimelineEvent(item),
                                    child: Container(
                                      padding: const EdgeInsets.all(13),
                                      decoration: BoxDecoration(
                                        borderRadius: BorderRadius.circular(8),
                                        border: t.cardBorder(),
                                      ),
                                      child: Column(
                                        crossAxisAlignment: CrossAxisAlignment.start,
                                        children: [
                                          Row(
                                            children: [
                                              ScoreTierBadge(score: item.score, compact: true),
                                              const SizedBox(width: 8),
                                              CategoryTagChip(label: item.shortCategoryLabel, compact: true),
                                              const Spacer(),
                                              Text(
                                                formatExactTime(item.publishedAt),
                                                style: TextStyle(fontSize: 11.5, color: t.textTertiary),
                                              ),
                                            ],
                                          ),
                                          const SizedBox(height: 6),
                                          Text(
                                            item.zhTitle,
                                            style: TextStyle(
                                              fontSize: 14,
                                              fontWeight: FontWeight.w600,
                                              color: t.textPrimary,
                                            ),
                                          ),
                                          if (item.summary.isNotEmpty) ...[
                                            const SizedBox(height: 4),
                                            Text(
                                              item.summary,
                                              maxLines: 2,
                                              overflow: TextOverflow.ellipsis,
                                              style: TextStyle(fontSize: 12.5, height: 1.5, color: t.textSecondary),
                                            ),
                                          ],
                                        ],
                                      ),
                                    ),
                                  ),
                                );
                              },
                            ),
            ),
          ],
        ),
      ),
    );
  }
}

/// Fluent ContentDialog for inspecting & launching the original source URL (`O` shortcut).
Future<void> showOriginalSourceDialog(BuildContext context, IntelEvent ev) async {
  final t = context.intelTokens;
  final url = ev.canonicalUrl.trim();
  await showDialog<void>(
    context: context,
    builder: (ctx) => AlertDialog(
      backgroundColor: t.cardBg,
      shape: RoundedRectangleBorder(
        borderRadius: BorderRadius.circular(t.isDesktop ? 8 : 22),
        side: BorderSide(color: t.borderSubtle),
      ),
      title: Row(
        children: [
          Icon(Icons.public_rounded, size: 18, color: t.accent),
          const SizedBox(width: 8),
          Expanded(
            child: Text(
              '信源原文信息',
              style: TextStyle(fontSize: 16, fontWeight: FontWeight.w700, color: t.textPrimary),
            ),
          ),
        ],
      ),
      content: SizedBox(
        width: 460,
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Text(
              ev.rawTitle.isNotEmpty ? ev.rawTitle : ev.zhTitle,
              style: TextStyle(fontSize: 14, fontWeight: FontWeight.w600, color: t.textPrimary),
            ),
            const SizedBox(height: 8),
            Text(
              '来源：${ev.sourceName.isNotEmpty ? ev.sourceName : '未知'} · ${formatExactTime(ev.publishedAt)}',
              style: TextStyle(fontSize: 12.5, color: t.textSecondary),
            ),
            const SizedBox(height: 10),
            Container(
              width: double.infinity,
              padding: const EdgeInsets.all(10),
              decoration: BoxDecoration(
                color: t.layerBg,
                borderRadius: BorderRadius.circular(6),
                border: Border.all(color: t.borderSubtle),
              ),
              child: SelectableText(
                url.isNotEmpty ? url : '该条情报未附带外链 URL',
                style: TextStyle(fontSize: 12, fontFamily: 'Consolas', color: t.textSecondary),
              ),
            ),
          ],
        ),
      ),
      actions: [
        TextButton(onPressed: () => Navigator.of(ctx).pop(), child: const Text('关闭')),
        if (url.isNotEmpty)
          TextButton(
            onPressed: () async {
              await Clipboard.setData(ClipboardData(text: url));
              if (ctx.mounted) Navigator.of(ctx).pop();
            },
            child: const Text('复制链接'),
          ),
        if (url.isNotEmpty)
          FilledButton.icon(
            onPressed: () async {
              final uri = Uri.tryParse(url);
              if (uri != null) {
                await launchUrl(uri, mode: LaunchMode.externalApplication);
              }
              if (ctx.mounted) Navigator.of(ctx).pop();
            },
            icon: const Icon(Icons.open_in_new_rounded, size: 15),
            label: const Text('在浏览器打开'),
          ),
      ],
    ),
  );
}
