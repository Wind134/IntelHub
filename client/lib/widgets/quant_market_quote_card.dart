import 'dart:math' as math;

import 'package:flutter/gestures.dart';
import 'package:flutter/material.dart';

import '../core/quant_models.dart';
import '../design/design_tokens.dart';
import '../design/motion_physics.dart';
import '../views/capital_view.dart';

/// Displays selected symbol's interactive OHLCV candlestick + EMA9 chart with
/// viewport drag-pan, mouse-wheel zoom, desktop hover / mobile long-press crosshair,
/// right price axis, and bottom time axis. Responsive across Desktop and ~360dp Android.
class SymbolMarketQuoteCard extends StatefulWidget {
  const SymbolMarketQuoteCard({
    super.key,
    required this.symbol,
    this.symbolName,
    required this.timeframe,
    required this.bars,
    required this.loading,
    required this.onChangeTimeframe,
    required this.onRefresh,
  });

  final String symbol;
  final String? symbolName;
  final String timeframe;
  final List<MarketBarItem> bars;
  final bool loading;
  final ValueChanged<String> onChangeTimeframe;
  final VoidCallback onRefresh;

  @override
  State<SymbolMarketQuoteCard> createState() => _SymbolMarketQuoteCardState();
}

class _SymbolMarketQuoteCardState extends State<SymbolMarketQuoteCard> {
  static const int _minVisible = 20;
  static const int _maxVisible = 180;
  static const double _rightAxisW = 64.0;
  static const double _bottomAxisH = 18.0;

  int _visibleCount = 60;
  int _endIndex = 0;
  bool _followLatest = true;
  double _dragAccumPx = 0.0;
  bool _dragging = false;
  int? _hoveredVisibleIdx;
  bool _inspectMode = false;
  bool _inspectModeInitialized = false;
  double _lastPlotW = 240.0;
  List<double> _ema9 = const [];

  final Map<int, Offset> _activePointers = {};
  int? _pinchPointerA;
  int? _pinchPointerB;
  double? _pinchStartDist;
  int _pinchStartVisible = 60;
  int _pinchAnchorIdx = 0;
  double _pinchAnchorRatio = 0.5;

  @override
  void initState() {
    super.initState();
    _recomputeEma();
    _resetViewport();
  }

  @override
  void didUpdateWidget(covariant SymbolMarketQuoteCard oldWidget) {
    super.didUpdateWidget(oldWidget);
    final keyChanged = oldWidget.symbol != widget.symbol || oldWidget.timeframe != widget.timeframe;
    final anchorTs = (!_followLatest && oldWidget.bars.isNotEmpty && _endIndex < oldWidget.bars.length)
        ? oldWidget.bars[_endIndex].closeTimeMs
        : null;

    if (!identical(oldWidget.bars, widget.bars)) {
      _recomputeEma();
    }
    if (keyChanged) {
      _resetViewport();
      return;
    }
    if (widget.bars.isEmpty) {
      _endIndex = 0;
      _hoveredVisibleIdx = null;
      return;
    }
    if (_followLatest) {
      _endIndex = widget.bars.length - 1;
    } else if (anchorTs != null) {
      int idx = widget.bars.indexWhere((b) => b.closeTimeMs >= anchorTs);
      if (idx < 0) idx = widget.bars.length - 1;
      _endIndex = idx.clamp(math.min(widget.bars.length - 1, _visibleCount - 1), widget.bars.length - 1);
    } else {
      _endIndex = _endIndex.clamp(0, widget.bars.length - 1);
    }
  }

  void _recomputeEma() {
    final bars = widget.bars;
    if (bars.isEmpty) {
      _ema9 = const [];
      return;
    }
    const k = 2.0 / 10.0;
    final out = List<double>.filled(bars.length, 0.0);
    double ema = bars.first.close;
    out[0] = ema;
    for (int i = 1; i < bars.length; i++) {
      ema = bars[i].close * k + ema * (1.0 - k);
      out[i] = ema;
    }
    _ema9 = out;
  }

  void _resetViewport() {
    _followLatest = true;
    _visibleCount = 60;
    _endIndex = widget.bars.isEmpty ? 0 : widget.bars.length - 1;
    _dragAccumPx = 0.0;
    _dragging = false;
    _hoveredVisibleIdx = null;
  }

  void _jumpToLatest() {
    if (widget.bars.isEmpty) return;
    IntelHaptics.selection();
    setState(() {
      _followLatest = true;
      _endIndex = widget.bars.length - 1;
      _dragAccumPx = 0.0;
      _hoveredVisibleIdx = null;
    });
  }

  String _fmtPrice(double p) => p.abs() < 1 && p != 0 ? p.toStringAsFixed(4) : p.toStringAsFixed(2);

