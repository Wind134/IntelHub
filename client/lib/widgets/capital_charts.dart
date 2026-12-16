import 'dart:math' as math;

import 'package:flutter/material.dart';

import '../core/capital_models.dart';
import '../design/design_tokens.dart';

class CapitalChartPoint {
  const CapitalChartPoint({
    required this.label,
    required this.barValue,
    this.lineValue,
    this.barTooltip,
    this.lineTooltip,
  });

  final String label;
  final double barValue;
  final double? lineValue;
  final String? barTooltip;
  final String? lineTooltip;
}

/// Pure-Flutter CustomPainter bar + optional cumulative line chart with hover/touch crosshair.
class CapitalBarLineChart extends StatefulWidget {
  const CapitalBarLineChart({
    super.key,
    required this.points,
    required this.valueFormatter,
    this.height = 200,
    this.barLegend = '单日净流向',
    this.lineLegend = '累计流向',
    this.emptyText = '暂无足够历史交易日曲线',
  });

  final List<CapitalChartPoint> points;
  final String Function(double v, {bool signed}) valueFormatter;
  final double height;
  final String barLegend;
  final String? lineLegend;
  final String emptyText;

  @override
  State<CapitalBarLineChart> createState() => _CapitalBarLineChartState();
}

class _CapitalBarLineChartState extends State<CapitalBarLineChart> {
  int? _hoverIdx;

  void _updateHover(Offset localPos, double width) {
    final pts = widget.points;
    if (pts.isEmpty) return;
    const padLeft = 10.0;
    const padRight = 10.0;
    final plotW = math.max(1.0, width - padLeft - padRight);
    final rel = ((localPos.dx - padLeft) / plotW).clamp(0.0, 1.0);
    final idx = pts.length == 1 ? 0 : (rel * (pts.length - 1)).round().clamp(0, pts.length - 1);
    if (_hoverIdx != idx) {
      setState(() => _hoverIdx = idx);
    }
  }

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final pts = widget.points;
    if (pts.isEmpty) {
      return SizedBox(
        height: widget.height,
        child: Center(
          child: Text(widget.emptyText, style: TextStyle(fontSize: 12.5, color: t.textTertiary)),
        ),
      );
    }

    final hasLine = pts.any((p) => p.lineValue != null);
    final activeIdx = (_hoverIdx != null && _hoverIdx! < pts.length) ? _hoverIdx! : null;
    final activePt = activeIdx != null ? pts[activeIdx] : pts.last;

    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      mainAxisSize: MainAxisSize.min,
      children: [
        // Top legend + dynamic readout
        Wrap(
          spacing: 12,
          runSpacing: 4,
          crossAxisAlignment: WrapCrossAlignment.center,
          children: [
            _LegendDot(color: capitalInflowColor(context), label: '${widget.barLegend}（正红负绿）'),
            if (hasLine && widget.lineLegend != null)
              _LegendDot(color: t.accent, label: widget.lineLegend!, isLine: true),
            Text(
              '${activePt.label}: ${activePt.barTooltip ?? widget.valueFormatter(activePt.barValue, signed: true)}'
              '${activePt.lineValue != null ? '  ·  ${widget.lineLegend ?? '累计'} ${activePt.lineTooltip ?? widget.valueFormatter(activePt.lineValue!, signed: true)}' : ''}',
              style: TextStyle(
                fontSize: 11.5,
                fontWeight: t.wSemiBold,
                fontVariations: t.varSemiBold,
                color: activeIdx != null ? t.textPrimary : t.textSecondary,
              ),
            ),
          ],
        ),
        const SizedBox(height: 8),
        LayoutBuilder(
          builder: (context, constraints) {
            final w = constraints.maxWidth.isFinite ? constraints.maxWidth : 320.0;
            return MouseRegion(
              onHover: (ev) => _updateHover(ev.localPosition, w),
              onExit: (_) {
                if (_hoverIdx != null) setState(() => _hoverIdx = null);
              },
              child: GestureDetector(
                behavior: HitTestBehavior.opaque,
                onTapDown: (d) => _updateHover(d.localPosition, w),
                onHorizontalDragUpdate: (d) => _updateHover(d.localPosition, w),
                onTapUp: (_) {},
                child: SizedBox(
                  width: w,
                  height: widget.height,
                  child: CustomPaint(
                    painter: _BarLinePainter(
                      points: pts,
                      activeIdx: activeIdx,
                      inflowColor: capitalInflowColor(context),
                      outflowColor: capitalOutflowColor(context),
                      lineColor: t.accent,
                      gridColor: t.borderSubtle,
                      labelColor: t.textTertiary,
                      labelBaseStyle: DefaultTextStyle.of(context).style.copyWith(
                            fontSize: 10,
                            fontWeight: t.wRegular,
                            fontVariations: t.varRegular,
                            height: 1.1,
                          ),
                      formatVal: (v) => widget.valueFormatter(v, signed: false),
                    ),
                  ),
                ),
              ),
            );
          },
        ),
      ],
    );
  }
}

