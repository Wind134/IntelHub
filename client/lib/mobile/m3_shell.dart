import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter/physics.dart';

import '../core/models.dart';
import '../core/quant_models.dart';
import '../desktop/winui_detail_pane.dart';
import '../design/design_tokens.dart';
import '../design/motion_physics.dart';
import '../state/capital_store.dart';
import '../state/workspace_store.dart';
import '../views/archive_view.dart';
import '../views/briefing_view.dart';
import '../views/capital_view.dart';
import '../views/settings_view.dart';
import '../widgets/quant_approval_popup.dart';
import 'm3_detail_page.dart';
import 'm3_live_page.dart';

/// Android Material 3 Expressive 5-Tab Bottom Navigation Shell.
class M3Shell extends StatefulWidget {
  const M3Shell({super.key, required this.store});

  final IntelWorkspaceStore store;

  @override
  State<M3Shell> createState() => _M3ShellState();
}

class _M3ShellState extends State<M3Shell> with SingleTickerProviderStateMixin {
  static const _kTabSpring = SpringDescription(mass: 1.0, stiffness: 360.0, damping: 38.0);

  final ScrollController _liveScrollCtrl = ScrollController();

  late final AnimationController _tabAnimCtrl;
  late int _navIndex;
  int? _fromIndex;
  double _capsuleFrom = 0.0;
  double _capsuleTo = 0.0;
  late bool _showIntelDot;
  late bool _reducedMotion;

  @override
  void initState() {
    super.initState();
    _syncShellFields();
    _capsuleFrom = _navIndex.toDouble();
    _capsuleTo = _navIndex.toDouble();
    _tabAnimCtrl = AnimationController.unbounded(
      vsync: this,
      value: 1.0,
    )..addStatusListener(_onTabAnimStatus);

    widget.store.addListener(_onStoreChanged);
    widget.store.onNotificationEventOpened = _handleNotificationOpened;
    widget.store.attachQuantIntentHandler(_handleQuantIntentReceived);
    widget.store.onSystemMessage = _showMessage;
  }

  @override
  void dispose() {
    if (widget.store.onNotificationEventOpened == _handleNotificationOpened) {
      widget.store.onNotificationEventOpened = null;
    }
    if (widget.store.onQuantIntentReceived == _handleQuantIntentReceived) {
      widget.store.onQuantIntentReceived = null;
    }
    if (widget.store.onSystemMessage == _showMessage) {
      widget.store.onSystemMessage = null;
    }
    _tabAnimCtrl.removeStatusListener(_onTabAnimStatus);
    _tabAnimCtrl.dispose();
    widget.store.removeListener(_onStoreChanged);
    _liveScrollCtrl.dispose();
    super.dispose();
  }

  void _onTabAnimStatus(AnimationStatus status) {
    if (status == AnimationStatus.completed && _fromIndex != null && mounted) {
      setState(() {
        _fromIndex = null;
        _capsuleFrom = _navIndex.toDouble();
        _capsuleTo = _navIndex.toDouble();
      });
    }
  }

  void _syncShellFields() {
    _navIndex = widget.store.navIndex;
    _showIntelDot =
        (widget.store.unreadLiveNavDot || widget.store.unreadFirsthandNavDot) && widget.store.navIndex != 0;
    _reducedMotion = widget.store.reducedMotion;
  }

  void _onStoreChanged() {
    final nextIndex = widget.store.navIndex;
    final nextDot =
        (widget.store.unreadLiveNavDot || widget.store.unreadFirsthandNavDot) && nextIndex != 0;
    final nextReduced = widget.store.reducedMotion;
    if (nextIndex == _navIndex && nextDot == _showIntelDot && nextReduced == _reducedMotion) {
      return;
    }
    final indexChanged = nextIndex != _navIndex;
    final progress = _tabAnimCtrl.value.clamp(0.0, 1.0);
    final currentCapsule = _capsuleFrom + (_capsuleTo - _capsuleFrom) * progress;
    setState(() {
      if (indexChanged) {
        if (nextReduced) {
          _fromIndex = null;
          _capsuleFrom = nextIndex.toDouble();
          _capsuleTo = nextIndex.toDouble();
          _tabAnimCtrl.value = 1.0;
        } else {
          _fromIndex = _navIndex;
          _capsuleFrom = currentCapsule;
          _capsuleTo = nextIndex.toDouble();
          _tabAnimCtrl.animateWith(SpringSimulation(_kTabSpring, 0.0, 1.0, 0.0));
        }
      }
      _navIndex = nextIndex;
      _showIntelDot = nextDot;
      _reducedMotion = nextReduced;
    });
  }

