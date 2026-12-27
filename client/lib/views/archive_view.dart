import 'package:flutter/material.dart';
import 'package:intl/intl.dart';

import '../core/fluid_motion.dart';
import '../core/markdown_view.dart';
import '../core/models.dart';
import '../desktop/winui_controls.dart';
import '../desktop/winui_detail_pane.dart';
import '../design/design_tokens.dart';
import '../design/motion_physics.dart';
import '../mobile/m3_sheets.dart';
import '../state/workspace_store.dart';
import '../widgets/score_tier_badge.dart';

/// Unified Archive View: WinUI 3 controls on desktop, Material 3 Expressive on mobile.
class ArchiveView extends StatefulWidget {
  const ArchiveView({
    super.key,
    required this.store,
    required this.isDesktop,
    required this.onToggleBookmark,
    required this.onOpenSource,
    required this.onShowToast,
    this.onOpenMobileDetail,
  });

  final IntelWorkspaceStore store;
  final bool isDesktop;
  final ValueChanged<IntelEvent> onToggleBookmark;
  final ValueChanged<IntelEvent> onOpenSource;
  final void Function(String message, {String? actionLabel, VoidCallback? onAction}) onShowToast;
  final void Function(IntelEvent event, List<IntelEvent> sequence)? onOpenMobileDetail;

  @override
  State<ArchiveView> createState() => _ArchiveViewState();
}

class _ArchiveViewState extends State<ArchiveView> {
  final TextEditingController _searchCtrl = TextEditingController();
  final ScrollController _listScrollCtrl = ScrollController();
  final FocusNode _detailAiFocus = FocusNode();
  bool _detailAiOpen = false;

  @override
  void initState() {
    super.initState();
    _searchCtrl.text = widget.store.archiveSearchQuery;
    _listScrollCtrl.addListener(_onScroll);
    if (!widget.store.loadedArchiveOnce) {
      WidgetsBinding.instance.addPostFrameCallback((_) => widget.store.refreshArchiveEvents());
    }
  }

  @override
  void dispose() {
    _listScrollCtrl.removeListener(_onScroll);
    _searchCtrl.dispose();
    _listScrollCtrl.dispose();
    _detailAiFocus.dispose();
    super.dispose();
  }

  void _onScroll() {
    if (!_listScrollCtrl.hasClients) return;
    final pos = _listScrollCtrl.position;
    if (pos.pixels >= pos.maxScrollExtent - 260 &&
        widget.store.hasMoreArchive &&
        !widget.store.loadingMoreArchive) {
      widget.store.loadMoreArchive();
    }
  }

  Future<void> _pickDateRange() async {
    final now = DateTime.now();
    final picked = await showDateRangePicker(
      context: context,
      firstDate: DateTime(2024, 1, 1),
      lastDate: now.add(const Duration(days: 1)),
      initialDateRange: widget.store.archiveDateRange,
    );
    if (picked != null) {
      widget.store.archiveDateRange = picked;
      widget.store.notifyLocalChange();
      await widget.store.refreshArchiveEvents();
    }
  }

