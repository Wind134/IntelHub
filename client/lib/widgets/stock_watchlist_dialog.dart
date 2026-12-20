import 'package:flutter/material.dart';

import '../core/models.dart';
import '../desktop/winui_controls.dart';
import '../design/design_tokens.dart';
import '../design/motion_physics.dart';
import '../state/workspace_store.dart';
import 'symbol_lookup_input_card.dart';

/// Opens the platform-unified custom stock watchlist manager (Fluent 2 Dialog on Desktop,
/// Material 3 BottomSheet on Android) controlling firsthand stock filings & Finnhub WS alerts.
Future<void> showStockWatchlistManager(
  BuildContext context,
  IntelWorkspaceStore store, {
  required bool isDesktop,
  required void Function(String message, {String? actionLabel, VoidCallback? onAction}) onShowToast,
}) {
  if (isDesktop) {
    return showIntelDialog<void>(
      context: context,
      isDesktop: true,
      barrierColor: Colors.black.withValues(alpha: 0.32),
      builder: (_) => _WinStockWatchlistDialog(store: store, onShowToast: onShowToast),
    );
  }
  return showIntelBottomSheet<void>(
    context: context,
    isScrollControlled: true,
    backgroundColor: Colors.transparent,
    barrierColor: Colors.black.withValues(alpha: 0.36),
    builder: (_) => _M3StockWatchlistSheet(store: store, onShowToast: onShowToast),
  );
}

class _StockWatchlistBody extends StatefulWidget {
  const _StockWatchlistBody({
    required this.store,
    required this.isDesktop,
    required this.onShowToast,
  });

  final IntelWorkspaceStore store;
  final bool isDesktop;
  final void Function(String message, {String? actionLabel, VoidCallback? onAction}) onShowToast;

  @override
  State<_StockWatchlistBody> createState() => _StockWatchlistBodyState();
}

class _StockWatchlistBodyState extends State<_StockWatchlistBody> {
  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted) return;
      if (widget.store.stockWatchlist.isEmpty && !widget.store.loadingStockWatchlist) {
        widget.store.loadStockWatchlist();
      }
    });
  }

  Future<void> _remove(StockWatchItem item) async {
    try {
      await widget.store.deleteStockWatchItem(market: item.market, symbol: item.symbol);
      widget.onShowToast('已移除 ${item.symbol}');
    } catch (e) {
      widget.onShowToast('移除失败：$e');
    }
  }

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;

    return ListenableBuilder(
      listenable: widget.store,
      builder: (context, _) {
        final items = widget.store.stockWatchlist;
        return Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Text(
              '输入你关注的股票或加密代码（如 NVDA、00700、600519、SOL/USDT）。先通过实时反查核验名称与现价，确认无误后再添加；添加后将联动公告推送、行情预热与策略扫描。',
              style: TextStyle(
                fontSize: 12.5,
                height: 1.45,
                fontWeight: t.wRegular,
                fontVariations: t.varRegular,
                color: t.textSecondary,
              ),
            ),
            const SizedBox(height: 12),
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
                  if (mounted) widget.onShowToast('已添加关注：${item.marketLabel} ${item.symbol}');
                } catch (e) {
                  if (mounted) widget.onShowToast('添加失败：$e');
                  rethrow;
                }
              },
            ),
            const SizedBox(height: 14),
            Row(
              children: [
                Text(
                  '当前自选池 (${items.length})',
                  style: TextStyle(
                    fontSize: 12.5,
                    fontWeight: t.wSemiBold,
                    fontVariations: t.varSemiBold,
                    color: t.textPrimary,
                  ),
                ),
                if (widget.store.loadingStockWatchlist) ...[
                  const SizedBox(width: 8),
                  const SizedBox(width: 12, height: 12, child: CircularProgressIndicator(strokeWidth: 2)),
                ],
              ],
            ),
            const SizedBox(height: 8),
            if (items.isEmpty)
              Container(
                padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 14),
                decoration: BoxDecoration(
                  color: t.surfaceLow,
                  borderRadius: BorderRadius.circular(widget.isDesktop ? 6 : 12),
                  border: Border.all(color: t.borderSubtle),
                ),
                child: Text(
                  '尚未添加自选股（当前按默认美/港/A核心股票池过滤公告）。',
                  style: TextStyle(
                    fontSize: 12.5,
                    fontWeight: t.wRegular,
                    fontVariations: t.varRegular,
                    color: t.textSecondary,
                  ),
                ),
              )
            else
              ConstrainedBox(
                constraints: const BoxConstraints(maxHeight: 220),
                child: SingleChildScrollView(
                  child: Wrap(
                    spacing: 8,
                    runSpacing: 8,
                    children: [
                      for (final it in items)
                        Container(
                          padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 6),
                          decoration: BoxDecoration(
                            color: t.cardBg,
                            borderRadius: BorderRadius.circular(widget.isDesktop ? 6 : 999),
                            border: Border.all(color: t.borderControl),
                          ),
                          child: Row(
                            mainAxisSize: MainAxisSize.min,
                            children: [
                              Text(
                                '${it.marketLabel} · ${it.symbol}',
                                style: TextStyle(
                                  fontSize: 12.5,
                                  fontWeight: t.wSemiBold,
                                  fontVariations: t.varSemiBold,
                                  color: t.accent,
                                ),
                              ),
                              if (it.name.isNotEmpty) ...[
                                const SizedBox(width: 5),
                                Text(
                                  it.name,
                                  style: TextStyle(
                                    fontSize: 12,
                                    fontWeight: t.wRegular,
                                    fontVariations: t.varRegular,
                                    color: t.textSecondary,
                                  ),
                                ),
                              ],
                              const SizedBox(width: 6),
                              InkWell(
                                onTap: () => _remove(it),
                                borderRadius: BorderRadius.circular(99),
                                child: Icon(Icons.close_rounded, size: 14, color: t.textFaint),
                              ),
                            ],
                          ),
                        ),
                    ],
                  ),
                ),
              ),
          ],
        );
      },
    );
  }
}

