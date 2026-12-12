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

  @override
  void initState() {
    super.initState();
    widget.store.onNotificationEventOpened = _handleNotificationOpened;
    widget.store.onSystemMessage = _showMessage;
  }

  @override
  void dispose() {
    _liveScrollCtrl.dispose();
    super.dispose();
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
      body: IndexedStack(
        index: store.navIndex,
        children: [
          M3LivePage(store: store, scrollController: _liveScrollCtrl),
          ArchiveView(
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
          BriefingView(
            store: store,
            isDesktop: false,
            onShowToast: _showMessage,
          ),
          SettingsView(
            store: store,
            isDesktop: false,
            onShowToast: _showMessage,
          ),
        ],
      ),
      bottomNavigationBar: NavigationBar(
        selectedIndex: store.navIndex,
        onDestinationSelected: _onTabTapped,
        backgroundColor: t.cardBg,
        surfaceTintColor: Colors.transparent,
        indicatorColor: t.accentContainer,
        height: 68,
        labelBehavior: NavigationDestinationLabelBehavior.alwaysShow,
        destinations: [
          NavigationDestination(
            icon: Stack(
              clipBehavior: Clip.none,
              children: [
                const Icon(Icons.bolt_outlined),
                if (store.unreadLiveNavDot && store.navIndex != 0)
                  Positioned(
                    right: -3,
                    top: -2,
                    child: Container(
                      width: 8,
                      height: 8,
                      decoration: BoxDecoration(color: t.amber, shape: BoxShape.circle),
                    ),
                  ),
              ],
            ),
            selectedIcon: Icon(Icons.bolt_rounded, color: t.accentOnContainer),
            label: '实时',
          ),
          NavigationDestination(
            icon: const Icon(Icons.inventory_2_outlined),
            selectedIcon: Icon(Icons.inventory_2_rounded, color: t.accentOnContainer),
            label: '历史库',
          ),
          NavigationDestination(
            icon: const Icon(Icons.auto_stories_outlined),
            selectedIcon: Icon(Icons.auto_stories_rounded, color: t.accentOnContainer),
            label: '内参',
          ),
          NavigationDestination(
            icon: const Icon(Icons.settings_outlined),
            selectedIcon: Icon(Icons.settings_rounded, color: t.accentOnContainer),
            label: '系统',
          ),
        ],
      ),
    );
  }
}
