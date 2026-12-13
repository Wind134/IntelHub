import 'package:flutter/material.dart';

import '../core/models.dart';
import '../desktop/winui_detail_pane.dart';
import '../design/design_tokens.dart';
import '../design/motion_physics.dart';
import '../state/workspace_store.dart';
import '../views/archive_view.dart';
import '../views/briefing_view.dart';
import '../views/settings_view.dart';
import 'm3_detail_page.dart';
import 'm3_live_page.dart';

/// Android Material 3 Expressive 4-Tab Bottom Navigation Shell.
class M3Shell extends StatefulWidget {
  const M3Shell({super.key, required this.store});

  final IntelWorkspaceStore store;

  @override
  State<M3Shell> createState() => _M3ShellState();
}

class _M3ShellState extends State<M3Shell> {
  final ScrollController _liveScrollCtrl = ScrollController();

  late int _navIndex;
  late bool _showLiveDot;
  late bool _reducedMotion;

  @override
  void initState() {
    super.initState();
    _syncShellFields();
    widget.store.addListener(_onStoreChanged);
    widget.store.onNotificationEventOpened = _handleNotificationOpened;
    widget.store.onSystemMessage = _showMessage;
  }

  @override
  void dispose() {
    widget.store.removeListener(_onStoreChanged);
    _liveScrollCtrl.dispose();
    super.dispose();
  }

  void _syncShellFields() {
    _navIndex = widget.store.navIndex;
    _showLiveDot = widget.store.unreadLiveNavDot && widget.store.navIndex != 0;
    _reducedMotion = widget.store.reducedMotion;
  }

  void _onStoreChanged() {
    final nextIndex = widget.store.navIndex;
    final nextDot = widget.store.unreadLiveNavDot && nextIndex != 0;
    final nextReduced = widget.store.reducedMotion;
    if (nextIndex == _navIndex && nextDot == _showLiveDot && nextReduced == _reducedMotion) {
      return;
    }
    setState(() {
      _navIndex = nextIndex;
      _showLiveDot = nextDot;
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
      // Tap active Live tab -> flush pending + scroll to top smoothly
      widget.store.flushPendingEvents();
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
      body: _AnimatedTabStack(
        index: _navIndex,
        reducedMotion: _reducedMotion,
        children: [
          _ActiveAwareTabPane(
            store: store,
            tabIndex: 0,
            active: _navIndex == 0,
            builder: (_) => M3LivePage(store: store, scrollController: _liveScrollCtrl),
          ),
          _ActiveAwareTabPane(
            store: store,
            tabIndex: 1,
            active: _navIndex == 1,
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
            tabIndex: 2,
            active: _navIndex == 2,
            builder: (_) => BriefingView(
              store: store,
              isDesktop: false,
              onShowToast: _showMessage,
            ),
          ),
          _ActiveAwareTabPane(
            store: store,
            tabIndex: 3,
            active: _navIndex == 3,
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
          showLiveDot: _showLiveDot,
          reducedMotion: _reducedMotion,
          onSelected: _onTabTapped,
        ),
      ),
    );
  }
}

/// Isolates each tab page in its own RepaintBoundary and skips rebuilds while offscreen
/// or during pure nav-index switches.
class _ActiveAwareTabPane extends StatefulWidget {
  const _ActiveAwareTabPane({
    required this.store,
    required this.tabIndex,
    required this.active,
    required this.builder,
  });

  final IntelWorkspaceStore store;
  final int tabIndex;
  final bool active;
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
      child: TickerMode(
        enabled: widget.active,
        child: _cached!,
      ),
    );
  }
}

/// Keeps all 4 bottom-tab subtrees alive (preserving scroll positions and filters) while playing
/// a true dual-page GPU-composited horizontal cross-slide + cross-fade transition (no hard cut).
class _AnimatedTabStack extends StatefulWidget {
  const _AnimatedTabStack({
    required this.index,
    required this.reducedMotion,
    required this.children,
  });

  final int index;
  final bool reducedMotion;
  final List<Widget> children;

  @override
  State<_AnimatedTabStack> createState() => _AnimatedTabStackState();
}

class _AnimatedTabStackState extends State<_AnimatedTabStack> with SingleTickerProviderStateMixin {
  static const Animation<Offset> _kZeroOffset = AlwaysStoppedAnimation<Offset>(Offset.zero);

  late final AnimationController _ctrl;
  late final CurvedAnimation _slideCurve;
  late final CurvedAnimation _inFadeCurve;
  late final CurvedAnimation _outFadeCurve;
  late final Animation<double> _inFade;
  late final Animation<double> _outFade;
  late Animation<Offset> _inSlide;
  late Animation<Offset> _outSlide;

  int? _fromIndex;

  @override
  void initState() {
    super.initState();
    _ctrl = AnimationController(
      vsync: this,
      duration: const Duration(milliseconds: 260),
      value: 1.0,
    )..addStatusListener(_onAnimStatus);

    _slideCurve = CurvedAnimation(parent: _ctrl, curve: Curves.fastOutSlowIn);
    _inFadeCurve = CurvedAnimation(
      parent: _ctrl,
      curve: const Interval(0.06, 1.0, curve: Curves.easeOutCubic),
    );
    _outFadeCurve = CurvedAnimation(
      parent: _ctrl,
      curve: const Interval(0.0, 0.72, curve: Curves.easeOutCubic),
    );
    _inFade = _inFadeCurve;
    _outFade = Tween<double>(begin: 1.0, end: 0.0).animate(_outFadeCurve);
    _inSlide = _kZeroOffset;
    _outSlide = _kZeroOffset;
  }

