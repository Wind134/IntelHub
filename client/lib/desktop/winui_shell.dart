import 'dart:async';
import 'dart:io';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:window_manager/window_manager.dart';

import '../core/models.dart';
import '../core/quant_models.dart';
import '../design/design_tokens.dart';
import '../design/motion_physics.dart';
import '../platform/windows_tray.dart';
import '../state/workspace_store.dart';
import '../views/archive_view.dart';
import '../views/briefing_view.dart';
import '../views/capital_view.dart';
import '../views/quant_view.dart';
import '../views/settings_view.dart';
import '../widgets/quant_approval_popup.dart';
import '../widgets/score_tier_badge.dart';
import 'winui_controls.dart';
import 'winui_detail_pane.dart';
import 'winui_feed_pane.dart';
import 'winui_shortcuts.dart';

/// Complete Windows 11 WinUI 3 / Fluent 2 Desktop Workspace Shell:
/// - True Windows 11 DWM Mica backdrop (with subtle dual-radial Mica gradient fallback)
/// - 40px custom TitleBar with gradient brand badge, pulsing live-status InfoBadge, and razor-sharp 46x32 caption controls
/// - 68px compact NavigationView rail with translucent subtle active fill & 160ms vertical 3x18px accent indicator
/// - Full global keyboard navigation (J/K + 1.2s dwell read, 1-6, Space, B, O, /, R, ?, layered Esc)
class WinUIShell extends StatefulWidget {
  const WinUIShell({super.key, required this.store});

  final IntelWorkspaceStore store;

  @override
  State<WinUIShell> createState() => _WinUIShellState();
}

class _WinUIShellState extends State<WinUIShell> with WindowListener {
  final ScrollController _feedScrollCtrl = ScrollController();
  final ScrollController _firsthandScrollCtrl = ScrollController();
  final FocusNode _aiInputFocusNode = FocusNode();

  bool _isMaximized = false;
  bool _aiDrawerOpen = false;
  bool _statusFlyoutOpen = false;
  Timer? _dwellReadTimer;
  Timer? _toastTimer;
  String? _toastMessage;
  String? _toastActionLabel;
  VoidCallback? _toastAction;

  @override
  void initState() {
    super.initState();
    HardwareKeyboard.instance.addHandler(_handleGlobalKeyEvent);
    if (Platform.isWindows) {
      windowManager.addListener(this);
      windowManager.isMaximized().then((v) {
        if (mounted) setState(() => _isMaximized = v);
      });
    }
    widget.store.onNotificationEventOpened = _handleNotificationOpened;
    widget.store.attachQuantIntentHandler(_handleQuantIntentReceived);
    widget.store.onQuantToastNotice = _showCornerToast;
    widget.store.onSystemMessage = _showCornerToast;
  }

  @override
  void dispose() {
    if (widget.store.onNotificationEventOpened == _handleNotificationOpened) {
      widget.store.onNotificationEventOpened = null;
    }
    if (widget.store.onQuantIntentReceived == _handleQuantIntentReceived) {
      widget.store.onQuantIntentReceived = null;
    }
    if (widget.store.onQuantToastNotice == _showCornerToast) {
      widget.store.onQuantToastNotice = null;
    }
    if (widget.store.onSystemMessage == _showCornerToast) {
      widget.store.onSystemMessage = null;
    }
    HardwareKeyboard.instance.removeHandler(_handleGlobalKeyEvent);
    if (Platform.isWindows) {
      windowManager.removeListener(this);
    }
    _dwellReadTimer?.cancel();
    _toastTimer?.cancel();
    _feedScrollCtrl.dispose();
    _firsthandScrollCtrl.dispose();
    _aiInputFocusNode.dispose();
    super.dispose();
  }

  @override
  void onWindowMaximize() {
    if (mounted) setState(() => _isMaximized = true);
  }

  @override
  void onWindowUnmaximize() {
    if (mounted) setState(() => _isMaximized = false);
  }

