import 'package:flutter/material.dart';

import '../core/capital_models.dart';
import '../desktop/winui_controls.dart';
import '../design/design_tokens.dart';
import '../design/motion_physics.dart';
import '../mobile/m3_sheets.dart';
import '../state/capital_store.dart';
import 'capital_view.dart';

class CapitalWatchlistTab extends StatefulWidget {
  const CapitalWatchlistTab({
    super.key,
    required this.capital,
    required this.isDesktop,
    required this.onShowToast,
  });

  final CapitalStore capital;
  final bool isDesktop;
  final void Function(String message, {String? actionLabel, VoidCallback? onAction}) onShowToast;

  @override
  State<CapitalWatchlistTab> createState() => _CapitalWatchlistTabState();
}

class _CapitalWatchlistTabState extends State<CapitalWatchlistTab> {
  String _marketFilter = 'all'; // all | cn_etf | hk_stock | us_inst

  static const _marketOptions = <({String value, String label, String? badge})>[
    (value: 'cn_etf', label: 'A 股核心 ETF (如 510300)', badge: 'A股'),
    (value: 'hk_stock', label: '港股 CCASS 标的 (如 00700)', badge: '港股'),
    (value: 'us_inst', label: '美股 13F 机构 CIK (如 0001067983)', badge: '美股'),
    (value: 'crypto', label: '加密市场币种 (如 BTC、ETH、SOL、HYPE)', badge: '加密'),
  ];

  Future<void> _openAddDialog() async {
    final initialMarket = _marketFilter == 'all' ? 'cn_etf' : _marketFilter;
    if (widget.isDesktop) {
      await showIntelDialog<void>(
        context: context,
        isDesktop: true,
        barrierColor: Colors.black.withValues(alpha: 0.32),
        builder: (_) => _WinWatchlistAddDialog(
          initialMarket: initialMarket,
          marketOptions: _marketOptions,
          onSave: (market, code, name, cat) async {
            await widget.capital.addWatchItem(
              market: market,
              code: code,
              name: name,
              category: cat,
            );
          },
          onShowToast: widget.onShowToast,
        ),
      );
      return;
    }

    await showIntelBottomSheet<void>(
      context: context,
      isScrollControlled: true,
      backgroundColor: Colors.transparent,
      barrierColor: Colors.black.withValues(alpha: 0.36),
      builder: (_) => _M3WatchlistAddSheet(
        initialMarket: initialMarket,
        marketOptions: _marketOptions,
        onSave: (market, code, name, cat) async {
          await widget.capital.addWatchItem(
            market: market,
            code: code,
            name: name,
            category: cat,
          );
        },
        onShowToast: widget.onShowToast,
      ),
    );
  }

