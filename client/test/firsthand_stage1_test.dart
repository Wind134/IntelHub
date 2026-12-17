import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:intel_hub_client/core/app_theme.dart';
import 'package:intel_hub_client/core/models.dart';
import 'package:intel_hub_client/desktop/winui_feed_pane.dart';
import 'package:intel_hub_client/mobile/m3_live_page.dart';
import 'package:intel_hub_client/state/workspace_store.dart';

IntelEvent _mkEvent({
  int id = 1,
  String eventCode = 'EVT-20261217-001',
  String sourceName = '一手 · SEC 8-K',
  String category = 'finance',
  int score = 8,
  String zhTitle = 'NVIDIA 发布 8-K 重大公告',
}) {
  return IntelEvent(
    id: id,
    eventCode: eventCode,
    sourceName: sourceName,
    category: category,
    rawTitle: zhTitle,
    zhTitle: zhTitle,
    summary: '测试摘要内容。',
    impactAnalysis: '测试影响分析。',
    canonicalUrl: 'https://example.com/$id',
    entities: const ['NVIDIA'],
    quoteSnapshot: const {},
    score: score,
    tier: score >= 9 ? 'P1_CRITICAL' : 'P1_HIGH',
    isBookmarked: false,
    userNote: '',
    pushStatus: 'pending',
    verificationStatus: 'none',
    verificationNote: '',
    publishedAt: 1797500000 + id,
    createdAt: 1797500000 + id,
  );
}

