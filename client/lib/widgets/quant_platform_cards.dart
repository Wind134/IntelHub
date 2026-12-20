import 'dart:async';
import 'dart:math' as math;

import 'package:flutter/material.dart';

import '../core/quant_models.dart';
import '../design/design_tokens.dart';
import '../design/motion_physics.dart';
import '../desktop/winui_controls.dart';
import '../views/capital_view.dart';
import 'quant_market_workspace_card.dart';

export 'quant_market_workspace_card.dart';

/// Displays four-market isolated freshness state, HA-SafeMode toggle, audit verification & manual reconcile button.
class MarketFreshnessHeaderCard extends StatelessWidget {
  const MarketFreshnessHeaderCard({
    super.key,
    required this.snapshot,
    required this.busy,
    required this.isDesktop,
    required this.onToggleSafeMode,
    required this.onReconcile,
  });

  final QuantPlatformSnapshot snapshot;
  final bool busy;
  final bool isDesktop;
  final ValueChanged<bool> onToggleSafeMode;
  final VoidCallback onReconcile;

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    return CapitalPanelCard(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Icon(Icons.shield_outlined, size: 16, color: t.accent),
              const SizedBox(width: 6),
              Text(
                '四市场实时门控与安全底座',
                style: TextStyle(
                  fontSize: 13.5,
                  fontWeight: t.wSemiBold,
                  fontVariations: t.varSemiBold,
                  color: t.textPrimary,
                ),
              ),
              const Spacer(),
              CapitalBadge(
                text: snapshot.auditValid
                    ? '审计链正常 (${snapshot.auditEntries})'
                    : '审计链待校验',
                bg: snapshot.auditValid ? t.green.withValues(alpha: 0.14) : t.amber.withValues(alpha: 0.14),
                fg: snapshot.auditValid ? t.green : t.amber,
              ),
              const SizedBox(width: 6),
              if (isDesktop)
                WinButton(
                  variant: WinButtonVariant.standard,
                  label: '5分钟对账',
                  onPressed: busy ? null : onReconcile,
                )
              else
                OutlinedButton(
                  onPressed: busy ? null : onReconcile,
                  style: OutlinedButton.styleFrom(
                    visualDensity: VisualDensity.compact,
                    padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 6),
                  ),
                  child: const Text('立即对账', style: TextStyle(fontSize: 12)),
                ),
            ],
          ),
          const SizedBox(height: 10),
          Wrap(
            spacing: 8,
            runSpacing: 6,
            children: snapshot.marketFreshness.map((m) {
              final Color fg;
              final Color bg;
              if (m.status == 'FRESH') {
                fg = t.green;
                bg = t.green.withValues(alpha: 0.14);
              } else if (m.status == 'STALE') {
                fg = t.danger;
                bg = t.danger.withValues(alpha: 0.14);
              } else {
                fg = t.textSecondary;
                bg = t.chipBg;
              }
              return Container(
                padding: const EdgeInsets.symmetric(horizontal: 9, vertical: 4),
                decoration: BoxDecoration(
                  color: bg,
                  borderRadius: BorderRadius.circular(8),
                  border: Border.all(color: fg.withValues(alpha: 0.28)),
                ),
                child: Row(
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    Container(
                      width: 6,
                      height: 6,
                      decoration: BoxDecoration(color: fg, shape: BoxShape.circle),
                    ),
                    const SizedBox(width: 6),
                    Text(
                      '${m.market} · ${m.status}',
                      style: TextStyle(
                        fontSize: 11.5,
                        fontWeight: t.wSemiBold,
                        fontVariations: t.varSemiBold,
                        color: fg,
                      ),
                    ),
                    if (m.lastSymbol.isNotEmpty) ...[
                      const SizedBox(width: 4),
                      Text(
                        '(${_formatMarketAge(m.ageSec, m.status)})',
                        style: TextStyle(fontSize: 11, color: t.textTertiary),
                      ),
                    ],
                  ],
                ),
              );
            }).toList(),
          ),
          if (snapshot.haSafeMode) ...[
            const SizedBox(height: 10),
            Container(
              padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 8),
              decoration: BoxDecoration(
                color: t.amber.withValues(alpha: 0.12),
                borderRadius: BorderRadius.circular(8),
                border: Border.all(color: t.amber.withValues(alpha: 0.35)),
              ),
              child: Row(
                children: [
                  Icon(Icons.warning_amber_rounded, size: 16, color: t.amber),
                  const SizedBox(width: 8),
                  Expanded(
                    child: Text(
                      'HA-SafeMode 已激活：禁止开新仓（仅允许平仓止损）。${snapshot.haSafeModeReason}',
                      style: TextStyle(fontSize: 12, color: t.textPrimary),
                    ),
                  ),
                  TextButton(
                    onPressed: busy ? null : () => onToggleSafeMode(false),
                    child: const Text('核验解除'),
                  ),
                ],
              ),
            ),
          ],
        ],
      ),
    );
  }
}

