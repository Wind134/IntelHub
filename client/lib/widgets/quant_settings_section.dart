import 'dart:async';

import 'package:flutter/material.dart';

import '../core/models.dart';
import '../core/quant_models.dart';
import '../desktop/winui_controls.dart';
import '../design/design_tokens.dart';
import '../design/motion_physics.dart';
import '../state/capital_store.dart';
import '../state/workspace_store.dart';
import 'quant_connectors_dialog.dart';
import 'symbol_lookup_input_card.dart';

/// Unified Quant Trading Settings section embedded into SettingsView (desktop 2-col / mobile 1-col).
class QuantSettingsSection extends StatefulWidget {
  const QuantSettingsSection({
    super.key,
    required this.store,
    required this.capital,
    required this.isDesktop,
    required this.onShowToast,
  });

  final IntelWorkspaceStore store;
  final CapitalStore capital;
  final bool isDesktop;
  final void Function(String message, {String? actionLabel, VoidCallback? onAction}) onShowToast;

  @override
  State<QuantSettingsSection> createState() => _QuantSettingsSectionState();
}

class _QuantSettingsSectionState extends State<QuantSettingsSection> {
  final TextEditingController _maxTradesCtrl = TextEditingController();
  final TextEditingController _maxStakeCtrl = TextEditingController();
  final TextEditingController _maxDailyLossCtrl = TextEditingController();
  final TextEditingController _maxDrawdownCtrl = TextEditingController();
  final TextEditingController _strategyCtrl = TextEditingController();
  int _syncedUpdatedAt = -1;
  bool _savingRisk = false;

