import 'package:flutter/material.dart';

import '../core/models.dart';
import '../desktop/winui_detail_pane.dart';
import '../design/design_tokens.dart';
import '../design/motion_physics.dart';
import '../state/workspace_store.dart';
import '../widgets/sliding_category_bar.dart';
import 'm3_detail_page.dart';
import 'm3_sheets.dart';
import 'm3_swipe_card.dart';

/// Android Material 3 Expressive Live Feed Page:
/// - Collapsing TopAppBar (52px -> 0 on scroll down, instant reveal on slight scroll up)
/// - Inline search bar + unread-only filter
/// - Sticky spring SlidingCategoryBar
/// - Floating `↑ 新增 N 条突发` pill
/// - Dual gesture mode: Card Swipe mode OR Horizontal Category PageView mode
class M3LivePage extends StatefulWidget {
  const M3LivePage({
    super.key,
    required this.store,
    required this.scrollController,
  });

  final IntelWorkspaceStore store;
  final ScrollController scrollController;

  @override
  State<M3LivePage> createState() => _M3LivePageState();
}

class _M3LivePageState extends State<M3LivePage> {
  final TextEditingController _searchCtrl = TextEditingController();
  late final PageController _pageCtrl;

  bool _searchExpanded = false;
  bool _headerVisible = true;
  double _lastScrollOffset = 0;

  @override
  void initState() {
    super.initState();
    _pageCtrl = PageController(initialPage: widget.store.liveTab.index);
    widget.scrollController.addListener(_handleScroll);
  }

  @override
  void didUpdateWidget(covariant M3LivePage oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (_pageCtrl.hasClients && _pageCtrl.page?.round() != widget.store.liveTab.index) {
      _pageCtrl.jumpToPage(widget.store.liveTab.index);
    }
  }

  @override
  void dispose() {
    widget.scrollController.removeListener(_handleScroll);
    _searchCtrl.dispose();
    _pageCtrl.dispose();
    super.dispose();
  }

  void _handleScroll() {
    if (!widget.scrollController.hasClients) return;
    final pos = widget.scrollController.position;
    final cur = pos.pixels;
    widget.store.setLiveScrolledDown(cur > 56);

    final delta = cur - _lastScrollOffset;
    if (cur <= 16) {
      if (!_headerVisible) setState(() => _headerVisible = true);
    } else if (delta > 14 && _headerVisible && !_searchExpanded) {
      setState(() => _headerVisible = false);
    } else if (delta < -6 && !_headerVisible) {
      setState(() => _headerVisible = true);
    }
    _lastScrollOffset = cur;

    if (cur >= pos.maxScrollExtent - 280 &&
        widget.store.hasMoreLive &&
        !widget.store.loadingMoreLive) {
      widget.store.loadMoreLive();
    }
  }

  void _showSnack(String msg, {String? actionLabel, VoidCallback? onAction}) {
    if (!mounted) return;
    ScaffoldMessenger.of(context)
      ..hideCurrentSnackBar()
      ..showSnackBar(
        SnackBar(
          content: Text(msg),
          action: actionLabel != null && onAction != null
              ? SnackBarAction(label: actionLabel, onPressed: onAction)
              : null,
        ),
      );
  }

  Future<void> _handleBookmark(IntelEvent ev) async {
    final nowBookmarked = await widget.store.toggleBookmark(ev);
    _showSnack(
      nowBookmarked ? '已加入收藏' : '已取消收藏',
      actionLabel: '撤销',
      onAction: () => widget.store.toggleBookmark(ev),
    );
  }

  void _selectCategory(LiveFilterTab tab) {
    widget.store.setLiveTab(tab);
    if (widget.store.androidGestureMode == AndroidGestureMode.categoryPager && _pageCtrl.hasClients) {
      if (widget.store.reducedMotion) {
        _pageCtrl.jumpToPage(tab.index);
      } else {
        _pageCtrl.animateToPage(
          tab.index,
          duration: MotionPhysics.m3CategorySlide,
          curve: MotionPhysics.m3Emphasized,
        );
      }
    }
  }

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final store = widget.store;
    final pendingCount = store.pendingMatchingCount;
    final headerDuration = MotionPhysics.resolve(
      const Duration(milliseconds: 180),
      reducedMotion: store.reducedMotion,
    );

