import 'dart:async';

import 'package:flutter/material.dart';

import '../core/quant_models.dart';
import '../design/design_tokens.dart';
import '../desktop/winui_controls.dart';
import '../views/capital_view.dart';

class QuantMarketMeta {
  const QuantMarketMeta({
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

QuantMarketMeta quantMarketMetaFor(String market) => switch (market.toUpperCase()) {
      'CN' => const QuantMarketMeta(
          market: 'CN',
          label: 'A股模拟交易',
          accountId: 'cn_shadow',
          guardrailSummary: '规则限制：当天买入次日可卖 · 涨跌停不成交 · 100 股一手 · 单笔最大亏损不超过 1%',
          presets: ['CN:600519.SH', 'CN:300750.SZ', 'CN:510300.SH'],
          defaultRefPrice: 1520.0,
          defaultStopLoss: 1495.0,
        ),
      'HK' => const QuantMarketMeta(
          market: 'HK',
          label: '港股模拟与交易（富途）',
          accountId: 'futu_sim',
          guardrailSummary: '规则限制：按港股每手股数取整 · 自动计入印花税 · 行情正常才允许下单',
          presets: ['HK:00700.HK', 'HK:09988.HK', 'HK:03690.HK'],
          defaultRefPrice: 400.0,
          defaultStopLoss: 392.0,
        ),
      'US' => const QuantMarketMeta(
          market: 'US',
          label: '美股模拟与交易（富途）',
          accountId: 'futu_sim',
          guardrailSummary: '规则限制：账户低于 \$25,000 时限制日内交易次数 · 按美东时间自动识别夏/冬令时',
          presets: ['US:AAPL.US', 'US:NVDA.US', 'US:SPY.US'],
          defaultRefPrice: 192.5,
          defaultStopLoss: 186.5,
        ),
      _ => const QuantMarketMeta(
          market: 'CRYPTO',
          label: '加密模拟与交易',
          accountId: 'okx_paper',
          guardrailSummary: '规则限制：7×24 小时实时监测 · 自动计入手续费 · 单笔最大亏损不超过 1%',
          presets: ['CRYPTO:BTC/USDT', 'CRYPTO:ETH/USDT', 'CRYPTO:SOL/USDT'],
          defaultRefPrice: 95000.0,
          defaultStopLoss: 92000.0,
        ),
    };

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
    this.latestBarClose,
    this.activeSymbol,
    this.accountIdOverride,
    this.watchlistSymbols = const [],
    this.symbolNames = const {},
  });

  final String market;
  final String? accountIdOverride;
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
  final double? latestBarClose;
  final String? activeSymbol;
  final List<String> watchlistSymbols;
  final Map<String, String> symbolNames;

  @override
  State<QuantMarketWorkspaceCard> createState() => _QuantMarketWorkspaceCardState();
}

class _QuantMarketWorkspaceCardState extends State<QuantMarketWorkspaceCard> {
  late TextEditingController _symbolCtrl;
  late TextEditingController _priceCtrl;
  late TextEditingController _stopCtrl;
  bool _priceEditedManually = false;

  String _fmtPx(double p) => p < 1 ? p.toStringAsFixed(4) : p.toStringAsFixed(2);

  String _displaySymbolLabel(String sym, {bool withStar = false}) =>
      formatQuantSymbolLabel(sym, widget.symbolNames, withStar: withStar);

  @override
  void initState() {
    super.initState();
    _symbolCtrl = TextEditingController();
    _priceCtrl = TextEditingController();
    _stopCtrl = TextEditingController();
    final meta = quantMarketMetaFor(widget.market);
    final active = widget.activeSymbol?.trim() ?? '';
    if (active.isNotEmpty && active.toUpperCase().startsWith('${meta.market}:')) {
      _symbolCtrl.text = active;
      _priceEditedManually = false;
    } else {
      _applyMarketDefaults(widget.market);
    }
    _maybeAutoFillFromQuote();
  }

