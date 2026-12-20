import 'dart:async';
import 'dart:math' as math;

import 'package:flutter/material.dart';

import '../core/quant_models.dart';
import '../design/design_tokens.dart';
import '../design/motion_physics.dart';
import '../desktop/winui_controls.dart';
import '../state/capital_store.dart';
import '../views/capital_view.dart';

String? _activeApprovalIntentId;

/// Opens a single non-stacking approval popup (Fluent Dialog on desktop, BottomSheet on mobile)
/// for a pending 5m TTL OrderIntent.
Future<void> showQuantIntentApprovalPopup({
  required BuildContext context,
  required CapitalStore capital,
  required QuantOrderIntent intent,
  required bool isDesktop,
  required void Function(String message, {String? actionLabel, VoidCallback? onAction}) onShowToast,
  VoidCallback? onOpenQuantTab,
  int Function()? nowUnixProvider,
}) async {
  if (intent.intentId.trim().isEmpty) return;
  if (intent.status.toUpperCase() != 'PENDING') return;
  if (_activeApprovalIntentId == intent.intentId) return;
  if (_activeApprovalIntentId != null) {
    onShowToast('新增待审批下单：${intent.symbol}，请稍后在量化页处理');
    return;
  }

  _activeApprovalIntentId = intent.intentId;
  try {
    if (isDesktop) {
      await showIntelDialog<void>(
        context: context,
        isDesktop: true,
        barrierColor: Colors.black.withValues(alpha: 0.36),
        builder: (ctx) => Dialog(
          backgroundColor: ctx.intelTokens.layerBg,
          surfaceTintColor: Colors.transparent,
          insetPadding: const EdgeInsets.symmetric(horizontal: 20, vertical: 24),
          shape: RoundedRectangleBorder(
            borderRadius: BorderRadius.circular(ctx.intelTokens.sheetRadius),
            side: BorderSide(color: ctx.intelTokens.borderSubtle),
          ),
          child: ConstrainedBox(
            constraints: const BoxConstraints(maxWidth: 460),
            child: _QuantApprovalPopupBody(
              capital: capital,
              intent: intent,
              isDesktop: true,
              onShowToast: onShowToast,
              onOpenQuantTab: onOpenQuantTab,
              nowUnixProvider: nowUnixProvider,
            ),
          ),
        ),
      );
    } else {
      IntelHaptics.medium();
      await showIntelBottomSheet<void>(
        context: context,
        isScrollControlled: true,
        useSafeArea: true,
        haptic: false,
        backgroundColor: Colors.transparent,
        barrierColor: Colors.black.withValues(alpha: 0.38),
        builder: (ctx) => Container(
          decoration: BoxDecoration(
            color: ctx.intelTokens.layerBg,
            borderRadius: BorderRadius.vertical(
              top: Radius.circular(ctx.intelTokens.sheetRadius),
            ),
            border: Border(top: BorderSide(color: ctx.intelTokens.borderSubtle)),
          ),
          child: _QuantApprovalPopupBody(
            capital: capital,
            intent: intent,
            isDesktop: false,
            onShowToast: onShowToast,
            onOpenQuantTab: onOpenQuantTab,
            nowUnixProvider: nowUnixProvider,
          ),
        ),
      );
    }
  } finally {
    if (_activeApprovalIntentId == intent.intentId) {
      _activeApprovalIntentId = null;
    }
  }
}

class _QuantApprovalPopupBody extends StatefulWidget {
  const _QuantApprovalPopupBody({
    required this.capital,
    required this.intent,
    required this.isDesktop,
    required this.onShowToast,
    this.onOpenQuantTab,
    this.nowUnixProvider,
  });

  final CapitalStore capital;
  final QuantOrderIntent intent;
  final bool isDesktop;
  final void Function(String message, {String? actionLabel, VoidCallback? onAction}) onShowToast;
  final VoidCallback? onOpenQuantTab;
  final int Function()? nowUnixProvider;

  @override
  State<_QuantApprovalPopupBody> createState() => _QuantApprovalPopupBodyState();
}

class _QuantApprovalPopupBodyState extends State<_QuantApprovalPopupBody> {
  Timer? _ticker;
  int _nowUnix = 0;
  bool _submitting = false;
  String? _inlineError;

  @override
  void initState() {
    super.initState();
    _syncClock();
    _ticker = Timer.periodic(const Duration(seconds: 1), (_) {
      if (mounted) setState(_syncClock);
    });
  }

  void _syncClock() {
    _nowUnix = widget.nowUnixProvider?.call() ?? (DateTime.now().millisecondsSinceEpoch ~/ 1000);
  }

  @override
  void dispose() {
    _ticker?.cancel();
    super.dispose();
  }

  String _formatCountdown(int sec) {
    if (sec <= 0) return '已过期';
    final m = (sec ~/ 60).toString().padLeft(2, '0');
    final s = (sec % 60).toString().padLeft(2, '0');
    return '$m:$s';
  }

  void _safePop() {
    if (!mounted) return;
    if (ModalRoute.of(context)?.isCurrent ?? false) {
      Navigator.of(context).pop();
    }
  }