    return SafeArea(
      bottom: false,
      child: Column(
        children: [
          // Collapsing TopAppBar (52px -> 0)
          AnimatedContainer(
            duration: headerDuration,
            curve: MotionPhysics.m3Emphasized,
            height: _headerVisible ? 54 : 0,
            clipBehavior: Clip.hardEdge,
            decoration: BoxDecoration(color: t.micaBg),
            padding: const EdgeInsets.symmetric(horizontal: 16),
            child: _searchExpanded
                ? Row(
                    children: [
                      Expanded(
                        child: TextField(
                          controller: _searchCtrl,
                          autofocus: true,
                          onChanged: store.setLiveSearchQuery,
                          decoration: InputDecoration(
                            hintText: '搜索标题、实体、事件号…',
                            isDense: true,
                            filled: true,
                            fillColor: t.cardBg,
                            prefixIcon: Icon(Icons.search_rounded, size: 19, color: t.textSecondary),
                            contentPadding: const EdgeInsets.symmetric(vertical: 8),
                            border: OutlineInputBorder(
                              borderRadius: BorderRadius.circular(999),
                              borderSide: BorderSide.none,
                            ),
                          ),
                        ),
                      ),
                      const SizedBox(width: 6),
                      TextButton(
                        onPressed: () {
                          _searchCtrl.clear();
                          store.setLiveSearchQuery('');
                          setState(() => _searchExpanded = false);
                        },
                        child: const Text('取消'),
                      ),
                    ],
                  )
                : Row(
                    children: [
                      GestureDetector(
                        onTap: () {
                          IntelHaptics.light();
                          showM3StatusSheet(context, store);
                        },
                        child: Row(
                          mainAxisSize: MainAxisSize.min,
                          children: [
                            Text(
                              '实时突发',
                              style: TextStyle(
                                fontSize: 21,
                                fontWeight: FontWeight.w800,
                                color: t.textPrimary,
                                letterSpacing: -0.3,
                              ),
                            ),
                            const SizedBox(width: 8),
                            Container(
                              padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 3),
                              decoration: BoxDecoration(
                                color: store.wsConnected ? t.greenSoft : t.amberSoft,
                                borderRadius: BorderRadius.circular(999),
                              ),
                              child: Row(
                                mainAxisSize: MainAxisSize.min,
                                children: [
                                  Container(
                                    width: 6.5,
                                    height: 6.5,
                                    decoration: BoxDecoration(
                                      color: store.wsConnected ? t.green : t.amber,
                                      shape: BoxShape.circle,
                                    ),
                                  ),
                                  const SizedBox(width: 5),
                                  Text(
                                    store.wsConnected ? '在线' : '重连',
                                    style: TextStyle(
                                      fontSize: 11.5,
                                      fontWeight: FontWeight.w700,
                                      color: store.wsConnected ? t.green : t.amber,
                                    ),
                                  ),
                                ],
                              ),
                            ),
                          ],
                        ),
                      ),
                      const Spacer(),
                      InkWell(
                        borderRadius: BorderRadius.circular(999),
                        onTap: () {
                          IntelHaptics.selection();
                          store.setLiveUnreadOnly(!store.liveUnreadOnly);
                        },
                        child: Container(
                          padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 6),
                          decoration: BoxDecoration(
                            color: store.liveUnreadOnly ? t.accentContainer : t.cardBg,
                            borderRadius: BorderRadius.circular(999),
                            border: Border.all(
                              color: store.liveUnreadOnly ? Colors.transparent : t.borderSubtle,
                            ),
                          ),
                          child: Row(
                            mainAxisSize: MainAxisSize.min,
                            children: [
                              Icon(
                                store.liveUnreadOnly
                                    ? Icons.mark_email_unread_rounded
                                    : Icons.filter_list_rounded,
                                size: 14,
                                color: store.liveUnreadOnly ? t.accentOnContainer : t.textSecondary,
                              ),
                              const SizedBox(width: 4),
                              Text(
                                store.liveUnreadOnly ? '仅未读' : '未读筛选',
                                style: TextStyle(
                                  fontSize: 12,
                                  fontWeight: FontWeight.w600,
                                  color: store.liveUnreadOnly ? t.accentOnContainer : t.textSecondary,
                                ),
                              ),
                            ],
                          ),
                        ),
                      ),
                      const SizedBox(width: 6),
                      IconButton(
                        tooltip: '搜索实时流',
                        icon: Icon(Icons.search_rounded, color: t.textPrimary),
                        onPressed: () => setState(() => _searchExpanded = true),
                      ),
                    ],
                  ),
          ),

          // Sticky Sliding Category Bar
          Container(
            color: t.micaBg,
            padding: const EdgeInsets.fromLTRB(12, 4, 12, 8),
            child: SlidingCategoryBar(
              activeTab: store.liveTab,
              reducedMotion: store.reducedMotion,
              isDesktop: false,
              onSelect: _selectCategory,
            ),
          ),

          // Feed body with floating pending pill
          Expanded(
            child: Stack(
              children: [
                if (store.androidGestureMode == AndroidGestureMode.categoryPager)
                  PageView.builder(
                    controller: _pageCtrl,
                    itemCount: LiveFilterTab.values.length,
                    onPageChanged: (idx) {
                      final tab = LiveFilterTab.values[idx];
                      if (store.liveTab != tab) {
                        IntelHaptics.selection();
                        store.setLiveTab(tab);
                      }
                    },
                    itemBuilder: (_, idx) => _buildFeedList(
                      swipeEnabled: false,
                      controller: idx == store.liveTab.index ? widget.scrollController : null,
                    ),
                  )
                else
                  _buildFeedList(
                    swipeEnabled: true,
                    controller: widget.scrollController,
                  ),

                // Floating `↑ 新增 N 条突发` Pill
                if (pendingCount > 0)
                  Positioned(
                    top: 10,
                    left: 0,
                    right: 0,
                    child: Center(
                      child: Material(
                        elevation: 6,
                        color: t.accent,
                        borderRadius: BorderRadius.circular(999),
                        child: InkWell(
                          borderRadius: BorderRadius.circular(999),
                          onTap: () {
                            IntelHaptics.light();
                            store.flushPendingEvents();
                            if (widget.scrollController.hasClients) {
                              widget.scrollController.animateTo(
                                0,
                                duration: const Duration(milliseconds: 220),
                                curve: MotionPhysics.m3Emphasized,
                              );
                            }
                          },
                          child: Padding(
                            padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 8),
                            child: Row(
                              mainAxisSize: MainAxisSize.min,
                              children: [
                                const Icon(Icons.arrow_upward_rounded, size: 15, color: Colors.white),
                                const SizedBox(width: 6),
                                Text(
                                  '新增 $pendingCount 条突发',
                                  style: const TextStyle(
                                    fontSize: 13,
                                    fontWeight: FontWeight.w700,
                                    color: Colors.white,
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
    );
  }

  Widget _buildFeedList({
    required bool swipeEnabled,
    ScrollController? controller,
  }) {
    final t = context.intelTokens;
    final store = widget.store;
    final events = store.visibleLiveEvents;

    return RefreshIndicator(
      color: t.accent,
      onRefresh: () async {
        IntelHaptics.light();
        await store.refreshLiveEvents();
      },
      child: events.isEmpty
          ? ListView(
              controller: controller,
              physics: const AlwaysScrollableScrollPhysics(),
              children: [
                SizedBox(height: MediaQuery.sizeOf(context).height * 0.22),
                Icon(Icons.inbox_outlined, size: 42, color: t.textTertiary),
                const SizedBox(height: 10),
                Center(
                  child: Text(
                    store.loadingLive
                        ? '正在拉取最新实时情报…'
                        : (store.loadError ?? (store.liveUnreadOnly ? '暂无未读情报' : '当前分类暂无情报')),
                    style: TextStyle(fontSize: 14, color: t.textSecondary),
                  ),
                ),
                if (store.liveUnreadOnly)
                  Center(
                    child: TextButton(
                      onPressed: () => store.setLiveUnreadOnly(false),
                      child: const Text('查看全部情报'),
                    ),
                  ),
              ],
            )
          : ListView.separated(
              controller: controller,
              physics: const AlwaysScrollableScrollPhysics(),
              padding: const EdgeInsets.fromLTRB(14, 4, 14, 24),
              itemCount: events.length + (store.loadingMoreLive ? 1 : 0),
              separatorBuilder: (_, __) => const SizedBox(height: 10),
              itemBuilder: (ctx, i) {
                if (i >= events.length) {
                  return Padding(
                    padding: const EdgeInsets.symmetric(vertical: 16),
                    child: Center(child: CircularProgressIndicator(strokeWidth: 2, color: t.accent)),
                  );
                }
                final ev = events[i];
                return M3SwipeEventCard(
                  event: ev,
                  isRead: store.isRead(ev.id),
                  swipeEnabled: swipeEnabled,
                  reducedMotion: store.reducedMotion,
                  onTap: () => openM3DetailPage(
                    context: ctx,
                    store: store,
                    initialEvent: ev,
                    sequence: events,
                  ),
                  onLongPress: () => showM3EventActionSheet(
                    context: ctx,
                    event: ev,
                    store: store,
                    onToggleBookmark: () => _handleBookmark(ev),
                    onAskAI: () => showM3EventAiSheet(context: ctx, event: ev, store: store),
                    onOpenSource: () => showOriginalSourceDialog(ctx, ev),
                    onFeedback: (m) => _showSnack(m),
                  ),
                  onToggleBookmark: () => _handleBookmark(ev),
                  onToggleRead: () async {
                    final nowRead = await store.toggleRead(ev.id);
                    _showSnack(nowRead ? '已标为已读' : '已标为未读');
                  },
                  onAskAI: () => showM3EventAiSheet(context: ctx, event: ev, store: store),
                );
              },
            ),
    );
  }
}