  @override
  void onWindowClose() async {
    if (Platform.isWindows && widget.store.winMinimizeToTray) {
      await WindowsTrayController.instance.hideToTray();
    } else if (Platform.isWindows) {
      await windowManager.setPreventClose(false);
      await windowManager.close();
    }
  }

  void _handleNotificationOpened(IntelEvent ev) {
    if (!mounted) return;
    setState(() {
      _aiDrawerOpen = false;
      _statusFlyoutOpen = false;
    });
  }

  void _handleQuantIntentReceived(QuantOrderIntent intent) {
    if (!mounted) return;
    setState(() {
      _aiDrawerOpen = false;
      _statusFlyoutOpen = false;
    });
    unawaited(showQuantIntentApprovalPopup(
      context: context,
      capital: widget.store.capital,
      intent: intent,
      isDesktop: true,
      onShowToast: _showCornerToast,
      onOpenQuantTab: () {
        widget.store.setNavIndex(AppNavTab.quant.index);
        if (intent.market.isNotEmpty) {
          widget.store.capital.setQuantMarket(intent.market);
        }
      },
    ));
  }

  void _showCornerToast(String message, {String? actionLabel, VoidCallback? onAction}) {
    if (!mounted) return;
    _toastTimer?.cancel();
    setState(() {
      _toastMessage = message;
      _toastActionLabel = actionLabel;
      _toastAction = onAction;
    });
    _toastTimer = Timer(const Duration(milliseconds: 3500), () {
      if (mounted) {
        setState(() {
          _toastMessage = null;
          _toastActionLabel = null;
          _toastAction = null;
        });
      }
    });
  }

  Future<void> _handleBookmarkToggle(IntelEvent ev) async {
    final nowBookmarked = await widget.store.toggleBookmark(ev);
    if (!mounted) return;
    _showCornerToast(
      nowBookmarked ? '已加入收藏' : '已取消收藏',
      actionLabel: '撤销',
      onAction: () {
        widget.store.toggleBookmark(
          widget.store.selectedEvent?.id == ev.id ? widget.store.selectedEvent! : ev,
        );
        setState(() => _toastMessage = null);
      },
    );
  }

  void _selectViaClick(IntelEvent ev) {
    _dwellReadTimer?.cancel();
    widget.store.selectEvent(ev, markAsRead: true);
  }

  void _stepFeedSelection(int delta) {
    final isFirsthand = widget.store.intelFeedMode == IntelFeedMode.firsthand;
    final list = isFirsthand ? widget.store.visibleFirsthandEvents : widget.store.visibleLiveEvents;
    if (list.isEmpty) return;
    final curIdx = list.indexWhere((e) => e.id == widget.store.selectedEvent?.id);
    final nextIdx = curIdx < 0 ? 0 : (curIdx + delta).clamp(0, list.length - 1);
    final nextEv = list[nextIdx];
    widget.store.selectEvent(nextEv, markAsRead: false);

    _dwellReadTimer?.cancel();
    _dwellReadTimer = Timer(const Duration(milliseconds: 1200), () {
      if (mounted && widget.store.selectedEvent?.id == nextEv.id) {
        widget.store.markRead(nextEv.id);
      }
    });

    final ctrl = isFirsthand ? _firsthandScrollCtrl : _feedScrollCtrl;
    if (ctrl.hasClients) {
      const approxCardExtent = 122.0;
      final target = (nextIdx * approxCardExtent - 120).clamp(
        0.0,
        ctrl.position.maxScrollExtent,
      );
      if (widget.store.reducedMotion) {
        ctrl.jumpTo(target);
      } else {
        ctrl.animateTo(
          target,
          duration: const Duration(milliseconds: 140),
          curve: MotionPhysics.fluentStandard,
        );
      }
    }
  }

