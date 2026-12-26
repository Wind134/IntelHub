import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:intel_hub_client/core/api_client.dart';
import 'package:intel_hub_client/core/app_theme.dart';
import 'package:intel_hub_client/core/diag_reporter.dart';
import 'package:intel_hub_client/core/models.dart';
import 'package:intel_hub_client/core/quant_models.dart';
import 'package:intel_hub_client/state/capital_store.dart';
import 'package:intel_hub_client/views/capital_quant_tab.dart';
import 'package:intel_hub_client/widgets/diag_summary_card.dart';

class _FakeQuoteApiClient extends IntelApiClient {
  _FakeQuoteApiClient() : super(baseUrl: 'https://mock.local', apiToken: 'tok');

  final List<String> barCalls = <String>[];
  final List<String> resonanceCalls = <String>[];
  final Completer<QuantResonanceReport> resonanceGate = Completer<QuantResonanceReport>();
  bool gateResonance = false;

  @override
  Future<List<MarketBarItem>> fetchMarketBars(
    String symbol, {
    String timeframe = '1m',
    int limit = 240,
  }) async {
    barCalls.add('$symbol|$timeframe');
    return [
      MarketBarItem(
        symbol: symbol,
        timeframe: timeframe,
        closeTimeMs: 1700000060000,
        open: 180,
        high: 182,
        low: 179,
        close: 181,
        volume: 1000,
        source: 'mock',
      ),
    ];
  }

  @override
  Future<QuantResonanceReport> fetchQuantResonance(String symbol) async {
    resonanceCalls.add(symbol);
    if (gateResonance) {
      return resonanceGate.future;
    }
    return QuantResonanceReport(
      symbol: symbol,
      market: 'US',
      aligned: true,
      score: 78,
      macroTrendUp: true,
      microSetupReady: true,
      latestClose: 181,
      ema215m: 180,
      ema2130m: 178,
      atr: 2.1,
      adx: 24,
      suggestedStopLoss: 176.8,
      sampleSufficient: true,
    );
  }

  @override
  Future<void> postClientDiag(List<DiagEntryPayload> entries) async {}

  @override
  Future<DiagSummaryPayload> fetchDiagSummary({int hours = 24}) async {
    return const DiagSummaryPayload(
      hours: 24,
      generatedAt: 1700000000,
      errorCount: 1,
      warnCount: 3,
      groups: [
        DiagGroupSummary(
          source: 'server',
          module: 'feeder',
          code: 'FEEDER_SOURCE_FAIL',
          level: 'WARN',
          count: 3,
          firstTs: 1699990000,
          lastTs: 1700000000,
          samples: [],
        ),
      ],
    );
  }

  @override
  Future<String> fetchDiagSummaryMarkdown({int hours = 24}) async {
    return '# InformationHub 异常诊断报告（最近 24h）\n- FEEDER_SOURCE_FAIL';
  }
}

