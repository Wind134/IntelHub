import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import '../core/models.dart';
import '../design/design_tokens.dart';
import '../design/motion_physics.dart';
import '../state/workspace_store.dart';
import '../widgets/ai_thread_panel.dart';
import '../widgets/score_tier_badge.dart';

/// Material 3 Expressive connection & quick-settings modal sheet.
Future<void> showM3StatusSheet(BuildContext context, IntelWorkspaceStore store) async {
  store.probeLatency();
  await showIntelBottomSheet<void>(
    context: context,
    isScrollControlled: true,
    backgroundColor: Colors.transparent,
    builder: (ctx) => AnimatedBuilder(
      animation: store,
      builder: (ctx, _) {
        final t = ctx.intelTokens;
        return Container(
          decoration: BoxDecoration(
            color: t.cardBg,
            borderRadius: const BorderRadius.vertical(top: Radius.circular(28)),
          ),
          padding: EdgeInsets.fromLTRB(20, 12, 20, MediaQuery.paddingOf(ctx).bottom + 20),
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Center(
                child: Container(
                  width: 36,
                  height: 4,
                  decoration: BoxDecoration(
                    color: t.borderStrong,
                    borderRadius: BorderRadius.circular(999),
                  ),
                ),
              ),
              const SizedBox(height: 16),
              Row(
                children: [
                  Container(
                    width: 10,
                    height: 10,
                    decoration: BoxDecoration(
                      color: store.wsConnected ? t.green : t.amber,
                      shape: BoxShape.circle,
                    ),
                  ),
                  const SizedBox(width: 8),
                  Text(
                    store.wsConnected ? '实时推送流在线' : '连接中断，正在自动重连',
                    style: TextStyle(fontSize: 16, fontWeight: FontWeight.w700, color: t.textPrimary),
                  ),
                  const Spacer(),
                  if (store.lastLatencyMs != null)
                    Container(
                      padding: const EdgeInsets.symmetric(horizontal: 9, vertical: 3),
                      decoration: BoxDecoration(
                        color: t.greenSoft,
                        borderRadius: BorderRadius.circular(999),
                      ),
                      child: Text(
                        '${store.lastLatencyMs} ms',
                        style: TextStyle(fontSize: 12, fontWeight: FontWeight.w600, color: t.green),
                      ),
                    ),
                ],
              ),
              const SizedBox(height: 6),
              Text(
                '节点：${store.api.baseUrl.isEmpty ? '未配置' : store.api.baseUrl} · 最近同步 ${formatSyncClock(store.lastSyncAt)}',
                style: TextStyle(fontSize: 12.5, color: t.textSecondary),
              ),
              const SizedBox(height: 14),
              Container(
                decoration: BoxDecoration(
                  color: t.layerBg,
                  borderRadius: BorderRadius.circular(18),
                ),
                child: Column(
                  children: [
                    SwitchListTile(
                      title: Text('暂停新消息自动插入', style: TextStyle(fontSize: 14, color: t.textPrimary)),
                      subtitle: Text('新突发暂存于顶部气泡，避免阅读跳动', style: TextStyle(fontSize: 12, color: t.textSecondary)),
                      value: store.pauseAutoInsert,
                      onChanged: (v) {
                        IntelHaptics.selection();
                        store.setPauseAutoInsert(v);
                      },
                    ),
                    Divider(height: 1, color: t.borderSubtle),
                    SwitchListTile(
                      title: Text('减弱动效', style: TextStyle(fontSize: 14, color: t.textPrimary)),
                      subtitle: Text('降低弹性过渡与页面动效幅度', style: TextStyle(fontSize: 12, color: t.textSecondary)),
                      value: store.reducedMotion,
                      onChanged: (v) {
                        IntelHaptics.selection();
                        store.setReducedMotion(v);
                      },
                    ),
                    Divider(height: 1, color: t.borderSubtle),
                    Padding(
                      padding: const EdgeInsets.fromLTRB(16, 10, 16, 12),
                      child: Column(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          Text('实时流滑动手势模式', style: TextStyle(fontSize: 14, color: t.textPrimary)),
                          const SizedBox(height: 8),
                          SegmentedButton<AndroidGestureMode>(
                            segments: const [
                              ButtonSegment(
                                value: AndroidGestureMode.cardSwipe,
                                icon: Icon(Icons.swipe_rounded, size: 16),
                                label: Text('卡片左右滑'),
                              ),
                              ButtonSegment(
                                value: AndroidGestureMode.categoryPager,
                                icon: Icon(Icons.view_carousel_outlined, size: 16),
                                label: Text('横滑切分类'),
                              ),
                            ],
                            selected: {store.androidGestureMode},
                            onSelectionChanged: (sel) {
                              IntelHaptics.selection();
                              store.setAndroidGestureMode(sel.first);
                            },
                          ),
                        ],
                      ),
                    ),
                  ],
                ),
              ),
              const SizedBox(height: 14),
              Row(
                children: [
                  Expanded(
                    child: OutlinedButton.icon(
                      onPressed: () {
                        store.connectWebSocket();
                        store.refreshLiveEvents();
                        Navigator.of(ctx).pop();
                      },
                      icon: const Icon(Icons.refresh_rounded, size: 17),
                      label: const Text('重连并同步'),
                    ),
                  ),
                  const SizedBox(width: 10),
                  Expanded(
                    child: FilledButton(
                      onPressed: () => Navigator.of(ctx).pop(),
                      child: const Text('完成'),
                    ),
                  ),
                ],
              ),
            ],
          ),
        );
      },
    ),
  );
}

