import 'package:flutter/material.dart';

import '../core/capital_models.dart';
import '../design/design_tokens.dart';
import '../state/capital_store.dart';
import '../widgets/capital_charts.dart';
import 'capital_view.dart';

class CapitalCryptoTab extends StatefulWidget {
  const CapitalCryptoTab({
    super.key,
    required this.capital,
    required this.isDesktop,
    required this.onShowToast,
  });

  final CapitalStore capital;
  final bool isDesktop;
  final void Function(String message, {String? actionLabel, VoidCallback? onAction}) onShowToast;

  @override
  State<CapitalCryptoTab> createState() => _CapitalCryptoTabState();
}

class _CapitalCryptoTabState extends State<CapitalCryptoTab> {
  final ScrollController _listCtrl = ScrollController();
  final ScrollController _detailCtrl = ScrollController();
  String _query = '';
  String _sortKey = 'total_oi';
  String _chartMetric = 'taker_oi'; // taker_oi | funding_price

  @override
  void dispose() {
    _listCtrl.dispose();
    _detailCtrl.dispose();
    super.dispose();
  }

  List<CryptoMarketSnapshot> _filteredItems(List<CryptoMarketSnapshot> raw) {
    final q = _query.trim().toLowerCase();
    final filtered = raw.where((e) {
      if (q.isEmpty) return true;
      return e.symbol.toLowerCase().contains(q) ||
          e.name.toLowerCase().contains(q) ||
          e.category.toLowerCase().contains(q);
    }).toList();

    filtered.sort((a, b) {
      return switch (_sortKey) {
        'taker_net' => b.okxTakerNetUsd.compareTo(a.okxTakerNetUsd),
        'funding' => b.okxFundingAnnual.abs().compareTo(a.okxFundingAnnual.abs()),
        'spot_vol' => (b.spotVol24hUsd + b.binanceVol24hUsd).compareTo(a.spotVol24hUsd + a.binanceVol24hUsd),
        'chg_24h' => b.change24hPct.compareTo(a.change24hPct),
        _ => b.totalOiUsd.compareTo(a.totalOiUsd),
      };
    });
    return filtered;
  }

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final cap = widget.capital;
    final data = cap.cryptoData;

    if (cap.loading && data == null) {
      return const Center(child: CircularProgressIndicator(strokeWidth: 2));
    }
    if (data == null || data.items.isEmpty) {
      return Center(
        child: Padding(
          padding: const EdgeInsets.all(24),
          child: Text(
            '暂无加密资金监控数据，请点击右上角「同步」拉取 OKX / Binance Vision / Hyperliquid / DeFiLlama',
            textAlign: TextAlign.center,
            style: TextStyle(color: t.textSecondary),
          ),
        ),
      );
    }

    final items = _filteredItems(data.items);
    final selected = items.cast<CryptoMarketSnapshot?>().firstWhere(
          (e) => e?.symbol == cap.selectedCryptoSymbol,
          orElse: () => items.isNotEmpty ? items.first : null,
        );

