import 'package:flutter/material.dart';

import '../core/quant_models.dart';
import '../design/design_tokens.dart';
import '../design/motion_physics.dart';
import '../desktop/winui_controls.dart';
import '../views/capital_view.dart';

/// Displays orthogonal EV/SG/MM/ST-TP policy state and supports concurrent multi-strategy
/// toggling per market with unified Windows variable-font & Android crisp typography.
class MarketStrategyPanel extends StatefulWidget {
  const MarketStrategyPanel({
    super.key,
    required this.market,
    required this.payload,
    required this.busy,
    required this.isDesktop,
    required this.onToggleStrategy,
  });

  final String market; // ALL | CN | HK | US | CRYPTO
  final QuantStrategiesPayload? payload;
  final bool busy;
  final bool isDesktop;
  final Future<void> Function(String targetMarket, String strategyId, bool enabled) onToggleStrategy;

  @override
  State<MarketStrategyPanel> createState() => _MarketStrategyPanelState();
}

class _MarketStrategyPanelState extends State<MarketStrategyPanel> {
  String _styleFilter = 'ALL'; // ALL | 趋势 | 回调 | 事件 | 区间

  TextStyle _regularStyle(BuildContext context, {double size = 12.5, double height = 1.48, Color? color}) {
    final t = context.intelTokens;
    return TextStyle(
      fontSize: size,
      height: height,
      fontWeight: t.wRegular,
      fontVariations: t.varRegular,
      color: color ?? t.textSecondary,
    );
  }

  TextStyle _semiStyle(BuildContext context, {double size = 13.0, double height = 1.42, Color? color}) {
    final t = context.intelTokens;
    return TextStyle(
      fontSize: size,
      height: height,
      fontWeight: t.wSemiBold,
      fontVariations: t.varSemiBold,
      color: color ?? t.textPrimary,
    );
  }