  void _onAnimStatus(AnimationStatus status) {
    if (status == AnimationStatus.completed && _fromIndex != null && mounted) {
      setState(() => _fromIndex = null);
    }
  }

  @override
  void didUpdateWidget(covariant _AnimatedTabStack oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.index != widget.index) {
      if (widget.reducedMotion) {
        _fromIndex = null;
        _ctrl.value = 1.0;
      } else {
        final dir = widget.index > oldWidget.index ? 1.0 : -1.0;
        _fromIndex = oldWidget.index;
        _inSlide = Tween<Offset>(
          begin: Offset(0.075 * dir, 0),
          end: Offset.zero,
        ).animate(_slideCurve);
        _outSlide = Tween<Offset>(
          begin: Offset.zero,
          end: Offset(-0.075 * dir, 0),
        ).animate(_slideCurve);
        _ctrl.forward(from: 0.0);
      }
    }
  }

  @override
  void dispose() {
    _ctrl.removeStatusListener(_onAnimStatus);
    _slideCurve.dispose();
    _inFadeCurve.dispose();
    _outFadeCurve.dispose();
    _ctrl.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final animating = !widget.reducedMotion && _fromIndex != null && _fromIndex != widget.index;
    return ClipRect(
      child: Stack(
        fit: StackFit.expand,
        children: [
          for (var i = 0; i < widget.children.length; i++) _buildSlot(i, animating),
        ],
      ),
    );
  }

  Widget _buildSlot(int i, bool animating) {
    final isTarget = i == widget.index;
    final isOutgoing = animating && i == _fromIndex;
    final isVisible = isTarget || isOutgoing;

    final Animation<Offset> slideAnim;
    final Animation<double> fadeAnim;
    if (isTarget && animating) {
      slideAnim = _inSlide;
      fadeAnim = _inFade;
    } else if (isOutgoing) {
      slideAnim = _outSlide;
      fadeAnim = _outFade;
    } else {
      slideAnim = _kZeroOffset;
      fadeAnim = kAlwaysCompleteAnimation;
    }

    return Positioned.fill(
      child: Offstage(
        offstage: !isVisible,
        child: IgnorePointer(
          ignoring: !isTarget,
          child: SlideTransition(
            position: slideAnim,
            child: FadeTransition(
              opacity: fadeAnim,
              child: widget.children[i],
            ),
          ),
        ),
      ),
    );
  }
}

/// Custom Material 3 Expressive bottom bar with a gliding full-enclosure capsule indicator
/// that wraps BOTH icon and text label and extends edge-to-edge beneath Android's gesture bar.
class _M3CapsuleBottomBar extends StatelessWidget {
  const _M3CapsuleBottomBar({
    required this.selectedIndex,
    required this.showLiveDot,
    required this.reducedMotion,
    required this.onSelected,
  });

  final int selectedIndex;
  final bool showLiveDot;
  final bool reducedMotion;
  final ValueChanged<int> onSelected;

  static const _tabs = <({String label, IconData icon, IconData activeIcon})>[
    (label: '实时', icon: Icons.bolt_outlined, activeIcon: Icons.bolt_rounded),
    (label: '历史库', icon: Icons.inventory_2_outlined, activeIcon: Icons.inventory_2_rounded),
    (label: '内参', icon: Icons.auto_stories_outlined, activeIcon: Icons.auto_stories_rounded),
    (label: '系统', icon: Icons.settings_outlined, activeIcon: Icons.settings_rounded),
  ];

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final dur = MotionPhysics.resolve(
      const Duration(milliseconds: 260),
      reducedMotion: reducedMotion,
    );
    final alignX = _tabs.length <= 1 ? 0.0 : -1.0 + (selectedIndex * 2.0 / (_tabs.length - 1));

    return DecoratedBox(
      decoration: BoxDecoration(
        color: t.cardBg,
        border: Border(top: BorderSide(color: t.borderSubtle, width: 1)),
      ),
      child: SafeArea(
        top: false,
        child: Padding(
          padding: const EdgeInsets.fromLTRB(10, 7, 10, 6),
          child: LayoutBuilder(
            builder: (context, constraints) {
              final slotWidth = constraints.maxWidth / _tabs.length;
              final pillWidth = (slotWidth - 10).clamp(62.0, 88.0);
              return SizedBox(
                height: 52,
                child: Stack(
                  alignment: Alignment.center,
                  children: [
                    // Gliding full-enclosure capsule indicator
                    AnimatedAlign(
                      duration: dur,
                      curve: Curves.fastOutSlowIn,
                      alignment: Alignment(alignX, 0),
                      child: SizedBox(
                        width: slotWidth,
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
                    // Foreground 4 tab buttons
                    Row(
                      children: [
                        for (var i = 0; i < _tabs.length; i++)
                          Expanded(
                            child: _CapsuleTabItem(
                              label: _tabs[i].label,
                              icon: _tabs[i].icon,
                              activeIcon: _tabs[i].activeIcon,
                              selected: selectedIndex == i,
                              showDot: i == 0 && showLiveDot,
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
              fontSize: 11.5,
              fontWeight: FontWeight.w600,
              color: fg,
              height: 1.15,
            ),
            child: Text(label, maxLines: 1),
          ),
        ],
      ),
    );
  }
}