/// Long-press action sheet for a feed card.
Future<void> showM3EventActionSheet({
  required BuildContext context,
  required IntelEvent event,
  required IntelWorkspaceStore store,
  required VoidCallback onToggleBookmark,
  required VoidCallback onAskAI,
  required VoidCallback onOpenSource,
  required ValueChanged<String> onFeedback,
}) async {
  final isRead = store.isRead(event.id);
  await showIntelBottomSheet<void>(
    context: context,
    isScrollControlled: false,
    backgroundColor: Colors.transparent,
    builder: (ctx) {
      final t = ctx.intelTokens;
      return Container(
        decoration: BoxDecoration(
          color: t.cardBg,
          borderRadius: const BorderRadius.vertical(top: Radius.circular(28)),
        ),
        padding: EdgeInsets.fromLTRB(16, 12, 16, MediaQuery.paddingOf(ctx).bottom + 16),
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Center(
              child: Container(
                width: 36,
                height: 4,
                decoration: BoxDecoration(color: t.borderStrong, borderRadius: BorderRadius.circular(999)),
              ),
            ),
            const SizedBox(height: 14),
            Padding(
              padding: const EdgeInsets.symmetric(horizontal: 8),
              child: Text(
                event.zhTitle,
                maxLines: 2,
                overflow: TextOverflow.ellipsis,
                style: TextStyle(fontSize: 15, fontWeight: FontWeight.w700, color: t.textPrimary),
              ),
            ),
            const SizedBox(height: 10),
            ListTile(
              leading: Icon(Icons.auto_awesome_rounded, color: t.accent),
              title: Text('针对本事件追问 AI', style: TextStyle(fontWeight: FontWeight.w600, color: t.accent)),
              shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(14)),
              onTap: () {
                Navigator.of(ctx).pop();
                onAskAI();
              },
            ),
            ListTile(
              leading: Icon(
                event.isBookmarked ? Icons.bookmark_remove_outlined : Icons.bookmark_add_outlined,
                color: t.amber,
              ),
              title: Text(event.isBookmarked ? '取消收藏' : '加入收藏'),
              shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(14)),
              onTap: () {
                Navigator.of(ctx).pop();
                onToggleBookmark();
              },
            ),
            ListTile(
              leading: Icon(isRead ? Icons.mark_email_unread_outlined : Icons.done_all_rounded, color: t.textSecondary),
              title: Text(isRead ? '标为未读' : '标为已读'),
              shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(14)),
              onTap: () async {
                Navigator.of(ctx).pop();
                final nowRead = await store.toggleRead(event.id);
                onFeedback(nowRead ? '已标为已读' : '已标为未读');
              },
            ),
            ListTile(
              leading: Icon(Icons.open_in_new_rounded, color: t.textSecondary),
              title: const Text('查看原文信源'),
              shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(14)),
              onTap: () {
                Navigator.of(ctx).pop();
                onOpenSource();
              },
            ),
            ListTile(
              leading: Icon(Icons.content_copy_rounded, color: t.textSecondary),
              title: const Text('复制标题与摘要'),
              shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(14)),
              onTap: () async {
                Navigator.of(ctx).pop();
                final text = event.summary.isNotEmpty ? '${event.zhTitle}\n\n${event.summary}' : event.zhTitle;
                await Clipboard.setData(ClipboardData(text: text));
                onFeedback('已复制情报摘要');
              },
            ),
          ],
        ),
      );
    },
  );
}

