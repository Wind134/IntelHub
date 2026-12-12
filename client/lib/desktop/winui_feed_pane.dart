import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import '../core/fluid_motion.dart';
import '../core/models.dart';
import '../design/design_tokens.dart';
import '../state/workspace_store.dart';
import '../widgets/score_tier_badge.dart';
import '../widgets/sliding_category_bar.dart';

/// WinUI 3 Desktop Live Feed Pane (380px elevated rounded layer surface).
/// Features 0ms instant selection, pending-push buffer banner, unread indicator dot,
/// read title attenuation, and native right-click MenuFlyout.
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
      elevation: 8,
      shape: RoundedRectangleBorder(
        borderRadius: BorderRadius.circular(8),
        side: BorderSide(color: t.borderSubtle),
      ),
      items: [
        PopupMenuItem(
          value: 'read',
          height: 36,
          child: _FlyoutRow(
            icon: isRead ? Icons.mark_email_unread_outlined : Icons.done_all_rounded,
            label: isRead ? '标为未读' : '标为已读',
          ),
        ),
        PopupMenuItem(
          value: 'bookmark',
          height: 36,
          child: _FlyoutRow(
            icon: ev.isBookmarked ? Icons.bookmark_remove_outlined : Icons.bookmark_add_outlined,
            label: ev.isBookmarked ? '取消收藏' : '加入收藏',
            shortcut: 'B',
          ),
        ),
        PopupMenuItem(
          value: 'source',
          height: 36,
          child: const _FlyoutRow(
            icon: Icons.open_in_new_rounded,
            label: '查看原文',
            shortcut: 'O',
          ),
        ),
        PopupMenuItem(
          value: 'copy',
          height: 36,
          child: const _FlyoutRow(
            icon: Icons.content_copy_rounded,
            label: '复制摘要',
          ),
        ),
        const PopupMenuDivider(height: 6),
        PopupMenuItem(
          value: 'ask',
          height: 36,
          child: _FlyoutRow(
            icon: Icons.auto_awesome_rounded,
            label: '针对本事件追问 AI',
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

    return Container(
      decoration: BoxDecoration(
        color: t.layerBg,
        borderRadius: BorderRadius.circular(8),
        border: Border.all(color: t.borderSubtle, width: 1),
      ),
      clipBehavior: Clip.antiAlias,
      child: Column(
        children: [
          // Top SelectorBar + Utility Actions
          Container(
            padding: const EdgeInsets.fromLTRB(10, 8, 8, 8),
            decoration: BoxDecoration(
              color: t.cardBg,
              border: Border(bottom: BorderSide(color: t.borderSubtle)),
            ),
            child: SlidingCategoryBar(
              activeTab: store.liveTab,
              reducedMotion: store.reducedMotion,
              isDesktop: true,
              onSelect: (tab) => store.setLiveTab(tab),
              trailing: Row(
                mainAxisSize: MainAxisSize.min,
                children: [
                  Tooltip(
                    message: store.liveUnreadOnly ? '显示全部情报' : '仅看未读',
                    child: InkWell(
                      borderRadius: BorderRadius.circular(5),
                      onTap: () => store.setLiveUnreadOnly(!store.liveUnreadOnly),
                      child: Container(
                        width: 28,
                        height: 28,
                        decoration: BoxDecoration(
                          color: store.liveUnreadOnly ? t.accentSoft : Colors.transparent,
                          borderRadius: BorderRadius.circular(5),
                        ),
                        child: Icon(
                          store.liveUnreadOnly ? Icons.mark_chat_unread_rounded : Icons.filter_list_rounded,
                          size: 15,
                          color: store.liveUnreadOnly ? t.accent : t.textSecondary,
                        ),
                      ),
                    ),
                  ),
                  const SizedBox(width: 2),
                  Tooltip(
                    message: '刷新情报流 (R)',
                    child: InkWell(
                      borderRadius: BorderRadius.circular(5),
                      onTap: store.loadingLive ? null : () => store.refreshLiveEvents(),
                      child: SizedBox(
                        width: 28,
                        height: 28,
                        child: store.loadingLive
                            ? Padding(
                                padding: const EdgeInsets.all(7),
                                child: CircularProgressIndicator(strokeWidth: 1.8, color: t.accent),
                              )
                            : Icon(Icons.refresh_rounded, size: 16, color: t.textSecondary),
                      ),
                    ),
                  ),
                ],
              ),
            ),
          ),

          // Pending New Push Banner
          if (pendingCount > 0)
            Material(
              color: t.accentSoft,
              child: InkWell(
                onTap: () {
                  store.flushPendingEvents();
                  if (widget.scrollController.hasClients) {
                    widget.scrollController.animateTo(
                      0,
                      duration: const Duration(milliseconds: 200),
                      curve: Curves.easeOutCubic,
                    );
                  }
                },
                child: Container(
                  width: double.infinity,
                  padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 7),
                  decoration: BoxDecoration(
                    border: Border(bottom: BorderSide(color: t.accent.withValues(alpha: 0.25))),
                  ),
                  child: Row(
                    mainAxisAlignment: MainAxisAlignment.center,
                    children: [
                      Icon(Icons.arrow_upward_rounded, size: 14, color: t.accent),
                      const SizedBox(width: 6),
                      Text(
                        '有 $pendingCount 条新突发 · 点击插入顶部',
                        style: TextStyle(fontSize: 12, fontWeight: FontWeight.w600, color: t.accent),
                      ),
                    ],
                  ),
                ),
              ),
            ),

          if (store.loadError != null)
            Container(
              width: double.infinity,
              padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 8),
              color: t.danger.withValues(alpha: 0.1),
              child: Text(
                store.loadError!,
                style: TextStyle(fontSize: 12, color: t.danger),
                maxLines: 2,
                overflow: TextOverflow.ellipsis,
              ),
            ),

          // Feed List
          Expanded(
            child: events.isEmpty
                ? Center(
                    child: Padding(
                      padding: const EdgeInsets.all(24),
                      child: Column(
                        mainAxisSize: MainAxisSize.min,
                        children: [
                          Icon(Icons.inbox_outlined, size: 32, color: t.textTertiary),
                          const SizedBox(height: 8),
                          Text(
                            store.loadingLive
                                ? '正在加载实时情报…'
                                : (store.liveUnreadOnly ? '当前分类下暂无未读情报' : '当前分类暂无情报'),
                            style: TextStyle(fontSize: 13, color: t.textSecondary),
                          ),
                          if (store.liveUnreadOnly) ...[
                            const SizedBox(height: 8),
                            TextButton(
                              onPressed: () => store.setLiveUnreadOnly(false),
                              child: const Text('查看全部情报'),
                            ),
                          ],
                        ],
                      ),
                    ),
                  )
                : FluidScrollArea(
                    controller: widget.scrollController,
                    child: ListView.separated(
                      controller: widget.scrollController,
                      padding: const EdgeInsets.all(8),
                      itemCount: events.length + (store.loadingMoreLive ? 1 : 0),
                      separatorBuilder: (_, __) => const SizedBox(height: 6),
                      itemBuilder: (ctx, i) {
                        if (i >= events.length) {
                          return Padding(
                            padding: const EdgeInsets.symmetric(vertical: 12),
                            child: Center(
                              child: SizedBox(
                                width: 18,
                                height: 18,
                                child: CircularProgressIndicator(strokeWidth: 2, color: t.accent),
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
          ),
        ],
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

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final ev = widget.event;
    final isHigh = ev.score >= 8;

    final bg = widget.selected
        ? t.selectedBg
        : (_hovered ? t.hoverBg : t.cardBg);

    return MouseRegion(
      cursor: SystemMouseCursors.click,
      onEnter: (_) => setState(() => _hovered = true),
      onExit: (_) => setState(() => _hovered = false),
      child: GestureDetector(
        onTap: widget.onTap,
        onSecondaryTapDown: widget.onSecondaryTapDown,
        child: Container(
          decoration: BoxDecoration(
            color: bg,
            borderRadius: BorderRadius.circular(8),
            border: widget.selected
                ? Border.all(color: t.accent.withValues(alpha: 0.48), width: 1)
                : t.cardBorder(),
          ),
          clipBehavior: Clip.antiAlias,
          child: IntrinsicHeight(
            child: Row(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                if (isHigh)
                  Container(
                    width: 3.5,
                    color: t.amber,
                  ),
                Expanded(
                  child: Padding(
                    padding: EdgeInsets.fromLTRB(isHigh ? 9.5 : 12, 9, 10, 9),
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Row(
                          children: [
                            if (!widget.isRead) ...[
                              Container(
                                width: 6.5,
                                height: 6.5,
                                decoration: BoxDecoration(
                                  color: t.accent,
                                  shape: BoxShape.circle,
                                ),
                              ),
                              const SizedBox(width: 6),
                            ],
                            ScoreTierBadge(score: ev.score, compact: true),
                            const SizedBox(width: 6),
                            CategoryTagChip(label: ev.shortCategoryLabel, compact: true),
                            const Spacer(),
                            Text(
                              formatRelativeTime(ev.publishedAt),
                              style: TextStyle(fontSize: 11, color: t.textTertiary),
                            ),
                            if (ev.isBookmarked || _hovered || widget.selected) ...[
                              const SizedBox(width: 4),
                              InkWell(
                                borderRadius: BorderRadius.circular(4),
                                onTap: widget.onToggleBookmark,
                                child: Padding(
                                  padding: const EdgeInsets.all(2),
                                  child: Icon(
                                    ev.isBookmarked ? Icons.bookmark_rounded : Icons.bookmark_border_rounded,
                                    size: 14.5,
                                    color: ev.isBookmarked ? t.amber : t.textTertiary,
                                  ),
                                ),
                              ),
                            ],
                          ],
                        ),
                        const SizedBox(height: 6),
                        Text(
                          ev.zhTitle,
                          maxLines: 2,
                          overflow: TextOverflow.ellipsis,
                          style: TextStyle(
                            fontSize: 13.5,
                            height: 1.4,
                            fontWeight: widget.isRead ? FontWeight.w400 : FontWeight.w600,
                            color: widget.isRead ? t.readTitle : t.textPrimary,
                          ),
                        ),
                        if (ev.sourceName.isNotEmpty || ev.entities.isNotEmpty) ...[
                          const SizedBox(height: 5),
                          Row(
                            children: [
                              if (ev.sourceName.isNotEmpty)
                                Flexible(
                                  child: Text(
                                    ev.sourceName,
                                    maxLines: 1,
                                    overflow: TextOverflow.ellipsis,
                                    style: TextStyle(fontSize: 11.5, color: t.textTertiary),
                                  ),
                                ),
                              if (ev.entities.isNotEmpty) ...[
                                if (ev.sourceName.isNotEmpty)
                                  Text(' · ', style: TextStyle(fontSize: 11.5, color: t.textTertiary)),
                                Flexible(
                                  child: Text(
                                    ev.entities.take(2).join(' / '),
                                    maxLines: 1,
                                    overflow: TextOverflow.ellipsis,
                                    style: TextStyle(fontSize: 11.5, color: t.textSecondary),
                                  ),
                                ),
                              ],
                            ],
                          ),
                        ],
                      ],
                    ),
                  ),
                ),
              ],
            ),
          ),
        ),
      ),
    );
  }
}

class _FlyoutRow extends StatelessWidget {
  const _FlyoutRow({
    required this.icon,
    required this.label,
    this.shortcut,
    this.accent = false,
  });

  final IconData icon;
  final String label;
  final String? shortcut;
  final bool accent;

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final fg = accent ? t.accent : t.textPrimary;
    return Row(
      children: [
        Icon(icon, size: 15, color: fg),
        const SizedBox(width: 9),
        Expanded(
          child: Text(
            label,
            style: TextStyle(fontSize: 13, fontWeight: accent ? FontWeight.w600 : FontWeight.w400, color: fg),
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
