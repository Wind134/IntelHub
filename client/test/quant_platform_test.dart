import 'package:flutter/gestures.dart';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:intel_hub_client/core/api_client.dart';
import 'package:intel_hub_client/core/app_theme.dart';
import 'package:intel_hub_client/core/fluid_motion.dart';
import 'package:intel_hub_client/core/quant_models.dart';
import 'package:intel_hub_client/design/motion_physics.dart';
import 'package:intel_hub_client/state/capital_store.dart';
import 'package:intel_hub_client/state/workspace_store.dart';
import 'package:intel_hub_client/views/capital_quant_tab.dart';
import 'package:intel_hub_client/widgets/quant_approval_popup.dart';
import 'package:intel_hub_client/widgets/quant_connectors_dialog.dart';
import 'package:intel_hub_client/widgets/quant_market_quote_card.dart';
import 'package:intel_hub_client/widgets/quant_platform_cards.dart';
import 'package:intel_hub_client/widgets/quant_strategy_panel.dart';

void main() {
  test('QuantPlatformSnapshot and QuantSignalsPayload deserialize accurately', () {
    final snap = QuantPlatformSnapshot.fromJson({
      'ha_safe_mode': true,
      'ha_safe_mode_reason': 'standby active',
      'kill_switch_active': false,
      'dry_run_only': true,
      'audit_entries': 4,
      'audit_valid': true,
      'market_freshness': [
        {'market': 'HK', 'status': 'FRESH', 'last_tick_at': 1000, 'last_symbol': 'HK:00700.HK', 'age_sec': 5},
        {'market': 'CN', 'status': 'STALE', 'last_tick_at': 900, 'last_symbol': 'CN:600519.SH', 'age_sec': 120},
      ],
      'accounts': [
        {
          'account_id': 'futu_sim',
          'broker': 'futu',
          'trd_env': 'SIMULATE',
          'base_currency': 'HKD',
          'equity': 10000,
          'cash': 10000,
        },
      ],
      'pending_intents': [
        {
          'intent_id': 'INT-99',
          'account_id': 'futu_sim',
          'symbol': 'HK:00700.HK',
          'market': 'HK',
          'side': 'BUY',
          'qty': 100,
          'ref_price': 400.0,
          'limit_price': 400.8,
          'stop_loss': 390.0,
          'max_slippage_pct': 1.0,
          'risk_pct': 0.85,
          'status': 'PENDING',
          'expires_at': 2000,
        },
      ],
    });
    expect(snap.haSafeMode, isTrue);
    expect(snap.auditValid, isTrue);
    expect(snap.marketFreshness.length, 2);
    expect(snap.accounts.single.accountId, 'futu_sim');
    expect(snap.pendingIntents.single.qty, 100);

    final sigs = QuantSignalsPayload.fromJson({
      'horizon_days': 5,
      'leaderboard': [
        {
          'source_name': 'sec-edgar',
          'horizon_days': 5,
          'evaluated_count': 4,
          'win_count': 3,
          'win_rate_pct': 75.0,
          'avg_excess_pct': 2.1,
        },
      ],
      'signals': [
        {
          'signal_id': 'SIG-1',
          'symbol': 'US:AAPL.US',
          'market': 'US',
          'source_name': 'sec-edgar',
          'bull_case': 'Buyback boost',
          'invalidation_rule': 'Close < 180',
          'confidence': 82,
          'ref_price': 190.0,
          'created_at': 1234,
        },
      ],
    });
    expect(sigs.leaderboard.single.winRatePct, 75.0);
    expect(sigs.signals.single.invalidationRule, 'Close < 180');
  });

  testWidgets('OrderIntentApprovalSection enforces live TTL countdown and expired button lock', (tester) async {
    const fixedNow = 1000;
    QuantOrderIntent? approved;
    final activeIntent = QuantOrderIntent(
      intentId: 'INT-LIVE',
      accountId: 'okx_paper',
      symbol: 'CRYPTO:SOLUSDT',
      market: 'CRYPTO',
      side: 'BUY',
      qty: 10,
      refPrice: 150,
      limitPrice: 150.3,
      stopLoss: 145,
      riskPct: 0.5,
      status: 'PENDING',
      rationale: '5m breakout resonance',
      expiresAt: fixedNow + 185,
    );
    final expiredIntent = QuantOrderIntent(
      intentId: 'INT-EXP',
      accountId: 'futu_sim',
      symbol: 'US:AAPL.US',
      market: 'US',
      side: 'BUY',
      qty: 5,
      refPrice: 200,
      limitPrice: 200.4,
      stopLoss: 195,
      status: 'PENDING',
      expiresAt: fixedNow - 10,
    );

    await tester.pumpWidget(
      MaterialApp(
        theme: AppTheme.light(),
        home: Scaffold(
          body: SingleChildScrollView(
            child: OrderIntentApprovalSection(
              intents: [activeIntent, expiredIntent],
              busy: false,
              isDesktop: false,
              nowUnixProvider: () => fixedNow,
              onApprove: (it) => approved = it,
              onReject: (_) {},
            ),
          ),
        ),
      ),
    );

    expect(find.text('剩余 03:05'), findsOneWidget);
    expect(find.text('已超时失效'), findsNWidgets(2));
    expect(find.text('确认下单'), findsOneWidget);

    await tester.tap(find.text('确认下单'));
    await tester.pump();
    expect(approved?.intentId, 'INT-LIVE');
  });

  test('QuantResonanceReport deserializes accurately', () {
    final rep = QuantResonanceReport.fromJson({
      'symbol': 'US:AAPL.US',
      'market': 'US',
      'score': 85,
      'aligned': true,
      'macro_trend_up': true,
      'micro_setup_ready': true,
      'latest_close': 195.2,
      'atr': 2.1,
      'adx': 28.4,
      'suggested_stop_loss': 191.0,
      'bars_count_5m': 36,
      'bars_count_30m': 6,
      'bars_count_1d': 1,
      'reasons': ['大周期结构保持多头'],
    });
    expect(rep.aligned, isTrue);
    expect(rep.score, 85);
    expect(rep.suggestedStopLoss, 191.0);
  });

  testWidgets('QuantMarketWorkspaceCard renders CN and US workbenches cleanly', (tester) async {
    await tester.pumpWidget(
      MaterialApp(
        theme: AppTheme.light(),
        home: Scaffold(
          body: SingleChildScrollView(
            child: Column(
              children: [
                QuantMarketWorkspaceCard(
                  market: 'CN',
                  isDesktop: true,
                  busy: false,
                  loadingResonance: false,
                  resonance: null,
                  onScanResonance: (s) async => QuantResonanceReport(symbol: s, market: 'CN', score: 80, aligned: true),
                  onProposeIntent: ({
                    required String accountId,
                    required String symbol,
                    required String side,
                    required double refPrice,
                    required double stopLoss,
                    String rationale = '',
                  }) async {},
                ),
                QuantMarketWorkspaceCard(
                  market: 'US',
                  isDesktop: true,
                  busy: false,
                  loadingResonance: false,
                  resonance: const QuantResonanceReport(
                    symbol: 'US:AAPL.US',
                    market: 'US',
                    score: 90,
                    aligned: true,
                    latestClose: 195.0,
                    suggestedStopLoss: 190.0,
                  ),
                  onScanResonance: (s) async => QuantResonanceReport(symbol: s, market: 'US'),
                  onProposeIntent: ({
                    required String accountId,
                    required String symbol,
                    required String side,
                    required double refPrice,
                    required double stopLoss,
                    String rationale = '',
                  }) async {},
                ),
              ],
            ),
          ),
        ),
      ),
    );
    expect(find.text('A股模拟交易'), findsOneWidget);
    expect(find.text('美股模拟与交易（富途）'), findsOneWidget);
    expect(find.text('信号达标 · 90/100'), findsOneWidget);
  });

  testWidgets('SymbolMarketQuoteCard and MarketStrategyPanel render cleanly on narrow 360dp Android viewport',
      (tester) async {
    tester.view.physicalSize = const Size(360, 780);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(() {
      tester.view.resetPhysicalSize();
      tester.view.resetDevicePixelRatio();
    });

    final payload = QuantStrategiesPayload.fromJson({
      'catalog': [
        {
          'id': 'CNFlowRotationTPlus1',
          'name': 'A 股主力资金轮动 · T+1 波段',
          'markets': ['CN'],
          'style': '资金流共振',
          'risk_level': '稳健',
          'timeframes': '5m / 30m / 日线',
          'summary': '结合主力资金流与 30m/5m 缩量回踩筛选 A 股标的',
          'detail_guide': '详细说明内容',
          'ev_rule': 'ADX>=25 满仓',
          'sg_rule': '5m回踩EMA21',
          'mm_rule': 'T+1+整手<=1%',
          'st_tp_rule': '2xATR+弹性止盈',
          'validation_status': 'Walk-Forward',
        },
      ],
      'states': [
        {
          'market': 'CN',
          'active_strategy_id': 'CNFlowRotationTPlus1',
          'active_strategy_ids': ['CNFlowRotationTPlus1'],
          'regime': {'regime': 'NEUTRAL', 'adx': 22.0, 'max_exposure_pct': 0.6},
          'crowding_stop_pct': 96.0,
          'crowding_trim_pct': 99.0,
        },
      ],
    });

    bool? toggled;
    await tester.pumpWidget(
      MaterialApp(
        theme: AppTheme.light(),
        home: Scaffold(
          body: SingleChildScrollView(
            padding: const EdgeInsets.all(10),
            child: Column(
              children: [
                SymbolMarketQuoteCard(
                  symbol: 'CN:600519.SH',
                  timeframe: '5m',
                  bars: const [
                    MarketBarItem(
                      symbol: 'CN:600519.SH',
                      timeframe: '5m',
                      closeTimeMs: 1000,
                      open: 1500,
                      high: 1510,
                      low: 1495,
                      close: 1508,
                      volume: 1200,
                      source: 'edge-collector',
                    ),
                    MarketBarItem(
                      symbol: 'CN:600519.SH',
                      timeframe: '5m',
                      closeTimeMs: 2000,
                      open: 1508,
                      high: 1525,
                      low: 1505,
                      close: 1522,
                      volume: 1850,
                      source: 'edge-collector',
                    ),
                  ],
                  loading: false,
                  onChangeTimeframe: (_) {},
                  onRefresh: () {},
                ),
                const SizedBox(height: 10),
                MarketStrategyPanel(
                  market: 'CN',
                  payload: payload,
                  busy: false,
                  isDesktop: false,
                  onToggleStrategy: (_, __, enabled) async {
                    toggled = enabled;
                  },
                ),
              ],
            ),
          ),
        ),
      ),
    );

    expect(find.text('标的行情走势 · CN:600519.SH'), findsOneWidget);
    expect(find.text('1522.00'), findsOneWidget);
    expect(find.text('A 股主力资金轮动 · T+1 波段'), findsOneWidget);
    expect(find.text('运行中'), findsOneWidget);
    await tester.ensureVisible(find.text('停用'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('停用'));
    await tester.pump();
    expect(toggled, isFalse);

    await tester.ensureVisible(find.text('查看原理'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('查看原理'));
    await tester.pumpAndSettle();
    expect(find.text('详细说明内容'), findsOneWidget);
  });

  testWidgets('FluidScrollArea prevents double-scroll jumps and caps rapid mouse wheel bursts', (tester) async {
    final ctrl = ScrollController();
    addTearDown(ctrl.dispose);

    await tester.pumpWidget(
      MaterialApp(
        theme: AppTheme.light(),
        home: Scaffold(
          body: SizedBox(
            height: 400,
            child: FluidScrollArea(
              controller: ctrl,
              forceWindowsOverride: true,
              child: ListView.builder(
                controller: ctrl,
                itemExtent: 60,
                itemCount: 40,
                itemBuilder: (_, i) => Text('Item $i'),
              ),
            ),
          ),
        ),
      ),
    );

    final center = tester.getCenter(find.byType(ListView));
    for (int i = 0; i < 4; i++) {
      tester.binding.handlePointerEvent(
        PointerScrollEvent(
          position: center,
          kind: PointerDeviceKind.mouse,
          scrollDelta: const Offset(0, 120),
        ),
      );
      await tester.pump(const Duration(milliseconds: 16));
    }
    await tester.pump(const Duration(milliseconds: 450));

    // 4 wheel steps at max 220px clamped delta each (capped streakBoost <= 1.28) must not exceed ~680px
    expect(ctrl.offset, greaterThan(200));
    expect(ctrl.offset, lessThan(680));
  });

  testWidgets('QuantConnectorsDialog renders cleanly on Desktop and narrow 360dp Android', (tester) async {
    const initial = [
      QuantConnectorSummary(
        broker: 'futu',
        enabled: true,
        configured: true,
        baseUrl: 'http://127.0.0.1:18820',
        hasToken: true,
        tokenMask: 'fu****ok',
        trdEnv: 'SIMULATE',
        online: true,
        quotaUsed: 25,
        quotaMax: 300,
      ),
    ];

    tester.view.physicalSize = const Size(360, 780);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(() {
      tester.view.resetPhysicalSize();
      tester.view.resetDevicePixelRatio();
    });

    await tester.pumpWidget(
      MaterialApp(
        theme: AppTheme.light(),
        home: Scaffold(
          body: QuantConnectorsDialog(
            isDesktop: false,
            initialConnectors: initial,
            onSave: (broker, body) async => initial.first,
            onTest: (broker, body) async => QuantConnectorTestResult(
              broker: broker,
              ok: true,
              latencyMs: 12,
              trdEnv: 'SIMULATE',
              message: 'FUTU 侧车连通正常',
            ),
          ),
        ),
      ),
    );

    expect(find.text('券商与交易所连接'), findsOneWidget);
    expect(find.text('富途行情订阅额度：25 / 300'), findsOneWidget);
    await tester.tap(find.text('测试连接'));
    await tester.pumpAndSettle();
    expect(find.textContaining('连通成功 (12ms)'), findsOneWidget);
    expect(tester.takeException(), isNull);
  });

  testWidgets('CapitalQuantTab safety banner reflects online broker connector when Freqtrade offline',
      (tester) async {
    final cap = CapitalStore(IntelApiClient(baseUrl: '', apiToken: ''))
      ..quantData = QuantOverviewPayload.fromJson({
        'sidecar_connected': false,
        'sidecar_state': 'offline',
      })
      ..quantConnectors = const [
        QuantConnectorSummary(
          broker: 'futu',
          enabled: true,
          configured: true,
          online: true,
          trdEnv: 'SIMULATE',
        ),
      ];
    addTearDown(cap.dispose);

    await tester.pumpWidget(
      MaterialApp(
        theme: AppTheme.light(),
        home: Scaffold(
          body: CapitalQuantTab(
            capital: cap,
            isDesktop: false,
            onShowToast: (_, {actionLabel, onAction}) {},
          ),
        ),
      ),
    );
    await tester.pump();

    expect(find.text('已连接 · 富途'), findsOneWidget);
    expect(find.text('未连接'), findsNothing);
    expect(tester.takeException(), isNull);
  });

  test('handleRawStreamMessage triggers silent quant refresh on quant_intent', () async {
    final fakeApi = _SpyQuantApiClient();
    final wsStore = IntelWorkspaceStore(apiClient: fakeApi);
    addTearDown(wsStore.dispose);

    wsStore.handleRawStreamMessage({
      'type': 'quant_intent',
      'payload': {'intent_id': 'INT-WS-1'},
    });
    await Future<void>.delayed(Duration.zero);

    expect(fakeApi.quantOverviewCalls, 1);
  });

  testWidgets('QuantPositionsCard, QuantRecentOrdersCard, and US shared buying power render on 360dp Android',
      (tester) async {
    tester.view.physicalSize = const Size(360, 780);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(() {
      tester.view.resetPhysicalSize();
      tester.view.resetDevicePixelRatio();
    });

    QuantPositionInfo? closedPos;
    double? closedQty;
    await tester.pumpWidget(
      MaterialApp(
        theme: AppTheme.light(),
        home: Scaffold(
          body: SingleChildScrollView(
            child: Column(
              children: [
                QuantMarketOverviewStrip(
                  snapshot: const QuantPlatformSnapshot(
                    accounts: [
                      QuantAccountInfo(
                        accountId: 'futu_sim',
                        broker: 'futu',
                        trdEnv: 'SIMULATE',
                        baseCurrency: 'HKD',
                        equity: 7800,
                        cash: 5000,
                      ),
                    ],
                  ),
                  onSelectMarket: (_) {},
                ),
                QuantPositionsCard(
                  positions: const [
                    QuantPositionInfo(
                      accountId: 'futu_sim',
                      symbol: 'HK:00700.HK',
                      market: 'HK',
                      qty: 100,
                      avgCost: 390,
                      lastPrice: 400,
                      marketValue: 40000,
                      unrealizedPnl: 1000,
                      unrealizedPnlPct: 2.56,
                      stopLoss: 380,
                    ),
                  ],
                  busy: false,
                  isDesktop: false,
                  onSelectPosition: (_) {},
                  onProposeClose: (pos, px, qty) async {
                    closedPos = pos;
                    closedQty = qty;
                  },
                ),
                const QuantRecentOrdersCard(
                  intents: [
                    QuantOrderIntent(
                      intentId: 'INT-1',
                      accountId: 'futu_sim',
                      symbol: 'HK:00700.HK',
                      market: 'HK',
                      side: 'BUY',
                      qty: 100,
                      refPrice: 390,
                      limitPrice: 390.5,
                      stopLoss: 0,
                      status: 'FILLED',
                      expiresAt: 0,
                      createdAt: 1797600000,
                    ),
                  ],
                ),
              ],
            ),
          ),
        ),
      ),
    );

    expect(find.textContaining('港美共享购买力'), findsOneWidget);
    expect(find.text('当前持仓 (1)'), findsOneWidget);
    expect(find.text('近期下单与成交记录 (1)'), findsOneWidget);
    expect(find.text('已成交'), findsOneWidget);

    await tester.tap(find.text('卖出平仓'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('确认卖出'));
    await tester.pumpAndSettle();
    expect(closedPos?.symbol, 'HK:00700.HK');
    expect(closedQty, 100);
    expect(tester.takeException(), isNull);
  });

  testWidgets('SymbolMarketQuoteCard supports drag pan, jump-to-latest, and 360dp OHLCV bar', (tester) async {
    tester.view.physicalSize = const Size(360, 780);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(() {
      tester.view.resetPhysicalSize();
      tester.view.resetDevicePixelRatio();
    });

    final baseMs = DateTime.utc(2026, 12, 1, 2, 0).millisecondsSinceEpoch;
    final bars = List.generate(
      90,
      (i) => MarketBarItem(
        symbol: 'CRYPTO:BTC/USDT',
        timeframe: '30m',
        closeTimeMs: baseMs + i * 1800000,
        open: 90000 + i * 50,
        high: 90100 + i * 50,
        low: 89950 + i * 50,
        close: 90060 + i * 50,
        volume: 1200 + i * 10,
        source: 'binance_30m',
      ),
    );

    await tester.pumpWidget(
      MaterialApp(
        theme: AppTheme.light(),
        home: Scaffold(
          body: SingleChildScrollView(
            child: SymbolMarketQuoteCard(
              symbol: 'CRYPTO:BTC/USDT',
              timeframe: '30m',
              bars: bars,
              loading: false,
              onChangeTimeframe: (_) {},
              onRefresh: () {},
            ),
          ),
        ),
      ),
    );
    expect(find.textContaining('90 根 · 视口 60'), findsOneWidget);
    expect(find.textContaining('EMA9'), findsOneWidget);

    // On mobile hosts default mode is inspect ('看数'); switch to pan ('平移') before dragging.
    if (find.text('看数').evaluate().isNotEmpty) {
      await tester.tap(find.text('看数'));
      await tester.pump();
    }
    // Drag right to pan into historical bars -> jump-to-latest pill appears.
    await tester.drag(find.byType(CustomPaint).first, const Offset(120, 0));
    await tester.pumpAndSettle();
    expect(find.text('回到最新 ⏭'), findsOneWidget);

    await tester.tap(find.text('回到最新 ⏭'));
    await tester.pumpAndSettle();
    expect(find.text('回到最新 ⏭'), findsNothing);
    expect(tester.takeException(), isNull);
  });

  testWidgets('QuantConnectorsDialog shows 4 Futu diagnostics badges and sync button', (tester) async {
    tester.view.physicalSize = const Size(1280, 900);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(() {
      tester.view.resetPhysicalSize();
      tester.view.resetDevicePixelRatio();
    });

    bool synced = false;
    const initial = [
      QuantConnectorSummary(
        broker: 'futu',
        enabled: true,
        configured: true,
        baseUrl: 'http://127.0.0.1:18820',
        hasToken: true,
        online: true,
        opendConnected: true,
        captchaRequired: false,
        lv1Hk: true,
        lv1Us: false,
        quotaUsed: 12,
        quotaMax: 300,
      ),
    ];

    await tester.pumpWidget(
      MaterialApp(
        theme: AppTheme.light(),
        home: Scaffold(
          body: QuantConnectorsDialog(
            isDesktop: true,
            initialConnectors: initial,
            onSave: (broker, body) async => initial.first,
            onTest: (broker, body) async => QuantConnectorTestResult(
              broker: broker,
              ok: true,
              opendConnected: true,
              lv1Hk: true,
              lv1Us: false,
            ),
            onSyncFutuSubscriptions: () async {
              synced = true;
              return {'subscribed': ['HK:00700.HK', 'US:AAPL.US'], 'quota_used': 2, 'quota_max': 300};
            },
          ),
        ),
      ),
    );

    expect(find.text('OpenD 网关：已连通'), findsOneWidget);
    expect(find.text('港股行情：实时'), findsOneWidget);
    expect(find.text('美股行情：备用源'), findsOneWidget);
    await tester.ensureVisible(find.text('同步港美股订阅'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('同步港美股订阅'));
    await tester.pumpAndSettle();
    expect(synced, isTrue);
    expect(find.textContaining('同步订阅成功：已订阅 2 个港美股标的'), findsOneWidget);
    expect(tester.takeException(), isNull);
  });

  test('IntelWorkspaceStore parses, deduplicates, and filters incoming quant_intent messages', () {
    final spyApi = _SpyQuantApiClient();
    final store = IntelWorkspaceStore(apiClient: spyApi)..suppressNativeNotifications = true;
    final received = <QuantOrderIntent>[];
    store.onQuantIntentReceived = received.add;
    addTearDown(store.dispose);

    final futureExp = DateTime.now().millisecondsSinceEpoch ~/ 1000 + 300;
    final pendingPayload = {
      'type': 'quant_intent',
      'payload': {
        'intent_id': 'INT-WS-1',
        'account_id': 'cn_shadow',
        'symbol': 'CN:600519.SH',
        'market': 'CN',
        'side': 'BUY',
        'qty': 100,
        'ref_price': 1520.0,
        'limit_price': 1523.0,
        'stop_loss': 1495.0,
        'status': 'PENDING',
        'expires_at': futureExp,
      },
    };

    store.handleRawStreamMessage(pendingPayload);
    store.handleRawStreamMessage(pendingPayload); // duplicate
    store.handleRawStreamMessage({
      'type': 'quant_intent',
      'payload': {
        'intent_id': 'INT-WS-FILLED',
        'symbol': 'US:AAPL.US',
        'status': 'FILLED',
        'expires_at': futureExp,
      },
    });
    store.handleRawStreamMessage({
      'type': 'quant_intent',
      'payload': {
        'intent_id': 'INT-WS-EXP',
        'symbol': 'US:NVDA.US',
        'status': 'PENDING',
        'expires_at': DateTime.now().millisecondsSinceEpoch ~/ 1000 - 10,
      },
    });

    expect(received.length, 1);
    expect(received.single.intentId, 'INT-WS-1');
    expect(received.single.symbol, 'CN:600519.SH');
  });

  testWidgets('QuantApprovalPopup renders cleanly on desktop and 360dp Android and supports approve/reject/errors',
      (tester) async {
    const fixedNow = 10000;
    final spyApi = _SpyQuantApiClient();
    final capital = CapitalStore(spyApi);
    addTearDown(capital.dispose);

    // 1. Desktop flow: inline error then approve
    tester.view.physicalSize = const Size(1280, 800);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(() {
      tester.view.resetPhysicalSize();
      tester.view.resetDevicePixelRatio();
    });

    spyApi.approveError = '滑点超出护栏 1.0%';
    final toasts = <String>[];
    final intent = QuantOrderIntent(
      intentId: 'INT-POP-1',
      accountId: 'futu_sim',
      symbol: 'US:AAPL.US',
      market: 'US',
      side: 'BUY',
      qty: 10,
      refPrice: 215.0,
      limitPrice: 215.5,
      stopLoss: 210.0,
      riskPct: 0.75,
      status: 'PENDING',
      rationale: '多周期共振突破确认',
      expiresAt: fixedNow + 185,
    );

    late BuildContext hostCtx;
    await tester.pumpWidget(
      MaterialApp(
        theme: AppTheme.light(),
        home: Scaffold(
          body: Builder(builder: (ctx) {
            hostCtx = ctx;
            return const SizedBox.expand();
          }),
        ),
      ),
    );

    showQuantIntentApprovalPopup(
      context: hostCtx,
      capital: capital,
      intent: intent,
      isDesktop: true,
      nowUnixProvider: () => fixedNow,
      onShowToast: (msg, {actionLabel, onAction}) => toasts.add(msg),
      onOpenQuantTab: () {},
    );
    await tester.pumpAndSettle();

    expect(find.text('确认交易单'), findsOneWidget);
    expect(find.text('剩余 03:05'), findsOneWidget);
    expect(find.text('US:AAPL.US'), findsOneWidget);

    await tester.tap(find.text('确认下单'));
    await tester.pumpAndSettle();
    expect(find.textContaining('滑点超出护栏 1.0%'), findsOneWidget);

    spyApi.approveError = null;
    await tester.tap(find.text('确认下单'));
    await tester.pumpAndSettle();
    expect(spyApi.approvedIds, ['INT-POP-1']);
    expect(toasts.last, contains('已确认下单'));

    // 2. Narrow 360dp Android bottom sheet: reject action + zero overflow
    tester.view.physicalSize = const Size(360, 780);
    final mobileIntent = QuantOrderIntent(
      intentId: 'INT-POP-2',
      accountId: 'cn_shadow',
      symbol: 'CN:600519.SH',
      market: 'CN',
      side: 'SELL',
      qty: 100,
      refPrice: 1520.0,
      limitPrice: 1518.0,
      stopLoss: 0,
      status: 'PENDING',
      rationale: '移动端窄屏平仓测试理由文案验证是否正常换行且无溢出',
      expiresAt: fixedNow + 90,
    );
    showQuantIntentApprovalPopup(
      context: hostCtx,
      capital: capital,
      intent: mobileIntent,
      isDesktop: false,
      nowUnixProvider: () => fixedNow,
      onShowToast: (msg, {actionLabel, onAction}) => toasts.add(msg),
    );
    await tester.pumpAndSettle();

    expect(find.text('剩余 01:30'), findsOneWidget);
    await tester.tap(find.text('取消'));
    await tester.pumpAndSettle();
    expect(spyApi.rejectedIds, ['INT-POP-2']);
    expect(toasts.last, contains('已取消交易单'));

    // 3. Expired intent locks approve button
    final expiredIntent = QuantOrderIntent(
      intentId: 'INT-POP-3',
      accountId: 'okx_paper',
      symbol: 'CRYPTO:BTC/USDT',
      market: 'CRYPTO',
      side: 'BUY',
      qty: 0.1,
      refPrice: 95000.0,
      limitPrice: 95100.0,
      stopLoss: 93000.0,
      status: 'PENDING',
      expiresAt: fixedNow - 5,
    );
    showQuantIntentApprovalPopup(
      context: hostCtx,
      capital: capital,
      intent: expiredIntent,
      isDesktop: false,
      nowUnixProvider: () => fixedNow,
      onShowToast: (msg, {actionLabel, onAction}) => toasts.add(msg),
    );
    await tester.pumpAndSettle();
    expect(find.text('已超时失效'), findsNWidgets(2));
    await tester.tap(find.text('稍后处理'));
    await tester.pumpAndSettle();
    expect(tester.takeException(), isNull);
  });

  testWidgets('SymbolMarketQuoteCard supports two-finger pinch zoom on Android', (tester) async {
    tester.view.physicalSize = const Size(360, 780);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(() {
      tester.view.resetPhysicalSize();
      tester.view.resetDevicePixelRatio();
    });

    final nowMs = DateTime(2026, 12, 19, 10, 0).millisecondsSinceEpoch;
    final bars = List.generate(
      120,
      (i) => MarketBarItem(
        symbol: 'US:AAPL.US',
        timeframe: '5m',
        open: 100 + i * 0.2,
        high: 101 + i * 0.2,
        low: 99 + i * 0.2,
        close: 100.5 + i * 0.2,
        volume: 1000.0 + i * 10,
        closeTimeMs: nowMs + i * 300000,
        source: 'yahoo',
      ),
    );

    await tester.pumpWidget(
      MaterialApp(
        theme: AppTheme.light(),
        home: Scaffold(
          body: SingleChildScrollView(
            child: SymbolMarketQuoteCard(
              symbol: 'US:AAPL.US',
              timeframe: '5m',
              bars: bars,
              loading: false,
              onChangeTimeframe: (_) {},
              onRefresh: () {},
            ),
          ),
        ),
      ),
    );
    await tester.pumpAndSettle();

    expect(find.textContaining('视口 60'), findsOneWidget);
    final chartRect = tester.getRect(find.byType(CustomPaint).last);
    final center = chartRect.center;

    // Two-finger spread (zoom in -> fewer visible bars)
    final g1 = await tester.startGesture(center + const Offset(-20, 0), pointer: 1);
    final g2 = await tester.startGesture(center + const Offset(20, 0), pointer: 2);
    await g1.moveBy(const Offset(-40, 0));
    await g2.moveBy(const Offset(40, 0));
    await tester.pump();
    await g1.up();
    await g2.up();
    await tester.pumpAndSettle();

    final visTextFinder = find.textContaining('视口 ');
    expect(visTextFinder, findsOneWidget);
    final label = tester.widget<Text>(visTextFinder).data!;
    final visMatch = RegExp(r'视口 (\d+)').firstMatch(label);
    expect(visMatch, isNotNull);
    final zoomedVis = int.parse(visMatch!.group(1)!);
    expect(zoomedVis, lessThan(60));
    expect(tester.takeException(), isNull);
  });

  testWidgets('QuantPositionsCard close action uses BottomSheet on Android and Dialog on Desktop', (tester) async {
    final pos = QuantPositionInfo(
      accountId: 'cn_shadow',
      symbol: 'CN:600519.SH',
      market: 'CN',
      qty: 100,
      avgCost: 1500,
      lastPrice: 1520,
      marketValue: 152000,
      unrealizedPnl: 2000,
      unrealizedPnlPct: 1.33,
    );

    // Android narrow viewport -> BottomSheet
    tester.view.physicalSize = const Size(360, 780);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(() {
      tester.view.resetPhysicalSize();
      tester.view.resetDevicePixelRatio();
    });

    await tester.pumpWidget(
      MaterialApp(
        theme: AppTheme.light(),
        home: Scaffold(
          body: SingleChildScrollView(
            child: QuantPositionsCard(
              positions: [pos],
              busy: false,
              isDesktop: false,
              onSelectPosition: (_) {},
              onProposeClose: (_, __, ___) async {},
            ),
          ),
        ),
      ),
    );
    await tester.tap(find.text('卖出平仓'));
    await tester.pumpAndSettle();
    expect(find.byType(BottomSheet), findsOneWidget);
    expect(find.text('确认卖出'), findsOneWidget);
    await tester.tap(find.text('取消'));
    await tester.pumpAndSettle();
    expect(tester.takeException(), isNull);

    // Desktop viewport -> Dialog
    tester.view.physicalSize = const Size(1280, 800);
    await tester.pumpWidget(
      MaterialApp(
        theme: AppTheme.light(desktopOverride: true),
        home: Scaffold(
          body: SingleChildScrollView(
            child: QuantPositionsCard(
              positions: [pos],
              busy: false,
              isDesktop: true,
              onSelectPosition: (_) {},
              onProposeClose: (_, __, ___) async {},
            ),
          ),
        ),
      ),
    );
    await tester.tap(find.text('卖出平仓'));
    await tester.pumpAndSettle();
    expect(find.byType(Dialog), findsOneWidget);
    expect(find.text('确认卖出'), findsOneWidget);
    await tester.tap(find.text('取消'));
    await tester.pumpAndSettle();
    expect(tester.takeException(), isNull);
  });

  testWidgets('showIntelDialog and showIntelBottomSheet honor disableAnimations cleanly', (tester) async {
    late BuildContext hostCtx;
    await tester.pumpWidget(
      MaterialApp(
        theme: AppTheme.light(),
        home: MediaQuery(
          data: const MediaQueryData(size: Size(360, 780), disableAnimations: true),
          child: Scaffold(
            body: Builder(builder: (ctx) {
              hostCtx = ctx;
              return const SizedBox.expand();
            }),
          ),
        ),
      ),
    );

    showIntelDialog<void>(
      context: hostCtx,
      isDesktop: false,
      builder: (ctx) => Dialog(
        child: TextButton(
          onPressed: () => Navigator.of(ctx).pop(),
          child: const Text('关闭统一弹窗'),
        ),
      ),
    );
    await tester.pump();
    expect(find.text('关闭统一弹窗'), findsOneWidget);
    await tester.tap(find.text('关闭统一弹窗'));
    await tester.pumpAndSettle();

    showIntelBottomSheet<void>(
      context: hostCtx,
      builder: (ctx) => Material(
        child: TextButton(
          onPressed: () => Navigator.of(ctx).pop(),
          child: const Text('关闭统一抽屉'),
        ),
      ),
    );
    await tester.pump();
    expect(find.text('关闭统一抽屉'), findsOneWidget);
    await tester.tap(find.text('关闭统一抽屉'));
    await tester.pumpAndSettle();
    expect(tester.takeException(), isNull);
  });

  testWidgets('Close position modal edits TextFields and dismisses with zero controller dispose error',
      (tester) async {
    tester.view.physicalSize = const Size(360, 780);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(() {
      tester.view.resetPhysicalSize();
      tester.view.resetDevicePixelRatio();
    });

    double? gotPx;
    double? gotQty;
    final pos = QuantPositionInfo(
      accountId: 'cn_shadow',
      symbol: 'CN:600519.SH',
      market: 'CN',
      qty: 100,
      avgCost: 1500,
      lastPrice: 1520,
      marketValue: 152000,
      unrealizedPnl: 2000,
      unrealizedPnlPct: 1.33,
    );

    await tester.pumpWidget(
      MaterialApp(
        theme: AppTheme.light(),
        home: Scaffold(
          body: SingleChildScrollView(
            child: QuantPositionsCard(
              positions: [pos],
              busy: false,
              isDesktop: false,
              onSelectPosition: (_) {},
              onProposeClose: (_, px, qty) async {
                gotPx = px;
                gotQty = qty;
              },
            ),
          ),
        ),
      ),
    );
    await tester.tap(find.text('卖出平仓'));
    await tester.pumpAndSettle();

    final fields = find.byType(TextField);
    expect(fields, findsNWidgets(2));
    await tester.tap(fields.first);
    await tester.enterText(fields.first, '1535.50');
    await tester.tap(fields.last);
    await tester.enterText(fields.last, '100');
    await tester.tap(find.text('确认卖出'));
    // Pump frame-by-frame across exit animation to catch any premature dispose errors.
    await tester.pump(const Duration(milliseconds: 50));
    await tester.pump(const Duration(milliseconds: 100));
    await tester.pumpAndSettle();

    expect(gotPx, 1535.5);
    expect(gotQty, 100);
    expect(tester.takeException(), isNull);
  });

  test('CapitalStore clears stale bars immediately when switching symbols', () async {
    final spyApi = _SpyQuantApiClient()
      ..barsBySymbol['CN:600519.SH'] = [
        MarketBarItem(
          symbol: 'CN:600519.SH',
          timeframe: '5m',
          open: 1510,
          high: 1525,
          low: 1505,
          close: 1520,
          volume: 1000,
          closeTimeMs: 1797674400000,
        ),
      ]
      ..barsBySymbol['US:AAPL.US'] = [
        MarketBarItem(
          symbol: 'US:AAPL.US',
          timeframe: '5m',
          open: 210,
          high: 216,
          low: 209,
          close: 215,
          volume: 2000,
          closeTimeMs: 1797674400000,
        ),
      ];
    final cap = CapitalStore(spyApi);
    addTearDown(cap.dispose);

    await cap.loadSymbolQuote('CN:600519.SH');
    expect(cap.selectedSymbolBarsSymbol, 'CN:600519.SH');
    expect(cap.selectedSymbolBars.single.close, 1520);

    bool clearedMidFlight = false;
    void listener() {
      if (cap.selectedQuoteSymbol == 'US:AAPL.US' && cap.loadingSymbolBars) {
        clearedMidFlight = cap.selectedSymbolBars.isEmpty && cap.selectedSymbolBarsSymbol.isEmpty;
      }
    }

    cap.addListener(listener);
    await cap.loadSymbolQuote('US:AAPL.US');
    cap.removeListener(listener);

    expect(clearedMidFlight, isTrue);
    expect(cap.selectedSymbolBarsSymbol, 'US:AAPL.US');
    expect(cap.selectedSymbolBars.single.close, 215);

    cap.reset();
    expect(cap.selectedSymbolBars, isEmpty);
    expect(cap.selectedSymbolBarsSymbol, '');
    expect(cap.quantPlatform, isNull);
    expect(cap.selectedQuantMarket, 'ALL');
  });

  testWidgets('IntelWorkspaceStore flushes deferred quant intent on attach and openQuantIntentById bypasses overview failure',
      (tester) async {
    final futureExp = DateTime.now().millisecondsSinceEpoch ~/ 1000 + 300;
    final intent = QuantOrderIntent(
      intentId: 'INT-DEFER-1',
      accountId: 'futu_sim',
      symbol: 'US:AAPL.US',
      market: 'US',
      side: 'BUY',
      qty: 5,
      refPrice: 215,
      limitPrice: 215.5,
      stopLoss: 210,
      status: 'PENDING',
      expiresAt: futureExp,
    );
    final spyApi = _SpyQuantApiClient()
      ..overviewError = Exception('overview timeout')
      ..platformSnapshotOverride = QuantPlatformSnapshot(pendingIntents: [intent]);
    final store = IntelWorkspaceStore(apiClient: spyApi)
      ..suppressNativeNotifications = true
      ..authenticated = true
      ..sessionReady = true;
    addTearDown(store.dispose);

    // 1. Early WS intent before shell binds handler gets buffered and flushed on attach.
    store.handleRawStreamMessage({
      'type': 'quant_intent',
      'payload': {
        'intent_id': 'INT-DEFER-1',
        'account_id': 'futu_sim',
        'symbol': 'US:AAPL.US',
        'market': 'US',
        'side': 'BUY',
        'qty': 5,
        'ref_price': 215.0,
        'status': 'PENDING',
        'expires_at': futureExp,
      },
    });

    final received = <String>[];
    await tester.pumpWidget(const MaterialApp(home: SizedBox.shrink()));
    store.attachQuantIntentHandler((it) => received.add(it.intentId));
    await tester.pump();
    expect(received, ['INT-DEFER-1']);

    // 2. openQuantIntentById fetches platform directly even when overview endpoint fails.
    received.clear();
    await store.openQuantIntentById('INT-DEFER-1');
    await tester.pump(const Duration(milliseconds: 300));
    expect(received, ['INT-DEFER-1']);
  });

  testWidgets('SymbolMarketQuoteCard renders 95000 BTC and pinches inside vertical ListView without scrolling it',
      (tester) async {
    tester.view.physicalSize = const Size(360, 780);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(() {
      tester.view.resetPhysicalSize();
      tester.view.resetDevicePixelRatio();
    });

    final listCtrl = ScrollController();
    addTearDown(listCtrl.dispose);
    final nowMs = DateTime(2026, 12, 19, 10, 0).millisecondsSinceEpoch;
    final bars = List.generate(
      120,
      (i) => MarketBarItem(
        symbol: 'CRYPTO:BTC/USDT',
        timeframe: '5m',
        open: 95000 + i * 25.0,
        high: 95120 + i * 25.0,
        low: 94910 + i * 25.0,
        close: 95060 + i * 25.0,
        volume: 1200.0 + i * 5,
        closeTimeMs: nowMs + i * 300000,
        source: 'binance',
      ),
    );

    await tester.pumpWidget(
      MaterialApp(
        theme: AppTheme.light(),
        home: Scaffold(
          body: ListView(
            controller: listCtrl,
            children: [
              SymbolMarketQuoteCard(
                symbol: 'CRYPTO:BTC/USDT',
                timeframe: '5m',
                bars: bars,
                loading: false,
                onChangeTimeframe: (_) {},
                onRefresh: () {},
              ),
              const SizedBox(height: 900),
            ],
          ),
        ),
      ),
    );
    await tester.pumpAndSettle();

    final rect = tester.getRect(find.byType(CustomPaint).last);
    final center = rect.center;
    final g1 = await tester.startGesture(center + const Offset(-20, 0), pointer: 10);
    final g2 = await tester.startGesture(center + const Offset(20, 0), pointer: 11);
    await g1.moveBy(const Offset(-35, -35));
    await g2.moveBy(const Offset(35, -35));
    await tester.pump();
    await g1.up();
    await g2.up();
    await tester.pumpAndSettle();

    expect(listCtrl.offset, closeTo(0.0, 2.0));
    expect(tester.takeException(), isNull);
  });
  testWidgets('Quant workbench avoids banned engineering jargon strings', (tester) async {
    final cap = CapitalStore(_SpyQuantApiClient())
      ..quantData = QuantOverviewPayload.fromJson({
        'sidecar_connected': false,
        'sidecar_state': 'offline',
      })
      ..quantPlatform = const QuantPlatformSnapshot(
        auditEntries: 2,
        auditValid: true,
        accounts: [
          QuantAccountInfo(
            accountId: 'cn_shadow',
            broker: 'cn_shadow',
            trdEnv: 'SIMULATE',
            baseCurrency: 'RMB',
            equity: 100000,
            cash: 100000,
          ),
        ],
      );
    addTearDown(cap.dispose);

    tester.view.physicalSize = const Size(1280, 900);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(() {
      tester.view.resetPhysicalSize();
      tester.view.resetDevicePixelRatio();
    });

    await tester.pumpWidget(
      MaterialApp(
        theme: AppTheme.light(desktopOverride: true),
        home: Scaffold(
          body: CapitalQuantTab(
            capital: cap,
            isDesktop: true,
            onShowToast: (_, {actionLabel, onAction}) {},
          ),
        ),
      ),
    );
    await tester.pumpAndSettle();

    final renderedText = tester
        .widgetList<Text>(find.byType(Text))
        .map((w) => w.data ?? w.textSpan?.toPlainText() ?? '')
        .join('\n');
    for (final banned in ['独立侧车', '影子账本', '风控护栏', '硬护栏', '门控', '审计链', 'Forward', '零 Token', '拟买提案']) {
      expect(renderedText.contains(banned), isFalse, reason: 'Found banned jargon: $banned');
    }
    expect(tester.takeException(), isNull);
  });
}

class _SpyQuantApiClient extends IntelApiClient {
  _SpyQuantApiClient() : super(baseUrl: 'https://example.invalid', apiToken: 'tok');

  int quantOverviewCalls = 0;
  Object? overviewError;
  QuantPlatformSnapshot? platformSnapshotOverride;
  final Map<String, List<MarketBarItem>> barsBySymbol = {};
  String? approveError;
  final List<String> approvedIds = [];
  final List<String> rejectedIds = [];

  @override
  Future<List<MarketBarItem>> fetchMarketBars(String symbol, {String timeframe = '5m', int limit = 500}) async {
    return barsBySymbol[symbol.toUpperCase()] ?? const [];
  }

  @override
  Future<QuantOrderIntent> approveOrderIntent(String intentId, {double? currentPrice}) async {
    if (approveError != null) {
      throw Exception(approveError);
    }
    approvedIds.add(intentId);
    return QuantOrderIntent(
      intentId: intentId,
      accountId: 'futu_sim',
      symbol: 'US:AAPL.US',
      market: 'US',
      side: 'BUY',
      qty: 10,
      refPrice: 215,
      limitPrice: 215.5,
      stopLoss: 210,
      status: 'FILLED',
      expiresAt: 0,
    );
  }

  @override
  Future<QuantOrderIntent> rejectOrderIntent(String intentId, {String reason = ''}) async {
    rejectedIds.add(intentId);
    return QuantOrderIntent(
      intentId: intentId,
      accountId: 'cn_shadow',
      symbol: 'CN:600519.SH',
      market: 'CN',
      side: 'SELL',
      qty: 100,
      refPrice: 1520,
      limitPrice: 1518,
      stopLoss: 0,
      status: 'REJECTED',
      expiresAt: 0,
    );
  }

  @override
  Future<QuantOverviewPayload> fetchQuantOverview() async {
    quantOverviewCalls++;
    if (overviewError != null) throw overviewError!;
    return QuantOverviewPayload.fromJson(const {});
  }

  @override
  Future<QuantPlatformSnapshot> fetchQuantPlatform() async =>
      platformSnapshotOverride ?? const QuantPlatformSnapshot();

  @override
  Future<QuantSignalsPayload> fetchQuantSignals({int horizon = 5}) async => const QuantSignalsPayload();

  @override
  Future<List<QuantEodReport>> fetchQuantEod() async => const [];

  @override
  Future<QuantStrategiesPayload> fetchQuantStrategies({String? market}) async => const QuantStrategiesPayload();

  @override
  Future<List<QuantConnectorSummary>> fetchQuantConnectors() async => const [];

  @override
  Future<QuantCryptoWeatherPayload> fetchQuantCryptoWeather({bool force = false}) async =>
      const QuantCryptoWeatherPayload();

  @override
  Future<QuantEtfRotationPayload> fetchQuantEtfRotation({bool force = false}) async =>
      const QuantEtfRotationPayload();
}