/// Draggable Material 3 Expressive Entity Timeline Sheet (68% -> 96% fullscreen).
Future<void> showM3EntityTimelineSheet({
  required BuildContext context,
  required String entity,
  required IntelWorkspaceStore store,
  required ValueChanged<IntelEvent> onSelectEvent,
}) async {
  final future = store.api.fetchEntityTimeline(entity);

  await showIntelBottomSheet<void>(
    context: context,
    isScrollControlled: true,
    backgroundColor: Colors.transparent,
    builder: (ctx) {
      final t = ctx.intelTokens;
      return DraggableScrollableSheet(
        initialChildSize: 0.68,
        minChildSize: 0.42,
        maxChildSize: 0.96,
        expand: false,
        builder: (ctx, scrollCtrl) => Container(
          decoration: BoxDecoration(
            color: t.cardBg,
            borderRadius: const BorderRadius.vertical(top: Radius.circular(28)),
          ),
          child: Column(
            children: [
              const SizedBox(height: 10),
              Container(
                width: 36,
                height: 4,
                decoration: BoxDecoration(color: t.borderStrong, borderRadius: BorderRadius.circular(999)),
              ),
              Padding(
                padding: const EdgeInsets.fromLTRB(20, 12, 12, 10),
                child: Row(
                  children: [
                    Icon(Icons.timeline_rounded, size: 18, color: t.accent),
                    const SizedBox(width: 8),
                    Expanded(
                      child: Text(
                        '实体脉络：$entity',
                        style: TextStyle(fontSize: 16, fontWeight: FontWeight.w700, color: t.textPrimary),
                      ),
                    ),
                    IconButton(
                      onPressed: () => Navigator.of(ctx).pop(),
                      icon: Icon(Icons.close_rounded, color: t.textSecondary),
                    ),
                  ],
                ),
              ),
              Divider(height: 1, color: t.borderSubtle),
              Expanded(
                child: FutureBuilder<List<IntelEvent>>(
                  future: future,
                  builder: (ctx, snap) {
                    if (snap.connectionState == ConnectionState.waiting) {
                      return Center(child: CircularProgressIndicator(color: t.accent));
                    }
                    if (snap.hasError) {
                      return Center(
                        child: Padding(
                          padding: const EdgeInsets.all(24),
                          child: Text('拉取时间线失败：${snap.error}', style: TextStyle(color: t.danger)),
                        ),
                      );
                    }
                    final items = snap.data ?? const [];
                    if (items.isEmpty) {
                      return Center(
                        child: Text('暂无与「$entity」相关的历史记录', style: TextStyle(color: t.textSecondary)),
                      );
                    }
                    return ListView.separated(
                      controller: scrollCtrl,
                      padding: const EdgeInsets.all(16),
                      itemCount: items.length,
                      separatorBuilder: (_, __) => const SizedBox(height: 10),
                      itemBuilder: (ctx, i) {
                        final item = items[i];
                        return Material(
                          color: t.layerBg,
                          borderRadius: BorderRadius.circular(18),
                          child: InkWell(
                            borderRadius: BorderRadius.circular(18),
                            onTap: () {
                              Navigator.of(ctx).pop();
                              onSelectEvent(item);
                            },
                            child: Padding(
                              padding: const EdgeInsets.all(14),
                              child: Column(
                                crossAxisAlignment: CrossAxisAlignment.start,
                                children: [
                                  Row(
                                    children: [
                                      ScoreTierBadge(score: item.score, compact: true),
                                      const SizedBox(width: 6),
                                      CategoryTagChip(label: item.shortCategoryLabel, compact: true),
                                      const Spacer(),
                                      Text(
                                        formatExactTime(item.publishedAt),
                                        style: TextStyle(fontSize: 11.5, color: t.textTertiary),
                                      ),
                                    ],
                                  ),
                                  const SizedBox(height: 6),
                                  Text(
                                    item.zhTitle,
                                    style: TextStyle(
                                      fontSize: 14.5,
                                      fontWeight: FontWeight.w600,
                                      color: t.textPrimary,
                                      height: 1.4,
                                    ),
                                  ),
                                ],
                              ),
                            ),
                          ),
                        );
                      },
                    );
                  },
                ),
              ),
            ],
          ),
        ),
      );
    },
  );
}

