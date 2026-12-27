import 'package:flutter/material.dart';

import '../core/quant_models.dart';
import '../desktop/winui_controls.dart';
import '../design/design_tokens.dart';
import '../design/motion_physics.dart';
import '../views/capital_view.dart';

/// Displays live 4H crypto market regime state, Fear & Greed sentiment, and coin-specific
/// negative news warnings in plain Chinese with zero engineering jargon.
class QuantCryptoWeatherCard extends StatelessWidget {
  const QuantCryptoWeatherCard({
    super.key,
    required this.payload,
    required this.isDesktop,
    required this.loading,
    required this.selectedSymbol,
    required this.onSelectSymbol,
    required this.onRefresh,
  });

  final QuantCryptoWeatherPayload payload;
  final bool isDesktop;
  final bool loading;
  final String selectedSymbol;
  final ValueChanged<String> onSelectSymbol;
  final VoidCallback onRefresh;

  String _formatPrice(double price) {
    if (price <= 0) return '-';
    if (price >= 1000) return '\$${price.toStringAsFixed(0)}';
    if (price >= 10) return '\$${price.toStringAsFixed(2)}';
    return '\$${price.toStringAsFixed(4)}';
  }

  String _formatChange(double pct) {
    final sign = pct > 0 ? '+' : '';
    return '$sign${pct.toStringAsFixed(2)}%';
  }

  (Color fg, Color bg) _stateColors(IntelDesignTokens t, String state) {
    switch (state) {
      case 'TREND_UP':
        return (t.green, t.green.withValues(alpha: 0.14));
      case 'HIGH_RISK':
        return (t.danger, t.danger.withValues(alpha: 0.14));
      case 'CHOP_RANGE':
        return (t.amber, t.amber.withValues(alpha: 0.14));
      default:
        return (t.textSecondary, t.surfaceSubtle);
    }
  }

  (Color fg, Color bg) _fngColors(IntelDesignTokens t, int value, int change5D) {
    if (value >= 75 || change5D <= -18) {
      return (t.danger, t.danger.withValues(alpha: 0.14));
    }
    if (value <= 25) {
      return (t.amber, t.amber.withValues(alpha: 0.14));
    }
    return (t.accent, t.accentSoft);
  }

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final animDuration = MotionPhysics.resolveIn(
      context,
      isDesktop ? MotionPhysics.winuiSelectorSlide : MotionPhysics.m3CategorySlide,
    );
    final animCurve = isDesktop ? MotionPhysics.fluentStandard : MotionPhysics.m3Emphasized;

    final fngColors = _fngColors(t, payload.fngValue, payload.fngChange5D);
    final noteIsWarn = payload.fngValue >= 75 || payload.fngChange5D <= -18;