  @override
  void didUpdateWidget(covariant QuantMarketWorkspaceCard oldWidget) {
    super.didUpdateWidget(oldWidget);
    final meta = quantMarketMetaFor(widget.market);
    if (oldWidget.market != widget.market) {
      final active = widget.activeSymbol?.trim() ?? '';
      if (active.isNotEmpty && active.toUpperCase().startsWith('${meta.market}:')) {
        _symbolCtrl.text = active;
        _priceCtrl.clear();
        _stopCtrl.clear();
        _priceEditedManually = false;
      } else {
        _applyMarketDefaults(widget.market);
      }
    } else if (oldWidget.activeSymbol != widget.activeSymbol &&
        widget.activeSymbol != null &&
        widget.activeSymbol!.trim().isNotEmpty &&
        widget.activeSymbol!.trim().toUpperCase().startsWith('${meta.market}:')) {
      _symbolCtrl.text = widget.activeSymbol!.trim();
      _priceEditedManually = false;
      if (widget.latestBarClose == null || widget.latestBarClose! <= 0) {
        _priceCtrl.clear();
        _stopCtrl.clear();
      }
    }
    if (oldWidget.latestBarClose != widget.latestBarClose ||
        oldWidget.activeSymbol != widget.activeSymbol ||
        oldWidget.market != widget.market) {
      _maybeAutoFillFromQuote();
    }
  }

  void _applyMarketDefaults(String mkt) {
    final meta = quantMarketMetaFor(mkt);
    _symbolCtrl.text = meta.presets.first;
    _priceCtrl.text = _fmtPx(meta.defaultRefPrice);
    _stopCtrl.text = _fmtPx(meta.defaultStopLoss);
    _priceEditedManually = false;
  }

  void _maybeAutoFillFromQuote() {
    final px = widget.latestBarClose;
    if (_priceEditedManually || px == null || px <= 0) return;
    if (widget.activeSymbol != null &&
        widget.activeSymbol!.isNotEmpty &&
        widget.activeSymbol!.toUpperCase() != _symbolCtrl.text.trim().toUpperCase()) {
      return;
    }
    _priceCtrl.text = _fmtPx(px);
    final stop = (widget.resonance != null &&
            widget.resonance!.symbol.toUpperCase() == _symbolCtrl.text.trim().toUpperCase() &&
            widget.resonance!.suggestedStopLoss > 0)
        ? widget.resonance!.suggestedStopLoss
        : px * 0.98;
    _stopCtrl.text = _fmtPx(stop);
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
    if (!mounted || _symbolCtrl.text.trim().toUpperCase() != sym.toUpperCase()) return;
    if (rep.latestClose > 0) {
      _priceCtrl.text = _fmtPx(rep.latestClose);
      if (rep.suggestedStopLoss > 0) {
        _stopCtrl.text = _fmtPx(rep.suggestedStopLoss);
      }
    }
  }

