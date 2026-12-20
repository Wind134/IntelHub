import 'dart:async';

import 'package:flutter/material.dart';

import '../core/api_client.dart';
import '../core/quant_models.dart';
import '../design/design_tokens.dart';
import '../desktop/winui_controls.dart';

/// Reusable anti-mistake ticker lookup and confirmation card (CN/HK/US/CRYPTO).
/// Blocks submission until live metadata confirms the ticker exists and is not yet watched.
class SymbolLookupInputCard extends StatefulWidget {
  const SymbolLookupInputCard({
    super.key,
    required this.api,
    required this.isDesktop,
    required this.onConfirmAdd,
  });

  final IntelApiClient api;
  final bool isDesktop;
  final Future<void> Function(SymbolLookupResult verified) onConfirmAdd;

  @override
  State<SymbolLookupInputCard> createState() => _SymbolLookupInputCardState();
}

class _SymbolLookupInputCardState extends State<SymbolLookupInputCard> {
  final TextEditingController _ctrl = TextEditingController();
  Timer? _debounce;
  String _market = 'auto';
  bool _lookingUp = false;
  bool _adding = false;
  int _lookupSeq = 0;
  SymbolLookupResult? _result;

  static const _marketOpts = <(String, String)>[
    ('auto', '自动识别'),
    ('cn', 'A股'),
    ('hk', '港股'),
    ('us', '美股'),
    ('crypto', '加密'),
  ];

  @override
  void dispose() {
    _debounce?.cancel();
    _ctrl.dispose();
    super.dispose();
  }

  void _onInputChanged(String _) {
    _debounce?.cancel();
    ++_lookupSeq; // Invalidate any in-flight lookup immediately
    final q = _ctrl.text.trim();
    setState(() {
      _result = null;
      _lookingUp = false;
    });
    if (q.isEmpty) {
      return;
    }
    _debounce = Timer(const Duration(milliseconds: 400), _runLookup);
  }

  Future<void> _runLookup() async {
    _debounce?.cancel();
    final q = _ctrl.text.trim();
    if (q.isEmpty) return;
    final seq = ++_lookupSeq;
    setState(() {
      _lookingUp = true;
      _result = null;
    });
    try {
      final res = await widget.api.lookupQuantSymbol(q, market: _market);
      if (!mounted || seq != _lookupSeq) return;
      setState(() {
        _result = res;
        _lookingUp = false;
      });
    } catch (e) {
      if (!mounted || seq != _lookupSeq) return;
      setState(() {
        _result = SymbolLookupResult(found: false, error: '查询失败：$e');
        _lookingUp = false;
      });
    }
  }