  @override
  void initState() {
    super.initState();
    widget.capital.addListener(_onCapitalChanged);
    _syncControllers(widget.capital.quantData?.policy);
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted) return;
      unawaited(widget.capital.ensureQuantLoaded());
      unawaited(widget.capital.loadQuantConnectors().catchError((_) => const <QuantConnectorSummary>[]));
      if (widget.store.stockWatchlist.isEmpty && !widget.store.loadingStockWatchlist) {
        unawaited(widget.store.loadStockWatchlist());
      }
    });
  }

  void _onCapitalChanged() {
    _syncControllers(widget.capital.quantData?.policy);
  }

  void _syncControllers(QuantRiskPolicy? pol) {
    if (pol == null) return;
    if (_syncedUpdatedAt == pol.updatedAt) return;
    _syncedUpdatedAt = pol.updatedAt;
    _maxTradesCtrl.text = pol.maxOpenTrades.toString();
    _maxStakeCtrl.text = pol.maxStakeUsd.toStringAsFixed(0);
    _maxDailyLossCtrl.text = pol.maxDailyLossPct.toStringAsFixed(1);
    _maxDrawdownCtrl.text = pol.maxDrawdownPct.toStringAsFixed(1);
    _strategyCtrl.text = pol.activeStrategy;
  }

  @override
  void dispose() {
    widget.capital.removeListener(_onCapitalChanged);
    _maxTradesCtrl.dispose();
    _maxStakeCtrl.dispose();
    _maxDailyLossCtrl.dispose();
    _maxDrawdownCtrl.dispose();
    _strategyCtrl.dispose();
    super.dispose();
  }

  Future<void> _updatePolicy(QuantRiskPolicy next, String okMsg) async {
    setState(() => _savingRisk = true);
    try {
      await widget.capital.saveQuantRisk(next);
      _syncedUpdatedAt = -1;
      if (mounted) widget.onShowToast(okMsg);
    } catch (e) {
      if (mounted) widget.onShowToast('保存失败：$e');
    } finally {
      if (mounted) setState(() => _savingRisk = false);
    }
  }

  Future<void> _confirmToggleDryRun(QuantRiskPolicy pol, bool nextDryRun) async {
    if (nextDryRun) {
      await _updatePolicy(pol.copyWith(dryRunOnly: true), '已开启仅模拟盘总锁 (Dry-Run Only)');
      return;
    }
    final ok = await showIntelDialog<bool>(
      context: context,
      isDesktop: widget.isDesktop,
      barrierColor: Colors.black.withValues(alpha: 0.36),
      builder: (ctx) => AlertDialog(
        title: const Text('关闭仅模拟盘总锁？'),
        content: const Text('关闭后若接入了实盘通道，系统将允许提交实盘意图（仍受单笔风控与实盘人工审批锁保护）。请确认已核验账户与风控参数。'),
        actions: [
          TextButton(onPressed: () => Navigator.of(ctx).pop(false), child: const Text('取消')),
          FilledButton(onPressed: () => Navigator.of(ctx).pop(true), child: const Text('确认关闭')),
        ],
      ),
    );
    if (ok == true && mounted) {
      await _updatePolicy(pol.copyWith(dryRunOnly: false), '已关闭仅模拟盘总锁，请谨慎操作');
    }
  }

  Future<void> _saveGuardrails(QuantRiskPolicy pol) async {
    final next = pol.copyWith(
      maxOpenTrades: int.tryParse(_maxTradesCtrl.text.trim()) ?? pol.maxOpenTrades,
      maxStakeUsd: double.tryParse(_maxStakeCtrl.text.trim()) ?? pol.maxStakeUsd,
      maxDailyLossPct: double.tryParse(_maxDailyLossCtrl.text.trim()) ?? pol.maxDailyLossPct,
      maxDrawdownPct: double.tryParse(_maxDrawdownCtrl.text.trim()) ?? pol.maxDrawdownPct,
      activeStrategy: _strategyCtrl.text.trim().isNotEmpty ? _strategyCtrl.text.trim() : pol.activeStrategy,
    );
    await _updatePolicy(next, '全局风控护栏参数已保存');
  }

  Widget _card(IntelDesignTokens t, {required String title, required IconData icon, required Widget child}) {
    return Container(
      padding: const EdgeInsets.all(14),
      decoration: BoxDecoration(
        color: t.cardBg,
        borderRadius: BorderRadius.circular(widget.isDesktop ? 8 : 14),
        border: Border.all(color: t.borderSubtle),
      ),
      child: Material(
        type: MaterialType.transparency,
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Row(
              children: [
                Icon(icon, size: 17, color: t.accent),
                const SizedBox(width: 7),
                Expanded(
                  child: Text(
                    title,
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
            const SizedBox(height: 10),
            child,
          ],
        ),
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;

    return ListenableBuilder(
      listenable: Listenable.merge([widget.capital, widget.store]),
      builder: (context, _) {
        final loadedPol = widget.capital.quantData?.policy;
        final pol = loadedPol ?? const QuantRiskPolicy();
        final polReady = loadedPol != null;
        final controlsDisabled = _savingRisk || !polReady;

        final watchByMkt = <String, List<StockWatchItem>>{};
        for (final it in widget.store.stockWatchlist) {
          watchByMkt.putIfAbsent(it.market.toUpperCase(), () => []).add(it);
        }

        final execCard = _card(
          t,
          title: '交易执行模式',
          icon: Icons.bolt_rounded,
          child: Column(
            children: [
              if (!polReady)
                Padding(
                  padding: const EdgeInsets.only(bottom: 8),
                  child: Row(
                    children: [
                      const SizedBox(width: 14, height: 14, child: CircularProgressIndicator(strokeWidth: 2)),
                      const SizedBox(width: 8),
                      Expanded(
                        child: Text(
                          widget.capital.error ?? '正在加载服务端风控策略，加载完成前暂禁修改',
                          style: TextStyle(fontSize: 11.5, color: t.textSecondary),
                        ),
                      ),
                    ],
                  ),
                ),
              SwitchListTile(
                contentPadding: EdgeInsets.zero,
                title: const Text('模拟盘自动执行', style: TextStyle(fontSize: 13)),
                subtitle: const Text('模拟盘/Paper 策略信号直接自动成交，不弹人工审批', style: TextStyle(fontSize: 11.5)),
                value: pol.paperAutoExecute,
                onChanged: controlsDisabled
                    ? null
                    : (v) => _updatePolicy(
                          pol.copyWith(paperAutoExecute: v),
                          v ? '已开启模拟盘自动执行' : '已切换模拟盘为人工审批',
                        ),
              ),
              SwitchListTile(
                contentPadding: EdgeInsets.zero,
                title: const Text('硬止损自动执行', style: TextStyle(fontSize: 13)),
                subtitle: const Text('触及硬止损自动平仓，防止 TTL 过期扛单死锁', style: TextStyle(fontSize: 11.5)),
                value: pol.autoExecuteEmergencyStop,
                onChanged: controlsDisabled
                    ? null
                    : (v) => _updatePolicy(
                          pol.copyWith(autoExecuteEmergencyStop: v),
                          v ? '已开启硬止损自动执行' : '已关闭硬止损自动执行',
                        ),
              ),
              SwitchListTile(
                contentPadding: EdgeInsets.zero,
                title: const Text('实盘人工审批确认', style: TextStyle(fontSize: 13)),
                subtitle: const Text('实盘 (REAL) 普通开平仓必须走 5 分钟 TTL 人工审批', style: TextStyle(fontSize: 11.5)),
                value: pol.realRequireApproval,
                onChanged: controlsDisabled
                    ? null
                    : (v) => _updatePolicy(
                          pol.copyWith(realRequireApproval: v),
                          v ? '已开启实盘人工审批保护' : '已关闭实盘人工审批',
                        ),
              ),
              SwitchListTile(
                contentPadding: EdgeInsets.zero,
                title: const Text('仅模拟盘总锁 (Dry-Run Only)', style: TextStyle(fontSize: 13)),
                subtitle: const Text('开启时全局禁止任何实盘下单', style: TextStyle(fontSize: 11.5)),
                value: pol.dryRunOnly,
                onChanged: controlsDisabled ? null : (v) => _confirmToggleDryRun(pol, v),
              ),
            ],
          ),
        );

        final riskCard = _card(
          t,
          title: '全局风控护栏参数',
          icon: Icons.shield_outlined,
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Wrap(
                spacing: 8,
                runSpacing: 8,
                children: [
                  SizedBox(
                    width: 140,
                    child: TextField(
                      controller: _maxTradesCtrl,
                      keyboardType: TextInputType.number,
                      decoration: const InputDecoration(isDense: true, labelText: '最大同时持仓', border: OutlineInputBorder()),
                    ),
                  ),
                  SizedBox(
                    width: 140,
                    child: TextField(
                      controller: _maxStakeCtrl,
                      keyboardType: const TextInputType.numberWithOptions(decimal: true),
                      decoration: const InputDecoration(isDense: true, labelText: '单笔最大仓位(USD)', border: OutlineInputBorder()),
                    ),
                  ),
                  SizedBox(
                    width: 140,
                    child: TextField(
                      controller: _maxDailyLossCtrl,
                      keyboardType: const TextInputType.numberWithOptions(decimal: true),
                      decoration: const InputDecoration(isDense: true, labelText: '单日最大亏损(%)', border: OutlineInputBorder()),
                    ),
                  ),
                  SizedBox(
                    width: 140,
                    child: TextField(
                      controller: _maxDrawdownCtrl,
                      keyboardType: const TextInputType.numberWithOptions(decimal: true),
                      decoration: const InputDecoration(isDense: true, labelText: '最大回撤熔断(%)', border: OutlineInputBorder()),
                    ),
                  ),
                ],
              ),
              const SizedBox(height: 8),
              TextField(
                controller: _strategyCtrl,
                decoration: const InputDecoration(isDense: true, labelText: 'Freqtrade 目标策略名', border: OutlineInputBorder()),
              ),
              const SizedBox(height: 10),
              Align(
                alignment: Alignment.centerRight,
                child: widget.isDesktop
                    ? WinButton(
                        variant: WinButtonVariant.accent,
                        label: _savingRisk ? '保存中…' : '保存风控参数',
                        onPressed: controlsDisabled ? null : () => _saveGuardrails(pol),
                      )
                    : FilledButton(
                        onPressed: controlsDisabled ? null : () => _saveGuardrails(pol),
                        child: Text(_savingRisk ? '保存中…' : '保存风控参数'),
                      ),
              ),
            ],
          ),
        );

        final watchlistCard = _card(
          t,
          title: '自选关注标的（代码实时核验）',
          icon: Icons.star_outline_rounded,
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Text(
                '添加后自动同步至后台行情预热、量化策略扫描、量化工作台快捷栏及个股公告推送。',
                style: TextStyle(fontSize: 11.5, color: t.textSecondary),
              ),
              const SizedBox(height: 10),
              SymbolLookupInputCard(
                api: widget.store.api,
                isDesktop: widget.isDesktop,
                onConfirmAdd: (verified) async {
                  try {
                    final item = await widget.store.addStockWatchItem(
                      symbol: verified.code,
                      market: verified.market.toLowerCase(),
                      name: verified.name,
                    );
                    if (mounted) widget.onShowToast('已加入自选：${item.marketLabel} ${item.symbol}');
                  } catch (e) {
                    if (mounted) widget.onShowToast('加入自选失败：$e');
                    rethrow;
                  }
                },
              ),
              const SizedBox(height: 10),
              if (watchByMkt.isEmpty)
                Text('当前暂无自定义关注标的。', style: TextStyle(fontSize: 12, color: t.textTertiary))
              else
                for (final entry in watchByMkt.entries) ...[
                  Padding(
                    padding: const EdgeInsets.only(top: 6, bottom: 4),
                    child: Text(
                      entry.key == 'CN'
                          ? 'A 股'
                          : (entry.key == 'HK' ? '港股' : (entry.key == 'CRYPTO' ? '加密' : '美股')),
                      style: TextStyle(fontSize: 11.5, fontWeight: t.wSemiBold, color: t.textSecondary),
                    ),
                  ),
                  Wrap(
                    spacing: 6,
                    runSpacing: 6,
                    children: entry.value.map((it) {
                      return InputChip(
                        label: Text(
                          it.name.isNotEmpty ? '${it.name} (${it.symbol})' : it.symbol,
                          style: TextStyle(fontSize: 11.5, color: t.textPrimary),
                        ),
                        onDeleted: () async {
                          try {
                            await widget.store.deleteStockWatchItem(market: it.market, symbol: it.symbol);
                            if (mounted) widget.onShowToast('已移除 ${it.symbol}');
                          } catch (e) {
                            if (mounted) widget.onShowToast('移除失败：$e');
                          }
                        },
                      );
                    }).toList(),
                  ),
                ],
            ],
          ),
        );

        final connectorsCard = _card(
          t,
          title: '执行与行情通道配置',
          icon: Icons.cable_rounded,
          child: QuantConnectorsDialog(
            embedded: true,
            isDesktop: widget.isDesktop,
            initialConnectors: widget.capital.quantConnectors,
            onSave: widget.capital.saveQuantConnector,
            onTest: (broker, body) => widget.capital.testQuantConnector(broker, body: body),
            onSyncFutuSubscriptions: widget.capital.syncFutuSubscriptions,
          ),
        );

        final notifCard = _card(
          t,
          title: '量化通知与弹窗偏好',
          icon: Icons.notifications_active_outlined,
          child: Column(
            children: [
              SwitchListTile(
                contentPadding: EdgeInsets.zero,
                title: const Text('模拟盘自动成交通知', style: TextStyle(fontSize: 13)),
                subtitle: const Text('仅弹出轻量 Toast 提示，不弹窗阻塞', style: TextStyle(fontSize: 11.5)),
                value: widget.store.quantNotifyPaperAutoFill,
                onChanged: (v) => widget.store.setQuantNotificationPrefs(paperAutoFill: v),
              ),
              SwitchListTile(
                contentPadding: EdgeInsets.zero,
                title: const Text('待审批意图端内强弹窗', style: TextStyle(fontSize: 13)),
                subtitle: const Text('仅针对需要人工审批的 PENDING 意图弹出', style: TextStyle(fontSize: 11.5)),
                value: widget.store.quantPopupPendingApproval,
                onChanged: (v) => widget.store.setQuantNotificationPrefs(popupPendingApproval: v),
              ),
              SwitchListTile(
                contentPadding: EdgeInsets.zero,
                title: const Text('对账偏差与熔断推送', style: TextStyle(fontSize: 13)),
                subtitle: const Text('账户对账异常冻结或触发复盘时即时提醒', style: TextStyle(fontSize: 11.5)),
                value: widget.store.quantNotifyReconcileAlerts,
                onChanged: (v) => widget.store.setQuantNotificationPrefs(reconcileAlerts: v),
              ),
            ],
          ),
        );

        if (widget.isDesktop) {
          return Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Row(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Expanded(child: execCard),
                  const SizedBox(width: 12),
                  Expanded(child: riskCard),
                ],
              ),
              const SizedBox(height: 12),
              watchlistCard,
              const SizedBox(height: 12),
              Row(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Expanded(flex: 3, child: connectorsCard),
                  const SizedBox(width: 12),
                  Expanded(flex: 2, child: notifCard),
                ],
              ),
            ],
          );
        }

        return Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            execCard,
            const SizedBox(height: 10),
            riskCard,
            const SizedBox(height: 10),
            watchlistCard,
            const SizedBox(height: 10),
            connectorsCard,
            const SizedBox(height: 10),
            notifCard,
          ],
        );
      },
    );
  }
}
