import 'package:flutter/material.dart';

import '../design/design_tokens.dart';
import '../design/motion_physics.dart';
import '../state/workspace_store.dart';

/// Sliding category selector matching `.selector-bar` on WinUI 3 Desktop (28px compact, all 6 tabs fit cleanly)
/// and Material 3 Expressive spring pill on Android Mobile.
class SlidingCategoryBar extends StatefulWidget {
  const SlidingCategoryBar({
    super.key,
    required this.activeTab,
    required this.onSelect,
    required this.reducedMotion,
    this.isDesktop = false,
    this.trailing,
  });

  final LiveFilterTab activeTab;
  final ValueChanged<LiveFilterTab> onSelect;
  final bool reducedMotion;
  final bool isDesktop;
  final Widget? trailing;

  @override
  State<SlidingCategoryBar> createState() => _SlidingCategoryBarState();
}

class _SlidingCategoryBarState extends State<SlidingCategoryBar> {
  final GlobalKey _rowKey = GlobalKey();
  final Map<LiveFilterTab, GlobalKey> _tabKeys = {
    for (final tab in LiveFilterTab.values) tab: GlobalKey(),
  };
  final ScrollController _scrollCtrl = ScrollController();

  double _pillLeft = 0;
  double _pillWidth = 0;
  bool _measured = false;

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addPostFrameCallback((_) => _measureActive(animateScroll: false));
  }

  @override
  void didUpdateWidget(covariant SlidingCategoryBar oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.activeTab != widget.activeTab || oldWidget.isDesktop != widget.isDesktop) {
      WidgetsBinding.instance.addPostFrameCallback((_) => _measureActive(animateScroll: true));
    }
  }

  @override
  void dispose() {
    _scrollCtrl.dispose();
    super.dispose();
  }

  void _measureActive({required bool animateScroll}) {
    if (!mounted) return;
    final rowBox = _rowKey.currentContext?.findRenderObject() as RenderBox?;
    final tabBox = _tabKeys[widget.activeTab]?.currentContext?.findRenderObject() as RenderBox?;
    if (rowBox == null || tabBox == null || !rowBox.attached || !tabBox.attached) return;

    final offset = tabBox.localToGlobal(Offset.zero, ancestor: rowBox);
    final width = tabBox.size.width;
    if ((offset.dx - _pillLeft).abs() > 0.5 || (width - _pillWidth).abs() > 0.5 || !_measured) {
      setState(() {
        _pillLeft = offset.dx;
        _pillWidth = width;
        _measured = true;
      });
    }

    if (animateScroll && _scrollCtrl.hasClients && _scrollCtrl.position.maxScrollExtent > 0) {
      final viewport = _scrollCtrl.position.viewportDimension;
      final target = (offset.dx + width / 2 - viewport / 2).clamp(
        0.0,
        _scrollCtrl.position.maxScrollExtent,
      );
      if (widget.reducedMotion) {
        _scrollCtrl.jumpTo(target);
      } else {
        _scrollCtrl.animateTo(
          target,
          duration: MotionPhysics.m3CategorySlide,
          curve: MotionPhysics.m3Emphasized,
        );
      }
    }
  }

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final isBreaking = widget.activeTab.isBreaking;
    final duration = MotionPhysics.resolve(
      widget.isDesktop ? MotionPhysics.winuiSelectorSlide : MotionPhysics.m3CategorySlide,
      reducedMotion: widget.reducedMotion,
    );
    final curve = widget.isDesktop ? MotionPhysics.fluentStandard : MotionPhysics.m3Spring;

    final pillBg = widget.isDesktop
        ? (isBreaking ? t.amberSoft : t.accentSoft)
        : (isBreaking ? t.amberSoft : t.accentContainer);
    final underlineColor = isBreaking ? t.amberBar : t.accent;

    final tabsContent = SingleChildScrollView(
      controller: _scrollCtrl,
      scrollDirection: Axis.horizontal,
      physics: const BouncingScrollPhysics(),
      child: NotificationListener<SizeChangedLayoutNotification>(
        onNotification: (_) {
          WidgetsBinding.instance.addPostFrameCallback((_) => _measureActive(animateScroll: false));
          return false;
        },
        child: SizeChangedLayoutNotifier(
          child: SizedBox(
            height: widget.isDesktop ? 28 : 38,
            child: Stack(
              key: _rowKey,
              clipBehavior: Clip.none,
              children: [
                if (_measured)
                  AnimatedPositioned(
                    duration: duration,
                    curve: curve,
                    left: _pillLeft,
                    top: widget.isDesktop ? 0 : 3,
                    width: _pillWidth,
                    height: widget.isDesktop ? 28 : 32,
                    child: AnimatedContainer(
                      duration: duration,
                      curve: MotionPhysics.fluentStandard,
                      decoration: BoxDecoration(
                        color: pillBg,
                        borderRadius: BorderRadius.circular(widget.isDesktop ? 5 : 999),
                      ),
                    ),
                  ),
                if (widget.isDesktop && _measured)
                  AnimatedPositioned(
                    duration: duration,
                    curve: curve,
                    left: _pillLeft + 7,
                    bottom: 0,
                    width: (_pillWidth - 14).clamp(10.0, 200.0),
                    height: 2.5,
                    child: AnimatedContainer(
                      duration: duration,
                      decoration: BoxDecoration(
                        color: underlineColor,
                        borderRadius: BorderRadius.circular(99),
                      ),
                    ),
                  ),
                Row(
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    for (final tab in LiveFilterTab.values) _buildTabItem(tab, t),
                  ],
                ),
              ],
            ),
          ),
        ),
      ),
    );

    if (widget.trailing == null) return tabsContent;

    return Row(
      children: [
        Expanded(child: tabsContent),
        const SizedBox(width: 6),
        widget.trailing!,
      ],
    );
  }

  LiveFilterTab? _hoveredTab;

  Widget _buildTabItem(LiveFilterTab tab, IntelDesignTokens t) {
    final active = tab == widget.activeTab;
    final hovered = _hoveredTab == tab && !active;
    final Color textColor;
    if (active) {
      textColor = tab.isBreaking ? t.amber : (widget.isDesktop ? t.accent : t.accentOnContainer);
    } else {
      textColor = hovered ? t.textPrimary : t.textSecondary;
    }

    return Padding(
      padding: EdgeInsets.only(right: widget.isDesktop ? 2 : 4),
      child: MouseRegion(
        cursor: SystemMouseCursors.click,
        onEnter: (_) => setState(() => _hoveredTab = tab),
        onExit: (_) {
          if (_hoveredTab == tab) setState(() => _hoveredTab = null);
        },
        child: GestureDetector(
          key: _tabKeys[tab],
          behavior: HitTestBehavior.opaque,
          onTap: () {
            if (!widget.isDesktop) IntelHaptics.selection();
            widget.onSelect(tab);
          },
          child: AnimatedContainer(
            duration: const Duration(milliseconds: 120),
            curve: Curves.easeOutCubic,
            height: widget.isDesktop ? 28 : 38,
            padding: EdgeInsets.symmetric(horizontal: widget.isDesktop ? 8 : 13),
            decoration: BoxDecoration(
              color: widget.isDesktop && hovered ? t.surfaceSubtleHover : Colors.transparent,
              borderRadius: BorderRadius.circular(widget.isDesktop ? 5 : 999),
            ),
            alignment: Alignment.center,
            child: Text(
              tab.label,
              style: TextStyle(
                fontSize: widget.isDesktop ? 13 : 13.5,
                fontWeight: active ? t.wSemiBold : t.wMedium,
                fontVariations: active ? t.varSemiBold : t.varMedium,
                color: textColor,
              ),
            ),
          ),
        ),
      ),
    );
  }
}