class _LegendDot extends StatelessWidget {
  const _LegendDot({required this.color, required this.label, this.isLine = false});

  final Color color;
  final String label;
  final bool isLine;

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    return Row(
      mainAxisSize: MainAxisSize.min,
      children: [
        Container(
          width: isLine ? 12 : 8,
          height: isLine ? 2.5 : 8,
          decoration: BoxDecoration(
            color: color,
            borderRadius: BorderRadius.circular(2),
          ),
        ),
        const SizedBox(width: 5),
        Text(label, style: TextStyle(fontSize: 11, color: t.textSecondary)),
      ],
    );
  }
}

class _BarLinePainter extends CustomPainter {
  _BarLinePainter({
    required this.points,
    required this.activeIdx,
    required this.inflowColor,
    required this.outflowColor,
    required this.lineColor,
    required this.gridColor,
    required this.labelColor,
    required this.labelBaseStyle,
    required this.formatVal,
  });

  final List<CapitalChartPoint> points;
  final int? activeIdx;
  final Color inflowColor;
  final Color outflowColor;
  final Color lineColor;
  final Color gridColor;
  final Color labelColor;
  final TextStyle labelBaseStyle;
  final String Function(double) formatVal;

  @override
  void paint(Canvas canvas, Size size) {
    if (points.isEmpty || size.width < 20 || size.height < 40) return;

    const padLeft = 10.0;
    const padRight = 10.0;
    const padTop = 10.0;
    const padBottom = 22.0;
    final plotW = math.max(1.0, size.width - padLeft - padRight);
    final plotH = math.max(1.0, size.height - padTop - padBottom);

    var minBar = 0.0;
    var maxBar = 0.0;
    var hasLine = false;
    var minLine = double.infinity;
    var maxLine = -double.infinity;

    for (final p in points) {
      if (p.barValue < minBar) minBar = p.barValue;
      if (p.barValue > maxBar) maxBar = p.barValue;
      if (p.lineValue != null) {
        hasLine = true;
        if (p.lineValue! < minLine) minLine = p.lineValue!;
        if (p.lineValue! > maxLine) maxLine = p.lineValue!;
      }
    }
    if ((maxBar - minBar).abs() < 1e-6) {
      maxBar += 1.0;
      minBar -= 1.0;
    } else {
      final pad = (maxBar - minBar) * 0.12;
      if (maxBar > 0) maxBar += pad;
      if (minBar < 0) minBar -= pad;
    }

    double yForBar(double v) {
      final norm = (v - minBar) / (maxBar - minBar);
      return padTop + plotH * (1.0 - norm.clamp(0.0, 1.0));
    }

    final zeroY = yForBar(0.0);

    // Horizontal grid & zero baseline
    final gridPaint = Paint()
      ..color = gridColor
      ..strokeWidth = 1;
    for (final frac in [0.0, 0.5, 1.0]) {
      final y = padTop + plotH * frac;
      canvas.drawLine(Offset(padLeft, y), Offset(padLeft + plotW, y), gridPaint);
    }
    final zeroPaint = Paint()
      ..color = labelColor.withValues(alpha: 0.45)
      ..strokeWidth = 1;
    canvas.drawLine(Offset(padLeft, zeroY), Offset(padLeft + plotW, zeroY), zeroPaint);

    final n = points.length;
    final slotW = plotW / n;
    final barW = math.min(18.0, math.max(2.0, slotW * 0.62));

    double xForIdx(int i) => n == 1 ? padLeft + plotW / 2 : padLeft + (i + 0.5) * slotW;

    // Draw daily bars
    for (var i = 0; i < n; i++) {
      final p = points[i];
      final cx = xForIdx(i);
      final topY = yForBar(p.barValue);
      final rectTop = math.min(topY, zeroY);
      final rectH = math.max(1.5, (topY - zeroY).abs());
      final isPos = p.barValue >= 0;
      final baseCol = isPos ? inflowColor : outflowColor;
      final paint = Paint()
        ..color = activeIdx == i ? baseCol : baseCol.withValues(alpha: hasLine ? 0.72 : 0.88);
      final rrect = RRect.fromRectAndRadius(
        Rect.fromLTWH(cx - barW / 2, rectTop, barW, rectH),
        const Radius.circular(2),
      );
      canvas.drawRRect(rrect, paint);
    }

    // Draw cumulative line overlay on independent scaled range
    if (hasLine) {
      if ((maxLine - minLine).abs() < 1e-6) {
        maxLine += 1.0;
        minLine -= 1.0;
      } else {
        final lpad = (maxLine - minLine) * 0.10;
        maxLine += lpad;
        minLine -= lpad;
      }
      double yForLine(double v) {
        final norm = (v - minLine) / (maxLine - minLine);
        return padTop + plotH * (1.0 - norm.clamp(0.0, 1.0));
      }

      final linePath = Path();
      var started = false;
      Offset? lastPt;
      for (var i = 0; i < n; i++) {
        final lv = points[i].lineValue;
        if (lv == null) continue;
        final pt = Offset(xForIdx(i), yForLine(lv));
        if (!started) {
          linePath.moveTo(pt.dx, pt.dy);
          started = true;
        } else {
          linePath.lineTo(pt.dx, pt.dy);
        }
        lastPt = pt;
      }
      if (started) {
        canvas.drawPath(
          linePath,
          Paint()
            ..color = lineColor
            ..style = PaintingStyle.stroke
            ..strokeWidth = 2.0
            ..strokeCap = StrokeCap.round
            ..strokeJoin = StrokeJoin.round,
        );
        if (n == 1 && lastPt != null) {
          canvas.drawCircle(lastPt, 3.5, Paint()..color = lineColor);
        }
      }
    }

    // Crosshair & marker on hover/touch
    if (activeIdx != null && activeIdx! < n) {
      final cx = xForIdx(activeIdx!);
      canvas.drawLine(
        Offset(cx, padTop),
        Offset(cx, padTop + plotH),
        Paint()
          ..color = labelColor.withValues(alpha: 0.6)
          ..strokeWidth = 1,
      );
    }

    // X-axis first / middle / last date ticks + max/min subtle hints
    _drawText(canvas, formatVal(maxBar), Offset(padLeft, padTop - 2), labelColor, 10);
    if (minBar < -0.001) {
      _drawText(canvas, '-${formatVal(minBar.abs())}', Offset(padLeft, padTop + plotH - 12), labelColor, 10);
    }

    final bottomY = padTop + plotH + 4;
    _drawText(canvas, points.first.label, Offset(padLeft, bottomY), labelColor, 10);
    if (n >= 3) {
      final mid = points[n ~/ 2].label;
      _drawText(canvas, mid, Offset(padLeft + plotW / 2 - 22, bottomY), labelColor, 10);
    }
    if (n >= 2) {
      _drawText(
        canvas,
        points.last.label,
        Offset(padLeft + plotW - 56, bottomY),
        labelColor,
        10,
        alignRight: true,
        maxWidth: 56,
      );
    }
  }

