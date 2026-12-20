import 'dart:async';

import 'package:flutter/material.dart';

import '../core/models.dart';
import '../desktop/winui_controls.dart';
import '../design/design_tokens.dart';
import '../state/capital_store.dart';
import '../state/workspace_store.dart';
import 'capital_quant_tab.dart';

/// Standalone top-level Quant Trading workspace promoted from Capital sub-tab.
class QuantView extends StatefulWidget {
  const QuantView({
    super.key,
    required this.store,
    required this.capital,
    required this.isDesktop,
    required this.onShowToast,
    this.onOpenQuantSettings,
  });

  final IntelWorkspaceStore store;
  final CapitalStore capital;
  final bool isDesktop;
  final void Function(String message, {String? actionLabel, VoidCallback? onAction}) onShowToast;
  final VoidCallback? onOpenQuantSettings;

  @override
  State<QuantView> createState() => _QuantViewState();
}

class _QuantViewState extends State<QuantView> {
  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted) return;
      unawaited(widget.capital.ensureQuantLoaded());
      if (widget.store.stockWatchlist.isEmpty && !widget.store.loadingStockWatchlist) {
        unawaited(widget.store.loadStockWatchlist());
      }
    });
  }

  static const Map<String, String> _presetSymbolNames = <String, String>{
    'CN:600519.SH': '贵州茅台',
    'CN:300750.SZ': '宁德时代',
    'CN:510300.SH': '沪深300ETF',
    'HK:00700.HK': '腾讯控股',
    'HK:09988.HK': '阿里巴巴-W',
    'HK:03690.HK': '美团-W',
    'US:AAPL.US': 'Apple',
    'US:NVDA.US': 'NVIDIA',
    'US:SPY.US': 'SPDR S&P 500 ETF',
    'CRYPTO:BTC/USDT': 'Bitcoin',
    'CRYPTO:ETH/USDT': 'Ethereum',
    'CRYPTO:SOL/USDT': 'Solana',
  };

  (List<String>, Map<String, String>) _canonicalWatchlistData(List<StockWatchItem> items) {
    final out = <String>[];
    final names = <String, String>{..._presetSymbolNames};
    for (final it in items) {
      final m = it.market.trim().toUpperCase();
      final sym = it.symbol.trim().toUpperCase();
      if (sym.isEmpty) continue;
      String canon;
      switch (m) {
        case 'CN':
          if (sym.endsWith('.SH') || sym.endsWith('.SZ') || sym.endsWith('.BJ')) {
            canon = 'CN:$sym';
          } else {
            final suffix = (sym.startsWith('5') || sym.startsWith('6'))
                ? '.SH'
                : ((sym.startsWith('4') || sym.startsWith('8') || sym.startsWith('9')) ? '.BJ' : '.SZ');
            canon = 'CN:$sym$suffix';
          }
        case 'HK':
          final code = sym.endsWith('.HK') ? sym.substring(0, sym.length - 3) : sym;
          canon = 'HK:${code.padLeft(5, '0')}.HK';
        case 'CRYPTO':
          canon = 'CRYPTO:${sym.replaceAll('-', '/')}';
        default:
          canon = sym.endsWith('.US') ? 'US:$sym' : 'US:$sym.US';
      }
      out.add(canon);
      final displayName = it.name.trim();
      if (displayName.isNotEmpty) {
        names[canon.toUpperCase()] = displayName;
      }
    }
    return (out, names);
  }

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;

    final body = ListenableBuilder(
      listenable: Listenable.merge([widget.capital, widget.store]),
      builder: (context, _) {
        final markets = widget.capital.quantPlatform?.marketFreshness ?? const [];
        final (watchSyms, symbolNames) = _canonicalWatchlistData(widget.store.stockWatchlist);

        return Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Container(
              padding: EdgeInsets.symmetric(
                horizontal: widget.isDesktop ? 16 : 14,
                vertical: widget.isDesktop ? 11 : 10,
              ),
              decoration: BoxDecoration(
                border: Border(bottom: BorderSide(color: t.borderSubtle)),
              ),
              child: Row(
                children: [
                  Expanded(
                    child: Wrap(
                      spacing: 8,
                      runSpacing: 4,
                      crossAxisAlignment: WrapCrossAlignment.center,
                      children: [
                        Row(
                          mainAxisSize: MainAxisSize.min,
                          children: [
                            Icon(Icons.auto_graph_rounded, size: 18, color: t.accent),
                            const SizedBox(width: 7),
                            Text(
                              '量化交易工作台',
                              style: TextStyle(
                                fontSize: widget.isDesktop ? 16 : 15.5,
                                fontWeight: t.wSemiBold,
                                fontVariations: t.varSemiBold,
                                color: t.textPrimary,
                              ),
                            ),
                          ],
                        ),
                        for (final m in markets)
                          Container(
                            padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 2),
                            decoration: BoxDecoration(
                              color: (m.status == 'FRESH'
                                      ? t.green
                                      : (m.status == 'STALE' ? t.danger : t.textTertiary))
                                  .withValues(alpha: 0.12),
                              borderRadius: BorderRadius.circular(5),
                            ),
                            child: Text(
                              '${m.market}·${m.status == 'FRESH' ? '实时' : (m.status == 'CLOSED' ? '休市' : '滞后')}',
                              style: TextStyle(
                                fontSize: 10.5,
                                fontWeight: t.wMedium,
                                color: m.status == 'FRESH'
                                    ? t.green
                                    : (m.status == 'STALE' ? t.danger : t.textSecondary),
                              ),
                            ),
                          ),
                      ],
                    ),
                  ),
                  const SizedBox(width: 8),
                  if (widget.isDesktop) ...[
                    WinButton(
                      variant: WinButtonVariant.subtle,
                      height: 30,
                      icon: Icons.refresh_rounded,
                      label: '刷新',
                      onPressed: () => unawaited(widget.capital.ensureQuantLoaded(force: true)),
                    ),
                    const SizedBox(width: 6),
                    WinButton(
                      variant: WinButtonVariant.standard,
                      height: 30,
                      icon: Icons.settings_outlined,
                      label: '量化设置',
                      onPressed: widget.onOpenQuantSettings ?? widget.store.openQuantSettings,
                    ),
                  ] else ...[
                    IconButton(
                      tooltip: '刷新量化数据',
                      visualDensity: VisualDensity.compact,
                      icon: Icon(Icons.refresh_rounded, size: 20, color: t.textSecondary),
                      onPressed: () => unawaited(widget.capital.ensureQuantLoaded(force: true)),
                    ),
                    IconButton(
                      tooltip: '量化设置',
                      visualDensity: VisualDensity.compact,
                      icon: Icon(Icons.settings_outlined, size: 20, color: t.textSecondary),
                      onPressed: widget.onOpenQuantSettings ?? widget.store.openQuantSettings,
                    ),
                  ],
                ],
              ),
            ),
            Expanded(
              child: CapitalQuantTab(
                capital: widget.capital,
                isDesktop: widget.isDesktop,
                onShowToast: widget.onShowToast,
                isIntentNotified: widget.store.hasNotifiedQuantIntent,
                onMarkIntentNotified: widget.store.markQuantIntentNotified,
                onOpenQuantSettings: widget.onOpenQuantSettings ?? widget.store.openQuantSettings,
                watchlistSymbols: watchSyms,
                symbolNames: symbolNames,
                pollingEnabled: widget.store.navIndex == AppNavTab.quant.index && widget.store.appInForeground,
              ),
            ),
          ],
        );
      },
    );

    if (widget.isDesktop) {
      return Padding(
        padding: const EdgeInsets.fromLTRB(4, 2, 10, 10),
        child: DecoratedBox(
          decoration: BoxDecoration(
            color: t.layerBg,
            borderRadius: BorderRadius.circular(10),
            border: Border.all(color: t.borderSubtle),
          ),
          child: ClipRRect(
            borderRadius: BorderRadius.circular(10),
            child: body,
          ),
        ),
      );
    }

    return SafeArea(
      bottom: false,
      child: ColoredBox(
        color: t.layerBg,
        child: body,
      ),
    );
  }
}