  String _fmtVol(double v) {
    if (v >= 1e8) return '${(v / 1e8).toStringAsFixed(2)}亿';
    if (v >= 1e6) return '${(v / 1e6).toStringAsFixed(2)}M';
    if (v >= 1e3) return '${(v / 1e3).toStringAsFixed(1)}K';
    return v.toStringAsFixed(0);
  }

  String _fmtTime(int closeTimeMs, String tf) {
    final dt = DateTime.fromMillisecondsSinceEpoch(closeTimeMs).toLocal();
    final mm = dt.month.toString().padLeft(2, '0');
    final dd = dt.day.toString().padLeft(2, '0');
    if (tf == '1d') {
      return '${dt.year}-$mm-$dd';
    }
    final hh = dt.hour.toString().padLeft(2, '0');
    final min = dt.minute.toString().padLeft(2, '0');
    return '$mm-$dd $hh:$min';
  }

  void _updateHover(double localX, int visibleLen, {bool haptic = false}) {
    if (visibleLen <= 0 || _lastPlotW <= 0) return;
    final idx = ((localX / _lastPlotW) * visibleLen).floor().clamp(0, visibleLen - 1);
    if (idx != _hoveredVisibleIdx) {
      if (haptic) IntelHaptics.selection();
      setState(() => _hoveredVisibleIdx = idx);
    }
  }

  void _anchorPinchPair(int idA, int idB) {
    final posA = _activePointers[idA];
    final posB = _activePointers[idB];
    final total = widget.bars.length;
    if (posA == null || posB == null || total <= _minVisible) return;
    final dist = (posA - posB).distance;
    if (dist <= 4) return;
    final midX = (posA.dx + posB.dx) / 2.0;
    final maxAllowed = math.min(_maxVisible, total);
    final curEnd = _endIndex.clamp(0, total - 1);
    final curVis = _visibleCount.clamp(_minVisible, maxAllowed);
    final curStart = math.max(0, curEnd - curVis + 1);
    final ratio = _lastPlotW > 0 ? (midX / _lastPlotW).clamp(0.0, 1.0) : 0.5;
    _pinchPointerA = idA;
    _pinchPointerB = idB;
    _pinchStartDist = dist;
    _pinchStartVisible = curVis;
    _pinchAnchorRatio = ratio;
    _pinchAnchorIdx = (curStart + (curVis - 1) * ratio).round();
    if (_hoveredVisibleIdx != null || _dragging) {
      setState(() {
        _hoveredVisibleIdx = null;
        _dragging = false;
      });
    }
  }

  void _onPointerDown(PointerDownEvent event) {
    _activePointers[event.pointer] = event.localPosition;
    if (_activePointers.length == 2) {
      final ids = _activePointers.keys.toList(growable: false);
      _anchorPinchPair(ids[0], ids[1]);
    }
  }

  void _onPointerMove(PointerMoveEvent event) {
    if (!_activePointers.containsKey(event.pointer)) return;
    _activePointers[event.pointer] = event.localPosition;
    if (_activePointers.length < 2 || _pinchPointerA == null || _pinchPointerB == null) return;
    final posA = _activePointers[_pinchPointerA!];
    final posB = _activePointers[_pinchPointerB!];
    if (posA == null || posB == null || _pinchStartDist == null || _pinchStartDist! <= 4) return;
    final total = widget.bars.length;
    if (total <= _minVisible) return;

    final curDist = (posA - posB).distance;
    if (curDist <= 4) return;

    final maxAllowed = math.min(_maxVisible, total);
    final scale = curDist / _pinchStartDist!;
    final nextVis = (_pinchStartVisible / scale).round().clamp(_minVisible, maxAllowed);
    final nextEnd = (_pinchAnchorIdx + ((nextVis - 1) * (1.0 - _pinchAnchorRatio)).round())
        .clamp(math.min(total - 1, nextVis - 1), total - 1)
        .toInt();

    if (nextVis == _visibleCount && nextEnd == _endIndex) return;
    setState(() {
      _visibleCount = nextVis;
      _endIndex = nextEnd;
      _followLatest = nextEnd >= total - 1;
      _hoveredVisibleIdx = null;
    });
  }

  void _onPointerUpOrCancel(int pointer) {
    _activePointers.remove(pointer);
    if (_activePointers.length < 2) {
      _pinchPointerA = null;
      _pinchPointerB = null;
      _pinchStartDist = null;
      _dragAccumPx = 0.0;
    } else if (pointer == _pinchPointerA || pointer == _pinchPointerB) {
      final ids = _activePointers.keys.toList(growable: false);
      _anchorPinchPair(ids[0], ids[1]);
    }
  }