/// Formats market freshness age so closed markets show readable durations instead of raw seconds.
String _formatMarketAge(int ageSec, String status) {
  final s = ageSec < 0 ? 0 : ageSec;
  if (status.toUpperCase() != 'CLOSED' || s < 60) {
    return '${s}s';
  }
  if (s < 3600) {
    return '${s ~/ 60}m';
  }
  if (s < 86400) {
    final h = s ~/ 3600;
    final m = (s % 3600) ~/ 60;
    return m > 0 ? '${h}h ${m}m' : '${h}h';
  }
  return '休市 ${(s / 86400).toStringAsFixed(1)}d';
}

/// Interactive OrderIntent approval cards with live 1s TTL countdown & slippage protection.
class OrderIntentApprovalSection extends StatefulWidget {
  const OrderIntentApprovalSection({
    super.key,
    required this.intents,
    required this.busy,
    required this.isDesktop,
    required this.onApprove,
    required this.onReject,
    this.paperAutoExecute = true,
    this.symbolNames = const {},
    this.nowUnixProvider,
  });

  final List<QuantOrderIntent> intents;
  final bool busy;
  final bool isDesktop;
  final bool paperAutoExecute;
  final Map<String, String> symbolNames;
  final void Function(QuantOrderIntent intent) onApprove;
  final void Function(QuantOrderIntent intent) onReject;
  final int Function()? nowUnixProvider;

  @override
  State<OrderIntentApprovalSection> createState() => _OrderIntentApprovalSectionState();
}

class _OrderIntentApprovalSectionState extends State<OrderIntentApprovalSection> {
  Timer? _ticker;
  int _nowUnix = DateTime.now().millisecondsSinceEpoch ~/ 1000;

  @override
  void initState() {
    super.initState();
    _syncClock();
    _syncTicker();
  }

