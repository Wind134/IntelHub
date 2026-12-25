import 'dart:async';
import 'dart:math' as math;

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import '../core/fluid_motion.dart';
import '../core/models.dart';
import '../core/url_safety.dart';
import '../design/design_tokens.dart';
import '../design/motion_physics.dart';
import '../state/workspace_store.dart';
import '../widgets/ai_thread_panel.dart';
import '../widgets/expandable_summary_card.dart';
import '../widgets/score_tier_badge.dart';
import '../widgets/structured_impact_card.dart';
import 'winui_controls.dart';

/// WinUI 3 Desktop Detail Pane matching `.detail-pane` in `informationhub_winui_3.html` 1:1:
/// - Clean topbar with ScoreBadge, plain category, subtle click-to-copy #EVT button, WinButton actions
/// - Calm blue StructuredImpactCard + Fluent Expander summary + sleek WinPillButton entity chips
/// - In-pane vertical timeline Entity Drill-Down overlay (leaves bottom AI bar visible!)
/// - Overlay AiDrawer sliding smoothly over the detail scroll pane (does not squish reading area)
/// - 56px docked AI bar: [联网] on LEFT, 34px WinTextBox in CENTER, [追问] AccentButton on RIGHT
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
  bool _codeHovered = false;
  Timer? _codeCopyTimer;
  double? _dragDrawerHeight;
  bool _drawerExpanded = false;
  bool _resizeHovered = false;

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
    if (widget.aiInputFocusNode.hasFocus && !widget.aiDrawerOpen) {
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
          duration: const Duration(milliseconds: 180),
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

    return RepaintBoundary(
      child: Container(
        decoration: BoxDecoration(
          color: t.layerBg,
          borderRadius: BorderRadius.circular(8),
          border: Border.all(color: t.borderSubtle, width: 1),
        ),
        child: ev == null
          ? Center(
              child: Column(
                mainAxisSize: MainAxisSize.min,
                children: [
                  Icon(Icons.article_outlined, size: 34, color: t.textTertiary),
                  const SizedBox(height: 10),
                  Text('从左侧选择一条情报以查看深度研判', style: TextStyle(fontSize: 13, color: t.textSecondary)),
                ],
              ),
            )
          : LayoutBuilder(
              builder: (context, constraints) {
                final availH = (constraints.maxHeight - 56).clamp(200.0, double.infinity);
                return Stack(
                  children: [
                    // 1. Main scrollable detail area (above 56px bottom AI bar)
                    Positioned.fill(
                      bottom: 56,
                      child: FluidScrollArea(
                        controller: _detailScrollCtrl,
                        child: ListView(
                          controller: _detailScrollCtrl,
                          padding: const EdgeInsets.fromLTRB(26, 18, 26, 28),
                          children: [
                            _buildTopBar(ev, t),
                            const SizedBox(height: 14),
                            SelectableText(
                              ev.zhTitle,
                              style: TextStyle(
                                fontSize: 20,
                                fontWeight: t.wSemiBold,
                                fontVariations: t.varSemiBold,
                                height: 1.38,
                                color: t.textPrimary,
                              ),
                            ),
                            if (ev.rawTitle.isNotEmpty && ev.rawTitle != ev.zhTitle) ...[
                              const SizedBox(height: 5),
                              SelectableText(
                                ev.rawTitle,
                                style: TextStyle(
                                  fontSize: 13,
                                  fontVariations: t.varRegular,
                                  height: 1.48,
                                  color: t.textSecondary,
                                ),
                              ),
                            ],
                            const SizedBox(height: 7),
                            Text(
                              '${ev.sourceName.isNotEmpty ? '${ev.sourceName} · ' : ''}${formatExactTime(ev.publishedAt)}',
                              style: TextStyle(fontSize: 12, color: t.textTertiary),
                            ),
                            const SizedBox(height: 16),
                            StructuredImpactCard(event: ev, isDesktop: true),
                            const SizedBox(height: 16),
                            ExpandableSummaryCard(
                              event: ev,
                              expanded: store.isSummaryExpanded(ev.id),
                              onToggleExpanded: () => store.toggleSummaryExpanded(ev.id),
                              reducedMotion: store.reducedMotion,
                              isDesktop: true,
                              store: store,
                              onOpenExternal: ev.canonicalUrl.isEmpty ? null : () => widget.onOpenSource(ev),
                            ),
                            if (ev.entities.isNotEmpty) ...[
                              const SizedBox(height: 16),
                              Wrap(
                                spacing: 8,
                                runSpacing: 8,
                                children: [
                                  for (final entity in ev.entities)
                                    WinPillButton(
                                      label: '#$entity 历史时间轴',
                                      onTap: () {
                                        final offset = _detailScrollCtrl.hasClients ? _detailScrollCtrl.offset : 0.0;
                                        store.openEntityDrillDown(
                                          entity,
                                          parentEvent: ev,
                                          savedScrollOffset: offset,
                                        );
                                      },
                                    ),
                                ],
                              ),
                            ],
                            if (store.selectedRelated.isNotEmpty) ...[
                              const SizedBox(height: 18),
                              Text(
                                '关联脉络情报',
                                style: TextStyle(fontSize: 13, fontWeight: FontWeight.w600, color: t.textPrimary),
                              ),
                              const SizedBox(height: 10),
                              for (final rel in store.selectedRelated.take(5)) ...[
                                _RelatedRow(
                                  event: rel,
                                  onTap: () => store.selectEvent(rel),
                                ),
                                const SizedBox(height: 6),
                              ],
                            ],
                          ],
                        ),
                      ),
                    ),

                    // 2. Stacked In-Pane Entity Timeline Drill-Down (leaves 56px AI bar visible)
                    if (store.drillStack.isNotEmpty)
                      Positioned.fill(
                        bottom: 56,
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

                    // 3. Overlay Expandable AI Drawer (mounted only when open to avoid idle saveLayer on Windows GPU)
                    if (widget.aiDrawerOpen)
                      Positioned(
                        left: 0,
                        right: 0,
                        bottom: 56,
                        child: _buildOverlayAiDrawer(ev, store.sessionFor(ev.eventCode), t, availH),
                      ),

                    // 4. Docked 56px Bottom AI Bar ([联网] LEFT -> WinTextBox CENTER -> [追问] RIGHT)
                    Positioned(
                      left: 0,
                      right: 0,
                      bottom: 0,
                      child: _buildDockedAiBar(ev, store.sessionFor(ev.eventCode), t),
                    ),
                  ],
                );
              },
            ),
      ),
    );
  }

  Widget _buildTopBar(IntelEvent ev, IntelDesignTokens t) {
    return Row(
      children: [
        ScoreTierBadge(score: ev.score),
        const SizedBox(width: 8),
        Text(
          ev.categoryLabel,
          style: TextStyle(fontSize: 12, color: t.textSecondary),
        ),
        const SizedBox(width: 6),
        MouseRegion(
          cursor: SystemMouseCursors.click,
          onEnter: (_) => setState(() => _codeHovered = true),
          onExit: (_) => setState(() => _codeHovered = false),
          child: GestureDetector(
            onTap: () => _copyCode(ev.eventCode),
            child: Container(
              padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 2),
              decoration: BoxDecoration(
                color: _codeCopied
                    ? t.greenSoft
                    : (_codeHovered ? t.surfaceSubtleHover : Colors.transparent),
                borderRadius: BorderRadius.circular(4),
              ),
              child: Text(
                _codeCopied ? '已复制 ✓' : '#${ev.eventCode}',
                style: TextStyle(
                  fontSize: 11.5,
                  fontFamily: 'Consolas',
                  color: _codeCopied ? t.green : (_codeHovered ? t.textPrimary : t.textTertiary),
                ),
              ),
            ),
          ),
        ),
        const Spacer(),
        WinButton(
          icon: ev.isBookmarked ? Icons.bookmark_rounded : Icons.bookmark_border_rounded,
          iconColor: ev.isBookmarked ? t.amberBar : null,
          label: ev.isBookmarked ? '已收藏' : '收藏',
          tooltip: '收藏 / 取消收藏 (B)',
          onPressed: () => widget.onToggleBookmark(ev),
        ),
        const SizedBox(width: 8),
        WinButton(
          icon: Icons.open_in_new_rounded,
          label: '原文',
          tooltip: '查看原文预览 (O)',
          onPressed: () => widget.onOpenSource(ev),
        ),
      ],
    );
  }

  Widget _buildOverlayAiDrawer(IntelEvent ev, AiEventSession session, IntelDesignTokens t, double availH) {
    const minH = 200.0;
    final maxH = math.max(minH, availH * 0.85);
    final expandedH = math.max(minH, availH * 0.82);
    final targetHeight = _dragDrawerHeight != null
        ? _dragDrawerHeight!.clamp(minH, maxH)
        : (_drawerExpanded ? expandedH : widget.store.aiDrawerHeight.clamp(minH, maxH));
    final animDur = _dragDrawerHeight != null
        ? Duration.zero
        : MotionPhysics.resolveWithContext(
            context,
            MotionPhysics.winuiAiDrawer,
            userReducedMotion: widget.store.reducedMotion,
          );

    return RepaintBoundary(
      child: AnimatedContainer(
        duration: animDur,
        curve: MotionPhysics.fluentDecel,
        height: targetHeight,
        decoration: BoxDecoration(
          color: t.layerBg,
          border: Border(top: BorderSide(color: t.borderControl)),
        ),
        child: Column(
          children: [
            Tooltip(
              message: '拖动调节高度，双击展开/还原',
              waitDuration: const Duration(milliseconds: 500),
              child: MouseRegion(
                cursor: SystemMouseCursors.resizeRow,
                onEnter: (_) => setState(() => _resizeHovered = true),
                onExit: (_) => setState(() => _resizeHovered = false),
                child: GestureDetector(
                  behavior: HitTestBehavior.opaque,
                  onDoubleTap: () => setState(() {
                    _dragDrawerHeight = null;
                    _drawerExpanded = !_drawerExpanded;
                  }),
                  onVerticalDragStart: (_) => setState(() {
                    _dragDrawerHeight = _drawerExpanded
                        ? expandedH
                        : widget.store.aiDrawerHeight.clamp(minH, maxH);
                    _drawerExpanded = false;
                  }),
                  onVerticalDragUpdate: (details) => setState(() {
                    final base = _dragDrawerHeight ?? widget.store.aiDrawerHeight;
                    _dragDrawerHeight = (base - details.delta.dy).clamp(minH, maxH);
                  }),
                  onVerticalDragEnd: (_) {
                    final finalH = _dragDrawerHeight;
                    setState(() => _dragDrawerHeight = null);
                    if (finalH != null) {
                      unawaited(widget.store.setAiDrawerHeight(finalH));
                    }
                  },
                  onVerticalDragCancel: () => setState(() => _dragDrawerHeight = null),
                  child: SizedBox(
                    height: 10,
                    width: double.infinity,
                    child: Center(
                      child: AnimatedContainer(
                        duration: const Duration(milliseconds: 120),
                        width: 36,
                        height: 3.5,
                        decoration: BoxDecoration(
                          color: (_resizeHovered || _dragDrawerHeight != null) ? t.accent : t.borderStrong,
                          borderRadius: BorderRadius.circular(999),
                        ),
                      ),
                    ),
                  ),
                ),
              ),
            ),
            Container(
              height: 38,
              padding: const EdgeInsets.symmetric(horizontal: 16),
              decoration: BoxDecoration(
                border: Border(bottom: BorderSide(color: t.borderSubtle)),
              ),
              child: Row(
                children: [
                  Container(
                    padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 1.5),
                    decoration: BoxDecoration(
                      color: t.accentSoft,
                      borderRadius: BorderRadius.circular(4),
                    ),
                    child: Text(
                      ev.eventCode,
                      style: TextStyle(
                        fontSize: 11,
                        fontWeight: FontWeight.w700,
                        fontFamily: 'Consolas',
                        color: t.accent,
                      ),
                    ),
                  ),
                  const SizedBox(width: 8),
                  Expanded(
                    child: Text(
                      ev.zhTitle,
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: TextStyle(fontSize: 12.5, fontWeight: FontWeight.w600, color: t.textPrimary),
                    ),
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
                  const SizedBox(width: 6),
                  WinButton(
                    variant: WinButtonVariant.subtle,
                    height: 26,
                    icon: _drawerExpanded ? Icons.close_fullscreen_rounded : Icons.open_in_full_rounded,
                    tooltip: _drawerExpanded ? '还原默认高度' : '放大对话视野',
                    onPressed: () => setState(() {
                      _dragDrawerHeight = null;
                      _drawerExpanded = !_drawerExpanded;
                    }),
                  ),
                  const SizedBox(width: 4),
                  WinButton(
                    variant: WinButtonVariant.subtle,
                    height: 26,
                    icon: Icons.keyboard_arrow_down_rounded,
                    tooltip: '收起追问 (Esc)',
                    onPressed: () => widget.onAiDrawerChanged(false),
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
    );
  }

  Widget _buildDockedAiBar(IntelEvent ev, AiEventSession session, IntelDesignTokens t) {
    return Container(
      height: 56,
      padding: const EdgeInsets.symmetric(horizontal: 16),
      decoration: BoxDecoration(
        color: t.layerBg,
        border: Border(top: BorderSide(color: t.borderSubtle)),
      ),
      child: Row(
        children: [
          // [联网] ToggleButton on LEFT (matching HTML `.ai-bar`)
          WinButton(
            icon: Icons.public_rounded,
            label: '联网',
            height: 34,
            active: session.webSearch,
            tooltip: '启用/关闭联网检索',
            onPressed: () => widget.store.toggleAiWebSearch(ev.eventCode),
          ),
          if (session.hasActivity && !widget.aiDrawerOpen) ...[
            const SizedBox(width: 8),
            WinButton(
              height: 34,
              active: true,
              icon: Icons.forum_outlined,
              label: session.asking ? '回复中' : '${session.threads.length}',
              tooltip: '展开本事件 AI 对话记录',
              onPressed: () => widget.onAiDrawerChanged(true),
            ),
          ],
          const SizedBox(width: 10),
          // 34px WinTextBox in CENTER
          Expanded(
            child: WinTextBox(
              controller: _aiCtrl,
              focusNode: widget.aiInputFocusNode,
              placeholder: '针对本事件继续追问…（按 / 聚焦）',
              onChanged: (v) => widget.store.updateAiDraft(ev.eventCode, v),
              onSubmitted: (_) => _submitAi(ev),
            ),
          ),
          const SizedBox(width: 10),
          // [追问] AccentButton on RIGHT
          WinButton(
            variant: WinButtonVariant.accent,
            height: 34,
            icon: Icons.send_rounded,
            label: '追问',
            onPressed: session.asking ? null : () => _submitAi(ev),
          ),
        ],
      ),
    );
  }
}

class _RelatedRow extends StatefulWidget {
  const _RelatedRow({required this.event, required this.onTap});

  final IntelEvent event;
  final VoidCallback onTap;

  @override
  State<_RelatedRow> createState() => _RelatedRowState();
}

class _RelatedRowState extends State<_RelatedRow> {
  bool _hovered = false;

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    return MouseRegion(
      cursor: SystemMouseCursors.click,
      onEnter: (_) => setState(() => _hovered = true),
      onExit: (_) => setState(() => _hovered = false),
      child: GestureDetector(
        onTap: widget.onTap,
        child: AnimatedContainer(
          duration: const Duration(milliseconds: 130),
          curve: Curves.easeOutCubic,
          padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 9),
          decoration: BoxDecoration(
            color: _hovered ? t.hoverBg : t.cardBg,
            borderRadius: BorderRadius.circular(6),
            border: Border.all(color: _hovered ? t.borderControl : t.borderSubtle),
          ),
          child: Row(
            children: [
              ScoreTierBadge(score: widget.event.score, compact: true),
              const SizedBox(width: 10),
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(
                      widget.event.zhTitle,
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: TextStyle(fontSize: 13, fontWeight: FontWeight.w500, color: t.textPrimary),
                    ),
                    const SizedBox(height: 1),
                    Text(
                      formatExactTime(widget.event.publishedAt),
                      style: TextStyle(fontSize: 11.5, color: t.textTertiary),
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
      tween: Tween(begin: reducedMotion ? 0.0 : 14.0, end: 0.0),
      duration: MotionPhysics.resolve(MotionPhysics.winuiDrillIn, reducedMotion: reducedMotion),
      curve: MotionPhysics.fluentStandard,
      builder: (_, dx, child) => Transform.translate(offset: Offset(dx, 0), child: child),
      child: Container(
        color: t.layerBg,
        child: Column(
          children: [
            Container(
              padding: const EdgeInsets.symmetric(horizontal: 20, vertical: 10),
              decoration: BoxDecoration(
                border: Border(bottom: BorderSide(color: t.borderSubtle)),
              ),
              child: Row(
                children: [
                  WinButton(
                    variant: WinButtonVariant.subtle,
                    active: true,
                    height: 28,
                    icon: Icons.arrow_back_rounded,
                    label: '返回：${entry.parentEvent.zhTitle.length > 22 ? '${entry.parentEvent.zhTitle.substring(0, 22)}…' : entry.parentEvent.zhTitle}',
                    onPressed: onBack,
                  ),
                  const SizedBox(width: 10),
                  Expanded(
                    child: Text(
                      '#${entry.entityName} 历史时间轴',
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: TextStyle(fontSize: 13, fontWeight: FontWeight.w600, color: t.textPrimary),
                    ),
                  ),
                  Container(
                    padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 3),
                    decoration: BoxDecoration(
                      color: t.surfaceSubtle,
                      borderRadius: BorderRadius.circular(4),
                      border: Border.all(color: t.borderControl),
                    ),
                    child: Text('Esc', style: TextStyle(fontSize: 11, color: t.textSecondary, fontFamily: 'Consolas')),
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
                          ? Center(
                              child: Text('暂无与「${entry.entityName}」相关的历史脉络',
                                  style: TextStyle(color: t.textSecondary)),
                            )
                          : ListView.builder(
                              padding: const EdgeInsets.fromLTRB(24, 18, 24, 24),
                              itemCount: entry.items.length,
                              itemBuilder: (_, i) {
                                final item = entry.items[i];
                                return _TimelineNodeCard(
                                  event: item,
                                  isLast: i == entry.items.length - 1,
                                  onTap: () => onSelectTimelineEvent(item),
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

class _TimelineNodeCard extends StatefulWidget {
  const _TimelineNodeCard({
    required this.event,
    required this.isLast,
    required this.onTap,
  });

  final IntelEvent event;
  final bool isLast;
  final VoidCallback onTap;

  @override
  State<_TimelineNodeCard> createState() => _TimelineNodeCardState();
}

class _TimelineNodeCardState extends State<_TimelineNodeCard> {
  bool _hovered = false;

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    return IntrinsicHeight(
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          SizedBox(
            width: 22,
            child: Stack(
              alignment: Alignment.topCenter,
              children: [
                if (!widget.isLast)
                  Positioned(
                    top: 12,
                    bottom: 0,
                    child: Container(width: 2, color: t.borderSubtle),
                  ),
                Container(
                  margin: const EdgeInsets.only(top: 5),
                  width: 10,
                  height: 10,
                  decoration: BoxDecoration(
                    color: t.accent,
                    shape: BoxShape.circle,
                    border: Border.all(color: t.layerBg, width: 2),
                  ),
                ),
              ],
            ),
          ),
          const SizedBox(width: 8),
          Expanded(
            child: Padding(
              padding: const EdgeInsets.only(bottom: 14),
              child: MouseRegion(
                cursor: SystemMouseCursors.click,
                onEnter: (_) => setState(() => _hovered = true),
                onExit: (_) => setState(() => _hovered = false),
                child: GestureDetector(
                  onTap: widget.onTap,
                  child: Container(
                    padding: const EdgeInsets.all(12),
                    decoration: BoxDecoration(
                      color: _hovered ? t.hoverBg : t.cardBg,
                      borderRadius: BorderRadius.circular(6),
                      border: t.cardBorder(),
                    ),
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Row(
                          children: [
                            ScoreTierBadge(score: widget.event.score, compact: true),
                            const SizedBox(width: 8),
                            Text(
                              formatExactTime(widget.event.publishedAt),
                              style: TextStyle(fontSize: 11.5, color: t.textTertiary),
                            ),
                          ],
                        ),
                        const SizedBox(height: 6),
                        Text(
                          widget.event.zhTitle,
                          style: TextStyle(fontSize: 13.5, fontWeight: FontWeight.w600, color: t.textPrimary),
                        ),
                        if (widget.event.summary.isNotEmpty) ...[
                          const SizedBox(height: 4),
                          Text(
                            widget.event.summary,
                            maxLines: 2,
                            overflow: TextOverflow.ellipsis,
                            style: TextStyle(fontSize: 12, height: 1.5, color: t.textSecondary),
                          ),
                        ],
                      ],
                    ),
                  ),
                ),
              ),
            ),
          ),
        ],
      ),
    );
  }
}

/// Original Source preview dialog (WinUI ContentDialog on desktop, M3 AlertDialog on mobile).
Future<void> showOriginalSourceDialog(BuildContext context, IntelEvent ev) async {
  final t = context.intelTokens;
  final url = ev.canonicalUrl.trim();

  if (t.isDesktop) {
    await showWinContentDialog<void>(
      context: context,
      title: '原文预览',
      content: Column(
        mainAxisSize: MainAxisSize.min,
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(
            ev.rawTitle.isNotEmpty ? ev.rawTitle : ev.zhTitle,
            style: TextStyle(fontSize: 14, fontWeight: FontWeight.w600, color: t.textPrimary),
          ),
          const SizedBox(height: 6),
          Text(
            '来源：${ev.sourceName.isNotEmpty ? ev.sourceName : '未知'} · ${formatExactTime(ev.publishedAt)}',
            style: TextStyle(fontSize: 12, color: t.textSecondary),
          ),
          const SizedBox(height: 12),
          Container(
            width: double.infinity,
            padding: const EdgeInsets.all(10),
            decoration: BoxDecoration(
              color: t.surfaceSubtle,
              borderRadius: BorderRadius.circular(5),
              border: Border.all(color: t.borderControl),
            ),
            child: SelectableText(
              url.isNotEmpty ? url : '该条情报未附带外链 URL',
              style: TextStyle(fontSize: 12, fontFamily: 'Consolas', color: t.textSecondary),
            ),
          ),
        ],
      ),
      actions: [
        WinButton(label: '关闭', onPressed: () => Navigator.of(context).pop()),
        if (url.isNotEmpty)
          WinButton(
            label: '复制链接',
            onPressed: () async {
              await Clipboard.setData(ClipboardData(text: url));
              if (context.mounted) Navigator.of(context).pop();
            },
          ),
        if (url.isNotEmpty)
          WinButton(
            label: '在浏览器打开',
            icon: Icons.open_in_new_rounded,
            variant: WinButtonVariant.accent,
            onPressed: () async {
              await safeLaunchExternalUrl(url);
              if (context.mounted) Navigator.of(context).pop();
            },
          ),
      ],
    );
    return;
  }

  // Android Material 3 Expressive rounded floating bottom sheet
  await showIntelBottomSheet<void>(
    context: context,
    isScrollControlled: false,
    backgroundColor: Colors.transparent,
    barrierColor: Colors.black.withValues(alpha: 0.36),
    builder: (ctx) => SafeArea(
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
                Icon(Icons.link_rounded, size: 19, color: t.accent),
                const SizedBox(width: 8),
                Expanded(
                  child: Text(
                    '信源原文信息',
                    style: TextStyle(fontSize: 16, fontWeight: FontWeight.w700, color: t.textPrimary),
                  ),
                ),
                IconButton(
                  visualDensity: VisualDensity.compact,
                  icon: Icon(Icons.close_rounded, size: 20, color: t.textSecondary),
                  onPressed: () => Navigator.of(ctx).pop(),
                ),
              ],
            ),
            const SizedBox(height: 6),
            Text(
              ev.rawTitle.isNotEmpty ? ev.rawTitle : ev.zhTitle,
              style: TextStyle(fontSize: 14.5, fontWeight: FontWeight.w600, color: t.textPrimary, height: 1.4),
            ),
            const SizedBox(height: 4),
            Text(
              '来源：${ev.sourceName.isNotEmpty ? ev.sourceName : '未知'} · ${formatExactTime(ev.publishedAt)}',
              style: TextStyle(fontSize: 12, color: t.textSecondary),
            ),
            const SizedBox(height: 12),
            Container(
              padding: const EdgeInsets.all(11),
              decoration: BoxDecoration(
                color: t.surfaceLow,
                borderRadius: BorderRadius.circular(12),
                border: Border.all(color: t.borderSubtle),
              ),
              child: SelectableText(
                url.isNotEmpty ? url : '该条情报未附带外链 URL',
                style: TextStyle(fontSize: 12, color: t.textSecondary),
              ),
            ),
            const SizedBox(height: 14),
            Row(
              children: [
                if (url.isNotEmpty) ...[
                  OutlinedButton.icon(
                    onPressed: () async {
                      await Clipboard.setData(ClipboardData(text: url));
                      if (ctx.mounted) Navigator.of(ctx).pop();
                    },
                    icon: const Icon(Icons.content_copy_rounded, size: 16),
                    label: const Text('复制链接'),
                  ),
                  const SizedBox(width: 10),
                ],
                Expanded(
                  child: FilledButton.icon(
                    onPressed: url.isEmpty
                        ? () => Navigator.of(ctx).pop()
                        : () async {
                            await safeLaunchExternalUrl(url);
                            if (ctx.mounted) Navigator.of(ctx).pop();
                          },
                    icon: Icon(url.isEmpty ? Icons.check_rounded : Icons.open_in_new_rounded, size: 16),
                    label: Text(url.isEmpty ? '知道了' : '在浏览器打开'),
                  ),
                ),
              ],
            ),
          ],
        ),
      ),
    ),
  );
}