/// Draggable Material 3 Expressive Per-Event AI Follow-Up Sheet (72% -> 97% fullscreen).
Future<void> showM3EventAiSheet({
  required BuildContext context,
  required IntelEvent event,
  required IntelWorkspaceStore store,
}) async {
  await showIntelBottomSheet<void>(
    context: context,
    isScrollControlled: true,
    backgroundColor: Colors.transparent,
    builder: (ctx) => _M3EventAiSheetBody(event: event, store: store),
  );
}

class _M3EventAiSheetBody extends StatefulWidget {
  const _M3EventAiSheetBody({required this.event, required this.store});

  final IntelEvent event;
  final IntelWorkspaceStore store;

  @override
  State<_M3EventAiSheetBody> createState() => _M3EventAiSheetBodyState();
}

class _M3EventAiSheetBodyState extends State<_M3EventAiSheetBody> {
  late final TextEditingController _ctrl;
  final DraggableScrollableController _sheetCtrl = DraggableScrollableController();
  bool _expanded = false;

  @override
  void initState() {
    super.initState();
    _ctrl = TextEditingController(text: widget.store.sessionFor(widget.event.eventCode).draft);
    _sheetCtrl.addListener(_onSheetResize);
  }

  void _onSheetResize() {
    if (!_sheetCtrl.isAttached) return;
    final isExp = _sheetCtrl.size >= 0.88;
    if (isExp != _expanded && mounted) {
      setState(() => _expanded = isExp);
    }
  }

  void _toggleSheetExpand() {
    IntelHaptics.selection();
    final target = _expanded ? 0.72 : 0.96;
    if (_sheetCtrl.isAttached) {
      _sheetCtrl.animateTo(
        target,
        duration: MotionPhysics.resolveWithContext(
          context,
          MotionPhysics.m3SheetMorph,
          userReducedMotion: widget.store.reducedMotion,
        ),
        curve: MotionPhysics.m3Emphasized,
      );
    }
  }

  @override
  void dispose() {
    _sheetCtrl.removeListener(_onSheetResize);
    _sheetCtrl.dispose();
    _ctrl.dispose();
    super.dispose();
  }

  void _send([String? overrideQ]) {
    final q = (overrideQ ?? _ctrl.text).trim();
    if (q.isEmpty) return;
    IntelHaptics.light();
    _ctrl.clear();
    widget.store.updateAiDraft(widget.event.eventCode, '');
    widget.store.askEventAI(widget.event, q);
  }

