import 'dart:math' as math;

import 'package:flutter/material.dart';

import '../core/quant_models.dart';
import '../design/design_tokens.dart';
import '../views/capital_view.dart';

/// Displays selected symbol's live OHLCV candlestick + EMA9 chart and latest market metrics,
/// responsive across Desktop WinUI and narrow Android (~360dp) screens.
class SymbolMarketQuoteCard extends StatelessWidget {
  const SymbolMarketQuoteCard({
    super.key,
    required this.symbol,
    required this.timeframe,
    required this.bars,
    required this.loading,
    required this.onChangeTimeframe,
    required this.onRefresh,
  });

  final String symbol;
  final String timeframe;
  final List<MarketBarItem> bars;
  final bool loading;
  final ValueChanged<String> onChangeTimeframe;
  final VoidCallback onRefresh;

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final latest = bars.isNotEmpty ? bars.last : null;
    final first = bars.isNotEmpty ? bars.first : null;
    double changePct = 0;
    if (latest != null && first != null && first.open > 0) {
      changePct = (latest.close - first.open) / first.open * 100.0;
    }
    final maxHigh = bars.isEmpty ? 0.0 : bars.map((b) => b.high).reduce(math.max);
    final minLow = bars.isEmpty ? 0.0 : bars.map((b) => b.low).reduce(math.min);
    final sumVol = bars.fold<double>(0.0, (acc, b) => acc + b.volume);
    final upColor = t.green;
    final downColor = t.danger;
    final deltaColor = changePct >= 0 ? upColor : downColor;

    return CapitalPanelCard(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Icon(Icons.show_chart_rounded, size: 16, color: t.accent),
              const SizedBox(width: 6),
              Expanded(
                child: Text(
                  '标的行情走势 · $symbol',
                  style: TextStyle(
                    fontSize: 13.5,
                    fontWeight: t.wSemiBold,
                    fontVariations: t.varSemiBold,
                    color: t.textPrimary,
                  ),
                  overflow: TextOverflow.ellipsis,
                ),
              ),
              IconButton(
                onPressed: loading ? null : onRefresh,
                icon: loading
                    ? SizedBox(
                        width: 14,
                        height: 14,
                        child: CircularProgressIndicator(strokeWidth: 2, color: t.accent),
                      )
                    : Icon(Icons.refresh_rounded, size: 16, color: t.textSecondary),
                tooltip: '刷新行情',
                visualDensity: VisualDensity.compact,
                constraints: const BoxConstraints(minWidth: 30, minHeight: 30),
              ),
            ],
          ),
          const SizedBox(height: 6),
          Wrap(
            spacing: 8,
            runSpacing: 6,
            crossAxisAlignment: WrapCrossAlignment.center,
            children: [
              LayoutBuilder(
                builder: (context, constraints) {
                  final tfToggle = CapitalSegmentedToggle<String>(
                    value: timeframe,
                    onChanged: onChangeTimeframe,
                    options: const [
                      ('1m', '1m'),
                      ('5m', '5m'),
                      ('30m', '30m'),
                      ('1d', '日线'),
                    ],
                  );
                  if (constraints.maxWidth >= 220) {
                    return tfToggle;
                  }
                  return SingleChildScrollView(
                    scrollDirection: Axis.horizontal,
                    child: tfToggle,
                  );
                },
              ),
              if (latest != null) ...[
                Text(
                  latest.close.toStringAsFixed(2),
                  style: TextStyle(
                    fontSize: 17,
                    fontWeight: t.wSemiBold,
                    fontVariations: t.varSemiBold,
                    color: t.textPrimary,
                  ),
                ),
                CapitalBadge(
                  text: '${changePct >= 0 ? '+' : ''}${changePct.toStringAsFixed(2)}%',
                  bg: deltaColor.withValues(alpha: 0.14),
                  fg: deltaColor,
                ),
              ],
            ],
          ),
          if (latest != null) ...[
            const SizedBox(height: 6),
            Wrap(
              spacing: 12,
              runSpacing: 4,
              children: [
                Text('最高 ${maxHigh.toStringAsFixed(2)}',
                    style: TextStyle(fontSize: 11.5, fontWeight: t.wRegular, fontVariations: t.varRegular, color: t.textSecondary)),
                Text('最低 ${minLow.toStringAsFixed(2)}',
                    style: TextStyle(fontSize: 11.5, fontWeight: t.wRegular, fontVariations: t.varRegular, color: t.textSecondary)),
                Text('最新量 ${latest.volume.toStringAsFixed(0)}',
                    style: TextStyle(fontSize: 11.5, fontWeight: t.wRegular, fontVariations: t.varRegular, color: t.textSecondary)),
                Text('区间量 ${sumVol.toStringAsFixed(0)}',
                    style: TextStyle(fontSize: 11.5, fontWeight: t.wRegular, fontVariations: t.varRegular, color: t.textSecondary)),
                if (latest.source.isNotEmpty)
                  Text('源:${latest.source}',
                      style: TextStyle(fontSize: 11, fontWeight: t.wRegular, fontVariations: t.varRegular, color: t.textTertiary)),
              ],
            ),
          ],
          const SizedBox(height: 10),
          if (bars.isEmpty)
            Container(
              height: 120,
              alignment: Alignment.center,
              decoration: BoxDecoration(
                color: t.layerBg,
                borderRadius: BorderRadius.circular(8),
                border: Border.all(color: t.borderSubtle),
              ),
              child: Text(
                loading ? '正在拉取内存环形 K 线…' : '当前标的暂无 1m 内存 K 线（请检查对应采集侧车或切换示例标的）',
                style: TextStyle(fontSize: 12, color: t.textSecondary),
                textAlign: TextAlign.center,
              ),
            )
          else
            Container(
              height: 172,
              padding: const EdgeInsets.fromLTRB(8, 10, 8, 6),
              decoration: BoxDecoration(
                color: t.layerBg,
                borderRadius: BorderRadius.circular(8),
                border: Border.all(color: t.borderSubtle),
              ),
              child: CustomPaint(
                size: Size.infinite,
                painter: _MiniCandleChartPainter(
                  bars: bars,
                  upColor: upColor,
                  downColor: downColor,
                  emaColor: t.accent,
                  gridColor: t.borderSubtle,
                ),
              ),
            ),
        ],
      ),
    );
  }
}