  @override
  void didUpdateWidget(covariant OrderIntentApprovalSection oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.intents.isEmpty != widget.intents.isEmpty) {
      _syncClock();
      _syncTicker();
    }
  }

  void _syncTicker() {
    if (widget.intents.isNotEmpty && _ticker == null) {
      _ticker = Timer.periodic(const Duration(seconds: 1), (_) {
        if (mounted) {
          setState(_syncClock);
        }
      });
    } else if (widget.intents.isEmpty && _ticker != null) {
      _ticker?.cancel();
      _ticker = null;
    }
  }

  void _syncClock() {
    _nowUnix = widget.nowUnixProvider?.call() ?? (DateTime.now().millisecondsSinceEpoch ~/ 1000);
  }

  @override
  void dispose() {
    _ticker?.cancel();
    super.dispose();
  }

  String _formatCountdown(int sec) {
    if (sec <= 0) return '已过期';
    final m = (sec ~/ 60).toString().padLeft(2, '0');
    final s = (sec % 60).toString().padLeft(2, '0');
    return '$m:$s';
  }

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    return CapitalPanelCard(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Icon(Icons.fact_check_outlined, size: 16, color: t.accent),
              const SizedBox(width: 6),
              Expanded(
                child: Wrap(
                  spacing: 6,
                  runSpacing: 4,
                  crossAxisAlignment: WrapCrossAlignment.center,
                  children: [
                    Text(
                      '待人工审批交易意图 (5m TTL 滑点护栏)',
                      style: TextStyle(
                        fontSize: 13.5,
                        fontWeight: t.wSemiBold,
                        fontVariations: t.varSemiBold,
                        color: t.textPrimary,
                      ),
                    ),
                    if (widget.paperAutoExecute)
                      CapitalBadge(
                        text: '模拟盘自动执行中',
                        bg: t.green.withValues(alpha: 0.14),
                        fg: t.green,
                      ),
                  ],
                ),
              ),
              const SizedBox(width: 6),
              CapitalBadge(text: '${widget.intents.length} 待审批'),
            ],
          ),
          const SizedBox(height: 10),
          if (widget.intents.isEmpty)
            Text(
              widget.paperAutoExecute
                  ? '当前暂无待人工审批实盘意图。模拟盘（SIMULATE/PAPER）策略信号与硬止损已由引擎自动校验并成交。'
                  : '当前暂无待审批下单意图。所有 AI 候选须经共振确认、ATR 定仓与市场规则检验后才生成 Intent。',
              style: TextStyle(fontSize: 12.5, color: t.textSecondary),
            )
          else
            ...widget.intents.map((it) {
              final remSec = it.expiresAt - _nowUnix;
              final expired = remSec <= 0;
              final sideColor = it.side == 'BUY' ? t.green : t.danger;
              return Container(
                margin: const EdgeInsets.only(bottom: 8),
                padding: const EdgeInsets.all(10),
                decoration: BoxDecoration(
                  color: t.layerBg,
                  borderRadius: BorderRadius.circular(10),
                  border: Border.all(
                    color: expired ? t.danger.withValues(alpha: 0.35) : t.borderSubtle,
                  ),
                ),
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Row(
                      children: [
                        CapitalBadge(
                          text: '${it.side} · ${it.market}',
                          bg: sideColor.withValues(alpha: 0.14),
                          fg: sideColor,
                        ),
                        const SizedBox(width: 6),
                        Expanded(
                          child: Text(
                            '${formatQuantSymbolLabel(it.symbol, widget.symbolNames)} (${it.accountId})',
                            style: TextStyle(
                              fontSize: 13,
                              fontWeight: t.wSemiBold,
                              fontVariations: t.varSemiBold,
                              color: t.textPrimary,
                            ),
                            overflow: TextOverflow.ellipsis,
                          ),
                        ),
                        CapitalBadge(
                          text: expired ? 'TTL 已过期' : '剩余 ${_formatCountdown(remSec)}',
                          bg: (expired ? t.danger : t.amber).withValues(alpha: 0.14),
                          fg: expired ? t.danger : t.amber,
                        ),
                      ],
                    ),
                    const SizedBox(height: 6),
                    Wrap(
                      spacing: 12,
                      runSpacing: 4,
                      children: [
                        Text('数量: ${it.qty}', style: TextStyle(fontSize: 12, color: t.textPrimary)),
                        Text('参考价: ${it.refPrice.toStringAsFixed(2)}', style: TextStyle(fontSize: 12, color: t.textPrimary)),
                        Text('硬止损: ${it.stopLoss.toStringAsFixed(2)}', style: TextStyle(fontSize: 12, color: t.danger)),
                        Text('风险占比: ${it.riskPct.toStringAsFixed(2)}%', style: TextStyle(fontSize: 12, color: t.textSecondary)),
                        Text('滑点上限: ${it.maxSlippagePct.toStringAsFixed(1)}%', style: TextStyle(fontSize: 12, color: t.textSecondary)),
                      ],
                    ),
                    if (it.rationale.isNotEmpty) ...[
                      const SizedBox(height: 4),
                      Text(
                        it.rationale,
                        style: TextStyle(fontSize: 11.5, color: t.textSecondary),
                      ),
                    ],
                    const SizedBox(height: 8),
                    Row(
                      mainAxisAlignment: MainAxisAlignment.end,
                      children: [
                        if (widget.isDesktop) ...[
                          WinButton(
                            variant: WinButtonVariant.subtle,
                            label: '拒绝',
                            onPressed: widget.busy ? null : () => widget.onReject(it),
                          ),
                          const SizedBox(width: 8),
                          WinButton(
                            variant: WinButtonVariant.accent,
                            label: expired ? '已过期' : '批准下单',
                            onPressed: (widget.busy || expired) ? null : () => widget.onApprove(it),
                          ),
                        ] else ...[
                          TextButton(
                            onPressed: widget.busy ? null : () => widget.onReject(it),
                            child: const Text('拒绝'),
                          ),
                          const SizedBox(width: 8),
                          FilledButton(
                            onPressed: (widget.busy || expired) ? null : () => widget.onApprove(it),
                            child: Text(expired ? '已过期' : '批准下单'),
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
}

/// Shows independent multi-currency execution accounts and latest zero-token EOD settlement summary.
class MultiAccountLedgerCard extends StatelessWidget {
  const MultiAccountLedgerCard({
    super.key,
    required this.accounts,
    required this.eodReports,
  });

  final List<QuantAccountInfo> accounts;
  final List<QuantEodReport> eodReports;

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    return CapitalPanelCard(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Icon(Icons.account_balance_wallet_outlined, size: 16, color: t.accent),
              const SizedBox(width: 6),
              Text(
                '分账户多币种影子账本 (${accounts.length})',
                style: TextStyle(
                  fontSize: 13.5,
                  fontWeight: t.wSemiBold,
                  fontVariations: t.varSemiBold,
                  color: t.textPrimary,
                ),
              ),
            ],
          ),
          const SizedBox(height: 10),
          if (accounts.isEmpty)
            Text('暂无初始化账户。', style: TextStyle(fontSize: 12.5, color: t.textSecondary))
          else
            ...accounts.map((acc) {
              return Container(
                margin: const EdgeInsets.only(bottom: 6),
                padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 8),
                decoration: BoxDecoration(
                  color: t.layerBg,
                  borderRadius: BorderRadius.circular(8),
                  border: Border.all(
                    color: acc.reconcileFrozen ? t.danger.withValues(alpha: 0.45) : t.borderSubtle,
                  ),
                ),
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
                                  '${formatQuantAccountTitle(acc)} (${acc.accountId})',
                                  style: TextStyle(
                                    fontSize: 12.5,
                                    fontWeight: t.wSemiBold,
                                    fontVariations: t.varSemiBold,
                                    color: t.textPrimary,
                                  ),
                                  overflow: TextOverflow.ellipsis,
                                ),
                              ),
                              const SizedBox(width: 6),
                              CapitalBadge(text: '${acc.broker.toUpperCase()} · ${acc.trdEnv}'),
                              if (acc.reconcileFrozen) ...[
                                const SizedBox(width: 6),
                                CapitalBadge(
                                  text: '对账冻结',
                                  bg: t.danger.withValues(alpha: 0.14),
                                  fg: t.danger,
                                ),
                              ],
                            ],
                          ),
                          if (acc.reconcileFrozen && acc.frozenReason.isNotEmpty)
                            Text(acc.frozenReason, style: TextStyle(fontSize: 11, color: t.danger)),
                        ],
                      ),
                    ),
                    Column(
                      crossAxisAlignment: CrossAxisAlignment.end,
                      children: [
                        Text(
                          '${acc.equity.toStringAsFixed(2)} ${acc.baseCurrency}',
                          style: TextStyle(
                            fontSize: 13,
                            fontWeight: t.wSemiBold,
                            fontVariations: t.varSemiBold,
                            color: t.textPrimary,
                          ),
                        ),
                        Text(
                          '可用 ${acc.cash.toStringAsFixed(2)}',
                          style: TextStyle(fontSize: 11, color: t.textSecondary),
                        ),
                      ],
                    ),
                  ],
                ),
              );
            }),
          if (eodReports.isNotEmpty) ...[
            const SizedBox(height: 8),
            Text(
              '最新零 Token 日终结算 (${eodReports.first.reportDate})',
              style: TextStyle(
                fontSize: 12,
                fontWeight: t.wSemiBold,
                fontVariations: t.varSemiBold,
                color: t.textSecondary,
              ),
            ),
            const SizedBox(height: 4),
            ...eodReports.take(3).map(
              (rep) => Padding(
                padding: const EdgeInsets.only(bottom: 3),
                child: Text(
                  '[${rep.accountId}] ${rep.summaryText}',
                  style: TextStyle(
                    fontSize: 11.5,
                    color: rep.needsLlmPostmortem ? t.amber : t.textSecondary,
                  ),
                ),
              ),
            ),
          ],
        ],
      ),
    );
  }
}

