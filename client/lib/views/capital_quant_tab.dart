import 'dart:async';
import 'dart:math' as math;

import 'package:flutter/material.dart';

import '../core/capital_models.dart';
import '../core/quant_models.dart';
import '../core/url_safety.dart';
import '../desktop/winui_controls.dart';
import '../design/design_tokens.dart';
import '../design/motion_physics.dart';
import '../state/capital_store.dart';
import '../widgets/quant_approval_popup.dart';
import '../widgets/quant_connectors_dialog.dart';
import '../widgets/quant_crypto_weather_card.dart';
import '../widgets/quant_etf_rotation_card.dart';
import '../widgets/quant_market_quote_card.dart';
import '../widgets/quant_platform_cards.dart';
import '../widgets/quant_strategy_panel.dart';
import 'capital_view.dart';

class CapitalQuantTab extends StatefulWidget {
  const CapitalQuantTab({
    super.key,
    required this.capital,
    required this.isDesktop,
    required this.onShowToast,
    this.isIntentNotified,
    this.onMarkIntentNotified,
    this.onOpenQuantSettings,
    this.watchlistSymbols = const [],
    this.symbolNames = const {},
    this.pollingEnabled = true,
  });

  final CapitalStore capital;
  final bool isDesktop;
  final void Function(String message, {String? actionLabel, VoidCallback? onAction}) onShowToast;
  final bool Function(String intentId)? isIntentNotified;
  final ValueChanged<String>? onMarkIntentNotified;
  final VoidCallback? onOpenQuantSettings;
  final List<String> watchlistSymbols;
  final Map<String, String> symbolNames;
  final bool pollingEnabled;

  @override
  State<CapitalQuantTab> createState() => _CapitalQuantTabState();
}

class _CapitalQuantTabState extends State<CapitalQuantTab> {
  final ScrollController _leftCtrl = ScrollController();
  final ScrollController _rightCtrl = ScrollController();
  Timer? _pollTimer;

  @override
  void initState() {
    super.initState();
    _syncPollTimer();
  }

