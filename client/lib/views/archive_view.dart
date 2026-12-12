import 'package:flutter/material.dart';
import 'package:intl/intl.dart';

import '../core/fluid_motion.dart';
import '../core/markdown_view.dart';
import '../core/models.dart';
import '../desktop/winui_detail_pane.dart';
import '../design/design_tokens.dart';
import '../state/workspace_store.dart';
import '../widgets/score_tier_badge.dart';

/// Unified Archive View (FTS5 full-text search, quick Bookmarked/Read tabs, filters, and AI History Review).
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

    await showDialog<void>(
      context: context,
      builder: (ctx) => StatefulBuilder(
        builder: (ctx, setDlg) => AlertDialog(
          backgroundColor: t.cardBg,
          shape: RoundedRectangleBorder(
            borderRadius: BorderRadius.circular(widget.isDesktop ? 8 : 24),
            side: BorderSide(color: t.borderSubtle),
          ),
          title: Row(
            children: [
              Icon(Icons.auto_awesome_rounded, color: t.accent, size: 19),
              const SizedBox(width: 8),
              const Text('跨周期历史复盘 AI 问答'),
            ],
          ),
          content: SizedBox(
            width: (MediaQuery.sizeOf(ctx).width - 64).clamp(280.0, 640.0),
            height: (MediaQuery.sizeOf(ctx).height * 0.54).clamp(260.0, 440.0),
            child: Column(
              children: [
                TextField(
                  controller: qCtrl,
                  decoration: const InputDecoration(
                    hintText: '例如：梳理过去三个月英伟达与 AI 芯片的关键突发脉络',
                  ),
                ),
                const SizedBox(height: 12),
                Expanded(
                  child: Container(
                    width: double.infinity,
                    padding: const EdgeInsets.all(14),
                    decoration: BoxDecoration(
                      color: t.layerBg,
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
                ),
              ],
            ),
          ),
          actions: [
            TextButton(onPressed: () => Navigator.pop(ctx), child: const Text('关闭')),
            FilledButton.icon(
              onPressed: running
                  ? null
                  : () async {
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
                    },
              icon: const Icon(Icons.play_arrow_rounded, size: 17),
              label: Text(running ? '复盘生成中…' : '开始历史复盘'),
            ),
          ],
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

    final listColumn = Container(
      decoration: widget.isDesktop
          ? BoxDecoration(
              color: t.layerBg,
              borderRadius: BorderRadius.circular(8),
              border: Border.all(color: t.borderSubtle),
            )
          : null,
      clipBehavior: widget.isDesktop ? Clip.antiAlias : Clip.none,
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
                            Icon(Icons.inventory_2_outlined, size: 36, color: t.textTertiary),
                            const SizedBox(height: 8),
                            Text('没有匹配的历史情报', style: TextStyle(fontSize: 13.5, color: t.textSecondary)),
                          ],
                        ),
                      )
                    : _buildResultsList(list, t),
          ),
        ],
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
      padding: EdgeInsets.fromLTRB(widget.isDesktop ? 12 : 14, widget.isDesktop ? 10 : 12, widget.isDesktop ? 12 : 14, 10),
      decoration: BoxDecoration(
        color: widget.isDesktop ? t.cardBg : t.micaBg,
        border: widget.isDesktop ? Border(bottom: BorderSide(color: t.borderSubtle)) : null,
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          if (!widget.isDesktop) ...[
            Row(
              children: [
                Text(
                  '历史情报库',
                  style: TextStyle(fontSize: 21, fontWeight: FontWeight.w800, color: t.textPrimary),
                ),
                const Spacer(),
                FilledButton.tonalIcon(
                  onPressed: _openHistoricalRagDialog,
                  icon: const Icon(Icons.auto_awesome_rounded, size: 16),
                  label: const Text('AI 复盘'),
                  style: FilledButton.styleFrom(visualDensity: VisualDensity.compact),
                ),
              ],
            ),
            const SizedBox(height: 10),
          ],

          // Search Bar + Desktop AI Review button
          Row(
            children: [
              Expanded(
                child: TextField(
                  controller: _searchCtrl,
                  onSubmitted: (v) {
                    store.archiveSearchQuery = v;
                    store.refreshArchiveEvents();
                  },
                  decoration: InputDecoration(
                    hintText: 'FTS5 全文检索（标题、摘要、实体）…',
                    isDense: true,
                    prefixIcon: Icon(Icons.search_rounded, size: 18, color: t.textSecondary),
                    suffixIcon: _searchCtrl.text.isNotEmpty
                        ? IconButton(
                            icon: const Icon(Icons.clear_rounded, size: 16),
                            onPressed: () {
                              _searchCtrl.clear();
                              store.archiveSearchQuery = '';
                              store.refreshArchiveEvents();
                            },
                          )
                        : null,
                    contentPadding: const EdgeInsets.symmetric(horizontal: 12, vertical: 9),
                  ),
                ),
              ),
              if (widget.isDesktop) ...[
                const SizedBox(width: 8),
                Tooltip(
                  message: '跨周期历史复盘 AI 问答',
                  child: FilledButton.tonalIcon(
                    onPressed: _openHistoricalRagDialog,
                    icon: const Icon(Icons.auto_awesome_rounded, size: 15),
                    label: const Text('AI 复盘'),
                    style: FilledButton.styleFrom(
                      visualDensity: VisualDensity.compact,
                      shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(6)),
                    ),
                  ),
                ),
              ],
            ],
          ),
          const SizedBox(height: 8),

          // Quick Tabs: All / Bookmarked / Read + Date / Score / Category
          SingleChildScrollView(
            scrollDirection: Axis.horizontal,
            child: Row(
              children: [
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
                if (range != null) ...[
                  const SizedBox(width: 4),
                  IconButton(
                    visualDensity: VisualDensity.compact,
                    icon: const Icon(Icons.close_rounded, size: 15),
                    tooltip: '清除日期范围',
                    onPressed: () {
                      store.archiveDateRange = null;
                      store.notifyLocalChange();
                      store.refreshArchiveEvents();
                    },
                  ),
                ],
                const SizedBox(width: 6),
                DropdownButtonHideUnderline(
                  child: DropdownButton<int>(
                    value: store.archiveMinScore,
                    isDense: true,
                    style: TextStyle(fontSize: 12, color: t.textPrimary),
                    items: const [
                      DropdownMenuItem(value: 1, child: Text('全部分数')),
                      DropdownMenuItem(value: 6, child: Text('≥6分')),
                      DropdownMenuItem(value: 8, child: Text('≥8分突发')),
                      DropdownMenuItem(value: 9, child: Text('≥9分特急')),
                    ],
                    onChanged: (v) {
                      if (v == null) return;
                      store.archiveMinScore = v;
                      store.notifyLocalChange();
                      store.refreshArchiveEvents();
                    },
                  ),
                ),
                const SizedBox(width: 8),
                DropdownButtonHideUnderline(
                  child: DropdownButton<String>(
                    value: store.archiveCategory,
                    isDense: true,
                    style: TextStyle(fontSize: 12, color: t.textPrimary),
                    items: const [
                      DropdownMenuItem(value: 'all', child: Text('全部分类')),
                      DropdownMenuItem(value: 'finance', child: Text('金融')),
                      DropdownMenuItem(value: 'ai', child: Text('AI')),
                      DropdownMenuItem(value: 'bigtech', child: Text('大厂')),
                      DropdownMenuItem(value: 'world', child: Text('全球')),
                    ],
                    onChanged: (v) {
                      if (v == null) return;
                      store.archiveCategory = v;
                      store.notifyLocalChange();
                      store.refreshArchiveEvents();
                    },
                  ),
                ),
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
      padding: EdgeInsets.all(widget.isDesktop ? 8 : 14),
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

        return Material(
          color: selected ? t.selectedBg : t.cardBg,
          borderRadius: BorderRadius.circular(widget.isDesktop ? 8 : 18),
          child: InkWell(
            borderRadius: BorderRadius.circular(widget.isDesktop ? 8 : 18),
            hoverColor: t.hoverBg,
            onTap: () {
              if (widget.isDesktop) {
                store.selectEvent(ev, markAsRead: true);
              } else {
                widget.onOpenMobileDetail?.call(ev, list);
              }
            },
            child: Container(
              padding: EdgeInsets.all(widget.isDesktop ? 11 : 14),
              decoration: BoxDecoration(
                borderRadius: BorderRadius.circular(widget.isDesktop ? 8 : 18),
                border: selected
                    ? Border.all(color: t.accent.withValues(alpha: 0.45))
                    : (widget.isDesktop ? t.cardBorder() : Border.all(color: t.borderSubtle)),
              ),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Row(
                    children: [
                      ScoreTierBadge(score: ev.score, compact: true),
                      const SizedBox(width: 6),
                      CategoryTagChip(label: ev.shortCategoryLabel, compact: true),
                      const Spacer(),
                      if (ev.isBookmarked) ...[
                        Icon(Icons.bookmark_rounded, size: 14, color: t.amber),
                        const SizedBox(width: 4),
                      ],
                      Text(
                        formatExactTime(ev.publishedAt),
                        style: TextStyle(fontSize: 11, color: t.textTertiary),
                      ),
                    ],
                  ),
                  const SizedBox(height: 6),
                  Text(
                    ev.zhTitle,
                    maxLines: 2,
                    overflow: TextOverflow.ellipsis,
                    style: TextStyle(
                      fontSize: widget.isDesktop ? 13.5 : 15,
                      fontWeight: isRead ? FontWeight.w500 : FontWeight.w600,
                      height: 1.4,
                      color: isRead ? t.readTitle : t.textPrimary,
                    ),
                  ),
                  if (ev.summary.isNotEmpty) ...[
                    const SizedBox(height: 4),
                    Text(
                      ev.summary,
                      maxLines: 2,
                      overflow: TextOverflow.ellipsis,
                      style: TextStyle(fontSize: 12.5, height: 1.45, color: t.textSecondary),
                    ),
                  ],
                ],
              ),
            ),
          ),
        );
      },
    );

    if (widget.isDesktop) {
      return FluidScrollArea(
        controller: _listScrollCtrl,
        child: lv,
      );
    }
    return RefreshIndicator(
      color: t.accent,
      onRefresh: store.refreshArchiveEvents,
      child: lv,
    );
  }
}