  bool _handleGlobalKeyEvent(KeyEvent event) {
    if (!mounted || event is! KeyDownEvent) return false;
    final key = event.logicalKey;

    if (key == LogicalKeyboardKey.escape) {
      if (_statusFlyoutOpen) {
        setState(() => _statusFlyoutOpen = false);
        return true;
      }
      if (_aiDrawerOpen) {
        _aiInputFocusNode.unfocus();
        setState(() => _aiDrawerOpen = false);
        return true;
      }
      if (widget.store.drillStack.isNotEmpty) {
        widget.store.popDrillDown();
        return true;
      }
      return false;
    }

    if (isEditableTextFocused()) return false;
    if (ModalRoute.of(context)?.isCurrent != true) return false;
    if (HardwareKeyboard.instance.isAltPressed &&
        !HardwareKeyboard.instance.isControlPressed &&
        !HardwareKeyboard.instance.isMetaPressed) {
      final altIdx = switch (key) {
        LogicalKeyboardKey.digit1 => 0,
        LogicalKeyboardKey.digit2 => 1,
        LogicalKeyboardKey.digit3 => 2,
        LogicalKeyboardKey.digit4 => 3,
        LogicalKeyboardKey.digit5 => 4,
        LogicalKeyboardKey.digit6 => 5,
        _ => -1,
      };
      if (altIdx >= 0) {
        setState(() => _statusFlyoutOpen = false);
        widget.store.setNavIndex(altIdx);
        return true;
      }
      return false;
    }
    if (HardwareKeyboard.instance.isControlPressed) {
      return false;
    }

    if (key == LogicalKeyboardKey.question ||
        (key == LogicalKeyboardKey.slash && HardwareKeyboard.instance.isShiftPressed)) {
      showWinUIShortcutsDialog(context);
      return true;
    }
    if (widget.store.navIndex != 0) return false;
    final isFirsthand = widget.store.intelFeedMode == IntelFeedMode.firsthand;

    if (key == LogicalKeyboardKey.keyJ || key == LogicalKeyboardKey.arrowDown) {
      _stepFeedSelection(1);
      return true;
    }
    if (key == LogicalKeyboardKey.keyK || key == LogicalKeyboardKey.arrowUp) {
      _stepFeedSelection(-1);
      return true;
    }
    if (key == LogicalKeyboardKey.digit1) {
      if (isFirsthand) {
        widget.store.setFirsthandTab(FirsthandFilterTab.all);
      } else {
        widget.store.setLiveTab(LiveFilterTab.all);
      }
      return true;
    }
    if (key == LogicalKeyboardKey.digit2) {
      if (isFirsthand) {
        widget.store.setFirsthandTab(FirsthandFilterTab.macro);
      } else {
        widget.store.setLiveTab(LiveFilterTab.finance);
      }
      return true;
    }
    if (key == LogicalKeyboardKey.digit3) {
      if (isFirsthand) {
        widget.store.setFirsthandTab(FirsthandFilterTab.exchange);
      } else {
        widget.store.setLiveTab(LiveFilterTab.ai);
      }
      return true;
    }
    if (key == LogicalKeyboardKey.digit4) {
      if (isFirsthand) {
        widget.store.setFirsthandTab(FirsthandFilterTab.tech);
      } else {
        widget.store.setLiveTab(LiveFilterTab.bigtech);
      }
      return true;
    }
    if (!isFirsthand && key == LogicalKeyboardKey.digit5) {
      widget.store.setLiveTab(LiveFilterTab.world);
      return true;
    }
    if (!isFirsthand && key == LogicalKeyboardKey.digit6) {
      widget.store.setLiveTab(LiveFilterTab.breaking8);
      return true;
    }
    if (key == LogicalKeyboardKey.space) {
      final ev = widget.store.selectedEvent;
      if (ev != null) {
        widget.store.toggleSummaryExpanded(ev.id);
        return true;
      }
    }
    if (key == LogicalKeyboardKey.keyB) {
      final ev = widget.store.selectedEvent;
      if (ev != null) {
        _handleBookmarkToggle(ev);
        return true;
      }
    }
    if (key == LogicalKeyboardKey.keyO) {
      final ev = widget.store.selectedEvent;
      if (ev != null) {
        showOriginalSourceDialog(context, ev);
        return true;
      }
    }
    if (key == LogicalKeyboardKey.slash) {
      if (widget.store.selectedEvent != null) {
        setState(() => _aiDrawerOpen = true);
        WidgetsBinding.instance.addPostFrameCallback((_) {
          if (mounted) _aiInputFocusNode.requestFocus();
        });
        return true;
      }
    }
    if (key == LogicalKeyboardKey.keyR) {
      if (isFirsthand) {
        widget.store.refreshFirsthandEvents();
        _showCornerToast('正在刷新一手源…');
      } else {
        widget.store.refreshLiveEvents();
        _showCornerToast('正在刷新实时情报流…');
      }
      return true;
    }
    return false;
  }