    return CapitalPanelCard(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Icon(Icons.wb_sunny_outlined, size: 16, color: t.accent),
              const SizedBox(width: 6),
              Expanded(
                child: Text(
                  '加密市场状态晴雨表（4 小时）',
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
              if (isDesktop)
                WinButton(
                  variant: WinButtonVariant.subtle,
                  label: loading ? '刷新中' : '刷新',
                  onPressed: loading ? null : onRefresh,
                )
              else
                IconButton(
                  tooltip: '刷新市场状态',
                  visualDensity: VisualDensity.compact,
                  constraints: const BoxConstraints(minWidth: 32, minHeight: 32),
                  padding: EdgeInsets.zero,
                  onPressed: loading ? null : () {
                    IntelHaptics.light();
                    onRefresh();
                  },
                  icon: loading
                      ? SizedBox(
                          width: 14,
                          height: 14,
                          child: CircularProgressIndicator(strokeWidth: 2, color: t.accent),
                        )
                      : Icon(Icons.refresh_rounded, size: 18, color: t.textSecondary),
                ),
            ],
          ),
          if (payload.fngAvailable || payload.fngStatusNote.isNotEmpty) ...[
            const SizedBox(height: 8),
            Wrap(
              spacing: 8,
              runSpacing: 6,
              crossAxisAlignment: WrapCrossAlignment.center,
              children: [
                if (payload.fngAvailable)
                  CapitalBadge(
                    text: '全网情绪 ${payload.fngValue} · ${payload.fngLabel}',
                    bg: fngColors.$2,
                    fg: fngColors.$1,
                  ),
                if (payload.fngStatusNote.isNotEmpty)
                  Text(
                    payload.fngStatusNote,
                    style: TextStyle(
                      fontSize: 11.5,
                      fontWeight: noteIsWarn ? t.wMedium : t.wRegular,
                      fontVariations: noteIsWarn ? t.varMedium : t.varRegular,
                      color: noteIsWarn ? t.danger : t.textSecondary,
                    ),
                  ),
              ],
            ),
          ],
          const SizedBox(height: 10),
          for (var i = 0; i < payload.items.length; i++) ...[
            if (i > 0) const SizedBox(height: 8),
            _buildCoinRow(
              context,
              t: t,
              item: payload.items[i],
              selected: payload.items[i].symbol.toUpperCase() == selectedSymbol.toUpperCase(),
              animDuration: animDuration,
              animCurve: animCurve,
            ),
          ],
        ],
      ),
    );
  }

  Widget _buildCoinRow(
    BuildContext context, {
    required IntelDesignTokens t,
    required QuantCryptoWeatherItem item,
    required bool selected,
    required Duration animDuration,
    required Curve animCurve,
  }) {
    final (stateFg, stateBg) = _stateColors(t, item.state);
    final badgeText = item.state == 'WARMING_UP'
        ? item.stateLabel
        : '${item.stateLabel} ${item.stateProbPct.round()}%';
    final chgColor = item.change4HPct > 0
        ? t.green
        : (item.change4HPct < 0 ? t.danger : t.textSecondary);
    final riskHigh = item.nextRiskProbPct >= 45;
    final radius = BorderRadius.circular(isDesktop ? 8 : 12);

    return Material(
      color: Colors.transparent,
      child: InkWell(
        borderRadius: radius,
        onTap: () {
          if (!isDesktop) {
            IntelHaptics.selection();
          }
          onSelectSymbol(item.symbol);
        },
        child: AnimatedContainer(
          duration: animDuration,
          curve: animCurve,
          padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 9),
          decoration: BoxDecoration(
            color: selected ? t.accentSoft.withValues(alpha: 0.45) : t.surfaceSubtle,
            borderRadius: radius,
            border: Border.all(
              color: selected ? t.accent.withValues(alpha: 0.55) : t.borderSubtle,
              width: selected ? 1.2 : 0.8,
            ),
          ),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Wrap(
                spacing: 8,
                runSpacing: 4,
                crossAxisAlignment: WrapCrossAlignment.center,
                children: [
                  Text(
                    item.displayName.isNotEmpty ? item.displayName : item.symbol,
                    style: TextStyle(
                      fontSize: 13,
                      fontWeight: t.wSemiBold,
                      fontVariations: t.varSemiBold,
                      color: t.textPrimary,
                    ),
                  ),
                  Text(
                    _formatPrice(item.price),
                    style: TextStyle(
                      fontSize: 12.5,
                      fontWeight: t.wMedium,
                      fontVariations: t.varMedium,
                      color: t.textPrimary,
                    ),
                  ),
                  Text(
                    _formatChange(item.change4HPct),
                    style: TextStyle(
                      fontSize: 11.5,
                      fontWeight: t.wMedium,
                      fontVariations: t.varMedium,
                      color: chgColor,
                    ),
                  ),
                  CapitalBadge(text: badgeText, bg: stateBg, fg: stateFg),
                ],
              ),
              const SizedBox(height: 5),
              Text(
                item.state == 'WARMING_UP'
                    ? item.actionTip
                    : '未来 4 小时波动风险 ${item.nextRiskProbPct.round()}% · ${item.actionTip}',
                style: TextStyle(
                  fontSize: 11.5,
                  height: 1.35,
                  color: riskHigh || !item.buyAllowed ? t.amber : t.textSecondary,
                ),
              ),
              if (item.newsWarning.trim().isNotEmpty) ...[
                const SizedBox(height: 6),
                Container(
                  padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 4),
                  decoration: BoxDecoration(
                    color: t.danger.withValues(alpha: 0.12),
                    borderRadius: BorderRadius.circular(6),
                    border: Border.all(color: t.danger.withValues(alpha: 0.35), width: 0.7),
                  ),
                  child: Row(
                    mainAxisSize: MainAxisSize.min,
                    children: [
                      Icon(Icons.warning_amber_rounded, size: 13, color: t.danger),
                      const SizedBox(width: 4),
                      Flexible(
                        child: Text(
                          '币种风险快讯：${item.newsWarning}',
                          maxLines: 1,
                          overflow: TextOverflow.ellipsis,
                          style: TextStyle(
                            fontSize: 11,
                            fontWeight: t.wMedium,
                            fontVariations: t.varMedium,
                            color: t.danger,
                          ),
                        ),
                      ),
                    ],
                  ),
                ),
              ],
            ],
          ),
        ),
      ),
    );
  }
}