  void _handleNotificationOpened(IntelEvent ev) {
    if (!mounted) return;
    openM3DetailPage(
      context: context,
      store: widget.store,
      initialEvent: ev,
      sequence: widget.store.visibleLiveEvents,
    );
  }

  void _handleQuantIntentReceived(QuantOrderIntent intent) {
    if (!mounted) return;
    unawaited(showQuantIntentApprovalPopup(
      context: context,
      capital: widget.store.capital,
      intent: intent,
      isDesktop: false,
      onShowToast: _showMessage,
      onOpenQuantTab: () {
        widget.store.setNavIndex(1);
        unawaited(widget.store.capital.setTab(CapitalMarketTab.quant));
        if (intent.market.isNotEmpty) {
          widget.store.capital.setQuantMarket(intent.market);
        }
      },
    ));
  }

  void _showMessage(String message, {String? actionLabel, VoidCallback? onAction}) {
    if (!mounted) return;
    ScaffoldMessenger.of(context)
      ..hideCurrentSnackBar()
      ..showSnackBar(
        SnackBar(
          content: Text(message),
          action: actionLabel != null && onAction != null
              ? SnackBarAction(label: actionLabel, onPressed: onAction)
              : null,
        ),
      );
  }

  Future<void> _handleBookmark(IntelEvent ev) async {
    final nowBookmarked = await widget.store.toggleBookmark(ev);
    _showMessage(
      nowBookmarked ? '已加入收藏' : '已取消收藏',
      actionLabel: '撤销',
      onAction: () => widget.store.toggleBookmark(ev),
    );
  }

  void _onTabTapped(int idx) {
    IntelHaptics.selection();
    if (idx == widget.store.navIndex && idx == 0) {
      if (widget.store.intelFeedMode == IntelFeedMode.firsthand) {
        widget.store.flushPendingFirsthandEvents();
      } else {
        widget.store.flushPendingEvents();
      }
      if (_liveScrollCtrl.hasClients && _liveScrollCtrl.offset > 0) {
        if (widget.store.reducedMotion) {
          _liveScrollCtrl.jumpTo(0);
        } else {
          _liveScrollCtrl.animateTo(
            0,
            duration: const Duration(milliseconds: 260),
            curve: MotionPhysics.m3Emphasized,
          );
        }
      }
      return;
    }
    widget.store.setNavIndex(idx);
  }

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final store = widget.store;

    return Scaffold(
      backgroundColor: t.micaBg,
      body: _OpaqueSlideTabStack(
        index: _navIndex,
        fromIndex: _fromIndex,
        animation: _tabAnimCtrl,
        reducedMotion: _reducedMotion,
        children: [
          _ActiveAwareTabPane(
            store: store,
            tabIndex: 0,
            active: _navIndex == 0,
            backgroundColor: t.micaBg,
            builder: (_) => M3LivePage(store: store, scrollController: _liveScrollCtrl),
          ),
          _ActiveAwareTabPane(
            store: store,
            tabIndex: 1,
            active: _navIndex == 1,
            backgroundColor: t.micaBg,
            builder: (_) => CapitalView(
              store: store,
              capital: store.capital,
              isDesktop: false,
              onShowToast: _showMessage,
            ),
          ),
          _ActiveAwareTabPane(
            store: store,
            tabIndex: 2,
            active: _navIndex == 2,
            backgroundColor: t.micaBg,
            builder: (_) => ArchiveView(
              store: store,
              isDesktop: false,
              onToggleBookmark: _handleBookmark,
              onOpenSource: (ev) => showOriginalSourceDialog(context, ev),
              onOpenMobileDetail: (ev, list) => openM3DetailPage(
                context: context,
                store: store,
                initialEvent: ev,
                sequence: list,
              ),
              onShowToast: _showMessage,
            ),
          ),
          _ActiveAwareTabPane(
            store: store,
            tabIndex: 3,
            active: _navIndex == 3,
            backgroundColor: t.micaBg,
            builder: (_) => BriefingView(
              store: store,
              isDesktop: false,
              onShowToast: _showMessage,
            ),
          ),
          _ActiveAwareTabPane(
            store: store,
            tabIndex: 4,
            active: _navIndex == 4,
            backgroundColor: t.micaBg,
            builder: (_) => SettingsView(
              store: store,
              isDesktop: false,
              onShowToast: _showMessage,
            ),
          ),
        ],
      ),
      bottomNavigationBar: RepaintBoundary(
        child: _M3CapsuleBottomBar(
          selectedIndex: _navIndex,
          capsuleFrom: _capsuleFrom,
          capsuleTo: _capsuleTo,
          animation: _tabAnimCtrl,
          showIntelDot: _showIntelDot,
          reducedMotion: _reducedMotion,
          onSelected: _onTabTapped,
        ),
      ),
    );
  }
}