  @override
  void didUpdateWidget(covariant CapitalQuantTab oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.pollingEnabled != widget.pollingEnabled) {
      _syncPollTimer();
    }
  }

  void _syncPollTimer() {
    _pollTimer?.cancel();
    _pollTimer = null;
    if (widget.pollingEnabled && widget.capital.api.baseUrl.trim().isNotEmpty) {
      _pollTimer = Timer.periodic(const Duration(seconds: 15), (_) {
        if (mounted && widget.pollingEnabled) widget.capital.refreshQuantSilent();
      });
    }
  }

  @override
  void dispose() {
    _pollTimer?.cancel();
    _leftCtrl.dispose();
    _rightCtrl.dispose();
    super.dispose();
  }

  Future<void> _confirmKillSwitch(QuantRiskPolicy policy) async {
    final t = context.intelTokens;
    final targetActive = !policy.killSwitchActive;
    final title = targetActive ? '确认一键暂停全部交易？' : '恢复交易功能';
    final body = targetActive
        ? '暂停后将立即停止所有自动买入、尝试平掉在手仓位，在你手动恢复前不会再下任何新单。'
        : '恢复后允许重新启动自动策略或继续进行模拟交易。确认恢复吗？';

    bool? confirmed;
    if (widget.isDesktop) {
      confirmed = await showWinContentDialog<bool>(
        context: context,
        title: title,
        maxWidth: 440,
        content: Text(
          body,
          style: TextStyle(
            fontSize: 13.5,
            fontWeight: t.wRegular,
            fontVariations: t.varRegular,
            color: t.textSecondary,
          ),
        ),
        actions: [
          WinButton(
            variant: WinButtonVariant.subtle,
            label: '取消',
            onPressed: () => Navigator.of(context).pop(false),
          ),
          WinButton(
            variant: targetActive ? WinButtonVariant.danger : WinButtonVariant.accent,
            label: targetActive ? '一键暂停' : '确认恢复',
            onPressed: () => Navigator.of(context).pop(true),
          ),
        ],
      );
    } else {
      confirmed = await showIntelDialog<bool>(
        context: context,
        isDesktop: false,
        barrierColor: Colors.black.withValues(alpha: 0.36),
        builder: (ctx) => Dialog(
          backgroundColor: t.layerBg,
          surfaceTintColor: Colors.transparent,
          shape: RoundedRectangleBorder(
            borderRadius: BorderRadius.circular(t.sheetRadius),
            side: BorderSide(color: t.borderSubtle),
          ),
          child: Padding(
            padding: const EdgeInsets.fromLTRB(20, 20, 20, 16),
            child: Column(
              mainAxisSize: MainAxisSize.min,
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text(
                  title,
                  style: TextStyle(
                    fontSize: 17,
                    fontWeight: t.wSemiBold,
                    fontVariations: t.varSemiBold,
                    color: t.textPrimary,
                  ),
                ),
                const SizedBox(height: 10),
                Text(
                  body,
                  style: TextStyle(
                    fontSize: 13.5,
                    fontWeight: t.wRegular,
                    fontVariations: t.varRegular,
                    color: t.textSecondary,
                  ),
                ),
                const SizedBox(height: 18),
                Row(
                  mainAxisAlignment: MainAxisAlignment.end,
                  children: [
                    TextButton(onPressed: () => Navigator.of(ctx).pop(false), child: const Text('取消')),
                    const SizedBox(width: 8),
                    FilledButton(
                      style: FilledButton.styleFrom(backgroundColor: targetActive ? t.danger : t.accent),
                      onPressed: () => Navigator.of(ctx).pop(true),
                      child: Text(targetActive ? '一键暂停' : '确认恢复'),
                    ),
                  ],
                ),
              ],
            ),
          ),
        ),
      );
    }

    if (confirmed != true || !mounted) return;
    try {
      await widget.capital.toggleQuantKillSwitch(targetActive);
      widget.onShowToast(targetActive ? '已一键暂停全部交易' : '已恢复交易功能');
    } catch (e) {
      widget.onShowToast('熔断操作失败：$e');
    }
  }

  Future<void> _openRiskEditor(QuantRiskPolicy policy) async {
    if (widget.isDesktop) {
      await showIntelDialog<void>(
        context: context,
        isDesktop: true,
        barrierColor: Colors.black.withValues(alpha: 0.32),
        builder: (_) => _RiskEditorDialog(
          initial: policy,
          isDesktop: true,
          onSave: (next) async {
            await widget.capital.saveQuantRisk(next);
            widget.onShowToast('风险限制已保存');
          },
        ),
      );
      return;
    }
    await showIntelBottomSheet<void>(
      context: context,
      isScrollControlled: true,
      backgroundColor: Colors.transparent,
      barrierColor: Colors.black.withValues(alpha: 0.36),
      builder: (_) => _RiskEditorSheet(
        initial: policy,
        onSave: (next) async {
          await widget.capital.saveQuantRisk(next);
          widget.onShowToast('风险上限已保存');
        },
      ),
    );
  }

  Future<void> _activateStrategy(QuantRiskPolicy policy, String strategyId) async {
    try {
      await widget.capital.saveQuantRisk(policy.copyWith(activeStrategy: strategyId));
      widget.onShowToast('已切换当前策略为 $strategyId');
    } catch (e) {
      widget.onShowToast('切换策略失败：$e');
    }
  }

  Future<void> _sendControl(String action) async {
    try {
      await widget.capital.controlQuantEngine(action);
      widget.onShowToast(switch (action) {
        'start' => '已启动加密自动交易引擎',
        'stop' => '已暂停加密自动交易引擎',
        _ => '已重新加载策略配置',
      });
    } catch (e) {
      widget.onShowToast('操作失败：$e');
    }
  }

  Future<void> _confirmUnlockSafeMode(bool active) async {
    final t = context.intelTokens;
    bool? confirmed = active;
    if (!active) {
      const title = '确认解除安全保护？';
      const body = '请确认网络与主服务已恢复正常，且没有重复连接同一个富途账户，确认后再解除暂停买入保护。';
      if (widget.isDesktop) {
        confirmed = await showWinContentDialog<bool>(
          context: context,
          title: title,
          maxWidth: 420,
          content: Text(body, style: TextStyle(fontSize: 13.5, color: t.textSecondary)),
          actions: [
            WinButton(
              variant: WinButtonVariant.subtle,
              label: '取消',
              onPressed: () => Navigator.of(context).pop(false),
            ),
            WinButton(
              variant: WinButtonVariant.accent,
              label: '确认已核验并解除',
              onPressed: () => Navigator.of(context).pop(true),
            ),
          ],
        );
      } else {
        confirmed = await showIntelBottomSheet<bool>(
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
            padding: EdgeInsets.fromLTRB(
              20,
              12,
              20,
              math.max(MediaQuery.viewInsetsOf(ctx).bottom, MediaQuery.paddingOf(ctx).bottom) + 16,
            ),
            child: Column(
              mainAxisSize: MainAxisSize.min,
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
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
                  title,
                  style: TextStyle(
                    fontSize: 16.5,
                    fontWeight: t.wSemiBold,
                    fontVariations: t.varSemiBold,
                    color: t.textPrimary,
                  ),
                ),
                const SizedBox(height: 10),
                Text(body, style: TextStyle(fontSize: 13.5, color: t.textSecondary, height: 1.45)),
                const SizedBox(height: 18),
                Row(
                  children: [
                    Expanded(
                      child: OutlinedButton(
                        onPressed: () => Navigator.of(ctx).pop(false),
                        child: const Text('取消'),
                      ),
                    ),
                    const SizedBox(width: 10),
                    Expanded(
                      flex: 2,
                      child: FilledButton(
                        onPressed: () => Navigator.of(ctx).pop(true),
                        child: const Text('确认已核验并解除'),
                      ),
                    ),
                  ],
                ),
              ],
            ),
          ),
        );
      }
    }
    if (confirmed != true || !mounted) return;
    try {
      await widget.capital.toggleHASafeMode(active, reason: active ? 'manual freeze' : 'verified normal');
      widget.onShowToast(active ? '已开启安全保护（暂停新买入）' : '已解除安全保护');
    } catch (e) {
      widget.onShowToast('切换安全保护失败：$e');
    }
  }

  Future<void> _handleApproveIntent(QuantOrderIntent it) async {
    try {
      await widget.capital.approveOrderIntent(it.intentId);
      widget.onShowToast('已下单并记账：${it.symbol} ${it.side} ${it.qty}');
    } catch (e) {
      widget.onShowToast('下单未通过检查：$e');
    }
  }

  Future<void> _handleRejectIntent(QuantOrderIntent it) async {
    try {
      await widget.capital.rejectOrderIntent(it.intentId, reason: '客户端手动拒绝');
      widget.onShowToast('已取消交易单 ${it.symbol}');
    } catch (e) {
      widget.onShowToast('拒绝失败：$e');
    }
  }

  Future<void> _handleReconcileNow() async {
    try {
      final n = await widget.capital.triggerReconcile();
      widget.onShowToast(n > 0 ? '已核对 $n 个外部券商账户余额' : '当前仅使用模拟账户，无需核对外部余额');
    } catch (e) {
      widget.onShowToast('核对余额失败：$e');
    }
  }

  Future<QuantResonanceReport> _handleScanResonance(String symbol) async {
    unawaited(widget.capital.loadSymbolQuote(symbol));
    try {
      final rep = await widget.capital.queryResonance(symbol);
      widget.onShowToast('已完成 ${rep.symbol} 信号检测（${rep.score}/100）');
      return rep;
    } catch (e) {
      widget.onShowToast('信号检测失败：$e');
      return QuantResonanceReport(symbol: symbol, market: widget.capital.selectedQuantMarket);
    }
  }

  Future<void> _handleToggleMarketStrategy(String market, String strategyId, bool enabled) async {
    try {
      await widget.capital.toggleMarketStrategy(market, strategyId, enabled);
      widget.onShowToast(enabled ? '已在 $market 启用策略 $strategyId' : '已在 $market 停用策略 $strategyId');
    } catch (e) {
      widget.onShowToast('切换策略失败：$e');
    }
  }

  Future<void> _handleProposeIntent({
    required String accountId,
    required String symbol,
    required String side,
    required double refPrice,
    required double stopLoss,
    String rationale = '',
  }) async {
    try {
      final created = await widget.capital.proposeOrderIntent(
        accountId: accountId,
        symbol: symbol,
        side: side,
        refPrice: refPrice,
        stopLoss: stopLoss,
        rationale: rationale,
      );
      final symLabel = formatQuantSymbolLabel(created.symbol, widget.symbolNames);
      if (created.status.toUpperCase() == 'FILLED') {
        final sideLabel = created.side.toUpperCase() == 'BUY' ? '买入' : '卖出';
        widget.onMarkIntentNotified?.call('filled:${created.intentId}');
        widget.onShowToast('模拟盘已自动$sideLabel $symLabel（数量 ${created.qty}）');
        return;
      }
      widget.onShowToast('已生成 5 分钟有效的待确认交易单：$symLabel 数量 ${created.qty}');
      final alreadyHandled = widget.isIntentNotified?.call(created.intentId) ?? false;
      widget.onMarkIntentNotified?.call(created.intentId);
      if (mounted && !alreadyHandled) {
        unawaited(showQuantIntentApprovalPopup(
          context: context,
          capital: widget.capital,
          intent: created,
          isDesktop: widget.isDesktop,
          onShowToast: widget.onShowToast,
        ));
      }
    } catch (e) {
      widget.onShowToast('未通过风险检查：$e');
    }
  }

  Future<void> _handleProposeClose(QuantPositionInfo pos, double sellPrice, double qty) async {
    try {
      final created = await widget.capital.proposeOrderIntent(
        accountId: pos.accountId,
        symbol: pos.symbol,
        side: 'SELL',
        qty: qty,
        refPrice: sellPrice,
        stopLoss: 0,
        rationale: '手动卖出平仓 (${pos.symbol})',
      );
      final symLabel = formatQuantSymbolLabel(created.symbol, widget.symbolNames);
      if (created.status.toUpperCase() == 'FILLED') {
        widget.onMarkIntentNotified?.call('filled:${created.intentId}');
        widget.onShowToast('模拟盘已自动平仓 $symLabel（数量 ${created.qty}）');
        return;
      }
      widget.onShowToast('已生成卖出确认单：$symLabel 数量 ${created.qty}');
      final alreadyHandled = widget.isIntentNotified?.call(created.intentId) ?? false;
      widget.onMarkIntentNotified?.call(created.intentId);
      if (mounted && !alreadyHandled) {
        unawaited(showQuantIntentApprovalPopup(
          context: context,
          capital: widget.capital,
          intent: created,
          isDesktop: widget.isDesktop,
          onShowToast: widget.onShowToast,
        ));
      }
    } catch (e) {
      widget.onShowToast('卖出未通过风险检查：$e');
    }
  }

  Future<void> _openConnectorsDialog() async {
    List<QuantConnectorSummary> initial = widget.capital.quantConnectors;
    try {
      initial = await widget.capital.loadQuantConnectors();
    } catch (_) {
      // Fall back to cached summaries if initial probe times out.
    }
    if (!mounted) return;
    if (widget.isDesktop) {
      await showIntelDialog<void>(
        context: context,
        isDesktop: true,
        barrierColor: Colors.black.withValues(alpha: 0.32),
        builder: (_) => QuantConnectorsDialog(
          isDesktop: true,
          initialConnectors: initial,
          onSave: widget.capital.saveQuantConnector,
          onTest: (broker, body) => widget.capital.testQuantConnector(broker, body: body),
          onSyncFutuSubscriptions: widget.capital.syncFutuSubscriptions,
        ),
      );
      return;
    }
    final t = context.intelTokens;
    await showIntelBottomSheet<void>(
      context: context,
      isScrollControlled: true,
      backgroundColor: t.layerBg,
      shape: const RoundedRectangleBorder(
        borderRadius: BorderRadius.vertical(top: Radius.circular(18)),
      ),
      builder: (_) => QuantConnectorsDialog(
        isDesktop: false,
        initialConnectors: initial,
        onSave: widget.capital.saveQuantConnector,
        onTest: (broker, body) => widget.capital.testQuantConnector(broker, body: body),
        onSyncFutuSubscriptions: widget.capital.syncFutuSubscriptions,
      ),
    );
  }

  bool _accountMatchesMarket(QuantAccountInfo acc, String market) => switch (market) {
        'CN' => acc.accountId == 'cn_shadow' || acc.accountId == 'cn_qmt',
        'HK' || 'US' => acc.accountId == 'futu_sim',
        'CRYPTO' => acc.accountId == 'okx_paper',
        _ => true,
      };

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final cap = widget.capital;
    final data = cap.quantData;

    if (cap.loading && data == null) {
      return const Center(child: CircularProgressIndicator(strokeWidth: 2));
    }
    if (data == null) {
      return Center(
        child: Padding(
          padding: const EdgeInsets.all(24),
          child: Column(
            mainAxisSize: MainAxisSize.min,
            children: [
              Text(
                cap.error ?? '正在加载量化交易数据…',
                style: TextStyle(color: cap.error != null ? t.danger : t.textSecondary),
                textAlign: TextAlign.center,
              ),
              if (cap.error != null) ...[
                const SizedBox(height: 10),
                OutlinedButton.icon(
                  onPressed: () => unawaited(cap.ensureQuantLoaded(force: true)),
                  icon: const Icon(Icons.refresh_rounded, size: 16),
                  label: const Text('重试'),
                ),
              ],
            ],
          ),
        ),
      );
    }

    final pol = data.policy;
    final pf = data.profit;
    final platformSnap = cap.quantPlatform;
    final selectedMkt = cap.selectedQuantMarket;
    final filteredAccounts = platformSnap == null
        ? const <QuantAccountInfo>[]
        : platformSnap.accounts.where((a) => _accountMatchesMarket(a, selectedMkt)).toList();

    double toUsdRate(String ccy) => switch (ccy.trim().toUpperCase()) {
          'RMB' || 'CNY' => 1.0 / 7.2,
          'HKD' => 1.0 / 7.8,
          _ => 1.0,
        };
    final useSidecarEquity = data.sidecarConnected && pf.currentBalanceUsd > 0;
    String equityLabel = pol.dryRunOnly ? '模拟净值 (Paper)' : '账户净值';
    String equityValue = '—';
    String equitySub = '正在读取账本净值…';
    Color equityColor = t.textPrimary;
    if (useSidecarEquity) {
      equityValue = fmtUSD(pf.currentBalanceUsd);
      equitySub = '已平仓 ${fmtUSD(pf.totalClosedUsd, signed: true)} (${pf.totalClosedPct.toStringAsFixed(2)}%)';
      if (pf.totalClosedUsd != 0) {
        equityColor = capitalFlowColor(pf.totalClosedUsd, context);
      }
    } else if (platformSnap != null && platformSnap.accounts.isNotEmpty) {
      if (selectedMkt != 'ALL' && filteredAccounts.length == 1) {
        final acc = filteredAccounts.first;
        final posPnl = platformSnap.openPositions
            .where((p) => p.accountId == acc.accountId)
            .fold<double>(0.0, (s, p) => s + p.unrealizedPnl);
        equityLabel = '模拟净值 (${acc.baseCurrency})';
        equityValue = '${acc.equity.toStringAsFixed(2)} ${acc.baseCurrency}';
        equitySub = '浮盈 ${posPnl >= 0 ? '+' : ''}${posPnl.toStringAsFixed(2)} ${acc.baseCurrency} · 可用 ${acc.cash.toStringAsFixed(0)}';
        if (posPnl != 0) equityColor = capitalFlowColor(posPnl, context);
      } else {
        final totalUsd = platformSnap.accounts.fold<double>(
          0.0,
          (sum, a) => sum + a.equity * toUsdRate(a.baseCurrency),
        );
        final totalUnrealUsd = platformSnap.openPositions.fold<double>(
          0.0,
          (sum, p) => sum + p.unrealizedPnl * toUsdRate(
            platformSnap.accounts
                .firstWhere(
                  (a) => a.accountId == p.accountId,
                  orElse: () => const QuantAccountInfo(
                    accountId: '',
                    broker: '',
                    trdEnv: '',
                    baseCurrency: 'USD',
                    equity: 0,
                    cash: 0,
                    reconcileFrozen: false,
                    frozenReason: '',
                    lastReconciledAt: 0,
                  ),
                )
                .baseCurrency,
          ),
        );
        equityLabel = pol.dryRunOnly ? '模拟总资产（折算美元）' : '各账户总资产（折算美元）';
        equityValue = fmtUSD(totalUsd);
        equitySub = '共 ${platformSnap.accounts.length} 个模拟账户 · 当前浮盈 ${fmtUSD(totalUnrealUsd, signed: true)}';
        if (totalUnrealUsd != 0) equityColor = capitalFlowColor(totalUnrealUsd, context);
      }
    }

    final banner = _buildSafetyBanner(context, pol, data);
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
                label: equityLabel,
                value: equityValue,
                sub: equitySub,
                valueColor: equityColor,
              ),
            ),
            SizedBox(
              width: w,
              child: Builder(builder: (_) {
                final snap = cap.quantPlatform;
                final useSidecar = pf.tradeCount > 0;
                final totalClosed = useSidecar ? pf.tradeCount : (snap?.closedTrades ?? 0);
                final wins = useSidecar ? pf.winCount : (snap?.winTrades ?? 0);
                final losses = useSidecar ? pf.lossCount : (snap?.lossTrades ?? 0);
                final wr = useSidecar ? pf.winRatePct : (snap?.winRatePct ?? 0);
                return CapitalKpiTile(
                  label: '历史胜率',
                  value: totalClosed > 0 ? '${wr.toStringAsFixed(1)}%' : '暂无已完成交易',
                  sub: '$wins 胜 / $losses 负 · 共 $totalClosed 笔',
                );
              }),
            ),
            SizedBox(
              width: w,
              child: CapitalKpiTile(
                label: '仓位与亏损上限',
                value: '${pol.maxOpenTrades} 只 · \$${pol.maxStakeUsd.toStringAsFixed(0)}',
                sub: '单日最多亏 ${pol.maxDailyLossPct.toStringAsFixed(1)}% · 总回撤超 ${pol.maxDrawdownPct.toStringAsFixed(1)}% 暂停',
              ),
            ),
            SizedBox(
              width: w,
              child: CapitalKpiTile(
                label: '实时机会监测',
                value: data.sidecarConnected ? '自动引擎在线 (${data.openTrades.length} 持仓)' : '信号监测中',
                valueColor: pol.killSwitchActive
                    ? t.danger
                    : (data.sidecarConnected ? t.green : t.amber),
                sub: '当前发现 ${data.signals.length} 个异动标的',
              ),
            ),
          ],
        );
      },
    );

    final signalsCard = _buildSignalsCard(context, data.signals);
    final tradesCard = _buildTradesAndSidecarCard(context, data);
    final closedTradesCard = _buildRecentTradesCard(context, data);
    final logsCard = _buildLiveLogsCard(context, data);
    final strategiesCard = _buildStrategiesCard(context, data.strategies, pol);
    final filteredIntents = platformSnap == null
        ? const <QuantOrderIntent>[]
        : platformSnap.pendingIntents
            .where((it) => selectedMkt == 'ALL' || it.market == selectedMkt)
            .toList();
    final filteredPositions = platformSnap == null
        ? const <QuantPositionInfo>[]
        : platformSnap.openPositions
            .where((p) => selectedMkt == 'ALL' || p.market == selectedMkt)
            .toList();
    final filteredRecentOrders = platformSnap == null
        ? const <QuantOrderIntent>[]
        : platformSnap.recentIntents
            .where((it) => selectedMkt == 'ALL' || it.market == selectedMkt)
            .toList();
    final filteredEod = cap.quantEodReports
        .where((r) =>
            selectedMkt == 'ALL' ||
            (selectedMkt == 'CN' && (r.accountId == 'cn_shadow' || r.accountId == 'cn_qmt')) ||
            ((selectedMkt == 'HK' || selectedMkt == 'US') && r.accountId == 'futu_sim') ||
            (selectedMkt == 'CRYPTO' && r.accountId == 'okx_paper'))
        .toList();
    final filteredSignalsPayload = cap.quantSignals == null
        ? null
        : QuantSignalsPayload(
            horizonDays: cap.quantSignals!.horizonDays,
            leaderboard: cap.quantSignals!.leaderboard,
            signals: cap.quantSignals!.signals
                .where((s) => selectedMkt == 'ALL' || s.market == selectedMkt)
                .toList(),
          );

    final switchDur = MotionPhysics.resolveIn(
      context,
      widget.isDesktop ? MotionPhysics.winuiDrillIn : MotionPhysics.m3CategorySlide,
    );
    final switchCurve = widget.isDesktop ? MotionPhysics.fluentStandard : MotionPhysics.m3Emphasized;

    final marketSwitcher = Row(
      children: [
        Expanded(
          child: SingleChildScrollView(
            scrollDirection: Axis.horizontal,
            child: CapitalSegmentedToggle<String>(
              value: selectedMkt,
              onChanged: (m) {
                IntelHaptics.selection();
                cap.setQuantMarket(m);
              },
              options: const [
                ('ALL', '全部总览'),
                ('CN', 'A股'),
                ('HK', '港股'),
                ('US', '美股'),
                ('CRYPTO', '加密'),
              ],
            ),
          ),
        ),
      ],
    );

    final overviewStrip = (selectedMkt == 'ALL' && platformSnap != null)
        ? QuantMarketOverviewStrip(
            snapshot: platformSnap,
            onSelectMarket: (m) {
              IntelHaptics.selection();
              cap.setQuantMarket(m);
            },
          )
        : null;
    final qmtEnabled = cap.quantConnectors.any((c) => c.broker.toLowerCase() == 'qmt' && c.enabled);
    final activeCnAccount = qmtEnabled && (platformSnap?.accounts.any((a) => a.accountId == 'cn_qmt') ?? false)
        ? 'cn_qmt'
        : null;
    final marketWorkspace = selectedMkt == 'ALL'
        ? null
        : QuantMarketWorkspaceCard(
            market: selectedMkt,
            accountIdOverride: selectedMkt == 'CN' ? activeCnAccount : null,
            isDesktop: widget.isDesktop,
            busy: cap.mutatingQuant,
            loadingResonance: cap.loadingResonance,
            resonance: cap.lastResonance,
            activeSymbol: cap.selectedQuoteSymbol,
            latestBarClose: (cap.selectedSymbolBarsSymbol == cap.selectedQuoteSymbol && cap.selectedSymbolBars.isNotEmpty)
                ? cap.selectedSymbolBars.last.close
                : null,
            onSelectSymbol: (s) => unawaited(cap.loadSymbolQuote(s)),
            onScanResonance: _handleScanResonance,
            onProposeIntent: _handleProposeIntent,
            watchlistSymbols: widget.watchlistSymbols,
            symbolNames: widget.symbolNames,
          );
    final quoteCard = selectedMkt == 'ALL'
        ? null
        : SymbolMarketQuoteCard(
            symbol: cap.selectedQuoteSymbol,
            symbolName: widget.symbolNames[cap.selectedQuoteSymbol.trim().toUpperCase()],
            timeframe: cap.selectedBarTimeframe,
            bars: cap.selectedSymbolBars,
            loading: cap.loadingSymbolBars,
            onChangeTimeframe: (tf) => unawaited(cap.loadSymbolQuote(cap.selectedQuoteSymbol, timeframe: tf)),
            onRefresh: () => unawaited(cap.loadSymbolQuote(cap.selectedQuoteSymbol)),
          );
    final marketStrategyPanel = MarketStrategyPanel(
      market: selectedMkt,
      payload: cap.quantStrategies,
      busy: cap.mutatingQuant,
      isDesktop: widget.isDesktop,
      onToggleStrategy: _handleToggleMarketStrategy,
    );

    final freshnessCard = platformSnap == null
        ? null
        : MarketFreshnessHeaderCard(
            snapshot: platformSnap,
            busy: cap.mutatingQuant,
            isDesktop: widget.isDesktop,
            onToggleSafeMode: _confirmUnlockSafeMode,
            onReconcile: _handleReconcileNow,
          );
    final intentCard = platformSnap == null
        ? null
        : OrderIntentApprovalSection(
            intents: filteredIntents,
            busy: cap.mutatingQuant,
            isDesktop: widget.isDesktop,
            paperAutoExecute: pol.paperAutoExecute,
            symbolNames: widget.symbolNames,
            onApprove: _handleApproveIntent,
            onReject: _handleRejectIntent,
          );
    final positionsCard = platformSnap == null
        ? null
        : QuantPositionsCard(
            positions: filteredPositions,
            busy: cap.mutatingQuant,
            isDesktop: widget.isDesktop,
            symbolNames: widget.symbolNames,
            onSelectPosition: (pos) {
              if (cap.selectedQuantMarket != pos.market) {
                cap.setQuantMarket(pos.market, initialSymbol: pos.symbol);
              } else {
                unawaited(cap.loadSymbolQuote(pos.symbol));
              }
            },
            onProposeClose: _handleProposeClose,
          );
    final recentOrdersCard = platformSnap == null
        ? null
        : QuantRecentOrdersCard(
            intents: filteredRecentOrders,
            symbolNames: widget.symbolNames,
          );
    final accountsCard = platformSnap == null
        ? null
        : MultiAccountLedgerCard(
            accounts: filteredAccounts,
            eodReports: filteredEod,
          );
    final forwardCard = ForwardWinRateCard(
      payload: filteredSignalsPayload,
      selectedHorizon: cap.signalHorizonDays,
      onSelectHorizon: (d) => unawaited(cap.setSignalHorizon(d)),
    );
    final showCryptoSidecar = selectedMkt == 'ALL' || selectedMkt == 'CRYPTO';
    final cryptoWeather = cap.quantCryptoWeather;
    final cryptoWeatherCard =
        (showCryptoSidecar && cryptoWeather != null && cryptoWeather.items.isNotEmpty)
            ? QuantCryptoWeatherCard(
                payload: cryptoWeather,
                isDesktop: widget.isDesktop,
                loading: cap.loadingCryptoWeather,
                selectedSymbol: cap.selectedQuoteSymbol,
                onSelectSymbol: (sym) => cap.setQuantMarket('CRYPTO', initialSymbol: sym),
                onRefresh: () => unawaited(cap.refreshCryptoWeather(force: true)),
              )
            : null;
    final showEtfRotation = selectedMkt == 'ALL' || selectedMkt == 'CN';
    final etfRotation = cap.quantEtfRotation;
    final etfRotationCard =
        (showEtfRotation && etfRotation != null && etfRotation.strategies.isNotEmpty)
            ? QuantEtfRotationCard(
                payload: etfRotation,
                selectedStrategyId: cap.selectedEtfStrategyId,
                isDesktop: widget.isDesktop,
                loading: cap.loadingEtfRotation,
                rebalancing: cap.rebalancingEtfRotation,
                selectedSymbol: cap.selectedQuoteSymbol,
                onSelectStrategy: cap.setSelectedEtfStrategy,
                onSelectSymbol: (sym) => cap.setQuantMarket('CN', initialSymbol: sym),
                onRefresh: () => unawaited(cap.refreshEtfRotation(force: true)),
                onSyncPaper: (id) => unawaited(() async {
                  try {
                    await cap.rebalanceEtfRotation(strategy: id);
                    if (mounted) widget.onShowToast('已按最新配置更新模拟持仓');
                  } catch (e) {
                    if (mounted) widget.onShowToast('同步模拟持仓失败：$e');
                  }
                }()),
              )
            : null;

    Widget wrapMarketSwitch(Widget child) => ClipRect(
          child: AnimatedSwitcher(
            duration: switchDur,
            switchInCurve: switchCurve,
            switchOutCurve: switchCurve,
            layoutBuilder: (currentChild, _) => currentChild ?? const SizedBox.shrink(),
            transitionBuilder: (w, anim) {
              if (switchDur == Duration.zero) return RepaintBoundary(child: w);
              return RepaintBoundary(
                child: SlideTransition(
                  position: Tween<Offset>(begin: const Offset(0, 0.018), end: Offset.zero).animate(anim),
                  child: w,
                ),
              );
            },
            child: child,
          ),
        );

    if (widget.isDesktop) {
      return Padding(
        padding: const EdgeInsets.fromLTRB(16, 4, 16, 14),
        child: Column(
          children: [
            banner,
            const SizedBox(height: 8),
            marketSwitcher,
            const SizedBox(height: 8),
            if (overviewStrip != null) ...[overviewStrip, const SizedBox(height: 8)],
            if (selectedMkt == 'ALL') ...[kpiRow, const SizedBox(height: 10)],
            Expanded(
              child: Row(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  Expanded(
                    flex: 11,
                    child: CapitalScrollFrame(
                      controller: _leftCtrl,
                      child: ListView(
                        controller: _leftCtrl,
                        children: [
                          wrapMarketSwitch(
                            Column(
                              key: ValueKey('quant_d_left_$selectedMkt'),
                              crossAxisAlignment: CrossAxisAlignment.stretch,
                              children: [
                                if (marketWorkspace != null) ...[marketWorkspace, const SizedBox(height: 10)],
                                if (quoteCard != null) ...[quoteCard, const SizedBox(height: 10)],
                                if (selectedMkt != 'ALL' && positionsCard != null) ...[positionsCard, const SizedBox(height: 10)],
                                if (intentCard != null) ...[intentCard, const SizedBox(height: 10)],
                                if (selectedMkt == 'ALL' && positionsCard != null) ...[positionsCard, const SizedBox(height: 10)],
                                if (accountsCard != null) ...[accountsCard, const SizedBox(height: 10)],
                                if (recentOrdersCard != null) ...[recentOrdersCard, const SizedBox(height: 10)],
                                if (showCryptoSidecar) ...[
                                  tradesCard,
                                  const SizedBox(height: 10),
                                  logsCard,
                                  const SizedBox(height: 10),
                                  closedTradesCard,
                                ],
                              ],
                            ),
                          ),
                        ],
                      ),
                    ),
                  ),
                  const SizedBox(width: 12),
                  Expanded(
                    flex: 12,
                    child: CapitalScrollFrame(
                      controller: _rightCtrl,
                      child: ListView(
                        controller: _rightCtrl,
                        children: [
                          wrapMarketSwitch(
                            Column(
                              key: ValueKey('quant_d_right_$selectedMkt'),
                              crossAxisAlignment: CrossAxisAlignment.stretch,
                              children: [
                                if (freshnessCard != null) ...[freshnessCard, const SizedBox(height: 10)],
                                if (etfRotationCard != null) ...[etfRotationCard, const SizedBox(height: 10)],
                                if (cryptoWeatherCard != null) ...[cryptoWeatherCard, const SizedBox(height: 10)],
                                forwardCard,
                                const SizedBox(height: 10),
                                marketStrategyPanel,
                                if (showCryptoSidecar) ...[
                                  const SizedBox(height: 10),
                                  signalsCard,
                                  const SizedBox(height: 10),
                                  strategiesCard,
                                ],
                              ],
                            ),
                          ),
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

    return RefreshIndicator(
      color: t.accent,
      onRefresh: () async {
        await cap.ensureQuantLoaded(force: true);
        if (cap.selectedQuantMarket != 'ALL') {
          await cap.loadSymbolQuote(cap.selectedQuoteSymbol);
        }
      },
      child: ListView(
        controller: _leftCtrl,
        padding: const EdgeInsets.fromLTRB(14, 4, 14, 24),
        children: [
          banner,
          const SizedBox(height: 8),
          marketSwitcher,
          const SizedBox(height: 8),
          wrapMarketSwitch(
            Column(
              key: ValueKey('quant_m_$selectedMkt'),
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                if (overviewStrip != null) ...[overviewStrip, const SizedBox(height: 8)],
                if (marketWorkspace != null) ...[marketWorkspace, const SizedBox(height: 10)],
                if (quoteCard != null) ...[quoteCard, const SizedBox(height: 10)],
                if (etfRotationCard != null) ...[etfRotationCard, const SizedBox(height: 10)],
                if (cryptoWeatherCard != null) ...[cryptoWeatherCard, const SizedBox(height: 10)],
                if (selectedMkt != 'ALL' && positionsCard != null) ...[positionsCard, const SizedBox(height: 10)],
                if (selectedMkt == 'ALL') ...[kpiRow, const SizedBox(height: 10)],
                if (freshnessCard != null) ...[freshnessCard, const SizedBox(height: 10)],
                if (intentCard != null) ...[intentCard, const SizedBox(height: 10)],
                if (selectedMkt == 'ALL' && positionsCard != null) ...[positionsCard, const SizedBox(height: 10)],
                if (accountsCard != null) ...[accountsCard, const SizedBox(height: 10)],
                if (recentOrdersCard != null) ...[recentOrdersCard, const SizedBox(height: 10)],
                marketStrategyPanel,
                const SizedBox(height: 10),
                forwardCard,
                if (showCryptoSidecar) ...[
                  const SizedBox(height: 10),
                  tradesCard,
                  const SizedBox(height: 10),
                  logsCard,
                  const SizedBox(height: 10),
                  closedTradesCard,
                  const SizedBox(height: 10),
                  signalsCard,
                  const SizedBox(height: 10),
                  strategiesCard,
                ],
              ],
            ),
          ),
        ],
      ),
    );
  }

  String _fmtSyncClock(DateTime? dt) {
    if (dt == null) return '-';
    final hh = dt.hour.toString().padLeft(2, '0');
    final mm = dt.minute.toString().padLeft(2, '0');
    final ss = dt.second.toString().padLeft(2, '0');
    return '$hh:$mm:$ss';
  }

  String _brokerDisplayName(String broker) {
    switch (broker.toLowerCase()) {
      case 'futu':
        return '富途';
      case 'qmt':
        return 'QMT';
      case 'freqtrade':
        return 'Freqtrade';
      default:
        return broker.toUpperCase();
    }
  }

  Widget _buildSafetyBanner(BuildContext context, QuantRiskPolicy pol, QuantOverviewPayload data) {
    final t = context.intelTokens;
    final busy = widget.capital.mutatingQuant;
    final isRunning = data.sidecarConnected && data.sidecarState == 'running';
    final isStopped = data.sidecarConnected && data.sidecarState == 'stopped';
    final onlineBrokers = widget.capital.quantConnectors
        .where((c) => c.enabled && c.online)
        .map((c) => _brokerDisplayName(c.broker))
        .toList();
    final hasOnlineConnector = onlineBrokers.isNotEmpty;
    final dangerBg = pol.killSwitchActive
        ? t.danger.withValues(alpha: 0.12)
        : (pol.dryRunOnly ? t.accentSoft : t.amberSoft);
    final statusColor = pol.killSwitchActive ? t.danger : (pol.dryRunOnly ? t.accent : t.amber);

    final Color engineColor = pol.killSwitchActive
        ? t.danger
        : (isRunning || hasOnlineConnector
            ? t.green
            : (isStopped ? t.amber : t.textTertiary));
    final String engineLabel = pol.killSwitchActive
        ? '已全部暂停'
        : (isRunning
            ? '自动运行中'
            : (hasOnlineConnector
                ? '已连接 · ${onlineBrokers.join("/")}'
                : (isStopped ? '已暂停' : '模拟运行中')));

    final activeStratLabel = data.strategyRunning.isNotEmpty ? data.strategyRunning : pol.activeStrategy;
    final tfPart = data.timeframe.isNotEmpty ? ' · ${data.timeframe}' : '';
    final hbPart = data.lastHeartbeat.isNotEmpty ? ' · 上次响应 ${data.lastHeartbeat}' : '';
    final pollPart = widget.capital.lastQuantSyncAt != null ? ' · 刷新 ${_fmtSyncClock(widget.capital.lastQuantSyncAt)}' : '';
    final scCfg = data.sidecarConfig;
    final hasCriticalDryRunConflict = data.sidecarConnected && pol.dryRunOnly && scCfg != null && !scCfg.dryRun;
    final sidecarModeLabel = data.sidecarConnected && scCfg != null
        ? (scCfg.dryRun ? '自动交易引擎 · 仅模拟交易' : '自动交易引擎 · 当前为实盘！')
        : (pol.dryRunOnly ? '仅模拟交易（不动用真钱）' : '实盘交易（受限）');
    final modeBg = hasCriticalDryRunConflict
        ? t.danger.withValues(alpha: 0.14)
        : (data.sidecarConnected && scCfg != null
            ? (scCfg.dryRun ? t.accentSoft : t.amberSoft)
            : dangerBg);
    final modeFg = hasCriticalDryRunConflict
        ? t.danger
        : (data.sidecarConnected && scCfg != null
            ? (scCfg.dryRun ? t.accent : t.amber)
            : statusColor);

    return CapitalPanelCard(
      padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 10),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Wrap(
            spacing: 8,
            runSpacing: 6,
            crossAxisAlignment: WrapCrossAlignment.center,
            children: [
              Container(
                padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 3),
                decoration: BoxDecoration(
                  color: engineColor.withValues(alpha: 0.12),
                  borderRadius: BorderRadius.circular(6),
                ),
                child: Row(
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    Container(
                      width: 7,
                      height: 7,
                      decoration: BoxDecoration(color: engineColor, shape: BoxShape.circle),
                    ),
                    const SizedBox(width: 5),
                    Text(
                      engineLabel,
                      style: TextStyle(
                        fontSize: 11.5,
                        fontWeight: t.wSemiBold,
                        fontVariations: t.varSemiBold,
                        color: engineColor,
                      ),
                    ),
                  ],
                ),
              ),
              Container(
                padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 3),
                decoration: BoxDecoration(color: modeBg, borderRadius: BorderRadius.circular(6)),
                child: Text(
                  sidecarModeLabel,
                  style: TextStyle(
                    fontSize: 11.5,
                    fontWeight: t.wSemiBold,
                    fontVariations: t.varSemiBold,
                    color: modeFg,
                  ),
                ),
              ),
              Text(
                '策略 $activeStratLabel$tfPart · ${pol.exchange.toUpperCase()}$hbPart$pollPart',
                style: TextStyle(
                  fontSize: 12,
                  fontWeight: t.wMedium,
                  fontVariations: t.varMedium,
                  color: t.textSecondary,
                ),
              ),
            ],
          ),
          const SizedBox(height: 8),
          Wrap(
            spacing: 8,
            runSpacing: 6,
            children: [
              WinButton(
                variant: pol.killSwitchActive ? WinButtonVariant.standard : WinButtonVariant.danger,
                height: 28,
                icon: pol.killSwitchActive ? Icons.play_circle_outline_rounded : Icons.emergency_rounded,
                label: pol.killSwitchActive ? '恢复交易' : '一键暂停全部交易',
                onPressed: busy ? null : () => _confirmKillSwitch(pol),
              ),
              WinButton(
                variant: WinButtonVariant.standard,
                height: 28,
                icon: Icons.tune_rounded,
                label: '风险限制',
                onPressed: busy
                    ? null
                    : () => widget.onOpenQuantSettings != null
                        ? widget.onOpenQuantSettings!()
                        : _openRiskEditor(pol),
              ),
              WinButton(
                variant: WinButtonVariant.standard,
                height: 28,
                icon: Icons.cable_rounded,
                label: '券商连接',
                onPressed: busy
                    ? null
                    : () => widget.onOpenQuantSettings != null
                        ? widget.onOpenQuantSettings!()
                        : _openConnectorsDialog(),
              ),
              if (data.sidecarConfigured) ...[
                WinButton(
                  variant: isRunning ? WinButtonVariant.subtle : WinButtonVariant.accent,
                  height: 28,
                  icon: Icons.play_arrow_rounded,
                  label: isRunning ? '运行中' : '启动',
                  onPressed: (busy || pol.killSwitchActive || isRunning) ? null : () => _sendControl('start'),
                ),
                WinButton(
                  variant: isRunning ? WinButtonVariant.standard : WinButtonVariant.subtle,
                  height: 28,
                  icon: Icons.stop_rounded,
                  label: isStopped ? '已暂停' : '暂停',
                  onPressed: (busy || isStopped) ? null : () => _sendControl('stop'),
                ),
              ],
            ],
          ),
          if (data.policyMismatches.isNotEmpty) ...[
            const SizedBox(height: 8),
            Container(
              width: double.infinity,
              padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 7),
              decoration: BoxDecoration(
                color: (hasCriticalDryRunConflict ? t.danger : t.amber).withValues(alpha: 0.10),
                borderRadius: BorderRadius.circular(6),
                border: Border.all(
                  color: (hasCriticalDryRunConflict ? t.danger : t.amber).withValues(alpha: 0.35),
                ),
              ),
              child: Wrap(
                spacing: 10,
                runSpacing: 6,
                crossAxisAlignment: WrapCrossAlignment.center,
                children: [
                  Text(
                    '当前设置与实际运行的加密交易引擎不一致：${data.policyMismatches.join('；')}（切换策略需在交易服务中重新加载）',
                    style: TextStyle(
                      fontSize: 11.5,
                      fontWeight: t.wMedium,
                      fontVariations: t.varMedium,
                      color: hasCriticalDryRunConflict ? t.danger : t.amber,
                    ),
                  ),
                  if (data.strategyRunning.isNotEmpty && data.strategyRunning != pol.activeStrategy)
                    WinButton(
                      variant: WinButtonVariant.subtle,
                      height: 24,
                      label: '同步当前策略名',
                      onPressed: busy
                          ? null
                          : () async {
                              try {
                                await widget.capital.saveQuantRisk(
                                  pol.copyWith(activeStrategy: data.strategyRunning),
                                );
                                widget.onShowToast('已同步策略名称至 ${data.strategyRunning}');
                              } catch (e) {
                                widget.onShowToast('同步失败：$e');
                              }
                            },
                    ),
                ],
              ),
            ),
          ],
        ],
      ),
    );
  }

  Widget _buildSignalsCard(BuildContext context, List<QuantSignalCandidate> signals) {
    final t = context.intelTokens;
    return CapitalPanelCard(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Expanded(
                child: Text(
                  '加密市场异动信号',
                  style: TextStyle(
                    fontSize: 13.5,
                    fontWeight: t.wSemiBold,
                    fontVariations: t.varSemiBold,
                    color: t.textPrimary,
                  ),
                ),
              ),
              CapitalBadge(text: '${signals.length} 条信号'),
            ],
          ),
          const SizedBox(height: 8),
          if (signals.isEmpty)
            Padding(
              padding: const EdgeInsets.symmetric(vertical: 12),
              child: Text(
                '当前各主流币种资金费率与 1H 主动净流入处于中性平衡区间（尚未触发极端信号）。',
                style: TextStyle(fontSize: 12.5, color: t.textSecondary),
              ),
            )
          else
            for (final sig in signals)
              Padding(
                padding: const EdgeInsets.symmetric(vertical: 5),
                child: Container(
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
                          Text(
                            sig.symbol,
                            style: TextStyle(
                              fontSize: 13.5,
                              fontWeight: t.wSemiBold,
                              fontVariations: t.varSemiBold,
                              color: t.textPrimary,
                            ),
                          ),
                          CapitalBadge(
                            text: sig.actionLabel,
                            fg: sig.action == 'overheat_caution' ? capitalInflowColor(context) : t.accent,
                            bg: (sig.action == 'overheat_caution' ? capitalInflowColor(context) : t.accent)
                                .withValues(alpha: 0.12),
                          ),
                          Text(
                            '评分 ${sig.strengthScore} · ${fmtCryptoPrice(sig.priceUsd)}',
                            style: TextStyle(fontSize: 12, color: t.textSecondary),
                          ),
                        ],
                      ),
                      const SizedBox(height: 4),
                      Text(
                        sig.rationale,
                        style: TextStyle(
                          fontSize: 12,
                          fontWeight: t.wRegular,
                          fontVariations: t.varRegular,
                          color: t.textSecondary,
                        ),
                      ),
                    ],
                  ),
                ),
              ),
        ],
      ),
    );
  }

  Widget _buildTradesAndSidecarCard(BuildContext context, QuantOverviewPayload data) {
    final t = context.intelTokens;
    return CapitalPanelCard(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Expanded(
                child: Text(
                  '加密自动交易持仓与监控币种',
                  style: TextStyle(
                    fontSize: 13.5,
                    fontWeight: t.wSemiBold,
                    fontVariations: t.varSemiBold,
                    color: t.textPrimary,
                  ),
                ),
              ),
              if (data.whitelist.isNotEmpty) CapitalBadge(text: '${data.whitelist.length} 个监控币种'),
            ],
          ),
          const SizedBox(height: 8),
          if (!data.sidecarConfigured || !data.sidecarConnected)
            Container(
              padding: const EdgeInsets.all(10),
              decoration: BoxDecoration(
                color: t.surfaceLow,
                borderRadius: BorderRadius.circular(8),
                border: Border.all(color: t.borderSubtle),
              ),
              child: Text(
                data.sidecarConfigured
                    ? '已配置加密自动交易服务，当前暂时无法连接（${data.sidecarError.isNotEmpty ? data.sidecarError : data.sidecarState}）。请检查服务是否已启动。'
                    : '尚未连接外部加密自动交易服务，当前仅监测异动信号并展示策略说明。需要模拟自动交易时，可在设置页「券商与交易所连接」中接入。',
                style: TextStyle(fontSize: 12, height: 1.5, color: t.textSecondary),
              ),
            )
          else if (data.openTrades.isEmpty)
            Text(
              data.sidecarState == 'stopped'
                  ? '加密自动交易已暂停，目前不再寻找新买入机会。'
                  : '加密自动交易运行中（每 ${data.timeframe.isNotEmpty ? data.timeframe : '1小时'} 检查一次行情），当前空仓等待机会。',
              style: TextStyle(fontSize: 12.5, color: t.textSecondary),
            )
          else
            for (final tr in data.openTrades)
              Padding(
                padding: const EdgeInsets.symmetric(vertical: 4),
                child: Row(
                  children: [
                    Expanded(
                      child: Column(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          Text(
                            '${tr.pair} (${tr.side})',
                            style: TextStyle(
                              fontSize: 12.5,
                              fontWeight: t.wSemiBold,
                              fontVariations: t.varSemiBold,
                              color: t.textPrimary,
                            ),
                          ),
                          Text(
                            '开仓 ${fmtCryptoPrice(tr.openRate)} · 现价 ${fmtCryptoPrice(tr.currentRate)} · 仓位 \$${tr.stakeUsd.toStringAsFixed(0)}',
                            style: TextStyle(fontSize: 11.5, color: t.textTertiary),
                          ),
                        ],
                      ),
                    ),
                    Text(
                      '${tr.profitUsd >= 0 ? '+' : ''}${tr.profitUsd.toStringAsFixed(2)}U (${(tr.profitRatio * 100).toStringAsFixed(2)}%)',
                      style: TextStyle(
                        fontSize: 12.5,
                        fontWeight: t.wSemiBold,
                        fontVariations: t.varSemiBold,
                        color: capitalFlowColor(tr.profitUsd, context),
                      ),
                    ),
                  ],
                ),
              ),
          if (data.whitelist.isNotEmpty) ...[
            const SizedBox(height: 10),
            Wrap(
              spacing: 5,
              runSpacing: 5,
              children: [
                for (final pair in data.whitelist)
                  CapitalBadge(text: pair.replaceAll(':USDT', '')),
              ],
            ),
          ],
        ],
      ),
    );
  }

  Widget _buildRecentTradesCard(BuildContext context, QuantOverviewPayload data) {
    final t = context.intelTokens;
    return CapitalPanelCard(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Expanded(
                child: Text(
                  '已完成交易记录',
                  style: TextStyle(
                    fontSize: 13.5,
                    fontWeight: t.wSemiBold,
                    fontVariations: t.varSemiBold,
                    color: t.textPrimary,
                  ),
                ),
              ),
              CapitalBadge(text: '${data.recentTrades.length} 笔已平仓'),
            ],
          ),
          const SizedBox(height: 8),
          if (data.recentTrades.isEmpty)
            Text(
              '暂无已平仓模拟订单。当前策略为低频稳健趋势突破（90 天约 16 次出手），触发开平仓后会在此实时记录收益与退出原因。',
              style: TextStyle(fontSize: 12, height: 1.45, color: t.textSecondary),
            )
          else
            for (final tr in data.recentTrades.take(10))
              Padding(
                padding: const EdgeInsets.symmetric(vertical: 4),
                child: Row(
                  children: [
                    Expanded(
                      child: Column(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          Text(
                            '${tr.pair.replaceAll(':USDT', '')} (${tr.side}) · ${tr.exitReason.isNotEmpty ? tr.exitReason : 'closed'}',
                            maxLines: 1,
                            overflow: TextOverflow.ellipsis,
                            style: TextStyle(
                              fontSize: 12.5,
                              fontWeight: t.wSemiBold,
                              fontVariations: t.varSemiBold,
                              color: t.textPrimary,
                            ),
                          ),
                          Text(
                            '${fmtCryptoPrice(tr.openRate)} → ${fmtCryptoPrice(tr.closeRate)} · ${tr.closeDate}',
                            maxLines: 1,
                            overflow: TextOverflow.ellipsis,
                            style: TextStyle(fontSize: 11.5, color: t.textTertiary),
                          ),
                        ],
                      ),
                    ),
                    const SizedBox(width: 8),
                    Text(
                      '${tr.profitUsd >= 0 ? '+' : ''}${tr.profitUsd.toStringAsFixed(2)}U (${(tr.profitRatio * 100).toStringAsFixed(2)}%)',
                      style: TextStyle(
                        fontSize: 12.5,
                        fontWeight: t.wSemiBold,
                        fontVariations: t.varSemiBold,
                        color: capitalFlowColor(tr.profitUsd, context),
                      ),
                    ),
                  ],
                ),
              ),
        ],
      ),
    );
  }

  Widget _buildLiveLogsCard(BuildContext context, QuantOverviewPayload data) {
    final t = context.intelTokens;
    return CapitalPanelCard(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Expanded(
                child: Text(
                  '后台运行记录（每 15 秒刷新）',
                  style: TextStyle(
                    fontSize: 13.5,
                    fontWeight: t.wSemiBold,
                    fontVariations: t.varSemiBold,
                    color: t.textPrimary,
                  ),
                ),
              ),
              if (data.lastHeartbeat.isNotEmpty)
                CapitalBadge(text: '心跳 ${data.lastHeartbeat}'),
            ],
          ),
          const SizedBox(height: 8),
          if (data.recentLogs.isEmpty)
            Text(
              '暂无后台运行记录（连接自动交易服务后会自动记录运行状态）。',
              style: TextStyle(fontSize: 12, color: t.textSecondary),
            )
          else
            Container(
              padding: const EdgeInsets.all(8),
              decoration: BoxDecoration(
                color: t.surfaceLow,
                borderRadius: BorderRadius.circular(8),
                border: Border.all(color: t.borderSubtle),
              ),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  for (final log in data.recentLogs.take(8))
                    Padding(
                      padding: const EdgeInsets.symmetric(vertical: 2.5),
                      child: Row(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          Text(
                            log.time,
                            style: TextStyle(
                              fontSize: 11,
                              color: t.textTertiary,
                              fontFeatures: const [FontFeature.tabularFigures()],
                            ),
                          ),
                          const SizedBox(width: 6),
                          Expanded(
                            child: Text(
                              log.message,
                              maxLines: 2,
                              overflow: TextOverflow.ellipsis,
                              style: TextStyle(
                                fontSize: 11.5,
                                color: log.level == 'ERROR' || log.level == 'WARNING'
                                    ? t.amber
                                    : t.textSecondary,
                              ),
                            ),
                          ),
                        ],
                      ),
                    ),
                ],
              ),
            ),
        ],
      ),
    );
  }

  Widget _buildStrategiesCard(BuildContext context, List<QuantStrategyTemplate> strategies, QuantRiskPolicy pol) {
    final t = context.intelTokens;
    return CapitalPanelCard(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(
            '可选策略模板',
            style: TextStyle(
              fontSize: 13.5,
              fontWeight: t.wSemiBold,
              fontVariations: t.varSemiBold,
              color: t.textPrimary,
            ),
          ),
          const SizedBox(height: 8),
          for (final st in strategies)
            Padding(
              padding: const EdgeInsets.only(bottom: 8),
              child: Container(
                padding: const EdgeInsets.all(11),
                decoration: BoxDecoration(
                  color: st.id == pol.activeStrategy ? t.accentSoft : t.surfaceLow,
                  borderRadius: BorderRadius.circular(8),
                  border: Border.all(
                    color: st.id == pol.activeStrategy ? t.accent : t.borderSubtle,
                  ),
                ),
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Row(
                      children: [
                        Expanded(
                          child: Text(
                            st.name,
                            style: TextStyle(
                              fontSize: 13,
                              fontWeight: t.wSemiBold,
                              fontVariations: t.varSemiBold,
                              color: t.textPrimary,
                            ),
                          ),
                        ),
                        CapitalBadge(text: st.timeframe),
                        const SizedBox(width: 4),
                        CapitalBadge(text: st.style),
                      ],
                    ),
                    const SizedBox(height: 4),
                    Text(
                      '来源：${st.sourceRepo} · ${st.riskLevel}',
                      style: TextStyle(fontSize: 11.5, color: t.textTertiary),
                    ),
                    const SizedBox(height: 5),
                    Text(
                      st.description,
                      style: TextStyle(fontSize: 12, height: 1.45, color: t.textSecondary),
                    ),
                    const SizedBox(height: 8),
                    Wrap(
                      spacing: 8,
                      runSpacing: 6,
                      children: [
                        WinButton(
                          variant: st.id == pol.activeStrategy ? WinButtonVariant.standard : WinButtonVariant.accent,
                          height: 26,
                          label: st.id == pol.activeStrategy ? '当前已选中' : '设为活跃策略',
                          onPressed: (st.id == pol.activeStrategy || widget.capital.mutatingQuant)
                              ? null
                              : () => _activateStrategy(pol, st.id),
                        ),
                        WinButton(
                          variant: WinButtonVariant.subtle,
                          height: 26,
                          icon: Icons.open_in_new_rounded,
                          label: 'GitHub',
                          onPressed: () => safeLaunchExternalUrl(st.repoUrl, httpsOnly: true),
                        ),
                      ],
                    ),
                  ],
                ),
              ),
            ),
        ],
      ),
    );
  }
}