void main() {
  tearDown(() => DiagReporter.instance.resetForTest());

  test('buildQuantSymbolNameMap merges preset and watchlist names', () {
    final map = buildQuantSymbolNameMap(const [
      StockWatchItem(market: 'us', symbol: 'TSLA', name: 'Tesla'),
      StockWatchItem(market: 'cn', symbol: '600519', name: '贵州茅台'),
      StockWatchItem(market: 'hk', symbol: '700', name: '腾讯控股'),
    ]);
    expect(formatQuantSymbolLabel('US:TSLA.US', map), 'Tesla (TSLA)');
    expect(formatQuantSymbolLabel('CN:600519.SH', map), '贵州茅台 (600519)');
    expect(formatQuantSymbolLabel('HK:00700.HK', map), '腾讯控股 (00700)');
    expect(formatQuantSymbolLabel('CRYPTO:SOL/USDT', map, withStar: true), '★ Solana (SOL/USDT)');
  });

  test('CapitalStore.loadSymbolQuote renders bars before resonance and skips resonance on timeframe switch', () async {
    final api = _FakeQuoteApiClient()..gateResonance = true;
    final store = CapitalStore(api);

    bool sawBarsWhileResonancePending = false;
    store.addListener(() {
      if (!store.loadingSymbolBars && store.selectedSymbolBars.isNotEmpty && store.lastResonance == null) {
        sawBarsWhileResonancePending = true;
      }
    });

    final firstLoad = store.loadSymbolQuote('US:AAPL.US', timeframe: '5m');
    await Future<void>.delayed(Duration.zero);
    await Future<void>.delayed(Duration.zero);
    expect(sawBarsWhileResonancePending, isTrue);

    api.resonanceGate.complete(const QuantResonanceReport(
      symbol: 'US:AAPL.US',
      market: 'US',
      aligned: true,
      score: 78,
      macroTrendUp: true,
      microSetupReady: true,
      latestClose: 181,
      ema215m: 180,
      ema2130m: 178,
      atr: 2.1,
      adx: 24,
      suggestedStopLoss: 176.8,
      sampleSufficient: true,
    ));
    await firstLoad;
    expect(api.resonanceCalls, ['US:AAPL.US']);

    // Switching timeframe only must NOT re-fetch resonance.
    await store.loadSymbolQuote('US:AAPL.US', timeframe: '30m');
    expect(api.barCalls, ['US:AAPL.US|5m', 'US:AAPL.US|30m']);
    expect(api.resonanceCalls.length, 1);

    // Cross-market jump with initialSymbol must NOT load default preset first.
    api.barCalls.clear();
    store.setQuantMarket('HK', initialSymbol: 'HK:09988.HK');
    await Future<void>.delayed(Duration.zero);
    expect(api.barCalls, ['HK:09988.HK|30m']);
    store.dispose();
  });

  testWidgets('CapitalQuantTab KPI displays shadow ledger equity instead of hardcoded 10K when sidecar offline', (tester) async {
    final api = _FakeQuoteApiClient();
    final cap = CapitalStore(api);
    cap.quantData = QuantOverviewPayload(
      sidecarConfigured: false,
      sidecarConnected: false,
      sidecarState: 'offline',
      sidecarError: '',
      strategyRunning: '',
      timeframe: '',
      lastHeartbeat: '',
      policyMismatches: const [],
      policy: const QuantRiskPolicy(dryRunOnly: true),
      profit: const QuantProfitSummary(),
      openTrades: const [],
      recentTrades: const [],
      recentLogs: const [],
      whitelist: const [],
      signals: const [],
      strategies: const [],
      updatedAt: 1700000000,
    );
    cap.quantPlatform = const QuantPlatformSnapshot(
      haSafeMode: false,
      haSafeModeReason: '',
      killSwitchActive: false,
      dryRunOnly: true,
      marketFreshness: [],
      accounts: [
        QuantAccountInfo(
          accountId: 'okx_paper',
          broker: 'okx_shadow',
          trdEnv: 'PAPER',
          baseCurrency: 'USDT',
          equity: 12345,
          cash: 12000,
          reconcileFrozen: false,
          frozenReason: '',
          lastReconciledAt: 0,
        ),
      ],
      pendingIntents: [],
      recentIntents: [],
      openPositions: [],
      closedTrades: 0,
      winTrades: 0,
      lossTrades: 0,
      realizedPnl: 0,
      winRatePct: 0,
      bufferedSymbols: 0,
      auditEntries: 0,
      auditValid: true,
      updatedAt: 0,
    );

    tester.view.physicalSize = const Size(1280, 900);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(tester.view.resetPhysicalSize);
    addTearDown(tester.view.resetDevicePixelRatio);

    await tester.pumpWidget(
      MaterialApp(
        theme: AppTheme.build(brightness: Brightness.light, desktopOverride: true),
        home: Scaffold(
          body: CapitalQuantTab(
            capital: cap,
            isDesktop: true,
            onShowToast: (String _, {String? actionLabel, VoidCallback? onAction}) {},
          ),
        ),
      ),
    );
    await tester.pumpAndSettle();

    expect(find.textContaining('10.00K (Paper)'), findsNothing);
    expect(find.textContaining('共 1 个模拟账户'), findsOneWidget);
    expect(find.textContaining('12.3K'), findsOneWidget);
    cap.dispose();
  });

  testWidgets('DiagSummaryCard renders cleanly on desktop and 360dp narrow Android viewport', (tester) async {
    final api = _FakeQuoteApiClient();
    const sample = DiagSummaryPayload(
      hours: 24,
      generatedAt: 1700000000,
      errorCount: 2,
      warnCount: 5,
      groups: [
        DiagGroupSummary(
          source: 'server',
          module: 'reconciler',
          code: 'RECONCILE_DRIFT',
          level: 'ERROR',
          count: 2,
          firstTs: 1699990000,
          lastTs: 1700000000,
          samples: [],
        ),
        DiagGroupSummary(
          source: 'client_android',
          module: 'capital_store',
          code: 'BARS_LOAD_ERR',
          level: 'WARN',
          count: 5,
          firstTs: 1699990000,
          lastTs: 1700000000,
          samples: [],
        ),
      ],
    );

    // Narrow 360dp Android viewport
    tester.view.physicalSize = const Size(360, 740);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(tester.view.resetPhysicalSize);
    addTearDown(tester.view.resetDevicePixelRatio);

    String? toastMsg;
    await tester.pumpWidget(
      MaterialApp(
        theme: AppTheme.build(brightness: Brightness.light, desktopOverride: false),
        home: Scaffold(
          body: Padding(
            padding: const EdgeInsets.all(12),
            child: DiagSummaryCard(
              api: api,
              isDesktop: false,
              initialSummary: sample,
              onShowToast: (m) => toastMsg = m,
            ),
          ),
        ),
      ),
    );
    await tester.pumpAndSettle();

    expect(find.text('ERROR 2'), findsOneWidget);
    expect(find.text('WARN 5'), findsOneWidget);
    expect(find.textContaining('RECONCILE_DRIFT'), findsOneWidget);
    expect(find.textContaining('BARS_LOAD_ERR'), findsOneWidget);
    expect(tester.takeException(), isNull);

    await tester.tap(find.text('刷新'));
    await tester.pumpAndSettle();
    expect(find.text('ERROR 1'), findsOneWidget);
    expect(toastMsg, isNull);
  });
}