  @override
  Widget build(BuildContext context) {
    final viewInsetsBottom = MediaQuery.viewInsetsOf(context).bottom;
    final safeBottom = MediaQuery.paddingOf(context).bottom;

    return AnimatedBuilder(
      animation: widget.store,
      builder: (ctx, _) {
        final t = ctx.intelTokens;
        final session = widget.store.sessionFor(widget.event.eventCode);

        return Padding(
          padding: EdgeInsets.only(bottom: viewInsetsBottom),
          child: DraggableScrollableSheet(
            controller: _sheetCtrl,
            initialChildSize: 0.72,
            minChildSize: 0.45,
            maxChildSize: 0.96,
            snap: true,
            snapSizes: const [0.72, 0.96],
            expand: false,
            builder: (ctx, scrollCtrl) => Container(
              decoration: BoxDecoration(
                color: t.cardBg,
                borderRadius: const BorderRadius.vertical(top: Radius.circular(28)),
              ),
              child: Column(
                children: [
                  const SizedBox(height: 10),
                  Container(
                    width: 36,
                    height: 4,
                    decoration: BoxDecoration(color: t.borderStrong, borderRadius: BorderRadius.circular(999)),
                  ),
                  Padding(
                    padding: const EdgeInsets.fromLTRB(18, 10, 10, 8),
                    child: Row(
                      children: [
                        Icon(Icons.auto_awesome_rounded, size: 18, color: t.accent),
                        const SizedBox(width: 8),
                        Expanded(
                          child: Column(
                            crossAxisAlignment: CrossAxisAlignment.start,
                            children: [
                              Text(
                                'AI 深度追问',
                                style: TextStyle(fontSize: 15.5, fontWeight: FontWeight.w700, color: t.textPrimary),
                              ),
                              Text(
                                widget.event.zhTitle,
                                maxLines: 1,
                                overflow: TextOverflow.ellipsis,
                                style: TextStyle(fontSize: 11.5, color: t.textSecondary),
                              ),
                            ],
                          ),
                        ),
                        IconButton(
                          tooltip: _expanded ? '还原大小' : '展开全屏',
                          onPressed: _toggleSheetExpand,
                          icon: Icon(
                            _expanded ? Icons.close_fullscreen_rounded : Icons.open_in_full_rounded,
                            size: 20,
                            color: t.textSecondary,
                          ),
                        ),
                        IconButton(
                          onPressed: () => Navigator.of(ctx).pop(),
                          icon: Icon(Icons.close_rounded, color: t.textSecondary),
                        ),
                      ],
                    ),
                  ),
                  Divider(height: 1, color: t.borderSubtle),
                  Expanded(
                    child: AiThreadPanel(
                      event: widget.event,
                      session: session,
                      strongModel: widget.store.strongModel,
                      scrollController: scrollCtrl,
                      isDesktop: false,
                      onAskQuickPrompt: (q) => _send(q),
                    ),
                  ),
                  Container(
                    padding: EdgeInsets.fromLTRB(12, 8, 12, viewInsetsBottom > 0 ? 10 : safeBottom + 10),
                    decoration: BoxDecoration(
                      color: t.cardBg,
                      border: Border(top: BorderSide(color: t.borderSubtle)),
                    ),
                    child: Row(
                      children: [
                        InkWell(
                          borderRadius: BorderRadius.circular(999),
                          onTap: () {
                            IntelHaptics.selection();
                            widget.store.toggleAiWebSearch(widget.event.eventCode);
                          },
                          child: Container(
                            padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 8),
                            decoration: BoxDecoration(
                              color: session.webSearch ? t.accentContainer : t.layerBg,
                              borderRadius: BorderRadius.circular(999),
                            ),
                            child: Row(
                              mainAxisSize: MainAxisSize.min,
                              children: [
                                Icon(
                                  Icons.public_rounded,
                                  size: 16,
                                  color: session.webSearch ? t.accentOnContainer : t.textSecondary,
                                ),
                                const SizedBox(width: 4),
                                Text(
                                  '联网',
                                  style: TextStyle(
                                    fontSize: 12,
                                    fontWeight: FontWeight.w600,
                                    color: session.webSearch ? t.accentOnContainer : t.textSecondary,
                                  ),
                                ),
                              ],
                            ),
                          ),
                        ),
                        const SizedBox(width: 8),
                        Expanded(
                          child: TextField(
                            controller: _ctrl,
                            textInputAction: TextInputAction.send,
                            onChanged: (v) => widget.store.updateAiDraft(widget.event.eventCode, v),
                            onSubmitted: (_) => _send(),
                            decoration: InputDecoration(
                              hintText: '追问影响传导、受益标的…',
                              isDense: true,
                              filled: true,
                              fillColor: t.layerBg,
                              contentPadding: const EdgeInsets.symmetric(horizontal: 14, vertical: 10),
                              border: OutlineInputBorder(
                                borderRadius: BorderRadius.circular(999),
                                borderSide: BorderSide.none,
                              ),
                            ),
                          ),
                        ),
                        const SizedBox(width: 8),
                        IconButton.filled(
                          onPressed: session.asking ? null : () => _send(),
                          icon: session.asking
                              ? const SizedBox(
                                  width: 16,
                                  height: 16,
                                  child: CircularProgressIndicator(strokeWidth: 2, color: Colors.white),
                                )
                              : const Icon(Icons.arrow_upward_rounded, size: 19),
                        ),
                      ],
                    ),
                  ),
                ],
              ),
            ),
          ),
        );
      },
    );
  }
}