  bool _matchesStyleFilter(QuantMarketStrategySpec spec) {
    if (_styleFilter == 'ALL') return true;
    final combined = '${spec.style} ${spec.name}';
    return switch (_styleFilter) {
      '趋势' => combined.contains('趋势') || combined.contains('动量') || combined.contains('突破') || combined.contains('跳空'),
      '回调' => combined.contains('回调') || combined.contains('低吸') || combined.contains('均值') || combined.contains('反包'),
      '事件' => combined.contains('催化') || combined.contains('资金') || combined.contains('CCASS') || combined.contains('财报') || combined.contains('费率'),
      '区间' => combined.contains('区间') || combined.contains('网格') || combined.contains('震荡'),
      _ => true,
    };
  }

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
            CapitalBadge(text: '流派: ${spec.style}'),
          ],
        ),
        const SizedBox(height: 12),
        Text(spec.summary, style: _regularStyle(context, size: 13.5, height: 1.55, color: t.textPrimary)),
        const SizedBox(height: 12),
        _guideRow(context, '大盘环境过滤', spec.evRule),
        _guideRow(context, '买入条件', spec.sgRule),
        _guideRow(context, '仓位控制', spec.mmRule),
        _guideRow(context, '止损止盈规则', spec.stTpRule),
        _guideRow(context, '验证状态', spec.validationStatus),
        const SizedBox(height: 10),
        Container(
          width: double.infinity,
          padding: const EdgeInsets.all(12),
          decoration: BoxDecoration(
            color: t.layerBg,
            borderRadius: BorderRadius.circular(8),
            border: Border.all(color: t.borderSubtle),
          ),
          child: Text(
            spec.detailGuide,
            style: _regularStyle(context, size: 12.5, height: 1.6, color: t.textSecondary),
          ),
        ),
      ],
    );

    if (widget.isDesktop) {
      showWinContentDialog<void>(
        context: context,
        title: spec.name,
        maxWidth: 580,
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

    showIntelBottomSheet<void>(
      context: context,
      isScrollControlled: true,
      backgroundColor: t.layerBg,
      shape: const RoundedRectangleBorder(
        borderRadius: BorderRadius.vertical(top: Radius.circular(18)),
      ),
      builder: (ctx) => SafeArea(
        child: DraggableScrollableSheet(
          expand: false,
          initialChildSize: 0.75,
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
                        style: _semiStyle(context, size: 16, color: t.textPrimary),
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
    final baseStyle = DefaultTextStyle.of(context).style.merge(_regularStyle(context, size: 12.8, height: 1.52));
    return Padding(
      padding: const EdgeInsets.only(bottom: 7),
      child: Text.rich(
        TextSpan(
          style: baseStyle,
          children: [
            TextSpan(
              text: '$label：',
              style: _semiStyle(context, size: 12.8, height: 1.52, color: t.textPrimary),
            ),
            TextSpan(text: val),
          ],
        ),
      ),
    );
  }

  String _formatRegimeLabel(String regime) => switch (regime.toUpperCase()) {
        'BULL_TREND' => '上涨趋势',
        'NEUTRAL' => '震荡中性',
        'WEAK_CHOP' => '弱势横盘',
        'HIGH_VOL' => '剧烈波动',
        _ => regime,
      };

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final mkt = widget.market;
    final states = widget.payload?.states ?? const <QuantMarketStrategyState>[];
    final catalog = widget.payload?.catalog ?? const <QuantMarketStrategySpec>[];

    final marketScoped = mkt == 'ALL'
        ? catalog
        : catalog.where((s) => s.markets.contains(mkt)).toList();
    final filteredCatalog = marketScoped.where(_matchesStyleFilter).toList();

    final stateMap = {for (final s in states) s.market: s};
    final activeState = mkt == 'ALL' ? null : stateMap[mkt];
    final activeCountForMarket = mkt == 'ALL'
        ? marketScoped.where((spec) => states.any((st) => st.activeStrategyIds.contains(spec.id))).length
        : (activeState?.activeStrategyIds.length ?? 0);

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
                  mkt == 'ALL'
                      ? '自动交易策略（共 ${catalog.length} 套）'
                      : '$mkt 市场策略（已启用 $activeCountForMarket/${marketScoped.length} 套）',
                  style: _semiStyle(context, size: 13.5, color: t.textPrimary),
                  overflow: TextOverflow.ellipsis,
                ),
              ),
              CapitalBadge(
                text: '已启用 $activeCountForMarket 套',
                bg: activeCountForMarket > 0 ? t.green.withValues(alpha: 0.14) : t.chipBg,
                fg: activeCountForMarket > 0 ? t.green : t.textSecondary,
              ),
            ],
          ),
          const SizedBox(height: 8),
          if (widget.payload?.runner != null) ...[
            _buildRunnerTelemetryStrip(context, mkt, widget.payload!.runner!),
            const SizedBox(height: 8),
          ],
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
                      title: '当前市场状态',
                      detail:
                          '${_formatRegimeLabel(activeState.regime)} · 最多投入 ${(activeState.maxExposurePct * 100).toStringAsFixed(0)}% 资金',
                    ),
                    _orthoChip(
                      context,
                      width: w,
                      title: '过热保护',
                      detail:
                          '拥挤度 ≥${activeState.crowdingStopPct.toStringAsFixed(0)}% 停买 / ≥${activeState.crowdingTrimPct.toStringAsFixed(0)}% 减仓',
                    ),
                  ],
                );
              },
            ),
            const SizedBox(height: 8),
          ],
          LayoutBuilder(
            builder: (context, constraints) {
              final toggle = CapitalSegmentedToggle<String>(
                value: _styleFilter,
                onChanged: (v) => setState(() => _styleFilter = v),
                options: const [
                  ('ALL', '全部类型'),
                  ('趋势', '顺势追涨'),
                  ('回调', '低吸反弹'),
                  ('事件', '消息/资金'),
                  ('区间', '震荡高抛'),
                ],
              );
              if (constraints.maxWidth >= 340) {
                return Align(alignment: Alignment.centerLeft, child: toggle);
              }
              return SingleChildScrollView(
                scrollDirection: Axis.horizontal,
                child: toggle,
              );
            },
          ),
          const SizedBox(height: 10),
          if (filteredCatalog.isEmpty)
            Text(
              marketScoped.isEmpty
                  ? '正在加载策略模板库…（完整文字说明已附于桌面文档《四市场量化策略体系与操作说明.md》）'
                  : '当前分类下暂无策略，可切换「全部类型」查看全部 ${marketScoped.length} 套策略。',
              style: _regularStyle(context, size: 12),
            )
          else
            ...filteredCatalog.map((spec) {
              final targetMkt = mkt == 'ALL'
                  ? (spec.markets.isNotEmpty ? spec.markets.first : 'CN')
                  : mkt;
              final isActive = mkt == 'ALL'
                  ? states.any((st) => st.activeStrategyIds.contains(spec.id))
                  : (activeState?.activeStrategyIds.contains(spec.id) ?? false);
              return Container(
                margin: const EdgeInsets.only(bottom: 8),
                padding: const EdgeInsets.all(10),
                decoration: BoxDecoration(
                  color: t.layerBg,
                  borderRadius: BorderRadius.circular(10),
                  border: Border.all(
                    color: isActive ? t.green.withValues(alpha: 0.45) : t.borderSubtle,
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
                            style: _semiStyle(context, size: 13, color: t.textPrimary),
                          ),
                        ),
                        const SizedBox(width: 6),
                        if (isActive)
                          CapitalBadge(
                            text: '运行中',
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
                        CapitalBadge(text: spec.style),
                        CapitalBadge(text: spec.timeframes),
                      ],
                    ),
                    const SizedBox(height: 6),
                    Text(
                      spec.summary,
                      style: _regularStyle(context, size: 12.2, height: 1.5, color: t.textSecondary),
                    ),
                    const SizedBox(height: 5),
                    Text(
                      '止损止盈：${spec.stTpRule}',
                      style: _regularStyle(context, size: 11.5, height: 1.4, color: t.textTertiary),
                    ),
                    const SizedBox(height: 8),
                    Wrap(
                      spacing: 8,
                      runSpacing: 6,
                      alignment: WrapAlignment.end,
                      children: [
                        if (widget.isDesktop) ...[
                          WinButton(
                            variant: WinButtonVariant.subtle,
                            label: '查看原理',
                            onPressed: () => _showStrategyGuide(context, spec),
                          ),
                          WinButton(
                            variant: isActive ? WinButtonVariant.standard : WinButtonVariant.accent,
                            label: isActive ? '停用' : '启用',
                            onPressed: widget.busy
                                ? null
                                : () => widget.onToggleStrategy(targetMkt, spec.id, !isActive),
                          ),
                        ] else ...[
                          OutlinedButton(
                            onPressed: () => _showStrategyGuide(context, spec),
                            style: OutlinedButton.styleFrom(visualDensity: VisualDensity.compact),
                            child: Text('查看原理', style: _semiStyle(context, size: 12, color: t.accent)),
                          ),
                          FilledButton(
                            onPressed: widget.busy
                                ? null
                                : () => widget.onToggleStrategy(targetMkt, spec.id, !isActive),
                            style: FilledButton.styleFrom(
                              visualDensity: VisualDensity.compact,
                              backgroundColor: isActive ? t.chipBg : t.accent,
                            ),
                            child: Text(
                              isActive ? '停用' : '启用',
                              style: _semiStyle(
                                context,
                                size: 12,
                                color: isActive ? t.textPrimary : Colors.white,
                              ),
                            ),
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

  Widget _buildRunnerTelemetryStrip(
    BuildContext context,
    String mkt,
    QuantRunnerStatus runner,
  ) {
    final t = context.intelTokens;
    final stat = mkt == 'ALL' ? null : runner.byMarket[mkt];
    final lastTs = stat?.lastScanAt ?? runner.lastScanAt;
    String clockText = '等待首轮扫描';
    if (lastTs > 0) {
      final dt = DateTime.fromMillisecondsSinceEpoch(lastTs * 1000).toLocal();
      final hh = dt.hour.toString().padLeft(2, '0');
      final mm = dt.minute.toString().padLeft(2, '0');
      final ss = dt.second.toString().padLeft(2, '0');
      clockText = '$hh:$mm:$ss';
    }
    final scanned = stat?.symbolsScanned ??
        runner.byMarket.values.fold<int>(0, (acc, e) => acc + e.symbolsScanned);
    final hits = stat?.hitsGenerated ??
        runner.byMarket.values.fold<int>(0, (acc, e) => acc + e.hitsGenerated);
    final note = stat?.lastNote ?? '';
    final fg = runner.running ? t.green : t.textSecondary;

    return Container(
      width: double.infinity,
      padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 7),
      decoration: BoxDecoration(
        color: fg.withValues(alpha: 0.08),
        borderRadius: BorderRadius.circular(8),
        border: Border.all(color: fg.withValues(alpha: 0.28)),
      ),
      child: Wrap(
        spacing: 10,
        runSpacing: 4,
        crossAxisAlignment: WrapCrossAlignment.center,
        children: [
          Row(
            mainAxisSize: MainAxisSize.min,
            children: [
              Container(
                width: 6,
                height: 6,
                decoration: BoxDecoration(color: fg, shape: BoxShape.circle),
              ),
              const SizedBox(width: 5),
              Text(
                runner.running ? '策略自动监测中（每 ${runner.intervalSec} 秒检查一次）' : '策略监测待机中',
                style: _semiStyle(context, size: 11.5, color: fg),
              ),
            ],
          ),
          Text('上次检查：$clockText', style: _regularStyle(context, size: 11.5)),
          Text('已监测 $scanned 只标的 · 触发 $hits 次信号', style: _regularStyle(context, size: 11.5)),
          if (note.isNotEmpty)
            Text(note, style: _regularStyle(context, size: 11.0, color: t.textTertiary)),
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
          Text(title, style: _semiStyle(context, size: 11.8, color: t.textPrimary)),
          const SizedBox(height: 2),
          Text(detail, style: _regularStyle(context, size: 11.2, color: t.textSecondary)),
        ],
      ),
    );
  }
}
