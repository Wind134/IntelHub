import 'package:flutter/material.dart';

import '../core/models.dart';
import '../desktop/winui_detail_pane.dart';
import '../design/design_tokens.dart';
import '../design/motion_physics.dart';
import '../state/workspace_store.dart';
import '../widgets/sliding_category_bar.dart';
import '../widgets/stock_watchlist_dialog.dart';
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

  bool get _isFirsthand => widget.store.intelFeedMode == IntelFeedMode.firsthand;

  int get _activeTabIndex => _isFirsthand
      ? widget.store.firsthandTab.index
      : widget.store.liveTab.index;

  @override
  void initState() {
    super.initState();
    _pageCtrl = PageController(initialPage: _activeTabIndex);
    widget.scrollController.addListener(_handleScroll);
  }

  @override
  void didUpdateWidget(covariant M3LivePage oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (_pageCtrl.hasClients && _pageCtrl.page?.round() != _activeTabIndex) {
      _pageCtrl.jumpToPage(_activeTabIndex);
    }
  }

  void _switchIntelMode(IntelFeedMode mode) {
    if (widget.store.intelFeedMode == mode) return;
    IntelHaptics.selection();
    widget.store.setIntelFeedMode(mode);
    final nextQuery = mode == IntelFeedMode.firsthand
        ? widget.store.firsthandSearchQuery
        : widget.store.liveSearchQuery;
    if (_searchCtrl.text != nextQuery) {
      _searchCtrl.text = nextQuery;
    }
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (mounted && _pageCtrl.hasClients) {
        _pageCtrl.jumpToPage(_activeTabIndex);
      }
    });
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
    if (_isFirsthand) {
      widget.store.setFirsthandScrolledDown(cur > 56);
    } else {
      widget.store.setLiveScrolledDown(cur > 56);
    }

    final delta = cur - _lastScrollOffset;
    if (cur <= 16) {
      if (!_headerVisible) setState(() => _headerVisible = true);
    } else if (delta > 14 && _headerVisible && !_searchExpanded) {
      setState(() => _headerVisible = false);
    } else if (delta < -6 && !_headerVisible) {
      setState(() => _headerVisible = true);
    }
    _lastScrollOffset = cur;

    if (_isFirsthand) {
      if (cur >= pos.maxScrollExtent - 280 &&
          widget.store.hasMoreFirsthand &&
          !widget.store.loadingMoreFirsthand) {
        widget.store.loadMoreFirsthand();
      }
    } else {
      if (cur >= pos.maxScrollExtent - 280 &&
          widget.store.hasMoreLive &&
          !widget.store.loadingMoreLive) {
        widget.store.loadMoreLive();
      }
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
    _animatePagerTo(tab.index);
  }

  void _selectFirsthandCategory(FirsthandFilterTab tab) {
    widget.store.setFirsthandTab(tab);
    _animatePagerTo(tab.index);
  }

  void _animatePagerTo(int idx) {
    if (widget.store.androidGestureMode == AndroidGestureMode.categoryPager && _pageCtrl.hasClients) {
      if (widget.store.reducedMotion) {
        _pageCtrl.jumpToPage(idx);
      } else {
        _pageCtrl.animateToPage(
          idx,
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
    final isFirsthand = _isFirsthand;
    final pendingCount = isFirsthand ? store.pendingFirsthandMatchingCount : store.pendingMatchingCount;
    final unreadOnly = isFirsthand ? store.firsthandUnreadOnly : store.liveUnreadOnly;
    final headerDuration = MotionPhysics.resolve(
      const Duration(milliseconds: 180),
      reducedMotion: store.reducedMotion,
    );

    return SafeArea(
      bottom: false,
      child: Column(
        children: [
          // Collapsing TopAppBar (54px -> 0)
          AnimatedContainer(
            duration: headerDuration,
            curve: MotionPhysics.m3Emphasized,
            height: _headerVisible ? 54 : 0,
            clipBehavior: Clip.hardEdge,
            decoration: BoxDecoration(color: t.micaBg),
            padding: const EdgeInsets.symmetric(horizontal: 14),
            child: _searchExpanded
                ? Row(
                    children: [
                      Expanded(
                        child: TextField(
                          controller: _searchCtrl,
                          autofocus: true,
                          onChanged: isFirsthand ? store.setFirsthandSearchQuery : store.setLiveSearchQuery,
                          decoration: InputDecoration(
                            hintText: isFirsthand ? '搜索一手源、股票代码、标题…' : '搜索标题、实体、事件号…',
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
                          if (isFirsthand) {
                            store.setFirsthandSearchQuery('');
                          } else {
                            store.setLiveSearchQuery('');
                          }
                          setState(() => _searchExpanded = false);
                        },
                        child: const Text('取消'),
                      ),
                    ],
                  )
                : Row(
                    children: [
                      // Material 3 Sliding Mode Capsule (`全部实时` ↔ `一手源`)
                      _M3SlidingModeSwitcher(
                        isFirsthand: isFirsthand,
                        hasLiveUnread: store.unreadLiveNavDot && isFirsthand,
                        hasFirsthandUnread: store.unreadFirsthandNavDot && !isFirsthand,
                        reducedMotion: store.reducedMotion,
                        onSelect: _switchIntelMode,
                      ),
                      const SizedBox(width: 6),
                      GestureDetector(
                        onTap: () {
                          IntelHaptics.light();
                          showM3StatusSheet(context, store);
                        },
                        child: Container(
                          padding: const EdgeInsets.symmetric(horizontal: 7, vertical: 4),
                          decoration: BoxDecoration(
                            color: store.wsConnected ? t.greenSoft : t.amberSoft,
                            borderRadius: BorderRadius.circular(999),
                          ),
                          child: Row(
                            mainAxisSize: MainAxisSize.min,
                            children: [
                              Container(
                                width: 6,
                                height: 6,
                                decoration: BoxDecoration(
                                  color: store.wsConnected ? t.green : t.amber,
                                  shape: BoxShape.circle,
                                ),
                              ),
                              const SizedBox(width: 4),
                              Text(
                                store.wsConnected ? '在线' : '重连',
                                style: TextStyle(
                                  fontSize: 11,
                                  fontWeight: FontWeight.w700,
                                  color: store.wsConnected ? t.green : t.amber,
                                ),
                              ),
                            ],
                          ),
                        ),
                      ),
                      const Spacer(),
                      if (isFirsthand)
                        IconButton(
                          tooltip: '管理自选关注股票 (${store.stockWatchlist.length})',
                          visualDensity: VisualDensity.compact,
                          icon: Badge(
                            isLabelVisible: store.stockWatchlist.isNotEmpty,
                            label: Text('${store.stockWatchlist.length}'),
                            child: Icon(Icons.candlestick_chart_outlined, size: 20, color: t.accent),
                          ),
                          onPressed: () => showStockWatchlistManager(
                            context,
                            store,
                            isDesktop: false,
                            onShowToast: _showSnack,
                          ),
                        ),
                      InkWell(
                        borderRadius: BorderRadius.circular(999),
                        onTap: () {
                          IntelHaptics.selection();
                          if (isFirsthand) {
                            store.setFirsthandUnreadOnly(!unreadOnly);
                          } else {
                            store.setLiveUnreadOnly(!unreadOnly);
                          }
                        },
                        child: Container(
                          padding: const EdgeInsets.symmetric(horizontal: 9, vertical: 5.5),
                          decoration: BoxDecoration(
                            color: unreadOnly ? t.accentContainer : t.cardBg,
                            borderRadius: BorderRadius.circular(999),
                            border: Border.all(
                              color: unreadOnly ? Colors.transparent : t.borderSubtle,
                            ),
                          ),
                          child: Row(
                            mainAxisSize: MainAxisSize.min,
                            children: [
                              Icon(
                                unreadOnly
                                    ? Icons.mark_email_unread_rounded
                                    : Icons.filter_list_rounded,
                                size: 14,
                                color: unreadOnly ? t.accentOnContainer : t.textSecondary,
                              ),
                              const SizedBox(width: 3),
                              Text(
                                unreadOnly ? '未读' : '筛选',
                                style: TextStyle(
                                  fontSize: 11.5,
                                  fontWeight: FontWeight.w600,
                                  color: unreadOnly ? t.accentOnContainer : t.textSecondary,
                                ),
                              ),
                            ],
                          ),
                        ),
                      ),
                      IconButton(
                        tooltip: isFirsthand ? '搜索一手源' : '搜索实时流',
                        visualDensity: VisualDensity.compact,
                        icon: Icon(Icons.search_rounded, size: 21, color: t.textPrimary),
                        onPressed: () => setState(() => _searchExpanded = true),
                      ),
                    ],
                  ),
          ),

          // Animated Switcher between `全部实时` and `一手源`
          Expanded(
            child: ClipRect(
              child: AnimatedSwitcher(
                duration: store.reducedMotion ? Duration.zero : const Duration(milliseconds: 220),
                switchInCurve: MotionPhysics.m3Emphasized,
                switchOutCurve: Curves.easeInCubic,
                transitionBuilder: (child, anim) {
                  if (store.reducedMotion) return child;
                  final entering = child.key == ValueKey<IntelFeedMode>(store.intelFeedMode);
                  final fromRight = store.intelFeedMode == IntelFeedMode.firsthand;
                  final beginOffset = entering
                      ? Offset(fromRight ? 0.06 : -0.06, 0)
                      : Offset(fromRight ? -0.06 : 0.06, 0);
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
                    // Sticky Sliding Category Bar
                    Container(
                      color: t.micaBg,
                      padding: const EdgeInsets.fromLTRB(12, 4, 12, 8),
                      child: isFirsthand
                          ? SlidingPillTabBar<FirsthandFilterTab>(
                              values: FirsthandFilterTab.values,
                              activeValue: store.firsthandTab,
                              labelOf: (tab) => tab.label,
                              reducedMotion: store.reducedMotion,
                              isDesktop: false,
                              onSelect: _selectFirsthandCategory,
                            )
                          : SlidingCategoryBar(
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
                    itemCount: isFirsthand
                        ? FirsthandFilterTab.values.length
                        : LiveFilterTab.values.length,
                    onPageChanged: (idx) {
                      if (isFirsthand) {
                        final tab = FirsthandFilterTab.values[idx];
                        if (store.firsthandTab != tab) {
                          IntelHaptics.selection();
                          store.setFirsthandTab(tab);
                        }
                      } else {
                        final tab = LiveFilterTab.values[idx];
                        if (store.liveTab != tab) {
                          IntelHaptics.selection();
                          store.setLiveTab(tab);
                        }
                      }
                    },
                    itemBuilder: (_, idx) => _buildFeedList(
                      swipeEnabled: false,
                      controller: idx == _activeTabIndex ? widget.scrollController : null,
                    ),
                  )
                else
                  _buildFeedList(
                    swipeEnabled: true,
                    controller: widget.scrollController,
                  ),

                // Floating `↑ 新增 N 条` Pill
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
                            if (isFirsthand) {
                              store.flushPendingFirsthandEvents();
                            } else {
                              store.flushPendingEvents();
                            }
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
                                  isFirsthand ? '新增 $pendingCount 条一手' : '新增 $pendingCount 条突发',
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
              ),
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
    final isFirsthand = _isFirsthand;
    final events = isFirsthand ? store.visibleFirsthandEvents : store.visibleLiveEvents;
    final isLoading = isFirsthand ? store.loadingFirsthand : store.loadingLive;
    final isLoadingMore = isFirsthand ? store.loadingMoreFirsthand : store.loadingMoreLive;
    final unreadOnly = isFirsthand ? store.firsthandUnreadOnly : store.liveUnreadOnly;

    return RefreshIndicator(
      color: t.accent,
      onRefresh: () async {
        IntelHaptics.light();
        if (isFirsthand) {
          await store.refreshFirsthandEvents();
        } else {
          await store.refreshLiveEvents();
        }
      },
      child: events.isEmpty
          ? ListView(
              controller: controller,
              physics: const AlwaysScrollableScrollPhysics(),
              children: [
                SizedBox(height: MediaQuery.sizeOf(context).height * 0.22),
                Icon(
                  isFirsthand ? Icons.sensors_outlined : Icons.inbox_outlined,
                  size: 42,
                  color: t.textTertiary,
                ),
                const SizedBox(height: 10),
                Center(
                  child: Padding(
                    padding: const EdgeInsets.symmetric(horizontal: 28),
                    child: Text(
                      isLoading
                          ? (isFirsthand ? '正在拉取一手权威源…' : '正在拉取最新实时情报…')
                          : ((!isFirsthand && store.loadError != null)
                              ? store.loadError!
                              : (unreadOnly
                                  ? '暂无未读情报'
                                  : (isFirsthand ? '暂无一手源新动态，官方源持续秒级监测中' : '当前分类暂无情报'))),
                      textAlign: TextAlign.center,
                      style: TextStyle(fontSize: 14, color: t.textSecondary),
                    ),
                  ),
                ),
                if (unreadOnly)
                  Center(
                    child: TextButton(
                      onPressed: () => isFirsthand
                          ? store.setFirsthandUnreadOnly(false)
                          : store.setLiveUnreadOnly(false),
                      child: const Text('查看全部情报'),
                    ),
                  ),
              ],
            )
          : ListView.separated(
              controller: controller,
              physics: const AlwaysScrollableScrollPhysics(),
              padding: const EdgeInsets.fromLTRB(14, 4, 14, 24),
              itemCount: events.length + (isLoadingMore ? 1 : 0),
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

class _M3SlidingModeSwitcher extends StatelessWidget {
  const _M3SlidingModeSwitcher({
    required this.isFirsthand,
    required this.hasLiveUnread,
    required this.hasFirsthandUnread,
    required this.reducedMotion,
    required this.onSelect,
  });

  final bool isFirsthand;
  final bool hasLiveUnread;
  final bool hasFirsthandUnread;
  final bool reducedMotion;
  final ValueChanged<IntelFeedMode> onSelect;

  static const double _slotW = 72.0;

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final dur = reducedMotion ? Duration.zero : const Duration(milliseconds: 180);

    return Container(
      height: 32,
      width: _slotW * 2 + 8,
      padding: const EdgeInsets.all(3),
      decoration: BoxDecoration(
        color: t.cardBg,
        borderRadius: BorderRadius.circular(999),
        border: Border.all(color: t.borderSubtle),
      ),
      child: Stack(
        children: [
          AnimatedAlign(
            duration: dur,
            curve: MotionPhysics.m3Emphasized,
            alignment: isFirsthand ? Alignment.centerRight : Alignment.centerLeft,
            child: Container(
              width: _slotW,
              height: double.infinity,
              decoration: BoxDecoration(
                color: t.accentContainer,
                borderRadius: BorderRadius.circular(999),
              ),
            ),
          ),
          Row(
            children: [
              _M3ModeSlot(
                width: _slotW,
                label: '全部实时',
                selected: !isFirsthand,
                showDot: hasLiveUnread,
                onTap: () => onSelect(IntelFeedMode.all),
              ),
              _M3ModeSlot(
                width: _slotW,
                label: '一手源',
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
}

class _M3ModeSlot extends StatelessWidget {
  const _M3ModeSlot({
    required this.width,
    required this.label,
    required this.selected,
    required this.showDot,
    required this.onTap,
  });

  final double width;
  final String label;
  final bool selected;
  final bool showDot;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    return GestureDetector(
      behavior: HitTestBehavior.opaque,
      onTap: onTap,
      child: SizedBox(
        width: width,
        height: double.infinity,
        child: Row(
          mainAxisAlignment: MainAxisAlignment.center,
          children: [
            Text(
              label,
              style: TextStyle(
                fontSize: 12.5,
                fontWeight: selected ? t.wSemiBold : t.wMedium,
                fontVariations: selected ? t.varSemiBold : t.varMedium,
                color: selected ? t.accentOnContainer : t.textSecondary,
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
    );
  }
}
