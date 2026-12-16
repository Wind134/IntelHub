import 'package:flutter/material.dart';

import '../core/capital_models.dart';
import '../design/design_tokens.dart';
import '../state/capital_store.dart';
import '../widgets/capital_charts.dart';
import 'capital_view.dart';

class CapitalCNTab extends StatefulWidget {
  const CapitalCNTab({
    super.key,
    required this.capital,
    required this.isDesktop,
    required this.onShowToast,
  });

  final CapitalStore capital;
  final bool isDesktop;
  final void Function(String message, {String? actionLabel, VoidCallback? onAction}) onShowToast;

  @override
  State<CapitalCNTab> createState() => _CapitalCNTabState();
}

class _CapitalCNTabState extends State<CapitalCNTab> {
  final ScrollController _listCtrl = ScrollController();
  final ScrollController _detailCtrl = ScrollController();
  String _query = '';
  String _sortKey = 'flow_1d';
  bool _coreIndexOnly = false;

  @override
  void dispose() {
    _listCtrl.dispose();
    _detailCtrl.dispose();
    super.dispose();
  }

  List<CNETFSummary> _filteredItems(List<CNETFSummary> raw) {
    final q = _query.trim().toLowerCase();
    final filtered = raw.where((e) {
      if (q.isEmpty) return true;
      return e.code.toLowerCase().contains(q) ||
          e.name.toLowerCase().contains(q) ||
          e.category.toLowerCase().contains(q);
    }).toList();

    filtered.sort((a, b) {
      return switch (_sortKey) {
        'flow_5d' => b.flow5DYi.compareTo(a.flow5DYi),
        'flow_20d' => b.flow20DYi.compareTo(a.flow20DYi),
        'aum' => b.totalAumYi.compareTo(a.totalAumYi),
        'gov_ratio' => b.govRatioPct.compareTo(a.govRatioPct),
        'vol_ratio' => b.volRatio20.compareTo(a.volRatio20),
        _ => b.flow1DYi.compareTo(a.flow1DYi),
      };
    });
    return filtered;
  }

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final cap = widget.capital;
    final data = cap.cnData;

    if (cap.loading && data == null) {
      return const Center(child: CircularProgressIndicator(strokeWidth: 2));
    }
    if (data == null || data.items.isEmpty) {
      return Center(
        child: Padding(
          padding: const EdgeInsets.all(24),
          child: Text('暂无 A 股 ETF 监控数据，请点击右上角「同步」拉取', style: TextStyle(color: t.textSecondary)),
        ),
      );
    }

    final items = _filteredItems(data.items);
    final selected = items.cast<CNETFSummary?>().firstWhere(
          (e) => e?.code == cap.selectedCNCode,
          orElse: () => items.isNotEmpty ? items.first : null,
        );

    final total1D = data.items.fold<double>(0, (s, e) => s + e.flow1DYi);
    final total5D = data.items.fold<double>(0, (s, e) => s + e.flow5DYi);
    final totalGov = data.items.fold<double>(0, (s, e) => s + e.govMtmValueYi);
    final surgeCount = data.items.where((e) => e.volRatio20 >= 1.5).length;

    final kpiRow = LayoutBuilder(
      builder: (ctx, c) {
        final cols = c.maxWidth >= 700 ? 4 : 2;
        final w = (c.maxWidth - (cols - 1) * 8) / cols;
        return Wrap(
          spacing: 8,
          runSpacing: 8,
          children: [
            SizedBox(
              width: w,
              child: CapitalKpiTile(
                label: '监控池今日净申赎',
                value: fmtRMBYi(total1D, signed: true),
                valueColor: capitalFlowColor(total1D, context),
                sub: '近5日 ${fmtRMBYi(total5D, signed: true)}',
              ),
            ),
            SizedBox(
              width: w,
              child: CapitalKpiTile(
                label: '国家队重估总规模',
                value: fmtRMBYi(totalGov),
                sub: '基于法定定报占比动态重估',
              ),
            ),
            SizedBox(
              width: w,
              child: CapitalKpiTile(
                label: '显著放量 ETF',
                value: '$surgeCount 只',
                valueColor: surgeCount > 0 ? t.amber : t.textPrimary,
                sub: '20日量比 ≥ 1.5x',
              ),
            ),
            SizedBox(
              width: w,
              child: CapitalKpiTile(
                label: '跟踪宽基/主力池',
                value: '${data.items.length} 只',
                sub: data.items.isNotEmpty && data.items.first.latestDate.isNotEmpty
                    ? '最新日 ${data.items.first.latestDate}'
                    : null,
              ),
            ),
          ],
        );
      },
    );

    final trendPoints = data.trend
        .map((pt) => CapitalChartPoint(
              label: pt.tradeDate.length >= 10 ? pt.tradeDate.substring(5) : pt.tradeDate,
              barValue: _coreIndexOnly ? pt.coreDailyFlowYi : pt.dailyFlowYi,
              lineValue: _coreIndexOnly ? pt.coreCumulativeYi : pt.cumulativeYi,
            ))
        .toList();

