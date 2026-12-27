import 'dart:async';
import 'dart:io';
import 'dart:math' as math;

import 'package:flutter/gestures.dart';
import 'package:flutter/material.dart';
import 'package:flutter/scheduler.dart';

class FluidMotionScope extends InheritedWidget {
  final bool enabled;

  const FluidMotionScope({
    super.key,
    required this.enabled,
    required super.child,
  });

  static bool of(BuildContext context) {
    return context.dependOnInheritedWidgetOfExactType<FluidMotionScope>()?.enabled ?? true;
  }

  @override
  bool updateShouldNotify(FluidMotionScope oldWidget) => enabled != oldWidget.enabled;
}

ScrollPhysics fluidScrollPhysics(bool enabled, {bool alwaysScrollable = false}) {
  final base = enabled
      ? const BouncingScrollPhysics(decelerationRate: ScrollDecelerationRate.fast)
      : const ClampingScrollPhysics();
  return alwaysScrollable ? AlwaysScrollableScrollPhysics(parent: base) : base;
}

/// Windows 高刷惯性滚轮容器：基于 vsync Ticker 的指数阻尼插值，屏蔽子 Scrollable 同帧二次跳变并限制连续倍增。
class FluidScrollArea extends StatefulWidget {
  final ScrollController controller;
  final Widget child;
  final bool? forceWindowsOverride;

  const FluidScrollArea({
    super.key,
    required this.controller,
    required this.child,
    @visibleForTesting this.forceWindowsOverride,
  });

  @override
  State<FluidScrollArea> createState() => _FluidScrollAreaState();
}

class _FluidScrollAreaState extends State<FluidScrollArea> with SingleTickerProviderStateMixin {
  late final Ticker _ticker;
  double _targetOffset = 0;
  Duration _lastTick = Duration.zero;
  DateTime _lastWheelAt = DateTime.fromMillisecondsSinceEpoch(0);
  double _streakBoost = 1.0;
  double _lastDirection = 0;
  int _restoreEpoch = 0;

  @override
  void initState() {
    super.initState();
    _ticker = createTicker(_onTick);
  }

  @override
  void dispose() {
    _ticker.dispose();
    super.dispose();
  }

  void _stopMomentum() {
    if (_ticker.isActive) {
      _ticker.stop();
    }
    _lastTick = Duration.zero;
    _streakBoost = 1.0;
    _lastDirection = 0;
  }

  void _onTick(Duration elapsed) {
    if (!mounted || widget.controller.positions.length != 1) {
      _stopMomentum();
      return;
    }
    final pos = widget.controller.position;
    final dt = _lastTick == Duration.zero
        ? (1.0 / 120.0)
        : ((elapsed - _lastTick).inMicroseconds / 1000000.0).clamp(0.001, 0.05);
    _lastTick = elapsed;

    final dpr = MediaQuery.maybeDevicePixelRatioOf(context) ?? 1.0;
    final invDpr = dpr > 0 ? 1.0 / dpr : 1.0;
    final clampedTarget = _targetOffset.clamp(pos.minScrollExtent, pos.maxScrollExtent);
    _targetOffset = clampedTarget;
    final diff = clampedTarget - pos.pixels;

    if (diff.abs() < 0.5 * invDpr) {
      if ((pos.pixels - clampedTarget).abs() > 0.01) {
        widget.controller.jumpTo(clampedTarget);
      }
      _stopMomentum();
      return;
    }

    // 帧率无关指数衰减并对齐物理像素网格，避免 Windows ANGLE D3D11 亚像素接缝伪影
    final factor = 1.0 - math.exp(-11.5 * dt);
    final rawNext = (pos.pixels + diff * factor).clamp(pos.minScrollExtent, pos.maxScrollExtent);
    final snappedNext = dpr > 0 ? (rawNext * dpr).roundToDouble() / dpr : rawNext;
    final next = snappedNext.clamp(pos.minScrollExtent, pos.maxScrollExtent);
    if ((next - pos.pixels).abs() >= 0.25 * invDpr) {
      widget.controller.jumpTo(next);
    }
  }

