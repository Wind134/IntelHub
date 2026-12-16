import 'package:flutter/material.dart';

import '../core/capital_models.dart';
import '../design/design_tokens.dart';
import '../state/capital_store.dart';
import 'capital_view.dart';

class CapitalUSTab extends StatefulWidget {
  const CapitalUSTab({
    super.key,
    required this.capital,
    required this.isDesktop,
    required this.onShowToast,
  });

  final CapitalStore capital;
  final bool isDesktop;
  final void Function(String message, {String? actionLabel, VoidCallback? onAction}) onShowToast;

  @override
  State<CapitalUSTab> createState() => _CapitalUSTabState();
}

class _CapitalUSTabState extends State<CapitalUSTab> {
  final ScrollController _leftCtrl = ScrollController();
  final ScrollController _rightCtrl = ScrollController();
  bool _consensusMode = false;
  String _query = '';
  String _actionFilter = 'ALL'; // ALL | NEW | ADD | REDUCE | SOLD_OUT

  @override
  void dispose() {
    _leftCtrl.dispose();
    _rightCtrl.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final cap = widget.capital;
    final data = cap.usData;

    if (cap.loading && data == null) {
      return const Center(child: CircularProgressIndicator(strokeWidth: 2));
    }
    if (data == null || (data.institutions.isEmpty && data.consensus.isEmpty)) {
      return Center(
        child: Padding(
          padding: const EdgeInsets.all(24),
          child: Text('暂无美股 SEC 13F 机构季报数据，请点击右上角「同步」拉取', style: TextStyle(color: t.textSecondary)),
        ),
      );
    }

    final totalAum = data.institutions.fold<double>(0, (s, e) => s + e.totalValueUsd);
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
                label: '跟踪顶级 13F 机构总规模',
                value: fmtUSD(totalAum),
                sub: '已入库 ${data.institutions.length} 家法定 13F 季报',
              ),
            ),
            SizedBox(
              width: w,
              child: CapitalKpiTile(
                label: '机构共识重点标的',
                value: '${data.consensus.length} 只',
                sub: '多机构共同持有或增减仓排行',
              ),
            ),
            SizedBox(
              width: w,
              child: CapitalPanelCard(
                padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 8),
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text('分析视角', style: TextStyle(fontSize: 11.5, color: t.textSecondary)),
                    const SizedBox(height: 6),
                    FittedBox(
                      fit: BoxFit.scaleDown,
                      alignment: Alignment.centerLeft,
                      child: CapitalSegmentedToggle<bool>(
                        options: const [
                          (false, '顶级机构'),
                          (true, '共识重仓'),
                        ],
                        value: _consensusMode,
                        onChanged: (v) => setState(() => _consensusMode = v),
                      ),
                    ),
                  ],
                ),
              ),
            ),
          ],
        );
      },
    );

    if (_consensusMode) {
      return _buildConsensusView(context, data, cap, kpiRow);
    }
    return _buildInstitutionsView(context, data, cap, kpiRow);
  }

  Widget _buildInstitutionsView(
    BuildContext context,
    USOverviewPayload data,
    CapitalStore cap,
    Widget kpiRow,
  ) {
    final t = context.intelTokens;
    final q = _query.trim().toLowerCase();
    final insts = data.institutions
        .where((e) =>
            q.isEmpty ||
            e.institutionName.toLowerCase().contains(q) ||
            e.cik.contains(q) ||
            e.category.toLowerCase().contains(q))
        .toList();

    final selected = insts.cast<US13FFiling?>().firstWhere(
          (e) => e?.cik == cap.selectedUSCIK,
          orElse: () => insts.isNotEmpty ? insts.first : null,
        );

    final toolbar = CapitalFilterToolbar(
      searchHint: '筛选机构名称、风格或 CIK…',
      onSearchChanged: (v) => setState(() => _query = v),
      sortOptions: const [],
      activeSort: '',
      onSortChanged: (_) {},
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
                    flex: 9,
                    child: Column(
                      children: [
                        toolbar,
                        const SizedBox(height: 8),
                        Expanded(
                          child: CapitalScrollFrame(
                            controller: _leftCtrl,
                            child: ListView.separated(
                              controller: _leftCtrl,
                              itemCount: insts.length,
                              separatorBuilder: (_, __) => const SizedBox(height: 6),
                              itemBuilder: (_, i) => _buildInstCard(
                                context,
                                insts[i],
                                selected: selected?.cik == insts[i].cik,
                                onTap: () => cap.selectUSInstitution(insts[i].cik),
                              ),
                            ),
                          ),
                        ),
                      ],
                    ),
                  ),
                  const SizedBox(width: 12),
                  Expanded(
                    flex: 14,
                    child: CapitalScrollFrame(
                      controller: _rightCtrl,
                      child: selected == null
                          ? const SizedBox.shrink()
                          : ListView(
                              controller: _rightCtrl,
                              children: [_buildInstDetail(context, selected, cap)],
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
        controller: _leftCtrl,
        padding: const EdgeInsets.fromLTRB(14, 4, 14, 24),
        children: [
          kpiRow,
          const SizedBox(height: 10),
          toolbar,
          const SizedBox(height: 8),
          for (final inst in insts) ...[
            _buildInstCard(
              context,
              inst,
              selected: false,
              onTap: () {
                cap.selectUSInstitution(inst.cik);
                showCapitalDetailBottomSheet(
                  context: context,
                  title: inst.institutionName,
                  subtitle: '13F 报告期 ${inst.reportDate} · 规模 ${fmtUSD(inst.totalValueUsd)}',
                  bodyBuilder: (_) => ListenableBuilder(
                    listenable: cap,
                    builder: (ctx, __) => _buildInstDetail(ctx, inst, cap),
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

  Widget _buildConsensusView(
    BuildContext context,
    USOverviewPayload data,
    CapitalStore cap,
    Widget kpiRow,
  ) {
    final q = _query.trim().toLowerCase();
    final stocks = data.consensus
        .where((s) =>
            q.isEmpty ||
            s.ticker.toLowerCase().contains(q) ||
            s.issuerName.toLowerCase().contains(q))
        .toList();

    final toolbar = CapitalFilterToolbar(
      searchHint: '筛选美股代码或公司名（如 NVDA、AAPL）…',
      onSearchChanged: (v) => setState(() => _query = v),
      sortOptions: const [],
      activeSort: '',
      onSortChanged: (_) {},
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
                            controller: _leftCtrl,
                            child: ListView.separated(
                              controller: _leftCtrl,
                              itemCount: stocks.length,
                              separatorBuilder: (_, __) => const SizedBox(height: 6),
                              itemBuilder: (_, i) {
                                final s = stocks[i];
                                final key = s.ticker.isNotEmpty ? s.ticker : s.cusip;
                                return _buildConsensusCard(
                                  context,
                                  s,
                                  selected: cap.selectedUSSymbol == key.toUpperCase(),
                                  onTap: () => cap.selectUSStock(key),
                                );
                              },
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
                      controller: _rightCtrl,
                      child: ListView(
                        controller: _rightCtrl,
                        children: [_buildStockReverseLookup(context, cap)],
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

    return ListView(
      controller: _leftCtrl,
      padding: const EdgeInsets.fromLTRB(14, 4, 14, 24),
      children: [
        kpiRow,
        const SizedBox(height: 10),
        toolbar,
        const SizedBox(height: 8),
        for (final s in stocks) ...[
          _buildConsensusCard(
            context,
            s,
            selected: false,
            onTap: () {
              final key = s.ticker.isNotEmpty ? s.ticker : s.cusip;
              cap.selectUSStock(key);
              showCapitalDetailBottomSheet(
                context: context,
                title: '$key · ${s.issuerName}',
                subtitle: '${s.holderCount} 家 13F 机构持有 · 合计 ${fmtUSD(s.totalFilingUsd)}',
                bodyBuilder: (_) => ListenableBuilder(
                  listenable: cap,
                  builder: (ctx, __) => _buildStockReverseLookup(ctx, cap),
                ),
              );
            },
          ),
          const SizedBox(height: 8),
        ],
      ],
    );
  }

  Widget _buildInstCard(
    BuildContext context,
    US13FFiling inst, {
    required bool selected,
    required VoidCallback onTap,
  }) {
    final t = context.intelTokens;
    return CapitalPanelCard(
      selected: selected,
      padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 10),
      onTap: onTap,
      child: Row(
        children: [
          Expanded(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text(
                  inst.institutionName,
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: TextStyle(
                    fontSize: 13.5,
                    fontWeight: t.wSemiBold,
                    fontVariations: t.varSemiBold,
                    color: t.textPrimary,
                  ),
                ),
                const SizedBox(height: 4),
                Wrap(
                  spacing: 6,
                  runSpacing: 4,
                  children: [
                    if (inst.category.isNotEmpty) CapitalBadge(text: inst.category),
                    Text(
                      '报告期 ${inst.reportDate} · ${inst.positionCount} 标的',
                      style: TextStyle(fontSize: 11.5, color: t.textSecondary),
                    ),
                  ],
                ),
              ],
            ),
          ),
          const SizedBox(width: 8),
          Text(
            fmtUSD(inst.totalValueUsd),
            style: TextStyle(
              fontSize: 14,
              fontWeight: t.wSemiBold,
              fontVariations: t.varSemiBold,
              color: t.accent,
            ),
          ),
        ],
      ),
    );
  }

  Widget _buildInstDetail(BuildContext context, US13FFiling inst, CapitalStore cap) {
    final t = context.intelTokens;
    final detail = cap.usInstDetail?.cik == inst.cik ? cap.usInstDetail : null;
    final holdings = (detail?.holdings ?? const <US13FHolding>[])
        .where((h) => _actionFilter == 'ALL' || h.action == _actionFilter)
        .toList();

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
                      inst.institutionName,
                      style: TextStyle(
                        fontSize: 15,
                        fontWeight: t.wSemiBold,
                        fontVariations: t.varSemiBold,
                        color: t.textPrimary,
                      ),
                    ),
                    const SizedBox(height: 2),
                    Text(
                      '法定总市值 ${fmtUSD(inst.totalValueUsd)} · 申报日 ${inst.filingDate} · 期权 ${inst.optionCount}',
                      style: TextStyle(fontSize: 11.5, color: t.textSecondary),
                    ),
                  ],
                ),
              ),
              if (inst.sourceUrl.isNotEmpty)
                IconButton(
                  tooltip: '查看 SEC 原件',
                  icon: Icon(Icons.open_in_new_rounded, size: 18, color: t.accent),
                  onPressed: () => openCapitalSourceLink(context, inst.sourceUrl, widget.onShowToast),
                ),
              if (cap.loadingUSInstDetail)
                const SizedBox(width: 16, height: 16, child: CircularProgressIndicator(strokeWidth: 2)),
            ],
          ),
          const SizedBox(height: 10),
          SingleChildScrollView(
            scrollDirection: Axis.horizontal,
            child: Row(
              children: [
                CapitalSegmentedToggle<String>(
                  options: const [
                    ('ALL', '全部持仓'),
                    ('NEW', '新进'),
                    ('ADD', '加仓'),
                    ('REDUCE', '减仓'),
                    ('SOLD_OUT', '清仓'),
                  ],
                  value: _actionFilter,
                  onChanged: (v) => setState(() => _actionFilter = v),
                ),
                const SizedBox(width: 8),
                CapitalSegmentedToggle<String>(
                  options: const [
                    ('EQUITY', '正股'),
                    ('CALL', 'CALL'),
                    ('PUT', 'PUT'),
                  ],
                  value: cap.selectedUSAssetClass,
                  onChanged: (cls) => cap.selectUSInstitution(inst.cik, assetClass: cls),
                ),
              ],
            ),
          ),
          const SizedBox(height: 10),
          if (holdings.isEmpty)
            Padding(
              padding: const EdgeInsets.symmetric(vertical: 20),
              child: Center(
                child: Text(
                  cap.loadingUSInstDetail ? '正在加载持仓明细…' : '当前筛选条件下无持仓记录',
                  style: TextStyle(fontSize: 12.5, color: t.textTertiary),
                ),
              ),
            )
          else
            for (final h in holdings.take(60))
              Padding(
                padding: const EdgeInsets.symmetric(vertical: 6),
                child: Row(
                  children: [
                    Expanded(
                      child: Column(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          Row(
                            children: [
                              Text(
                                h.ticker.isNotEmpty ? h.ticker : h.cusip,
                                style: TextStyle(
                                  fontSize: 13,
                                  fontWeight: t.wSemiBold,
                                  fontVariations: t.varSemiBold,
                                  color: t.textPrimary,
                                ),
                              ),
                              const SizedBox(width: 6),
                              _actionBadge(context, h.action),
                              const SizedBox(width: 6),
                              Flexible(
                                child: Text(
                                  h.issuerName,
                                  maxLines: 1,
                                  overflow: TextOverflow.ellipsis,
                                  style: TextStyle(fontSize: 11.5, color: t.textSecondary),
                                ),
                              ),
                            ],
                          ),
                          const SizedBox(height: 2),
                          Text(
                            '仓位 ${h.portfolioWtPct.toStringAsFixed(2)}% · 变动 ${h.changePct >= 0 ? '+' : ''}${h.changePct.toStringAsFixed(1)}% · ${fmtSharesStock(h.shares)}',
                            style: TextStyle(fontSize: 11, color: t.textTertiary),
                          ),
                        ],
                      ),
                    ),
                    Column(
                      crossAxisAlignment: CrossAxisAlignment.end,
                      children: [
                        Text(
                          fmtUSD(h.filingValueUsd),
                          style: TextStyle(
                            fontSize: 12.5,
                            fontWeight: t.wSemiBold,
                            fontVariations: t.varSemiBold,
                            color: t.textPrimary,
                          ),
                        ),
                        if (h.estFlowUsd.abs() >= 1000)
                          Text(
                            fmtUSD(h.estFlowUsd, signed: true),
                            style: TextStyle(
                              fontSize: 11,
                              color: capitalFlowColor(h.estFlowUsd, context),
                            ),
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

  Widget _buildConsensusCard(
    BuildContext context,
    USStockConsensus s, {
    required bool selected,
    required VoidCallback onTap,
  }) {
    final t = context.intelTokens;
    return CapitalPanelCard(
      selected: selected,
      padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 10),
      onTap: onTap,
      child: Row(
        children: [
          Expanded(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Row(
                  children: [
                    Text(
                      s.ticker.isNotEmpty ? s.ticker : s.cusip,
                      style: TextStyle(
                        fontSize: 13.5,
                        fontWeight: t.wSemiBold,
                        fontVariations: t.varSemiBold,
                        color: t.textPrimary,
                      ),
                    ),
                    const SizedBox(width: 6),
                    Flexible(
                      child: Text(
                        s.issuerName,
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: TextStyle(fontSize: 12, color: t.textSecondary),
                      ),
                    ),
                  ],
                ),
                const SizedBox(height: 4),
                Wrap(
                  spacing: 6,
                  runSpacing: 4,
                  children: [
                    CapitalBadge(text: '${s.holderCount} 家持有'),
                    CapitalBadge(
                      text: '+${s.addCount} 加仓',
                      bg: capitalInflowColor(context).withValues(alpha: 0.12),
                      fg: capitalInflowColor(context),
                    ),
                    CapitalBadge(
                      text: '-${s.reduceCount} 减仓',
                      bg: capitalOutflowColor(context).withValues(alpha: 0.12),
                      fg: capitalOutflowColor(context),
                    ),
                  ],
                ),
              ],
            ),
          ),
          const SizedBox(width: 8),
          Column(
            crossAxisAlignment: CrossAxisAlignment.end,
            children: [
              Text(
                fmtUSD(s.totalFilingUsd),
                style: TextStyle(
                  fontSize: 13.5,
                  fontWeight: t.wSemiBold,
                  fontVariations: t.varSemiBold,
                  color: t.textPrimary,
                ),
              ),
              Text(
                fmtUSD(s.aggregateFlowUsd, signed: true),
                style: TextStyle(
                  fontSize: 11.5,
                  color: capitalFlowColor(s.aggregateFlowUsd, context),
                ),
              ),
            ],
          ),
        ],
      ),
    );
  }

  Widget _buildStockReverseLookup(BuildContext context, CapitalStore cap) {
    final t = context.intelTokens;
    if (cap.selectedUSSymbol.isEmpty) {
      return CapitalPanelCard(
        child: Padding(
          padding: const EdgeInsets.symmetric(vertical: 28),
          child: Center(
            child: Text('点击左侧任意共识标的，查看 16 家顶级 13F 机构对其操作', style: TextStyle(color: t.textSecondary)),
          ),
        ),
      );
    }

    return CapitalPanelCard(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Expanded(
                child: Text(
                  '${cap.selectedUSSymbol} · 顶级机构持仓反查',
                  style: TextStyle(
                    fontSize: 15,
                    fontWeight: t.wSemiBold,
                    fontVariations: t.varSemiBold,
                    color: t.textPrimary,
                  ),
                ),
              ),
              if (cap.loadingUSStock)
                const SizedBox(width: 16, height: 16, child: CircularProgressIndicator(strokeWidth: 2)),
            ],
          ),
          const SizedBox(height: 10),
          if (cap.usStockHoldings.isEmpty && !cap.loadingUSStock)
            Text('暂无机构持仓明细', style: TextStyle(fontSize: 12.5, color: t.textTertiary))
          else
            for (final h in cap.usStockHoldings)
              Padding(
                padding: const EdgeInsets.symmetric(vertical: 6),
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
                                  h.institutionName,
                                  maxLines: 1,
                                  overflow: TextOverflow.ellipsis,
                                  style: TextStyle(
                                    fontSize: 13,
                                    fontWeight: t.wMedium,
                                    fontVariations: t.varMedium,
                                    color: t.textPrimary,
                                  ),
                                ),
                              ),
                              const SizedBox(width: 6),
                              _actionBadge(context, h.action),
                            ],
                          ),
                          Text(
                            '${h.reportDate} · 仓位 ${h.portfolioWtPct.toStringAsFixed(2)}% · ${fmtSharesStock(h.shares)}',
                            style: TextStyle(fontSize: 11, color: t.textTertiary),
                          ),
                        ],
                      ),
                    ),
                    Column(
                      crossAxisAlignment: CrossAxisAlignment.end,
                      children: [
                        Text(
                          fmtUSD(h.filingValueUsd),
                          style: TextStyle(
                            fontSize: 12.5,
                            fontWeight: t.wSemiBold,
                            fontVariations: t.varSemiBold,
                            color: t.textPrimary,
                          ),
                        ),
                        Text(
                          fmtUSD(h.estFlowUsd, signed: true),
                          style: TextStyle(fontSize: 11, color: capitalFlowColor(h.estFlowUsd, context)),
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

  Widget _actionBadge(BuildContext context, String action) {
    final t = context.intelTokens;
    final (label, bg, fg) = switch (action) {
      'NEW' => ('新进', capitalInflowColor(context).withValues(alpha: 0.14), capitalInflowColor(context)),
      'ADD' => ('加仓', capitalInflowColor(context).withValues(alpha: 0.10), capitalInflowColor(context)),
      'REDUCE' => ('减仓', capitalOutflowColor(context).withValues(alpha: 0.10), capitalOutflowColor(context)),
      'SOLD_OUT' => ('清仓', capitalOutflowColor(context).withValues(alpha: 0.16), capitalOutflowColor(context)),
      _ => ('不变', t.chipBg, t.textSecondary),
    };
    return CapitalBadge(text: label, bg: bg, fg: fg);
  }
}
