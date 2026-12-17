import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import '../core/fluid_motion.dart';
import '../core/models.dart';
import '../design/design_tokens.dart';
import '../design/motion_physics.dart';
import '../state/workspace_store.dart';
import '../widgets/score_tier_badge.dart';
import '../widgets/sliding_category_bar.dart';
import '../widgets/stock_watchlist_dialog.dart';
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
  bool get _isFirsthand => widget.store.intelFeedMode == IntelFeedMode.firsthand;

  @override
  void initState() {
    super.initState();
    widget.scrollController.addListener(_onScroll);
  }

  @override
  void didUpdateWidget(covariant WinUIFeedPane oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.scrollController != widget.scrollController) {
      oldWidget.scrollController.removeListener(_onScroll);
      widget.scrollController.addListener(_onScroll);
    }
  }

  @override
  void dispose() {
    widget.scrollController.removeListener(_onScroll);
    super.dispose();
  }

  void _onScroll() {
    if (!widget.scrollController.hasClients) return;
    final pos = widget.scrollController.position;
    if (_isFirsthand) {
      widget.store.setFirsthandScrolledDown(pos.pixels > 48);
      if (pos.pixels >= pos.maxScrollExtent - 260 &&
          widget.store.hasMoreFirsthand &&
          !widget.store.loadingMoreFirsthand) {
        widget.store.loadMoreFirsthand();
      }
    } else {
      widget.store.setLiveScrolledDown(pos.pixels > 48);
      if (pos.pixels >= pos.maxScrollExtent - 260 &&
          widget.store.hasMoreLive &&
          !widget.store.loadingMoreLive) {
        widget.store.loadMoreLive();
      }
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
    final isFirsthand = _isFirsthand;
    final events = isFirsthand ? store.visibleFirsthandEvents : store.visibleLiveEvents;
    final pendingCount = isFirsthand ? store.pendingFirsthandMatchingCount : store.pendingMatchingCount;
    final unreadOnly = isFirsthand ? store.firsthandUnreadOnly : store.liveUnreadOnly;
    final isLoading = isFirsthand ? store.loadingFirsthand : store.loadingLive;
    final isLoadingMore = isFirsthand ? store.loadingMoreFirsthand : store.loadingMoreLive;

    return RepaintBoundary(
      child: Container(
        decoration: BoxDecoration(
          color: t.layerBg,
          borderRadius: BorderRadius.circular(8),
          border: Border.all(color: t.borderSubtle, width: 1),
        ),
        child: Column(
        children: [
          // 1. Dedicated Feed Header ("全部实时 | 一手源" segmented switcher + utility buttons)
          Padding(
            padding: const EdgeInsets.fromLTRB(12, 10, 10, 8),
            child: Row(
              children: [
                _WinUIModeSwitcher(
                  mode: store.intelFeedMode,
                  hasLiveUnread: store.unreadLiveNavDot && isFirsthand,
                  hasFirsthandUnread: store.unreadFirsthandNavDot && !isFirsthand,
                  reducedMotion: store.reducedMotion,
                  onSelect: store.setIntelFeedMode,
                ),
                const Spacer(),
                if (isFirsthand) ...[
                  WinButton(
                    variant: WinButtonVariant.subtle,
                    height: 28,
                    icon: Icons.candlestick_chart_outlined,
                    label: store.stockWatchlist.isNotEmpty
                        ? '自选 ${store.stockWatchlist.length}'
                        : '关注股票',
                    tooltip: '管理一手源关注股票池（仅推自选股）',
                    onPressed: () => showStockWatchlistManager(
                      context,
                      store,
                      isDesktop: true,
                      onShowToast: widget.onShowToast,
                    ),
                  ),
                  const SizedBox(width: 2),
                ],
                WinButton(
                  variant: WinButtonVariant.subtle,
                  height: 28,
                  active: unreadOnly,
                  icon: unreadOnly ? Icons.mark_chat_unread_rounded : Icons.filter_list_rounded,
                  tooltip: unreadOnly ? '显示全部情报' : '仅看未读',
                  onPressed: () => isFirsthand
                      ? store.setFirsthandUnreadOnly(!unreadOnly)
                      : store.setLiveUnreadOnly(!unreadOnly),
                ),
                const SizedBox(width: 2),
                WinButton(
                  variant: WinButtonVariant.subtle,
                  height: 28,
                  icon: Icons.refresh_rounded,
                  tooltip: isFirsthand ? '刷新一手源 (R)' : '刷新实时流 (R)',
                  onPressed: isLoading
                      ? null
                      : () => isFirsthand ? store.refreshFirsthandEvents() : store.refreshLiveEvents(),
                ),
              ],
            ),
          ),

          // 2+3. Animated Mode Content (`全部实时` ↔ `一手源`)
          Expanded(
            child: ClipRect(
              child: AnimatedSwitcher(
                duration: store.reducedMotion ? Duration.zero : const Duration(milliseconds: 220),
                switchInCurve: MotionPhysics.fluentStandard,
                switchOutCurve: Curves.easeInCubic,
                transitionBuilder: (child, anim) {
                  if (store.reducedMotion) return child;
                  final entering = child.key == ValueKey<IntelFeedMode>(store.intelFeedMode);
                  final fromRight = store.intelFeedMode == IntelFeedMode.firsthand;
                  final beginOffset = entering
                      ? Offset(fromRight ? 0.05 : -0.05, 0)
                      : Offset(fromRight ? -0.05 : 0.05, 0);
                  return FadeTransition(
                    opacity: anim,
                    child: SlideTransition(
                      position: Tween<Offset>(begin: beginOffset, end: Offset.zero).animate(anim),
                      child: child,
                    ),
                  );
                },
                child: Column(
                  key: ValueKey<IntelFeedMode>(store.intelFeedMode),
                  children: [
                    // 2. Dedicated 28px SelectorBar Row
                    Container(
                      width: double.infinity,
                      padding: const EdgeInsets.fromLTRB(12, 0, 12, 8),
                      decoration: BoxDecoration(
                        border: Border(bottom: BorderSide(color: t.borderSubtle)),
                      ),
                      child: isFirsthand
                          ? SlidingPillTabBar<FirsthandFilterTab>(
                              values: FirsthandFilterTab.values,
                              activeValue: store.firsthandTab,
                              labelOf: (tab) => tab.label,
                              reducedMotion: store.reducedMotion,
                              isDesktop: true,
                              onSelect: (tab) => store.setFirsthandTab(tab),
                            )
                          : SlidingCategoryBar(
                              activeTab: store.liveTab,
                              reducedMotion: store.reducedMotion,
                              isDesktop: true,
                              onSelect: (tab) => store.setLiveTab(tab),
                            ),
                    ),

                    if (!isFirsthand && store.loadError != null)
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
                          Icon(
                            isFirsthand ? Icons.sensors_outlined : Icons.inbox_outlined,
                            size: 30,
                            color: t.textTertiary,
                          ),
                          const SizedBox(height: 8),
                          Text(
                            isLoading
                                ? (isFirsthand ? '正在加载一手权威源…' : '正在加载实时情报…')
                                : (unreadOnly
                                    ? '当前分类下暂无未读情报'
                                    : (isFirsthand ? '暂无一手源新动态，官方源持续秒级监测中' : '当前分类暂无情报')),
                            textAlign: TextAlign.center,
                            style: TextStyle(fontSize: 13, color: t.textSecondary),
                          ),
                          if (unreadOnly) ...[
                            const SizedBox(height: 10),
                            WinButton(
                              label: '查看全部情报',
                              onPressed: () => isFirsthand
                                  ? store.setFirsthandUnreadOnly(false)
                                  : store.setLiveUnreadOnly(false),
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
                      itemCount: events.length + (isLoadingMore ? 1 : 0),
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
                            if (isFirsthand) {
                              store.flushPendingFirsthandEvents();
                            } else {
                              store.flushPendingEvents();
                            }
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
                                  isFirsthand
                                      ? '新增 $pendingCount 条一手情报，点击查看'
                                      : '新增 $pendingCount 条突发，点击查看',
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
                        if (ev.isFirsthand) ...[
                          const SizedBox(width: 6),
                          Expanded(
                            child: Align(
                              alignment: Alignment.centerLeft,
                              child: Container(
                                padding: const EdgeInsets.symmetric(horizontal: 5, vertical: 1),
                                decoration: BoxDecoration(
                                  color: t.accentSoft,
                                  borderRadius: BorderRadius.circular(4),
                                ),
                                child: Text(
                                  ev.sourceName.startsWith('一手 · ')
                                      ? ev.sourceName.substring('一手 · '.length)
                                      : '一手',
                                  maxLines: 1,
                                  overflow: TextOverflow.ellipsis,
                                  style: TextStyle(
                                    fontSize: 10.5,
                                    fontWeight: t.wSemiBold,
                                    color: t.accent,
                                  ),
                                ),
                              ),
                            ),
                          ),
                          const SizedBox(width: 6),
                        ] else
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

class _WinUIModeSwitcher extends StatelessWidget {
  const _WinUIModeSwitcher({
    required this.mode,
    required this.hasLiveUnread,
    required this.hasFirsthandUnread,
    required this.reducedMotion,
    required this.onSelect,
  });

  final IntelFeedMode mode;
  final bool hasLiveUnread;
  final bool hasFirsthandUnread;
  final bool reducedMotion;
  final ValueChanged<IntelFeedMode> onSelect;

  static const double _slotW = 90.0;

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final isFirsthand = mode == IntelFeedMode.firsthand;
    final slideDur = reducedMotion ? Duration.zero : MotionPhysics.winuiSelectorSlide;

    return Container(
      height: 30,
      width: _slotW * 2 + 7,
      padding: const EdgeInsets.all(2.5),
      decoration: BoxDecoration(
        color: t.surfaceLow,
        borderRadius: BorderRadius.circular(6),
        border: Border.all(color: t.borderSubtle),
      ),
      child: Stack(
        children: [
          AnimatedAlign(
            duration: slideDur,
            curve: MotionPhysics.fluentStandard,
            alignment: isFirsthand ? Alignment.centerRight : Alignment.centerLeft,
            child: Container(
              width: _slotW,
              height: double.infinity,
              decoration: BoxDecoration(
                color: t.cardBg,
                borderRadius: BorderRadius.circular(4),
                boxShadow: [
                  BoxShadow(
                    color: Colors.black.withValues(alpha: 0.06),
                    blurRadius: 3,
                    offset: const Offset(0, 1),
                  ),
                ],
              ),
            ),
          ),
          Row(
            children: [
              _buildSegment(
                context,
                label: '全部实时',
                icon: Icons.bolt_rounded,
                selected: !isFirsthand,
                showDot: hasLiveUnread,
                onTap: () => onSelect(IntelFeedMode.all),
              ),
              _buildSegment(
                context,
                label: '一手源',
                icon: Icons.sensors_rounded,
                selected: isFirsthand,
                showDot: hasFirsthandUnread,
                onTap: () => onSelect(IntelFeedMode.firsthand),
              ),
            ],
          ),
        ],
      ),
    );
  }

  Widget _buildSegment(
    BuildContext context, {
    required String label,
    required IconData icon,
    required bool selected,
    required bool showDot,
    required VoidCallback onTap,
  }) {
    final t = context.intelTokens;
    return MouseRegion(
      cursor: SystemMouseCursors.click,
      child: GestureDetector(
        behavior: HitTestBehavior.opaque,
        onTap: onTap,
        child: SizedBox(
          width: _slotW,
          height: double.infinity,
          child: Row(
            mainAxisAlignment: MainAxisAlignment.center,
            children: [
              Icon(icon, size: 13.5, color: selected ? t.accent : t.textSecondary),
              const SizedBox(width: 4),
              Text(
                label,
                style: TextStyle(
                  fontSize: 12.5,
                  fontWeight: selected ? t.wSemiBold : t.wMedium,
                  fontVariations: selected ? t.varSemiBold : t.varMedium,
                  color: selected ? t.textPrimary : t.textSecondary,
                ),
              ),
              if (showDot) ...[
                const SizedBox(width: 4),
                Container(
                  width: 6,
                  height: 6,
                  decoration: BoxDecoration(color: t.amber, shape: BoxShape.circle),
                ),
              ],
            ],
          ),
        ),
      ),
    );
  }
}