  void _drawText(
    Canvas canvas,
    String text,
    Offset offset,
    Color color,
    double fontSize, {
    bool alignRight = false,
    double maxWidth = 100,
  }) {
    final tp = TextPainter(
      text: TextSpan(
        text: text,
        style: labelBaseStyle.copyWith(fontSize: fontSize, color: color, height: 1.1),
      ),
      textDirection: TextDirection.ltr,
      textAlign: alignRight ? TextAlign.right : TextAlign.left,
      maxLines: 1,
    )..layout(maxWidth: maxWidth);
    final dx = alignRight ? offset.dx + maxWidth - tp.width : offset.dx;
    tp.paint(canvas, Offset(dx, offset.dy));
  }

  @override
  bool shouldRepaint(covariant _BarLinePainter old) =>
      old.points != points ||
      old.activeIdx != activeIdx ||
      old.inflowColor != inflowColor ||
      old.outflowColor != outflowColor ||
      old.lineColor != lineColor ||
      old.labelBaseStyle != labelBaseStyle;
}

/// Horizontal 4-cohort CCASS holding proportion bar (Southbound / Foreign Inst / CN Inst / Internet Retail).
class CapitalCohortRatioBar extends StatelessWidget {
  const CapitalCohortRatioBar({
    super.key,
    required this.snapshot,
  });

  final HKCCASSSnapshot snapshot;

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final total = snapshot.southboundShares +
        snapshot.foreignShares +
        snapshot.cnInstShares +
        snapshot.internetShares;
    if (total <= 0) {
      return Text('暂无 CCASS 阵营持仓分布', style: TextStyle(fontSize: 12, color: t.textTertiary));
    }

    final segments = <({String label, double shares, Color color})>[
      (label: '南向港股通', shares: snapshot.southboundShares, color: capitalInflowColor(context)),
      (label: '外资投行', shares: snapshot.foreignShares, color: t.accent),
      (label: '中资机构', shares: snapshot.cnInstShares, color: t.amberBar),
      (label: '互联网散户', shares: snapshot.internetShares, color: t.green),
    ];

    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        ClipRRect(
          borderRadius: BorderRadius.circular(99),
          child: SizedBox(
            height: 10,
            child: Row(
              children: [
                for (final seg in segments)
                  if (seg.shares > 0)
                    Flexible(
                      flex: math.max(1, ((seg.shares / total) * 1000).round()),
                      child: Container(color: seg.color),
                    ),
              ],
            ),
          ),
        ),
        const SizedBox(height: 8),
        Wrap(
          spacing: 12,
          runSpacing: 6,
          children: [
            for (final seg in segments)
              Row(
                mainAxisSize: MainAxisSize.min,
                children: [
                  Container(
                    width: 8,
                    height: 8,
                    decoration: BoxDecoration(color: seg.color, shape: BoxShape.circle),
                  ),
                  const SizedBox(width: 4),
                  Text(
                    '${seg.label} ${((seg.shares / total) * 100).toStringAsFixed(1)}%',
                    style: TextStyle(fontSize: 11.5, color: t.textSecondary),
                  ),
                ],
              ),
          ],
        ),
      ],
    );
  }
}