/// Isolates each tab page in an opaque RepaintBoundary and skips rebuilds while offscreen
/// or during pure nav-index switches.
class _ActiveAwareTabPane extends StatefulWidget {
  const _ActiveAwareTabPane({
    required this.store,
    required this.tabIndex,
    required this.active,
    required this.backgroundColor,
    required this.builder,
  });

  final IntelWorkspaceStore store;
  final int tabIndex;
  final bool active;
  final Color backgroundColor;
  final WidgetBuilder builder;

  @override
  State<_ActiveAwareTabPane> createState() => _ActiveAwareTabPaneState();
}

class _ActiveAwareTabPaneState extends State<_ActiveAwareTabPane> {
  Widget? _cached;
  int _builtRevision = -1;
  bool _dirty = true;

  @override
  void initState() {
    super.initState();
    widget.store.addListener(_onStoreChanged);
  }

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    _dirty = true;
  }

  @override
  void didUpdateWidget(covariant _ActiveAwareTabPane oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.store != widget.store) {
      oldWidget.store.removeListener(_onStoreChanged);
      widget.store.addListener(_onStoreChanged);
      _dirty = true;
    }
  }

  @override
  void dispose() {
    widget.store.removeListener(_onStoreChanged);
    super.dispose();
  }

  void _onStoreChanged() {
    if (widget.store.dataRevision == _builtRevision) return;
    _dirty = true;
    if (widget.active && widget.store.navIndex == widget.tabIndex) {
      setState(() {});
    }
  }

  @override
  Widget build(BuildContext context) {
    if (_cached == null || (widget.active && (_dirty || _builtRevision != widget.store.dataRevision))) {
      _cached = widget.builder(context);
      _builtRevision = widget.store.dataRevision;
      _dirty = false;
    }
    return RepaintBoundary(
      child: ColoredBox(
        color: widget.backgroundColor,
        child: TickerMode(
          enabled: widget.active,
          child: _cached!,
        ),
      ),
    );
  }
}

/// Zero-SaveLayer, zero-Offstage opaque horizontal slide switcher.
/// Inactive tabs stay pre-laid-out outside the ClipRect viewport so tab switches
/// trigger zero layout passes, zero offscreen Opacity layers, and zero intermediate flashes.
class _OpaqueSlideTabStack extends StatelessWidget {
  const _OpaqueSlideTabStack({
    required this.index,
    required this.fromIndex,
    required this.animation,
    required this.reducedMotion,
    required this.children,
  });

  static const Animation<Offset> _kZeroOffset = AlwaysStoppedAnimation<Offset>(Offset.zero);
  static const Animation<Offset> _kParkedOffset = AlwaysStoppedAnimation<Offset>(Offset(2.0, 0));

  final int index;
  final int? fromIndex;
  final Animation<double> animation;
  final bool reducedMotion;
  final List<Widget> children;

  @override
  Widget build(BuildContext context) {
    final animating = !reducedMotion && fromIndex != null && fromIndex != index;
    final dir = animating ? (index > fromIndex! ? 1.0 : -1.0) : 1.0;

    return ClipRect(
      child: Stack(
        fit: StackFit.expand,
        children: [
          for (var i = 0; i < children.length; i++) _buildSlot(i, animating, dir),
        ],
      ),
    );
  }

  Widget _buildSlot(int i, bool animating, double dir) {
    final isTarget = i == index;
    final isOutgoing = animating && i == fromIndex;

    final Animation<Offset> slideAnim;
    if (isTarget && animating) {
      slideAnim = Tween<Offset>(
        begin: Offset(dir, 0),
        end: Offset.zero,
      ).animate(animation);
    } else if (isOutgoing) {
      slideAnim = Tween<Offset>(
        begin: Offset.zero,
        end: Offset(-dir, 0),
      ).animate(animation);
    } else if (isTarget) {
      slideAnim = _kZeroOffset;
    } else {
      slideAnim = _kParkedOffset;
    }

    return Positioned.fill(
      child: ExcludeSemantics(
        excluding: !isTarget,
        child: IgnorePointer(
          ignoring: !isTarget,
          child: SlideTransition(
            position: slideAnim,
            child: children[i],
          ),
        ),
      ),
    );
  }
}

/// Custom Material 3 Expressive bottom bar with a GPU-translated full-enclosure capsule indicator
/// frame-locked to the page slide controller.
class _M3CapsuleBottomBar extends StatelessWidget {
  const _M3CapsuleBottomBar({
    required this.selectedIndex,
    required this.capsuleFrom,
    required this.capsuleTo,
    required this.animation,
    required this.showIntelDot,
    required this.reducedMotion,
    required this.onSelected,
  });