void main() {
  group('Stage 1 Push Scope, Models & Firsthand Filter', () {
    test('NotificationPolicy parses and serializes push_source_scope', () {
      final def = NotificationPolicy.fromJson(const {});
      expect(def.pushSourceScope, equals('firsthand_plus_p1'));

      final fhOnly = NotificationPolicy.fromJson(const {'push_source_scope': 'firsthand_only'});
      expect(fhOnly.pushSourceScope, equals('firsthand_only'));
      expect(fhOnly.toJson()['push_source_scope'], equals('firsthand_only'));

      final all = NotificationPolicy.fromJson(const {'push_source_scope': 'all'});
      expect(all.pushSourceScope, equals('all'));
    });

    test('IntelWorkspaceStore.shouldFireLocalAlertForTest enforces pushSourceScope', () {
      final store = IntelWorkspaceStore();
      addTearDown(store.dispose);

      final fh8 = _mkEvent(id: 101, sourceName: '一手 · SEC 8-K', score: 8);
      final sec8 = _mkEvent(id: 102, sourceName: 'Reuters', score: 8);
      final sec9 = _mkEvent(id: 103, sourceName: 'Reuters', score: 9);

      store.serverPushSourceScope = 'firsthand_only';
      expect(store.shouldFireLocalAlertForTest(fh8), isTrue);
      expect(store.shouldFireLocalAlertForTest(sec8), isFalse);
      expect(store.shouldFireLocalAlertForTest(sec9), isFalse);

      store.serverPushSourceScope = 'firsthand_plus_p1';
      expect(store.shouldFireLocalAlertForTest(fh8), isTrue);
      expect(store.shouldFireLocalAlertForTest(sec8), isFalse);
      expect(store.shouldFireLocalAlertForTest(sec9), isTrue);

      store.serverPushSourceScope = 'all';
      expect(store.shouldFireLocalAlertForTest(fh8), isTrue);
      expect(store.shouldFireLocalAlertForTest(sec8), isTrue);
      expect(store.shouldFireLocalAlertForTest(sec9), isTrue);
    });

    test('StockWatchItem parsing & IntelEvent.isFirsthand new sources', () {
      final item = StockWatchItem.fromJson(const {
        'market': 'hk',
        'symbol': '00700',
        'name': '腾讯控股',
        'created_at': 1797500000,
      });
      expect(item.marketLabel, equals('港股'));
      expect(item.symbol, equals('00700'));

      expect(_mkEvent(eventCode: 'CAP-20261217-1', sourceName: '资金面').isFirsthand, isTrue);
      expect(_mkEvent(sourceName: 'finnhub:ws').isFirsthand, isTrue);
      expect(_mkEvent(sourceName: 'OKX 公告').isFirsthand, isTrue);
      expect(_mkEvent(sourceName: 'SEC Form 4 内幕').isFirsthand, isTrue);
      expect(_mkEvent(sourceName: '日本央行公告').isFirsthand, isTrue);
      expect(_mkEvent(sourceName: 'Reuters').isFirsthand, isFalse);

      expect(FirsthandFilterTab.values, contains(FirsthandFilterTab.crypto));
      expect(
        FirsthandFilterTab.crypto.matches(_mkEvent(sourceName: '一手 · OKX 公告')),
        isTrue,
      );

      expect(FirsthandFilterTab.macro.label, equals('宏观突发'));
      final cisaEv = _mkEvent(sourceName: 'cisa-kev', category: 'world');
      final cfEv = _mkEvent(sourceName: 'cloudflare-status', category: 'world');
      final hnWorldEv = _mkEvent(sourceName: '一手 · HN 极速热榜', category: 'world');
      final fedEv = _mkEvent(sourceName: '一手 · 美联储货币政策', category: 'finance');
      final polyEv = _mkEvent(sourceName: '一手 · Polymarket 赔率异动', category: 'world');

      expect(FirsthandFilterTab.macro.matches(cisaEv), isFalse);
      expect(FirsthandFilterTab.macro.matches(cfEv), isFalse);
      expect(FirsthandFilterTab.macro.matches(hnWorldEv), isFalse);
      expect(FirsthandFilterTab.tech.matches(cisaEv), isTrue);
      expect(FirsthandFilterTab.tech.matches(cfEv), isTrue);
      expect(FirsthandFilterTab.tech.matches(hnWorldEv), isTrue);
      expect(FirsthandFilterTab.macro.matches(fedEv), isTrue);
      expect(FirsthandFilterTab.macro.matches(polyEv), isTrue);
    });
  });

  group('Stage 1 Animated Mode Switcher Widgets', () {
    testWidgets('WinUIFeedPane switches cleanly between 全部实时 and 一手源 without overflow', (tester) async {
      tester.view.physicalSize = const Size(1200, 800);
      tester.view.devicePixelRatio = 1.0;
      addTearDown(tester.view.reset);

      final store = IntelWorkspaceStore();
      addTearDown(store.dispose);
      store.loadedFirsthandOnce = true;
      store.liveEvents = [_mkEvent(id: 1, sourceName: 'Reuters', zhTitle: '实时快讯')];
      store.firsthandEvents = [_mkEvent(id: 2, sourceName: '一手 · SEC 8-K', zhTitle: 'SEC 8-K 公告')];

      final scrollCtrl = ScrollController();
      addTearDown(scrollCtrl.dispose);

      await tester.pumpWidget(
        MaterialApp(
          theme: AppTheme.light(desktopOverride: true),
          home: Scaffold(
            body: SizedBox(
              width: 380,
              height: 800,
              child: ListenableBuilder(
                listenable: store,
                builder: (_, __) => WinUIFeedPane(
                  store: store,
                  scrollController: scrollCtrl,
                  onSelectEvent: (_) {},
                  onToggleBookmark: (_) {},
                  onOpenSource: (_) {},
                  onAskEvent: (_) {},
                  onShowToast: (_, {String? actionLabel, VoidCallback? onAction}) {},
                ),
              ),
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();

      expect(find.text('实时快讯'), findsOneWidget);
      expect(find.text('关注股票'), findsNothing);

      // Tap 一手源
      await tester.tap(find.text('一手源'));
      await tester.pumpAndSettle();

      expect(store.intelFeedMode, equals(IntelFeedMode.firsthand));
      expect(find.text('关注股票'), findsOneWidget);
      expect(find.text('SEC 8-K 公告'), findsOneWidget);

      // Tap back to 全部实时
      await tester.tap(find.text('全部实时'));
      await tester.pumpAndSettle();

      expect(store.intelFeedMode, equals(IntelFeedMode.all));
      expect(find.text('关注股票'), findsNothing);
      expect(tester.takeException(), isNull);
    });

    testWidgets('M3LivePage switches cleanly between 全部实时 and 一手源 without overflow', (tester) async {
      tester.view.physicalSize = const Size(390, 844);
      tester.view.devicePixelRatio = 1.0;
      addTearDown(tester.view.reset);

      final store = IntelWorkspaceStore();
      addTearDown(store.dispose);
      store.loadedFirsthandOnce = true;
      store.liveEvents = [_mkEvent(id: 1, sourceName: 'Reuters', zhTitle: '移动端实时快讯')];
      store.firsthandEvents = [_mkEvent(id: 2, sourceName: '一手 · OKX 公告', zhTitle: 'OKX 新币上线')];

      final scrollCtrl = ScrollController();
      addTearDown(scrollCtrl.dispose);

      await tester.pumpWidget(
        MaterialApp(
          theme: AppTheme.light(desktopOverride: false),
          home: Scaffold(
            body: ListenableBuilder(
              listenable: store,
              builder: (_, __) => M3LivePage(
                store: store,
                scrollController: scrollCtrl,
              ),
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();

      expect(find.text('移动端实时快讯'), findsOneWidget);
      expect(find.byIcon(Icons.candlestick_chart_outlined), findsNothing);

      // Switch to 一手源
      await tester.tap(find.text('一手源'));
      await tester.pumpAndSettle();

      expect(store.intelFeedMode, equals(IntelFeedMode.firsthand));
      expect(find.byIcon(Icons.candlestick_chart_outlined), findsOneWidget);
      expect(find.text('OKX 新币上线'), findsOneWidget);

      // Switch back to 全部实时
      await tester.tap(find.text('全部实时'));
      await tester.pumpAndSettle();

      expect(store.intelFeedMode, equals(IntelFeedMode.all));
      expect(find.byIcon(Icons.candlestick_chart_outlined), findsNothing);
      expect(tester.takeException(), isNull);
    });
  });
}
