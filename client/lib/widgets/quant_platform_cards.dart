import 'dart:async';

import 'package:flutter/material.dart';

import '../core/quant_models.dart';
import '../design/design_tokens.dart';
import '../desktop/winui_controls.dart';
import '../views/capital_view.dart';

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
                        '(${m.ageSec}s)',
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

/// Interactive OrderIntent approval cards with live 1s TTL countdown & slippage protection.
class OrderIntentApprovalSection extends StatefulWidget {
  const OrderIntentApprovalSection({
    super.key,
    required this.intents,
    required this.busy,
    required this.isDesktop,
    required this.onApprove,
    required this.onReject,
    this.nowUnixProvider,
  });

  final List<QuantOrderIntent> intents;
  final bool busy;
  final bool isDesktop;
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
    _ticker = Timer.periodic(const Duration(seconds: 1), (_) {
      if (mounted) {
        setState(_syncClock);
      }
    });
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
              Text(
                '待人工审批交易意图 (5m TTL 滑点护栏)',
                style: TextStyle(
                  fontSize: 13.5,
                  fontWeight: t.wSemiBold,
                  fontVariations: t.varSemiBold,
                  color: t.textPrimary,
                ),
              ),
              const Spacer(),
              CapitalBadge(text: '${widget.intents.length} 待审批'),
            ],
          ),
          const SizedBox(height: 10),
          if (widget.intents.isEmpty)
            Text(
              '当前暂无待审批下单意图。所有 AI 候选须经共振确认、ATR 定仓与市场规则检验后才生成 Intent。',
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
                            '${it.symbol} (${it.accountId})',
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
      'futu_sim' => '富途港美股共享盘',
      'okx_paper' => 'OKX 加密模拟盘',
      _ => acc.accountId,
    };

class _MarketMeta {
  const _MarketMeta({
    required this.market,
    required this.label,
    required this.accountId,
    required this.guardrailSummary,
    required this.presets,
    required this.defaultRefPrice,
    required this.defaultStopLoss,
  });

  final String market;
  final String label;
  final String accountId;
  final String guardrailSummary;
  final List<String> presets;
  final double defaultRefPrice;
  final double defaultStopLoss;
}

_MarketMeta _metaForMarket(String market) => switch (market.toUpperCase()) {
      'CN' => const _MarketMeta(
          market: 'CN',
          label: 'A 股量化 (CN-Edge + 影子账本)',
          accountId: 'cn_shadow',
          guardrailSummary: '硬护栏：T+1 当日禁卖 · ±10%/20% 涨跌停拦截 · 100股整手 · 单笔止损<=1% · 90s新鲜度',
          presets: ['CN:600519.SH', 'CN:300750.SZ', 'CN:510300.SH'],
          defaultRefPrice: 1520.0,
          defaultStopLoss: 1495.0,
        ),
      'HK' => const _MarketMeta(
          market: 'HK',
          label: '港股量化 (富途 OpenD 模拟/实盘)',
          accountId: 'futu_sim',
          guardrailSummary: '硬护栏：真实 LotSize 整手取整(单手超1%弃单) · 0.1%印花税 · 300订阅+1m冷却池 · 90s新鲜度',
          presets: ['HK:00700.HK', 'HK:09988.HK', 'HK:03690.HK'],
          defaultRefPrice: 400.0,
          defaultStopLoss: 392.0,
        ),
      'US' => const _MarketMeta(
          market: 'US',
          label: '美股量化 (富途共享购买力 + PDT 护栏)',
          accountId: 'futu_sim',
          guardrailSummary: '硬护栏：净值<\$25k限制5日<=3次T+0(预留硬止损) · 美东DST日历 · 港美股折算校验 · 90s新鲜度',
          presets: ['US:AAPL.US', 'US:NVDA.US', 'US:SPY.US'],
          defaultRefPrice: 192.5,
          defaultStopLoss: 186.5,
        ),
      _ => const _MarketMeta(
          market: 'CRYPTO',
          label: '加密货币 (OKX Paper + Freqtrade)',
          accountId: 'okx_paper',
          guardrailSummary: '硬护栏：24×7全天候 30s 新鲜度 · 10bps双边费用 · 单笔风险<=1% · 1%滑点熔断',
          presets: ['CRYPTO:SOLUSDT', 'CRYPTO:BTCUSDT', 'CRYPTO:ETHUSDT'],
          defaultRefPrice: 151.0,
          defaultStopLoss: 146.0,
        ),
    };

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
            final meta = _metaForMarket(mkt);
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

/// Interactive single-market workbench: multi-timeframe resonance scanner + fenced OrderIntent proposal.
class QuantMarketWorkspaceCard extends StatefulWidget {
  const QuantMarketWorkspaceCard({
    super.key,
    required this.market,
    required this.isDesktop,
    required this.busy,
    required this.loadingResonance,
    required this.resonance,
    required this.onScanResonance,
    required this.onProposeIntent,
    this.onSelectSymbol,
  });