class _MiniCandleChartPainter extends CustomPainter {
  _MiniCandleChartPainter({
    required this.bars,
    required this.upColor,
    required this.downColor,
    required this.emaColor,
    required this.gridColor,
  });

  final List<MarketBarItem> bars;
  final Color upColor;
  final Color downColor;
  final Color emaColor;
  final Color gridColor;

  @override
  void paint(Canvas canvas, Size size) {
    if (bars.isEmpty || size.width <= 0 || size.height <= 0) return;

    final priceHeight = size.height * 0.74;
    final volTop = size.height * 0.80;
    final volHeight = size.height - volTop;

    final gridPaint = Paint()
      ..color = gridColor.withValues(alpha: 0.55)
      ..strokeWidth = 0.8;
    for (int i = 1; i <= 2; i++) {
      final y = priceHeight * (i / 3.0);
      canvas.drawLine(Offset(0, y), Offset(size.width, y), gridPaint);
    }

    double minP = bars.first.low;
    double maxP = bars.first.high;
    double maxV = 1.0;
    for (final b in bars) {
      if (b.low < minP) minP = b.low;
      if (b.high > maxP) maxP = b.high;
      if (b.volume > maxV) maxV = b.volume;
    }
    final range = math.max(1e-6, maxP - minP);
    double yForPrice(double p) => priceHeight - ((p - minP) / range) * (priceHeight - 4) - 2;

    final step = size.width / bars.length;
    final candleW = math.max(2.0, math.min(10.0, step * 0.62));
    final emaPath = Path();
    double ema = bars.first.close;
    const k = 2.0 / 10.0;

    for (int i = 0; i < bars.length; i++) {
      final b = bars[i];
      final cx = i * step + step * 0.5;
      final isUp = b.close >= b.open;
      final c = isUp ? upColor : downColor;
      final paint = Paint()
        ..color = c
        ..strokeWidth = 1.1;

      canvas.drawLine(Offset(cx, yForPrice(b.high)), Offset(cx, yForPrice(b.low)), paint);
      final topY = yForPrice(math.max(b.open, b.close));
      final botY = yForPrice(math.min(b.open, b.close));
      final bodyH = math.max(1.5, botY - topY);
      canvas.drawRect(Rect.fromLTWH(cx - candleW / 2, topY, candleW, bodyH), paint);

      final vh = (b.volume / maxV) * volHeight;
      canvas.drawRect(
        Rect.fromLTWH(cx - candleW / 2, size.height - vh, candleW, vh),
        Paint()..color = c.withValues(alpha: 0.42),
      );

      ema = i == 0 ? b.close : (b.close * k + ema * (1.0 - k));
      final ey = yForPrice(ema);
      if (i == 0) {
        emaPath.moveTo(cx, ey);
      } else {
        emaPath.lineTo(cx, ey);
      }
    }

    canvas.drawPath(
      emaPath,
      Paint()
        ..color = emaColor
        ..style = PaintingStyle.stroke
        ..strokeWidth = 1.5,
    );
  }

  @override
  bool shouldRepaint(covariant _MiniCandleChartPainter old) =>
      old.bars != bars || old.upColor != upColor || old.downColor != downColor;
}