  Future<void> _propose() async {
    final meta = quantMarketMetaFor(widget.market);
    final sym = _symbolCtrl.text.trim();
    final ref = double.tryParse(_priceCtrl.text.trim()) ?? 0;
    final stop = double.tryParse(_stopCtrl.text.trim()) ?? 0;
    if (sym.isEmpty || ref <= 0) return;
    await widget.onProposeIntent(
      accountId: widget.accountIdOverride ?? meta.accountId,
      symbol: sym,
      side: 'BUY',
      refPrice: ref,
      stopLoss: stop,
      rationale: '${meta.market}工作台发起模拟买入 (${_symbolCtrl.text.trim()})',
    );
  }

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final meta = quantMarketMetaFor(widget.market);
    final curSymUpper = _symbolCtrl.text.trim().toUpperCase();
    final rep = widget.resonance != null &&
            widget.resonance!.market == meta.market &&
            widget.resonance!.symbol.toUpperCase() == curSymUpper
        ? widget.resonance
        : null;
    final presetUpper = meta.presets.map((e) => e.toUpperCase()).toSet();
    final extraWatch = <String>[];
    for (final raw in widget.watchlistSymbols) {
      final sym = raw.trim();
      final up = sym.toUpperCase();
      if (sym.isEmpty || presetUpper.contains(up)) continue;
      if (!up.startsWith('${meta.market}:')) continue;
      if (!extraWatch.any((e) => e.toUpperCase() == up)) {
        extraWatch.add(sym);
      }
    }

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
              CapitalBadge(text: '使用账户：${widget.accountIdOverride ?? meta.accountId}'),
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
            children: [
              ...meta.presets.map((sym) {
                final active = _symbolCtrl.text.trim().toUpperCase() == sym.toUpperCase();
                return ChoiceChip(
                  label: Text(
                    _displaySymbolLabel(sym),
                    style: TextStyle(
                      fontSize: 11.5,
                      fontWeight: active ? t.wSemiBold : t.wRegular,
                      fontVariations: active ? t.varSemiBold : t.varRegular,
                      color: t.textPrimary,
                    ),
                  ),
                  selected: active,
                  onSelected: (_) {
                    final changed = _symbolCtrl.text.trim().toUpperCase() != sym.toUpperCase();
                    setState(() {
                      _symbolCtrl.text = sym;
                      _priceEditedManually = false;
                      if (changed) {
                        _priceCtrl.clear();
                        _stopCtrl.clear();
                      }
                    });
                    widget.onSelectSymbol?.call(sym);
                  },
                  visualDensity: VisualDensity.compact,
                );
              }),
              ...extraWatch.map((sym) {
                final active = _symbolCtrl.text.trim().toUpperCase() == sym.toUpperCase();
                return ChoiceChip(
                  label: Text(
                    _displaySymbolLabel(sym, withStar: true),
                    style: TextStyle(
                      fontSize: 11.5,
                      fontWeight: active ? t.wSemiBold : t.wRegular,
                      fontVariations: active ? t.varSemiBold : t.varRegular,
                      color: active ? t.accent : t.textPrimary,
                    ),
                  ),
                  selected: active,
                  onSelected: (_) {
                    final changed = _symbolCtrl.text.trim().toUpperCase() != sym.toUpperCase();
                    setState(() {
                      _symbolCtrl.text = sym;
                      _priceEditedManually = false;
                      if (changed) {
                        _priceCtrl.clear();
                        _stopCtrl.clear();
                      }
                    });
                    widget.onSelectSymbol?.call(sym);
                  },
                  visualDensity: VisualDensity.compact,
                );
              }),
            ],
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
                crossAxisAlignment: WrapCrossAlignment.end,
                children: [
                  SizedBox(
                    width: symW,
                    child: widget.isDesktop
                        ? Column(
                            crossAxisAlignment: CrossAxisAlignment.start,
                            children: [
                              Text('股票/币种代码', style: TextStyle(fontSize: 11.5, color: t.textSecondary)),
                              const SizedBox(height: 4),
                              WinTextBox(
                                controller: _symbolCtrl,
                                height: 32,
                                placeholder: '股票/币种代码',
                                onChanged: (_) => setState(() {}),
                                onSubmitted: (v) => widget.onSelectSymbol?.call(v),
                              ),
                            ],
                          )
                        : TextField(
                            controller: _symbolCtrl,
                            onChanged: (_) => setState(() {}),
                            onSubmitted: (v) => widget.onSelectSymbol?.call(v),
                            decoration: InputDecoration(
                              isDense: true,
                              labelText: '股票/币种代码',
                              border: OutlineInputBorder(borderRadius: BorderRadius.circular(12)),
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
                    child: widget.isDesktop
                        ? Column(
                            crossAxisAlignment: CrossAxisAlignment.start,
                            children: [
                              Text('买入参考价', style: TextStyle(fontSize: 11.5, color: t.textSecondary)),
                              const SizedBox(height: 4),
                              WinTextBox(
                                controller: _priceCtrl,
                                height: 32,
                                placeholder: '买入参考价',
                                onChanged: (_) => _priceEditedManually = true,
                              ),
                            ],
                          )
                        : TextField(
                            controller: _priceCtrl,
                            onChanged: (_) => _priceEditedManually = true,
                            keyboardType: const TextInputType.numberWithOptions(decimal: true),
                            decoration: InputDecoration(
                              isDense: true,
                              labelText: '买入参考价',
                              border: OutlineInputBorder(borderRadius: BorderRadius.circular(12)),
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
                    child: widget.isDesktop
                        ? Column(
                            crossAxisAlignment: CrossAxisAlignment.start,
                            children: [
                              Text('止损价', style: TextStyle(fontSize: 11.5, color: t.textSecondary)),
                              const SizedBox(height: 4),
                              WinTextBox(
                                controller: _stopCtrl,
                                height: 32,
                                placeholder: '止损价',
                                onChanged: (_) => _priceEditedManually = true,
                              ),
                            ],
                          )
                        : TextField(
                            controller: _stopCtrl,
                            onChanged: (_) => _priceEditedManually = true,
                            keyboardType: const TextInputType.numberWithOptions(decimal: true),
                            decoration: InputDecoration(
                              isDense: true,
                              labelText: '止损价',
                              border: OutlineInputBorder(borderRadius: BorderRadius.circular(12)),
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
                      label: widget.loadingResonance ? '检测中…' : '检测行情信号',
                      onPressed: widget.loadingResonance ? null : _scan,
                    ),
                    WinButton(
                      variant: WinButtonVariant.accent,
                      label: '模拟买入',
                      onPressed: widget.busy ? null : _propose,
                    ),
                  ] else ...[
                    OutlinedButton(
                      onPressed: widget.loadingResonance ? null : _scan,
                      child: Text(widget.loadingResonance ? '检测中…' : '检测信号'),
                    ),
                    FilledButton(
                      onPressed: widget.busy ? null : _propose,
                      child: const Text('模拟买入'),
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
                        text: rep.aligned ? '信号达标 · ${rep.score}/100' : '暂不满足条件 · ${rep.score}/100',
                        bg: (rep.aligned ? t.green : t.amber).withValues(alpha: 0.14),
                        fg: rep.aligned ? t.green : t.amber,
                      ),
                      const SizedBox(width: 8),
                      Expanded(
                        child: Text(
                          '${_displaySymbolLabel(rep.symbol)} · 现价 ${rep.latestClose.toStringAsFixed(2)}',
                          overflow: TextOverflow.ellipsis,
                          style: TextStyle(
                            fontSize: 12.5,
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
                    spacing: 12,
                    runSpacing: 4,
                    children: [
                      Text('K线数据量(5分/30分/日线): ${rep.barsCount5m}/${rep.barsCount30m}/${rep.barsCount1d}',
                          style: TextStyle(fontSize: 11.5, fontWeight: t.wRegular, fontVariations: t.varRegular, color: t.textSecondary)),
                      Text('波动幅度(ATR): ${rep.atr.toStringAsFixed(2)}',
                          style: TextStyle(fontSize: 11.5, fontWeight: t.wRegular, fontVariations: t.varRegular, color: t.textSecondary)),
                      Text('趋势强度(ADX): ${rep.adx.toStringAsFixed(1)}',
                          style: TextStyle(fontSize: 11.5, fontWeight: t.wRegular, fontVariations: t.varRegular, color: t.textSecondary)),
                      Text('建议止损价: ${rep.suggestedStopLoss.toStringAsFixed(2)}',
                          style: TextStyle(fontSize: 11.5, fontWeight: t.wRegular, fontVariations: t.varRegular, color: t.danger)),
                    ],
                  ),
                  if (!rep.sampleSufficient || rep.sampleWarning.isNotEmpty) ...[
                    const SizedBox(height: 6),
                    Container(
                      width: double.infinity,
                      padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 5),
                      decoration: BoxDecoration(
                        color: t.amber.withValues(alpha: 0.12),
                        borderRadius: BorderRadius.circular(6),
                        border: Border.all(color: t.amber.withValues(alpha: 0.35)),
                      ),
                      child: Text(
                        rep.sampleWarning.isNotEmpty ? rep.sampleWarning : 'K 线数据不足，信号评分暂作参考',
                        style: TextStyle(fontSize: 11, color: t.amber),
                      ),
                    ),
                  ],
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