  void _handlePointerSignal(PointerSignalEvent event, bool fluidEnabled) {
    final isWin = widget.forceWindowsOverride ?? Platform.isWindows;
    if (!fluidEnabled || !isWin) return;
    if (event is! PointerScrollEvent || event.kind != PointerDeviceKind.mouse) return;
    if (widget.controller.positions.length != 1) return;
    if (event.scrollDelta.dy == 0) return;

    final pos = widget.controller.position;
    final prePixels = pos.pixels;
    final dir = event.scrollDelta.dy.sign;
    final now = DateTime.now();
    final gapMs = now.difference(_lastWheelAt).inMilliseconds;
    _lastWheelAt = now;

    // 反转方向或停顿超过 180ms 立即重置目标锚点与动量倍率，避免累积旧目标产生突跃
    if (!_ticker.isActive || gapMs > 180 || (_lastDirection != 0 && dir != _lastDirection)) {
      _targetOffset = prePixels;
      _streakBoost = 1.0;
    } else if (gapMs < 110) {
      _streakBoost = (_streakBoost + 0.06).clamp(1.0, 1.28);
    }
    _lastDirection = dir;

    final scaled = event.scrollDelta.dy * 1.05 * _streakBoost;
    final clampedDelta = scaled.clamp(-220.0, 220.0);
    _targetOffset = (_targetOffset + clampedDelta).clamp(pos.minScrollExtent, pos.maxScrollExtent);

    // 子 Scrollable 会在 PointerSignalResolver.resolve 后同步调用 pointerScroll 修改 pos.pixels；
    // 在本帧绘制前回退到 prePixels，确保仅由 _onTick 独占平滑驱动，杜绝一次滚轮触发双倍位移。
    final epoch = ++_restoreEpoch;
    scheduleMicrotask(() {
      if (!mounted || epoch != _restoreEpoch || widget.controller.positions.length != 1) return;
      final clampedPre = prePixels.clamp(pos.minScrollExtent, pos.maxScrollExtent);
      if ((widget.controller.position.pixels - clampedPre).abs() > 0.01) {
        widget.controller.jumpTo(clampedPre);
      }
      if (!_ticker.isActive) {
        _lastTick = Duration.zero;
        _ticker.start();
      }
    });
  }

  @override
  Widget build(BuildContext context) {
    final enabled = FluidMotionScope.of(context);
    final isWin = widget.forceWindowsOverride ?? Platform.isWindows;
    if (!isWin || !enabled) {
      return widget.child;
    }
    return Listener(
      onPointerDown: (_) => _stopMomentum(),
      onPointerSignal: (ev) => _handlePointerSignal(ev, enabled),
      child: widget.child,
    );
  }
}

class FluidInteractiveCard extends StatefulWidget {
  final Widget child;
  final VoidCallback onTap;
  final bool animateEntrance;
  final int entranceDelayMs;

  const FluidInteractiveCard({
    super.key,
    required this.child,
    required this.onTap,
    this.animateEntrance = true,
    this.entranceDelayMs = 0,
  });

  @override
  State<FluidInteractiveCard> createState() => _FluidInteractiveCardState();
}

class _FluidInteractiveCardState extends State<FluidInteractiveCard> with SingleTickerProviderStateMixin {
  late final AnimationController _enterCtrl;
  late final Animation<double> _fadeAnim;
  late final Animation<Offset> _slideAnim;
  bool _pressed = false;
  bool _hovered = false;
  bool _started = false;

  @override
  void initState() {
    super.initState();
    _enterCtrl = AnimationController(
      vsync: this,
      duration: const Duration(milliseconds: 260),
    );
    final curved = CurvedAnimation(parent: _enterCtrl, curve: Curves.easeOutCubic);
    _fadeAnim = Tween<double>(begin: 0.0, end: 1.0).animate(curved);
    _slideAnim = Tween<Offset>(begin: const Offset(0, 0.045), end: Offset.zero).animate(curved);
  }

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    if (!_started) {
      _started = true;
      final fluid = FluidMotionScope.of(context);
      if (!fluid || !widget.animateEntrance) {
        _enterCtrl.value = 1.0;
      } else if (widget.entranceDelayMs > 0) {
        Future.delayed(Duration(milliseconds: widget.entranceDelayMs), () {
          if (mounted) _enterCtrl.forward();
        });
      } else {
        _enterCtrl.forward();
      }
    }
  }

  @override
  void dispose() {
    _enterCtrl.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final fluid = FluidMotionScope.of(context);
    if (!fluid) return widget.child;

    final scale = _pressed ? 0.985 : (_hovered ? 1.006 : 1.0);
    return FadeTransition(
      opacity: _fadeAnim,
      child: SlideTransition(
        position: _slideAnim,
        child: MouseRegion(
          onEnter: (_) => setState(() => _hovered = true),
          onExit: (_) => setState(() => _hovered = false),
          child: Listener(
            onPointerDown: (_) => setState(() => _pressed = true),
            onPointerUp: (_) => setState(() => _pressed = false),
            onPointerCancel: (_) => setState(() => _pressed = false),
            child: AnimatedScale(
              scale: scale,
              duration: const Duration(milliseconds: 140),
              curve: Curves.easeOutCubic,
              child: widget.child,
            ),
          ),
        ),
      ),
    );
  }
}

/// Material 3 Emphasized Decelerate / Accelerate curves for native Android motion feel.
const Cubic _kM3EmphasizedDecelerate = Cubic(0.05, 0.7, 0.1, 1.0);
const Cubic _kM3EmphasizedAccelerate = Cubic(0.3, 0.0, 0.8, 0.15);

