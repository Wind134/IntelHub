import 'package:flutter/material.dart';
import 'package:intl/intl.dart';

import '../core/fluid_motion.dart';
import '../core/markdown_view.dart';
import '../core/models.dart';
import '../desktop/winui_controls.dart';
import '../design/design_tokens.dart';
import '../mobile/m3_sheets.dart';
import '../state/workspace_store.dart';

/// Unified Daily Briefing / Digest View (WinUI 3 on Desktop, M3 Expressive on Mobile).
class BriefingView extends StatefulWidget {
  const BriefingView({
    super.key,
    required this.store,
    required this.isDesktop,
    required this.onShowToast,
  });

  final IntelWorkspaceStore store;
  final bool isDesktop;
  final void Function(String message, {String? actionLabel, VoidCallback? onAction}) onShowToast;

  @override
  State<BriefingView> createState() => _BriefingViewState();
}

class _BriefingViewState extends State<BriefingView> {
  final ScrollController _listCtrl = ScrollController();
  final ScrollController _readerCtrl = ScrollController();
  final Map<int, String> _previewCache = <int, String>{};

  @override
  void initState() {
    super.initState();
    if (!widget.store.loadedDigestsOnce) {
      WidgetsBinding.instance.addPostFrameCallback((_) => widget.store.loadDigests());
    }
  }

  @override
  void dispose() {
    _listCtrl.dispose();
    _readerCtrl.dispose();
    super.dispose();
  }

  List<String> _recentMonths() {
    final now = DateTime.now();
    return List.generate(6, (i) {
      final d = DateTime(now.year, now.month - i, 1);
      return DateFormat('yyyy-MM').format(d);
    });
  }

  String _digestPreview(DailyDigest digest) {
    return _previewCache.putIfAbsent(digest.id, () {
      final lines = digest.contentMd
          .split('\n')
          .map((l) => l.replaceAll(RegExp(r'^[#>\-\*\d\.\s]+'), '').replaceAll('**', '').trim())
          .where((l) => l.length >= 6 && !l.startsWith('|') && !l.startsWith('---'))
          .toList();
      if (lines.isEmpty) return '';
      return lines.take(2).join(' · ');
    });
  }

  Future<void> _generateToday() async {
    try {
      final msg = await widget.store.generateTodayDigest();
      if (msg.isNotEmpty) widget.onShowToast(msg);
    } catch (e) {
      widget.onShowToast('生成今日内参失败：$e');
    }
  }

