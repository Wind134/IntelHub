import 'package:flutter/material.dart';

import '../design/design_tokens.dart';
import '../design/motion_physics.dart';
import '../state/workspace_store.dart';

/// Generic sliding pill selector bar reused by both Live and Firsthand feeds
/// across WinUI 3 Desktop (28px compact) and Android Material 3 (38px spring pill).
class SlidingPillTabBar<T> extends StatefulWidget {
  const SlidingPillTabBar({
    super.key,
    required this.values,
    required this.activeValue,
    required this.labelOf,
    required this.onSelect,
    required this.reducedMotion,
    this.isHighlight,
    this.isDesktop = false,
    this.trailing,
  });

  final List<T> values;
  final T activeValue;
  final String Function(T) labelOf;
  final bool Function(T)? isHighlight;
  final ValueChanged<T> onSelect;
  final bool reducedMotion;
  final bool isDesktop;
  final Widget? trailing;

  @override
  State<SlidingPillTabBar<T>> createState() => _SlidingPillTabBarState<T>();
}

class _SlidingPillTabBarState<T> extends State<SlidingPillTabBar<T>> {
  final GlobalKey _rowKey = GlobalKey();
  late Map<T, GlobalKey> _tabKeys;
  final ScrollController _scrollCtrl = ScrollController();

  double _pillLeft = 0;
  double _pillWidth = 0;
  bool _measured = false;
  T? _hoveredTab;

  @override
  void initState() {
    super.initState();
    _tabKeys = {for (final v in widget.values) v: GlobalKey()};
    WidgetsBinding.instance.addPostFrameCallback((_) => _measureActive(animateScroll: false));
  }

  @override
  void didUpdateWidget(covariant SlidingPillTabBar<T> oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.values.length != widget.values.length) {
      _tabKeys = {for (final v in widget.values) v: GlobalKey()};
      _measured = false;
    }
    if (oldWidget.activeValue != widget.activeValue || oldWidget.isDesktop != widget.isDesktop) {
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
    final tabBox = _tabKeys[widget.activeValue]?.currentContext?.findRenderObject() as RenderBox?;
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
    final isHighlight = widget.isHighlight?.call(widget.activeValue) ?? false;
    final duration = MotionPhysics.resolve(
      widget.isDesktop ? MotionPhysics.winuiSelectorSlide : MotionPhysics.m3CategorySlide,
      reducedMotion: widget.reducedMotion,
    );
    final curve = widget.isDesktop ? MotionPhysics.fluentStandard : MotionPhysics.m3Spring;

    final pillBg = widget.isDesktop
        ? (isHighlight ? t.amberSoft : t.accentSoft)
        : (isHighlight ? t.amberSoft : t.accentContainer);
    final underlineColor = isHighlight ? t.amberBar : t.accent;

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
                    for (final tab in widget.values) _buildTabItem(tab, t),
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

  Widget _buildTabItem(T tab, IntelDesignTokens t) {
    final active = tab == widget.activeValue;
    final hovered = _hoveredTab == tab && !active;
    final highlight = widget.isHighlight?.call(tab) ?? false;
    final Color textColor;
    if (active) {
      textColor = highlight ? t.amber : (widget.isDesktop ? t.accent : t.accentOnContainer);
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
              widget.labelOf(tab),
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

/// Sliding category selector for the main Live stream.
class SlidingCategoryBar extends StatelessWidget {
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
  Widget build(BuildContext context) {
    return SlidingPillTabBar<LiveFilterTab>(
      values: LiveFilterTab.values,
      activeValue: activeTab,
      labelOf: (t) => t.label,
      isHighlight: (t) => t.isBreaking,
      onSelect: onSelect,
      reducedMotion: reducedMotion,
      isDesktop: isDesktop,
      trailing: trailing,
    );
  }
}
