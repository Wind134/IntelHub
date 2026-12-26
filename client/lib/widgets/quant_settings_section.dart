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

/// Unified Quant settings section matching SettingsView controls, copy, and motion standards.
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
      await _updatePolicy(pol.copyWith(dryRunOnly: true), '已开启仅模拟交易（禁止真钱下单）');
      return;
    }
    final t = context.intelTokens;
    const title = '关闭仅模拟交易保护？';
    const body = '关闭后，如果已连接实盘券商账户，系统将允许提交真实买卖订单（仍受单笔金额限制和手动确认保护）。请先确认账户与风险上限设置无误。';
    bool? ok;
    if (widget.isDesktop) {
      ok = await showWinContentDialog<bool>(
        context: context,
        title: title,
        maxWidth: 430,
        content: Text(
          body,
          style: TextStyle(fontSize: 13.5, height: 1.5, color: t.textSecondary),
        ),
        actions: [
          WinButton(
            variant: WinButtonVariant.subtle,
            label: '取消',
            onPressed: () => Navigator.of(context).pop(false),
          ),
          WinButton(
            variant: WinButtonVariant.danger,
            label: '确认关闭',
            onPressed: () => Navigator.of(context).pop(true),
          ),
        ],
      );
    } else {
      ok = await showIntelBottomSheet<bool>(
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
            MediaQuery.paddingOf(ctx).bottom + 18,
          ),
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Center(
                child: Container(
                  width: 36,
                  height: 4,
                  margin: const EdgeInsets.only(bottom: 14),
                  decoration: BoxDecoration(color: t.borderStrong, borderRadius: BorderRadius.circular(999)),
                ),
              ),
              Text(title, style: TextStyle(fontSize: 16.5, fontWeight: t.wSemiBold, fontVariations: t.varSemiBold, color: t.textPrimary)),
              const SizedBox(height: 10),
              Text(body, style: TextStyle(fontSize: 13.5, height: 1.5, color: t.textSecondary)),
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
                      style: FilledButton.styleFrom(backgroundColor: t.danger),
                      onPressed: () => Navigator.of(ctx).pop(true),
                      child: const Text('确认关闭'),
                    ),
                  ),
                ],
              ),
            ],
          ),
        ),
      );
    }
    if (ok == true && mounted) {
      await _updatePolicy(pol.copyWith(dryRunOnly: false), '已关闭仅模拟交易保护，请谨慎操作');
    }
  }

  Future<void> _saveRiskLimits(QuantRiskPolicy pol) async {
    final next = pol.copyWith(
      maxOpenTrades: int.tryParse(_maxTradesCtrl.text.trim()) ?? pol.maxOpenTrades,
      maxStakeUsd: double.tryParse(_maxStakeCtrl.text.trim()) ?? pol.maxStakeUsd,
      maxDailyLossPct: double.tryParse(_maxDailyLossCtrl.text.trim()) ?? pol.maxDailyLossPct,
      maxDrawdownPct: double.tryParse(_maxDrawdownCtrl.text.trim()) ?? pol.maxDrawdownPct,
      activeStrategy: _strategyCtrl.text.trim().isNotEmpty ? _strategyCtrl.text.trim() : pol.activeStrategy,
    );
    await _updatePolicy(next, '风险控制上限已保存');
  }

  Widget _sectionHeading(IntelDesignTokens t, String title) {
    return Padding(
      padding: const EdgeInsets.only(bottom: 8),
      child: Text(
        title,
        style: TextStyle(
          fontSize: 13,
          fontWeight: t.wSemiBold,
          fontVariations: t.varSemiBold,
          color: t.textPrimary,
        ),
      ),
    );
  }

  Widget _card(IntelDesignTokens t, {required String title, required IconData icon, required Widget child}) {
    return Container(
      padding: const EdgeInsets.all(14),
      decoration: BoxDecoration(
        color: t.cardBg,
        borderRadius: BorderRadius.circular(widget.isDesktop ? 8 : 16),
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

  Widget _toggleRow({
    required IconData icon,
    required String title,
    required String description,
    required bool value,
    required ValueChanged<bool>? onChanged,
  }) {
    if (widget.isDesktop) {
      return Padding(
        padding: const EdgeInsets.only(bottom: 6),
        child: WinSettingsRowCard(
          icon: icon,
          title: title,
          description: description,
          trailing: IgnorePointer(
            ignoring: onChanged == null,
            child: Opacity(
              opacity: onChanged == null ? 0.5 : 1.0,
              child: WinToggleSwitch(
                value: value,
                reducedMotion: widget.store.reducedMotion,
                onChanged: (v) {
                  if (onChanged != null) onChanged(v);
                },
              ),
            ),
          ),
        ),
      );
    }
    return SwitchListTile.adaptive(
      contentPadding: EdgeInsets.zero,
      title: Text(title, style: const TextStyle(fontSize: 13.5)),
      subtitle: Text(description, style: const TextStyle(fontSize: 12)),
      value: value,
      onChanged: onChanged == null
          ? null
          : (v) {
              IntelHaptics.selection();
              onChanged(v);
            },
    );
  }

  Widget _labeledInput(IntelDesignTokens t, String label, TextEditingController ctrl, {double width = 150}) {
    if (widget.isDesktop) {
      return SizedBox(
        width: width,
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Text(label, style: TextStyle(fontSize: 11.5, color: t.textSecondary)),
            const SizedBox(height: 4),
            WinTextBox(controller: ctrl, height: 32, placeholder: label),
          ],
        ),
      );
    }
    return SizedBox(
      width: width,
      child: TextField(
        controller: ctrl,
        keyboardType: const TextInputType.numberWithOptions(decimal: true),
        decoration: InputDecoration(
          isDense: true,
          labelText: label,
          border: OutlineInputBorder(borderRadius: BorderRadius.circular(12)),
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

        final execRows = [
          if (!polReady)
            Padding(
              padding: const EdgeInsets.only(bottom: 8),
              child: Row(
                children: [
                  const SizedBox(width: 14, height: 14, child: CircularProgressIndicator(strokeWidth: 2)),
                  const SizedBox(width: 8),
                  Expanded(
                    child: Text(
                      widget.capital.error ?? '正在读取当前交易设置，完成后即可修改',
                      style: TextStyle(fontSize: 11.5, color: t.textSecondary),
                    ),
                  ),
                ],
              ),
            ),
          _toggleRow(
            icon: Icons.bolt_rounded,
            title: '模拟盘自动下单',
            description: '模拟账户触发信号后直接记账成交，不用每次手动确认',
            value: pol.paperAutoExecute,
            onChanged: controlsDisabled
                ? null
                : (v) => _updatePolicy(
                      pol.copyWith(paperAutoExecute: v),
                      v ? '已开启模拟盘自动下单' : '已改为模拟盘需手动确认',
                    ),
          ),
          _toggleRow(
            icon: Icons.shield_outlined,
            title: '触发止损时自动卖出',
            description: '价格跌破止损线时立即自动卖出，避免来不及确认扩大亏损',
            value: pol.autoExecuteEmergencyStop,
            onChanged: controlsDisabled
                ? null
                : (v) => _updatePolicy(
                      pol.copyWith(autoExecuteEmergencyStop: v),
                      v ? '已开启止损自动卖出' : '已关闭止损自动卖出',
                    ),
          ),
          _toggleRow(
            icon: Icons.fact_check_outlined,
            title: '实盘下单前需手动确认',
            description: '真钱账户的买卖单必须经你确认（5 分钟内有效）才会提交',
            value: pol.realRequireApproval,
            onChanged: controlsDisabled
                ? null
                : (v) => _updatePolicy(
                      pol.copyWith(realRequireApproval: v),
                      v ? '已开启实盘手动确认保护' : '已关闭实盘手动确认保护',
                    ),
          ),
          _toggleRow(
            icon: Icons.lock_outline_rounded,
            title: '仅模拟交易（禁止真钱下单）',
            description: '开启后所有市场都只能模拟记账，绝不会动用真实资金',
            value: pol.dryRunOnly,
            onChanged: controlsDisabled ? null : (v) => _confirmToggleDryRun(pol, v),
          ),
        ];

        final execCard = widget.isDesktop
            ? Column(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  _sectionHeading(t, '下单方式'),
                  ...execRows,
                ],
              )
            : _card(
                t,
                title: '下单方式',
                icon: Icons.bolt_rounded,
                child: Column(children: execRows),
              );

        final riskCard = _card(
          t,
          title: '风险控制上限',
          icon: Icons.shield_outlined,
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Wrap(
                spacing: 10,
                runSpacing: 10,
                children: [
                  _labeledInput(t, '最多同时持有几只', _maxTradesCtrl, width: widget.isDesktop ? 148 : 140),
                  _labeledInput(t, '单笔最多投入(美元)', _maxStakeCtrl, width: widget.isDesktop ? 148 : 140),
                  _labeledInput(t, '单日最多亏损(%)', _maxDailyLossCtrl, width: widget.isDesktop ? 148 : 140),
                  _labeledInput(t, '总回撤暂停线(%)', _maxDrawdownCtrl, width: widget.isDesktop ? 148 : 140),
                ],
              ),
              const SizedBox(height: 10),
              if (widget.isDesktop) ...[
                Text('默认加密策略名称', style: TextStyle(fontSize: 11.5, color: t.textSecondary)),
                const SizedBox(height: 4),
                WinTextBox(controller: _strategyCtrl, height: 32, placeholder: '默认加密策略名称'),
              ] else
                TextField(
                  controller: _strategyCtrl,
                  decoration: InputDecoration(
                    isDense: true,
                    labelText: '默认加密策略名称',
                    border: OutlineInputBorder(borderRadius: BorderRadius.circular(12)),
                  ),
                ),
              const SizedBox(height: 12),
              Align(
                alignment: Alignment.centerRight,
                child: widget.isDesktop
                    ? WinButton(
                        variant: WinButtonVariant.accent,
                        label: _savingRisk ? '保存中…' : '保存上限设置',
                        onPressed: controlsDisabled ? null : () => _saveRiskLimits(pol),
                      )
                    : FilledButton(
                        onPressed: controlsDisabled ? null : () => _saveRiskLimits(pol),
                        child: Text(_savingRisk ? '保存中…' : '保存上限设置'),
                      ),
              ),
            ],
          ),
        );

        final watchlistCard = _card(
          t,
          title: '自选关注标的',
          icon: Icons.star_outline_rounded,
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Text(
                '添加后会自动同步到后台行情监测、策略扫描、快捷栏及公告提醒。',
                style: TextStyle(fontSize: 12, color: t.textSecondary),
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
          title: '券商与交易所连接',
          icon: Icons.cable_rounded,
          child: QuantConnectorsDialog(
            embedded: true,
            isDesktop: widget.isDesktop,
            reducedMotion: widget.store.reducedMotion,
            initialConnectors: widget.capital.quantConnectors,
            onSave: widget.capital.saveQuantConnector,
            onTest: (broker, body) => widget.capital.testQuantConnector(broker, body: body),
            onSyncFutuSubscriptions: widget.capital.syncFutuSubscriptions,
          ),
        );

        final notifRows = [
          _toggleRow(
            icon: Icons.check_circle_outline_rounded,
            title: '模拟成交提示',
            description: '模拟盘自动成交后仅弹出顶部轻提示，不打断当前浏览',
            value: widget.store.quantNotifyPaperAutoFill,
            onChanged: (v) => widget.store.setQuantNotificationPrefs(paperAutoFill: v),
          ),
          _toggleRow(
            icon: Icons.notifications_active_outlined,
            title: '待确认交易单弹窗提醒',
            description: '出现需要你手动确认的交易单时弹出确认窗口',
            value: widget.store.quantPopupPendingApproval,
            onChanged: (v) => widget.store.setQuantNotificationPrefs(popupPendingApproval: v),
          ),
          _toggleRow(
            icon: Icons.warning_amber_rounded,
            title: '余额异常与暂停提醒',
            description: '账户余额核对不一致或自动暂停买入时即时提醒',
            value: widget.store.quantNotifyReconcileAlerts,
            onChanged: (v) => widget.store.setQuantNotificationPrefs(reconcileAlerts: v),
          ),
        ];

        final notifCard = widget.isDesktop
            ? Column(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  _sectionHeading(t, '交易提醒偏好'),
                  ...notifRows,
                ],
              )
            : _card(
                t,
                title: '交易提醒偏好',
                icon: Icons.notifications_active_outlined,
                child: Column(children: notifRows),
              );

        if (widget.isDesktop) {
          return Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              execCard,
              const SizedBox(height: 18),
              riskCard,
              const SizedBox(height: 14),
              watchlistCard,
              const SizedBox(height: 14),
              connectorsCard,
              const SizedBox(height: 18),
              notifCard,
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