class FluidPageRoute<T> extends PageRouteBuilder<T> {
  FluidPageRoute({
    required WidgetBuilder builder,
    bool fluid = true,
  }) : super(
          transitionDuration: Duration(milliseconds: fluid ? 300 : 120),
          reverseTransitionDuration: Duration(milliseconds: fluid ? 240 : 100),
          pageBuilder: (context, animation, secondaryAnimation) => builder(context),
          transitionsBuilder: (context, animation, secondaryAnimation, child) {
            if (!fluid) return child;
            final inSlide = Tween<Offset>(
              begin: const Offset(0.18, 0),
              end: Offset.zero,
            ).animate(CurvedAnimation(
              parent: animation,
              curve: _kM3EmphasizedDecelerate,
              reverseCurve: _kM3EmphasizedAccelerate,
            ));
            final inFade = CurvedAnimation(
              parent: animation,
              curve: const Interval(0.0, 0.4, curve: Curves.easeOut),
              reverseCurve: const Interval(0.6, 1.0, curve: Curves.easeIn),
            );
            final outParallax = Tween<Offset>(
              begin: Offset.zero,
              end: const Offset(-0.06, 0),
            ).animate(CurvedAnimation(
              parent: secondaryAnimation,
              curve: _kM3EmphasizedDecelerate,
            ));
            return SlideTransition(
              position: outParallax,
              child: SlideTransition(
                position: inSlide,
                child: FadeTransition(opacity: inFade, child: child),
              ),
            );
          },
        );
}

/// Material 3 标准 Fade-Through 顶层切页容器：旧页先在 0~30% 淡出消失，新页再从 30%~100% 缩放淡入，彻底杜绝双页重叠残影，同时保留各 Tab 滚动位置。
class FluidIndexedStack extends StatefulWidget {
  final int index;
  final List<Widget> children;
  final Axis axis;

  const FluidIndexedStack({
    super.key,
    required this.index,
    required this.children,
    this.axis = Axis.horizontal,
  });

  @override
  State<FluidIndexedStack> createState() => _FluidIndexedStackState();
}

class _FluidIndexedStackState extends State<FluidIndexedStack> with SingleTickerProviderStateMixin {
  static const double _exitEnd = 0.30;

  late final AnimationController _ctrl;
  late int _currentIndex;
  int? _previousIndex;

  @override
  void initState() {
    super.initState();
    _currentIndex = widget.index;
    _ctrl = AnimationController(
      vsync: this,
      duration: const Duration(milliseconds: 280),
      value: 1.0,
    )..addStatusListener((st) {
        if (st == AnimationStatus.completed && mounted && _previousIndex != null) {
          setState(() => _previousIndex = null);
        }
      });
  }

  @override
  void didUpdateWidget(covariant FluidIndexedStack oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (widget.index != _currentIndex) {
      _previousIndex = _currentIndex;
      _currentIndex = widget.index;
      final fluid = FluidMotionScope.of(context);
      if (fluid) {
        _ctrl.forward(from: 0.0);
      } else {
        _previousIndex = null;
        _ctrl.value = 1.0;
      }
    }
  }

  @override
  void dispose() {
    _ctrl.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final fluid = FluidMotionScope.of(context);
    if (!fluid) {
      return IndexedStack(index: widget.index, children: widget.children);
    }

    return AnimatedBuilder(
      animation: _ctrl,
      builder: (_, __) {
        // At rest, render active child directly without Opacity/Transform.scale saveLayers (prevents Windows GPU seam artifacts).
        if (!_ctrl.isAnimating) {
          return IndexedStack(index: _currentIndex, children: widget.children);
        }

        final v = _ctrl.value;
        final isExiting = _previousIndex != null && v < _exitEnd;
        final exitT = (v / _exitEnd).clamp(0.0, 1.0);
        final outOpacity = 1.0 - _kM3EmphasizedAccelerate.transform(exitT);

        final enterRaw = ((v - _exitEnd) / (1.0 - _exitEnd)).clamp(0.0, 1.0);
        final enterT = _kM3EmphasizedDecelerate.transform(enterRaw);
        final inOpacity = isExiting ? 0.0 : enterT;
        final inScale = isExiting ? 0.96 : (0.96 + 0.04 * enterT);

        return Stack(
          fit: StackFit.expand,
          children: [
            for (var i = 0; i < widget.children.length; i++)
              if (i == _currentIndex)
                IgnorePointer(
                  ignoring: isExiting,
                  child: Opacity(
                    opacity: inOpacity.clamp(0.0, 1.0),
                    child: Transform.scale(
                      scale: inScale,
                      alignment: Alignment.center,
                      child: widget.children[i],
                    ),
                  ),
                )
              else if (i == _previousIndex && isExiting)
                IgnorePointer(
                  child: Opacity(
                    opacity: outOpacity.clamp(0.0, 1.0),
                    child: widget.children[i],
                  ),
                )
              else
                Offstage(offstage: true, child: TickerMode(enabled: false, child: widget.children[i])),
          ],
        );
      },
    );
  }
}
