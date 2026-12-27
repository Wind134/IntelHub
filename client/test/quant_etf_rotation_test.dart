import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:intel_hub_client/core/app_theme.dart';
import 'package:intel_hub_client/core/quant_models.dart';
import 'package:intel_hub_client/widgets/quant_etf_rotation_card.dart';

void main() {
  const samplePayload = QuantEtfRotationPayload(
    updatedAt: 1798329600,
    asOfDate: '2026-12-25',
    readyCount: 12,
    totalCount: 12,
    strategies: [
      QuantEtfStrategyPlan(
        id: 'etf_risk_parity_trend',
        name: '跨资产趋势风险平价',
        tagline: '按波动率均衡分散，破位自动转入国债避险',
        statusNote: '多类资产趋势向好，按波动率均衡分散配置',
        riskTone: 'calm',
        bondWeightPct: 12.1,
        allocations: [
          QuantEtfAllocationItem(
            symbol: 'CN:512890.SH',
            code: '512890.SH',
            name: '红利低波ETF',
            category: 'A股红利',
            targetWeightPct: 35.0,
            currentWeightPct: 30.0,
            price: 1.25,
            ret20dPct: 2.15,
            ret60dPct: 5.4,
            aboveMa60: true,
          ),
          QuantEtfAllocationItem(
            symbol: 'CN:513500.SH',
            code: '513500.SH',
            name: '标普500ETF',
            category: '美股指数',
            targetWeightPct: 34.2,
            currentWeightPct: 34.2,
            price: 2.61,
            ret20dPct: 3.1,
            ret60dPct: 8.2,
            aboveMa60: true,
          ),
          QuantEtfAllocationItem(
            symbol: 'CN:513100.SH',
            code: '513100.SH',
            name: '纳指100ETF',
            category: '美股指数',
            targetWeightPct: 18.7,
            currentWeightPct: 23.7,
            price: 2.25,
            ret20dPct: 4.5,
            ret60dPct: 11.1,
            aboveMa60: true,
          ),
          QuantEtfAllocationItem(
            symbol: 'CN:511090.SH',
            code: '511090.SH',
            name: '30年国债ETF',
            category: '国债避险',
            isBond: true,
            targetWeightPct: 12.1,
            currentWeightPct: 12.1,
            price: 124.45,
            ret20dPct: 0.8,
            ret60dPct: 1.9,
            aboveMa60: true,
          ),
        ],
        rebalanceDiffs: [
          QuantEtfRebalanceDiff(
            symbol: 'CN:512890.SH',
            name: '红利低波ETF',
            fromPct: 30.0,
            toPct: 35.0,
            deltaPct: 5.0,
            actionLabel: '增配',
          ),
          QuantEtfRebalanceDiff(
            symbol: 'CN:513100.SH',
            name: '纳指100ETF',
            fromPct: 23.7,
            toPct: 18.7,
            deltaPct: -5.0,
            actionLabel: '减配',
          ),
        ],
        paper: QuantEtfPaperTrack(
          initialCapital: 100000,
          currentValue: 102450,
          nav: 1.0245,
          totalRetPct: 2.45,
          maxDdPct: 1.32,
          startedDate: '2026-12-01',
          lastMarkDate: '2026-12-25',
          lastRebalDate: '2026-12-15',
          rebalCount: 2,
          tradingDaysSinceRebal: 7,
          nextRebalInDays: 3,
          rebalanceLog: [
            QuantEtfRebalanceLog(
              date: '2026-12-15',
              summary: '例行调仓：红利低波ETF 30% + 标普500ETF 34% + 纳指100ETF 24% + 30年国债ETF 12%',
              turnoverPct: 8.5,
              feePct: 0.005,
            ),
          ],
        ),
      ),
      QuantEtfStrategyPlan(
        id: 'etf_dual_mom_top2',
        name: '跨资产双动量精选 Top-2',
        tagline: '优选趋势最强的 2 只资产',
        statusNote: '精选当前最强的 2 只趋势资产持有',
        riskTone: 'calm',
        bondWeightPct: 0.0,
        allocations: [
          QuantEtfAllocationItem(
            symbol: 'CN:512890.SH',
            code: '512890.SH',
            name: '红利低波ETF',
            category: 'A股红利',
            targetWeightPct: 50.0,
            currentWeightPct: 50.0,
            price: 1.25,
            ret20dPct: 2.15,
            aboveMa60: true,
          ),
          QuantEtfAllocationItem(
            symbol: 'CN:513100.SH',
            code: '513100.SH',
            name: '纳指100ETF',
            category: '美股指数',
            targetWeightPct: 50.0,
            currentWeightPct: 50.0,
            price: 2.25,
            ret20dPct: 4.5,
            aboveMa60: true,
          ),
        ],
        paper: QuantEtfPaperTrack(
          initialCapital: 100000,
          currentValue: 103120,
          nav: 1.0312,
          totalRetPct: 3.12,
          maxDdPct: 2.1,
          startedDate: '2026-12-01',
          lastMarkDate: '2026-12-25',
          rebalCount: 2,
          nextRebalInDays: 3,
        ),
      ),
    ],
    assets: [
      QuantEtfAssetStatus(
        symbol: 'CN:513100.SH',
        code: '513100.SH',
        name: '纳指100ETF',
        category: '美股指数',
        price: 2.25,
        ret20dPct: 4.5,
        vol20dPct: 18.2,
        aboveMa60: true,
        score: 2.4,
      ),
      QuantEtfAssetStatus(
        symbol: 'CN:511090.SH',
        code: '511090.SH',
        name: '30年国债ETF',
        category: '国债避险',
        isBond: true,
        price: 124.45,
        ret20dPct: 0.8,
        vol20dPct: 4.1,
        aboveMa60: true,
        score: 0.9,
      ),
    ],
  );

  const bannedJargon = <String>[
    '侧车',
    'Sidecar',
    '影子账本',
    'SHADOW',
    '风控护栏',
    '通道配置',
    '门控',
    '审计链',
    'Kill-Switch',
    'Dry-Run',
    'HA-SafeMode',
    '拟买提案',
    '交易意图',
    'TTL',
    '多周期共振扫描',
    'Forward',
    '零 Token',
  ];

  test('QuantEtfRotationPayload deserializes snake_case JSON accurately', () {
    final parsed = QuantEtfRotationPayload.fromJson({
      'updated_at': 1798329600,
      'as_of_date': '2026-12-25',
      'ready_count': 12,
      'total_count': 12,
      'strategies': [
        {
          'id': 'etf_risk_parity_trend',
          'name': '跨资产趋势风险平价',
          'risk_tone': 'mixed',
          'bond_weight_pct': 50.0,
          'allocations': [
            {
              'symbol': 'CN:511090.SH',
              'name': '30年国债ETF',
              'is_bond': true,
              'target_weight_pct': 50.0,
              'ret_20d_pct': 0.8,
              'above_ma60': true,
            },
          ],
          'rebalance_diffs': [
            {
              'symbol': 'CN:511090.SH',
              'name': '30年国债ETF',
              'from_pct': 0,
              'to_pct': 50,
              'delta_pct': 50,
              'action_label': '新买入',
            },
          ],
          'paper': {
            'initial_capital': 100000,
            'current_value': 101234.5,
            'nav': 1.01235,
            'total_ret_pct': 1.24,
            'max_dd_pct': 0.5,
            'started_date': '2026-12-01',
            'rebal_count': 1,
            'next_rebal_in_days': 9,
            'history': [
              {'date': '2026-12-01', 'nav': 0.9997, 'ret_pct': -0.03},
            ],
            'rebalance_log': [
              {'date': '2026-12-01', 'summary': '初始化模拟配置', 'turnover_pct': 100.0, 'fee_pct': 0.03},
            ],
          },
        },
      ],
      'assets': [
        {
          'symbol': 'CN:513100.SH',
          'name': '纳指100ETF',
          'ret_20d_pct': 4.2,
          'vol_20d_pct': 16.5,
          'above_ma60': true,
        },
      ],
    });
    expect(parsed.readyCount, 12);
    expect(parsed.strategies.single.paper.currentValue, 101234.5);
    expect(parsed.strategies.single.rebalanceDiffs.single.actionLabel, '新买入');
    expect(parsed.assets.single.name, '纳指100ETF');
  });

  testWidgets('QuantEtfRotationCard renders on desktop without banned jargon and handles interactions',
      (tester) async {
    String? selectedStrategy;
    String? selectedSymbol;
    String? syncedStrategy;
    var refreshed = false;

    await tester.binding.setSurfaceSize(const Size(1280, 900));
    addTearDown(() => tester.binding.setSurfaceSize(null));

    await tester.pumpWidget(
      MaterialApp(
        theme: AppTheme.light(),
        home: Scaffold(
          body: SingleChildScrollView(
            padding: const EdgeInsets.all(16),
            child: QuantEtfRotationCard(
              payload: samplePayload,
              selectedStrategyId: 'etf_risk_parity_trend',
              isDesktop: true,
              loading: false,
              rebalancing: false,
              selectedSymbol: 'CN:512890.SH',
              onSelectStrategy: (id) => selectedStrategy = id,
              onSelectSymbol: (s) => selectedSymbol = s,
              onRefresh: () => refreshed = true,
              onSyncPaper: (id) => syncedStrategy = id,
            ),
          ),
        ),
      ),
    );
    await tester.pumpAndSettle();

    expect(find.text('跨资产 ETF 配置跟踪'), findsOneWidget);
    expect(find.text('¥102,450'), findsOneWidget);
    expect(find.text('红利低波ETF'), findsOneWidget);
    expect(find.text('35.0%'), findsOneWidget);
    for (final word in bannedJargon) {
      expect(find.textContaining(word), findsNothing, reason: 'UI must not expose jargon "$word"');
    }

    await tester.tap(find.text('双动量精选'));
    await tester.pumpAndSettle();
    expect(selectedStrategy, 'etf_dual_mom_top2');

    await tester.tap(find.text('标普500ETF'));
    await tester.pumpAndSettle();
    expect(selectedSymbol, 'CN:513500.SH');

    await tester.tap(find.text('立即同步模拟持仓'));
    await tester.pumpAndSettle();
    expect(syncedStrategy, 'etf_risk_parity_trend');

    await tester.tap(find.text('刷新'));
    await tester.pumpAndSettle();
    expect(refreshed, isTrue);

    await tester.tap(find.text('查看 12 只 ETF 走势强弱'));
    await tester.pumpAndSettle();
    expect(find.text('美股指数 · 波动 18.2%'), findsOneWidget);

    await tester.tap(find.text('查看模拟调仓记录（1）'));
    await tester.pumpAndSettle();
    expect(find.textContaining('例行调仓'), findsOneWidget);
  });

  testWidgets('QuantEtfRotationCard renders cleanly on narrow 360dp mobile without overflow',
      (tester) async {
    await tester.binding.setSurfaceSize(const Size(360, 780));
    addTearDown(() => tester.binding.setSurfaceSize(null));

    await tester.pumpWidget(
      MaterialApp(
        theme: AppTheme.dark(),
        home: Scaffold(
          body: SingleChildScrollView(
            padding: const EdgeInsets.all(14),
            child: QuantEtfRotationCard(
              payload: samplePayload,
              selectedStrategyId: 'etf_risk_parity_trend',
              isDesktop: false,
              loading: false,
              rebalancing: false,
              selectedSymbol: '',
              onSelectStrategy: (_) {},
              onSelectSymbol: (_) {},
              onRefresh: () {},
              onSyncPaper: (_) {},
            ),
          ),
        ),
      ),
    );
    await tester.pumpAndSettle();

    expect(tester.takeException(), isNull);
    expect(find.text('跨资产 ETF 配置跟踪'), findsOneWidget);
    expect(find.text('立即同步模拟持仓'), findsOneWidget);
  });
}
