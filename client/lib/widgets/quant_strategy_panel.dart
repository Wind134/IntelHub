import 'package:flutter/material.dart';

import '../core/quant_models.dart';
import '../design/design_tokens.dart';
import '../desktop/winui_controls.dart';
import '../views/capital_view.dart';

/// Displays orthogonal EV/SG/MM/ST-TP policy state + market-compatible strategies with rich explanations
/// and responsive Desktop (WinUI Dialog) / Android (Material 3 rounded BottomSheet) UX.
class MarketStrategyPanel extends StatelessWidget {
  const MarketStrategyPanel({
    super.key,
    required this.market,
    required this.payload,
    required this.busy,
    required this.isDesktop,
    required this.onActivateStrategy,
  });

  final String market; // ALL | CN | HK | US | CRYPTO
  final QuantStrategiesPayload? payload;
  final bool busy;
  final bool isDesktop;
  final Future<void> Function(String targetMarket, String strategyId) onActivateStrategy;

  void _showStrategyGuide(BuildContext context, QuantMarketStrategySpec spec) {
    final t = context.intelTokens;
    final body = Column(
      mainAxisSize: MainAxisSize.min,
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Wrap(
          spacing: 6,
          runSpacing: 6,
          children: [
            CapitalBadge(text: '适用市场: ${spec.markets.join(" / ")}'),
            CapitalBadge(text: '风险: ${spec.riskLevel}'),
            CapitalBadge(text: '周期: ${spec.timeframes}'),
          ],
        ),
        const SizedBox(height: 10),
        Text(spec.summary, style: TextStyle(fontSize: 13, color: t.textPrimary)),
        const SizedBox(height: 10),
        _guideRow(context, 'EV 大盘控仓', spec.evRule),
        _guideRow(context, 'SG 入场信号', spec.sgRule),
        _guideRow(context, 'MM 资金护栏', spec.mmRule),
        _guideRow(context, 'ST/TP 退场规则', spec.stTpRule),
        _guideRow(context, '回测/验证状态', spec.validationStatus),
        const SizedBox(height: 10),
        Container(
          width: double.infinity,
          padding: const EdgeInsets.all(10),
          decoration: BoxDecoration(
            color: t.layerBg,
            borderRadius: BorderRadius.circular(8),
            border: Border.all(color: t.borderSubtle),
          ),
          child: Text(
            spec.detailGuide,
            style: TextStyle(fontSize: 12.5, height: 1.5, color: t.textSecondary),
          ),
        ),
      ],
    );

    if (isDesktop) {
      showWinContentDialog<void>(
        context: context,
        title: spec.name,
        maxWidth: 560,
        content: SingleChildScrollView(child: body),
        actions: [
          WinButton(
            variant: WinButtonVariant.accent,
            label: '关闭',
            onPressed: () => Navigator.of(context).pop(),
          ),
        ],
      );
      return;
    }