/// Forward-Only AI信源真实胜率榜 + 不可变冻结多空信号追踪。
class ForwardWinRateCard extends StatelessWidget {
  const ForwardWinRateCard({
    super.key,
    required this.payload,
    required this.selectedHorizon,
    required this.onSelectHorizon,
  });

  final QuantSignalsPayload? payload;
  final int selectedHorizon;
  final ValueChanged<int> onSelectHorizon;

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final board = payload?.leaderboard ?? const <SourceWinRateItem>[];
    final sigs = payload?.signals ?? const <FrozenSignalItem>[];

    return CapitalPanelCard(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Icon(Icons.leaderboard_outlined, size: 16, color: t.accent),
              const SizedBox(width: 6),
              Expanded(
                child: Text(
                  'AI 信源 Forward 真实胜率榜',
                  style: TextStyle(
                    fontSize: 13.5,
                    fontWeight: t.wSemiBold,
                    fontVariations: t.varSemiBold,
                    color: t.textPrimary,
                  ),
                ),
              ),
              CapitalSegmentedToggle<int>(
                value: selectedHorizon,
                onChanged: onSelectHorizon,
                options: const [
                  (1, '1日'),
                  (5, '5日'),
                  (20, '20日'),
                ],
              ),
            ],
          ),
          const SizedBox(height: 10),
          if (board.isEmpty)
            Text(
              '尚无已结算的 Forward 样本（系统只统计冻结后真实时间流逝跑赢基准的概率）。',
              style: TextStyle(fontSize: 12, color: t.textSecondary),
            )
          else
            ...board.map(
              (src) => Container(
                margin: const EdgeInsets.only(bottom: 6),
                padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 7),
                decoration: BoxDecoration(
                  color: t.layerBg,
                  borderRadius: BorderRadius.circular(8),
                  border: Border.all(color: t.borderSubtle),
                ),
                child: Row(
                  children: [
                    Expanded(
                      child: Text(
                        '${src.sourceName} (${src.winCount}/${src.evaluatedCount})',
                        style: TextStyle(fontSize: 12.5, color: t.textPrimary),
                      ),
                    ),
                    Text(
                      '超额 ${src.avgExcessPct >= 0 ? '+' : ''}${src.avgExcessPct.toStringAsFixed(2)}%',
                      style: TextStyle(
                        fontSize: 12,
                        color: src.avgExcessPct >= 0 ? t.green : t.danger,
                      ),
                    ),
                    const SizedBox(width: 10),
                    CapitalBadge(
                      text: '${src.winRatePct.toStringAsFixed(1)}%',
                      bg: (src.winRatePct >= 55 ? t.green : t.amber).withValues(alpha: 0.14),
                      fg: src.winRatePct >= 55 ? t.green : t.amber,
                    ),
                  ],
                ),
              ),
            ),
          if (sigs.isNotEmpty) ...[
            const SizedBox(height: 8),
            Text(
              '最近冻结信号 (${sigs.length})',
              style: TextStyle(
                fontSize: 12,
                fontWeight: t.wSemiBold,
                fontVariations: t.varSemiBold,
                color: t.textSecondary,
              ),
            ),
            const SizedBox(height: 4),
            ...sigs.take(4).map(
              (s) => Padding(
                padding: const EdgeInsets.only(bottom: 4),
                child: Text(
                  '${s.symbol} · ${s.sourceName} · 置信${s.confidence}% · 证伪: ${s.invalidationRule}',
                  style: TextStyle(fontSize: 11.5, color: t.textSecondary),
                  maxLines: 2,
                  overflow: TextOverflow.ellipsis,
                ),
              ),
            ),
          ],
        ],
      ),
    );
  }
}

