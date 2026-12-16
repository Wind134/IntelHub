import 'package:flutter/material.dart';

import '../core/capital_models.dart';
import '../design/design_tokens.dart';
import '../state/capital_store.dart';
import '../widgets/capital_charts.dart';
import 'capital_view.dart';

class CapitalHKTab extends StatefulWidget {
  const CapitalHKTab({
    super.key,
    required this.capital,
    required this.isDesktop,
    required this.onShowToast,
  });

  final CapitalStore capital;
  final bool isDesktop;
  final void Function(String message, {String? actionLabel, VoidCallback? onAction}) onShowToast;

  @override
  State<CapitalHKTab> createState() => _CapitalHKTabState();
}

class _CapitalHKTabState extends State<CapitalHKTab> {
  final ScrollController _listCtrl = ScrollController();
  final ScrollController _detailCtrl = ScrollController();
  String _query = '';
  String _sortKey = 'flow_1d';

  @override
  void dispose() {
    _listCtrl.dispose();
    _detailCtrl.dispose();
    super.dispose();
  }

  List<HKSouthboundDaily> _filteredItems(List<HKSouthboundDaily> raw) {
    final q = _query.trim().toLowerCase();
    final filtered = raw.where((e) {
      if (q.isEmpty) return true;
      return e.code.toLowerCase().contains(q) || e.name.toLowerCase().contains(q);
    }).toList();

    filtered.sort((a, b) {
      return switch (_sortKey) {
        'flow_5d' => b.flow5DHkdYi.compareTo(a.flow5DHkdYi),
        'flow_20d' => b.flow20DHkdYi.compareTo(a.flow20DHkdYi),
        'value' => b.holdValueHkdYi.compareTo(a.holdValueHkdYi),
        'ratio' => b.holdRatioPct.compareTo(a.holdRatioPct),
        _ => b.netFlowHkdYi.compareTo(a.netFlowHkdYi),
      };
    });
    return filtered;
  }

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final cap = widget.capital;
    final data = cap.hkData;

    if (cap.loading && data == null) {
      return const Center(child: CircularProgressIndicator(strokeWidth: 2));
    }
    if (data == null || data.items.isEmpty) {
      return Center(
        child: Padding(
          padding: const EdgeInsets.all(24),
          child: Text('暂无港股南向与 CCASS 数据，请点击右上角「同步」拉取', style: TextStyle(color: t.textSecondary)),
        ),
      );
    }

    final items = _filteredItems(data.items);
    final selected = items.cast<HKSouthboundDaily?>().firstWhere(
          (e) => e?.code == cap.selectedHKCode,
          orElse: () => items.isNotEmpty ? items.first : null,
        );

    final total1D = data.items.fold<double>(0, (s, e) => s + e.netFlowHkdYi);
    final total5D = data.items.fold<double>(0, (s, e) => s + e.flow5DHkdYi);

    final kpiRow = LayoutBuilder(
      builder: (ctx, c) {
        final cols = c.maxWidth >= 680 ? 3 : 2;
        final w = (c.maxWidth - (cols - 1) * 8) / cols;
        return Wrap(
          spacing: 8,
          runSpacing: 8,
          children: [
            SizedBox(
              width: w,
              child: CapitalKpiTile(
                label: '港股通当日估算净流向',
                value: fmtHKDYi(total1D, signed: true),
                valueColor: capitalFlowColor(total1D, context),
                sub: '近5日 ${fmtHKDYi(total5D, signed: true)}',
              ),
            ),
            SizedBox(
              width: w,
              child: CapitalKpiTile(
                label: '交收日 / 对应交易日',
                value: data.tradeDate.isNotEmpty ? data.tradeDate : (data.settlementDate.isNotEmpty ? data.settlementDate : '-'),
                sub: data.settlementDate.isNotEmpty ? 'CCASS 交收 ${data.settlementDate}' : null,
              ),
            ),
            SizedBox(
              width: w,
              child: CapitalKpiTile(
                label: 'CCASS 席位拆解标的',
                value: '${data.ccassWatchlist.length} 只 / 南向 ${data.items.length}',
                sub: '含南向/外资投行/中资/散户四路',
              ),
            ),
          ],
        );
      },
    );

