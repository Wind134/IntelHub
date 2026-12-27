import 'package:flutter/material.dart';

import '../core/quant_models.dart';
import '../desktop/winui_controls.dart';
import '../design/design_tokens.dart';
import '../design/motion_physics.dart';
import '../views/capital_view.dart';

/// Displays cross-asset A-share ETF rotation target allocations, forward simulated tracking,
/// actionable rebalance differences, and full 12-ETF trend diagnostics in plain Chinese.
class QuantEtfRotationCard extends StatefulWidget {
  const QuantEtfRotationCard({
    super.key,
    required this.payload,
    required this.selectedStrategyId,
    required this.isDesktop,
    required this.loading,
    required this.rebalancing,
    required this.selectedSymbol,
    required this.onSelectStrategy,
    required this.onSelectSymbol,
    required this.onRefresh,
    required this.onSyncPaper,
  });

  final QuantEtfRotationPayload payload;
  final String selectedStrategyId;
  final bool isDesktop;
  final bool loading;
  final bool rebalancing;
  final String selectedSymbol;
  final ValueChanged<String> onSelectStrategy;
  final ValueChanged<String> onSelectSymbol;
  final VoidCallback onRefresh;
  final ValueChanged<String> onSyncPaper;

  @override
  State<QuantEtfRotationCard> createState() => _QuantEtfRotationCardState();
}

class _QuantEtfRotationCardState extends State<QuantEtfRotationCard> {
  bool _showAssets = false;
  bool _showLogs = false;

  String _fmtCny(double v) {
    final rounded = v.round();
    final neg = rounded < 0;
    final digits = rounded.abs().toString();
    final buf = StringBuffer();
    for (var i = 0; i < digits.length; i++) {
      if (i > 0 && (digits.length - i) % 3 == 0) buf.write(',');
      buf.write(digits[i]);
    }
    return '${neg ? '-' : ''}¥$buf';
  }

  String _fmtSignedPct(double v) {
    final sign = v > 0 ? '+' : '';
    return '$sign${v.toStringAsFixed(2)}%';
  }

  (Color fg, Color bg) _toneColors(IntelDesignTokens t, String tone) {
    switch (tone) {
      case 'defensive':
        return (t.amber, t.amber.withValues(alpha: 0.14));
      case 'mixed':
        return (t.accent, t.accentSoft);
      default:
        return (t.green, t.green.withValues(alpha: 0.14));
    }
  }

  QuantEtfStrategyPlan? _activePlan() {
    final list = widget.payload.strategies;
    if (list.isEmpty) return null;
    for (final s in list) {
      if (s.id == widget.selectedStrategyId) return s;
    }
    return list.first;
  }

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final plan = _activePlan();
    final animDur = MotionPhysics.resolveIn(
      context,
      widget.isDesktop ? MotionPhysics.winuiExpander : MotionPhysics.m3CategorySlide,
    );
    final animCurve = widget.isDesktop ? MotionPhysics.fluentStandard : MotionPhysics.m3Emphasized;
    final barDur = MotionPhysics.resolveIn(
      context,
      widget.isDesktop ? MotionPhysics.winuiSelectorSlide : MotionPhysics.m3CategorySlide,
    );

    final strategyOptions = <(String, String)>[
      for (final s in widget.payload.strategies)
        (
          s.id,
          s.id == 'etf_risk_parity_trend' ? '稳健分散（主推）' : '双动量精选',
        ),
    ];