  void _handleScrollZoom(PointerScrollEvent event) {
    final total = widget.bars.length;
    if (total <= _minVisible) return;
    final maxAllowed = math.min(_maxVisible, total);
    final ratio = _lastPlotW > 0 ? (event.localPosition.dx / _lastPlotW).clamp(0.0, 1.0) : 1.0;

    final curEnd = _endIndex.clamp(0, total - 1);
    final curVis = _visibleCount.clamp(_minVisible, maxAllowed);
    final curStart = math.max(0, curEnd - curVis + 1);
    final anchorIdx = (curStart + (curVis - 1) * ratio).round();

    final factor = event.scrollDelta.dy < 0 ? 0.87 : 1.15;
    final nextVis = (curVis * factor).round().clamp(_minVisible, maxAllowed);
    if (nextVis == curVis) return;

    final nextEnd = (anchorIdx + ((nextVis - 1) * (1.0 - ratio)).round())
        .clamp(math.min(total - 1, nextVis - 1), total - 1)
        .toInt();

    setState(() {
      _visibleCount = nextVis;
      _endIndex = nextEnd;
      _followLatest = nextEnd >= total - 1;
      _hoveredVisibleIdx = null;
    });
  }

  void _handleDragUpdate(DragUpdateDetails details) {
    if (_activePointers.length >= 2) return;
    final total = widget.bars.length;
    if (total == 0 || _lastPlotW <= 0) return;
    final vis = math.min(total, _visibleCount);
    final stepPx = _lastPlotW / math.max(1, vis);
    _dragAccumPx += details.delta.dx;
    if (_dragAccumPx.abs() < stepPx) return;

    final shiftBars = (_dragAccumPx / stepPx).truncate();
    if (shiftBars == 0) return;
    _dragAccumPx -= shiftBars * stepPx;

    final minEnd = math.min(total - 1, vis - 1);
    final nextEnd = (_endIndex - shiftBars).clamp(minEnd, total - 1);
    if (nextEnd == _endIndex) return;
    setState(() {
      _endIndex = nextEnd;
      _followLatest = nextEnd >= total - 1;
      _hoveredVisibleIdx = null;
    });
  }

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    if (!_inspectModeInitialized) {
      _inspectModeInitialized = true;
      _inspectMode = !t.isDesktop;
    }
    final bars = widget.bars;
    final total = bars.length;
    final effectiveVis = total == 0 ? 0 : math.min(total, _visibleCount);
    final endIdx = total == 0 ? 0 : _endIndex.clamp(math.min(total - 1, effectiveVis - 1), total - 1).toInt();
    final startIdx = total == 0 ? 0 : math.max(0, endIdx - effectiveVis + 1);
    final visibleBars = total == 0 ? const <MarketBarItem>[] : bars.sublist(startIdx, endIdx + 1);
    final visibleEma9 = total == 0 ? const <double>[] : _ema9.sublist(startIdx, endIdx + 1);

    final latest = total > 0 ? bars.last : null;
    final first = total > 0 ? bars.first : null;
    double rangePct = 0;
    if (latest != null && first != null && first.open > 0) {
      rangePct = (latest.close - first.open) / first.open * 100.0;
    }

    final activeVisIdx = (_hoveredVisibleIdx != null && _hoveredVisibleIdx! < visibleBars.length)
        ? _hoveredVisibleIdx!
        : (visibleBars.isNotEmpty ? visibleBars.length - 1 : -1);
    final activeBar = activeVisIdx >= 0 ? visibleBars[activeVisIdx] : null;
    final activeEma = activeVisIdx >= 0 ? visibleEma9[activeVisIdx] : 0.0;
    final prevClose = (activeVisIdx >= 0)
        ? ((startIdx + activeVisIdx > 0) ? bars[startIdx + activeVisIdx - 1].close : activeBar!.open)
        : 0.0;
    final barDelta = activeBar != null ? activeBar.close - prevClose : 0.0;
    final barDeltaPct = (activeBar != null && prevClose > 0) ? barDelta / prevClose * 100.0 : 0.0;