class _WinStockWatchlistDialog extends StatelessWidget {
  const _WinStockWatchlistDialog({
    required this.store,
    required this.onShowToast,
  });

  final IntelWorkspaceStore store;
  final void Function(String message, {String? actionLabel, VoidCallback? onAction}) onShowToast;

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    return Dialog(
      backgroundColor: Colors.transparent,
      elevation: 0,
      child: ConstrainedBox(
        constraints: const BoxConstraints(maxWidth: 520),
        child: Container(
          decoration: BoxDecoration(
            color: t.layerBg,
            borderRadius: BorderRadius.circular(8),
            border: Border.all(color: t.borderControl),
            boxShadow: [
              BoxShadow(
                color: Colors.black.withValues(alpha: 0.24),
                blurRadius: 40,
                offset: const Offset(0, 18),
              ),
            ],
          ),
          clipBehavior: Clip.antiAlias,
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Padding(
                padding: const EdgeInsets.fromLTRB(22, 18, 16, 14),
                child: Row(
                  children: [
                    Text(
                      '一手源关注股票池',
                      style: TextStyle(
                        fontSize: 16.5,
                        fontWeight: t.wSemiBold,
                        fontVariations: t.varSemiBold,
                        color: t.textPrimary,
                      ),
                    ),
                    const Spacer(),
                    WinButton(
                      variant: WinButtonVariant.subtle,
                      height: 28,
                      icon: Icons.close_rounded,
                      onPressed: () => Navigator.of(context).pop(),
                    ),
                  ],
                ),
              ),
              Divider(height: 1, color: t.borderSubtle),
              Padding(
                padding: const EdgeInsets.fromLTRB(22, 16, 22, 18),
                child: _StockWatchlistBody(
                  store: store,
                  isDesktop: true,
                  onShowToast: onShowToast,
                ),
              ),
              Container(
                padding: const EdgeInsets.symmetric(horizontal: 22, vertical: 12),
                decoration: BoxDecoration(
                  color: t.micaBg,
                  border: Border(top: BorderSide(color: t.borderSubtle)),
                ),
                child: Row(
                  mainAxisAlignment: MainAxisAlignment.end,
                  children: [
                    WinButton(
                      variant: WinButtonVariant.standard,
                      label: '完成',
                      onPressed: () => Navigator.of(context).pop(),
                    ),
                  ],
                ),
              ),
            ],
          ),
        ),
      ),
    );
  }
}

class _M3StockWatchlistSheet extends StatelessWidget {
  const _M3StockWatchlistSheet({
    required this.store,
    required this.onShowToast,
  });

  final IntelWorkspaceStore store;
  final void Function(String message, {String? actionLabel, VoidCallback? onAction}) onShowToast;

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final bottomInset = MediaQuery.viewInsetsOf(context).bottom;
    return SafeArea(
      top: false,
      child: Padding(
        padding: EdgeInsets.fromLTRB(10, 0, 10, 10 + bottomInset),
        child: Container(
          decoration: BoxDecoration(
            color: t.layerBg,
            borderRadius: BorderRadius.circular(24),
            border: Border.all(color: t.borderSubtle),
          ),
          clipBehavior: Clip.antiAlias,
          child: SingleChildScrollView(
            padding: const EdgeInsets.fromLTRB(18, 10, 18, 20),
            child: Column(
              mainAxisSize: MainAxisSize.min,
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                Center(
                  child: Container(
                    width: 38,
                    height: 4,
                    margin: const EdgeInsets.only(bottom: 12),
                    decoration: BoxDecoration(
                      color: t.borderStrong,
                      borderRadius: BorderRadius.circular(99),
                    ),
                  ),
                ),
                Row(
                  children: [
                    Text(
                      '一手源关注股票池',
                      style: TextStyle(
                        fontSize: 17,
                        fontWeight: t.wSemiBold,
                        fontVariations: t.varSemiBold,
                        color: t.textPrimary,
                      ),
                    ),
                    const Spacer(),
                    IconButton(
                      icon: Icon(Icons.close_rounded, color: t.textSecondary),
                      onPressed: () => Navigator.of(context).pop(),
                    ),
                  ],
                ),
                const SizedBox(height: 6),
                _StockWatchlistBody(
                  store: store,
                  isDesktop: false,
                  onShowToast: onShowToast,
                ),
              ],
            ),
          ),
        ),
      ),
    );
  }
}