String formatQuantAccountTitle(QuantAccountInfo acc) => switch (acc.accountId) {
      'cn_shadow' => 'A股影子账本',
      'cn_qmt' => 'A股 QMT 通道',
      'futu_sim' => '富途港美股共享盘',
      'okx_paper' => 'OKX 加密模拟盘',
      _ => acc.accountId,
    };

/// Displays open simulated/live positions with live PnL and one-click close proposal flow.
class QuantPositionsCard extends StatelessWidget {
  const QuantPositionsCard({
    super.key,
    required this.positions,
    required this.busy,
    required this.isDesktop,
    required this.onSelectPosition,
    required this.onProposeClose,
    this.symbolNames = const {},
  });

  final List<QuantPositionInfo> positions;
  final bool busy;
  final bool isDesktop;
  final ValueChanged<QuantPositionInfo> onSelectPosition;
  final Future<void> Function(QuantPositionInfo pos, double sellPrice, double qty) onProposeClose;
  final Map<String, String> symbolNames;

  String _fmtPx(double p) => p < 1 ? p.toStringAsFixed(4) : p.toStringAsFixed(2);

  Future<void> _confirmClose(BuildContext context, QuantPositionInfo p) async {
    final t = context.intelTokens;
    final defaultPx = p.lastPrice > 0 ? p.lastPrice : p.avgCost;
    final initialPxText = _fmtPx(defaultPx);
    final initialQtyText = p.qty.toStringAsFixed(p.market == 'CRYPTO' ? 4 : 0);

    final ({double sellPx, double sellQty})? res;
    if (isDesktop) {
      res = await showIntelDialog<({double sellPx, double sellQty})>(
        context: context,
        isDesktop: true,
        builder: (ctx) => Dialog(
          backgroundColor: t.layerBg,
          surfaceTintColor: Colors.transparent,
          shape: RoundedRectangleBorder(
            borderRadius: BorderRadius.circular(10),
            side: BorderSide(color: t.borderSubtle),
          ),
          child: ConstrainedBox(
            constraints: const BoxConstraints(maxWidth: 380),
            child: Padding(
              padding: const EdgeInsets.fromLTRB(18, 16, 18, 14),
              child: _ClosePositionModal(
                position: p,
                defaultPx: defaultPx,
                initialPxText: initialPxText,
                initialQtyText: initialQtyText,
                isDesktop: true,
              ),
            ),
          ),
        ),
      );
    } else {
      res = await showIntelBottomSheet<({double sellPx, double sellQty})>(
        context: context,
        isScrollControlled: true,
        useSafeArea: true,
        backgroundColor: Colors.transparent,
        builder: (ctx) => Container(
          decoration: BoxDecoration(
            color: t.layerBg,
            borderRadius: BorderRadius.vertical(top: Radius.circular(t.sheetRadius)),
            border: Border(top: BorderSide(color: t.borderSubtle)),
          ),
          child: SingleChildScrollView(
            padding: EdgeInsets.fromLTRB(
              16,
              12,
              16,
              math.max(MediaQuery.viewInsetsOf(ctx).bottom, MediaQuery.paddingOf(ctx).bottom) + 16,
            ),
            child: _ClosePositionModal(
              position: p,
              defaultPx: defaultPx,
              initialPxText: initialPxText,
              initialQtyText: initialQtyText,
              isDesktop: false,
            ),
          ),
        ),
      );
    }
    if (res != null && res.sellPx > 0 && res.sellQty > 0) {
      await onProposeClose(p, res.sellPx, res.sellQty);
    }
  }

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    return CapitalPanelCard(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Icon(Icons.work_outline_rounded, size: 16, color: t.accent),
              const SizedBox(width: 6),
              Expanded(
                child: Text(
                  '当前持仓 (${positions.length})',
                  style: TextStyle(
                    fontSize: 13.5,
                    fontWeight: t.wSemiBold,
                    fontVariations: t.varSemiBold,
                    color: t.textPrimary,
                  ),
                ),
              ),
            ],
          ),
          const SizedBox(height: 8),
          if (positions.isEmpty)
            Text('当前无在手模拟或实盘持仓。', style: TextStyle(fontSize: 12, color: t.textSecondary))
          else
            ...positions.map((p) {
              final pnlColor = p.unrealizedPnl >= 0 ? t.green : t.danger;
              final sign = p.unrealizedPnl >= 0 ? '+' : '';
              return Container(
                margin: const EdgeInsets.only(bottom: 8),
                padding: const EdgeInsets.all(10),
                decoration: BoxDecoration(
                  color: t.surfaceLow,
                  borderRadius: BorderRadius.circular(8),
                  border: Border.all(color: t.borderSubtle),
                ),
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Wrap(
                      spacing: 6,
                      runSpacing: 4,
                      crossAxisAlignment: WrapCrossAlignment.center,
                      children: [
                        InkWell(
                          onTap: () => onSelectPosition(p),
                          child: Text(
                            formatQuantSymbolLabel(p.symbol, symbolNames),
                            style: TextStyle(
                              fontSize: 13,
                              fontWeight: t.wSemiBold,
                              fontVariations: t.varSemiBold,
                              color: t.accent,
                            ),
                          ),
                        ),
                        CapitalBadge(text: p.market),
                        CapitalBadge(text: p.accountId),
                        CapitalBadge(
                          text: '$sign${p.unrealizedPnl.toStringAsFixed(2)} ($sign${p.unrealizedPnlPct.toStringAsFixed(2)}%)',
                          bg: pnlColor.withValues(alpha: 0.14),
                          fg: pnlColor,
                        ),
                      ],
                    ),
                    const SizedBox(height: 6),
                    Wrap(
                      spacing: 12,
                      runSpacing: 4,
                      crossAxisAlignment: WrapCrossAlignment.center,
                      children: [
                        Text('数量 ${p.qty.toStringAsFixed(p.market == 'CRYPTO' ? 4 : 0)}', style: TextStyle(fontSize: 11.5, color: t.textSecondary)),
                        Text('均价 ${_fmtPx(p.avgCost)}', style: TextStyle(fontSize: 11.5, color: t.textSecondary)),
                        Text('现价 ${_fmtPx(p.lastPrice)}', style: TextStyle(fontSize: 11.5, color: t.textPrimary)),
                        Text('市值 ${p.marketValue.toStringAsFixed(2)}', style: TextStyle(fontSize: 11.5, color: t.textSecondary)),
                        if (p.stopLoss > 0)
                          Text('硬止损 ${_fmtPx(p.stopLoss)}', style: TextStyle(fontSize: 11.5, color: t.amber)),
                        if (isDesktop)
                          WinButton(
                            variant: WinButtonVariant.standard,
                            height: 24,
                            label: '发起平仓',
                            onPressed: busy ? null : () => _confirmClose(context, p),
                          )
                        else
                          OutlinedButton(
                            onPressed: busy ? null : () => _confirmClose(context, p),
                            style: OutlinedButton.styleFrom(
                              visualDensity: VisualDensity.compact,
                              padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 4),
                            ),
                            child: const Text('发起平仓', style: TextStyle(fontSize: 11.5)),
                          ),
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
}

/// Displays recent non-PENDING order intents (FILLED / SUBMITTED / REJECTED / EXPIRED).
class _ClosePositionModal extends StatefulWidget {
  const _ClosePositionModal({
    required this.position,
    required this.defaultPx,
    required this.initialPxText,
    required this.initialQtyText,
    required this.isDesktop,
  });

  final QuantPositionInfo position;
  final double defaultPx;
  final String initialPxText;
  final String initialQtyText;
  final bool isDesktop;

  @override
  State<_ClosePositionModal> createState() => _ClosePositionModalState();
}

class _ClosePositionModalState extends State<_ClosePositionModal> {
  late final TextEditingController _pxCtrl;
  late final TextEditingController _qtyCtrl;

  @override
  void initState() {
    super.initState();
    _pxCtrl = TextEditingController(text: widget.initialPxText);
    _qtyCtrl = TextEditingController(text: widget.initialQtyText);
  }

  @override
  void dispose() {
    _pxCtrl.dispose();
    _qtyCtrl.dispose();
    super.dispose();
  }

  void _submit() {
    final sellPx = double.tryParse(_pxCtrl.text.trim()) ?? widget.defaultPx;
    final sellQty = double.tryParse(_qtyCtrl.text.trim()) ?? widget.position.qty;
    Navigator.of(context).pop((sellPx: sellPx, sellQty: sellQty));
  }

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final p = widget.position;
    return Column(
      mainAxisSize: MainAxisSize.min,
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        if (!widget.isDesktop)
          Center(
            child: Container(
              width: 36,
              height: 4,
              margin: const EdgeInsets.only(bottom: 12),
              decoration: BoxDecoration(
                color: t.borderSubtle,
                borderRadius: BorderRadius.circular(2),
              ),
            ),
          ),
        Text(
          '发起平仓提案 · ${p.symbol}',
          style: TextStyle(
            fontSize: 15.5,
            fontWeight: t.wSemiBold,
            fontVariations: t.varSemiBold,
            color: t.textPrimary,
          ),
        ),
        const SizedBox(height: 8),
        Text('账户：${p.accountId} · 当前持仓 ${p.qty}', style: TextStyle(fontSize: 12, color: t.textSecondary)),
        const SizedBox(height: 10),
        TextField(
          controller: _pxCtrl,
          keyboardType: const TextInputType.numberWithOptions(decimal: true),
          decoration: const InputDecoration(isDense: true, labelText: '参考卖出价', border: OutlineInputBorder()),
        ),
        const SizedBox(height: 8),
        TextField(
          controller: _qtyCtrl,
          keyboardType: const TextInputType.numberWithOptions(decimal: true),
          decoration: const InputDecoration(isDense: true, labelText: '卖出数量', border: OutlineInputBorder()),
        ),
        const SizedBox(height: 14),
        Row(
          mainAxisAlignment: MainAxisAlignment.end,
          children: widget.isDesktop
              ? [
                  WinButton(
                    variant: WinButtonVariant.subtle,
                    label: '取消',
                    onPressed: () => Navigator.of(context).pop(),
                  ),
                  const SizedBox(width: 8),
                  WinButton(
                    variant: WinButtonVariant.accent,
                    label: '提交平仓提案',
                    onPressed: _submit,
                  ),
                ]
              : [
                  Expanded(
                    child: OutlinedButton(
                      onPressed: () => Navigator.of(context).pop(),
                      child: const Text('取消'),
                    ),
                  ),
                  const SizedBox(width: 10),
                  Expanded(
                    flex: 2,
                    child: FilledButton(
                      onPressed: _submit,
                      child: const Text('提交平仓提案'),
                    ),
                  ),
                ],
        ),
      ],
    );
  }
}

class QuantRecentOrdersCard extends StatelessWidget {
  const QuantRecentOrdersCard({
    super.key,
    required this.intents,
    this.symbolNames = const {},
  });

  final List<QuantOrderIntent> intents;
  final Map<String, String> symbolNames;

  String _statusLabel(String st) => switch (st.toUpperCase()) {
        'FILLED' => '已成交',
        'PARTIALLY_FILLED' => '部分成交',
        'SUBMITTED' => '已提交',
        'APPROVED' => '已批准',
        'REJECTED' => '已驳回',
        'CANCELLED' || 'CANCELED' => '已撤单',
        'EXPIRED' => '已过期',
        _ => st,
      };

  String _fmtTime(int tsSec) {
    if (tsSec <= 0) return '-';
    final d = DateTime.fromMillisecondsSinceEpoch(tsSec * 1000).toLocal();
    return '${d.month.toString().padLeft(2, '0')}-${d.day.toString().padLeft(2, '0')} '
        '${d.hour.toString().padLeft(2, '0')}:${d.minute.toString().padLeft(2, '0')}';
  }

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    return CapitalPanelCard(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Icon(Icons.receipt_long_outlined, size: 16, color: t.accent),
              const SizedBox(width: 6),
              Text(
                '近期委托与成交记录 (${intents.length})',
                style: TextStyle(
                  fontSize: 13.5,
                  fontWeight: t.wSemiBold,
                  fontVariations: t.varSemiBold,
                  color: t.textPrimary,
                ),
              ),
            ],
          ),
          const SizedBox(height: 8),
          if (intents.isEmpty)
            Text('暂无近期已处理委托记录。', style: TextStyle(fontSize: 12, color: t.textSecondary))
          else
            ...intents.take(15).map((it) {
              final st = it.status.toUpperCase();
              final Color stColor = switch (st) {
                'FILLED' => t.green,
                'SUBMITTED' || 'PARTIALLY_FILLED' || 'APPROVED' => t.accent,
                'REJECTED' => t.danger,
                _ => t.textSecondary,
              };
              final px = it.limitPrice > 0 ? it.limitPrice : it.refPrice;
              return Padding(
                padding: const EdgeInsets.only(bottom: 6),
                child: Container(
                  width: double.infinity,
                  padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 7),
                  decoration: BoxDecoration(
                    color: t.surfaceLow,
                    borderRadius: BorderRadius.circular(7),
                    border: Border.all(color: t.borderSubtle),
                  ),
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Wrap(
                        spacing: 6,
                        runSpacing: 4,
                        crossAxisAlignment: WrapCrossAlignment.center,
                        children: [
                          Text(_fmtTime(it.createdAt), style: TextStyle(fontSize: 11, color: t.textTertiary)),
                          Text(
                            formatQuantSymbolLabel(it.symbol, symbolNames),
                            style: TextStyle(fontSize: 12, fontWeight: t.wSemiBold, color: t.textPrimary),
                          ),
                          CapitalBadge(
                            text: it.side == 'SELL' ? '卖出' : '买入',
                            bg: (it.side == 'SELL' ? t.danger : t.green).withValues(alpha: 0.14),
                            fg: it.side == 'SELL' ? t.danger : t.green,
                          ),
                          Text(
                            '${it.qty.toStringAsFixed(it.market == 'CRYPTO' ? 4 : 0)} @ ${px < 1 ? px.toStringAsFixed(4) : px.toStringAsFixed(2)}',
                            style: TextStyle(fontSize: 11.5, color: t.textSecondary),
                          ),
                          CapitalBadge(
                            text: _statusLabel(st),
                            bg: stColor.withValues(alpha: 0.14),
                            fg: stColor,
                          ),
                        ],
                      ),
                      if (it.rejectReason.isNotEmpty) ...[
                        const SizedBox(height: 3),
                        Text(
                          it.rejectReason,
                          style: TextStyle(fontSize: 11, color: t.danger),
                          maxLines: 2,
                          overflow: TextOverflow.ellipsis,
                        ),
                      ],
                    ],
                  ),
                ),
              );
            }),
        ],
      ),
    );
  }
}