  Future<void> _confirmDelete(CapitalWatchItem item) async {
    final t = context.intelTokens;
    bool? ok;
    if (widget.isDesktop) {
      ok = await showWinContentDialog<bool>(
        context: context,
        title: '移除监控标的',
        maxWidth: 420,
        content: Text(
          '确定从监控池移除「${item.name} (${item.code})」吗？',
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
            variant: WinButtonVariant.danger,
            label: '移除',
            onPressed: () => Navigator.of(context).pop(true),
          ),
        ],
      );
    } else {
      ok = await showIntelDialog<bool>(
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
                  '移除监控标的',
                  style: TextStyle(
                    fontSize: 17,
                    fontWeight: t.wSemiBold,
                    fontVariations: t.varSemiBold,
                    color: t.textPrimary,
                  ),
                ),
                const SizedBox(height: 10),
                Text(
                  '确定从监控池移除「${item.name} (${item.code})」吗？',
                  style: TextStyle(
                    fontSize: 14,
                    fontWeight: t.wRegular,
                    fontVariations: t.varRegular,
                    color: t.textSecondary,
                  ),
                ),
                const SizedBox(height: 18),
                Row(
                  mainAxisAlignment: MainAxisAlignment.end,
                  children: [
                    TextButton(
                      onPressed: () => Navigator.of(ctx).pop(false),
                      child: const Text('取消'),
                    ),
                    const SizedBox(width: 8),
                    FilledButton(
                      style: FilledButton.styleFrom(backgroundColor: t.danger),
                      onPressed: () => Navigator.of(ctx).pop(true),
                      child: const Text('移除'),
                    ),
                  ],
                ),
              ],
            ),
          ),
        ),
      );
    }
    if (ok != true) return;
    try {
      await widget.capital.deleteWatchItem(market: item.market, code: item.code);
      widget.onShowToast('已移除 ${item.name}');
    } catch (e) {
      widget.onShowToast('移除失败：$e');
    }
  }

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final cap = widget.capital;
    final items = cap.watchlist
        .where((w) => _marketFilter == 'all' || w.market == _marketFilter)
        .toList();

    return Column(
      children: [
        Padding(
          padding: EdgeInsets.fromLTRB(widget.isDesktop ? 16 : 14, 4, widget.isDesktop ? 16 : 14, 8),
          child: Row(
            children: [
              Expanded(
                child: SingleChildScrollView(
                  scrollDirection: Axis.horizontal,
                  child: CapitalSegmentedToggle<String>(
                    options: const [
                      ('all', '全部'),
                      ('cn_etf', 'A股 ETF'),
                      ('hk_stock', '港股 CCASS'),
                      ('us_inst', '美股 13F 机构'),
                      ('crypto', '加密资金'),
                    ],
                    value: _marketFilter,
                    onChanged: (v) => setState(() => _marketFilter = v),
                  ),
                ),
              ),
              const SizedBox(width: 8),
              if (widget.isDesktop)
                WinButton(
                  variant: WinButtonVariant.accent,
                  height: 30,
                  icon: Icons.add_rounded,
                  label: '新增标的',
                  onPressed: _openAddDialog,
                )
              else
                FilledButton.icon(
                  onPressed: _openAddDialog,
                  icon: const Icon(Icons.add_rounded, size: 16),
                  label: const Text('新增'),
                  style: FilledButton.styleFrom(
                    visualDensity: VisualDensity.compact,
                    padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 6),
                  ),
                ),
            ],
          ),
        ),
        Expanded(
          child: cap.loading && items.isEmpty
              ? const Center(child: CircularProgressIndicator(strokeWidth: 2))
              : ListView.separated(
                  padding: EdgeInsets.fromLTRB(
                    widget.isDesktop ? 16 : 14,
                    4,
                    widget.isDesktop ? 16 : 14,
                    24,
                  ),
                  itemCount: items.length,
                  separatorBuilder: (_, __) => const SizedBox(height: 8),
                  itemBuilder: (_, i) {
                    final w = items[i];
                    return CapitalPanelCard(
                      padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 10),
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
                                        w.name,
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
                                    const SizedBox(width: 6),
                                    Text(w.code, style: TextStyle(fontSize: 12, color: t.textTertiary)),
                                  ],
                                ),
                                const SizedBox(height: 4),
                                Wrap(
                                  spacing: 6,
                                  children: [
                                    CapitalBadge(text: _marketLabel(w.market)),
                                    if (w.category.isNotEmpty) CapitalBadge(text: w.category),
                                    if (w.exchange.isNotEmpty) CapitalBadge(text: w.exchange),
                                  ],
                                ),
                              ],
                            ),
                          ),
                          IconButton(
                            tooltip: '移除',
                            icon: Icon(Icons.delete_outline_rounded, size: 18, color: t.textTertiary),
                            onPressed: () => _confirmDelete(w),
                          ),
                        ],
                      ),
                    );
                  },
                ),
        ),
      ],
    );
  }

  String _marketLabel(String m) => switch (m) {
        'cn_etf' => 'A股 ETF',
        'hk_stock' => '港股 CCASS',
        'us_inst' => '美股 13F',
        'crypto' => '加密资金',
        _ => m,
      };
}

class _WinWatchlistAddDialog extends StatefulWidget {
  const _WinWatchlistAddDialog({
    required this.initialMarket,
    required this.marketOptions,
    required this.onSave,
    required this.onShowToast,
  });

  final String initialMarket;
  final List<({String value, String label, String? badge})> marketOptions;
  final Future<void> Function(String market, String code, String name, String cat) onSave;
  final void Function(String message, {String? actionLabel, VoidCallback? onAction}) onShowToast;

  @override
  State<_WinWatchlistAddDialog> createState() => _WinWatchlistAddDialogState();
}

class _WinWatchlistAddDialogState extends State<_WinWatchlistAddDialog> {
  late String _market = widget.initialMarket;
  final TextEditingController _codeCtrl = TextEditingController();
  final TextEditingController _nameCtrl = TextEditingController();
  final TextEditingController _catCtrl = TextEditingController();
  bool _saving = false;

  @override
  void dispose() {
    _codeCtrl.dispose();
    _nameCtrl.dispose();
    _catCtrl.dispose();
    super.dispose();
  }