    final totalOI = data.items.fold<double>(0, (s, e) => s + e.totalOiUsd);
    final totalTakerNet = data.items.fold<double>(0, (s, e) => s + e.okxTakerNetUsd);
    final avgFunding = data.items.isEmpty
        ? 0.0
        : data.items.fold<double>(0, (s, e) => s + e.okxFundingAnnual) / data.items.length;
    final anomalyCount = data.items.where((e) => e.signalTag != 'normal').length;
    final stOv = data.stablecoins;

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
                label: '全网合约总 OI (OKX+HL)',
                value: fmtUSD(totalOI),
                sub: '1H 主动净流入 ${fmtUSD(totalTakerNet, signed: true)}',
                valueColor: t.textPrimary,
              ),
            ),
            SizedBox(
              width: w,
              child: CapitalKpiTile(
                label: '美元稳定币总市值',
                value: fmtUSD(stOv.totalMcapUsd),
                valueColor: capitalFlowColor(stOv.change1dUsd, context),
                sub: '24h ${fmtUSD(stOv.change1dUsd, signed: true)} · 7D ${fmtUSD(stOv.change7dUsd, signed: true)}',
              ),
            ),
            SizedBox(
              width: w,
              child: CapitalKpiTile(
                label: '监控池平均年化费率',
                value: '${avgFunding >= 0 ? '+' : ''}${avgFunding.toStringAsFixed(2)}%',
                valueColor: avgFunding >= 35
                    ? capitalInflowColor(context)
                    : (avgFunding < 0 ? capitalOutflowColor(context) : t.textPrimary),
                sub: '8h 费率均值 ${(avgFunding / (3 * 365)).toStringAsFixed(4)}%',
              ),
            ),
            SizedBox(
              width: w,
              child: CapitalKpiTile(
                label: '异动信号 / 监控币种',
                value: '$anomalyCount / ${data.items.length}',
                valueColor: anomalyCount > 0 ? t.amber : t.textPrimary,
                sub: data.asOf.isNotEmpty ? '更新于 ${data.asOf}' : '直连 OKX · HL · BN',
              ),
            ),
          ],
        );
      },
    );

    final historySource = (selected != null &&
            cap.cryptoDetail?.item.symbol == selected.symbol &&
            cap.cryptoDetail!.history.isNotEmpty)
        ? cap.cryptoDetail!.history
        : data.trend;

    final trendPoints = historySource
        .map((pt) => CapitalChartPoint(
              label: pt.bucketTime.length >= 16 ? pt.bucketTime.substring(11, 16) : pt.bucketTime,
              barValue: _chartMetric == 'funding_price' ? pt.okxFundingAnnual : pt.okxTakerNetUsd,
              lineValue: _chartMetric == 'funding_price' ? pt.spotPriceUsd : pt.totalOiUsd,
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
                  selected != null && cap.cryptoDetail?.item.symbol == selected.symbol
                      ? '${selected.symbol} 资金节奏与合约持仓趋势'
                      : '加密监控池资金与总 OI 趋势',
                  style: TextStyle(
                    fontSize: 13.5,
                    fontWeight: t.wSemiBold,
                    fontVariations: t.varSemiBold,
                    color: t.textPrimary,
                  ),
                ),
              ),
              CapitalSegmentedToggle<String>(
                options: const [
                  ('taker_oi', '净流入 · OI'),
                  ('funding_price', '费率 · 现价'),
                ],
                value: _chartMetric,
                onChanged: (v) => setState(() => _chartMetric = v),
              ),
            ],
          ),
          const SizedBox(height: 10),
          CapitalBarLineChart(
            points: trendPoints,
            valueFormatter: (v, {bool signed = false}) => _chartMetric == 'funding_price'
                ? '${v >= 0 && signed ? '+' : ''}${v.toStringAsFixed(1)}%'
                : fmtUSD(v, signed: signed),
            height: widget.isDesktop ? 165 : 150,
            barLegend: _chartMetric == 'funding_price' ? '年化费率(%)' : '1H 主动净流入(\$)',
            lineLegend: _chartMetric == 'funding_price' ? '参考现价' : '总合约 OI',
          ),
        ],
      ),
    );

    final toolbar = CapitalFilterToolbar(
      searchHint: '筛选币种代码、名称或赛道 (BTC / SOL / HYPE)…',
      onSearchChanged: (v) => setState(() => _query = v),
      activeSort: _sortKey,
      onSortChanged: (v) => setState(() => _sortKey = v),
      sortOptions: const [
        ('total_oi', '合约总 OI'),
        ('taker_net', '主动净流入'),
        ('funding', '费率绝对值'),
        ('spot_vol', '24h 成交额'),
        ('chg_24h', '24h 涨跌'),
      ],
    );

    final stablecoinCard = stOv.topStablecoins.isEmpty ? null : _buildStablecoinCard(context, stOv);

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
                              itemBuilder: (_, i) => _buildCoinCard(
                                context,
                                items[i],
                                selected: selected?.symbol == items[i].symbol,
                                onTap: () => cap.selectCryptoSymbol(items[i].symbol),
                              ),
                            ),
                          ),
                        ),
                      ],
                    ),
                  ),
                  const SizedBox(width: 12),
                  Expanded(
                    flex: 12,
                    child: CapitalScrollFrame(
                      controller: _detailCtrl,
                      child: ListView(
                        controller: _detailCtrl,
                        children: [
                          trendCard,
                          if (selected != null) ...[
                            const SizedBox(height: 10),
                            _buildDetailPane(context, selected, cap),
                          ],
                          if (stablecoinCard != null) ...[
                            const SizedBox(height: 10),
                            stablecoinCard,
                          ],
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

    // Mobile M3 layout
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
          if (stablecoinCard != null) ...[
            const SizedBox(height: 10),
            stablecoinCard,
          ],
          const SizedBox(height: 10),
          toolbar,
          const SizedBox(height: 8),
          for (final item in items) ...[
            _buildCoinCard(
              context,
              item,
              selected: false,
              onTap: () {
                cap.selectCryptoSymbol(item.symbol);
                showCapitalDetailBottomSheet(
                  context: context,
                  title: '${item.symbol} · ${item.name}',
                  subtitle: '现价 ${fmtCryptoPrice(item.spotPriceUsd)} · 总 OI ${fmtUSD(item.totalOiUsd)}',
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

  Widget _buildCoinCard(
    BuildContext context,
    CryptoMarketSnapshot item, {
    required bool selected,
    required VoidCallback onTap,
  }) {
    final t = context.intelTokens;
    final chgColor = capitalFlowColor(item.change24hPct, context);
    final takerColor = capitalFlowColor(item.okxTakerNetUsd, context);
    final hasSignal = item.signalTag != 'normal';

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
                    Text(
                      item.symbol,
                      style: TextStyle(
                        fontSize: 14,
                        fontWeight: t.wSemiBold,
                        fontVariations: t.varSemiBold,
                        color: t.textPrimary,
                      ),
                    ),
                    const SizedBox(width: 6),
                    Flexible(
                      child: Text(
                        item.name,
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: TextStyle(fontSize: 12, color: t.textTertiary),
                      ),
                    ),
                  ],
                ),
              ),
              Text(
                fmtCryptoPrice(item.spotPriceUsd),
                style: TextStyle(
                  fontSize: 13.5,
                  fontWeight: t.wSemiBold,
                  fontVariations: t.varSemiBold,
                  color: t.textPrimary,
                ),
              ),
              const SizedBox(width: 6),
              Text(
                '${item.change24hPct >= 0 ? '+' : ''}${item.change24hPct.toStringAsFixed(2)}%',
                style: TextStyle(
                  fontSize: 12,
                  fontWeight: t.wSemiBold,
                  fontVariations: t.varSemiBold,
                  color: chgColor,
                ),
              ),
            ],
          ),
          const SizedBox(height: 6),
          Wrap(
            spacing: 6,
            runSpacing: 4,
            children: [
              if (item.category.isNotEmpty) CapitalBadge(text: item.category),
              if (hasSignal)
                Builder(builder: (context) {
                  final fg = item.signalTag == 'funding_overheated'
                      ? capitalInflowColor(context)
                      : (item.signalTag == 'funding_negative_squeeze' ? t.amber : t.accent);
                  return CapitalBadge(
                    text: item.signalLabel,
                    fg: fg,
                    bg: fg.withValues(alpha: 0.12),
                  );
                }),
              CapitalBadge(text: '总 OI ${fmtUSD(item.totalOiUsd)}'),
            ],
          ),
          const SizedBox(height: 6),
          Row(
            children: [
              Text(
                'OKX年化 ${item.okxFundingAnnual >= 0 ? '+' : ''}${item.okxFundingAnnual.toStringAsFixed(1)}%',
                style: TextStyle(fontSize: 11.5, color: t.textSecondary),
              ),
              const Spacer(),
              Text(
                '1H净流 ${fmtUSD(item.okxTakerNetUsd, signed: true)}',
                style: TextStyle(
                  fontSize: 11.5,
                  fontWeight: t.wMedium,
                  fontVariations: t.varMedium,
                  color: takerColor,
                ),
              ),
              const SizedBox(width: 10),
              Text(
                '多空比 ${item.okxLongShort > 0 ? item.okxLongShort.toStringAsFixed(2) : '-'}',
                style: TextStyle(fontSize: 11.5, color: t.textTertiary),
              ),
            ],
          ),
        ],
      ),
    );
  }

  Widget _buildDetailPane(
    BuildContext context,
    CryptoMarketSnapshot snap,
    CapitalStore cap,
  ) {
    final t = context.intelTokens;
    final detailItem = cap.cryptoDetail?.item.symbol == snap.symbol ? cap.cryptoDetail!.item : snap;

    return CapitalPanelCard(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Expanded(
                child: Text(
                  '${detailItem.symbol} 多所交叉验证与资金结构',
                  style: TextStyle(
                    fontSize: 13.5,
                    fontWeight: t.wSemiBold,
                    fontVariations: t.varSemiBold,
                    color: t.textPrimary,
                  ),
                ),
              ),
              if (cap.loadingCryptoDetail && cap.selectedCryptoSymbol == snap.symbol)
                SizedBox(
                  width: 14,
                  height: 14,
                  child: CircularProgressIndicator(strokeWidth: 2, color: t.accent),
                ),
            ],
          ),
          const SizedBox(height: 10),
          _metricRow(context, 'OKX 现货价格 / 24h成交额',
              '${fmtCryptoPrice(detailItem.spotPriceUsd)} · ${fmtUSD(detailItem.spotVol24hUsd)}'),
          _metricRow(context, 'Binance Vision 现货 / 24h成交额',
              '${fmtCryptoPrice(detailItem.binancePriceUsd)} · ${fmtUSD(detailItem.binanceVol24hUsd)}'),
          _metricRow(context, 'OKX 永续 OI / 年化资金费率',
              '${fmtUSD(detailItem.okxOiUsd)} · ${detailItem.okxFundingAnnual >= 0 ? '+' : ''}${detailItem.okxFundingAnnual.toStringAsFixed(2)}%'),
          _metricRow(context, 'Hyperliquid DEX OI / 年化费率',
              '${fmtUSD(detailItem.hlOiUsd)} · ${detailItem.hlFundingAnnual >= 0 ? '+' : ''}${detailItem.hlFundingAnnual.toStringAsFixed(2)}%'),
          _metricRow(
            context,
            'OKX 1H 主动买盘 / 卖盘',
            '买 ${fmtUSD(detailItem.okxTakerBuyUsd)} / 卖 ${fmtUSD(detailItem.okxTakerSellUsd)} (净 ${fmtUSD(detailItem.okxTakerNetUsd, signed: true)})',
            valueColor: capitalFlowColor(detailItem.okxTakerNetUsd, context),
          ),
          _metricRow(
            context,
            'OKX 多空账户人数比',
            detailItem.okxLongShort > 0 ? detailItem.okxLongShort.toStringAsFixed(3) : '-',
          ),
        ],
      ),
    );
  }

  Widget _buildStablecoinCard(BuildContext context, CryptoStablecoinOverview ov) {
    final t = context.intelTokens;
    return CapitalPanelCard(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Expanded(
                child: Text(
                  'DeFiLlama 美元稳定币铸造/净流向',
                  style: TextStyle(
                    fontSize: 13.5,
                    fontWeight: t.wSemiBold,
                    fontVariations: t.varSemiBold,
                    color: t.textPrimary,
                  ),
                ),
              ),
              Text(
                '30D ${fmtUSD(ov.change30dUsd, signed: true)}',
                style: TextStyle(
                  fontSize: 12,
                  fontWeight: t.wSemiBold,
                  fontVariations: t.varSemiBold,
                  color: capitalFlowColor(ov.change30dUsd, context),
                ),
              ),
            ],
          ),
          const SizedBox(height: 8),
          for (final c in ov.topStablecoins.take(5))
            Padding(
              padding: const EdgeInsets.symmetric(vertical: 4),
              child: Row(
                children: [
                  SizedBox(
                    width: 64,
                    child: Text(
                      c.symbol,
                      style: TextStyle(
                        fontSize: 12.5,
                        fontWeight: t.wSemiBold,
                        fontVariations: t.varSemiBold,
                        color: t.textPrimary,
                      ),
                    ),
                  ),
                  Expanded(
                    child: Text(
                      '\$${(c.circulatingUsdM / 1000).toStringAsFixed(2)}B (${c.sharePct.toStringAsFixed(1)}%)',
                      style: TextStyle(fontSize: 12, color: t.textSecondary),
                    ),
                  ),
                  Text(
                    '7D ${c.change7dUsdM >= 0 ? '+' : ''}${c.change7dUsdM.toStringAsFixed(0)}M',
                    style: TextStyle(
                      fontSize: 12,
                      fontWeight: t.wMedium,
                      fontVariations: t.varMedium,
                      color: capitalFlowColor(c.change7dUsdM, context),
                    ),
                  ),
                ],
              ),
            ),
        ],
      ),
    );
  }

  Widget _metricRow(BuildContext context, String label, String value, {Color? valueColor}) {
    final t = context.intelTokens;
    return Padding(
      padding: const EdgeInsets.symmetric(vertical: 4),
      child: Row(
        children: [
          Expanded(
            child: Text(
              label,
              style: TextStyle(
                fontSize: 12,
                fontWeight: t.wRegular,
                fontVariations: t.varRegular,
                color: t.textSecondary,
              ),
            ),
          ),
          const SizedBox(width: 8),
          Text(
            value,
            style: TextStyle(
              fontSize: 12.5,
              fontWeight: t.wSemiBold,
              fontVariations: t.varSemiBold,
              color: valueColor ?? t.textPrimary,
            ),
          ),
        ],
      ),
    );
  }
}