  Future<void> _approve() async {
    if (_submitting) return;
    setState(() {
      _submitting = true;
      _inlineError = null;
    });
    try {
      await widget.capital.approveOrderIntent(widget.intent.intentId);
      if (!mounted) return;
      _safePop();
      widget.onShowToast(
        '已批准并执行：${widget.intent.symbol} ${widget.intent.side} ${widget.intent.qty}',
      );
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _submitting = false;
        _inlineError = e.toString().replaceFirst('HttpException: ', '');
      });
    }
  }

  Future<void> _reject() async {
    if (_submitting) return;
    setState(() {
      _submitting = true;
      _inlineError = null;
    });
    try {
      await widget.capital.rejectOrderIntent(
        widget.intent.intentId,
        reason: '客户端弹窗手动拒绝',
      );
      if (!mounted) return;
      _safePop();
      widget.onShowToast('已拒绝下单意图：${widget.intent.symbol}');
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _submitting = false;
        _inlineError = e.toString().replaceFirst('HttpException: ', '');
      });
    }
  }

  Widget _metricCell(IntelDesignTokens t, String label, String value, {Color? valueColor}) {
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 8),
      decoration: BoxDecoration(
        color: t.cardBg,
        borderRadius: BorderRadius.circular(8),
        border: Border.all(color: t.borderSubtle),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        mainAxisSize: MainAxisSize.min,
        children: [
          Text(label, style: TextStyle(fontSize: 11, color: t.textTertiary)),
          const SizedBox(height: 2),
          Text(
            value,
            style: TextStyle(
              fontSize: 13,
              fontWeight: t.wSemiBold,
              fontVariations: t.varSemiBold,
              color: valueColor ?? t.textPrimary,
            ),
            overflow: TextOverflow.ellipsis,
          ),
        ],
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final it = widget.intent;
    final remSec = it.expiresAt > 0 ? it.expiresAt - _nowUnix : 300;
    final expired = it.expiresAt > 0 && remSec <= 0;
    final sideColor = it.side == 'BUY' ? t.green : t.danger;
    final isReal = it.expectedTrdEnv.toUpperCase() == 'REAL';

    final content = Column(
      mainAxisSize: MainAxisSize.min,
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        if (!widget.isDesktop) ...[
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
        ],
        Row(
          children: [
            Icon(Icons.bolt_rounded, size: 18, color: t.amber),
            const SizedBox(width: 6),
            Expanded(
              child: Text(
                '待人工审批下单',
                style: TextStyle(
                  fontSize: 16,
                  fontWeight: t.wSemiBold,
                  fontVariations: t.varSemiBold,
                  color: t.textPrimary,
                ),
                overflow: TextOverflow.ellipsis,
              ),
            ),
            CapitalBadge(
              text: expired ? 'TTL 已过期' : '剩余 ${_formatCountdown(remSec)}',
              bg: (expired ? t.danger : t.amber).withValues(alpha: 0.14),
              fg: expired ? t.danger : t.amber,
            ),
          ],
        ),
        const SizedBox(height: 10),
        Wrap(
          spacing: 6,
          runSpacing: 6,
          crossAxisAlignment: WrapCrossAlignment.center,
          children: [
            CapitalBadge(
              text: '${it.side} · ${it.market}',
              bg: sideColor.withValues(alpha: 0.14),
              fg: sideColor,
            ),
            CapitalBadge(
              text: isReal ? '实盘 · REAL' : '模拟 · ${it.expectedTrdEnv}',
              bg: (isReal ? t.danger : t.accent).withValues(alpha: 0.12),
              fg: isReal ? t.danger : t.accent,
            ),
          ],
        ),
        const SizedBox(height: 8),
        Text(
          it.symbol,
          style: TextStyle(
            fontSize: 18,
            fontWeight: t.wSemiBold,
            fontVariations: t.varSemiBold,
            color: t.textPrimary,
          ),
        ),
        if (it.accountId.isNotEmpty) ...[
          const SizedBox(height: 2),
          Text(
            '账户：${it.accountId} · 单号：${it.intentId}',
            style: TextStyle(fontSize: 11.5, color: t.textTertiary),
          ),
        ],
        const SizedBox(height: 12),
        LayoutBuilder(
          builder: (ctx, cons) {
            final twoColWidth = (cons.maxWidth - 8) / 2;
            return Wrap(
              spacing: 8,
              runSpacing: 8,
              children: [
                SizedBox(
                  width: twoColWidth,
                  child: _metricCell(t, '数量', '${it.qty}'),
                ),
                SizedBox(
                  width: twoColWidth,
                  child: _metricCell(t, '参考价', it.refPrice.toStringAsFixed(2)),
                ),
                if (it.limitPrice > 0)
                  SizedBox(
                    width: twoColWidth,
                    child: _metricCell(t, '限价', it.limitPrice.toStringAsFixed(2)),
                  ),
                if (it.stopLoss > 0)
                  SizedBox(
                    width: twoColWidth,
                    child: _metricCell(
                      t,
                      '硬止损',
                      it.stopLoss.toStringAsFixed(2),
                      valueColor: t.danger,
                    ),
                  ),
                SizedBox(
                  width: twoColWidth,
                  child: _metricCell(t, '风险占比', '${it.riskPct.toStringAsFixed(2)}%'),
                ),
                SizedBox(
                  width: twoColWidth,
                  child: _metricCell(t, '滑点护栏', '${it.maxSlippagePct.toStringAsFixed(1)}%'),
                ),
              ],
            );
          },
        ),
        if (it.rationale.trim().isNotEmpty) ...[
          const SizedBox(height: 10),
          Container(
            width: double.infinity,
            padding: const EdgeInsets.all(10),
            decoration: BoxDecoration(
              color: t.cardBg,
              borderRadius: BorderRadius.circular(8),
              border: Border.all(color: t.borderSubtle),
            ),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text('触发理由', style: TextStyle(fontSize: 11, color: t.textTertiary)),
                const SizedBox(height: 4),
                Text(
                  it.rationale.trim(),
                  style: TextStyle(fontSize: 12.5, color: t.textSecondary, height: 1.4),
                ),
              ],
            ),
          ),
        ],
        if (_inlineError != null) ...[
          const SizedBox(height: 10),
          Container(
            width: double.infinity,
            padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 8),
            decoration: BoxDecoration(
              color: t.danger.withValues(alpha: 0.12),
              borderRadius: BorderRadius.circular(8),
              border: Border.all(color: t.danger.withValues(alpha: 0.35)),
            ),
            child: Row(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Icon(Icons.error_outline_rounded, size: 15, color: t.danger),
                const SizedBox(width: 6),
                Expanded(
                  child: Text(
                    _inlineError!,
                    style: TextStyle(fontSize: 12, color: t.danger, height: 1.35),
                  ),
                ),
              ],
            ),
          ),
        ],
        const SizedBox(height: 16),
        if (widget.isDesktop)
          Wrap(
            alignment: WrapAlignment.end,
            spacing: 8,
            runSpacing: 8,
            children: [
              if (widget.onOpenQuantTab != null)
                WinButton(
                  variant: WinButtonVariant.subtle,
                  label: '去量化页',
                  onPressed: _submitting
                      ? null
                      : () {
                          Navigator.of(context).pop();
                          widget.onOpenQuantTab?.call();
                        },
                ),
              WinButton(
                variant: WinButtonVariant.subtle,
                label: '稍后处理',
                onPressed: _submitting ? null : () => Navigator.of(context).pop(),
              ),
              WinButton(
                variant: WinButtonVariant.danger,
                label: '拒绝',
                onPressed: _submitting ? null : _reject,
              ),
              WinButton(
                variant: WinButtonVariant.accent,
                label: _submitting ? '提交中…' : (expired ? '已过期' : '立即批准下单'),
                onPressed: (_submitting || expired) ? null : _approve,
              ),
            ],
          )
        else ...[
          Row(
            children: [
              Expanded(
                child: OutlinedButton(
                  onPressed: _submitting ? null : _reject,
                  style: OutlinedButton.styleFrom(
                    foregroundColor: t.danger,
                    side: BorderSide(color: t.danger.withValues(alpha: 0.45)),
                    padding: const EdgeInsets.symmetric(vertical: 12),
                  ),
                  child: const Text('拒绝'),
                ),
              ),
              const SizedBox(width: 10),
              Expanded(
                flex: 2,
                child: FilledButton(
                  onPressed: (_submitting || expired) ? null : _approve,
                  style: FilledButton.styleFrom(
                    backgroundColor: expired ? t.chipBg : t.accent,
                    padding: const EdgeInsets.symmetric(vertical: 12),
                  ),
                  child: _submitting
                      ? const SizedBox(
                          width: 16,
                          height: 16,
                          child: CircularProgressIndicator(strokeWidth: 2, color: Colors.white),
                        )
                      : Text(expired ? '已过期' : '立即批准下单'),
                ),
              ),
            ],
          ),
          const SizedBox(height: 8),
          Row(
            mainAxisAlignment: MainAxisAlignment.center,
            children: [
              if (widget.onOpenQuantTab != null) ...[
                TextButton(
                  onPressed: _submitting
                      ? null
                      : () {
                          Navigator.of(context).pop();
                          widget.onOpenQuantTab?.call();
                        },
                  child: const Text('去量化页查看'),
                ),
                const SizedBox(width: 12),
              ],
              TextButton(
                onPressed: _submitting ? null : () => Navigator.of(context).pop(),
                child: const Text('稍后处理'),
              ),
            ],
          ),
        ],
      ],
    );

    final bottomSafe = widget.isDesktop
        ? 18.0
        : math.max(MediaQuery.viewInsetsOf(context).bottom, MediaQuery.paddingOf(context).bottom) + 16.0;

    final padded = Padding(
      padding: EdgeInsets.fromLTRB(
        widget.isDesktop ? 22 : 16,
        widget.isDesktop ? 20 : 12,
        widget.isDesktop ? 22 : 16,
        bottomSafe,
      ),
      child: content,
    );

    return PopScope(
      canPop: !_submitting,
      child: SingleChildScrollView(child: padded),
    );
  }
}