  @override
  Widget build(BuildContext context) {
    return ListenableBuilder(
      listenable: widget.store,
      builder: (context, _) {
        final t = context.intelTokens;
        final store = widget.store;
        final isDark = Theme.of(context).brightness == Brightness.dark;

        return Scaffold(
      backgroundColor: t.micaBg,
      body: Container(
        decoration: BoxDecoration(
          color: t.micaBg,
          gradient: RadialGradient(
            center: const Alignment(-0.78, -0.84),
            radius: 1.15,
            colors: [
              isDark ? const Color(0x0E4CC2FF) : const Color(0x0C0067C0),
              Colors.transparent,
            ],
          ),
        ),
        child: Stack(
          children: [
            Column(
              children: [
                _buildTitleBar(t),
                Expanded(
                  child: Padding(
                    padding: const EdgeInsets.fromLTRB(0, 0, 8, 8),
                    child: Row(
                      children: [
                        ListenableBuilder(
                          listenable: store.capital,
                          builder: (_, __) => _WinUINavRail(
                            selectedIndex: store.navIndex,
                            hasIntelUnreadDot: (store.unreadLiveNavDot || store.unreadFirsthandNavDot) &&
                                store.navIndex != AppNavTab.intel.index,
                            pendingQuantCount: store.capital.quantPlatform?.pendingIntents.length ?? 0,
                            reducedMotion: store.reducedMotion,
                            onSelect: (idx) {
                              setState(() => _statusFlyoutOpen = false);
                              store.setNavIndex(idx);
                            },
                          ),
                        ),
                        Expanded(
                          child: _buildActiveWorkspace(t),
                        ),
                      ],
                    ),
                  ),
                ),
              ],
            ),

            // Fluent StatusFlyout overlay
            if (_statusFlyoutOpen) ...[
              Positioned.fill(
                child: GestureDetector(
                  behavior: HitTestBehavior.translucent,
                  onTap: () => setState(() => _statusFlyoutOpen = false),
                ),
              ),
              Positioned(
                left: 122,
                top: 42,
                child: _WinUIStatusFlyout(
                  store: store,
                  onClose: () => setState(() => _statusFlyoutOpen = false),
                ),
              ),
            ],

            // Corner Fluent Toast
            if (_toastMessage != null)
              Positioned(
                right: 18,
                bottom: 18,
                child: Container(
                  padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 9),
                  decoration: BoxDecoration(
                    color: t.cardBg.withValues(alpha: 0.96),
                    borderRadius: BorderRadius.circular(6),
                    border: Border.all(color: t.borderControl),
                    boxShadow: [
                      BoxShadow(
                        color: Colors.black.withValues(alpha: 0.14),
                        blurRadius: 16,
                        offset: const Offset(0, 8),
                      ),
                    ],
                  ),
                  child: Row(
                    mainAxisSize: MainAxisSize.min,
                    children: [
                      Text(_toastMessage!, style: TextStyle(fontSize: 12.5, color: t.textPrimary)),
                      if (_toastActionLabel != null && _toastAction != null) ...[
                        const SizedBox(width: 12),
                        WinButton(
                          variant: WinButtonVariant.subtle,
                          active: true,
                          height: 24,
                          label: _toastActionLabel,
                          onPressed: _toastAction,
                        ),
                      ],
                    ],
                  ),
                ),
              ),
          ],
        ),
      ),
    );
      },
    );
  }

  Widget _buildActiveWorkspace(IntelDesignTokens t) {
    final store = widget.store;
    switch (store.navIndex) {
      case 0:
        final isFirsthand = store.intelFeedMode == IntelFeedMode.firsthand;
        return Row(
          children: [
            SizedBox(
              width: 380,
              child: WinUIFeedPane(
                store: store,
                scrollController: isFirsthand ? _firsthandScrollCtrl : _feedScrollCtrl,
                onSelectEvent: _selectViaClick,
                onToggleBookmark: _handleBookmarkToggle,
                onOpenSource: (ev) => showOriginalSourceDialog(context, ev),
                onAskEvent: (_) {
                  setState(() => _aiDrawerOpen = true);
                  WidgetsBinding.instance.addPostFrameCallback((_) {
                    if (mounted) _aiInputFocusNode.requestFocus();
                  });
                },
                onShowToast: _showCornerToast,
              ),
            ),
            const SizedBox(width: 8),
            Expanded(
              child: WinUIDetailPane(
                store: store,
                aiDrawerOpen: _aiDrawerOpen,
                onAiDrawerChanged: (open) => setState(() => _aiDrawerOpen = open),
                aiInputFocusNode: _aiInputFocusNode,
                onToggleBookmark: _handleBookmarkToggle,
                onOpenSource: (ev) => showOriginalSourceDialog(context, ev),
                onShowToast: _showCornerToast,
              ),
            ),
          ],
        );
      case 1:
        return CapitalView(
          store: store,
          capital: store.capital,
          isDesktop: true,
          onShowToast: _showCornerToast,
        );
      case 2:
        return QuantView(
          store: store,
          capital: store.capital,
          isDesktop: true,
          onShowToast: _showCornerToast,
        );
      case 3:
        return ArchiveView(
          store: store,
          isDesktop: true,
          onToggleBookmark: _handleBookmarkToggle,
          onOpenSource: (ev) => showOriginalSourceDialog(context, ev),
          onShowToast: _showCornerToast,
        );
      case 4:
        return BriefingView(
          store: store,
          isDesktop: true,
          onShowToast: _showCornerToast,
        );
      case 5:
      default:
        return SettingsView(
          store: store,
          capital: store.capital,
          isDesktop: true,
          onShowToast: _showCornerToast,
        );
    }
  }

  Widget _buildTitleBar(IntelDesignTokens t) {
    final store = widget.store;
    final isDark = Theme.of(context).brightness == Brightness.dark;
    final isPausedOrOffline = !store.wsConnected || store.pauseAutoInsert;

    return SizedBox(
      height: 40,
      child: Row(
        children: [
          const SizedBox(width: 14),
          // 20x20 Fluent gradient brand badge
          Container(
            width: 20,
            height: 20,
            decoration: BoxDecoration(
              gradient: const LinearGradient(
                begin: Alignment.topLeft,
                end: Alignment.bottomRight,
                colors: [Color(0xFF0078D4), Color(0xFF005A9E)],
              ),
              borderRadius: BorderRadius.circular(5),
              boxShadow: const [
                BoxShadow(color: Color(0x590067C0), blurRadius: 3, offset: Offset(0, 1)),
              ],
            ),
            alignment: Alignment.center,
            child: const Icon(Icons.bolt_rounded, size: 13, color: Colors.white),
          ),
          const SizedBox(width: 10),
          Text(
            'informationHub',
            style: TextStyle(
              fontSize: 13,
              fontWeight: FontWeight.w600,
              color: t.textPrimary,
              letterSpacing: -0.1,
            ),
          ),
          const SizedBox(width: 10),

          // Clickable 24px live status pill with pulsing radar dot
          MouseRegion(
            cursor: SystemMouseCursors.click,
            child: GestureDetector(
              onTap: () {
                setState(() => _statusFlyoutOpen = !_statusFlyoutOpen);
                if (_statusFlyoutOpen) store.probeLatency();
              },
              child: Container(
                height: 24,
                padding: const EdgeInsets.symmetric(horizontal: 10),
                decoration: BoxDecoration(
                  color: isPausedOrOffline ? t.amberSoft : t.greenSoft,
                  borderRadius: BorderRadius.circular(99),
                ),
                child: Row(
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    WinLivePulseDot(
                      color: isPausedOrOffline ? t.amberBar : t.green,
                      animate: !isPausedOrOffline && !store.reducedMotion,
                    ),
                    const SizedBox(width: 5),
                    Text(
                      !store.wsConnected
                          ? '重连中'
                          : (store.pauseAutoInsert ? '已暂停顶入' : '实时在线'),
                      style: TextStyle(
                        fontSize: 12,
                        fontWeight: FontWeight.w600,
                        color: isPausedOrOffline ? t.amber : t.green,
                      ),
                    ),
                  ],
                ),
              ),
            ),
          ),

          // Draggable empty titlebar area
          Expanded(
            child: Platform.isWindows
                ? GestureDetector(
                    behavior: HitTestBehavior.translucent,
                    onDoubleTap: () async {
                      if (await windowManager.isMaximized()) {
                        await windowManager.unmaximize();
                      } else {
                        await windowManager.maximize();
                      }
                    },
                    child: const DragToMoveArea(child: SizedBox.expand()),
                  )
                : const SizedBox.expand(),
          ),

          // Right utility ghost buttons (? shortcuts & dark/light toggle)
          WinButton(
            variant: WinButtonVariant.subtle,
            height: 28,
            icon: Icons.help_outline_rounded,
            tooltip: '键盘快捷键 (?)',
            onPressed: () => showWinUIShortcutsDialog(context),
          ),
          const SizedBox(width: 2),
          WinButton(
            variant: WinButtonVariant.subtle,
            height: 28,
            icon: isDark ? Icons.light_mode_outlined : Icons.dark_mode_outlined,
            tooltip: isDark ? '切换浅色云母' : '切换深色云母',
            onPressed: () => store.toggleDarkLight(context),
          ),
          const SizedBox(width: 8),

          // Strict Windows 11 46x32px caption controls with 1px vector glyphs
          if (Platform.isWindows) ...[
            _WinCaptionButton(
              glyphType: 'min',
              tooltip: '最小化',
              onTap: () => windowManager.minimize(),
            ),
            _WinCaptionButton(
              glyphType: _isMaximized ? 'restore' : 'max',
              tooltip: _isMaximized ? '还原' : '最大化',
              onTap: () async {
                if (await windowManager.isMaximized()) {
                  await windowManager.unmaximize();
                } else {
                  await windowManager.maximize();
                }
              },
            ),
            _WinCaptionButton(
              glyphType: 'close',
              tooltip: store.winMinimizeToTray ? '隐藏到系统托盘' : '关闭',
              isClose: true,
              onTap: () => onWindowClose(),
            ),
          ],
        ],
      ),
    );
  }
}