    final upColor = t.green;
    final downColor = t.danger;
    final rangeColor = rangePct >= 0 ? upColor : downColor;
    final barColor = barDelta >= 0 ? upColor : downColor;
    final chartHeight = t.isDesktop ? 250.0 : 210.0;
    const tabular = [FontFeature.tabularFigures()];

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
                  widget.symbolName != null && widget.symbolName!.trim().isNotEmpty
                      ? '标的行情走势 · ${widget.symbolName!.trim()} (${widget.symbol})'
                      : '标的行情走势 · ${widget.symbol}',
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
                onPressed: widget.loading ? null : widget.onRefresh,
                icon: widget.loading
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
                    value: widget.timeframe,
                    onChanged: (tf) {
                      IntelHaptics.selection();
                      widget.onChangeTimeframe(tf);
                    },
                    options: const [
                      ('1m', '1m'),
                      ('5m', '5m'),
                      ('30m', '30m'),
                      ('1d', '日线'),
                    ],
                  );
                  if (constraints.maxWidth >= 220) return tfToggle;
                  return SingleChildScrollView(scrollDirection: Axis.horizontal, child: tfToggle);
                },
              ),
              if (latest != null) ...[
                Text(
                  _fmtPrice(latest.close),
                  style: TextStyle(
                    fontSize: 17,
                    fontWeight: t.wSemiBold,
                    fontVariations: t.varSemiBold,
                    color: t.textPrimary,
                    fontFeatures: tabular,
                  ),
                ),
                CapitalBadge(
                  text: '${rangePct >= 0 ? '+' : ''}${rangePct.toStringAsFixed(2)}%',
                  bg: rangeColor.withValues(alpha: 0.14),
                  fg: rangeColor,
                ),
                Text(
                  '${bars.length} 根 · 视口 ${visibleBars.length}',
                  style: TextStyle(fontSize: 11, color: t.textTertiary, fontFeatures: tabular),
                ),
              ],
              if (!t.isDesktop && bars.isNotEmpty) ...[
                InkWell(
                  borderRadius: BorderRadius.circular(6),
                  onTap: () {
                    IntelHaptics.selection();
                    setState(() {
                      _inspectMode = !_inspectMode;
                      if (!_inspectMode) _hoveredVisibleIdx = null;
                    });
                  },
                  child: Container(
                    padding: const EdgeInsets.symmetric(horizontal: 7, vertical: 3),
                    decoration: BoxDecoration(
                      color: _inspectMode ? t.accentSoft : t.chipBg,
                      borderRadius: BorderRadius.circular(6),
                      border: Border.all(
                        color: _inspectMode ? t.accent.withValues(alpha: 0.4) : t.borderSubtle,
                      ),
                    ),
                    child: Row(
                      mainAxisSize: MainAxisSize.min,
                      children: [
                        Icon(
                          _inspectMode ? Icons.my_location_rounded : Icons.pan_tool_alt_outlined,
                          size: 13,
                          color: _inspectMode ? t.accent : t.textSecondary,
                        ),
                        const SizedBox(width: 4),
                        Text(
                          _inspectMode ? '看数' : '平移',
                          style: TextStyle(
                            fontSize: 11,
                            fontWeight: t.wSemiBold,
                            color: _inspectMode ? t.accent : t.textSecondary,
                          ),
                        ),
                      ],
                    ),
                  ),
                ),
                if (_hoveredVisibleIdx != null)
                  InkWell(
                    borderRadius: BorderRadius.circular(18),
                    onTap: () => setState(() => _hoveredVisibleIdx = null),
                    child: Padding(
                      padding: const EdgeInsets.all(10),
                      child: Icon(Icons.close_rounded, size: 16, color: t.textTertiary),
                    ),
                  ),
              ],
            ],
          ),
          if (activeBar != null) ...[
            const SizedBox(height: 8),
            Container(
              width: double.infinity,
              padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 5),
              decoration: BoxDecoration(
                color: _hoveredVisibleIdx != null ? t.accentSoft : t.surfaceLow,
                borderRadius: BorderRadius.circular(6),
                border: Border.all(
                  color: _hoveredVisibleIdx != null ? t.accent.withValues(alpha: 0.25) : t.borderSubtle,
                ),
              ),
              child: Wrap(
                spacing: 10,
                runSpacing: 3,
                crossAxisAlignment: WrapCrossAlignment.center,
                children: [
                  Text(
                    _fmtTime(activeBar.closeTimeMs, widget.timeframe),
                    style: TextStyle(
                      fontSize: 11,
                      fontWeight: t.wSemiBold,
                      color: t.textPrimary,
                      fontFeatures: tabular,
                    ),
                  ),
                  Text('开 ${_fmtPrice(activeBar.open)}', style: TextStyle(fontSize: 11, color: t.textSecondary, fontFeatures: tabular)),
                  Text('高 ${_fmtPrice(activeBar.high)}', style: TextStyle(fontSize: 11, color: t.textSecondary, fontFeatures: tabular)),
                  Text('低 ${_fmtPrice(activeBar.low)}', style: TextStyle(fontSize: 11, color: t.textSecondary, fontFeatures: tabular)),
                  Text('收 ${_fmtPrice(activeBar.close)}', style: TextStyle(fontSize: 11, fontWeight: t.wSemiBold, color: t.textPrimary, fontFeatures: tabular)),
                  Text(
                    '涨跌 ${barDelta >= 0 ? '+' : ''}${_fmtPrice(barDelta)} (${barDelta >= 0 ? '+' : ''}${barDeltaPct.toStringAsFixed(2)}%)',
                    style: TextStyle(fontSize: 11, fontWeight: t.wMedium, color: barColor, fontFeatures: tabular),
                  ),
                  Text('量 ${_fmtVol(activeBar.volume)}', style: TextStyle(fontSize: 11, color: t.textSecondary, fontFeatures: tabular)),
                  Text('EMA9 ${_fmtPrice(activeEma)}', style: TextStyle(fontSize: 11, color: t.accent, fontFeatures: tabular)),
                  if (activeBar.source.isNotEmpty)
                    Text('源:${activeBar.source}', style: TextStyle(fontSize: 10.5, color: t.textTertiary)),
                ],
              ),
            ),
          ],
          const SizedBox(height: 8),
          if (bars.isEmpty)
            Container(
              height: 140,
              alignment: Alignment.center,
              decoration: BoxDecoration(
                color: t.layerBg,
                borderRadius: BorderRadius.circular(8),
                border: Border.all(color: t.borderSubtle),
              ),
              child: Text(
                widget.loading ? '正在拉取历史与实时 K 线…' : '当前标的暂无 K 线样本（请检查对应采集侧车或切换示例标的）',
                style: TextStyle(fontSize: 12, color: t.textSecondary),
                textAlign: TextAlign.center,
              ),
            )
          else
            SizedBox(
              height: chartHeight,
              child: Stack(
                children: [
                  Container(
                    padding: const EdgeInsets.fromLTRB(6, 6, 4, 4),
                    decoration: BoxDecoration(
                      color: t.layerBg,
                      borderRadius: BorderRadius.circular(8),
                      border: Border.all(color: t.borderSubtle),
                    ),
                    child: LayoutBuilder(
                      builder: (ctx, c) {
                        _lastPlotW = math.max(1.0, c.maxWidth - _rightAxisW);
                        return Listener(
                          onPointerDown: _onPointerDown,
                          onPointerMove: _onPointerMove,
                          onPointerUp: (e) => _onPointerUpOrCancel(e.pointer),
                          onPointerCancel: (e) => _onPointerUpOrCancel(e.pointer),
                          onPointerSignal: (event) {
                            if (event is PointerScrollEvent) _handleScrollZoom(event);
                          },
                          child: MouseRegion(
                            cursor: _dragging ? SystemMouseCursors.grabbing : SystemMouseCursors.precise,
                            onHover: (e) => _updateHover(e.localPosition.dx, visibleBars.length),
                            onExit: (_) {
                              if (_hoveredVisibleIdx != null) {
                                setState(() => _hoveredVisibleIdx = null);
                              }
                            },
                            child: RawGestureDetector(
                              gestures: <Type, GestureRecognizerFactory>{
                                _TwoFingerPinchBlocker: GestureRecognizerFactoryWithHandlers<_TwoFingerPinchBlocker>(
                                  () => _TwoFingerPinchBlocker(),
                                  (_) {},
                                ),
                              },
                              behavior: HitTestBehavior.opaque,
                              child: GestureDetector(
                                behavior: HitTestBehavior.opaque,
                                onTapUp: !t.isDesktop
                                    ? (d) {
                                        if (_activePointers.length >= 2) return;
                                        if (_inspectMode) {
                                          _updateHover(d.localPosition.dx, visibleBars.length, haptic: true);
                                        } else if (_hoveredVisibleIdx != null) {
                                          setState(() => _hoveredVisibleIdx = null);
                                        } else {
                                          _updateHover(d.localPosition.dx, visibleBars.length, haptic: true);
                                        }
                                      }
                                    : null,
                                onHorizontalDragStart: (d) {
                                  if (_activePointers.length >= 2) return;
                                  if (!t.isDesktop && _inspectMode) {
                                    _updateHover(d.localPosition.dx, visibleBars.length, haptic: true);
                                    return;
                                  }
                                  _dragAccumPx = 0.0;
                                  setState(() => _dragging = true);
                                },
                                onHorizontalDragUpdate: (d) {
                                  if (_activePointers.length >= 2) return;
                                  if (!t.isDesktop && _inspectMode) {
                                    _updateHover(d.localPosition.dx, visibleBars.length, haptic: true);
                                    return;
                                  }
                                  _handleDragUpdate(d);
                                },
                                onHorizontalDragEnd: (_) {
                                  if (_dragging) setState(() => _dragging = false);
                                },
                                onHorizontalDragCancel: () {
                                  if (_dragging) setState(() => _dragging = false);
                                },
                                onLongPressStart: !t.isDesktop && _inspectMode
                                    ? null
                                    : (d) => _updateHover(d.localPosition.dx, visibleBars.length, haptic: true),
                                onLongPressMoveUpdate: !t.isDesktop && _inspectMode
                                    ? null
                                    : (d) => _updateHover(d.localPosition.dx, visibleBars.length, haptic: true),
                                onLongPressEnd: !t.isDesktop && _inspectMode
                                    ? null
                                    : (_) => setState(() => _hoveredVisibleIdx = null),
                                onLongPressCancel: !t.isDesktop && _inspectMode
                                    ? null
                                    : () {
                                        if (_hoveredVisibleIdx != null) setState(() => _hoveredVisibleIdx = null);
                                      },
                                child: CustomPaint(
                                  size: Size(c.maxWidth, c.maxHeight),
                                  painter: _InteractiveCandleChartPainter(
                                    bars: visibleBars,
                                    ema9: visibleEma9,
                                    timeframe: widget.timeframe,
                                    hoveredIdx: _hoveredVisibleIdx,
                                    upColor: upColor,
                                    downColor: downColor,
                                    emaColor: t.accent,
                                    gridColor: t.borderSubtle,
                                    axisTextColor: t.textTertiary,
                                    pillBg: t.textPrimary,
                                    pillFg: t.layerBg,
                                    rightAxisW: _rightAxisW,
                                    bottomAxisH: _bottomAxisH,
                                    fmtPrice: _fmtPrice,
                                    fmtTime: _fmtTime,
                                  ),
                                ),
                              ),
                            ),
                          ),
                        );
                      },
                    ),
                  ),
                  Positioned(
                    right: _rightAxisW + 10,
                    bottom: _bottomAxisH + 10,
                    child: Builder(
                      builder: (ctx) {
                        final pillDur = MotionPhysics.resolveIn(
                          ctx,
                          t.isDesktop ? MotionPhysics.winuiSelectorSlide : MotionPhysics.m3CategorySlide,
                        );
                        final pillCurve = t.isDesktop ? MotionPhysics.fluentStandard : MotionPhysics.m3Emphasized;
                        final showJump = !_followLatest && endIdx < bars.length - 1;
                        return AnimatedSwitcher(
                          duration: pillDur,
                          switchInCurve: pillCurve,
                          switchOutCurve: Curves.easeOut,
                          transitionBuilder: (w, anim) {
                            if (pillDur == Duration.zero) return w;
                            return FadeTransition(
                              opacity: anim,
                              child: ScaleTransition(
                                scale: Tween<double>(begin: 0.9, end: 1.0).animate(anim),
                                child: w,
                              ),
                            );
                          },
                          child: showJump
                              ? Material(
                                  key: const ValueKey('jump_latest_pill'),
                                  color: t.accent,
                                  borderRadius: BorderRadius.circular(14),
                                  elevation: 2,
                                  child: InkWell(
                                    onTap: _jumpToLatest,
                                    borderRadius: BorderRadius.circular(14),
                                    child: const Padding(
                                      padding: EdgeInsets.symmetric(horizontal: 10, vertical: 4),
                                      child: Text(
                                        '回到最新 ⏭',
                                        style: TextStyle(fontSize: 11, fontWeight: FontWeight.w600, color: Colors.white),
                                      ),
                                    ),
                                  ),
                                )
                              : const SizedBox.shrink(key: ValueKey('jump_latest_hidden')),
                        );
                      },
                    ),
                  ),
                ],
              ),
            ),
        ],
      ),
    );
  }
}

