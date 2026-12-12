import 'dart:async';
import 'dart:io';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:window_manager/window_manager.dart';

import '../core/models.dart';
import '../design/design_tokens.dart';
import '../design/motion_physics.dart';
import '../platform/windows_tray.dart';
import '../state/workspace_store.dart';
import '../views/archive_view.dart';
import '../views/briefing_view.dart';
import '../views/settings_view.dart';
import '../widgets/score_tier_badge.dart';
import 'winui_detail_pane.dart';
import 'winui_feed_pane.dart';
import 'winui_shortcuts.dart';

/// Complete Windows 11 WinUI 3 / Fluent 2 Desktop Workspace Shell.
class WinUIShell extends StatefulWidget {
  const WinUIShell({super.key, required this.store});

  final IntelWorkspaceStore store;

  @override
  State<WinUIShell> createState() => _WinUIShellState();
}

class _WinUIShellState extends State<WinUIShell> with WindowListener {
  final ScrollController _feedScrollCtrl = ScrollController();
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
    widget.store.onSystemMessage = (msg) => _showCornerToast(msg);
  }

  @override
  void dispose() {
    HardwareKeyboard.instance.removeHandler(_handleGlobalKeyEvent);
    if (Platform.isWindows) {
      windowManager.removeListener(this);
    }
    _dwellReadTimer?.cancel();
    _toastTimer?.cancel();
    _feedScrollCtrl.dispose();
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

  void _showCornerToast(String message, {String? actionLabel, VoidCallback? onAction}) {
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
    final list = widget.store.visibleLiveEvents;
    if (list.isEmpty) return;
    final curIdx = list.indexWhere((e) => e.id == widget.store.selectedEvent?.id);
    final nextIdx = curIdx < 0 ? 0 : (curIdx + delta).clamp(0, list.length - 1);
    final nextEv = list[nextIdx];
    widget.store.selectEvent(nextEv, markAsRead: false);

    // 1.2s dwell auto-read so fast J/K scanning doesn't falsely mark skipped items read.
    _dwellReadTimer?.cancel();
    _dwellReadTimer = Timer(const Duration(milliseconds: 1200), () {
      if (mounted && widget.store.selectedEvent?.id == nextEv.id) {
        widget.store.markRead(nextEv.id);
      }
    });

    if (_feedScrollCtrl.hasClients) {
      const approxCardExtent = 104.0;
      final target = (nextIdx * approxCardExtent - 110).clamp(
        0.0,
        _feedScrollCtrl.position.maxScrollExtent,
      );
      if (widget.store.reducedMotion) {
        _feedScrollCtrl.jumpTo(target);
      } else {
        _feedScrollCtrl.animateTo(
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

    // Layered Esc always works even if an input is focused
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

    // Do not hijack single-key shortcuts when a modal dialog or text field has focus
    if (isEditableTextFocused()) return false;
    if (ModalRoute.of(context)?.isCurrent != true) return false;
    if (HardwareKeyboard.instance.isControlPressed || HardwareKeyboard.instance.isAltPressed) {
      return false;
    }

    // '?' shortcut works across all views
    if (key == LogicalKeyboardKey.question ||
        (key == LogicalKeyboardKey.slash && HardwareKeyboard.instance.isShiftPressed)) {
      showWinUIShortcutsDialog(context);
      return true;
    }

    if (widget.store.navIndex != 0) return false;

    if (key == LogicalKeyboardKey.keyJ || key == LogicalKeyboardKey.arrowDown) {
      _stepFeedSelection(1);
      return true;
    }
    if (key == LogicalKeyboardKey.keyK || key == LogicalKeyboardKey.arrowUp) {
      _stepFeedSelection(-1);
      return true;
    }
    if (key == LogicalKeyboardKey.digit1) {
      widget.store.setLiveTab(LiveFilterTab.all);
      return true;
    }
    if (key == LogicalKeyboardKey.digit2) {
      widget.store.setLiveTab(LiveFilterTab.finance);
      return true;
    }
    if (key == LogicalKeyboardKey.digit3) {
      widget.store.setLiveTab(LiveFilterTab.ai);
      return true;
    }
    if (key == LogicalKeyboardKey.digit4) {
      widget.store.setLiveTab(LiveFilterTab.bigtech);
      return true;
    }
    if (key == LogicalKeyboardKey.digit5) {
      widget.store.setLiveTab(LiveFilterTab.world);
      return true;
    }
    if (key == LogicalKeyboardKey.digit6) {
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
      widget.store.refreshLiveEvents();
      _showCornerToast('正在刷新实时情报流…');
      return true;
    }
    return false;
  }

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final store = widget.store;

    return Scaffold(
      backgroundColor: t.micaBg,
      body: Stack(
        children: [
          Column(
            children: [
              _buildTitleBar(t),
              Expanded(
                child: Padding(
                  padding: const EdgeInsets.fromLTRB(0, 0, 8, 8),
                  child: Row(
                    children: [
                      _WinUINavRail(
                        selectedIndex: store.navIndex,
                        hasLiveUnreadDot: store.unreadLiveNavDot && store.navIndex != 0,
                        reducedMotion: store.reducedMotion,
                        onSelect: (idx) {
                          setState(() => _statusFlyoutOpen = false);
                          store.setNavIndex(idx);
                        },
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

          // StatusFlyout overlay backdrop & card
          if (_statusFlyoutOpen) ...[
            Positioned.fill(
              child: GestureDetector(
                behavior: HitTestBehavior.translucent,
                onTap: () => setState(() => _statusFlyoutOpen = false),
              ),
            ),
            Positioned(
              left: 160,
              top: 42,
              child: _WinUIStatusFlyout(
                store: store,
                onClose: () => setState(() => _statusFlyoutOpen = false),
              ),
            ),
          ],

          // Corner Undo Toast
          if (_toastMessage != null)
            Positioned(
              right: 20,
              bottom: 20,
              child: Material(
                elevation: 8,
                borderRadius: BorderRadius.circular(8),
                color: t.cardBg,
                child: Container(
                  padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 10),
                  decoration: BoxDecoration(
                    borderRadius: BorderRadius.circular(8),
                    border: Border.all(color: t.borderStrong),
                  ),
                  child: Row(
                    mainAxisSize: MainAxisSize.min,
                    children: [
                      Icon(Icons.check_circle_outline_rounded, size: 16, color: t.accent),
                      const SizedBox(width: 8),
                      Text(
                        _toastMessage!,
                        style: TextStyle(fontSize: 13, color: t.textPrimary),
                      ),
                      if (_toastActionLabel != null && _toastAction != null) ...[
                        const SizedBox(width: 12),
                        TextButton(
                          onPressed: _toastAction,
                          style: TextButton.styleFrom(
                            visualDensity: VisualDensity.compact,
                            foregroundColor: t.accent,
                            padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 4),
                          ),
                          child: Text(_toastActionLabel!, style: const TextStyle(fontWeight: FontWeight.w600)),
                        ),
                      ],
                    ],
                  ),
                ),
              ),
            ),
        ],
      ),
    );
  }

  Widget _buildActiveWorkspace(IntelDesignTokens t) {
    final store = widget.store;
    switch (store.navIndex) {
      case 0:
        return Row(
          children: [
            SizedBox(
              width: 380,
              child: WinUIFeedPane(
                store: store,
                scrollController: _feedScrollCtrl,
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
        return ArchiveView(
          store: store,
          isDesktop: true,
          onToggleBookmark: _handleBookmarkToggle,
          onOpenSource: (ev) => showOriginalSourceDialog(context, ev),
          onShowToast: _showCornerToast,
        );
      case 2:
        return BriefingView(
          store: store,
          isDesktop: true,
          onShowToast: _showCornerToast,
        );
      case 3:
      default:
        return SettingsView(
          store: store,
          isDesktop: true,
          onShowToast: _showCornerToast,
        );
    }
  }

  Widget _buildTitleBar(IntelDesignTokens t) {
    final store = widget.store;
    final isDark = Theme.of(context).brightness == Brightness.dark;

    return Container(
      height: 40,
      color: t.micaBg,
      child: Row(
        children: [
          const SizedBox(width: 14),
          // Brand mark
          Container(
            width: 22,
            height: 22,
            decoration: BoxDecoration(
              color: t.accent,
              borderRadius: BorderRadius.circular(6),
            ),
            alignment: Alignment.center,
            child: const Icon(Icons.radar_rounded, size: 14, color: Colors.white),
          ),
          const SizedBox(width: 8),
          Text(
            'informationHub',
            style: TextStyle(
              fontSize: 13,
              fontWeight: FontWeight.w600,
              color: t.textPrimary,
              letterSpacing: 0.1,
            ),
          ),
          const SizedBox(width: 12),

          // Clickable live status pill -> StatusFlyout
          InkWell(
            borderRadius: BorderRadius.circular(999),
            onTap: () {
              setState(() => _statusFlyoutOpen = !_statusFlyoutOpen);
              if (_statusFlyoutOpen) store.probeLatency();
            },
            child: Container(
              padding: const EdgeInsets.symmetric(horizontal: 9, vertical: 4),
              decoration: BoxDecoration(
                color: _statusFlyoutOpen
                    ? t.accentSoft
                    : (store.wsConnected ? t.greenSoft : t.amberSoft),
                borderRadius: BorderRadius.circular(999),
                border: Border.all(
                  color: (store.wsConnected ? t.green : t.amber).withValues(alpha: 0.3),
                ),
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
                  const SizedBox(width: 6),
                  Text(
                    store.wsConnected
                        ? (store.lastLatencyMs != null ? '实时在线 · ${store.lastLatencyMs}ms' : '实时在线')
                        : '重连中…',
                    style: TextStyle(
                      fontSize: 11.5,
                      fontWeight: FontWeight.w600,
                      color: store.wsConnected ? t.green : t.amber,
                    ),
                  ),
                  const SizedBox(width: 2),
                  Icon(
                    Icons.keyboard_arrow_down_rounded,
                    size: 14,
                    color: store.wsConnected ? t.green : t.amber,
                  ),
                ],
              ),
            ),
          ),

          // Draggable empty titlebar region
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

          // Utility icon buttons (? shortcuts + Dark/Light switch)
          Tooltip(
            message: '键盘快捷键 (?)',
            child: InkWell(
              borderRadius: BorderRadius.circular(5),
              onTap: () => showWinUIShortcutsDialog(context),
              child: SizedBox(
                width: 32,
                height: 30,
                child: Icon(Icons.help_outline_rounded, size: 16, color: t.textSecondary),
              ),
            ),
          ),
          const SizedBox(width: 2),
          Tooltip(
            message: isDark ? '切换浅色模式' : '切换深色模式',
            child: InkWell(
              borderRadius: BorderRadius.circular(5),
              onTap: () => store.toggleDarkLight(context),
              child: SizedBox(
                width: 32,
                height: 30,
                child: Icon(
                  isDark ? Icons.light_mode_outlined : Icons.dark_mode_outlined,
                  size: 16,
                  color: t.textSecondary,
                ),
              ),
            ),
          ),
          const SizedBox(width: 6),

          // Strict Windows 11 46x32 caption controls
          if (Platform.isWindows) ...[
            _WinCaptionButton(
              icon: Icons.remove_rounded,
              tooltip: '最小化',
              onTap: () => windowManager.minimize(),
            ),
            _WinCaptionButton(
              icon: _isMaximized ? Icons.filter_none_rounded : Icons.crop_square_rounded,
              iconSize: _isMaximized ? 12 : 13.5,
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
              icon: Icons.close_rounded,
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
    required this.hasLiveUnreadDot,
    required this.reducedMotion,
    required this.onSelect,
  });

  final int selectedIndex;
  final bool hasLiveUnreadDot;
  final bool reducedMotion;
  final ValueChanged<int> onSelect;

  static const _items = <(IconData, IconData, String)>[
    (Icons.bolt_outlined, Icons.bolt_rounded, '实时'),
    (Icons.inventory_2_outlined, Icons.inventory_2_rounded, '历史库'),
    (Icons.auto_stories_outlined, Icons.auto_stories_rounded, '内参'),
    (Icons.settings_outlined, Icons.settings_rounded, '系统'),
  ];

  static const double _itemHeight = 56.0;
  static const double _itemGap = 4.0;

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final indicatorTop = selectedIndex * (_itemHeight + _itemGap) + (_itemHeight - 18) / 2;

    return SizedBox(
      width: 68,
      child: Padding(
        padding: const EdgeInsets.symmetric(vertical: 4),
        child: Stack(
          children: [
            // Smooth 160ms vertical sliding 3x18px WinUI NavigationView indicator pill
            AnimatedPositioned(
              duration: MotionPhysics.resolve(
                MotionPhysics.winuiNavIndicator,
                reducedMotion: reducedMotion,
              ),
              curve: MotionPhysics.fluentStandard,
              left: 4,
              top: indicatorTop,
              child: Container(
                width: 3,
                height: 18,
                decoration: BoxDecoration(
                  color: t.accent,
                  borderRadius: BorderRadius.circular(2),
                ),
              ),
            ),
            Column(
              children: [
                for (var i = 0; i < _items.length; i++) ...[
                  _NavRailButton(
                    icon: selectedIndex == i ? _items[i].$2 : _items[i].$1,
                    label: _items[i].$3,
                    selected: selectedIndex == i,
                    showDot: i == 0 && hasLiveUnreadDot,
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
    return MouseRegion(
      cursor: SystemMouseCursors.click,
      onEnter: (_) => setState(() => _hovered = true),
      onExit: (_) => setState(() => _hovered = false),
      child: GestureDetector(
        onTap: widget.onTap,
        child: Container(
          width: 56,
          height: 56,
          margin: const EdgeInsets.symmetric(horizontal: 6),
          decoration: BoxDecoration(
            color: widget.selected
                ? t.layerBg
                : (_hovered ? t.hoverBg : Colors.transparent),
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
                    size: 20,
                    color: widget.selected ? t.accent : t.textSecondary,
                  ),
                  const SizedBox(height: 3),
                  Text(
                    widget.label,
                    style: TextStyle(
                      fontSize: 11,
                      fontWeight: widget.selected ? FontWeight.w600 : FontWeight.w400,
                      color: widget.selected ? t.accent : t.textSecondary,
                    ),
                  ),
                ],
              ),
              if (widget.showDot)
                Positioned(
                  right: 13,
                  top: 10,
                  child: Container(
                    width: 7,
                    height: 7,
                    decoration: BoxDecoration(
                      color: t.amber,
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
    return Material(
      elevation: 12,
      borderRadius: BorderRadius.circular(8),
      color: t.cardBg,
      child: Container(
        width: 300,
        padding: const EdgeInsets.all(14),
        decoration: BoxDecoration(
          borderRadius: BorderRadius.circular(8),
          border: Border.all(color: t.borderStrong),
        ),
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Row(
              children: [
                Container(
                  width: 8,
                  height: 8,
                  decoration: BoxDecoration(
                    color: store.wsConnected ? t.green : t.amber,
                    shape: BoxShape.circle,
                  ),
                ),
                const SizedBox(width: 8),
                Text(
                  store.wsConnected ? 'WebSocket 实时流已连接' : 'WebSocket 正在自动重连',
                  style: TextStyle(fontSize: 13.5, fontWeight: FontWeight.w700, color: t.textPrimary),
                ),
              ],
            ),
            const SizedBox(height: 8),
            _StatusMetaRow(label: '当前节点', value: store.api.baseUrl.isEmpty ? '未配置' : store.api.baseUrl),
            _StatusMetaRow(
              label: '网络延迟',
              value: store.lastLatencyMs != null ? '${store.lastLatencyMs} ms' : '测量中…',
            ),
            _StatusMetaRow(label: '最近同步', value: formatSyncClock(store.lastSyncAt)),
            _StatusMetaRow(label: '待插入缓冲', value: '${store.pendingLiveEvents.length} 条'),
            Divider(height: 18, color: t.borderSubtle),
            Row(
              children: [
                Expanded(
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Text('暂停自动插入', style: TextStyle(fontSize: 13, color: t.textPrimary)),
                      Text('新突发暂存顶部横幅，避免阅读跳动', style: TextStyle(fontSize: 11.5, color: t.textTertiary)),
                    ],
                  ),
                ),
                Switch(
                  value: store.pauseAutoInsert,
                  onChanged: (v) => store.setPauseAutoInsert(v),
                ),
              ],
            ),
            const SizedBox(height: 6),
            Row(
              children: [
                Expanded(
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Text('减弱动效', style: TextStyle(fontSize: 13, color: t.textPrimary)),
                      Text('关闭平滑滑块与抽屉过渡动画', style: TextStyle(fontSize: 11.5, color: t.textTertiary)),
                    ],
                  ),
                ),
                Switch(
                  value: store.reducedMotion,
                  onChanged: (v) => store.setReducedMotion(v),
                ),
              ],
            ),
            const SizedBox(height: 10),
            Row(
              mainAxisAlignment: MainAxisAlignment.end,
              children: [
                TextButton(
                  onPressed: () {
                    store.connectWebSocket();
                    store.refreshLiveEvents();
                    onClose();
                  },
                  child: const Text('重连并同步'),
                ),
                const SizedBox(width: 6),
                FilledButton(
                  onPressed: onClose,
                  style: FilledButton.styleFrom(
                    visualDensity: VisualDensity.compact,
                    shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(6)),
                  ),
                  child: const Text('完成'),
                ),
              ],
            ),
          ],
        ),
      ),
    );
  }
}

class _StatusMetaRow extends StatelessWidget {
  const _StatusMetaRow({required this.label, required this.value});

  final String label;
  final String value;

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    return Padding(
      padding: const EdgeInsets.symmetric(vertical: 2.5),
      child: Row(
        children: [
          SizedBox(
            width: 68,
            child: Text(label, style: TextStyle(fontSize: 12, color: t.textTertiary)),
          ),
          Expanded(
            child: Text(
              value,
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              style: TextStyle(fontSize: 12, color: t.textSecondary),
            ),
          ),
        ],
      ),
    );
  }
}

class _WinCaptionButton extends StatefulWidget {
  const _WinCaptionButton({
    required this.icon,
    required this.tooltip,
    required this.onTap,
    this.isClose = false,
    this.iconSize = 15,
  });

  final IconData icon;
  final String tooltip;
  final VoidCallback onTap;
  final bool isClose;
  final double iconSize;

  @override
  State<_WinCaptionButton> createState() => _WinCaptionButtonState();
}

class _WinCaptionButtonState extends State<_WinCaptionButton> {
  bool _hovered = false;

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final bg = _hovered
        ? (widget.isClose ? const Color(0xFFC42B1C) : t.hoverBg)
        : Colors.transparent;
    final fg = _hovered && widget.isClose ? Colors.white : t.textPrimary;

    return Tooltip(
      message: widget.tooltip,
      waitDuration: const Duration(milliseconds: 500),
      child: MouseRegion(
        onEnter: (_) => setState(() => _hovered = true),
        onExit: (_) => setState(() => _hovered = false),
        child: GestureDetector(
          onTap: widget.onTap,
          child: Container(
            width: 46,
            height: 32,
            color: bg,
            alignment: Alignment.center,
            child: Icon(widget.icon, size: widget.iconSize, color: fg),
          ),
        ),
      ),
    );
  }
}
