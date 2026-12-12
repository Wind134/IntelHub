import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import '../core/models.dart';
import '../desktop/winui_detail_pane.dart';
import '../design/design_tokens.dart';
import '../design/motion_physics.dart';
import '../state/workspace_store.dart';
import '../widgets/expandable_summary_card.dart';
import '../widgets/score_tier_badge.dart';
import '../widgets/structured_impact_card.dart';
import 'm3_sheets.dart';

/// Opens the Material 3 Expressive full-screen detail page with transparent backdrop
/// so left-edge predictive-back drag smoothly scales & rounds the page over the feed.
Future<void> openM3DetailPage({
  required BuildContext context,
  required IntelWorkspaceStore store,
  required IntelEvent initialEvent,
  List<IntelEvent> sequence = const [],
}) async {
  store.selectEvent(initialEvent, markAsRead: true);
  await Navigator.of(context).push<void>(
    PageRouteBuilder<void>(
      opaque: false,
      barrierColor: Colors.black38,
      transitionDuration: MotionPhysics.resolve(
        MotionPhysics.m3DetailOpen,
        reducedMotion: store.reducedMotion,
      ),
      reverseTransitionDuration: MotionPhysics.resolve(
        const Duration(milliseconds: 220),
        reducedMotion: store.reducedMotion,
      ),
      pageBuilder: (_, __, ___) => M3DetailPage(
        store: store,
        initialEvent: initialEvent,
        sequence: sequence,
      ),
      transitionsBuilder: (_, anim, __, child) {
        if (store.reducedMotion) return child;
        final curved = CurvedAnimation(parent: anim, curve: MotionPhysics.m3Emphasized);
        return FadeTransition(
          opacity: curved,
          child: SlideTransition(
            position: Tween<Offset>(
              begin: const Offset(0, 0.045),
              end: Offset.zero,
            ).animate(curved),
            child: child,
          ),
        );
      },
    ),
  );
}

class M3DetailPage extends StatefulWidget {
  const M3DetailPage({
    super.key,
    required this.store,
    required this.initialEvent,
    required this.sequence,
  });

  final IntelWorkspaceStore store;
  final IntelEvent initialEvent;
  final List<IntelEvent> sequence;

  @override
  State<M3DetailPage> createState() => _M3DetailPageState();
}

class _M3DetailPageState extends State<M3DetailPage> {
  final ScrollController _scrollCtrl = ScrollController();

  // Left-edge predictive-back state
  double _backDragProgress = 0.0;
  bool _backDragging = false;
  bool _codeCopied = false;
  Timer? _copyTimer;

  @override
  void dispose() {
    _copyTimer?.cancel();
    _scrollCtrl.dispose();
    super.dispose();
  }

  IntelEvent get _activeEvent => widget.store.selectedEvent ?? widget.initialEvent;

  IntelEvent? _nextEventInSequence(IntelEvent current) {
    final list = widget.sequence.isNotEmpty ? widget.sequence : widget.store.visibleLiveEvents;
    final idx = list.indexWhere((e) => e.id == current.id);
    if (idx < 0 || idx + 1 >= list.length) return null;
    return list[idx + 1];
  }

  Future<void> _copyCode(String code) async {
    await Clipboard.setData(ClipboardData(text: '#$code'));
    IntelHaptics.light();
    if (!mounted) return;
    setState(() => _codeCopied = true);
    _copyTimer?.cancel();
    _copyTimer = Timer(const Duration(milliseconds: 1500), () {
      if (mounted) setState(() => _codeCopied = false);
    });
  }

  Future<void> _toggleBookmark(IntelEvent ev) async {
    IntelHaptics.medium();
    final nowBookmarked = await widget.store.toggleBookmark(ev);
    if (!mounted) return;
    ScaffoldMessenger.of(context)
      ..hideCurrentSnackBar()
      ..showSnackBar(
        SnackBar(
          content: Text(nowBookmarked ? '已加入收藏' : '已取消收藏'),
          action: SnackBarAction(
            label: '撤销',
            onPressed: () => widget.store.toggleBookmark(_activeEvent),
          ),
        ),
      );
  }

  void _onEdgeDragStart(DragStartDetails d) {
    if (widget.store.reducedMotion) return;
    setState(() {
      _backDragging = true;
      _backDragProgress = 0;
    });
  }