/// Reusable Material 3 Expressive rounded bottom-sheet option picker (replaces full-screen
/// square DropdownButton menus on Android, capped to 56% viewport height).
Future<T?> showM3OptionPickerSheet<T>({
  required BuildContext context,
  required String title,
  String? subtitle,
  required T currentValue,
  required List<({T value, String label, String? badge})> options,
}) {
  final t = context.intelTokens;
  final maxHeight = MediaQuery.sizeOf(context).height * 0.56;

  return showIntelBottomSheet<T>(
    context: context,
    isScrollControlled: true,
    backgroundColor: Colors.transparent,
    barrierColor: Colors.black.withValues(alpha: 0.36),
    builder: (ctx) => SafeArea(
      top: false,
      child: Container(
        constraints: BoxConstraints(maxHeight: maxHeight),
        margin: const EdgeInsets.fromLTRB(10, 0, 10, 10),
        decoration: BoxDecoration(
          color: t.cardBg,
          borderRadius: BorderRadius.circular(24),
          border: Border.all(color: t.borderSubtle),
        ),
        clipBehavior: Clip.antiAlias,
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Center(
              child: Container(
                width: 36,
                height: 4,
                margin: const EdgeInsets.only(top: 10, bottom: 6),
                decoration: BoxDecoration(
                  color: t.borderStrong,
                  borderRadius: BorderRadius.circular(99),
                ),
              ),
            ),
            Padding(
              padding: const EdgeInsets.fromLTRB(18, 4, 10, 10),
              child: Row(
                children: [
                  Expanded(
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Text(
                          title,
                          style: TextStyle(fontSize: 16, fontWeight: FontWeight.w700, color: t.textPrimary),
                        ),
                        if (subtitle != null && subtitle.isNotEmpty) ...[
                          const SizedBox(height: 2),
                          Text(
                            subtitle,
                            maxLines: 1,
                            overflow: TextOverflow.ellipsis,
                            style: TextStyle(fontSize: 12, color: t.textSecondary),
                          ),
                        ],
                      ],
                    ),
                  ),
                  IconButton(
                    visualDensity: VisualDensity.compact,
                    icon: Icon(Icons.close_rounded, size: 20, color: t.textSecondary),
                    onPressed: () => Navigator.pop(ctx),
                  ),
                ],
              ),
            ),
            Divider(height: 1, color: t.borderSubtle),
            Flexible(
              child: ListView.separated(
                shrinkWrap: true,
                padding: const EdgeInsets.fromLTRB(12, 10, 12, 14),
                itemCount: options.length,
                separatorBuilder: (_, __) => const SizedBox(height: 6),
                itemBuilder: (_, i) {
                  final opt = options[i];
                  final selected = opt.value == currentValue;
                  return Material(
                    color: selected ? t.accentContainer : t.surfaceLow,
                    borderRadius: BorderRadius.circular(14),
                    child: InkWell(
                      borderRadius: BorderRadius.circular(14),
                      onTap: () {
                        IntelHaptics.selection();
                        Navigator.pop(ctx, opt.value);
                      },
                      child: Padding(
                        padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 12),
                        child: Row(
                          children: [
                            Expanded(
                              child: Text(
                                opt.label,
                                maxLines: 1,
                                overflow: TextOverflow.ellipsis,
                                style: TextStyle(
                                  fontSize: 14,
                                  fontWeight: selected ? FontWeight.w700 : FontWeight.w500,
                                  color: selected ? t.accentOnContainer : t.textPrimary,
                                ),
                              ),
                            ),
                            if (opt.badge != null && opt.badge!.isNotEmpty) ...[
                              const SizedBox(width: 8),
                              Container(
                                padding: const EdgeInsets.symmetric(horizontal: 7, vertical: 2),
                                decoration: BoxDecoration(
                                  color: selected
                                      ? t.accent.withValues(alpha: 0.14)
                                      : t.neutralBadgeBg,
                                  borderRadius: BorderRadius.circular(6),
                                ),
                                child: Text(
                                  opt.badge!,
                                  style: TextStyle(
                                    fontSize: 11,
                                    fontWeight: FontWeight.w600,
                                    color: selected ? t.accentOnContainer : t.neutralBadgeFg,
                                  ),
                                ),
                              ),
                            ],
                            const SizedBox(width: 8),
                            if (selected)
                              Icon(Icons.check_circle_rounded, size: 19, color: t.accent)
                            else
                              Icon(Icons.radio_button_unchecked_rounded, size: 18, color: t.textTertiary),
                          ],
                        ),
                      ),
                    ),
                  );
                },
              ),
            ),
          ],
        ),
      ),
    ),
  );
}