class _RiskEditorForm extends StatefulWidget {
  const _RiskEditorForm({
    required this.initial,
    required this.isDesktop,
    required this.onSave,
  });

  final QuantRiskPolicy initial;
  final bool isDesktop;
  final Future<void> Function(QuantRiskPolicy next) onSave;

  @override
  State<_RiskEditorForm> createState() => _RiskEditorFormState();
}

class _RiskEditorFormState extends State<_RiskEditorForm> {
  late bool _dryRun = widget.initial.dryRunOnly;
  late final TextEditingController _maxTradesCtrl =
      TextEditingController(text: '${widget.initial.maxOpenTrades}');
  late final TextEditingController _maxStakeCtrl =
      TextEditingController(text: widget.initial.maxStakeUsd.toStringAsFixed(0));
  late final TextEditingController _dailyLossCtrl =
      TextEditingController(text: widget.initial.maxDailyLossPct.toStringAsFixed(1));
  late final TextEditingController _drawdownCtrl =
      TextEditingController(text: widget.initial.maxDrawdownPct.toStringAsFixed(1));
  bool _saving = false;

  @override
  void dispose() {
    _maxTradesCtrl.dispose();
    _maxStakeCtrl.dispose();
    _dailyLossCtrl.dispose();
    _drawdownCtrl.dispose();
    super.dispose();
  }