class _WinUINavRail extends StatelessWidget {
  const _WinUINavRail({
    required this.selectedIndex,
    required this.hasIntelUnreadDot,
    required this.pendingQuantCount,
    required this.reducedMotion,
    required this.onSelect,
  });

  final int selectedIndex;
  final bool hasIntelUnreadDot;
  final int pendingQuantCount;
  final bool reducedMotion;
  final ValueChanged<int> onSelect;

  static const _items = AppNavTab.values;

  static const double _itemHeight = 54.0;
  static const double _itemGap = 4.0;

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final indicatorTop = selectedIndex * (_itemHeight + _itemGap) + (_itemHeight - 18) / 2;

    return SizedBox(
      width: 68,
      child: Padding(
        padding: const EdgeInsets.fromLTRB(6, 4, 6, 8),
        child: Stack(
          children: [
            AnimatedPositioned(
              duration: MotionPhysics.resolve(
                MotionPhysics.winuiNavIndicator,
                reducedMotion: reducedMotion,
              ),
              curve: MotionPhysics.fluentStandard,
              left: 1,
              top: indicatorTop,
              child: Container(
                width: 3,
                height: 18,
                decoration: BoxDecoration(
                  color: t.accent,
                  borderRadius: BorderRadius.circular(99),
                ),
              ),
            ),
            Column(
              children: [
                for (var i = 0; i < _items.length; i++) ...[
                  _NavRailButton(
                    icon: selectedIndex == i ? _items[i].activeIcon : _items[i].icon,
                    label: _items[i].label,
                    selected: selectedIndex == i,
                    showDot: (i == AppNavTab.intel.index && hasIntelUnreadDot) ||
                        (i == AppNavTab.quant.index && pendingQuantCount > 0),
                    onTap: () => onSelect(i),
                  ),
                  if (i < _items.length - 1) const SizedBox(height: _itemGap),
                ],
              ],
            ),
          ],
        ),
      ),
    );
  }
}