  void _onEdgeDragUpdate(DragUpdateDetails d) {
    if (!_backDragging) return;
    final width = MediaQuery.sizeOf(context).width.clamp(320.0, 900.0);
    final next = (_backDragProgress + d.delta.dx / (width * 0.72)).clamp(0.0, 1.0);
    setState(() => _backDragProgress = next);
  }

  void _onEdgeDragEnd(DragEndDetails d) {
    if (!_backDragging) return;
    final velocity = d.primaryVelocity ?? 0;
    if (_backDragProgress >= 0.34 || velocity >= 520) {
      IntelHaptics.light();
      Navigator.of(context).pop();
    } else {
      setState(() {
        _backDragging = false;
        _backDragProgress = 0;
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    return AnimatedBuilder(
      animation: widget.store,
      builder: (ctx, _) {
        final t = ctx.intelTokens;
        final ev = _activeEvent;
        final nextEv = _nextEventInSequence(ev);
        final session = widget.store.sessionFor(ev.eventCode);

        final scale = 1.0 - (_backDragProgress * 0.11);
        final radius = _backDragProgress * 28.0;
        final translateX = _backDragProgress * 28.0;

        return AnimatedContainer(
          duration: _backDragging ? Duration.zero : const Duration(milliseconds: 180),
          curve: MotionPhysics.m3Emphasized,
          transform: Matrix4.identity()
            ..translateByDouble(translateX, 0.0, 0.0, 1.0)
            ..scaleByDouble(scale, scale, 1.0, 1.0),
          transformAlignment: Alignment.centerRight,
          child: ClipRRect(
            borderRadius: BorderRadius.circular(radius),
            child: Scaffold(
              backgroundColor: t.micaBg,
              appBar: AppBar(
                backgroundColor: t.micaBg,
                surfaceTintColor: Colors.transparent,
                leading: IconButton(
                  icon: const Icon(Icons.arrow_back_rounded),
                  onPressed: () => Navigator.of(context).pop(),
                ),
                titleSpacing: 0,
                title: GestureDetector(
                  onTap: () => _copyCode(ev.eventCode),
                  child: Container(
                    padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 4),
                    decoration: BoxDecoration(
                      color: _codeCopied ? t.greenSoft : t.layerBg,
                      borderRadius: BorderRadius.circular(999),
                    ),
                    child: Text(
                      _codeCopied ? '已复制 ✓' : '#${ev.eventCode}',
                      style: TextStyle(
                        fontSize: 12.5,
                        fontWeight: FontWeight.w600,
                        color: _codeCopied ? t.green : t.textSecondary,
                      ),
                    ),
                  ),
                ),
                actions: [
                  IconButton(
                    tooltip: '查看原文',
                    icon: const Icon(Icons.open_in_new_rounded, size: 20),
                    onPressed: () => showOriginalSourceDialog(context, ev),
                  ),
                  IconButton(
                    tooltip: ev.isBookmarked ? '取消收藏' : '收藏',
                    icon: Icon(
                      ev.isBookmarked ? Icons.bookmark_rounded : Icons.bookmark_border_rounded,
                      color: ev.isBookmarked ? t.amber : t.textPrimary,
                    ),
                    onPressed: () => _toggleBookmark(ev),
                  ),
                ],
              ),
              body: Stack(
                children: [
                  ListView(
                    controller: _scrollCtrl,
                    padding: const EdgeInsets.fromLTRB(16, 6, 16, 108),
                    children: [
                      Row(
                        children: [
                          ScoreTierBadge(score: ev.score),
                          const SizedBox(width: 8),
                          CategoryTagChip(label: ev.categoryLabel),
                          const Spacer(),
                          Text(
                            formatExactTime(ev.publishedAt),
                            style: TextStyle(fontSize: 12, color: t.textTertiary),
                          ),
                        ],
                      ),
                      const SizedBox(height: 12),
                      SelectableText(
                        ev.zhTitle,
                        style: TextStyle(
                          fontSize: 21,
                          fontWeight: FontWeight.w700,
                          height: 1.38,
                          color: t.textPrimary,
                        ),
                      ),
                      if (ev.sourceName.isNotEmpty) ...[
                        const SizedBox(height: 6),
                        Text(
                          '来源：${ev.sourceName}',
                          style: TextStyle(fontSize: 12.5, color: t.textSecondary),
                        ),
                      ],
                      const SizedBox(height: 16),
                      StructuredImpactCard(event: ev, isDesktop: false),
                      const SizedBox(height: 14),
                      ExpandableSummaryCard(
                        event: ev,
                        expanded: widget.store.isSummaryExpanded(ev.id),
                        onToggleExpanded: () => widget.store.toggleSummaryExpanded(ev.id),
                        reducedMotion: widget.store.reducedMotion,
                        isDesktop: false,
                        store: widget.store,
                        onOpenExternal: ev.canonicalUrl.isEmpty ? null : () => showOriginalSourceDialog(context, ev),
                      ),
                      if (ev.entities.isNotEmpty) ...[
                        const SizedBox(height: 18),
                        Text(
                          '涉及核心实体（点按查看时间线）',
                          style: TextStyle(fontSize: 13, fontWeight: FontWeight.w700, color: t.textSecondary),
                        ),
                        const SizedBox(height: 8),
                        Wrap(
                          spacing: 8,
                          runSpacing: 8,
                          children: [
                            for (final entity in ev.entities)
                              ActionChip(
                                avatar: Icon(Icons.timeline_rounded, size: 15, color: t.accent),
                                label: Text(entity, style: TextStyle(fontSize: 13, color: t.textPrimary)),
                                backgroundColor: t.cardBg,
                                side: BorderSide(color: t.borderSubtle),
                                shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(999)),
                                onPressed: () {
                                  IntelHaptics.selection();
                                  showM3EntityTimelineSheet(
                                    context: context,
                                    entity: entity,
                                    store: widget.store,
                                    onSelectEvent: (picked) {
                                      widget.store.selectEvent(picked, markAsRead: true);
                                      if (_scrollCtrl.hasClients) _scrollCtrl.jumpTo(0);
                                    },
                                  );
                                },
                              ),
                          ],
                        ),
                      ],
                      if (widget.store.selectedRelated.isNotEmpty) ...[
                        const SizedBox(height: 18),
                        Text(
                          '关联脉络情报',
                          style: TextStyle(fontSize: 13, fontWeight: FontWeight.w700, color: t.textSecondary),
                        ),
                        const SizedBox(height: 8),
                        for (final rel in widget.store.selectedRelated.take(4))
                          Padding(
                            padding: const EdgeInsets.only(bottom: 8),
                            child: Material(
                              color: t.cardBg,
                              borderRadius: BorderRadius.circular(16),
                              child: InkWell(
                                borderRadius: BorderRadius.circular(16),
                                onTap: () {
                                  widget.store.selectEvent(rel, markAsRead: true);
                                  if (_scrollCtrl.hasClients) _scrollCtrl.jumpTo(0);
                                },
                                child: Container(
                                  padding: const EdgeInsets.all(13),
                                  decoration: BoxDecoration(
                                    borderRadius: BorderRadius.circular(16),
                                    border: Border.all(color: t.borderSubtle),
                                  ),
                                  child: Row(
                                    children: [
                                      ScoreTierBadge(score: rel.score, compact: true),
                                      const SizedBox(width: 8),
                                      Expanded(
                                        child: Text(
                                          rel.zhTitle,
                                          maxLines: 2,
                                          overflow: TextOverflow.ellipsis,
                                          style: TextStyle(fontSize: 13.5, color: t.textPrimary),
                                        ),
                                      ),
                                    ],
                                  ),
                                ),
                              ),
                            ),
                          ),
                      ],
                      if (nextEv != null) ...[
                        const SizedBox(height: 20),
                        Material(
                          color: t.accentContainer.withValues(alpha: 0.65),
                          borderRadius: BorderRadius.circular(20),
                          child: InkWell(
                            borderRadius: BorderRadius.circular(20),
                            onTap: () {
                              IntelHaptics.selection();
                              widget.store.selectEvent(nextEv, markAsRead: true);
                              if (_scrollCtrl.hasClients) _scrollCtrl.jumpTo(0);
                            },
                            child: Padding(
                              padding: const EdgeInsets.all(16),
                              child: Row(
                                children: [
                                  Expanded(
                                    child: Column(
                                      crossAxisAlignment: CrossAxisAlignment.start,
                                      children: [
                                        Text(
                                          '下一条突发 →',
                                          style: TextStyle(
                                            fontSize: 12,
                                            fontWeight: FontWeight.w700,
                                            color: t.accentOnContainer,
                                          ),
                                        ),
                                        const SizedBox(height: 4),
                                        Text(
                                          nextEv.zhTitle,
                                          maxLines: 2,
                                          overflow: TextOverflow.ellipsis,
                                          style: TextStyle(
                                            fontSize: 14,
                                            fontWeight: FontWeight.w600,
                                            color: t.textPrimary,
                                          ),
                                        ),
                                      ],
                                    ),
                                  ),
                                  const SizedBox(width: 10),
                                  Icon(Icons.arrow_forward_rounded, color: t.accentOnContainer),
                                ],
                              ),
                            ),
                          ),
                        ),
                      ],
                    ],
                  ),

                  // Left-edge (30px) predictive-back gesture detector
                  Positioned(
                    left: 0,
                    top: 0,
                    bottom: 84,
                    width: 30,
                    child: GestureDetector(
                      behavior: HitTestBehavior.translucent,
                      onHorizontalDragStart: _onEdgeDragStart,
                      onHorizontalDragUpdate: _onEdgeDragUpdate,
                      onHorizontalDragEnd: _onEdgeDragEnd,
                    ),
                  ),

                  // Persistent Bottom Thumb Bar (AI pill + Bookmark + Source)
                  Positioned(
                    left: 0,
                    right: 0,
                    bottom: 0,
                    child: Container(
                      padding: EdgeInsets.fromLTRB(14, 10, 14, MediaQuery.paddingOf(context).bottom + 10),
                      decoration: BoxDecoration(
                        color: t.cardBg,
                        border: Border(top: BorderSide(color: t.borderSubtle)),
                      ),
                      child: Row(
                        children: [
                          Expanded(
                            child: Material(
                              color: t.accentContainer,
                              borderRadius: BorderRadius.circular(999),
                              child: InkWell(
                                borderRadius: BorderRadius.circular(999),
                                onTap: () {
                                  IntelHaptics.light();
                                  showM3EventAiSheet(
                                    context: context,
                                    event: ev,
                                    store: widget.store,
                                  );
                                },
                                child: Container(
                                  height: 44,
                                  padding: const EdgeInsets.symmetric(horizontal: 16),
                                  child: Row(
                                    children: [
                                      if (session.asking)
                                        SizedBox(
                                          width: 16,
                                          height: 16,
                                          child: CircularProgressIndicator(
                                            strokeWidth: 2,
                                            color: t.accentOnContainer,
                                          ),
                                        )
                                      else
                                        Icon(Icons.auto_awesome_rounded, size: 18, color: t.accentOnContainer),
                                      const SizedBox(width: 8),
                                      Expanded(
                                        child: Text(
                                          session.asking
                                              ? 'AI 正在后台生成深度研判…'
                                              : (session.threads.isNotEmpty
                                                  ? '继续追问 AI（已有 ${session.threads.length} 条对话）'
                                                  : '针对本事件追问 AI…'),
                                          maxLines: 1,
                                          overflow: TextOverflow.ellipsis,
                                          style: TextStyle(
                                            fontSize: 13.5,
                                            fontWeight: FontWeight.w600,
                                            color: t.accentOnContainer,
                                          ),
                                        ),
                                      ),
                                    ],
                                  ),
                                ),
                              ),
                            ),
                          ),
                          const SizedBox(width: 8),
                          IconButton.filledTonal(
                            onPressed: () => _toggleBookmark(ev),
                            icon: Icon(
                              ev.isBookmarked ? Icons.bookmark_rounded : Icons.bookmark_border_rounded,
                              color: ev.isBookmarked ? t.amber : t.textPrimary,
                            ),
                          ),
                          const SizedBox(width: 4),
                          IconButton.filledTonal(
                            onPressed: () => showOriginalSourceDialog(context, ev),
                            icon: const Icon(Icons.open_in_new_rounded, size: 20),
                          ),
                        ],
                      ),
                    ),
                  ),
                ],
              ),
            ),
          ),
        );
      },
    );
  }
}