  Future<void> _submit() async {
    if (_saving) return;
    setState(() => _saving = true);
    try {
      final next = widget.initial.copyWith(
        dryRunOnly: _dryRun,
        maxOpenTrades: int.tryParse(_maxTradesCtrl.text.trim()) ?? widget.initial.maxOpenTrades,
        maxStakeUsd: double.tryParse(_maxStakeCtrl.text.trim()) ?? widget.initial.maxStakeUsd,
        maxDailyLossPct: double.tryParse(_dailyLossCtrl.text.trim()) ?? widget.initial.maxDailyLossPct,
        maxDrawdownPct: double.tryParse(_drawdownCtrl.text.trim()) ?? widget.initial.maxDrawdownPct,
      );
      await widget.onSave(next);
      if (mounted) Navigator.of(context).pop();
    } finally {
      if (mounted) setState(() => _saving = false);
    }
  }

  Widget _labeledInput(BuildContext context, String label, TextEditingController ctrl) {
    final t = context.intelTokens;
    if (widget.isDesktop) {
      return Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(
            label,
            style: TextStyle(fontSize: 12, fontWeight: t.wMedium, fontVariations: t.varMedium, color: t.textSecondary),
          ),
          const SizedBox(height: 4),
          WinTextBox(controller: ctrl, placeholder: label),
        ],
      );
    }
    return TextField(
      controller: ctrl,
      keyboardType: const TextInputType.numberWithOptions(decimal: true),
      decoration: InputDecoration(
        labelText: label,
        isDense: true,
        border: OutlineInputBorder(borderRadius: BorderRadius.circular(12)),
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    return Column(
      mainAxisSize: MainAxisSize.min,
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Row(
          children: [
            Expanded(
              child: Text(
                '仅模拟交易（关闭后可能动用真钱）',
                style: TextStyle(fontSize: 13, fontWeight: t.wMedium, fontVariations: t.varMedium, color: t.textPrimary),
              ),
            ),
            if (widget.isDesktop)
              WinToggleSwitch(
                value: _dryRun,
                onChanged: (v) => setState(() => _dryRun = v),
              )
            else
              Switch.adaptive(
                value: _dryRun,
                activeTrackColor: t.accent,
                onChanged: (v) => setState(() => _dryRun = v),
              ),
          ],
        ),
        const SizedBox(height: 10),
        _labeledInput(context, '最多同时持有几只 (1-10)', _maxTradesCtrl),
        const SizedBox(height: 10),
        _labeledInput(context, '单笔最多投入 (美元)', _maxStakeCtrl),
        const SizedBox(height: 10),
        _labeledInput(context, '单日最多亏损 (%)', _dailyLossCtrl),
        const SizedBox(height: 10),
        _labeledInput(context, '总回撤暂停线 (%)', _drawdownCtrl),
        const SizedBox(height: 16),
        Row(
          mainAxisAlignment: MainAxisAlignment.end,
          children: [
            if (widget.isDesktop) ...[
              WinButton(
                variant: WinButtonVariant.subtle,
                label: '取消',
                onPressed: () => Navigator.of(context).pop(),
              ),
              const SizedBox(width: 8),
              WinButton(
                variant: WinButtonVariant.accent,
                label: _saving ? '保存中…' : '保存上限设置',
                onPressed: _saving ? null : _submit,
              ),
            ] else ...[
              TextButton(
                onPressed: () => Navigator.of(context).pop(),
                child: const Text('取消'),
              ),
              const SizedBox(width: 8),
              FilledButton(
                onPressed: _saving ? null : _submit,
                child: Text(_saving ? '保存中…' : '保存上限设置'),
              ),
            ],
          ],
        ),
      ],
    );
  }
}