    final toolbar = CapitalFilterToolbar(
      searchHint: '筛选港股代码或名称（如 00700、腾讯）…',
      onSearchChanged: (v) => setState(() => _query = v),
      activeSort: _sortKey,
      onSortChanged: (v) => setState(() => _sortKey = v),
      sortOptions: const [
        ('flow_1d', '当日南向'),
        ('flow_5d', '5日流向'),
        ('flow_20d', '20日流向'),
        ('value', '港股通持仓'),
        ('ratio', '持仓占比'),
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
                  Expanded(
                    flex: 10,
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
                              itemBuilder: (_, i) => _buildHKCard(
                                context,
                                items[i],
                                selected: selected?.code == items[i].code,
                                onTap: () => cap.selectHKStock(items[i].code),
                              ),
                            ),
                          ),
                        ),
                      ],
                    ),
                  ),
                  const SizedBox(width: 12),
                  Expanded(
                    flex: 13,
                    child: CapitalScrollFrame(
                      controller: _detailCtrl,
                      child: selected == null
                          ? const SizedBox.shrink()
                          : ListView(
                              controller: _detailCtrl,
                              children: [_buildHKDetail(context, selected, cap)],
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

    return RefreshIndicator(
      color: t.accent,
      onRefresh: () => cap.refreshActive(includeOverview: true),
      child: ListView(
        controller: _listCtrl,
        padding: const EdgeInsets.fromLTRB(14, 4, 14, 24),
        children: [
          kpiRow,
          const SizedBox(height: 10),
          toolbar,
          const SizedBox(height: 8),
          for (final item in items) ...[
            _buildHKCard(
              context,
              item,
              selected: false,
              onTap: () {
                cap.selectHKStock(item.code);
                showCapitalDetailBottomSheet(
                  context: context,
                  title: '${item.name} (${item.code}.HK)',
                  subtitle: '收盘 HK\$${item.closePriceHkd.toStringAsFixed(2)} · 持仓 ${fmtHKDYi(item.holdValueHkdYi)}',
                  bodyBuilder: (_) => ListenableBuilder(
                    listenable: cap,
                    builder: (ctx, __) => _buildHKDetail(ctx, item, cap),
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

  Widget _buildHKCard(
    BuildContext context,
    HKSouthboundDaily item, {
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
                    Text('${item.code}.HK', style: TextStyle(fontSize: 11.5, color: t.textTertiary)),
                  ],
                ),
              ),
              Text(
                fmtHKDYi(item.netFlowHkdYi, signed: true),
                style: TextStyle(
                  fontSize: 14,
                  fontWeight: t.wSemiBold,
                  fontVariations: t.varSemiBold,
                  color: capitalFlowColor(item.netFlowHkdYi, context),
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
              CapitalBadge(text: '港股通 ${item.holdRatioPct.toStringAsFixed(2)}%'),
              Text(
                '持仓 ${fmtHKDYi(item.holdValueHkdYi)}',
                style: TextStyle(fontSize: 11.5, color: t.textSecondary),
              ),
              Text(
                '5日 ${fmtHKDYi(item.flow5DHkdYi, signed: true)}',
                style: TextStyle(fontSize: 11.5, color: capitalFlowColor(item.flow5DHkdYi, context)),
              ),
              Text(
                '20日 ${fmtHKDYi(item.flow20DHkdYi, signed: true)}',
                style: TextStyle(fontSize: 11.5, color: capitalFlowColor(item.flow20DHkdYi, context)),
              ),
            ],
          ),
        ],
      ),
    );
  }

  Widget _buildHKDetail(BuildContext context, HKSouthboundDaily summary, CapitalStore cap) {
    final t = context.intelTokens;
    final detail = cap.hkDetail?.code == summary.code ? cap.hkDetail : null;
    final snaps = detail?.ccassSnapshots ?? const <HKCCASSSnapshot>[];
    final latestSnap = snaps.isNotEmpty ? snaps.last : null;
    final sbSeries = detail?.southbound ?? const <HKSouthboundDaily>[];
    final brokers = detail?.topBrokers ?? const <HKBrokerPosition>[];

    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        CapitalPanelCard(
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
                          '${summary.name} (${summary.code}.HK)',
                          style: TextStyle(
                            fontSize: 15,
                            fontWeight: t.wSemiBold,
                            fontVariations: t.varSemiBold,
                            color: t.textPrimary,
                          ),
                        ),
                        const SizedBox(height: 2),
                        Text(
                          '收盘 HK\$${summary.closePriceHkd.toStringAsFixed(2)} · 均价 HK\$${summary.vwapHkd.toStringAsFixed(2)} · 港股通持仓 ${fmtHKDYi(summary.holdValueHkdYi)}',
                          style: TextStyle(fontSize: 11.5, color: t.textSecondary),
                        ),
                      ],
                    ),
                  ),
                  if (cap.loadingHKDetail)
                    const SizedBox(width: 16, height: 16, child: CircularProgressIndicator(strokeWidth: 2)),
                ],
              ),
              if (latestSnap != null) ...[
                const SizedBox(height: 12),
                Text(
                  'CCASS 四路资金持仓占比',
                  style: TextStyle(
                    fontSize: 12.5,
                    fontWeight: t.wSemiBold,
                    fontVariations: t.varSemiBold,
                    color: t.textPrimary,
                  ),
                ),
                const SizedBox(height: 6),
                CapitalCohortRatioBar(snapshot: latestSnap),
                const SizedBox(height: 10),
                Wrap(
                  spacing: 8,
                  runSpacing: 6,
                  children: [
                    _miniFlowPill(context, '南向流向', latestSnap.southboundFlowYi),
                    _miniFlowPill(context, '外资(清洗)', latestSnap.foreignCleanFlowYi),
                    _miniFlowPill(context, '中资机构', latestSnap.cnInstFlowYi),
                    _miniFlowPill(context, '互联网散户', latestSnap.internetFlowYi),
                  ],
                ),
                if (latestSnap.anomalyFlag.isNotEmpty) ...[
                  const SizedBox(height: 10),
                  Container(
                    padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 7),
                    decoration: BoxDecoration(
                      color: t.amberSoft,
                      borderRadius: BorderRadius.circular(6),
                    ),
                    child: Text(
                      '异常提示 (${latestSnap.anomalyFlag}): ${latestSnap.anomalyNote}',
                      style: TextStyle(fontSize: 11.5, color: t.amber),
                    ),
                  ),
                ],
              ],
              const SizedBox(height: 12),
              CapitalBarLineChart(
                points: sbSeries
                    .map((d) => CapitalChartPoint(
                          label: d.tradeDate.length >= 10 ? d.tradeDate.substring(5) : d.settlementDate,
                          barValue: d.netFlowHkdYi,
                        ))
                    .toList(),
                valueFormatter: fmtHKDYi,
                height: 150,
                barLegend: '南向单日净流向',
                lineLegend: null,
              ),
            ],
          ),
        ),
        const SizedBox(height: 10),
        CapitalPanelCard(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Text(
                'CCASS 头部券商席位变动明细',
                style: TextStyle(
                  fontSize: 13,
                  fontWeight: t.wSemiBold,
                  fontVariations: t.varSemiBold,
                  color: t.textPrimary,
                ),
              ),
              const SizedBox(height: 8),
              if (brokers.isEmpty)
                Text('暂无该股近期 CCASS 券商席位明细', style: TextStyle(fontSize: 12, color: t.textTertiary))
              else
                for (final b in brokers.take(15))
                  Padding(
                    padding: const EdgeInsets.symmetric(vertical: 5),
                    child: Row(
                      children: [
                        Expanded(
                          child: Column(
                            crossAxisAlignment: CrossAxisAlignment.start,
                            children: [
                              Row(
                                children: [
                                  Flexible(
                                    child: Text(
                                      b.participantName,
                                      maxLines: 1,
                                      overflow: TextOverflow.ellipsis,
                                      style: TextStyle(
                                        fontSize: 12.5,
                                        fontWeight: t.wMedium,
                                        fontVariations: t.varMedium,
                                        color: t.textPrimary,
                                      ),
                                    ),
                                  ),
                                  const SizedBox(width: 6),
                                  CapitalBadge(text: _cohortLabel(b.cohort)),
                                ],
                              ),
                              Text(
                                '${b.participantId} · 持仓 ${b.holdRatioPct.toStringAsFixed(2)}% · ${fmtSharesStock(b.shareDelta)}',
                                style: TextStyle(fontSize: 11, color: t.textTertiary),
                              ),
                            ],
                          ),
                        ),
                        Text(
                          fmtHKDYi(b.flowHkdYi, signed: true),
                          style: TextStyle(
                            fontSize: 12.5,
                            fontWeight: t.wSemiBold,
                            fontVariations: t.varSemiBold,
                            color: capitalFlowColor(b.flowHkdYi, context),
                          ),
                        ),
                      ],
                    ),
                  ),
            ],
          ),
        ),
      ],
    );
  }

  Widget _miniFlowPill(BuildContext context, String label, double val) {
    final t = context.intelTokens;
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 9, vertical: 5),
      decoration: BoxDecoration(
        color: t.chipBg,
        borderRadius: BorderRadius.circular(6),
      ),
      child: Row(
        mainAxisSize: MainAxisSize.min,
        children: [
          Text('$label ', style: TextStyle(fontSize: 11.5, color: t.textSecondary)),
          Text(
            fmtHKDYi(val, signed: true),
            style: TextStyle(
              fontSize: 11.5,
              fontWeight: t.wSemiBold,
              fontVariations: t.varSemiBold,
              color: capitalFlowColor(val, context),
            ),
          ),
        ],
      ),
    );
  }

  String _cohortLabel(String cohort) => switch (cohort) {
        'southbound' => '南向',
        'foreign_inst' => '外资投行',
        'cn_inst' => '中资机构',
        'internet_retail' => '互联网券商',
        _ => '其他',
      };
}
