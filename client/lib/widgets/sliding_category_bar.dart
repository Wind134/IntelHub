import 'package:flutter/material.dart';

import '../design/design_tokens.dart';
import '../design/motion_physics.dart';
import '../state/workspace_store.dart';

/// Sliding category selector shared across WinUI 3 Desktop (SelectorBar with 150ms pill + 2.5px bottom bar)
/// and Android Material 3 Expressive (240ms spring pill that morphs to amber on >=8 breaking tab).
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

    if (animateScroll && _scrollCtrl.hasClients) {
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
    final underlineColor = isBreaking ? t.amber : t.accent;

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
            height: widget.isDesktop ? 34 : 38,
            child: Stack(
              key: _rowKey,
              clipBehavior: Clip.none,
              children: [
                if (_measured)
                  AnimatedPositioned(
                    duration: duration,
                    curve: curve,
                    left: _pillLeft,
                    top: widget.isDesktop ? 2 : 3,
                    width: _pillWidth,
                    height: widget.isDesktop ? 30 : 32,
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
                    left: _pillLeft + 8,
                    bottom: 0,
                    width: (_pillWidth - 16).clamp(8.0, 200.0),
                    height: 2.5,
                    child: AnimatedContainer(
                      duration: duration,
                      decoration: BoxDecoration(
                        color: underlineColor,
                        borderRadius: BorderRadius.circular(2),
                      ),
                    ),
                  ),
                Row(
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    for (final tab in LiveFilterTab.values)
                      _buildTabItem(tab, t),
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

  Widget _buildTabItem(LiveFilterTab tab, IntelDesignTokens t) {
    final active = tab == widget.activeTab;
    final Color textColor;
    if (active) {
      textColor = tab.isBreaking ? t.amber : (widget.isDesktop ? t.accent : t.accentOnContainer);
    } else {
      textColor = tab.isBreaking ? t.amber.withValues(alpha: 0.85) : t.textSecondary;
    }

    return Padding(
      padding: EdgeInsets.only(right: widget.isDesktop ? 2 : 4),
      child: Material(
        color: Colors.transparent,
        child: InkWell(
          key: _tabKeys[tab],
          borderRadius: BorderRadius.circular(widget.isDesktop ? 5 : 999),
          hoverColor: t.hoverBg,
          onTap: () {
            if (!widget.isDesktop) IntelHaptics.selection();
            widget.onSelect(tab);
          },
          child: Container(
            height: widget.isDesktop ? 34 : 38,
            padding: EdgeInsets.symmetric(horizontal: widget.isDesktop ? 10 : 13),
            alignment: Alignment.center,
            child: Text(
              tab.label,
              style: TextStyle(
                fontSize: widget.isDesktop ? 12.5 : 13.5,
                fontWeight: active ? FontWeight.w700 : (widget.isDesktop ? FontWeight.w400 : FontWeight.w500),
                color: textColor,
              ),
            ),
          ),
        ),
      ),
    );
  }
}
