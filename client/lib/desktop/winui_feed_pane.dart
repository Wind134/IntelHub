import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import '../core/fluid_motion.dart';
import '../core/models.dart';
import '../design/design_tokens.dart';
import '../state/workspace_store.dart';
import '../widgets/score_tier_badge.dart';
import '../widgets/sliding_category_bar.dart';
import 'winui_controls.dart';

/// WinUI 3 Desktop Live Feed Pane (380px elevated rounded layer panel).
/// Matches `.feed-pane` in `informationhub_winui_3.html` 1:1:
/// - Dedicated header row ("实时突发流" + unread toggle + refresh icon button)
/// - Dedicated 28px SelectorBar row where all 6 categories fit cleanly
/// - Floating anti-jump new-events pill centered over the feed
/// - Cards with subtle blue selection tint + 3px left inset accent bar (NO heavy full outline),
///   plain secondary category label, 6px unread dot beside title, and 2-line summary excerpt.
class WinUIFeedPane extends StatefulWidget {
  const WinUIFeedPane({
    super.key,
    required this.store,
    required this.scrollController,
    required this.onSelectEvent,
    required this.onToggleBookmark,
    required this.onOpenSource,
    required this.onAskEvent,
    required this.onShowToast,
  });

  final IntelWorkspaceStore store;
  final ScrollController scrollController;
  final ValueChanged<IntelEvent> onSelectEvent;
  final ValueChanged<IntelEvent> onToggleBookmark;
  final ValueChanged<IntelEvent> onOpenSource;
  final ValueChanged<IntelEvent> onAskEvent;
  final void Function(String message, {String? actionLabel, VoidCallback? onAction}) onShowToast;

  @override
  State<WinUIFeedPane> createState() => _WinUIFeedPaneState();
}

class _WinUIFeedPaneState extends State<WinUIFeedPane> {
  @override
  void initState() {
    super.initState();
    widget.scrollController.addListener(_onScroll);
  }

  @override
  void dispose() {
    widget.scrollController.removeListener(_onScroll);
    super.dispose();
  }

  void _onScroll() {
    if (!widget.scrollController.hasClients) return;
    final pos = widget.scrollController.position;
    widget.store.setLiveScrolledDown(pos.pixels > 48);
    if (pos.pixels >= pos.maxScrollExtent - 260 &&
        widget.store.hasMoreLive &&
        !widget.store.loadingMoreLive) {
      widget.store.loadMoreLive();
    }
  }

  Future<void> _showContextMenu(BuildContext context, Offset globalPos, IntelEvent ev) async {
    final t = context.intelTokens;
    final isRead = widget.store.isRead(ev.id);
    final overlay = Overlay.of(context).context.findRenderObject() as RenderBox;
    final chosen = await showMenu<String>(
      context: context,
      position: RelativeRect.fromRect(
        Rect.fromLTWH(globalPos.dx, globalPos.dy, 1, 1),
        Offset.zero & overlay.size,
      ),
      color: t.cardBg,
      elevation: 10,
      shape: RoundedRectangleBorder(
        borderRadius: BorderRadius.circular(8),
        side: BorderSide(color: t.borderControl),
      ),
      items: [
        PopupMenuItem(
          value: 'read',
          height: 34,
          child: _FlyoutRow(
            label: isRead ? '标为未读' : '标为已读',
          ),
        ),
        PopupMenuItem(
          value: 'bookmark',
          height: 34,
          child: _FlyoutRow(
            label: ev.isBookmarked ? '取消收藏' : '收藏事件',
            shortcut: 'B',
          ),
        ),
        const PopupMenuDivider(height: 6),
        PopupMenuItem(
          value: 'source',
          height: 34,
          child: const _FlyoutRow(
            label: '打开原文预览',
            shortcut: 'O',
          ),
        ),
        PopupMenuItem(
          value: 'copy',
          height: 34,
          child: const _FlyoutRow(
            label: '复制摘要',
          ),
        ),
        PopupMenuItem(
          value: 'ask',
          height: 34,
          child: const _FlyoutRow(
            label: '针对此事件追问',
            shortcut: '/',
            accent: true,
          ),
        ),
      ],
    );
    if (chosen == null || !mounted) return;
    switch (chosen) {
      case 'read':
        final nowRead = await widget.store.toggleRead(ev.id);
        widget.onShowToast(nowRead ? '已标为已读' : '已标为未读');
      case 'bookmark':
        widget.onToggleBookmark(ev);
      case 'source':
        widget.onOpenSource(ev);
      case 'copy':
        final text = ev.summary.isNotEmpty ? '${ev.zhTitle}\n\n${ev.summary}' : ev.zhTitle;
        await Clipboard.setData(ClipboardData(text: text));
        widget.onShowToast('已复制情报摘要');
      case 'ask':
        widget.onSelectEvent(ev);
        widget.onAskEvent(ev);
    }
  }

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final store = widget.store;
    final events = store.visibleLiveEvents;
    final pendingCount = store.pendingMatchingCount;