    showModalBottomSheet<void>(
      context: context,
      isScrollControlled: true,
      backgroundColor: t.layerBg,
      shape: const RoundedRectangleBorder(
        borderRadius: BorderRadius.vertical(top: Radius.circular(18)),
      ),
      builder: (ctx) => SafeArea(
        child: DraggableScrollableSheet(
          expand: false,
          initialChildSize: 0.72,
          minChildSize: 0.45,
          maxChildSize: 0.92,
          builder: (_, ctrl) => Padding(
            padding: const EdgeInsets.fromLTRB(16, 12, 16, 16),
            child: ListView(
              controller: ctrl,
              children: [
                Row(
                  children: [
                    Expanded(
                      child: Text(
                        spec.name,
                        style: TextStyle(
                          fontSize: 16,
                          fontWeight: t.wSemiBold,
                          fontVariations: t.varSemiBold,
                          color: t.textPrimary,
                        ),
                      ),
                    ),
                    IconButton(
                      onPressed: () => Navigator.of(ctx).pop(),
                      icon: const Icon(Icons.close_rounded),
                    ),
                  ],
                ),
                const SizedBox(height: 6),
                body,
              ],
            ),
          ),
        ),
      ),
    );
  }

  Widget _guideRow(BuildContext context, String label, String val) {
    final t = context.intelTokens;
    return Padding(
      padding: const EdgeInsets.only(bottom: 6),
      child: RichText(
        text: TextSpan(
          style: TextStyle(fontSize: 12.5, color: t.textSecondary),
          children: [
            TextSpan(
              text: '$label：',
              style: TextStyle(fontWeight: FontWeight.w600, color: t.textPrimary),
            ),
            TextSpan(text: val),
          ],
        ),
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final states = payload?.states ?? const <QuantMarketStrategyState>[];
    final catalog = payload?.catalog ?? const <QuantMarketStrategySpec>[];

    final filteredCatalog = market == 'ALL'
        ? catalog
        : catalog.where((s) => s.markets.contains(market)).toList();

    final stateMap = {for (final s in states) s.market: s};
    final activeState = market == 'ALL' ? null : stateMap[market];

    return CapitalPanelCard(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Icon(Icons.auto_graph_rounded, size: 16, color: t.accent),
              const SizedBox(width: 6),
              Expanded(
                child: Text(
                  market == 'ALL'
                      ? '四市场正交策略引擎 (hikyuu EV/SG/MM/ST·TP)'
                      : '$market 市场正交策略与参数矩阵',
                  style: TextStyle(
                    fontSize: 13.5,
                    fontWeight: t.wSemiBold,
                    fontVariations: t.varSemiBold,
                    color: t.textPrimary,
                  ),
                  overflow: TextOverflow.ellipsis,
                ),
              ),
              CapitalBadge(text: '${filteredCatalog.length} 套策略'),
            ],
          ),
          const SizedBox(height: 8),
          if (activeState != null) ...[
            LayoutBuilder(
              builder: (context, constraints) {
                final twoCols = constraints.maxWidth >= 420;
                final w = twoCols ? (constraints.maxWidth - 8) / 2 : constraints.maxWidth;
                return Wrap(
                  spacing: 8,
                  runSpacing: 6,
                  children: [
                    _orthoChip(
                      context,
                      width: w,
                      title: 'EV 大盘环境',
                      detail:
                          '${activeState.regime} · 仓位上限 ${(activeState.maxExposurePct * 100).toStringAsFixed(0)}%',
                    ),
                    _orthoChip(
                      context,
                      width: w,
                      title: '拥挤度闸门',
                      detail:
                          '>=${activeState.crowdingStopPct.toStringAsFixed(0)}% 停买 / >=${activeState.crowdingTrimPct.toStringAsFixed(0)}% 减仓',
                    ),
                  ],
                );
              },
            ),
            const SizedBox(height: 10),
          ],
          if (filteredCatalog.isEmpty)
            Text(
              '正在加载策略模板库…（完整文字说明已附于桌面文档《四市场量化策略体系与操作说明.md》）',
              style: TextStyle(fontSize: 12, color: t.textSecondary),
            )
          else
            ...filteredCatalog.map((spec) {
              final targetMkt = market == 'ALL'
                  ? (spec.markets.isNotEmpty ? spec.markets.first : 'CN')
                  : market;
              final isActive = states.any(
                (st) =>
                    st.activeStrategyId == spec.id &&
                    (market == 'ALL' || st.market == market),
              );
              return Container(
                margin: const EdgeInsets.only(bottom: 8),
                padding: const EdgeInsets.all(10),
                decoration: BoxDecoration(
                  color: t.layerBg,
                  borderRadius: BorderRadius.circular(10),
                  border: Border.all(
                    color: isActive ? t.accent.withValues(alpha: 0.5) : t.borderSubtle,
                  ),
                ),
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Row(
                      children: [
                        Expanded(
                          child: Text(
                            spec.name,
                            style: TextStyle(
                              fontSize: 13,
                              fontWeight: t.wSemiBold,
                              fontVariations: t.varSemiBold,
                              color: t.textPrimary,
                            ),
                          ),
                        ),
                        if (isActive)
                          CapitalBadge(
                            text: '当前生效',
                            bg: t.green.withValues(alpha: 0.14),
                            fg: t.green,
                          )
                        else
                          CapitalBadge(text: spec.riskLevel),
                      ],
                    ),
                    const SizedBox(height: 4),
                    Wrap(
                      spacing: 6,
                      runSpacing: 4,
                      children: [
                        CapitalBadge(text: spec.markets.join(' · ')),
                        CapitalBadge(text: spec.timeframes),
                      ],
                    ),
                    const SizedBox(height: 6),
                    Text(
                      spec.summary,
                      style: TextStyle(fontSize: 12, height: 1.45, color: t.textSecondary),
                    ),
                    const SizedBox(height: 6),
                    Text(
                      'ST/TP: ${spec.stTpRule}',
                      style: TextStyle(fontSize: 11.5, color: t.textTertiary),
                    ),
                    const SizedBox(height: 8),
                    Wrap(
                      spacing: 8,
                      runSpacing: 6,
                      alignment: WrapAlignment.end,
                      children: [
                        if (isDesktop) ...[
                          WinButton(
                            variant: WinButtonVariant.subtle,
                            label: '策略详尽说明',
                            onPressed: () => _showStrategyGuide(context, spec),
                          ),
                          WinButton(
                            variant: isActive ? WinButtonVariant.standard : WinButtonVariant.accent,
                            label: isActive ? '已启用' : '启用到 $targetMkt',
                            onPressed: (busy || isActive)
                                ? null
                                : () => onActivateStrategy(targetMkt, spec.id),
                          ),
                        ] else ...[
                          OutlinedButton(
                            onPressed: () => _showStrategyGuide(context, spec),
                            style: OutlinedButton.styleFrom(visualDensity: VisualDensity.compact),
                            child: const Text('查看说明'),
                          ),
                          FilledButton(
                            onPressed: (busy || isActive)
                                ? null
                                : () => onActivateStrategy(targetMkt, spec.id),
                            style: FilledButton.styleFrom(visualDensity: VisualDensity.compact),
                            child: Text(isActive ? '已启用' : '启用($targetMkt)'),
                          ),
                        ],
                      ],
                    ),
                  ],
                ),
              );
            }),
        ],
      ),
    );
  }

  Widget _orthoChip(BuildContext context, {required double width, required String title, required String detail}) {
    final t = context.intelTokens;
    return Container(
      width: width,
      padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 7),
      decoration: BoxDecoration(
        color: t.layerBg,
        borderRadius: BorderRadius.circular(8),
        border: Border.all(color: t.borderSubtle),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(
            title,
            style: TextStyle(
              fontSize: 11.5,
              fontWeight: t.wSemiBold,
              fontVariations: t.varSemiBold,
              color: t.textPrimary,
            ),
          ),
          const SizedBox(height: 2),
          Text(detail, style: TextStyle(fontSize: 11, color: t.textSecondary)),
        ],
      ),
    );
  }
}
