import 'package:flutter/material.dart';

import '../core/capital_models.dart';
import '../desktop/winui_controls.dart';
import '../design/design_tokens.dart';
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

  Future<void> _openAddDialog() async {
    String market = _marketFilter == 'all' ? 'cn_etf' : _marketFilter;
    final codeCtrl = TextEditingController();
    final nameCtrl = TextEditingController();
    final catCtrl = TextEditingController();
    var saving = false;

    await showDialog<void>(
      context: context,
      builder: (ctx) => StatefulBuilder(
        builder: (ctx, setDlg) => AlertDialog(
          title: const Text('新增三地资金监控标的'),
          content: SizedBox(
            width: 360,
            child: Column(
              mainAxisSize: MainAxisSize.min,
              children: [
                DropdownButtonFormField<String>(
                  initialValue: market,
                  decoration: const InputDecoration(labelText: '所属市场', isDense: true),
                  items: const [
                    DropdownMenuItem(value: 'cn_etf', child: Text('A 股核心 ETF (如 510300)')),
                    DropdownMenuItem(value: 'hk_stock', child: Text('港股 CCASS 标的 (如 00700)')),
                    DropdownMenuItem(value: 'us_inst', child: Text('美股 13F 机构 CIK (如 0001067983)')),
                  ],
                  onChanged: saving
                      ? null
                      : (v) {
                          if (v != null) setDlg(() => market = v);
                        },
                ),
                const SizedBox(height: 10),
                TextField(
                  controller: codeCtrl,
                  decoration: const InputDecoration(
                    labelText: '代码 / CIK',
                    hintText: '510300 / 00700 / 0001067983',
                    isDense: true,
                  ),
                ),
                const SizedBox(height: 10),
                TextField(
                  controller: nameCtrl,
                  decoration: const InputDecoration(labelText: '名称', isDense: true),
                ),
                const SizedBox(height: 10),
                TextField(
                  controller: catCtrl,
                  decoration: const InputDecoration(labelText: '分类标签（可选）', isDense: true),
                ),
              ],
            ),
          ),
          actions: [
            TextButton(
              onPressed: saving ? null : () => Navigator.of(ctx).pop(),
              child: const Text('取消'),
            ),
            FilledButton(
              onPressed: saving
                  ? null
                  : () async {
                      if (codeCtrl.text.trim().isEmpty) return;
                      setDlg(() => saving = true);
                      try {
                        await widget.capital.addWatchItem(
                          market: market,
                          code: codeCtrl.text.trim(),
                          name: nameCtrl.text.trim(),
                          category: catCtrl.text.trim(),
                        );
                        if (ctx.mounted) Navigator.of(ctx).pop();
                        widget.onShowToast('已加入监控池');
                      } catch (e) {
                        setDlg(() => saving = false);
                        widget.onShowToast('新增失败：$e');
                      }
                    },
              child: Text(saving ? '保存中…' : '保存'),
            ),
          ],
        ),
      ),
    );
    codeCtrl.dispose();
    nameCtrl.dispose();
    catCtrl.dispose();
  }

  Future<void> _confirmDelete(CapitalWatchItem item) async {
    final ok = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: const Text('移除监控标的'),
        content: Text('确定从监控池移除「${item.name} (${item.code})」吗？'),
        actions: [
          TextButton(onPressed: () => Navigator.of(ctx).pop(false), child: const Text('取消')),
          FilledButton(onPressed: () => Navigator.of(ctx).pop(true), child: const Text('移除')),
        ],
      ),
    );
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
                  child: Row(
                    children: [
                      for (final m in const [
                        ('all', '全部'),
                        ('cn_etf', 'A股 ETF'),
                        ('hk_stock', '港股 CCASS'),
                        ('us_inst', '美股 13F 机构'),
                      ])
                        Padding(
                          padding: const EdgeInsets.only(right: 6),
                          child: ChoiceChip(
                            label: Text(m.$2),
                            selected: _marketFilter == m.$1,
                            onSelected: (_) => setState(() => _marketFilter = m.$1),
                            visualDensity: VisualDensity.compact,
                            labelStyle: TextStyle(fontSize: 12, fontWeight: t.wMedium),
                          ),
                        ),
                    ],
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
                                        style: TextStyle(fontSize: 13.5, fontWeight: t.wSemiBold, color: t.textPrimary),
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
        _ => m,
      };
}