/// Displays 4 clickable market entry tiles in ALL view so CN / HK / US / CRYPTO are immediately visible.
class QuantMarketOverviewStrip extends StatelessWidget {
  const QuantMarketOverviewStrip({
    super.key,
    required this.snapshot,
    required this.onSelectMarket,
  });

  final QuantPlatformSnapshot snapshot;
  final ValueChanged<String> onSelectMarket;

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final freshMap = {for (final f in snapshot.marketFreshness) f.market: f};
    final accMap = {for (final a in snapshot.accounts) a.accountId: a};

    return LayoutBuilder(
      builder: (context, constraints) {
        final cols = constraints.maxWidth >= 780 ? 4 : 2;
        final w = (constraints.maxWidth - (cols - 1) * 8) / cols;
        return Wrap(
          spacing: 8,
          runSpacing: 8,
          children: ['CN', 'HK', 'US', 'CRYPTO'].map((mkt) {
            final meta = quantMarketMetaFor(mkt);
            final fresh = freshMap[mkt];
            final acc = accMap[meta.accountId];
            final status = fresh?.status ?? 'CLOSED';
            final Color stColor = switch (status) {
              'FRESH' => t.green,
              'STALE' => t.danger,
              _ => t.textSecondary,
            };
            return SizedBox(
              width: w,
              child: CapitalPanelCard(
                padding: const EdgeInsets.all(10),
                onTap: () => onSelectMarket(mkt),
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Row(
                      children: [
                        Text(
                          switch (mkt) {
                            'CN' => 'A股工作台',
                            'HK' => '港股工作台',
                            'US' => '美股工作台',
                            _ => '加密工作台',
                          },
                          style: TextStyle(
                            fontSize: 13,
                            fontWeight: t.wSemiBold,
                            fontVariations: t.varSemiBold,
                            color: t.textPrimary,
                          ),
                        ),
                        const Spacer(),
                        CapitalBadge(
                          text: status,
                          bg: stColor.withValues(alpha: 0.14),
                          fg: stColor,
                        ),
                      ],
                    ),
                    const SizedBox(height: 6),
                    Text(
                      acc == null
                          ? '账户 ${meta.accountId}'
                          : '${acc.equity.toStringAsFixed(0)} ${acc.baseCurrency}',
                      style: TextStyle(
                        fontSize: 13.5,
                        fontWeight: t.wSemiBold,
                        fontVariations: t.varSemiBold,
                        color: t.textPrimary,
                      ),
                    ),
                    const SizedBox(height: 2),
                    if (mkt == 'US' && acc != null && acc.baseCurrency == 'HKD')
                      Text(
                        '港美共享购买力 · 约 \$${(acc.equity / 7.80).toStringAsFixed(0)} USD',
                        style: TextStyle(fontSize: 10.5, color: t.textSecondary),
                      ),
                    Text(
                      '点击进入 ${meta.market} 共振与下单 →',
                      style: TextStyle(fontSize: 11, color: t.accent),
                    ),
                  ],
                ),
              ),
            );
          }).toList(),
        );
      },
    );
  }
}