class _InteractiveCandleChartPainter extends CustomPainter {
  _InteractiveCandleChartPainter({
    required this.bars,
    required this.ema9,
    required this.timeframe,
    required this.hoveredIdx,
    required this.upColor,
    required this.downColor,
    required this.emaColor,
    required this.gridColor,
    required this.axisTextColor,
    required this.pillBg,
    required this.pillFg,
    required this.rightAxisW,
    required this.bottomAxisH,
    required this.fmtPrice,
    required this.fmtTime,
  });

  final List<MarketBarItem> bars;
  final List<double> ema9;
  final String timeframe;
  final int? hoveredIdx;
  final Color upColor;
  final Color downColor;
  final Color emaColor;
  final Color gridColor;
  final Color axisTextColor;
  final Color pillBg;
  final Color pillFg;
  final double rightAxisW;
  final double bottomAxisH;
  final String Function(double) fmtPrice;
  final String Function(int, String) fmtTime;

  void _drawDashedLine(Canvas canvas, Offset a, Offset b, Paint paint) {
    const dash = 4.0;
    const gap = 3.0;
    final dx = b.dx - a.dx;
    final dy = b.dy - a.dy;
    final dist = math.sqrt(dx * dx + dy * dy);
    if (dist <= 0) return;
    final ux = dx / dist;
    final uy = dy / dist;
    double pos = 0.0;
    while (pos < dist) {
      final end = math.min(dist, pos + dash);
      canvas.drawLine(
        Offset(a.dx + ux * pos, a.dy + uy * pos),
        Offset(a.dx + ux * end, a.dy + uy * end),
        paint,
      );
      pos += dash + gap;
    }
  }