    final trendCard = CapitalPanelCard(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Expanded(
                child: Text(
                  'A股 ETF 逐日净申赎 & 累计趋势',
                  style: TextStyle(
                    fontSize: 13.5,
                    fontWeight: t.wSemiBold,
                    fontVariations: t.varSemiBold,
                    color: t.textPrimary,
                  ),
                ),
              ),
              CapitalSegmentedToggle<bool>(
                options: const [
                  (false, '全部池'),
                  (true, '核心宽基'),
                ],
                value: _coreIndexOnly,
                onChanged: (v) => setState(() => _coreIndexOnly = v),
              ),
            ],
          ),
          const SizedBox(height: 10),
          CapitalBarLineChart(
            points: trendPoints,
            valueFormatter: fmtRMBYi,
            height: widget.isDesktop ? 170 : 155,
            barLegend: '当日净申赎',
            lineLegend: '累计净申购',
          ),
        ],
      ),
    );

    final toolbar = CapitalFilterToolbar(
      searchHint: '筛选 ETF 代码、名称或指数分类…',
      onSearchChanged: (v) => setState(() => _query = v),
      activeSort: _sortKey,
      onSortChanged: (v) => setState(() => _sortKey = v),
      sortOptions: const [
        ('flow_1d', '1日净申赎'),
        ('flow_5d', '5日流向'),
        ('flow_20d', '20日流向'),
        ('aum', '总规模'),
        ('gov_ratio', '国家队占比'),
        ('vol_ratio', '20日量比'),
      ],
    );

    if (widget.isDesktop) {
      return Padding(
        padding: const EdgeInsets.fromLTRB(16, 4, 16, 14),
        child: Column(
          children: [
            kpiRow,
            const SizedBox(height: 10),
            Expanded(
              child: Row(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  // Left list + search
                  Expanded(
                    flex: 11,
                    child: Column(
                      children: [
                        toolbar,
                        const SizedBox(height: 8),
                        Expanded(
                          child: CapitalScrollFrame(
                            controller: _listCtrl,
                            child: ListView.separated(
                              controller: _listCtrl,
                              itemCount: items.length,
                              separatorBuilder: (_, __) => const SizedBox(height: 6),
                              itemBuilder: (_, i) => _buildETFCard(
                                context,
                                items[i],
                                selected: selected?.code == items[i].code,
                                onTap: () => cap.selectCNETF(items[i].code),
                              ),
                            ),
                          ),
                        ),
                      ],
                    ),
                  ),
                  const SizedBox(width: 12),
                  // Right trend + selected ETF detail
                  Expanded(
                    flex: 12,
                    child: CapitalScrollFrame(
                      controller: _detailCtrl,
                      child: ListView(
                        controller: _detailCtrl,
                        children: [
                          trendCard,
                          const SizedBox(height: 10),
                          if (selected != null) _buildDetailPane(context, selected, cap),
                        ],
                      ),
                    ),
                  ),
                ],
              ),
            ),
          ],
        ),
      );
    }

    // Mobile layout
    return RefreshIndicator(
      color: t.accent,
      onRefresh: () => cap.refreshActive(includeOverview: true),
      child: ListView(
        controller: _listCtrl,
        padding: const EdgeInsets.fromLTRB(14, 4, 14, 24),
        children: [
          kpiRow,
          const SizedBox(height: 10),
          trendCard,
          const SizedBox(height: 10),
          toolbar,
          const SizedBox(height: 8),
          for (final item in items) ...[
            _buildETFCard(
              context,
              item,
              selected: false,
              onTap: () {
                cap.selectCNETF(item.code);
                showCapitalDetailBottomSheet(
                  context: context,
                  title: '${item.name} (${item.code}.${item.exchange})',
                  subtitle: '${item.category} · 规模 ${fmtRMBYi(item.totalAumYi)}',
                  bodyBuilder: (_) => ListenableBuilder(
                    listenable: cap,
                    builder: (ctx, __) => _buildDetailPane(ctx, item, cap),
                  ),
                );
              },
            ),
            const SizedBox(height: 8),
          ],
        ],
      ),
    );
  }

  Widget _buildETFCard(
    BuildContext context,
    CNETFSummary item, {
    required bool selected,
    required VoidCallback onTap,
  }) {
    final t = context.intelTokens;
    return CapitalPanelCard(
      selected: selected,
      padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 10),
      onTap: onTap,
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Expanded(
                child: Row(
                  children: [
                    Flexible(
                      child: Text(
                        item.name,
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: TextStyle(
                          fontSize: 13.5,
                          fontWeight: t.wSemiBold,
                          fontVariations: t.varSemiBold,
                          color: t.textPrimary,
                        ),
                      ),
                    ),
                    const SizedBox(width: 6),
                    Text(
                      item.code,
                      style: TextStyle(fontSize: 11.5, color: t.textTertiary),
                    ),
                  ],
                ),
              ),
              const SizedBox(width: 8),
              Text(
                fmtRMBYi(item.flow1DYi, signed: true),
                style: TextStyle(
                  fontSize: 14,
                  fontWeight: t.wSemiBold,
                  fontVariations: t.varSemiBold,
                  color: capitalFlowColor(item.flow1DYi, context),
                ),
              ),
            ],
          ),
          const SizedBox(height: 6),
          Wrap(
            spacing: 8,
            runSpacing: 4,
            crossAxisAlignment: WrapCrossAlignment.center,
            children: [
              CapitalBadge(text: item.category),
              Text(
                '规模 ${fmtRMBYi(item.totalAumYi)}',
                style: TextStyle(fontSize: 11.5, color: t.textSecondary),
              ),
              Text(
                '5日 ${fmtRMBYi(item.flow5DYi, signed: true)}',
                style: TextStyle(fontSize: 11.5, color: capitalFlowColor(item.flow5DYi, context)),
              ),
              Text(
                '20日 ${fmtRMBYi(item.flow20DYi, signed: true)}',
                style: TextStyle(fontSize: 11.5, color: capitalFlowColor(item.flow20DYi, context)),
              ),
              if (item.govRatioPct > 0)
                CapitalBadge(
                  text: '国家队 ${item.govRatioPct.toStringAsFixed(1)}%',
                  bg: t.amberSoft,
                  fg: t.amber,
                ),
              if (item.volRatio20 >= 1.5)
                CapitalBadge(
                  text: '量比 ${item.volRatio20.toStringAsFixed(1)}x',
                  bg: t.accentSoft,
                  fg: t.accent,
                ),
            ],
          ),
        ],
      ),
    );
  }

  Widget _buildDetailPane(BuildContext context, CNETFSummary summary, CapitalStore cap) {
    final t = context.intelTokens;
    final detail = cap.cnDetail?.code == summary.code ? cap.cnDetail : null;
    final series = detail?.series ?? const <CNETFDaily>[];
    final holders = detail?.holders ?? summary.govHolders;

    return CapitalPanelCard(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(
                      '${summary.name} (${summary.code}.${summary.exchange})',
                      style: TextStyle(
                        fontSize: 15,
                        fontWeight: t.wSemiBold,
                        fontVariations: t.varSemiBold,
                        color: t.textPrimary,
                      ),
                    ),
                    const SizedBox(height: 2),
                    Text(
                      '总规模 ${fmtRMBYi(summary.totalAumYi)} · 净值 ${summary.nav.toStringAsFixed(3)} · ${summary.verifyStatus}',
                      style: TextStyle(fontSize: 11.5, color: t.textSecondary),
                    ),
                  ],
                ),
              ),
              if (cap.loadingCNDetail)
                const SizedBox(width: 16, height: 16, child: CircularProgressIndicator(strokeWidth: 2)),
            ],
          ),
          const SizedBox(height: 12),
          CapitalBarLineChart(
            points: series
                .map((d) => CapitalChartPoint(
                      label: d.tradeDate.length >= 10 ? d.tradeDate.substring(5) : d.tradeDate,
                      barValue: d.netFlowRmb,
                    ))
                .toList(),
            valueFormatter: fmtRMBYi,
            height: 155,
            barLegend: '单日净申赎',
            lineLegend: null,
          ),
          if (summary.sourceNote.isNotEmpty) ...[
            const SizedBox(height: 8),
            Text('核验说明：${summary.sourceNote}', style: TextStyle(fontSize: 11.5, color: t.textTertiary)),
          ],
          const SizedBox(height: 12),
          Text(
            '官方定期报告 · 国家队/核心机构持仓',
            style: TextStyle(
              fontSize: 13,
              fontWeight: t.wSemiBold,
              fontVariations: t.varSemiBold,
              color: t.textPrimary,
            ),
          ),
          const SizedBox(height: 6),
          if (holders.isEmpty)
            Text('暂未抓取到该 ETF 的中央汇金/国家队定期持仓', style: TextStyle(fontSize: 12, color: t.textTertiary))
          else
            for (final h in holders.take(8))
              Padding(
                padding: const EdgeInsets.symmetric(vertical: 5),
                child: Row(
                  children: [
                    Expanded(
                      child: Column(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          Text(
                            h.holderName,
                            maxLines: 1,
                            overflow: TextOverflow.ellipsis,
                            style: TextStyle(
                              fontSize: 12.5,
                              fontWeight: t.wMedium,
                              fontVariations: t.varMedium,
                              color: t.textPrimary,
                            ),
                          ),
                          Text(
                            '${h.reportDate} · ${h.reportType} · ${fmtSharesCN(h.sharesHeld)}',
                            style: TextStyle(fontSize: 11, color: t.textTertiary),
                          ),
                        ],
                      ),
                    ),
                    Column(
                      crossAxisAlignment: CrossAxisAlignment.end,
                      children: [
                        Text(
                          '${h.holdRatioPct.toStringAsFixed(2)}%',
                          style: TextStyle(
                            fontSize: 12.5,
                            fontWeight: t.wSemiBold,
                            fontVariations: t.varSemiBold,
                            color: t.amber,
                          ),
                        ),
                        if (h.filingValueYi > 0)
                          Text(
                            fmtRMBYi(h.filingValueYi),
                            style: TextStyle(fontSize: 11, color: t.textSecondary),
                          ),
                      ],
                    ),
                  ],
                ),
              ),
        ],
      ),
    );
  }
}
