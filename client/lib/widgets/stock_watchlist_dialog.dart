import 'package:flutter/material.dart';

import '../core/models.dart';
import '../desktop/winui_controls.dart';
import '../design/design_tokens.dart';
import '../design/motion_physics.dart';
import '../mobile/m3_sheets.dart';
import '../state/workspace_store.dart';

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
  final TextEditingController _symCtrl = TextEditingController();
  final TextEditingController _nameCtrl = TextEditingController();
  String _market = ''; // '' = auto-detect
  bool _saving = false;

  static const _marketOpts = <({String value, String label, String? badge})>[
    (value: '', label: '自动识别 (美股代码 / 5位港股 / 6位A股)', badge: '推荐'),
    (value: 'us', label: '美股 Ticker (如 NVDA、AAPL)', badge: '美股'),
    (value: 'hk', label: '港股代码 (如 00700、09988)', badge: '港股'),
    (value: 'cn', label: 'A 股代码 (如 600519、300750)', badge: 'A股'),
  ];

  @override
  void initState() {
    super.initState();
    if (widget.store.stockWatchlist.isEmpty && !widget.store.loadingStockWatchlist) {
      widget.store.loadStockWatchlist();
    }
  }

  @override
  void dispose() {
    _symCtrl.dispose();
    _nameCtrl.dispose();
    super.dispose();
  }

  Future<void> _pickMarket() async {
    final picked = widget.isDesktop
        ? await showWinOptionPickerDialog<String>(
            context: context,
            title: '选择股票所属市场',
            currentValue: _market,
            options: _marketOpts,
          )
        : await showM3OptionPickerSheet<String>(
            context: context,
            title: '选择股票所属市场',
            currentValue: _market,
            options: _marketOpts,
          );
    if (picked != null && mounted) {
      setState(() => _market = picked);
    }
  }

  Future<void> _add() async {
    final raw = _symCtrl.text.trim();
    if (raw.isEmpty || _saving) return;
    setState(() => _saving = true);
    try {
      final item = await widget.store.addStockWatchItem(
        symbol: raw,
        market: _market,
        name: _nameCtrl.text.trim(),
      );
      _symCtrl.clear();
      _nameCtrl.clear();
      widget.onShowToast('已添加关注：${item.marketLabel} ${item.symbol}');
    } catch (e) {
      widget.onShowToast('添加失败：$e');
    } finally {
      if (mounted) setState(() => _saving = false);
    }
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
    final marketLabel = _marketOpts.where((e) => e.value == _market).firstOrNull?.label ?? '自动识别';

    return ListenableBuilder(
      listenable: widget.store,
      builder: (context, _) {
        final items = widget.store.stockWatchlist;
        return Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Text(
              '输入你关注的股票代码（如 NVDA、00700、600519）。留空时默认监控核心龙头池；添加后 SEC 8-K/Form 4、港交所、巨潮公告与 Finnhub 实时异动将只推送你关注的股票，宏观/央行/AI 仍全量推送。',
              style: TextStyle(
                fontSize: 12.5,
                height: 1.45,
                fontWeight: t.wRegular,
                fontVariations: t.varRegular,
                color: t.textSecondary,
              ),
            ),
            const SizedBox(height: 12),
            if (widget.isDesktop) ...[
              WinPickerTriggerButton(
                width: double.infinity,
                label: marketLabel,
                onPressed: _saving ? null : _pickMarket,
              ),
              const SizedBox(height: 8),
              Row(
                children: [
                  Expanded(
                    flex: 3,
                    child: WinTextBox(
                      controller: _symCtrl,
                      placeholder: '代码 (NVDA / 00700 / 600519)',
                      onSubmitted: (_) => _add(),
                    ),
                  ),
                  const SizedBox(width: 8),
                  Expanded(
                    flex: 2,
                    child: WinTextBox(
                      controller: _nameCtrl,
                      placeholder: '备注名（可选）',
                      onSubmitted: (_) => _add(),
                    ),
                  ),
                  const SizedBox(width: 8),
                  WinButton(
                    variant: WinButtonVariant.accent,
                    height: 32,
                    icon: Icons.add_rounded,
                    label: _saving ? '添加中' : '添加',
                    onPressed: _saving ? null : _add,
                  ),
                ],
              ),
            ] else ...[
              InkWell(
                borderRadius: BorderRadius.circular(12),
                onTap: _saving ? null : _pickMarket,
                child: Container(
                  padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 10),
                  decoration: BoxDecoration(
                    color: t.surfaceLow,
                    borderRadius: BorderRadius.circular(12),
                    border: Border.all(color: t.borderSubtle),
                  ),
                  child: Row(
                    children: [
                      Expanded(
                        child: Text(
                          marketLabel,
                          maxLines: 1,
                          overflow: TextOverflow.ellipsis,
                          style: TextStyle(
                            fontSize: 13,
                            fontWeight: t.wMedium,
                            fontVariations: t.varMedium,
                            color: t.textPrimary,
                          ),
                        ),
                      ),
                      Icon(Icons.unfold_more_rounded, size: 18, color: t.textSecondary),
                    ],
                  ),
                ),
              ),
              const SizedBox(height: 8),
              Row(
                children: [
                  Expanded(
                    flex: 3,
                    child: TextField(
                      controller: _symCtrl,
                      textCapitalization: TextCapitalization.characters,
                      onSubmitted: (_) => _add(),
                      decoration: const InputDecoration(
                        labelText: '股票代码',
                        hintText: 'NVDA / 00700',
                        isDense: true,
                      ),
                    ),
                  ),
                  const SizedBox(width: 8),
                  Expanded(
                    flex: 2,
                    child: TextField(
                      controller: _nameCtrl,
                      onSubmitted: (_) => _add(),
                      decoration: const InputDecoration(
                        labelText: '备注名',
                        isDense: true,
                      ),
                    ),
                  ),
                ],
              ),
              const SizedBox(height: 8),
              Align(
                alignment: Alignment.centerRight,
                child: FilledButton.icon(
                  onPressed: _saving ? null : _add,
                  icon: const Icon(Icons.add_rounded, size: 16),
                  label: Text(_saving ? '添加中…' : '添加关注股票'),
                ),
              ),
            ],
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