    return RepaintBoundary(
      child: CapitalPanelCard(
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Row(
              children: [
                Icon(Icons.pie_chart_outline_rounded, size: 16, color: t.accent),
                const SizedBox(width: 6),
                Expanded(
                  child: Text(
                    '跨资产 ETF 配置跟踪',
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
                if (widget.payload.asOfDate.isNotEmpty) ...[
                  const SizedBox(width: 6),
                  CapitalBadge(
                    text: '截至 ${widget.payload.asOfDate}',
                    bg: t.surfaceSubtle,
                    fg: t.textSecondary,
                  ),
                ],
                const SizedBox(width: 6),
                if (widget.isDesktop)
                  WinButton(
                    variant: WinButtonVariant.subtle,
                    label: widget.loading ? '刷新中' : '刷新',
                    onPressed: widget.loading ? null : widget.onRefresh,
                  )
                else
                  IconButton(
                    tooltip: '刷新 ETF 配置',
                    visualDensity: VisualDensity.compact,
                    constraints: const BoxConstraints(minWidth: 32, minHeight: 32),
                    padding: EdgeInsets.zero,
                    onPressed: widget.loading
                        ? null
                        : () {
                            IntelHaptics.light();
                            widget.onRefresh();
                          },
                    icon: widget.loading
                        ? SizedBox(
                            width: 14,
                            height: 14,
                            child: CircularProgressIndicator(strokeWidth: 2, color: t.accent),
                          )
                        : Icon(Icons.refresh_rounded, size: 18, color: t.textSecondary),
                  ),
              ],
            ),
            if (strategyOptions.length > 1) ...[
              const SizedBox(height: 8),
              SingleChildScrollView(
                scrollDirection: Axis.horizontal,
                child: CapitalSegmentedToggle<String>(
                  value: plan?.id ?? widget.selectedStrategyId,
                  onChanged: (id) {
                    if (!widget.isDesktop) IntelHaptics.selection();
                    widget.onSelectStrategy(id);
                  },
                  options: strategyOptions,
                ),
              ),
            ],
            if (plan == null) ...[
              const SizedBox(height: 10),
              Text(
                '正在准备 12 只场内 ETF 日线行情，稍后显示配置方案。',
                style: TextStyle(fontSize: 12, color: t.textSecondary),
              ),
            ] else ...[
              const SizedBox(height: 8),
              _buildStatusAndKpis(t, plan),
              const SizedBox(height: 10),
              for (var i = 0; i < plan.allocations.length; i++) ...[
                if (i > 0) const SizedBox(height: 7),
                _buildAllocationRow(
                  context,
                  t: t,
                  item: plan.allocations[i],
                  selected: plan.allocations[i].symbol.toUpperCase() ==
                      widget.selectedSymbol.toUpperCase(),
                  animDur: barDur,
                  animCurve: animCurve,
                ),
              ],
              if (plan.rebalanceDiffs.isNotEmpty) ...[
                const SizedBox(height: 10),
                _buildRebalanceDiffBanner(t, plan),
              ],
              const SizedBox(height: 10),
              _buildExpandHeader(
                t: t,
                icon: Icons.bar_chart_rounded,
                label: '查看 12 只 ETF 走势强弱',
                expanded: _showAssets,
                onTap: () {
                  if (!widget.isDesktop) IntelHaptics.selection();
                  setState(() => _showAssets = !_showAssets);
                },
              ),
              AnimatedSize(
                duration: animDur,
                curve: animCurve,
                alignment: Alignment.topCenter,
                child: _showAssets ? _buildAssetsTable(t) : const SizedBox.shrink(),
              ),
              if (plan.paper.rebalanceLog.isNotEmpty) ...[
                const SizedBox(height: 6),
                _buildExpandHeader(
                  t: t,
                  icon: Icons.history_rounded,
                  label: '查看模拟调仓记录（${plan.paper.rebalanceLog.length}）',
                  expanded: _showLogs,
                  onTap: () {
                    if (!widget.isDesktop) IntelHaptics.selection();
                    setState(() => _showLogs = !_showLogs);
                  },
                ),
                AnimatedSize(
                  duration: animDur,
                  curve: animCurve,
                  alignment: Alignment.topCenter,
                  child: _showLogs ? _buildLogList(t, plan.paper.rebalanceLog) : const SizedBox.shrink(),
                ),
              ],
            ],
          ],
        ),
      ),
    );
  }

  Widget _buildStatusAndKpis(IntelDesignTokens t, QuantEtfStrategyPlan plan) {
    final (toneFg, toneBg) = _toneColors(t, plan.riskTone);
    final p = plan.paper;
    final retColor = p.totalRetPct > 0
        ? t.green
        : (p.totalRetPct < 0 ? t.danger : t.textPrimary);
    final rhythmText = p.nextRebalInDays == 0
        ? '今日可调仓'
        : '距下次 ${p.nextRebalInDays} 天';

    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Wrap(
          spacing: 8,
          runSpacing: 6,
          crossAxisAlignment: WrapCrossAlignment.center,
          children: [
            CapitalBadge(
              text: plan.statusNote.isNotEmpty ? plan.statusNote : plan.tagline,
              bg: toneBg,
              fg: toneFg,
            ),
            Text(
              '免印花税 · 10 个交易日例行检查',
              style: TextStyle(fontSize: 11, color: t.textSecondary),
            ),
          ],
        ),
        const SizedBox(height: 8),
        LayoutBuilder(
          builder: (context, c) {
            final cols = c.maxWidth >= 320 ? 3 : 1;
            const gap = 6.0;
            final w = cols == 1 ? c.maxWidth : (c.maxWidth - gap * (cols - 1)) / cols;
            return Wrap(
              spacing: gap,
              runSpacing: gap,
              children: [
                _miniKpi(
                  t,
                  width: w,
                  label: '模拟资产',
                  value: _fmtCny(p.currentValue),
                  sub: '累计 ${_fmtSignedPct(p.totalRetPct)}',
                  valueColor: retColor,
                ),
                _miniKpi(
                  t,
                  width: w,
                  label: '模拟最大回撤',
                  value: '${p.maxDdPct.toStringAsFixed(2)}%',
                  sub: '已调仓 ${p.rebalCount} 次',
                ),
                _miniKpi(
                  t,
                  width: w,
                  label: '调仓节奏',
                  value: rhythmText,
                  sub: p.startedDate.isNotEmpty ? '自 ${p.startedDate}' : '待初始化',
                ),
              ],
            );
          },
        ),
      ],
    );
  }

  Widget _miniKpi(
    IntelDesignTokens t, {
    required double width,
    required String label,
    required String value,
    required String sub,
    Color? valueColor,
  }) {
    return Container(
      width: width,
      padding: const EdgeInsets.symmetric(horizontal: 9, vertical: 7),
      decoration: BoxDecoration(
        color: t.surfaceSubtle,
        borderRadius: BorderRadius.circular(widget.isDesktop ? 8 : 10),
        border: Border.all(color: t.borderSubtle, width: 0.7),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(
            label,
            maxLines: 1,
            overflow: TextOverflow.ellipsis,
            style: TextStyle(fontSize: 10.5, color: t.textSecondary),
          ),
          const SizedBox(height: 2),
          Text(
            value,
            maxLines: 1,
            overflow: TextOverflow.ellipsis,
            style: TextStyle(
              fontSize: 12.5,
              fontWeight: t.wSemiBold,
              fontVariations: t.varSemiBold,
              color: valueColor ?? t.textPrimary,
            ),
          ),
          const SizedBox(height: 1),
          Text(
            sub,
            maxLines: 1,
            overflow: TextOverflow.ellipsis,
            style: TextStyle(fontSize: 10.5, color: t.textSecondary),
          ),
        ],
      ),
    );
  }

  Widget _buildAllocationRow(
    BuildContext context, {
    required IntelDesignTokens t,
    required QuantEtfAllocationItem item,
    required bool selected,
    required Duration animDur,
    required Curve animCurve,
  }) {
    final radius = BorderRadius.circular(widget.isDesktop ? 8 : 12);
    final weightFactor = (item.targetWeightPct / 100.0).clamp(0.0, 1.0);
    final retColor = item.ret20dPct > 0
        ? t.green
        : (item.ret20dPct < 0 ? t.danger : t.textSecondary);
    final tagText = item.isBond
        ? '国债避险'
        : (item.aboveMa60 ? '趋势向上' : '趋势偏弱');
    final tagFg = item.isBond
        ? t.accent
        : (item.aboveMa60 ? t.green : t.amber);
    final tagBg = item.isBond
        ? t.accentSoft
        : (item.aboveMa60 ? t.green.withValues(alpha: 0.14) : t.amber.withValues(alpha: 0.14));
    final barColor = item.isBond ? t.accent : t.green;

    return Material(
      color: Colors.transparent,
      child: InkWell(
        borderRadius: radius,
        onTap: () {
          if (!widget.isDesktop) IntelHaptics.selection();
          widget.onSelectSymbol(item.symbol);
        },
        child: AnimatedContainer(
          duration: animDur,
          curve: animCurve,
          padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 8),
          decoration: BoxDecoration(
            color: selected ? t.accentSoft.withValues(alpha: 0.4) : t.surfaceSubtle,
            borderRadius: radius,
            border: Border.all(
              color: selected ? t.accent.withValues(alpha: 0.55) : t.borderSubtle,
              width: selected ? 1.2 : 0.7,
            ),
          ),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Row(
                children: [
                  Expanded(
                    child: Wrap(
                      spacing: 6,
                      runSpacing: 4,
                      crossAxisAlignment: WrapCrossAlignment.center,
                      children: [
                        Text(
                          item.name,
                          style: TextStyle(
                            fontSize: 12.5,
                            fontWeight: t.wSemiBold,
                            fontVariations: t.varSemiBold,
                            color: t.textPrimary,
                          ),
                        ),
                        if (item.category.isNotEmpty)
                          CapitalBadge(
                            text: item.category,
                            bg: t.layerBg,
                            fg: t.textSecondary,
                          ),
                        CapitalBadge(text: tagText, bg: tagBg, fg: tagFg),
                      ],
                    ),
                  ),
                  const SizedBox(width: 8),
                  Text(
                    '${item.targetWeightPct.toStringAsFixed(1)}%',
                    style: TextStyle(
                      fontSize: 13,
                      fontWeight: t.wSemiBold,
                      fontVariations: t.varSemiBold,
                      color: t.textPrimary,
                    ),
                  ),
                ],
              ),
              const SizedBox(height: 6),
              ClipRRect(
                borderRadius: BorderRadius.circular(4),
                child: Container(
                  height: 6,
                  width: double.infinity,
                  color: t.borderSubtle.withValues(alpha: 0.5),
                  alignment: Alignment.centerLeft,
                  child: AnimatedFractionallySizedBox(
                    duration: animDur,
                    curve: animCurve,
                    widthFactor: weightFactor,
                    child: Container(
                      decoration: BoxDecoration(
                        color: barColor,
                        borderRadius: BorderRadius.circular(4),
                      ),
                    ),
                  ),
                ),
              ),
              const SizedBox(height: 5),
              Wrap(
                spacing: 10,
                runSpacing: 2,
                children: [
                  Text(
                    '近 20 日 ${_fmtSignedPct(item.ret20dPct)}',
                    style: TextStyle(fontSize: 11, color: retColor),
                  ),
                  Text(
                    '当前模拟 ${item.currentWeightPct.toStringAsFixed(1)}%',
                    style: TextStyle(fontSize: 11, color: t.textSecondary),
                  ),
                ],
              ),
            ],
          ),
        ),
      ),
    );
  }

  Widget _buildRebalanceDiffBanner(IntelDesignTokens t, QuantEtfStrategyPlan plan) {
    final radius = BorderRadius.circular(widget.isDesktop ? 8 : 12);
    return Container(
      width: double.infinity,
      padding: const EdgeInsets.all(10),
      decoration: BoxDecoration(
        color: t.amber.withValues(alpha: 0.10),
        borderRadius: radius,
        border: Border.all(color: t.amber.withValues(alpha: 0.35), width: 0.8),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Icon(Icons.swap_horiz_rounded, size: 15, color: t.amber),
              const SizedBox(width: 5),
              Expanded(
                child: Text(
                  '最新目标与模拟持仓有 ${plan.rebalanceDiffs.length} 项变化',
                  style: TextStyle(
                    fontSize: 12,
                    fontWeight: t.wSemiBold,
                    fontVariations: t.varSemiBold,
                    color: t.textPrimary,
                  ),
                ),
              ),
            ],
          ),
          const SizedBox(height: 6),
          Wrap(
            spacing: 6,
            runSpacing: 4,
            children: [
              for (final d in plan.rebalanceDiffs)
                CapitalBadge(
                  text: '${d.actionLabel} ${d.name} ${d.fromPct.toStringAsFixed(0)}%→${d.toPct.toStringAsFixed(0)}%',
                  bg: t.layerBg,
                  fg: d.deltaPct >= 0 ? t.green : t.danger,
                ),
            ],
          ),
          const SizedBox(height: 8),
          Align(
            alignment: Alignment.centerRight,
            child: widget.isDesktop
                ? WinButton(
                    variant: WinButtonVariant.standard,
                    label: widget.rebalancing ? '同步中…' : '立即同步模拟持仓',
                    onPressed: widget.rebalancing ? null : () => widget.onSyncPaper(plan.id),
                  )
                : OutlinedButton(
                    onPressed: widget.rebalancing
                        ? null
                        : () {
                            IntelHaptics.medium();
                            widget.onSyncPaper(plan.id);
                          },
                    child: Text(widget.rebalancing ? '同步中…' : '立即同步模拟持仓'),
                  ),
          ),
        ],
      ),
    );
  }

  Widget _buildExpandHeader({
    required IntelDesignTokens t,
    required IconData icon,
    required String label,
    required bool expanded,
    required VoidCallback onTap,
  }) {
    return InkWell(
      borderRadius: BorderRadius.circular(widget.isDesktop ? 6 : 10),
      onTap: onTap,
      child: Padding(
        padding: const EdgeInsets.symmetric(horizontal: 4, vertical: 6),
        child: Row(
          children: [
            Icon(icon, size: 15, color: t.textSecondary),
            const SizedBox(width: 6),
            Expanded(
              child: Text(
                label,
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
                style: TextStyle(
                  fontSize: 12,
                  fontWeight: t.wMedium,
                  fontVariations: t.varMedium,
                  color: t.textSecondary,
                ),
              ),
            ),
            Icon(
              expanded ? Icons.expand_less_rounded : Icons.expand_more_rounded,
              size: 18,
              color: t.textSecondary,
            ),
          ],
        ),
      ),
    );
  }

  Widget _buildAssetsTable(IntelDesignTokens t) {
    final assets = widget.payload.assets;
    if (assets.isEmpty) {
      return Padding(
        padding: const EdgeInsets.symmetric(vertical: 8),
        child: Text('暂无行情列表', style: TextStyle(fontSize: 11.5, color: t.textSecondary)),
      );
    }
    return Padding(
      padding: const EdgeInsets.only(top: 4, bottom: 4),
      child: Column(
        children: [
          for (final a in assets)
            InkWell(
              borderRadius: BorderRadius.circular(6),
              onTap: () {
                if (!widget.isDesktop) IntelHaptics.selection();
                widget.onSelectSymbol(a.symbol);
              },
              child: Container(
                padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 6),
                decoration: BoxDecoration(
                  border: Border(bottom: BorderSide(color: t.borderSubtle.withValues(alpha: 0.45), width: 0.6)),
                ),
                child: Row(
                  children: [
                    Expanded(
                      child: Column(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          Text(
                            a.name,
                            maxLines: 1,
                            overflow: TextOverflow.ellipsis,
                            style: TextStyle(
                              fontSize: 12,
                              fontWeight: t.wMedium,
                              fontVariations: t.varMedium,
                              color: t.textPrimary,
                            ),
                          ),
                          Text(
                            '${a.category} · 波动 ${a.vol20dPct.toStringAsFixed(1)}%',
                            maxLines: 1,
                            overflow: TextOverflow.ellipsis,
                            style: TextStyle(fontSize: 10.5, color: t.textSecondary),
                          ),
                        ],
                      ),
                    ),
                    const SizedBox(width: 6),
                    Text(
                      _fmtSignedPct(a.ret20dPct),
                      style: TextStyle(
                        fontSize: 11.5,
                        fontWeight: t.wMedium,
                        fontVariations: t.varMedium,
                        color: a.ret20dPct > 0 ? t.green : (a.ret20dPct < 0 ? t.danger : t.textSecondary),
                      ),
                    ),
                    const SizedBox(width: 6),
                    CapitalBadge(
                      text: a.isBond ? '避险' : (a.aboveMa60 ? '偏强' : '偏弱'),
                      bg: a.isBond
                          ? t.accentSoft
                          : (a.aboveMa60 ? t.green.withValues(alpha: 0.14) : t.surfaceSubtle),
                      fg: a.isBond ? t.accent : (a.aboveMa60 ? t.green : t.textSecondary),
                    ),
                  ],
                ),
              ),
            ),
        ],
      ),
    );
  }

  Widget _buildLogList(IntelDesignTokens t, List<QuantEtfRebalanceLog> logs) {
    return Padding(
      padding: const EdgeInsets.only(top: 4),
      child: Column(
        children: [
          for (final entry in logs.take(8))
            Container(
              width: double.infinity,
              padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 6),
              decoration: BoxDecoration(
                border: Border(bottom: BorderSide(color: t.borderSubtle.withValues(alpha: 0.45), width: 0.6)),
              ),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Row(
                    children: [
                      Text(
                        entry.date,
                        style: TextStyle(
                          fontSize: 11,
                          fontWeight: t.wSemiBold,
                          fontVariations: t.varSemiBold,
                          color: t.textPrimary,
                        ),
                      ),
                      const Spacer(),
                      Text(
                        '换手 ${entry.turnoverPct.toStringAsFixed(1)}% · 费率 ${entry.feePct.toStringAsFixed(3)}%',
                        style: TextStyle(fontSize: 10.5, color: t.textSecondary),
                      ),
                    ],
                  ),
                  const SizedBox(height: 2),
                  Text(
                    entry.summary,
                    style: TextStyle(fontSize: 11.5, color: t.textSecondary, height: 1.3),
                  ),
                ],
              ),
            ),
        ],
      ),
    );
  }
}