  Future<void> _openHistoricalRagDialog() async {
    final store = widget.store;
    final qCtrl = TextEditingController(text: _searchCtrl.text.trim());
    final ragNotifier = ValueNotifier<String>('');
    var running = false;
    var dialogClosed = false;
    final t = context.intelTokens;

    Future<void> runReview(StateSetter setDlg) async {
      if (qCtrl.text.trim().isEmpty) return;
      setDlg(() => running = true);
      ragNotifier.value = '';
      final buf = StringBuffer();
      var lastFlush = DateTime.fromMillisecondsSinceEpoch(0);
      final bounds = IntelWorkspaceStore.dateRangeBounds(store.archiveDateRange);
      try {
        await for (final delta in store.api.streamAsk(
          endpointPath: '/api/v1/history/ask',
          payload: {
            'question': qCtrl.text.trim(),
            'entity': store.archiveEntity ?? '',
            'from_ts': bounds.fromTs ?? 0,
            'to_ts': bounds.toTs ?? 0,
          },
        )) {
          if (dialogClosed) break;
          buf.write(delta);
          final now = DateTime.now();
          if (now.difference(lastFlush).inMilliseconds >= 65) {
            lastFlush = now;
            if (!dialogClosed) ragNotifier.value = buf.toString();
          }
        }
        if (!dialogClosed) ragNotifier.value = buf.toString();
      } catch (e) {
        if (!dialogClosed) ragNotifier.value = '⚠️ 检索失败：$e';
      } finally {
        if (!dialogClosed) setDlg(() => running = false);
      }
    }

    await showIntelDialog<void>(
      context: context,
      isDesktop: widget.isDesktop,
      barrierColor: Colors.black.withValues(alpha: 0.32),
      builder: (ctx) => StatefulBuilder(
        builder: (ctx, setDlg) => Dialog(
          backgroundColor: Colors.transparent,
          elevation: 0,
          child: ConstrainedBox(
            constraints: const BoxConstraints(maxWidth: 640),
            child: Container(
              decoration: BoxDecoration(
                color: t.layerBg,
                borderRadius: BorderRadius.circular(widget.isDesktop ? 8 : 24),
                border: Border.all(color: t.borderControl),
                boxShadow: [
                  BoxShadow(
                    color: Colors.black.withValues(alpha: 0.24),
                    blurRadius: 40,
                    offset: const Offset(0, 18),
                  ),
                ],
              ),
              clipBehavior: Clip.hardEdge,
              child: Column(
                mainAxisSize: MainAxisSize.min,
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  Padding(
                    padding: const EdgeInsets.fromLTRB(22, 18, 22, 16),
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      mainAxisSize: MainAxisSize.min,
                      children: [
                        Row(
                          children: [
                            Icon(Icons.auto_awesome_rounded, color: t.accent, size: 17),
                            const SizedBox(width: 8),
                            Text(
                              '跨周期历史复盘 AI 问答',
                              style: TextStyle(fontSize: 16, fontWeight: FontWeight.w600, color: t.textPrimary),
                            ),
                          ],
                        ),
                        const SizedBox(height: 12),
                        widget.isDesktop
                            ? WinTextBox(
                                controller: qCtrl,
                                placeholder: '例如：梳理过去三个月英伟达与 AI 芯片的关键突发脉络',
                                onSubmitted: (_) => runReview(setDlg),
                              )
                            : TextField(
                                controller: qCtrl,
                                decoration: const InputDecoration(
                                  hintText: '例如：梳理过去三个月英伟达与 AI 芯片的关键突发脉络',
                                ),
                              ),
                        const SizedBox(height: 12),
                        Container(
                          height: 320,
                          width: double.infinity,
                          padding: const EdgeInsets.all(14),
                          decoration: BoxDecoration(
                            color: t.surfaceSubtle,
                            borderRadius: BorderRadius.circular(widget.isDesktop ? 6 : 14),
                            border: Border.all(color: t.borderSubtle),
                          ),
                          child: SingleChildScrollView(
                            child: ValueListenableBuilder<String>(
                              valueListenable: ragNotifier,
                              builder: (_, answer, __) => answer.isEmpty
                                  ? Text(
                                      '点击下方“开始历史复盘”，将自动检索永久 SQLite 历史库并引用 [#EVT-...] 生成报告（模型：${store.strongModel}）。',
                                      style: TextStyle(fontSize: 12.5, color: t.textSecondary),
                                    )
                                  : IntelMarkdownView(data: answer),
                            ),
                          ),
                        ),
                      ],
                    ),
                  ),
                  Container(
                    padding: const EdgeInsets.symmetric(horizontal: 22, vertical: 13),
                    decoration: BoxDecoration(
                      color: t.micaBg,
                      border: Border(top: BorderSide(color: t.borderSubtle)),
                    ),
                    child: Row(
                      mainAxisAlignment: MainAxisAlignment.end,
                      children: [
                        if (widget.isDesktop) ...[
                          WinButton(label: '关闭', onPressed: () => Navigator.pop(ctx)),
                          const SizedBox(width: 8),
                          WinButton(
                            variant: WinButtonVariant.accent,
                            icon: Icons.play_arrow_rounded,
                            label: running ? '复盘生成中…' : '开始历史复盘',
                            onPressed: running ? null : () => runReview(setDlg),
                          ),
                        ] else ...[
                          TextButton(onPressed: () => Navigator.pop(ctx), child: const Text('关闭')),
                          const SizedBox(width: 8),
                          FilledButton.icon(
                            onPressed: running ? null : () => runReview(setDlg),
                            icon: const Icon(Icons.play_arrow_rounded, size: 17),
                            label: Text(running ? '复盘生成中…' : '开始历史复盘'),
                          ),
                        ],
                      ],
                    ),
                  ),
                ],
              ),
            ),
          ),
        ),
      ),
    );
    dialogClosed = true;
    await Future<void>.delayed(const Duration(milliseconds: 280));
    ragNotifier.dispose();
    qCtrl.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final store = widget.store;
    final list = store.visibleArchiveEvents;

    final listColumn = RepaintBoundary(
      child: Container(
        decoration: widget.isDesktop
            ? BoxDecoration(
                color: t.layerBg,
                borderRadius: BorderRadius.circular(8),
                border: Border.all(color: t.borderSubtle),
              )
            : null,
        child: Column(
        children: [
          _buildSearchAndFilters(t),
          Expanded(
            child: store.loadingArchive && list.isEmpty
                ? Center(child: CircularProgressIndicator(color: t.accent))
                : list.isEmpty
                    ? Center(
                        child: Column(
                          mainAxisSize: MainAxisSize.min,
                          children: [
                            Icon(Icons.search_off_rounded, size: 32, color: t.textTertiary),
                            const SizedBox(height: 8),
                            Text('没有匹配的历史情报', style: TextStyle(fontSize: 13, color: t.textSecondary)),
                          ],
                        ),
                      )
                    : _buildResultsList(list, t),
          ),
        ],
      ),
      ),
    );

    if (!widget.isDesktop) {
      return SafeArea(bottom: false, child: listColumn);
    }

    return Row(
      children: [
        SizedBox(width: 400, child: listColumn),
        const SizedBox(width: 8),
        Expanded(
          child: WinUIDetailPane(
            store: store,
            aiDrawerOpen: _detailAiOpen,
            onAiDrawerChanged: (v) => setState(() => _detailAiOpen = v),
            aiInputFocusNode: _detailAiFocus,
            onToggleBookmark: widget.onToggleBookmark,
            onOpenSource: widget.onOpenSource,
            onShowToast: widget.onShowToast,
          ),
        ),
      ],
    );
  }

  Widget _buildSearchAndFilters(IntelDesignTokens t) {
    final store = widget.store;
    final range = store.archiveDateRange;
    final rangeLabel = range == null
        ? '日期范围'
        : '${DateFormat('MM/dd').format(range.start)}-${DateFormat('MM/dd').format(range.end)}';

    return Container(
      padding: EdgeInsets.fromLTRB(widget.isDesktop ? 14 : 14, widget.isDesktop ? 12 : 12, widget.isDesktop ? 14 : 14, 10),
      decoration: BoxDecoration(
        color: widget.isDesktop ? t.layerBg : t.micaBg,
        border: widget.isDesktop ? Border(bottom: BorderSide(color: t.borderSubtle)) : null,
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Text(
                widget.isDesktop ? '历史库与收藏归档' : '历史情报库',
                style: TextStyle(
                  fontSize: widget.isDesktop ? 16 : 21,
                  fontWeight: widget.isDesktop ? FontWeight.w600 : FontWeight.w800,
                  color: t.textPrimary,
                ),
              ),
              const Spacer(),
              if (widget.isDesktop)
                WinButton(
                  icon: Icons.auto_awesome_rounded,
                  iconColor: t.accent,
                  label: 'AI 历史复盘',
                  height: 28,
                  onPressed: _openHistoricalRagDialog,
                )
              else
                FilledButton.tonalIcon(
                  onPressed: _openHistoricalRagDialog,
                  icon: const Icon(Icons.auto_awesome_rounded, size: 16),
                  label: const Text('AI 复盘'),
                  style: FilledButton.styleFrom(visualDensity: VisualDensity.compact),
                ),
            ],
          ),
          const SizedBox(height: 10),

          // Search Box
          if (widget.isDesktop)
            WinTextBox(
              controller: _searchCtrl,
              prefixIcon: Icons.search_rounded,
              placeholder: '检索历史事件标题、实体或编号…',
              onSubmitted: (v) {
                store.archiveSearchQuery = v;
                store.refreshArchiveEvents();
              },
              suffix: _searchCtrl.text.isNotEmpty
                  ? WinButton(
                      variant: WinButtonVariant.subtle,
                      height: 26,
                      icon: Icons.close_rounded,
                      onPressed: () {
                        _searchCtrl.clear();
                        store.archiveSearchQuery = '';
                        store.refreshArchiveEvents();
                      },
                    )
                  : null,
            )
          else
            TextField(
              controller: _searchCtrl,
              onSubmitted: (v) {
                store.archiveSearchQuery = v;
                store.refreshArchiveEvents();
              },
              decoration: InputDecoration(
                hintText: 'FTS5 全文检索（标题、摘要、实体）…',
                isDense: true,
                prefixIcon: Icon(Icons.search_rounded, size: 18, color: t.textSecondary),
                contentPadding: const EdgeInsets.symmetric(horizontal: 12, vertical: 9),
              ),
            ),
          const SizedBox(height: 9),

          // Filters row
          SingleChildScrollView(
            scrollDirection: Axis.horizontal,
            child: Row(
              children: [
                if (widget.isDesktop) ...[
                  for (final qf in ArchiveQuickFilter.values) ...[
                    WinPillButton(
                      label: qf.label,
                      selected: store.archiveQuickFilter == qf,
                      onTap: () => store.setArchiveQuickFilter(qf),
                    ),
                    const SizedBox(width: 6),
                  ],
                  WinPillButton(
                    leadingIcon: Icons.date_range_rounded,
                    label: rangeLabel,
                    selected: range != null,
                    onTap: _pickDateRange,
                  ),
                  if (range != null) ...[
                    const SizedBox(width: 4),
                    WinButton(
                      variant: WinButtonVariant.subtle,
                      height: 28,
                      icon: Icons.close_rounded,
                      tooltip: '清除日期范围',
                      onPressed: () {
                        store.archiveDateRange = null;
                        store.notifyLocalChange();
                        store.refreshArchiveEvents();
                      },
                    ),
                  ],
                  const SizedBox(width: 6),
                  WinComboBox<int>(
                    value: store.archiveMinScore,
                    items: const [
                      (value: 1, label: '全部分数'),
                      (value: 6, label: '≥6分'),
                      (value: 8, label: '≥8分突发'),
                      (value: 9, label: '≥9分特急'),
                    ],
                    onChanged: (v) {
                      store.archiveMinScore = v;
                      store.notifyLocalChange();
                      store.refreshArchiveEvents();
                    },
                  ),
                  const SizedBox(width: 6),
                  WinComboBox<String>(
                    value: store.archiveCategory,
                    items: const [
                      (value: 'all', label: '全部分类'),
                      (value: 'finance', label: '金融'),
                      (value: 'ai', label: 'AI'),
                      (value: 'bigtech', label: '大厂'),
                      (value: 'world', label: '全球'),
                    ],
                    onChanged: (v) {
                      store.archiveCategory = v;
                      store.notifyLocalChange();
                      store.refreshArchiveEvents();
                    },
                  ),
                ] else ...[
                  for (final qf in ArchiveQuickFilter.values) ...[
                    ChoiceChip(
                      label: Text(qf.label, style: const TextStyle(fontSize: 12)),
                      selected: store.archiveQuickFilter == qf,
                      visualDensity: VisualDensity.compact,
                      onSelected: (_) => store.setArchiveQuickFilter(qf),
                    ),
                    const SizedBox(width: 6),
                  ],
                  ActionChip(
                    avatar: Icon(Icons.date_range_rounded, size: 14, color: range != null ? t.accent : t.textSecondary),
                    label: Text(rangeLabel, style: const TextStyle(fontSize: 12)),
                    visualDensity: VisualDensity.compact,
                    onPressed: _pickDateRange,
                  ),
                  const SizedBox(width: 6),
                  ActionChip(
                    avatar: Icon(Icons.tune_rounded, size: 14, color: store.archiveMinScore > 1 ? t.accent : t.textSecondary),
                    label: Text(
                      switch (store.archiveMinScore) {
                        6 => '≥6分',
                        8 => '≥8分突发',
                        9 => '≥9分特急',
                        _ => '全部分数',
                      },
                      style: const TextStyle(fontSize: 12),
                    ),
                    visualDensity: VisualDensity.compact,
                    onPressed: () async {
                      final picked = await showM3OptionPickerSheet<int>(
                        context: context,
                        title: '按重要度分数筛选',
                        currentValue: store.archiveMinScore,
                        options: const [
                          (value: 1, label: '全部分数', badge: null),
                          (value: 6, label: '≥ 6 分以上', badge: '重要'),
                          (value: 8, label: '≥ 8 分突发', badge: 'P1'),
                          (value: 9, label: '≥ 9 分特急', badge: '核心'),
                        ],
                      );
                      if (picked == null) return;
                      store.archiveMinScore = picked;
                      store.notifyLocalChange();
                      store.refreshArchiveEvents();
                    },
                  ),
                ],
              ],
            ),
          ),
        ],
      ),
    );
  }

  Widget _buildResultsList(List<IntelEvent> list, IntelDesignTokens t) {
    final store = widget.store;
    final lv = ListView.separated(
      controller: _listScrollCtrl,
      padding: EdgeInsets.all(widget.isDesktop ? 10 : 14),
      itemCount: list.length + (store.loadingMoreArchive ? 1 : 0),
      separatorBuilder: (_, __) => SizedBox(height: widget.isDesktop ? 6 : 10),
      itemBuilder: (ctx, i) {
        if (i >= list.length) {
          return Padding(
            padding: const EdgeInsets.symmetric(vertical: 14),
            child: Center(child: CircularProgressIndicator(strokeWidth: 2, color: t.accent)),
          );
        }
        final ev = list[i];
        final selected = widget.isDesktop && store.selectedEvent?.id == ev.id;
        final isRead = store.isRead(ev.id);

        final cardRadius = BorderRadius.circular(widget.isDesktop ? 8 : 18);
        return RepaintBoundary(
          child: Stack(
            children: [
              Container(
                decoration: BoxDecoration(
                  color: selected ? t.selectedBg : t.cardBg,
                  borderRadius: cardRadius,
                  border: selected
                      ? Border.all(color: t.accent.withValues(alpha: 0.16), width: 1)
                      : (widget.isDesktop ? t.cardBorder() : Border.all(color: t.borderSubtle)),
                  boxShadow: widget.isDesktop ? t.cardShadows(selected: selected) : null,
                ),
                child: Material(
                type: MaterialType.transparency,
                child: InkWell(
                  borderRadius: cardRadius,
                  hoverColor: t.hoverBg,
                  onTap: () {
                    if (widget.isDesktop) {
                      store.selectEvent(ev, markAsRead: true);
                    } else {
                      widget.onOpenMobileDetail?.call(ev, list);
                    }
                  },
                  child: Padding(
                    padding: EdgeInsets.fromLTRB(widget.isDesktop ? 14 : 14, 10, 12, 10),
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Row(
                          children: [
                            ScoreTierBadge(score: ev.score, compact: true),
                            const SizedBox(width: 6),
                            Text(
                              ev.categoryLabel,
                              style: TextStyle(fontSize: 12, color: t.textSecondary),
                            ),
                            const Spacer(),
                            if (ev.isBookmarked) ...[
                              Icon(Icons.bookmark_rounded, size: 14, color: t.amberBar),
                              const SizedBox(width: 4),
                            ],
                            Text(
                              formatExactTime(ev.publishedAt),
                              style: TextStyle(fontSize: 11.5, color: t.textTertiary),
                            ),
                          ],
                        ),
                        const SizedBox(height: 5),
                        Text(
                          ev.zhTitle,
                          maxLines: 2,
                          overflow: TextOverflow.ellipsis,
                          style: TextStyle(
                            fontSize: widget.isDesktop ? 14 : 15,
                            fontWeight: (selected || !isRead) ? t.wSemiBold : t.wMedium,
                            fontVariations: (selected || !isRead) ? t.varSemiBold : t.varMedium,
                            height: 1.44,
                            color: (selected || !isRead) ? t.textPrimary : t.readTitle,
                          ),
                        ),
                        if (ev.summary.isNotEmpty) ...[
                          const SizedBox(height: 4),
                          Text(
                            ev.summary.replaceAll(RegExp(r'\s+'), ' ').trim(),
                            maxLines: 2,
                            overflow: TextOverflow.ellipsis,
                            style: TextStyle(
                              fontSize: 12.5,
                              height: 1.48,
                              fontVariations: t.varRegular,
                              color: t.textSecondary,
                            ),
                          ),
                        ],
                      ],
                    ),
                  ),
                ),
              ),
            ),
            if (selected)
              Positioned(
                left: 0,
                top: 10,
                bottom: 10,
                child: Container(
                  width: 3,
                  decoration: BoxDecoration(
                    color: t.accent,
                    borderRadius: const BorderRadius.horizontal(right: Radius.circular(3)),
                  ),
                ),
              ),
          ],
          ),
        );
      },
    );

    if (widget.isDesktop) {
      return FluidScrollArea(controller: _listScrollCtrl, child: lv);
    }
    return RefreshIndicator(
      color: t.accent,
      onRefresh: store.refreshArchiveEvents,
      child: lv,
    );
  }
}