  void _drawText(Canvas canvas, String text, Offset offset, TextStyle style) {
    final tp = TextPainter(
      text: TextSpan(text: text, style: style),
      textDirection: TextDirection.ltr,
      maxLines: 1,
    )..layout();
    tp.paint(canvas, offset);
  }

  @override
  void paint(Canvas canvas, Size size) {
    if (bars.isEmpty || size.width <= rightAxisW || size.height <= bottomAxisH) return;
    canvas.save();
    canvas.clipRect(Offset.zero & size);

    final plotW = size.width - rightAxisW;
    final plotH = size.height - bottomAxisH;
    final priceH = plotH * 0.74;
    final volTop = plotH * 0.80;
    final volH = plotH - volTop;

    double minP = bars.first.low;
    double maxP = bars.first.high;
    double maxV = 1.0;
    for (int i = 0; i < bars.length; i++) {
      final b = bars[i];
      if (b.low < minP) minP = b.low;
      if (b.high > maxP) maxP = b.high;
      if (i < ema9.length) {
        if (ema9[i] < minP) minP = ema9[i];
        if (ema9[i] > maxP) maxP = ema9[i];
      }
      if (b.volume > maxV) maxV = b.volume;
    }
    final pad = math.max(1e-6, (maxP - minP) * 0.06);
    minP -= pad;
    maxP += pad;
    final range = math.max(1e-6, maxP - minP);
    double yForPrice(double p) => priceH - ((p - minP) / range) * (priceH - 4) - 2;

    final gridPaint = Paint()
      ..color = gridColor.withValues(alpha: 0.55)
      ..strokeWidth = 0.8;
    final axisStyle = TextStyle(
      fontSize: 9.5,
      color: axisTextColor,
      fontFeatures: const [FontFeature.tabularFigures()],
    );

    // Horizontal grid & right price axis ticks
    for (int i = 0; i <= 3; i++) {
      final frac = i / 3.0;
      final y = 2 + (priceH - 4) * frac;
      final pVal = maxP - range * frac;
      canvas.drawLine(Offset(0, y), Offset(plotW, y), gridPaint);
      _drawText(canvas, fmtPrice(pVal), Offset(plotW + 5, y - 6), axisStyle);
    }

    final step = plotW / bars.length;
    final candleW = math.max(1.8, math.min(11.0, step * 0.62));
    final emaPath = Path();

    // Vertical translucent highlight band for hovered candle
    if (hoveredIdx != null && hoveredIdx! >= 0 && hoveredIdx! < bars.length) {
      final hx = hoveredIdx! * step;
      canvas.drawRect(
        Rect.fromLTWH(hx, 0, step, plotH),
        Paint()..color = emaColor.withValues(alpha: 0.08),
      );
    }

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
      canvas.drawRect(Rect.fromLTWH(cx - candleW / 2, topY, candleW, math.max(1.5, botY - topY)), paint);

      final vh = (b.volume / maxV) * volH;
      canvas.drawRect(
        Rect.fromLTWH(cx - candleW / 2, plotH - vh, candleW, vh),
        Paint()..color = c.withValues(alpha: 0.42),
      );

      if (i < ema9.length) {
        final ey = yForPrice(ema9[i]);
        if (i == 0) {
          emaPath.moveTo(cx, ey);
        } else {
          emaPath.lineTo(cx, ey);
        }
      }
    }