  final int selectedIndex;
  final double capsuleFrom;
  final double capsuleTo;
  final Animation<double> animation;
  final bool showIntelDot;
  final bool reducedMotion;
  final ValueChanged<int> onSelected;

  static const _tabs = <({String label, IconData icon, IconData activeIcon})>[
    (label: '情报', icon: Icons.bolt_outlined, activeIcon: Icons.bolt_rounded),
    (label: '资金', icon: Icons.candlestick_chart_outlined, activeIcon: Icons.candlestick_chart_rounded),
    (label: '历史库', icon: Icons.inventory_2_outlined, activeIcon: Icons.inventory_2_rounded),
    (label: '内参', icon: Icons.auto_stories_outlined, activeIcon: Icons.auto_stories_rounded),
    (label: '系统', icon: Icons.settings_outlined, activeIcon: Icons.settings_rounded),
  ];

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final dur = MotionPhysics.resolve(
      const Duration(milliseconds: 220),
      reducedMotion: reducedMotion,
    );

    return DecoratedBox(
      decoration: BoxDecoration(
        color: t.cardBg,
        border: Border(top: BorderSide(color: t.borderSubtle, width: 1)),
      ),
      child: SafeArea(
        top: false,
        child: Padding(
          padding: const EdgeInsets.fromLTRB(6, 7, 6, 6),
          child: LayoutBuilder(
            builder: (context, constraints) {
              final slotWidth = constraints.maxWidth / _tabs.length;
              final pillWidth = (slotWidth - 6).clamp(54.0, 76.0);
              final pillSlide = reducedMotion
                  ? AlwaysStoppedAnimation<Offset>(Offset(selectedIndex.toDouble(), 0))
                  : Tween<Offset>(
                      begin: Offset(capsuleFrom, 0),
                      end: Offset(capsuleTo, 0),
                    ).animate(animation);
              return SizedBox(
                height: 52,
                child: Stack(
                  alignment: Alignment.centerLeft,
                  children: [
                    // GPU-translated full-enclosure capsule indicator (zero layout per frame)
                    SlideTransition(
                      position: pillSlide,
                      child: SizedBox(
                        width: slotWidth,
                        height: 52,
                        child: Center(
                          child: Container(
                            width: pillWidth,
                            height: 48,
                            decoration: BoxDecoration(
                              color: t.accentContainer,
                              borderRadius: BorderRadius.circular(18),
                            ),
                          ),
                        ),
                      ),
                    ),
                    // Foreground 5 tab buttons
                    Row(
                      children: [
                        for (var i = 0; i < _tabs.length; i++)
                          Expanded(
                            child: _CapsuleTabItem(
                              label: _tabs[i].label,
                              icon: _tabs[i].icon,
                              activeIcon: _tabs[i].activeIcon,
                              selected: selectedIndex == i,
                              showDot: i == 0 && showIntelDot,
                              duration: dur,
                              onTap: () => onSelected(i),
                            ),
                          ),
                      ],
                    ),
                  ],
                ),
              );
            },
          ),
        ),
      ),
    );
  }
}

class _CapsuleTabItem extends StatelessWidget {
  const _CapsuleTabItem({
    required this.label,
    required this.icon,
    required this.activeIcon,
    required this.selected,
    required this.showDot,
    required this.duration,
    required this.onTap,
  });

  final String label;
  final IconData icon;
  final IconData activeIcon;
  final bool selected;
  final bool showDot;
  final Duration duration;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final fg = selected ? t.accentOnContainer : t.textSecondary;

    return GestureDetector(
      behavior: HitTestBehavior.opaque,
      onTap: onTap,
      child: Column(
        mainAxisAlignment: MainAxisAlignment.center,
        mainAxisSize: MainAxisSize.max,
        children: [
          Stack(
            clipBehavior: Clip.none,
            children: [
              Icon(
                selected ? activeIcon : icon,
                size: 21,
                color: fg,
              ),
              if (showDot)
                Positioned(
                  right: -4,
                  top: -2,
                  child: Container(
                    width: 7.5,
                    height: 7.5,
                    decoration: BoxDecoration(color: t.amber, shape: BoxShape.circle),
                  ),
                ),
            ],
          ),
          const SizedBox(height: 2),
          AnimatedDefaultTextStyle(
            duration: duration,
            curve: Curves.fastOutSlowIn,
            style: TextStyle(
              fontSize: 11.0,
              fontWeight: FontWeight.w600,
              color: fg,
              height: 1.15,
            ),
            child: Text(label, maxLines: 1, softWrap: false, overflow: TextOverflow.fade),
          ),
        ],
      ),
    );
  }
}
