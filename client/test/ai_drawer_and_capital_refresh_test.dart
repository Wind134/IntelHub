import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:shared_preferences/shared_preferences.dart';

import 'package:intel_hub_client/core/api_client.dart';
import 'package:intel_hub_client/core/app_theme.dart';
import 'package:intel_hub_client/core/capital_models.dart';
import 'package:intel_hub_client/core/models.dart';
import 'package:intel_hub_client/core/quant_models.dart';
import 'package:intel_hub_client/desktop/winui_detail_pane.dart';
import 'package:intel_hub_client/state/capital_store.dart';
import 'package:intel_hub_client/state/workspace_store.dart';

class _FakeCapitalApi extends IntelApiClient {
  _FakeCapitalApi() : super(baseUrl: 'https://mock.local', apiToken: 'tok');

  int overviewCalls = 0;
  int cnCalls = 0;

  @override
  Future<CapitalOverview> fetchCapitalOverview() async {
    overviewCalls++;
    return CapitalOverview.fromJson({
      'statuses': const [],
      'progress': const {},
      'tushare_enabled': true,
      'kpi': const {'cn_etf_count': 26},
    });
  }

  @override
  Future<CNETFsPayload> fetchCapitalCNETFs() async {
    cnCalls++;
    return CNETFsPayload.fromJson({
      'currency': 'RMB',
      'items': const [],
      'trend': const [],
    });
  }
}

class _FakeQuantPollingApi extends IntelApiClient {
  _FakeQuantPollingApi() : super(baseUrl: 'https://mock.local', apiToken: 'tok');

  Completer<void>? overviewGate;
  int overviewCalls = 0;
  int platformCalls = 0;
  int signalsCalls = 0;
  int eodCalls = 0;
  int strategiesCalls = 0;
  int connectorsCalls = 0;
  int cryptoWeatherCalls = 0;
  int etfRotationCalls = 0;

  @override
  Future<QuantOverviewPayload> fetchQuantOverview() async {
    overviewCalls++;
    if (overviewGate != null) {
      await overviewGate!.future;
    }
    return QuantOverviewPayload.fromJson({
      'policy': const {},
      'profit': const {},
      'open_trades': const [],
      'closed_trades': const [],
      'logs': const [],
      'signals': const [],
      'strategies': const [],
    });
  }

  @override
  Future<QuantPlatformSnapshot> fetchQuantPlatform() async {
    platformCalls++;
    return QuantPlatformSnapshot.fromJson(const {});
  }

  @override
  Future<QuantSignalsPayload> fetchQuantSignals({int horizon = 5}) async {
    signalsCalls++;
    return QuantSignalsPayload.fromJson({'horizon_days': horizon});
  }

  @override
  Future<List<QuantEodReport>> fetchQuantEod() async {
    eodCalls++;
    return const [];
  }

  @override
  Future<QuantStrategiesPayload> fetchQuantStrategies({String? market}) async {
    strategiesCalls++;
    return QuantStrategiesPayload.fromJson(const {});
  }

  @override
  Future<List<QuantConnectorSummary>> fetchQuantConnectors() async {
    connectorsCalls++;
    return const [];
  }

  @override
  Future<QuantCryptoWeatherPayload> fetchQuantCryptoWeather({bool force = false}) async {
    cryptoWeatherCalls++;
    return QuantCryptoWeatherPayload.fromJson(const {});
  }

  @override
  Future<QuantEtfRotationPayload> fetchQuantEtfRotation({bool force = false}) async {
    etfRotationCalls++;
    return QuantEtfRotationPayload.fromJson(const {});
  }
}

IntelEvent _sampleEvent() {
  return IntelEvent(
    id: 1,
    eventCode: 'CAP-CN-EOD-20261225',
    sourceName: 'test-src',
    category: 'finance',
    rawTitle: 'Sample ETF EOD',
    zhTitle: '【A股核心宽基盘后简报】2026-12-25合计净申购 +¥91.7亿',
    summary: '测试摘要',
    impactAnalysis: '测试影响分析',
    canonicalUrl: 'https://example.com/1',
    entities: const ['国家队ETF'],
    quoteSnapshot: const {},
    score: 9,
    tier: 'P1_CRITICAL',
    isBookmarked: false,
    userNote: '',
    pushStatus: 'pushed',
    verificationStatus: 'none',
    verificationNote: '',
    publishedAt: 1798200000,
    createdAt: 1798200000,
  );
}