  Future<void> _pickMarket() async {
    final picked = await showWinOptionPickerDialog<String>(
      context: context,
      title: '选择所属市场',
      subtitle: '选择要加入监控池的三地市场分类',
      currentValue: _market,
      options: widget.marketOptions,
    );
    if (picked != null && mounted) {
      setState(() => _market = picked);
    }
  }

  Future<void> _submit() async {
    final code = _codeCtrl.text.trim();
    if (code.isEmpty || _saving) return;
    setState(() => _saving = true);
    try {
      await widget.onSave(_market, code, _nameCtrl.text.trim(), _catCtrl.text.trim());
      if (mounted) Navigator.of(context).pop();
      widget.onShowToast('已加入监控池');
    } catch (e) {
      if (mounted) setState(() => _saving = false);
      widget.onShowToast('新增失败：$e');
    }
  }

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final marketLabel = widget.marketOptions.where((o) => o.value == _market).firstOrNull?.label ?? _market;

    return Dialog(
      backgroundColor: Colors.transparent,
      elevation: 0,
      child: ConstrainedBox(
        constraints: const BoxConstraints(maxWidth: 460),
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
                padding: const EdgeInsets.fromLTRB(24, 20, 24, 18),
                child: Column(
                  mainAxisSize: MainAxisSize.min,
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(
                      '新增三地资金监控标的',
                      style: TextStyle(
                        fontSize: 17,
                        fontWeight: t.wSemiBold,
                        fontVariations: t.varSemiBold,
                        color: t.textPrimary,
                      ),
                    ),
                    const SizedBox(height: 14),
                    Text(
                      '所属市场',
                      style: TextStyle(
                        fontSize: 12,
                        fontWeight: t.wMedium,
                        fontVariations: t.varMedium,
                        color: t.textSecondary,
                      ),
                    ),
                    const SizedBox(height: 6),
                    WinPickerTriggerButton(
                      width: double.infinity,
                      label: marketLabel,
                      onPressed: _saving ? null : _pickMarket,
                    ),
                    const SizedBox(height: 12),
                    Text(
                      '代码 / CIK',
                      style: TextStyle(
                        fontSize: 12,
                        fontWeight: t.wMedium,
                        fontVariations: t.varMedium,
                        color: t.textSecondary,
                      ),
                    ),
                    const SizedBox(height: 6),
                    WinTextBox(
                      controller: _codeCtrl,
                      placeholder: '510300 / 00700 / 0001067983',
                    ),
                    const SizedBox(height: 12),
                    Text(
                      '名称',
                      style: TextStyle(
                        fontSize: 12,
                        fontWeight: t.wMedium,
                        fontVariations: t.varMedium,
                        color: t.textSecondary,
                      ),
                    ),
                    const SizedBox(height: 6),
                    WinTextBox(
                      controller: _nameCtrl,
                      placeholder: '如 沪深300ETF / 腾讯控股',
                    ),
                    const SizedBox(height: 12),
                    Text(
                      '分类标签（可选）',
                      style: TextStyle(
                        fontSize: 12,
                        fontWeight: t.wMedium,
                        fontVariations: t.varMedium,
                        color: t.textSecondary,
                      ),
                    ),
                    const SizedBox(height: 6),
                    WinTextBox(
                      controller: _catCtrl,
                      placeholder: '如 核心宽基 / 南向权重',
                      onSubmitted: (_) => _submit(),
                    ),
                  ],
                ),
              ),
              Container(
                padding: const EdgeInsets.symmetric(horizontal: 24, vertical: 14),
                decoration: BoxDecoration(
                  color: t.micaBg,
                  border: Border(top: BorderSide(color: t.borderSubtle)),
                ),
                child: Row(
                  mainAxisAlignment: MainAxisAlignment.end,
                  children: [
                    WinButton(
                      variant: WinButtonVariant.subtle,
                      label: '取消',
                      onPressed: _saving ? null : () => Navigator.of(context).pop(),
                    ),
                    const SizedBox(width: 8),
                    WinButton(
                      variant: WinButtonVariant.accent,
                      label: _saving ? '保存中…' : '保存',
                      onPressed: _saving ? null : _submit,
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

class _M3WatchlistAddSheet extends StatefulWidget {
  const _M3WatchlistAddSheet({
    required this.initialMarket,
    required this.marketOptions,
    required this.onSave,
    required this.onShowToast,
  });

  final String initialMarket;
  final List<({String value, String label, String? badge})> marketOptions;
  final Future<void> Function(String market, String code, String name, String cat) onSave;
  final void Function(String message, {String? actionLabel, VoidCallback? onAction}) onShowToast;

  @override
  State<_M3WatchlistAddSheet> createState() => _M3WatchlistAddSheetState();
}

class _M3WatchlistAddSheetState extends State<_M3WatchlistAddSheet> {
  late String _market = widget.initialMarket;
  final TextEditingController _codeCtrl = TextEditingController();
  final TextEditingController _nameCtrl = TextEditingController();
  final TextEditingController _catCtrl = TextEditingController();
  bool _saving = false;

  @override
  void dispose() {
    _codeCtrl.dispose();
    _nameCtrl.dispose();
    _catCtrl.dispose();
    super.dispose();
  }

  Future<void> _pickMarket() async {
    final picked = await showM3OptionPickerSheet<String>(
      context: context,
      title: '选择所属市场',
      subtitle: '选择要加入监控池的三地市场分类',
      currentValue: _market,
      options: widget.marketOptions,
    );
    if (picked != null && mounted) {
      setState(() => _market = picked);
    }
  }

  Future<void> _submit() async {
    final code = _codeCtrl.text.trim();
    if (code.isEmpty || _saving) return;
    setState(() => _saving = true);
    try {
      await widget.onSave(_market, code, _nameCtrl.text.trim(), _catCtrl.text.trim());
      if (mounted) Navigator.of(context).pop();
      widget.onShowToast('已加入监控池');
    } catch (e) {
      if (mounted) setState(() => _saving = false);
      widget.onShowToast('新增失败：$e');
    }
  }

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final marketLabel = widget.marketOptions.where((o) => o.value == _market).firstOrNull?.label ?? _market;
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
            padding: const EdgeInsets.fromLTRB(18, 10, 18, 18),
            child: Column(
              mainAxisSize: MainAxisSize.min,
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                Center(
                  child: Container(
                    width: 38,
                    height: 4,
                    margin: const EdgeInsets.only(bottom: 14),
                    decoration: BoxDecoration(
                      color: t.borderStrong,
                      borderRadius: BorderRadius.circular(99),
                    ),
                  ),
                ),
                Text(
                  '新增三地资金监控标的',
                  style: TextStyle(
                    fontSize: 17,
                    fontWeight: t.wSemiBold,
                    fontVariations: t.varSemiBold,
                    color: t.textPrimary,
                  ),
                ),
                const SizedBox(height: 14),
                InkWell(
                  borderRadius: BorderRadius.circular(14),
                  onTap: _saving ? null : _pickMarket,
                  child: Container(
                    padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 12),
                    decoration: BoxDecoration(
                      color: t.surfaceLow,
                      borderRadius: BorderRadius.circular(14),
                      border: Border.all(color: t.borderSubtle),
                    ),
                    child: Row(
                      children: [
                        Expanded(
                          child: Column(
                            crossAxisAlignment: CrossAxisAlignment.start,
                            children: [
                              Text(
                                '所属市场',
                                style: TextStyle(fontSize: 11.5, color: t.textSecondary),
                              ),
                              const SizedBox(height: 2),
                              Text(
                                marketLabel,
                                style: TextStyle(
                                  fontSize: 13.5,
                                  fontWeight: t.wSemiBold,
                                  fontVariations: t.varSemiBold,
                                  color: t.textPrimary,
                                ),
                              ),
                            ],
                          ),
                        ),
                        Icon(Icons.unfold_more_rounded, size: 18, color: t.textSecondary),
                      ],
                    ),
                  ),
                ),
                const SizedBox(height: 10),
                TextField(
                  controller: _codeCtrl,
                  decoration: const InputDecoration(
                    labelText: '代码 / CIK',
                    hintText: '510300 / 00700 / 0001067983',
                    isDense: true,
                  ),
                ),
                const SizedBox(height: 10),
                TextField(
                  controller: _nameCtrl,
                  decoration: const InputDecoration(labelText: '名称', isDense: true),
                ),
                const SizedBox(height: 10),
                TextField(
                  controller: _catCtrl,
                  decoration: const InputDecoration(labelText: '分类标签（可选）', isDense: true),
                ),
                const SizedBox(height: 16),
                Row(
                  children: [
                    Expanded(
                      child: OutlinedButton(
                        onPressed: _saving ? null : () => Navigator.of(context).pop(),
                        child: const Text('取消'),
                      ),
                    ),
                    const SizedBox(width: 10),
                    Expanded(
                      child: FilledButton(
                        onPressed: _saving ? null : _submit,
                        child: Text(_saving ? '保存中…' : '保存'),
                      ),
                    ),
                  ],
                ),
              ],
            ),
          ),
        ),
      ),
    );
  }
}
