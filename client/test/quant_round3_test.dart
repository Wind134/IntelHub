import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:shared_preferences/shared_preferences.dart';

import 'package:intel_hub_client/core/api_client.dart';
import 'package:intel_hub_client/core/app_theme.dart';
import 'package:intel_hub_client/core/quant_models.dart';
import 'package:intel_hub_client/desktop/winui_controls.dart';
import 'package:intel_hub_client/mobile/m3_shell.dart';
import 'package:intel_hub_client/state/workspace_store.dart';
import 'package:intel_hub_client/views/settings_view.dart';
import 'package:intel_hub_client/widgets/quant_market_quote_card.dart';
import 'package:intel_hub_client/widgets/quant_market_workspace_card.dart';
import 'package:intel_hub_client/widgets/symbol_lookup_input_card.dart';

class _FakeLookupApi extends IntelApiClient {
  _FakeLookupApi(this.handler) : super(baseUrl: 'https://example.test', apiToken: 'tok');

  final SymbolLookupResult Function(String query, String market) handler;

  @override
  Future<SymbolLookupResult> lookupQuantSymbol(String query, {String market = ''}) async =>
      handler(query, market);
}

void main() {
  setUp(() {
    SharedPreferences.setMockInitialValues({});
  });

  testWidgets('QuantMarketWorkspaceCard syncs activeSymbol without BTC 95000 leak and shows ★ watchlist chips',
      (tester) async {
    String? selected;
    final repSol = const QuantResonanceReport(
      symbol: 'CRYPTO:SOL/USDT',
      market: 'CRYPTO',
      score: 60,
      aligned: false,
      latestClose: 60.37,
      suggestedStopLoss: 57.5,
      barsCount5m: 50,
      barsCount30m: 9,
      barsCount1d: 1,
      sampleSufficient: false,
      sampleWarning: '30m 样本不足(9/21) · 日线样本不足(1根)',
    );

    await tester.pumpWidget(
      MaterialApp(
        theme: AppTheme.light(desktopOverride: true),
        home: Scaffold(
          body: SingleChildScrollView(
            child: QuantMarketWorkspaceCard(
              market: 'CRYPTO',
              isDesktop: true,
              busy: false,
              loadingResonance: false,
              resonance: repSol,
              activeSymbol: 'CRYPTO:SOL/USDT',
              latestBarClose: 60.37,
              watchlistSymbols: const ['CRYPTO:DOGE/USDT', 'CN:600519.SH'],
              onSelectSymbol: (s) => selected = s,
              onScanResonance: (_) async => repSol,
              onProposeIntent: ({
                required accountId,
                required symbol,
                required side,
                required refPrice,
                required stopLoss,
                rationale = '',
              }) async {},
            ),
          ),
        ),
      ),
    );

    // Must NOT show hardcoded BTC 95000.00 when active symbol is SOL.
    expect(find.textContaining('95000'), findsNothing);
    expect(find.textContaining('60.37'), findsWidgets);
    // Sample insufficiency warning must be displayed for matching SOL resonance card.
    expect(find.textContaining('30m 样本不足(9/21)'), findsOneWidget);
    // Only current-market watchlist chip should appear with ★ prefix and compact real-name format.
    expect(find.text('★ DOGE/USDT'), findsOneWidget);
    expect(find.textContaining('600519'), findsNothing);

    await tester.tap(find.text('★ DOGE/USDT'));
    await tester.pump();
    expect(selected, 'CRYPTO:DOGE/USDT');
    expect(tester.takeException(), isNull);
  });

  testWidgets('SymbolLookupInputCard verifies metadata before enabling submit and blocks invalid codes',
      (tester) async {
    final api = _FakeLookupApi((q, m) {
      if (q.trim() == '00700') {
        return const SymbolLookupResult(
          found: true,
          canonicalSymbol: 'HK:00700.HK',
          market: 'HK',
          code: '00700',
          name: '腾讯控股',
          enName: 'TENCENT',
          exchange: 'HKEX',
          currency: 'HKD',
          lastPrice: 418.2,
          changePct: 1.35,
          lotSize: 100,
          source: 'tencent_qt',
        );
      }
      return SymbolLookupResult(
        found: false,
        error: '未在港股市场找到代码 $q，请核对输入',
      );
    });

    SymbolLookupResult? added;
    await tester.pumpWidget(
      MaterialApp(
        theme: AppTheme.light(desktopOverride: true),
        home: Scaffold(
          body: Padding(
            padding: const EdgeInsets.all(16),
            child: SymbolLookupInputCard(
              api: api,
              isDesktop: true,
              onConfirmAdd: (r) async => added = r,
            ),
          ),
        ),
      ),
    );

    // Valid ticker lookup
    await tester.enterText(find.byType(TextField), '00700');
    await tester.tap(find.text('查询核验'));
    await tester.pumpAndSettle();
    expect(find.textContaining('腾讯控股 (TENCENT)'), findsOneWidget);
    expect(find.textContaining('HKEX · HKD 418.20 (+1.35%)'), findsOneWidget);

    await tester.tap(find.text('确认加入自选'));
    await tester.pumpAndSettle();
    expect(added?.canonicalSymbol, 'HK:00700.HK');

    // Invalid ticker lookup blocks add
    await tester.enterText(find.byType(TextField), '007000');
    await tester.tap(find.text('查询核验'));
    await tester.pumpAndSettle();
    expect(find.textContaining('未在港股市场找到代码 007000'), findsOneWidget);
    expect(find.text('确认加入自选'), findsNothing);
  });

  testWidgets('SymbolMarketQuoteCard mobile defaults to inspect mode with zero-delay swipe OHLCV and pinch zoom',
      (tester) async {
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
        symbol: 'CRYPTO:SOL/USDT',
        timeframe: '5m',
        closeTimeMs: baseMs + i * 300000,
        open: 60.0 + i * 0.1,
        high: 60.2 + i * 0.1,
        low: 59.9 + i * 0.1,
        close: 60.1 + i * 0.1,
        volume: 1000 + i * 5,
        source: 'okx_5m',
      ),
    );

    await tester.pumpWidget(
      MaterialApp(
        theme: AppTheme.light(desktopOverride: false),
        home: Scaffold(
          body: SingleChildScrollView(
            child: SymbolMarketQuoteCard(
              symbol: 'CRYPTO:SOL/USDT',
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

    // Default mobile mode is inspect ('看数')
    expect(find.text('看数'), findsOneWidget);
    // Single-finger horizontal drag in inspect mode pins crosshair (clear icon appears) without jump-to-latest pill
    await tester.drag(find.byType(CustomPaint).first, const Offset(-80, 0));
    await tester.pump();
    expect(find.byIcon(Icons.close_rounded), findsOneWidget);
    expect(find.text('回到最新 ⏭'), findsNothing);

    // Switch to pan mode ('平移') -> drag right pans viewport
    await tester.tap(find.text('看数'));
    await tester.pump();
    expect(find.text('平移'), findsOneWidget);
    await tester.drag(find.byType(CustomPaint).first, const Offset(120, 0));
    await tester.pumpAndSettle();
    expect(find.text('回到最新 ⏭'), findsOneWidget);

    // Two-finger pinch cancels crosshair cleanly without throwing
    final center = tester.getCenter(find.byType(CustomPaint).first);
    final g1 = await tester.startGesture(center + const Offset(-30, 0));
    final g2 = await tester.startGesture(center + const Offset(30, 0));
    await tester.pump();
    await g1.moveBy(const Offset(-40, 0));
    await g2.moveBy(const Offset(40, 0));
    await tester.pump();
    await g1.up();
    await g2.up();
    await tester.pump();
    expect(tester.takeException(), isNull);
  });

  testWidgets('M3Shell supports 6-tab compact bottom bar at 360dp and safe hidden-tab navigation', (tester) async {
    final store = IntelWorkspaceStore()..suppressNativeNotifications = true;
    addTearDown(store.dispose);
    tester.view.physicalSize = const Size(360, 780);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(() {
      tester.view.resetPhysicalSize();
      tester.view.resetDevicePixelRatio();
    });

    await tester.pumpWidget(
      MaterialApp(
        theme: AppTheme.light(desktopOverride: false),
        home: M3Shell(store: store),
      ),
    );
    await tester.pump();

    // Default mobile bottom bar has 5 tabs (archive hidden by default).
    expect(store.visibleMobileTabs.length, 5);
    expect(find.text('量化'), findsOneWidget);

    // Enable all 6 tabs -> compact 2-char labels with zero overflow at 360dp.
    await store.setMobileTabVisible(AppNavTab.archive, true);
    await tester.pump();
    expect(store.visibleMobileTabs.length, 6);
    expect(find.text('历史'), findsOneWidget);
    expect(tester.takeException(), isNull);

    // Hide archive and jump straight into archive tab -> hidden-tab return/restore banner renders safely.
    await store.setMobileTabVisible(AppNavTab.archive, false);
    store.setNavIndex(AppNavTab.archive.index);
    await tester.pump(const Duration(milliseconds: 300));
    expect(find.text('「历史库」已在底栏隐藏'), findsOneWidget);
    expect(find.text('恢复显示'), findsOneWidget);
    expect(find.text('返回'), findsOneWidget);
    expect(tester.takeException(), isNull);

    // Tapping '恢复显示' puts archive back on the mobile bottom bar and hides the banner.
    await tester.tap(find.text('恢复显示'));
    await tester.pump();
    expect(store.visibleMobileTabs.contains(AppNavTab.archive), isTrue);
    expect(find.text('「历史库」已在底栏隐藏'), findsNothing);

    // Guardrail: settings cannot be hidden and min 2 tabs enforced.
    await store.setMobileTabVisible(AppNavTab.settings, false);
    expect(store.visibleMobileTabs.contains(AppNavTab.settings), isTrue);
    await store.setMobileTabVisible(AppNavTab.capital, false);
    await store.setMobileTabVisible(AppNavTab.quant, false);
    await store.setMobileTabVisible(AppNavTab.briefing, false);
    await store.setMobileTabVisible(AppNavTab.intel, false); // blocked by min-2 guardrail
    expect(store.visibleMobileTabs.length, 2);
  });

  testWidgets('SettingsView exposes Quant tab and mobile bottom bar customizer', (tester) async {
    final store = IntelWorkspaceStore()..suppressNativeNotifications = true;
    addTearDown(store.dispose);
    await tester.binding.setSurfaceSize(const Size(1280, 900));
    addTearDown(() => tester.binding.setSurfaceSize(null));

    await tester.pumpWidget(
      MaterialApp(
        theme: AppTheme.light(desktopOverride: true),
        home: Scaffold(
          body: SettingsView(
            store: store,
            capital: store.capital,
            isDesktop: true,
            onShowToast: (_, {actionLabel, onAction}) {},
          ),
        ),
      ),
    );
    await tester.pump();

    await tester.scrollUntilVisible(
      find.text('移动端底部导航栏自定义'),
      250,
      scrollable: find.byType(Scrollable).last,
    );
    expect(find.text('移动端底部导航栏自定义'), findsOneWidget);
    expect(find.text('常驻'), findsOneWidget);

    await tester.tap(find.text('量化交易').first);
    await tester.pump();
    expect(find.text('下单方式'), findsOneWidget);
    expect(find.text('模拟盘自动下单'), findsOneWidget);
    expect(find.text('触发止损时自动卖出'), findsOneWidget);
    expect(find.text('实盘下单前需手动确认'), findsOneWidget);
    // While quantData is null, desktop switches must be disabled to prevent clobbering server Kill-Switch.
    final rowCard = find.widgetWithText(WinSettingsRowCard, '模拟盘自动下单');
    expect(rowCard, findsOneWidget);
    final ignore = tester.widget<IgnorePointer>(
      find.descendant(of: rowCard, matching: find.byType(IgnorePointer)).first,
    );
    expect(ignore.ignoring, isTrue);
    expect(tester.takeException(), isNull);
  });

  test('setMobileTabVisible increments dataRevision so Android SettingsView refreshes immediately', () {
    final store = IntelWorkspaceStore()..suppressNativeNotifications = true;
    addTearDown(store.dispose);
    final before = store.dataRevision;
    store.setMobileTabVisible(AppNavTab.archive, true);
    expect(store.dataRevision, greaterThan(before));
  });

  testWidgets('SymbolLookupInputCard clears stale confirmation immediately on input edit', (tester) async {
    final api = _FakeLookupApi((q, m) => const SymbolLookupResult(
          found: true,
          canonicalSymbol: 'HK:00700.HK',
          market: 'HK',
          code: '00700',
          name: '腾讯控股',
          exchange: 'HKEX',
          currency: 'HKD',
          lastPrice: 418.2,
          changePct: 1.0,
        ));
    await tester.pumpWidget(
      MaterialApp(
        theme: AppTheme.light(desktopOverride: true),
        home: Scaffold(
          body: SymbolLookupInputCard(
            api: api,
            isDesktop: true,
            onConfirmAdd: (_) async {},
          ),
        ),
      ),
    );
    await tester.enterText(find.byType(TextField), '00700');
    await tester.tap(find.text('查询核验'));
    await tester.pumpAndSettle();
    expect(find.textContaining('腾讯控股'), findsOneWidget);

    // Editing text must immediately drop the previous confirmation card within the 400ms debounce window.
    await tester.enterText(find.byType(TextField), '00701');
    await tester.pump();
    expect(find.textContaining('腾讯控股'), findsNothing);
    expect(find.text('确认加入自选'), findsNothing);
  });

  test('formatQuantSymbolLabel formats real names with compact ticker codes', () {
    const names = {
      'US:AAPL.US': 'Apple',
      'CN:600519.SH': '贵州茅台',
      'CRYPTO:SOL/USDT': 'Solana',
    };
    expect(formatQuantSymbolLabel('US:AAPL.US', names), 'Apple (AAPL)');
    expect(formatQuantSymbolLabel('CN:600519.SH', names), '贵州茅台 (600519)');
    expect(formatQuantSymbolLabel('CRYPTO:SOL/USDT', names, withStar: true), '★ Solana (SOL/USDT)');
    expect(formatQuantSymbolLabel('US:MSFT.US', names), 'MSFT');
  });
}