  void _openMobileReader(DailyDigest digest) {
    Navigator.of(context).push(
      MaterialPageRoute<void>(
        builder: (ctx) {
          final t = ctx.intelTokens;
          return Scaffold(
            backgroundColor: t.cardBg,
            appBar: AppBar(
              backgroundColor: t.cardBg,
              surfaceTintColor: Colors.transparent,
              titleSpacing: 0,
              title: Row(
                children: [
                  Text(
                    digest.digestDate,
                    style: const TextStyle(fontSize: 16, fontWeight: FontWeight.w700),
                  ),
                  const SizedBox(width: 8),
                  Container(
                    padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 2),
                    decoration: BoxDecoration(
                      color: t.accentSoft,
                      borderRadius: BorderRadius.circular(999),
                    ),
                    child: Text(
                      '${digest.eventCount} 条重点',
                      style: TextStyle(fontSize: 11.5, fontWeight: FontWeight.w600, color: t.accent),
                    ),
                  ),
                ],
              ),
            ),
            body: ListView(
              padding: const EdgeInsets.fromLTRB(14, 4, 14, 36),
              children: [
                Text(
                  digest.title,
                  style: TextStyle(fontSize: 19, fontWeight: FontWeight.w800, color: t.textPrimary, height: 1.32),
                ),
                const SizedBox(height: 10),
                Divider(height: 1, color: t.borderSubtle),
                const SizedBox(height: 10),
                IntelMarkdownView(data: digest.contentMd),
              ],
            ),
          );
        },
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final store = widget.store;
    final months = _recentMonths();
    final activeMonth = months.contains(store.digestMonthFilter) ? store.digestMonthFilter : '';

    final listPanel = RepaintBoundary(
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
          Container(
            padding: EdgeInsets.fromLTRB(widget.isDesktop ? 14 : 16, 12, widget.isDesktop ? 12 : 16, 10),
            decoration: BoxDecoration(
              color: widget.isDesktop ? t.layerBg : t.micaBg,
              border: widget.isDesktop ? Border(bottom: BorderSide(color: t.borderSubtle)) : null,
            ),
            child: Row(
              children: [
                Text(
                  widget.isDesktop ? '每日深度内参' : '每日内参',
                  style: TextStyle(
                    fontSize: widget.isDesktop ? 16 : 21,
                    fontWeight: widget.isDesktop ? FontWeight.w600 : FontWeight.w800,
                    color: t.textPrimary,
                  ),
                ),
                const Spacer(),
                if (widget.isDesktop) ...[
                  WinComboBox<String>(
                    value: activeMonth,
                    items: [
                      const (value: '', label: '全部月份'),
                      for (final m in months) (value: m, label: m),
                    ],
                    onChanged: (m) => store.loadDigests(month: m),
                  ),
                  const SizedBox(width: 6),
                  WinButton(
                    icon: Icons.auto_awesome_rounded,
                    iconColor: t.accent,
                    label: store.generatingDigest ? '生成中…' : '生成今日',
                    onPressed: store.generatingDigest ? null : _generateToday,
                  ),
                ] else ...[
                  ActionChip(
                    avatar: Icon(Icons.calendar_month_outlined, size: 15, color: t.accent),
                    label: Text(activeMonth.isEmpty ? '全部月份' : activeMonth, style: const TextStyle(fontSize: 12)),
                    visualDensity: VisualDensity.compact,
                    onPressed: () async {
                      final picked = await showM3OptionPickerSheet<String>(
                        context: context,
                        title: '按月份筛选内参',
                        currentValue: activeMonth,
                        options: [
                          const (value: '', label: '全部月份', badge: null),
                          for (final m in months) (value: m, label: m, badge: null),
                        ],
                      );
                      if (picked != null) {
                        store.loadDigests(month: picked);
                      }
                    },
                  ),
                  const SizedBox(width: 8),
                  FilledButton.tonalIcon(
                    onPressed: store.generatingDigest ? null : _generateToday,
                    icon: const Icon(Icons.auto_awesome_rounded, size: 15),
                    label: Text(store.generatingDigest ? '生成中…' : '生成今日'),
                    style: FilledButton.styleFrom(visualDensity: VisualDensity.compact),
                  ),
                ],
              ],
            ),
          ),
          Expanded(
            child: store.loadingDigests && store.digests.isEmpty
                ? Center(child: CircularProgressIndicator(color: t.accent))
                : store.digests.isEmpty
                    ? Center(
                        child: Text('暂无每日内参，点击右上角可手动提炼今日内参',
                            style: TextStyle(fontSize: 13, color: t.textSecondary)),
                      )
                    : ListView.separated(
                        controller: _listCtrl,
                        padding: widget.isDesktop
                            ? const EdgeInsets.all(10)
                            : const EdgeInsets.fromLTRB(12, 6, 12, 16),
                        itemCount: store.digests.length,
                        separatorBuilder: (_, __) => SizedBox(height: widget.isDesktop ? 6 : 9),
                        itemBuilder: (_, i) {
                          final d = store.digests[i];
                          final selected = widget.isDesktop && store.selectedDigest?.id == d.id;
                          final preview = _digestPreview(d);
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
                                      store.selectDigest(d);
                                      if (widget.isDesktop) {
                                        if (_readerCtrl.hasClients) _readerCtrl.jumpTo(0);
                                      } else {
                                        _openMobileReader(d);
                                      }
                                    },
                                    child: Padding(
                                      padding: EdgeInsets.fromLTRB(
                                        widget.isDesktop ? 14 : 14,
                                        widget.isDesktop ? 12 : 12,
                                        widget.isDesktop ? 14 : 14,
                                        widget.isDesktop ? 12 : 12,
                                      ),
                                      child: Column(
                                        crossAxisAlignment: CrossAxisAlignment.start,
                                        children: [
                                          Row(
                                            children: [
                                              Container(
                                                padding: const EdgeInsets.symmetric(horizontal: 7, vertical: 2),
                                                decoration: BoxDecoration(
                                                  color: i == 0 ? t.amberSoft : t.accentSoft,
                                                  borderRadius: BorderRadius.circular(widget.isDesktop ? 4 : 999),
                                                  border: i == 0 && widget.isDesktop
                                                      ? Border.all(color: t.scoreHighBorder)
                                                      : null,
                                                ),
                                                child: Text(
                                                  d.digestDate,
                                                  style: TextStyle(
                                                    fontSize: 11.5,
                                                    fontWeight: FontWeight.w700,
                                                    color: i == 0 ? t.amber : t.accent,
                                                  ),
                                                ),
                                              ),
                                              const Spacer(),
                                              Text(
                                                '${d.eventCount} 条情报',
                                                style: TextStyle(fontSize: 12, color: t.textTertiary),
                                              ),
                                            ],
                                          ),
                                          const SizedBox(height: 7),
                                          Text(
                                            d.title,
                                            maxLines: 1,
                                            overflow: TextOverflow.ellipsis,
                                            style: TextStyle(
                                              fontSize: widget.isDesktop ? 14 : 15.5,
                                              fontWeight: t.wSemiBold,
                                              fontVariations: t.varSemiBold,
                                              color: t.textPrimary,
                                            ),
                                          ),
                                          if (preview.isNotEmpty) ...[
                                            const SizedBox(height: 4),
                                            Text(
                                              preview,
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
                      ),
          ),
        ],
      ),
      ),
    );

    if (!widget.isDesktop) {
      return SafeArea(
        bottom: false,
        child: RefreshIndicator(
          color: t.accent,
          onRefresh: () => store.loadDigests(),
          child: listPanel,
        ),
      );
    }

    final active = store.selectedDigest;
    return Row(
      children: [
        SizedBox(width: 360, child: listPanel),
        const SizedBox(width: 8),
        Expanded(
          child: Container(
            decoration: BoxDecoration(
              color: t.layerBg,
              borderRadius: BorderRadius.circular(8),
              border: Border.all(color: t.borderSubtle),
            ),
            child: active == null
                ? Center(child: Text('从左侧选择一份内参阅读', style: TextStyle(color: t.textSecondary)))
                : FluidScrollArea(
                    controller: _readerCtrl,
                    child: ListView(
                      controller: _readerCtrl,
                      padding: const EdgeInsets.fromLTRB(28, 22, 28, 32),
                      children: [
                        Row(
                          children: [
                            Container(
                              padding: const EdgeInsets.symmetric(horizontal: 7, vertical: 2),
                              decoration: BoxDecoration(
                                color: t.accentSoft,
                                borderRadius: BorderRadius.circular(4),
                              ),
                              child: Text(
                                active.digestDate,
                                style: TextStyle(fontSize: 11.5, fontWeight: FontWeight.w700, color: t.accent),
                              ),
                            ),
                            const SizedBox(width: 10),
                            Text(
                              '提炼 ${active.eventCount} 条重点情报',
                              style: TextStyle(fontSize: 12, color: t.textSecondary),
                            ),
                          ],
                        ),
                        const SizedBox(height: 10),
                        SelectableText(
                          active.title,
                          style: TextStyle(
                            fontSize: 20,
                            fontWeight: FontWeight.w600,
                            color: t.textPrimary,
                            height: 1.35,
                          ),
                        ),
                        const SizedBox(height: 16),
                        Container(
                          padding: const EdgeInsets.all(20),
                          decoration: BoxDecoration(
                            color: t.cardBg,
                            borderRadius: BorderRadius.circular(6),
                            border: t.cardBorder(),
                          ),
                          child: IntelMarkdownView(data: active.contentMd),
                        ),
                      ],
                    ),
                  ),
          ),
        ),
      ],
    );
  }
}