  Future<void> _confirmAdd() async {
    final res = _result;
    if (res == null || !res.found || res.alreadyWatched || _adding) return;
    setState(() => _adding = true);
    try {
      await widget.onConfirmAdd(res);
      if (!mounted) return;
      _ctrl.clear();
      setState(() => _result = null);
    } catch (e) {
      if (!mounted) return;
      setState(() => _result = SymbolLookupResult(found: false, error: '添加失败：$e'));
    } finally {
      if (mounted) setState(() => _adding = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final res = _result;
    final canAdd = res != null && res.found && !res.alreadyWatched && !_adding;

    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        Wrap(
          spacing: 6,
          runSpacing: 6,
          children: _marketOpts.map((opt) {
            final selected = _market == opt.$1;
            return ChoiceChip(
              label: Text(
                opt.$2,
                style: TextStyle(
                  fontSize: 11.5,
                  fontWeight: selected ? t.wSemiBold : t.wRegular,
                  color: selected ? t.accent : t.textPrimary,
                ),
              ),
              selected: selected,
              visualDensity: VisualDensity.compact,
              onSelected: (_) {
                if (_market == opt.$1) return;
                setState(() => _market = opt.$1);
                if (_ctrl.text.trim().isNotEmpty) {
                  unawaited(_runLookup());
                }
              },
            );
          }).toList(),
        ),
        const SizedBox(height: 8),
        Row(
          children: [
            Expanded(
              child: TextField(
                controller: _ctrl,
                onChanged: _onInputChanged,
                onSubmitted: (_) => _runLookup(),
                decoration: const InputDecoration(
                  isDense: true,
                  hintText: '输入代码：600519 / 00700 / NVDA / SOL/USDT',
                  border: OutlineInputBorder(),
                ),
                style: TextStyle(fontSize: 12.5, color: t.textPrimary),
              ),
            ),
            const SizedBox(width: 8),
            if (widget.isDesktop)
              WinButton(
                variant: WinButtonVariant.standard,
                label: _lookingUp ? '查询中…' : '查询核验',
                onPressed: _lookingUp ? null : _runLookup,
              )
            else
              OutlinedButton(
                onPressed: _lookingUp ? null : _runLookup,
                child: Text(_lookingUp ? '查询中…' : '核验'),
              ),
          ],
        ),
        if (_lookingUp) ...[
          const SizedBox(height: 8),
          Row(
            children: [
              const SizedBox(
                width: 14,
                height: 14,
                child: CircularProgressIndicator(strokeWidth: 2),
              ),
              const SizedBox(width: 8),
              Text('正在实时核验标的名称与最新现价…', style: TextStyle(fontSize: 11.5, color: t.textSecondary)),
            ],
          ),
        ],
        if (res != null && res.found) ...[
          const SizedBox(height: 8),
          Container(
            padding: const EdgeInsets.all(10),
            decoration: BoxDecoration(
              color: t.accentSoft.withValues(alpha: 0.45),
              borderRadius: BorderRadius.circular(8),
              border: Border.all(color: t.accent.withValues(alpha: 0.4)),
            ),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Wrap(
                  spacing: 6,
                  runSpacing: 4,
                  crossAxisAlignment: WrapCrossAlignment.center,
                  children: [
                    Container(
                      padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 2),
                      decoration: BoxDecoration(
                        color: t.accent.withValues(alpha: 0.14),
                        borderRadius: BorderRadius.circular(4),
                      ),
                      child: Text(
                        '${res.market} · ${res.code}',
                        style: TextStyle(fontSize: 11, fontWeight: t.wSemiBold, color: t.accent),
                      ),
                    ),
                    Text(
                      res.enName.isNotEmpty && res.enName != res.name
                          ? '${res.name} (${res.enName})'
                          : res.name,
                      style: TextStyle(
                        fontSize: 14,
                        fontWeight: t.wSemiBold,
                        fontVariations: t.varSemiBold,
                        color: t.textPrimary,
                      ),
                    ),
                  ],
                ),
                const SizedBox(height: 4),
                Text(
                  '${res.exchange} · ${res.currency} ${res.lastPrice < 1 ? res.lastPrice.toStringAsFixed(4) : res.lastPrice.toStringAsFixed(2)}'
                  ' (${res.changePct >= 0 ? '+' : ''}${res.changePct.toStringAsFixed(2)}%)'
                  '${res.lotSize > 1 ? ' · 每手 ${res.lotSize} 股' : ''}',
                  style: TextStyle(fontSize: 12, color: t.textSecondary),
                ),
                const SizedBox(height: 8),
                Align(
                  alignment: Alignment.centerRight,
                  child: widget.isDesktop
                      ? WinButton(
                          variant: WinButtonVariant.accent,
                          label: res.alreadyWatched
                              ? '已在自选列表'
                              : (_adding ? '添加中…' : '确认加入自选'),
                          onPressed: canAdd ? _confirmAdd : null,
                        )
                      : FilledButton(
                          onPressed: canAdd ? _confirmAdd : null,
                          child: Text(
                            res.alreadyWatched
                                ? '已在自选列表'
                                : (_adding ? '添加中…' : '确认加入自选'),
                          ),
                        ),
                ),
              ],
            ),
          ),
        ] else if (res != null && !res.found) ...[
          const SizedBox(height: 8),
          Container(
            padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 7),
            decoration: BoxDecoration(
              color: t.danger.withValues(alpha: 0.10),
              borderRadius: BorderRadius.circular(8),
              border: Border.all(color: t.danger.withValues(alpha: 0.35)),
            ),
            child: Row(
              children: [
                Icon(Icons.error_outline_rounded, size: 15, color: t.danger),
                const SizedBox(width: 6),
                Expanded(
                  child: Text(
                    res.error.isNotEmpty ? res.error : '未找到对应标的，请检查代码后重试',
                    style: TextStyle(fontSize: 11.5, color: t.danger),
                  ),
                ),
              ],
            ),
          ),
        ],
      ],
    );
  }
}