    canvas.drawPath(
      emaPath,
      Paint()
        ..color = emaColor
        ..strokeWidth = 1.35
        ..style = PaintingStyle.stroke,
    );

    // Bottom time axis ticks (3 on narrow screens, 4 on wide; skip overlapping labels)
    final maxTicks = plotW < 280 ? 3 : 4;
    final tickCount = math.min(maxTicks, bars.length);
    double lastRightEdge = -1e9;
    for (int tIdx = 0; tIdx < tickCount; tIdx++) {
      final i = tickCount == 1 ? 0 : ((bars.length - 1) * tIdx / (tickCount - 1)).round();
      final lbl = fmtTime(bars[i].closeTimeMs, timeframe);
      final tp = TextPainter(
        text: TextSpan(text: lbl, style: axisStyle),
        textDirection: TextDirection.ltr,
      )..layout();
      final cx = i * step + step * 0.5;
      final tx = (cx - tp.width / 2).clamp(0.0, math.max(0.0, plotW - tp.width)).toDouble();
      if (tx >= lastRightEdge + 4) {
        tp.paint(canvas, Offset(tx, plotH + 3));
        lastRightEdge = tx + tp.width;
      }
    }

    // Interactive crosshair & inverse axis pills
    if (hoveredIdx != null && hoveredIdx! >= 0 && hoveredIdx! < bars.length) {
      final idx = hoveredIdx!;
      final b = bars[idx];
      final cx = idx * step + step * 0.5;
      final cy = yForPrice(b.close).clamp(2.0, priceH - 2.0);
      final crossPaint = Paint()
        ..color = emaColor.withValues(alpha: 0.72)
        ..strokeWidth = 0.9;
      _drawDashedLine(canvas, Offset(cx, 0), Offset(cx, plotH), crossPaint);
      _drawDashedLine(canvas, Offset(0, cy), Offset(plotW, cy), crossPaint);

      final pillTextStyle = TextStyle(
        fontSize: 9.5,
        fontWeight: FontWeight.w600,
        color: pillFg,
        fontFeatures: const [FontFeature.tabularFigures()],
      );

      // Right price pill clamped inside canvas bounds
      final pTp = TextPainter(
        text: TextSpan(text: fmtPrice(b.close), style: pillTextStyle),
        textDirection: TextDirection.ltr,
      )..layout();
      final pW = math.min(rightAxisW - 2, pTp.width + 8);
      final pH = pTp.height + 4;
      final pLeft = math.min(plotW + 2, math.max(0.0, size.width - pW - 1));
      final pTop = (cy - pH / 2).clamp(0.0, math.max(0.0, priceH - pH)).toDouble();
      final pRect = RRect.fromRectAndRadius(
        Rect.fromLTWH(pLeft, pTop, pW, pH),
        const Radius.circular(3),
      );
      canvas.drawRRect(pRect, Paint()..color = pillBg);
      pTp.paint(canvas, Offset(pRect.left + 4, pRect.top + 2));

      // Bottom time pill
      final tTp = TextPainter(
        text: TextSpan(text: fmtTime(b.closeTimeMs, timeframe), style: pillTextStyle),
        textDirection: TextDirection.ltr,
      )..layout();
      final tx = (cx - (tTp.width + 8) / 2).clamp(0.0, math.max(0.0, plotW - (tTp.width + 8))).toDouble();
      final tRect = RRect.fromRectAndRadius(
        Rect.fromLTWH(tx, plotH + 1, tTp.width + 8, bottomAxisH - 2),
        const Radius.circular(3),
      );
      canvas.drawRRect(tRect, Paint()..color = pillBg);
      tTp.paint(canvas, Offset(tRect.left + 4, tRect.top + 2));
    }
    canvas.restore();
  }

  @override
  bool shouldRepaint(covariant _InteractiveCandleChartPainter oldDelegate) =>
      oldDelegate.bars != bars ||
      oldDelegate.ema9 != ema9 ||
      oldDelegate.hoveredIdx != hoveredIdx ||
      oldDelegate.timeframe != timeframe ||
      oldDelegate.upColor != upColor ||
      oldDelegate.downColor != downColor ||
      oldDelegate.emaColor != emaColor ||
      oldDelegate.gridColor != gridColor ||
      oldDelegate.axisTextColor != axisTextColor ||
      oldDelegate.pillBg != pillBg ||
      oldDelegate.pillFg != pillFg ||
      oldDelegate.rightAxisW != rightAxisW ||
      oldDelegate.bottomAxisH != bottomAxisH;
}

/// Claims the gesture arena only when 2+ pointers are down so parent ListView vertical
/// scrolling stays smooth on 1-finger touches while 2-finger pinch never scrolls the page.
class _TwoFingerPinchBlocker extends OneSequenceGestureRecognizer {
  final Set<int> _pointers = <int>{};

  @override
  String get debugDescription => 'twoFingerPinchBlocker';

  @override
  void addAllowedPointer(PointerDownEvent event) {
    startTrackingPointer(event.pointer, event.transform);
    _pointers.add(event.pointer);
    if (_pointers.length >= 2) {
      resolve(GestureDisposition.accepted);
    }
  }

  @override
  void handleEvent(PointerEvent event) {
    if (event is PointerUpEvent || event is PointerCancelEvent) {
      stopTrackingPointer(event.pointer);
      _pointers.remove(event.pointer);
      if (_pointers.isEmpty) {
        resolve(GestureDisposition.rejected);
      }
    }
  }

  @override
  void didStopTrackingLastPointer(int pointer) {
    _pointers.clear();
  }
}
