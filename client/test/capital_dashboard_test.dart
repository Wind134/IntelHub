import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:intel_hub_client/core/app_theme.dart';
import 'package:intel_hub_client/core/capital_models.dart';
import 'package:intel_hub_client/core/models.dart';
import 'package:intel_hub_client/core/quant_models.dart';
import 'package:intel_hub_client/state/capital_store.dart';
import 'package:intel_hub_client/state/workspace_store.dart';
import 'package:intel_hub_client/views/capital_view.dart';
import 'package:intel_hub_client/widgets/capital_charts.dart';

void main() {
  group('CapitalModels JSON parsing & null-slice safety', () {
    test('parses CapitalOverview, CNETFsPayload, HKSouthboundPayload, USOverviewPayload', () {
      final ov = CapitalOverview.fromJson({
        'statuses': [
          {
            'market': 'cn_etf',
            'status': 'ok',
            'last_sync_at': 1797250000,
            'data_as_of': '2026-12-16',
            'item_count': 26,
          },
        ],
        'progress': {
          'cn': {'market': 'cn', 'running': true, 'stage': '拉取深交所份额', 'current': 5, 'total': 26, 'percent': 19},
        },
        'tushare_enabled': true,
        'kpi': {
          'cn_gov_total_rmb_yi': 8234.5,
          'cn_flow_1d_rmb_yi': 42.8,
          'cn_surge_count': 3,
          'cn_etf_count': 26,
          'us_inst_count': 16,
          'us_total_aum_usd': 1230000000000.0,
          'hk_latest_date': '2026-12-15',
          'hk_top50_flow_hkd': 65.4,
        },
      });
      expect(ov.anySyncRunning, isTrue);
      expect(ov.activeProgress?.percent, equals(19));
      expect(ov.kpi.cnEtfCount, equals(26));
      expect(ov.kpi.usInstCount, equals(16));

      final cn = CNETFsPayload.fromJson({
        'items': [
          {
            'code': '510300',
            'name': '沪深300ETF华泰柏瑞',
            'category': '沪深300',
            'exchange': 'SH',
            'total_aum_yi': 3200.5,
            'flow_1d_yi': 18.2,
            'gov_ratio_pct': 61.4,
            'gov_holders': null,
          },
        ],
        'trend': [
          {'trade_date': '2026-12-16', 'daily_flow_yi': 18.2, 'cumulative_yi': 18.2},
        ],
      });
      expect(cn.items.length, equals(1));
      expect(cn.items.first.govHolders, isEmpty);
      expect(cn.trend.first.dailyFlowYi, equals(18.2));

      final hk = HKSouthboundPayload.fromJson({
        'settlement_date': '2026-12-16',
        'trade_date': '2026-12-14',
        'items': [
          {'code': '00700', 'name': '腾讯控股', 'net_flow_hkd_yi': 12.6, 'hold_ratio_pct': 10.2},
        ],
        'ccass_watchlist': null,
      });
      expect(hk.items.first.code, equals('00700'));
      expect(hk.ccassWatchlist, isEmpty);

      final us = USOverviewPayload.fromJson({
        'institutions': [
          {'cik': '0001067983', 'institution_name': 'Berkshire Hathaway', 'total_value_usd': 280e9},
        ],
        'consensus': [
          {'ticker': 'AAPL', 'holder_count': 12, 'add_count': 4, 'reduce_count': 2, 'total_filing_usd': 95e9},
        ],
      });
      expect(us.institutions.first.cik, equals('0001067983'));
      expect(us.consensus.first.ticker, equals('AAPL'));

      final crypto = CryptoOverviewPayload.fromJson({
        'currency': 'USD',
        'as_of': '2026-12-17 22:00',
        'stablecoins': {
          'total_mcap_usd': 170e9,
          'change_1d_usd': 5e8,
          'top_stablecoins': [
            {'symbol': 'USDT', 'name': 'Tether', 'circulating_usd_m': 140000.0, 'share_pct': 82.3},
          ],
        },
        'items': [
          {'symbol': 'BTC', 'spot_price_usd': 45300.0, 'total_oi_usd': 3237e6, 'signal_tag': 'taker_inflow'},
        ],
      });
      expect(crypto.items.first.signalLabel, equals('主动买盘净流入'));
      expect(crypto.stablecoins.topStablecoins.first.symbol, equals('USDT'));

      final quant = QuantOverviewPayload.fromJson({
        'sidecar_configured': false,
        'sidecar_connected': false,
        'sidecar_state': 'offline',
        'policy': {'dry_run_only': true, 'max_open_trades': 3, 'active_strategy': 'MultiTimeframeTrendBreakout'},
        'signals': [
          {'symbol': 'BTC', 'action': 'long_bias', 'strength_score': 8, 'price_usd': 45300.0},
        ],
        'strategies': [
          {'id': 'MultiTimeframeTrendBreakout', 'name': '多周期趋势突破', 'timeframe': '1h'},
        ],
      });
      expect(quant.policy.dryRunOnly, isTrue);
      expect(quant.signals.first.actionLabel, equals('资金共振做多'));
    });

    test('formats native RMB, HKD, USD, and shares cleanly', () {
      expect(fmtRMBYi(12.345, signed: true), equals('+¥12.35亿'));
      expect(fmtRMBYi(-0.25, signed: true), equals('-¥2500万'));
      expect(fmtHKDYi(3.5, signed: true), equals('+HK\$3.50亿'));
      expect(fmtUSD(2.5e9), equals('\$2.50B'));
      expect(fmtUSD(-4.2e6, signed: true), equals('-\$4.20M'));
      expect(fmtCryptoPrice(45300.25), equals('\$45300.3'));
      expect(fmtCryptoPrice(0.4512), equals('\$0.4512'));
      expect(fmtSharesCN(1.25e8), equals('1.25亿份'));
      expect(fmtSharesStock(3.4e4), equals('3.4万股'));
    });
  });

  group('Native Capital Charts & 5-Tab IntelFeedMode', () {
    testWidgets('CapitalBarLineChart & CapitalCohortRatioBar render cleanly for 0, 1, and N points',
        (tester) async {
      await tester.pumpWidget(
        MaterialApp(
          theme: AppTheme.light(desktopOverride: true),
          home: Scaffold(
            body: SingleChildScrollView(
              child: Column(
                children: const [
                  CapitalBarLineChart(
                    points: [],
                    valueFormatter: fmtRMBYi,
                  ),
                  CapitalBarLineChart(
                    points: [CapitalChartPoint(label: '12-16', barValue: 12.3, lineValue: 12.3)],
                    valueFormatter: fmtRMBYi,
                  ),
                  CapitalBarLineChart(
                    points: [
                      CapitalChartPoint(label: '12-14', barValue: 8.1, lineValue: 8.1),
                      CapitalChartPoint(label: '12-15', barValue: -3.2, lineValue: 4.9),
                      CapitalChartPoint(label: '12-16', barValue: 14.0, lineValue: 18.9),
                    ],
                    valueFormatter: fmtRMBYi,
                  ),
                  CapitalCohortRatioBar(
                    snapshot: HKCCASSSnapshot(
                      code: '00700',
                      settlementDate: '2026-12-16',
                      tradeDate: '2026-12-14',
                      totalCcassShares: 1000,
                      southboundShares: 300,
                      foreignShares: 400,
                      cnInstShares: 150,
                      internetShares: 150,
                      southboundFlowYi: 5.2,
                      foreignCleanFlowYi: -2.1,
                      foreignRawFlowYi: -2.1,
                      cnInstFlowYi: 0.4,
                      internetFlowYi: -0.3,
                      anomalyFlag: '',
                      anomalyNote: '',
                      sourceUrl: '',
                    ),
                  ),
                ],
              ),
            ),
          ),
        ),
      );
      expect(find.text('暂无足够历史交易日曲线'), findsOneWidget);
      expect(find.textContaining('南向港股通 30.0%'), findsOneWidget);
    });

    test('IntelFeedMode switches between all and firsthand and clears mode-specific unread dots', () {
      final store = IntelWorkspaceStore();
      addTearDown(store.dispose);

      expect(store.navIndex, equals(0));
      expect(store.intelFeedMode, equals(IntelFeedMode.all));
      expect(store.capital.activeTab, equals(CapitalMarketTab.cn));

      store.ingestLiveEvent(const IntelEvent(
        id: 501,
        eventCode: 'EVT-20261216-501',
        sourceName: '一手 · 美联储货币政策',
        category: 'finance',
        rawTitle: 'FOMC Statement',
        zhTitle: '美联储公布利率决议',
        summary: '维持基准利率不变',
        impactAnalysis: '符合预期',
        canonicalUrl: 'https://www.federalreserve.gov',
        entities: ['FED'],
        quoteSnapshot: {},
        score: 9,
        tier: 'P1_CRITICAL',
        isBookmarked: false,
        userNote: '',
        pushStatus: 'pushed',
        verificationStatus: 'none',
        verificationNote: '',
        publishedAt: 1797250000,
        createdAt: 1797250000,
      ));
      expect(store.unreadFirsthandNavDot, isTrue);

      store.setIntelFeedMode(IntelFeedMode.firsthand);
      expect(store.intelFeedMode, equals(IntelFeedMode.firsthand));
      expect(store.unreadFirsthandNavDot, isFalse);

      // Tab index 1 now maps to Capital Flow without triggering firsthand loading
      store.setNavIndex(1);
      expect(store.navIndex, equals(1));
    });
  });

  group('CapitalView Desktop & Narrow Mobile Layout', () {
    IntelWorkspaceStore makeSeededStore() {
      final store = IntelWorkspaceStore();
      final cap = store.capital;
      cap.loadedOnce = true;
      cap.overview = CapitalOverview.fromJson({
        'statuses': [
          {
            'market': 'cn_etf',
            'status': 'ok',
            'last_sync_at': 1797250000,
            'data_as_of': '2026-12-16',
            'item_count': 26,
          },
        ],
        'progress': const {},
        'tushare_enabled': true,
        'kpi': {
          'cn_gov_total_rmb_yi': 8234.5,
          'cn_flow_1d_rmb_yi': 42.8,
          'cn_surge_count': 3,
          'cn_etf_count': 26,
          'us_inst_count': 16,
          'us_total_aum_usd': 1230000000000.0,
          'hk_latest_date': '2026-12-15',
          'hk_top50_flow_hkd': 65.4,
        },
      });
      cap.cnData = CNETFsPayload.fromJson({
        'items': [
          {
            'code': '510300',
            'name': '沪深300ETF华泰柏瑞',
            'category': '沪深300',
            'exchange': 'SH',
            'latest_date': '2026-12-16',
            'total_aum_yi': 3200.5,
            'flow_1d_yi': 18.2,
            'flow_5d_yi': 54.0,
            'flow_20d_yi': 112.0,
            'gov_ratio_pct': 61.4,
            'vol_ratio_20': 1.4,
            'gov_holders': [
              {'holder_name': '中央汇金投资', 'hold_shares': 35000000000.0, 'hold_ratio': 42.5, 'report_date': '2026-06-30'},
            ],
          },
        ],
        'trend': [
          {'trade_date': '2026-12-15', 'daily_flow_yi': 11.4, 'cumulative_yi': 11.4},
          {'trade_date': '2026-12-16', 'daily_flow_yi': 18.2, 'cumulative_yi': 29.6},
        ],
      });
      cap.hkData = HKSouthboundPayload.fromJson({
        'settlement_date': '2026-12-16',
        'trade_date': '2026-12-14',
        'items': [
          {'code': '00700', 'name': '腾讯控股', 'net_flow_hkd_yi': 12.6, 'hold_ratio_pct': 10.2},
        ],
        'ccass_watchlist': [
          {
            'code': '00700',
            'settlement_date': '2026-12-16',
            'trade_date': '2026-12-14',
            'total_ccass_shares': 9.2e9,
            'southbound_shares': 1.1e9,
            'foreign_shares': 4.5e9,
            'cn_inst_shares': 8.2e8,
            'internet_shares': 6.4e8,
            'southbound_flow_yi': 5.2,
            'foreign_clean_flow_yi': -2.1,
            'foreign_raw_flow_yi': -2.1,
            'cn_inst_flow_yi': 0.4,
            'internet_flow_yi': -0.3,
            'anomaly_flag': 'foreign_divergence',
            'anomaly_note': '南向买入且外资托管减仓',
            'source_url': 'https://www3.hkexnews.hk',
          },
        ],
      });
      cap.usData = USOverviewPayload.fromJson({
        'institutions': [
          {
            'cik': '0001067983',
            'institution_name': 'Berkshire Hathaway Inc',
            'category': 'value',
            'report_date': '2026-09-30',
            'filing_date': '2026-11-14',
            'total_value_usd': 280e9,
            'position_count': 41,
            'source_url': 'https://www.sec.gov',
          },
        ],
        'consensus': [
          {
            'ticker': 'NVDA',
            'cusip': '67066G104',
            'issuer_name': 'NVIDIA Corp',
            'report_date': '2026-09-30',
            'holder_count': 12,
            'add_count': 6,
            'reduce_count': 2,
            'new_count': 2,
            'total_filing_usd': 89.5e9,
            'aggregate_flow_usd': 4.2e9,
          },
        ],
      });
      cap.cryptoData = CryptoOverviewPayload.fromJson({
        'currency': 'USD',
        'as_of': '2026-12-17 22:00',
        'stablecoins': {
          'total_mcap_usd': 170e9,
          'change_1d_usd': 5e8,
          'change_7d_usd': 2e9,
          'change_30d_usd': 5e9,
          'top_stablecoins': [
            {
              'symbol': 'USDT',
              'name': 'Tether',
              'circulating_usd_m': 140000.0,
              'change_1d_usd_m': 450.0,
              'change_7d_usd_m': 1600.0,
              'share_pct': 82.3,
            },
          ],
        },
        'items': [
          {
            'symbol': 'BTC',
            'name': 'Bitcoin (BTC)',
            'category': '核心主流',
            'spot_price_usd': 45300.0,
            'change_24h_pct': 2.95,
            'spot_vol_24h_usd': 980e6,
            'binance_price_usd': 45310.0,
            'binance_vol_24h_usd': 1519e6,
            'okx_oi_usd': 1437e6,
            'okx_funding_rate': 0.0002,
            'okx_funding_annual': 21.9,
            'okx_long_short_ratio': 1.48,
            'okx_taker_buy_usd': 65e6,
            'okx_taker_sell_usd': 40e6,
            'okx_taker_net_usd': 25e6,
            'hl_oi_usd': 1800e6,
            'hl_funding_annual': 8.76,
            'total_oi_usd': 3237e6,
            'signal_tag': 'taker_inflow',
            'updated_at': 1797518000,
          },
        ],
        'trend': [
          {
            'bucket_time': '2026-12-17 21:00',
            'symbol': 'ALL',
            'spot_price_usd': 45100.0,
            'total_oi_usd': 3100e6,
            'okx_funding_annual': 18.5,
            'okx_taker_net_usd': 18e6,
          },
          {
            'bucket_time': '2026-12-17 22:00',
            'symbol': 'ALL',
            'spot_price_usd': 45300.0,
            'total_oi_usd': 3237e6,
            'okx_funding_annual': 21.9,
            'okx_taker_net_usd': 25e6,
          },
        ],
      });
      cap.selectedCryptoSymbol = 'BTC';
      cap.cryptoDetail = CryptoSymbolDetailPayload(
        item: cap.cryptoData!.items.first,
        history: cap.cryptoData!.trend,
      );
      cap.quantData = QuantOverviewPayload.fromJson({
        'sidecar_configured': true,
        'sidecar_connected': true,
        'sidecar_state': 'running',
        'strategy_running': 'MultiTimeframeTrendBreakout',
        'timeframe': '1h',
        'last_heartbeat': '23:44:27',
        'whitelist': ['BTC/USDT:USDT', 'ETH/USDT:USDT'],
        'recent_trades': [
          {
            'trade_id': 3,
            'pair': 'ETH/USDT:USDT',
            'side': 'LONG',
            'open_rate': 1400.0,
            'close_rate': 1445.0,
            'stake_usd': 300.0,
            'profit_ratio': 0.032,
            'profit_usd': 9.6,
            'close_date': '2026-12-17 14:00:00',
            'exit_reason': 'trailing_stop_loss',
          },
        ],
        'recent_logs': [
          {
            'time': '23:44:27',
            'level': 'INFO',
            'logger': 'freqtrade.worker',
            'message': "Bot heartbeat. PID=618184, version='2026.11', state='RUNNING'",
          },
        ],
        'policy': {
          'dry_run_only': true,
          'kill_switch_active': false,
          'max_open_trades': 3,
          'max_stake_usd': 500.0,
          'max_daily_loss_pct': 3.0,
          'max_drawdown_pct': 10.0,
          'active_strategy': 'MultiTimeframeTrendBreakout',
          'exchange': 'okx',
        },
        'profit': {
          'total_closed_usd': 124.5,
          'total_closed_pct': 1.85,
          'trade_count': 10,
          'win_count': 7,
          'loss_count': 3,
          'win_rate_pct': 70.0,
        },
        'signals': [
          {
            'symbol': 'BTC',
            'action': 'long_bias',
            'strength_score': 8,
            'price_usd': 45300.0,
            'funding_annual': 12.0,
            'taker_net_usd': 28e6,
            'total_oi_usd': 3.5e9,
            'rationale': '1H 主动净买入 \$28.0M 且年化费率未过热',
          },
        ],
        'strategies': [
          {
            'id': 'MultiTimeframeTrendBreakout',
            'name': '多周期趋势突破 (EMA + ADX)',
            'source_repo': 'iterativv/NostalgiaForInfinity',
            'repo_url': 'https://github.com/iterativv/NostalgiaForInfinity',
            'timeframe': '1h',
            'style': '趋势跟踪',
            'risk_level': '中等 (-5% 硬止损)',
            'description': 'EMA + ADX + Donchian 突破策略',
          },
        ],
      });
      cap.watchlist = [
        CapitalWatchItem.fromJson({
          'id': 1,
          'market': 'hk_stock',
          'code': '00700',
          'name': '腾讯控股',
          'category': '南向核心权重',
          'exchange': 'HK',
          'enabled': true,
        }),
      ];
      return store;
    }

    testWidgets('CapitalView renders all 4 market tabs cleanly on Desktop (1280x800)', (tester) async {
      final store = makeSeededStore();
      addTearDown(store.dispose);

      await tester.binding.setSurfaceSize(const Size(1280, 800));
      addTearDown(() => tester.binding.setSurfaceSize(null));

      await tester.pumpWidget(
        MaterialApp(
          theme: AppTheme.light(desktopOverride: true),
          home: Scaffold(
            body: CapitalView(
              store: store,
              capital: store.capital,
              isDesktop: true,
              onShowToast: (_, {actionLabel, onAction}) {},
            ),
          ),
        ),
      );
      await tester.pump();
      expect(find.textContaining('510300'), findsWidgets);
      expect(tester.takeException(), isNull);

      for (final tab in [
        CapitalMarketTab.hk,
        CapitalMarketTab.us,
        CapitalMarketTab.crypto,
        CapitalMarketTab.quant,
        CapitalMarketTab.watchlist,
      ]) {
        await store.capital.setTab(tab);
        await tester.pump();
        if (tab == CapitalMarketTab.crypto) {
          expect(find.textContaining('BTC'), findsWidgets);
          expect(find.textContaining('USDT'), findsWidgets);
        }
        if (tab == CapitalMarketTab.quant) {
          expect(find.textContaining('Paper'), findsWidgets);
          expect(find.textContaining('MultiTimeframeTrendBreakout'), findsWidgets);
        }
        expect(tester.takeException(), isNull);
      }
    });

    testWidgets('CapitalView renders all 6 market tabs cleanly on narrow Mobile (360x780)', (tester) async {
      final store = makeSeededStore();
      addTearDown(store.dispose);

      await tester.binding.setSurfaceSize(const Size(360, 780));
      addTearDown(() => tester.binding.setSurfaceSize(null));

      await tester.pumpWidget(
        MaterialApp(
          theme: AppTheme.light(desktopOverride: false),
          home: Scaffold(
            body: CapitalView(
              store: store,
              capital: store.capital,
              isDesktop: false,
              onShowToast: (_, {actionLabel, onAction}) {},
            ),
          ),
        ),
      );
      await tester.pump();
      expect(find.textContaining('沪深300ETF'), findsWidgets);
      expect(tester.takeException(), isNull);

      for (final tab in [
        CapitalMarketTab.hk,
        CapitalMarketTab.us,
        CapitalMarketTab.crypto,
        CapitalMarketTab.quant,
        CapitalMarketTab.watchlist,
      ]) {
        await store.capital.setTab(tab);
        await tester.pump();
        if (tab == CapitalMarketTab.crypto) {
          expect(find.textContaining('BTC'), findsWidgets);
        }
        if (tab == CapitalMarketTab.quant) {
          expect(find.textContaining('Paper'), findsWidgets);
        }
        expect(tester.takeException(), isNull);
      }
    });

    testWidgets('Desktop sync button opens unified WinUI picker and watchlist opens Fluent ContentDialog',
        (tester) async {
      final store = makeSeededStore();
      addTearDown(store.dispose);

      await tester.binding.setSurfaceSize(const Size(1280, 800));
      addTearDown(() => tester.binding.setSurfaceSize(null));

      await tester.pumpWidget(
        MaterialApp(
          theme: AppTheme.light(desktopOverride: true),
          home: Scaffold(
            body: CapitalView(
              store: store,
              capital: store.capital,
              isDesktop: true,
              onShowToast: (_, {actionLabel, onAction}) {},
            ),
          ),
        ),
      );
      await tester.pump();

      await tester.tap(find.text('同步'));
      await tester.pumpAndSettle();
      expect(find.text('同步三地官方资金数据'), findsOneWidget);
      expect(find.text('同步 A 股 ETF (官方份额/申赎)'), findsOneWidget);

      await tester.tap(find.byIcon(Icons.close_rounded));
      await tester.pumpAndSettle();

      await store.capital.setTab(CapitalMarketTab.watchlist);
      await tester.pump();
      await tester.tap(find.text('新增标的'));
      await tester.pumpAndSettle();
      expect(find.text('新增三地资金监控标的'), findsOneWidget);
      expect(find.text('所属市场'), findsOneWidget);
      expect(tester.takeException(), isNull);
    });

    testWidgets('Mobile sync button opens Material 3 option picker sheet', (tester) async {
      final store = makeSeededStore();
      addTearDown(store.dispose);

      await tester.binding.setSurfaceSize(const Size(360, 780));
      addTearDown(() => tester.binding.setSurfaceSize(null));

      await tester.pumpWidget(
        MaterialApp(
          theme: AppTheme.light(desktopOverride: false),
          home: Scaffold(
            body: CapitalView(
              store: store,
              capital: store.capital,
              isDesktop: false,
              onShowToast: (_, {actionLabel, onAction}) {},
            ),
          ),
        ),
      );
      await tester.pump();

      await tester.tap(find.text('同步'));
      await tester.pumpAndSettle();
      expect(find.text('同步三地官方资金数据'), findsOneWidget);
      expect(find.text('三地全量官方同步'), findsOneWidget);
      expect(tester.takeException(), isNull);
    });
  });
}