void main() {
  test('CapitalStore.ensureLoaded silently refreshes only when stale', () async {
    final api = _FakeCapitalApi();
    final cap = CapitalStore(api);

    await cap.ensureLoaded();
    expect(api.overviewCalls, 1);
    expect(api.cnCalls, 1);
    expect(cap.lastCapitalSyncAt, isNotNull);

    // Fresh (< 5 min): calling ensureLoaded again must skip network fetch.
    await cap.ensureLoaded();
    await Future<void>.delayed(Duration.zero);
    expect(api.overviewCalls, 1);
    expect(api.cnCalls, 1);

    // Stale (>= 5 min): calling ensureLoaded triggers silent refresh without loading spinner.
    cap.lastCapitalSyncAt = DateTime.now().subtract(const Duration(minutes: 6));
    await cap.ensureLoaded();
    await Future<void>.delayed(const Duration(milliseconds: 20));
    expect(cap.loading, isFalse);
    expect(api.overviewCalls, 2);
    expect(api.cnCalls, 2);
  });

  testWidgets('WinUIDetailPane AI drawer expands, restores, and persists dragged height', (tester) async {
    SharedPreferences.setMockInitialValues({});
    final store = IntelWorkspaceStore();
    final ev = _sampleEvent();
    store.liveEvents = [ev];
    store.selectedEvent = ev;

    final focus = FocusNode();
    addTearDown(focus.dispose);
    addTearDown(store.dispose);

    await tester.binding.setSurfaceSize(const Size(1200, 800));
    addTearDown(() => tester.binding.setSurfaceSize(null));

    await tester.pumpWidget(
      MaterialApp(
        theme: AppTheme.build(brightness: Brightness.light, desktopOverride: true),
        home: Scaffold(
          body: SizedBox(
            width: 900,
            height: 700,
            child: WinUIDetailPane(
              store: store,
              aiDrawerOpen: true,
              onAiDrawerChanged: (_) {},
              aiInputFocusNode: focus,
              onToggleBookmark: (_) {},
              onOpenSource: (_) {},
              onShowToast: (_, {actionLabel, onAction}) {},
            ),
          ),
        ),
      ),
    );
    await tester.pumpAndSettle();

    // Default height is 310.
    expect(store.aiDrawerHeight, 310.0);

    // Click expand button -> tooltip flips to restore.
    final expandBtn = find.byTooltip('放大对话视野');
    expect(expandBtn, findsOneWidget);
    await tester.tap(expandBtn);
    await tester.pumpAndSettle();
    expect(find.byTooltip('还原默认高度'), findsOneWidget);

    // Click restore button -> flips back.
    await tester.tap(find.byTooltip('还原默认高度'));
    await tester.pumpAndSettle();
    expect(find.byTooltip('放大对话视野'), findsOneWidget);

    // Drag the resize handle upward by 120px -> persists higher height (~430).
    final handle = find.byTooltip('拖动调节高度，双击展开/还原');
    expect(handle, findsOneWidget);
    await tester.drag(handle, const Offset(0, -120));
    await tester.pumpAndSettle();

    expect(store.aiDrawerHeight, greaterThan(400.0));
    final prefs = await SharedPreferences.getInstance();
    expect(prefs.getDouble('desktop_ai_drawer_height'), closeTo(store.aiDrawerHeight, 0.2));
  });

  test('CapitalStore.refreshQuantSilent guards re-entrancy and throttles slow extras', () async {
    final api = _FakeQuantPollingApi();
    final cap = CapitalStore(api);

    // 1) Re-entrancy guard: overlapping calls while in-flight must be dropped.
    api.overviewGate = Completer<void>();
    final first = cap.refreshQuantSilent();
    final overlapping = cap.refreshQuantSilent();
    await Future<void>.delayed(Duration.zero);
    expect(api.overviewCalls, 1);
    api.overviewGate!.complete();
    api.overviewGate = null;
    await Future.wait([first, overlapping]);

    expect(api.overviewCalls, 1);
    expect(api.platformCalls, 1);
    expect(api.signalsCalls, 1);
    expect(api.eodCalls, 1);
    expect(api.strategiesCalls, 1);
    expect(api.connectorsCalls, 1);
    expect(api.cryptoWeatherCalls, 1);
    expect(api.etfRotationCalls, 1);

    // 2) Second silent refresh within 2 minutes only polls overview + platform.
    await cap.refreshQuantSilent();
    expect(api.overviewCalls, 2);
    expect(api.platformCalls, 2);
    expect(api.signalsCalls, 1);
    expect(api.eodCalls, 1);
    expect(api.strategiesCalls, 1);
    expect(api.connectorsCalls, 1);
    expect(api.cryptoWeatherCalls, 1);
    expect(api.etfRotationCalls, 1);
  });
}