  final String market;
  final bool isDesktop;
  final bool busy;
  final bool loadingResonance;
  final QuantResonanceReport? resonance;
  final Future<QuantResonanceReport> Function(String symbol) onScanResonance;
  final Future<void> Function({
    required String accountId,
    required String symbol,
    required String side,
    required double refPrice,
    required double stopLoss,
    String rationale,
  }) onProposeIntent;
  final ValueChanged<String>? onSelectSymbol;

  @override
  State<QuantMarketWorkspaceCard> createState() => _QuantMarketWorkspaceCardState();
}

class _QuantMarketWorkspaceCardState extends State<QuantMarketWorkspaceCard> {
  late TextEditingController _symbolCtrl;
  late TextEditingController _priceCtrl;
  late TextEditingController _stopCtrl;

  @override
  void initState() {
    super.initState();
    _symbolCtrl = TextEditingController();
    _priceCtrl = TextEditingController();
    _stopCtrl = TextEditingController();
    _applyMarketDefaults(widget.market);
  }

  @override
  void didUpdateWidget(covariant QuantMarketWorkspaceCard oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.market != widget.market) {
      _applyMarketDefaults(widget.market);
    }
  }

  void _applyMarketDefaults(String mkt) {
    final meta = _metaForMarket(mkt);
    _symbolCtrl.text = meta.presets.first;
    _priceCtrl.text = meta.defaultRefPrice.toStringAsFixed(2);
    _stopCtrl.text = meta.defaultStopLoss.toStringAsFixed(2);
  }

  @override
  void dispose() {
    _symbolCtrl.dispose();
    _priceCtrl.dispose();
    _stopCtrl.dispose();
    super.dispose();
  }

  Future<void> _scan() async {
    final sym = _symbolCtrl.text.trim();
    if (sym.isEmpty) return;
    final rep = await widget.onScanResonance(sym);
    if (!mounted) return;
    if (rep.latestClose > 0) {
      _priceCtrl.text = rep.latestClose.toStringAsFixed(2);
      if (rep.suggestedStopLoss > 0) {
        _stopCtrl.text = rep.suggestedStopLoss.toStringAsFixed(2);
      }
    }
  }

  Future<void> _propose() async {
    final meta = _metaForMarket(widget.market);
    final sym = _symbolCtrl.text.trim();
    final ref = double.tryParse(_priceCtrl.text.trim()) ?? 0;
    final stop = double.tryParse(_stopCtrl.text.trim()) ?? 0;
    if (sym.isEmpty || ref <= 0) return;
    await widget.onProposeIntent(
      accountId: meta.accountId,
      symbol: sym,
      side: 'BUY',
      refPrice: ref,
      stopLoss: stop,
      rationale: '${meta.market}工作台发起风控校验提案 (${_symbolCtrl.text.trim()})',
    );
  }

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final meta = _metaForMarket(widget.market);
    final rep = widget.resonance != null && widget.resonance!.market == meta.market
        ? widget.resonance
        : null;

    return CapitalPanelCard(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Icon(Icons.candlestick_chart_outlined, size: 16, color: t.accent),
              const SizedBox(width: 6),
              Expanded(
                child: Text(
                  meta.label,
                  style: TextStyle(
                    fontSize: 13.5,
                    fontWeight: t.wSemiBold,
                    fontVariations: t.varSemiBold,
                    color: t.textPrimary,
                  ),
                ),
              ),
              CapitalBadge(text: '账户: ${meta.accountId}'),
            ],
          ),
          const SizedBox(height: 6),
          Text(
            meta.guardrailSummary,
            style: TextStyle(fontSize: 11.5, color: t.textSecondary),
          ),
          const SizedBox(height: 10),
          Wrap(
            spacing: 6,
            runSpacing: 6,
            children: meta.presets.map((sym) {
              final active = _symbolCtrl.text.trim().toUpperCase() == sym;
              return ChoiceChip(
                label: Text(
                  sym,
                  style: TextStyle(
                    fontSize: 11.5,
                    fontWeight: active ? t.wSemiBold : t.wRegular,
                    fontVariations: active ? t.varSemiBold : t.varRegular,
                    color: t.textPrimary,
                  ),
                ),
                selected: active,
                onSelected: (_) {
                  setState(() {
                    _symbolCtrl.text = sym;
                  });
                  widget.onSelectSymbol?.call(sym);
                },
                visualDensity: VisualDensity.compact,
              );
            }).toList(),
          ),
          const SizedBox(height: 10),
          LayoutBuilder(
            builder: (context, constraints) {
              final narrow = constraints.maxWidth < 400;
              final symW = narrow ? constraints.maxWidth : 150.0;
              final numW = narrow ? (constraints.maxWidth - 8) / 2 : 96.0;
              return Wrap(
                spacing: 8,
                runSpacing: 8,
                crossAxisAlignment: WrapCrossAlignment.center,
                children: [
                  SizedBox(
                    width: symW,
                    child: TextField(
                      controller: _symbolCtrl,
                      onSubmitted: (v) => widget.onSelectSymbol?.call(v),
                      decoration: const InputDecoration(
                        isDense: true,
                        labelText: '标准标的',
                        border: OutlineInputBorder(),
                      ),
                      style: TextStyle(
                        fontSize: 12.5,
                        fontWeight: t.wRegular,
                        fontVariations: t.varRegular,
                        color: t.textPrimary,
                      ),
                    ),
                  ),
                  SizedBox(
                    width: numW,
                    child: TextField(
                      controller: _priceCtrl,
                      keyboardType: const TextInputType.numberWithOptions(decimal: true),
                      decoration: const InputDecoration(
                        isDense: true,
                        labelText: '参考价',
                        border: OutlineInputBorder(),
                      ),
                      style: TextStyle(
                        fontSize: 12.5,
                        fontWeight: t.wRegular,
                        fontVariations: t.varRegular,
                        color: t.textPrimary,
                      ),
                    ),
                  ),
                  SizedBox(
                    width: numW,
                    child: TextField(
                      controller: _stopCtrl,
                      keyboardType: const TextInputType.numberWithOptions(decimal: true),
                      decoration: const InputDecoration(
                        isDense: true,
                        labelText: '硬止损',
                        border: OutlineInputBorder(),
                      ),
                      style: TextStyle(
                        fontSize: 12.5,
                        fontWeight: t.wRegular,
                        fontVariations: t.varRegular,
                        color: t.textPrimary,
                      ),
                    ),
                  ),
                  if (widget.isDesktop) ...[
                    WinButton(
                      variant: WinButtonVariant.standard,
                      label: widget.loadingResonance ? '扫描中…' : '多周期共振扫描',
                      onPressed: widget.loadingResonance ? null : _scan,
                    ),
                    WinButton(
                      variant: WinButtonVariant.accent,
                      label: '发起拟买提案',
                      onPressed: widget.busy ? null : _propose,
                    ),
                  ] else ...[
                    OutlinedButton(
                      onPressed: widget.loadingResonance ? null : _scan,
                      child: Text(widget.loadingResonance ? '扫描中…' : '共振扫描'),
                    ),
                    FilledButton(
                      onPressed: widget.busy ? null : _propose,
                      child: const Text('发起提案'),
                    ),
                  ],
                ],
              );
            },
          ),
          if (rep != null) ...[
            const SizedBox(height: 10),
            Container(
              padding: const EdgeInsets.all(10),
              decoration: BoxDecoration(
                color: t.layerBg,
                borderRadius: BorderRadius.circular(8),
                border: Border.all(
                  color: rep.aligned ? t.green.withValues(alpha: 0.45) : t.borderSubtle,
                ),
              ),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Row(
                    children: [
                      CapitalBadge(
                        text: rep.aligned ? '共振成立 · ${rep.score}/100' : '共振未达标 · ${rep.score}/100',
                        bg: (rep.aligned ? t.green : t.amber).withValues(alpha: 0.14),
                        fg: rep.aligned ? t.green : t.amber,
                      ),
                      const SizedBox(width: 8),
                      Text(
                        '${rep.symbol} · 现价 ${rep.latestClose.toStringAsFixed(2)}',
                        style: TextStyle(
                          fontSize: 12.5,
                          fontWeight: t.wSemiBold,
                          fontVariations: t.varSemiBold,
                          color: t.textPrimary,
                        ),
                      ),
                    ],
                  ),
                  const SizedBox(height: 6),
                  Wrap(
                    spacing: 12,
                    runSpacing: 4,
                    children: [
                      Text('5m/30m/1d 样本: ${rep.barsCount5m}/${rep.barsCount30m}/${rep.barsCount1d}',
                          style: TextStyle(fontSize: 11.5, fontWeight: t.wRegular, fontVariations: t.varRegular, color: t.textSecondary)),
                      Text('ATR: ${rep.atr.toStringAsFixed(2)}',
                          style: TextStyle(fontSize: 11.5, fontWeight: t.wRegular, fontVariations: t.varRegular, color: t.textSecondary)),
                      Text('ADX: ${rep.adx.toStringAsFixed(1)}',
                          style: TextStyle(fontSize: 11.5, fontWeight: t.wRegular, fontVariations: t.varRegular, color: t.textSecondary)),
                      Text('建议止损: ${rep.suggestedStopLoss.toStringAsFixed(2)}',
                          style: TextStyle(fontSize: 11.5, fontWeight: t.wRegular, fontVariations: t.varRegular, color: t.danger)),
                    ],
                  ),
                  if (rep.reasons.isNotEmpty) ...[
                    const SizedBox(height: 4),
                    Text(
                      rep.reasons.join(' · '),
                      style: TextStyle(fontSize: 11.5, fontWeight: t.wRegular, fontVariations: t.varRegular, color: t.textSecondary),
                    ),
                  ],
                ],
              ),
            ),
          ],
        ],
      ),
    );
  }
}