class _NavRailButton extends StatefulWidget {
  const _NavRailButton({
    required this.icon,
    required this.label,
    required this.selected,
    required this.showDot,
    required this.onTap,
  });

  final IconData icon;
  final String label;
  final bool selected;
  final bool showDot;
  final VoidCallback onTap;

  @override
  State<_NavRailButton> createState() => _NavRailButtonState();
}

class _NavRailButtonState extends State<_NavRailButton> {
  bool _hovered = false;

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    // Translucent WinUI 3 nav selection over Mica (NOT opaque white blocks!)
    final bg = widget.selected
        ? t.surfaceSubtle
        : (_hovered ? t.surfaceSubtleHover : Colors.transparent);

    return MouseRegion(
      cursor: SystemMouseCursors.click,
      onEnter: (_) => setState(() => _hovered = true),
      onExit: (_) => setState(() => _hovered = false),
      child: GestureDetector(
        onTap: widget.onTap,
        child: AnimatedContainer(
          duration: const Duration(milliseconds: 120),
          curve: Curves.easeOutCubic,
          width: double.infinity,
          height: 54,
          decoration: BoxDecoration(
            color: bg,
            borderRadius: BorderRadius.circular(6),
          ),
          child: Stack(
            alignment: Alignment.center,
            children: [
              Column(
                mainAxisAlignment: MainAxisAlignment.center,
                children: [
                  Icon(
                    widget.icon,
                    size: 18,
                    color: widget.selected ? t.accent : (_hovered ? t.textPrimary : t.textSecondary),
                  ),
                  const SizedBox(height: 3),
                  Text(
                    widget.label,
                    style: TextStyle(
                      fontSize: 11,
                      fontWeight: widget.selected ? t.wSemiBold : t.wMedium,
                      color: widget.selected ? t.accent : (_hovered ? t.textPrimary : t.textSecondary),
                    ),
                  ),
                ],
              ),
              if (widget.showDot)
                Positioned(
                  right: 13,
                  top: 9,
                  child: Container(
                    width: 7,
                    height: 7,
                    decoration: BoxDecoration(
                      color: t.amberBar,
                      shape: BoxShape.circle,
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

class _WinUIStatusFlyout extends StatelessWidget {
  const _WinUIStatusFlyout({
    required this.store,
    required this.onClose,
  });

  final IntelWorkspaceStore store;
  final VoidCallback onClose;

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    return Container(
      width: 288,
      padding: const EdgeInsets.all(14),
      decoration: BoxDecoration(
        color: t.cardBg.withValues(alpha: 0.97),
        borderRadius: BorderRadius.circular(8),
        border: Border.all(color: t.borderControl),
        boxShadow: [
          BoxShadow(
            color: Colors.black.withValues(alpha: 0.16),
            blurRadius: 18,
            offset: const Offset(0, 8),
          ),
        ],
      ),
      child: Column(
        mainAxisSize: MainAxisSize.min,
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(
            '实时情报流连接状态',
            style: TextStyle(fontSize: 13, fontWeight: FontWeight.w600, color: t.textPrimary),
          ),
          const SizedBox(height: 8),
          _FlyoutMetaRow(
            label: '节点延迟',
            value: store.lastLatencyMs != null ? '${store.lastLatencyMs}ms' : '检测中…',
            valueColor: store.wsConnected ? t.green : t.amber,
          ),
          _FlyoutMetaRow(
            label: '最近同步',
            value: formatSyncClock(store.lastSyncAt),
          ),
          _FlyoutMetaRow(
            label: '暂存突发',
            value: '${store.pendingLiveEvents.length} 条',
          ),
          Divider(height: 16, color: t.borderSubtle),
          Padding(
            padding: const EdgeInsets.symmetric(vertical: 4),
            child: Row(
              children: [
                Expanded(child: Text('暂停实时顶入', style: TextStyle(fontSize: 12.5, color: t.textPrimary))),
                WinToggleSwitch(
                  value: store.pauseAutoInsert,
                  reducedMotion: store.reducedMotion,
                  onChanged: (v) => store.setPauseAutoInsert(v),
                ),
              ],
            ),
          ),
          Padding(
            padding: const EdgeInsets.symmetric(vertical: 4),
            child: Row(
              children: [
                Expanded(child: Text('精简动效 (0ms)', style: TextStyle(fontSize: 12.5, color: t.textPrimary))),
                WinToggleSwitch(
                  value: store.reducedMotion,
                  reducedMotion: store.reducedMotion,
                  onChanged: (v) => store.setReducedMotion(v),
                ),
              ],
            ),
          ),
          const SizedBox(height: 10),
          WinButton(
            label: '重连实时流并同步',
            expand: true,
            onPressed: () {
              store.connectWebSocket();
              store.refreshLiveEvents();
              onClose();
            },
          ),
        ],
      ),
    );
  }
}

class _FlyoutMetaRow extends StatelessWidget {
  const _FlyoutMetaRow({
    required this.label,
    required this.value,
    this.valueColor,
  });

  final String label;
  final String value;
  final Color? valueColor;

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    return Padding(
      padding: const EdgeInsets.symmetric(vertical: 4),
      child: Row(
        children: [
          Text(label, style: TextStyle(fontSize: 12.5, color: t.textSecondary)),
          const Spacer(),
          Text(
            value,
            style: TextStyle(
              fontSize: 12.5,
              fontFamily: 'Consolas',
              fontWeight: valueColor != null ? FontWeight.w600 : FontWeight.w400,
              color: valueColor ?? t.textPrimary,
            ),
          ),
        ],
      ),
    );
  }
}

class _WinCaptionButton extends StatefulWidget {
  const _WinCaptionButton({
    required this.glyphType,
    required this.tooltip,
    required this.onTap,
    this.isClose = false,
  });

  final String glyphType;
  final String tooltip;
  final VoidCallback onTap;
  final bool isClose;

  @override
  State<_WinCaptionButton> createState() => _WinCaptionButtonState();
}

class _WinCaptionButtonState extends State<_WinCaptionButton> {
  bool _hovered = false;
  bool _pressed = false;

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final isDark = Theme.of(context).brightness == Brightness.dark;
    final Color bg;
    if (widget.isClose) {
      bg = _pressed
          ? const Color(0xFFB32619)
          : (_hovered ? const Color(0xFFC42B1C) : Colors.transparent);
    } else {
      bg = _pressed
          ? (isDark ? const Color(0x0DFFFFFF) : const Color(0x0F000000))
          : (_hovered
              ? (isDark ? const Color(0x12FFFFFF) : const Color(0x0A000000))
              : Colors.transparent);
    }
    final fg = (_hovered || _pressed) && widget.isClose ? Colors.white : t.textPrimary;

    return Tooltip(
      message: widget.tooltip,
      waitDuration: const Duration(milliseconds: 550),
      child: MouseRegion(
        onEnter: (_) => setState(() => _hovered = true),
        onExit: (_) => setState(() {
          _hovered = false;
          _pressed = false;
        }),
        child: GestureDetector(
          behavior: HitTestBehavior.opaque,
          onTapDown: (_) => setState(() => _pressed = true),
          onTapUp: (_) => setState(() => _pressed = false),
          onTapCancel: () => setState(() => _pressed = false),
          onTap: widget.onTap,
          child: AnimatedContainer(
            duration: const Duration(milliseconds: 85),
            width: 46,
            height: 40,
            color: bg,
            alignment: Alignment.center,
            child: WinCaptionGlyph(type: widget.glyphType, color: fg),
          ),
        ),
      ),
    );
  }
}