    return RepaintBoundary(
      child: Container(
        decoration: BoxDecoration(
          color: t.layerBg,
          borderRadius: BorderRadius.circular(8),
          border: Border.all(color: t.borderSubtle, width: 1),
        ),
        child: Column(
        children: [
          // 1. Dedicated Feed Header ("实时突发流" + utility icon buttons)
          Padding(
            padding: const EdgeInsets.fromLTRB(16, 12, 10, 6),
            child: Row(
              children: [
                Text(
                  '实时突发流',
                  style: TextStyle(
                    fontSize: 16,
                    fontWeight: t.wSemiBold,
                    fontVariations: t.varSemiBold,
                    color: t.textPrimary,
                  ),
                ),
                const Spacer(),
                WinButton(
                  variant: WinButtonVariant.subtle,
                  height: 28,
                  active: store.liveUnreadOnly,
                  icon: store.liveUnreadOnly ? Icons.mark_chat_unread_rounded : Icons.filter_list_rounded,
                  tooltip: store.liveUnreadOnly ? '显示全部情报' : '仅看未读',
                  onPressed: () => store.setLiveUnreadOnly(!store.liveUnreadOnly),
                ),
                const SizedBox(width: 2),
                WinButton(
                  variant: WinButtonVariant.subtle,
                  height: 28,
                  icon: Icons.refresh_rounded,
                  tooltip: '刷新实时流 (R)',
                  onPressed: store.loadingLive ? null : () => store.refreshLiveEvents(),
                ),
              ],
            ),
          ),

          // 2. Dedicated 28px SelectorBar Row
          Container(
            width: double.infinity,
            padding: const EdgeInsets.fromLTRB(12, 0, 12, 8),
            decoration: BoxDecoration(
              border: Border(bottom: BorderSide(color: t.borderSubtle)),
            ),
            child: SlidingCategoryBar(
              activeTab: store.liveTab,
              reducedMotion: store.reducedMotion,
              isDesktop: true,
              onSelect: (tab) => store.setLiveTab(tab),
            ),
          ),

          if (store.loadError != null)
            Container(
              width: double.infinity,
              padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 7),
              color: t.danger.withValues(alpha: 0.08),
              child: Text(
                store.loadError!,
                style: TextStyle(fontSize: 12, color: t.danger),
                maxLines: 2,
                overflow: TextOverflow.ellipsis,
              ),
            ),

          // 3. Feed List + Floating Anti-Jump Pill
          Expanded(
            child: Stack(
              children: [
                if (events.isEmpty)
                  Center(
                    child: Padding(
                      padding: const EdgeInsets.all(24),
                      child: Column(
                        mainAxisSize: MainAxisSize.min,
                        children: [
                          Icon(Icons.inbox_outlined, size: 30, color: t.textTertiary),
                          const SizedBox(height: 8),
                          Text(
                            store.loadingLive
                                ? '正在加载实时情报…'
                                : (store.liveUnreadOnly ? '当前分类下暂无未读情报' : '当前分类暂无情报'),
                            style: TextStyle(fontSize: 13, color: t.textSecondary),
                          ),
                          if (store.liveUnreadOnly) ...[
                            const SizedBox(height: 10),
                            WinButton(
                              label: '查看全部情报',
                              onPressed: () => store.setLiveUnreadOnly(false),
                            ),
                          ],
                        ],
                      ),
                    ),
                  )
                else
                  FluidScrollArea(
                    controller: widget.scrollController,
                    child: ListView.separated(
                      controller: widget.scrollController,
                      padding: const EdgeInsets.fromLTRB(10, 8, 10, 16),
                      itemCount: events.length + (store.loadingMoreLive ? 1 : 0),
                      separatorBuilder: (_, __) => const SizedBox(height: 6),
                      itemBuilder: (ctx, i) {
                        if (i >= events.length) {
                          return Padding(
                            padding: const EdgeInsets.symmetric(vertical: 12),
                            child: Center(
                              child: SizedBox(
                                width: 16,
                                height: 16,
                                child: CircularProgressIndicator(strokeWidth: 1.8, color: t.accent),
                              ),
                            ),
                          );
                        }
                        final ev = events[i];
                        final selected = store.selectedEvent?.id == ev.id;
                        final isRead = store.isRead(ev.id);
                        return _WinUIEventCard(
                          event: ev,
                          selected: selected,
                          isRead: isRead,
                          onTap: () => widget.onSelectEvent(ev),
                          onSecondaryTapDown: (d) => _showContextMenu(ctx, d.globalPosition, ev),
                          onToggleBookmark: () => widget.onToggleBookmark(ev),
                        );
                      },
                    ),
                  ),

                // Floating New Events Pill (matching `.new-events-banner`)
                if (pendingCount > 0)
                  Positioned(
                    top: 10,
                    left: 0,
                    right: 0,
                    child: Center(
                      child: MouseRegion(
                        cursor: SystemMouseCursors.click,
                        child: GestureDetector(
                          onTap: () {
                            store.flushPendingEvents();
                            if (widget.scrollController.hasClients) {
                              widget.scrollController.animateTo(
                                0,
                                duration: const Duration(milliseconds: 180),
                                curve: Curves.easeOutCubic,
                              );
                            }
                          },
                          child: Container(
                            height: 30,
                            padding: const EdgeInsets.symmetric(horizontal: 13),
                            decoration: BoxDecoration(
                              color: t.accent,
                              borderRadius: BorderRadius.circular(99),
                              boxShadow: [
                                BoxShadow(
                                  color: Colors.black.withValues(alpha: 0.14),
                                  blurRadius: 12,
                                  offset: const Offset(0, 4),
                                ),
                              ],
                            ),
                            child: Row(
                              mainAxisSize: MainAxisSize.min,
                              children: [
                                Icon(Icons.arrow_upward_rounded, size: 13, color: t.onAccent),
                                const SizedBox(width: 5),
                                Text(
                                  '新增 $pendingCount 条突发，点击查看',
                                  style: TextStyle(
                                    fontSize: 12,
                                    fontWeight: FontWeight.w600,
                                    color: t.onAccent,
                                  ),
                                ),
                              ],
                            ),
                          ),
                        ),
                      ),
                    ),
                  ),
              ],
            ),
          ),
        ],
      ),
      ),
    );
  }
}