class _RiskEditorDialog extends StatelessWidget {
  const _RiskEditorDialog({
    required this.initial,
    required this.isDesktop,
    required this.onSave,
  });

  final QuantRiskPolicy initial;
  final bool isDesktop;
  final Future<void> Function(QuantRiskPolicy next) onSave;

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    return Dialog(
      backgroundColor: t.layerBg,
      surfaceTintColor: Colors.transparent,
      shape: RoundedRectangleBorder(
        borderRadius: BorderRadius.circular(10),
        side: BorderSide(color: t.borderSubtle),
      ),
      child: ConstrainedBox(
        constraints: const BoxConstraints(maxWidth: 440),
        child: Padding(
          padding: const EdgeInsets.fromLTRB(20, 18, 20, 16),
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Text(
                '风险控制上限',
                style: TextStyle(fontSize: 16, fontWeight: t.wSemiBold, fontVariations: t.varSemiBold, color: t.textPrimary),
              ),
              const SizedBox(height: 12),
              _RiskEditorForm(initial: initial, isDesktop: true, onSave: onSave),
            ],
          ),
        ),
      ),
    );
  }
}

class _RiskEditorSheet extends StatelessWidget {
  const _RiskEditorSheet({
    required this.initial,
    required this.onSave,
  });

  final QuantRiskPolicy initial;
  final Future<void> Function(QuantRiskPolicy next) onSave;

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    return Container(
      decoration: BoxDecoration(
        color: t.layerBg,
        borderRadius: BorderRadius.vertical(top: Radius.circular(t.sheetRadius)),
      ),
      padding: EdgeInsets.fromLTRB(
        20,
        16,
        20,
        math.max(MediaQuery.viewInsetsOf(context).bottom, MediaQuery.paddingOf(context).bottom) + 16,
      ),
      child: SingleChildScrollView(
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Text(
              '风险控制上限',
              style: TextStyle(fontSize: 17, fontWeight: t.wSemiBold, fontVariations: t.varSemiBold, color: t.textPrimary),
            ),
            const SizedBox(height: 12),
            _RiskEditorForm(initial: initial, isDesktop: false, onSave: onSave),
          ],
        ),
      ),
    );
  }
}