class _WinUIEventCard extends StatefulWidget {
  const _WinUIEventCard({
    required this.event,
    required this.selected,
    required this.isRead,
    required this.onTap,
    required this.onSecondaryTapDown,
    required this.onToggleBookmark,
  });

  final IntelEvent event;
  final bool selected;
  final bool isRead;
  final VoidCallback onTap;
  final GestureTapDownCallback onSecondaryTapDown;
  final VoidCallback onToggleBookmark;

  @override
  State<_WinUIEventCard> createState() => _WinUIEventCardState();
}

class _WinUIEventCardState extends State<_WinUIEventCard> {
  bool _hovered = false;
  bool _bmHovered = false;

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final ev = widget.event;
    final bg = widget.selected ? t.selectedBg : (_hovered ? t.hoverBg : t.cardBg);
    final borderColor = widget.selected
        ? t.accent.withValues(alpha: 0.18)
        : (_hovered ? t.borderControl : t.borderSubtle);
    final showBm = ev.isBookmarked || _hovered || widget.selected;
    final bmIconColor = ev.isBookmarked
        ? t.amberBar
        : (showBm ? (_bmHovered ? t.textPrimary : t.textTertiary) : Colors.transparent);

    return RepaintBoundary(
      child: MouseRegion(
        cursor: SystemMouseCursors.click,
        onEnter: (_) => setState(() => _hovered = true),
        onExit: (_) => setState(() => _hovered = false),
        child: GestureDetector(
          onTap: widget.onTap,
          onSecondaryTapDown: widget.onSecondaryTapDown,
          child: Stack(
            children: [
              AnimatedContainer(
                duration: const Duration(milliseconds: 140),
                curve: Curves.easeOutCubic,
                width: double.infinity,
                padding: const EdgeInsets.fromLTRB(14, 10, 10, 10),
                decoration: BoxDecoration(
                  color: bg,
                  borderRadius: BorderRadius.circular(8),
                  border: Border.all(color: borderColor, width: 1),
                ),
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    // Top meta row: ScoreBadge + plain Category text ... time + fixed-width bookmark slot (zero layout shift on hover)
                    Row(
                      children: [
                        ScoreTierBadge(score: ev.score, compact: true),
                        const SizedBox(width: 6),
                        Text(
                          ev.categoryLabel,
                          style: TextStyle(
                            fontSize: 12,
                            fontWeight: t.wMedium,
                            fontVariations: t.varMedium,
                            color: t.textSecondary,
                          ),
                        ),
                        const Spacer(),
                        Text(
                          formatRelativeTime(ev.publishedAt),
                          style: TextStyle(
                            fontSize: 12,
                            fontVariations: t.varRegular,
                            color: t.textTertiary,
                            fontFeatures: const [FontFeature.tabularFigures()],
                          ),
                        ),
                        const SizedBox(width: 4),
                        IgnorePointer(
                          ignoring: !showBm,
                          child: MouseRegion(
                            cursor: showBm ? SystemMouseCursors.click : SystemMouseCursors.basic,
                            onEnter: (_) => setState(() => _bmHovered = true),
                            onExit: (_) => setState(() => _bmHovered = false),
                            child: GestureDetector(
                              onTap: widget.onToggleBookmark,
                              child: AnimatedContainer(
                                duration: const Duration(milliseconds: 120),
                                curve: Curves.easeOutCubic,
                                width: 22,
                                height: 22,
                                decoration: BoxDecoration(
                                  color: showBm && _bmHovered ? t.surfaceSubtleHover : Colors.transparent,
                                  borderRadius: BorderRadius.circular(4),
                                ),
                                alignment: Alignment.center,
                                child: TweenAnimationBuilder<Color?>(
                                  tween: ColorTween(end: bmIconColor),
                                  duration: const Duration(milliseconds: 140),
                                  curve: Curves.easeOutCubic,
                                  builder: (_, color, __) => Icon(
                                    ev.isBookmarked ? Icons.bookmark_rounded : Icons.bookmark_border_rounded,
                                    size: 14,
                                    color: color,
                                  ),
                                ),
                              ),
                            ),
                          ),
                        ),
                      ],
                    ),
                    const SizedBox(height: 5),

                    // Title row with 6px blue unread dot aligned next to first line
                    Row(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        if (!widget.isRead)
                          Container(
                            width: 6,
                            height: 6,
                            margin: const EdgeInsets.only(top: 6.5, right: 6),
                            decoration: BoxDecoration(color: t.accent, shape: BoxShape.circle),
                          ),
                        Expanded(
                          child: Text(
                            ev.zhTitle,
                            maxLines: 2,
                            overflow: TextOverflow.ellipsis,
                            style: TextStyle(
                              fontSize: 14,
                              height: 1.44,
                              fontWeight: (widget.selected || !widget.isRead) ? t.wSemiBold : t.wMedium,
                              fontVariations: (widget.selected || !widget.isRead) ? t.varSemiBold : t.varMedium,
                              color: (widget.selected || !widget.isRead) ? t.textPrimary : t.readTitle,
                            ),
                          ),
                        ),
                      ],
                    ),

                    // 2-line summary excerpt (matching `.card-summary`)
                    if (ev.summary.isNotEmpty) ...[
                      const SizedBox(height: 4),
                      Text(
                        ev.summary.replaceAll(RegExp(r'\s+'), ' ').trim(),
                        maxLines: 2,
                        overflow: TextOverflow.ellipsis,
                        style: TextStyle(
                          fontSize: 12.5,
                          height: 1.5,
                          fontVariations: t.varRegular,
                          color: t.textSecondary,
                        ),
                      ),
                    ],
                  ],
                ),
              ),

              // WinUI 3 signature 3px inset left accent pill on selected card
              if (widget.selected)
                Positioned(
                  left: 0,
                  top: 10,
                  bottom: 10,
                  child: Container(
                    width: 3,
                    decoration: BoxDecoration(
                      color: t.accent,
                      borderRadius: const BorderRadius.horizontal(right: Radius.circular(3)),
                    ),
                  ),
                ),
            ],
          ),
        ),
      ),
    );
  }
}

class _FlyoutRow extends StatelessWidget {
  const _FlyoutRow({
    required this.label,
    this.shortcut,
    this.accent = false,
  });

  final String label;
  final String? shortcut;
  final bool accent;

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    return Row(
      children: [
        Expanded(
          child: Text(
            label,
            style: TextStyle(
              fontSize: 12.5,
              fontWeight: accent ? FontWeight.w600 : FontWeight.w400,
              color: accent ? t.accent : t.textPrimary,
            ),
          ),
        ),
        if (shortcut != null)
          Text(
            shortcut!,
            style: TextStyle(fontSize: 11, color: t.textTertiary, fontFamily: 'Consolas'),
          ),
      ],
    );
  }
}
