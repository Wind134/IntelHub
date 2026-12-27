import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:intel_hub_client/core/app_theme.dart';
import 'package:intel_hub_client/core/quant_models.dart';
import 'package:intel_hub_client/widgets/quant_crypto_weather_card.dart';

void main() {
  const samplePayload = QuantCryptoWeatherPayload(
    updatedAt: 1798329600,
    fngAvailable: true,
    fngValue: 28,
    fngLabel: '恐慌',
    fngChange5D: -6,
    fngStatusNote: '市场处于恐慌区间，可留意企稳后的回调机会',
    items: [
      QuantCryptoWeatherItem(
        symbol: 'CRYPTO:BTC/USDT',
        displayName: 'BTC',
        price: 89420.5,
        change4HPct: 1.42,
        state: 'TREND_UP',
        stateLabel: '平稳上涨',
        stateProbPct: 74.2,
        nextRiskProbPct: 14.8,
        buyAllowed: true,
        actionTip: '趋势平稳向上，可结合回踩支撑位顺势关注',
        source: 'binance_4h',
      ),
      QuantCryptoWeatherItem(
        symbol: 'CRYPTO:ETH/USDT',
        displayName: 'ETH',
        price: 3120.0,
        change4HPct: -2.15,
        state: 'HIGH_RISK',
        stateLabel: '高波动风险',
        stateProbPct: 81.0,
        nextRiskProbPct: 62.5,
        buyAllowed: false,
        actionTip: '检测到币种负面风险消息，建议暂时观望，暂不新开仓',
        newsWarning: 'Ledger旧版漏洞危及ETH资金安全',
        source: 'binance_4h',
      ),
      QuantCryptoWeatherItem(
        symbol: 'CRYPTO:SOL/USDT',
        displayName: 'SOL',
        price: 185.3,
        change4HPct: 0.25,
        state: 'CHOP_RANGE',
        stateLabel: '横盘震荡',
        stateProbPct: 63.0,
        nextRiskProbPct: 24.0,
        buyAllowed: true,
        actionTip: '处于横盘震荡区间，建议轻仓耐心等待回踩机会',
        source: 'okx_4h',
      ),
    ],
  );

  test('QuantCryptoWeatherPayload deserializes snake_case JSON accurately', () {
    final parsed = QuantCryptoWeatherPayload.fromJson({
      'updated_at': 1798329600,
      'fng_available': true,
      'fng_value': 24,
      'fng_label': '极度恐慌',
      'fng_change_5d': -19,
      'fng_status_note': '近 5 日情绪急跌，先以防守观察为主',
      'items': [
        {
          'symbol': 'CRYPTO:BTC/USDT',
          'display_name': 'BTC',
          'price': 88000,
          'change_4h_pct': -1.25,
          'state': 'HIGH_RISK',
          'state_label': '高波动风险',
          'state_prob_pct': 79.4,
          'next_risk_prob_pct': 58.1,
          'buy_allowed': false,
          'action_tip': '当前波动风险偏高，暂不建议追买，以防守保护本金为主',
          'news_warning': '某钱包漏洞预警',
          'bar_close_time_ms': 1798329599000,
          'source': 'binance_4h',
        },
      ],
    });
    expect(parsed.fngAvailable, isTrue);
    expect(parsed.fngValue, 24);
    expect(parsed.fngChange5D, -19);
    expect(parsed.items.single.symbol, 'CRYPTO:BTC/USDT');
    expect(parsed.items.single.newsWarning, '某钱包漏洞预警');
    expect(parsed.items.single.buyAllowed, isFalse);
  });

  testWidgets('QuantCryptoWeatherCard renders cleanly on desktop without banned jargon', (tester) async {
    String? selected;
    var refreshed = false;

    await tester.binding.setSurfaceSize(const Size(1280, 800));
    addTearDown(() => tester.binding.setSurfaceSize(null));

    await tester.pumpWidget(
      MaterialApp(
        theme: AppTheme.light(),
        home: Scaffold(
          body: SingleChildScrollView(
            padding: const EdgeInsets.all(16),
            child: QuantCryptoWeatherCard(
              payload: samplePayload,
              isDesktop: true,
              loading: false,
              selectedSymbol: 'CRYPTO:BTC/USDT',
              onSelectSymbol: (s) => selected = s,
              onRefresh: () => refreshed = true,
            ),
          ),
        ),
      ),
    );
    await tester.pumpAndSettle();

    expect(find.text('加密市场状态晴雨表（4 小时）'), findsOneWidget);
    expect(find.text('全网情绪 28 · 恐慌'), findsOneWidget);
    expect(find.textContaining('币种风险快讯：Ledger旧版漏洞危及ETH资金安全'), findsOneWidget);

    final allText = tester
        .widgetList<Text>(find.byType(Text))
        .map((w) => w.data ?? '')
        .join('\n');
    for (final banned in const [
      'HMM',
      'Baum-Welch',
      'Viterbi',
      'Sidecar',
      '独立侧车',
      '影子账本',
      '风控护栏',
      '马尔可夫',
    ]) {
      expect(allText.contains(banned), isFalse, reason: 'Found banned jargon: $banned');
    }

    await tester.tap(find.text('SOL'));
    await tester.pumpAndSettle();
    expect(selected, 'CRYPTO:SOL/USDT');

    await tester.tap(find.text('刷新'));
    await tester.pumpAndSettle();
    expect(refreshed, isTrue);
  });

  testWidgets('QuantCryptoWeatherCard renders without overflow on 360dp mobile', (tester) async {
    await tester.binding.setSurfaceSize(const Size(360, 780));
    addTearDown(() => tester.binding.setSurfaceSize(null));

    await tester.pumpWidget(
      MaterialApp(
        theme: AppTheme.light(),
        home: Scaffold(
          body: SingleChildScrollView(
            padding: const EdgeInsets.all(14),
            child: QuantCryptoWeatherCard(
              payload: samplePayload,
              isDesktop: false,
              loading: false,
              selectedSymbol: 'CRYPTO:ETH/USDT',
              onSelectSymbol: (_) {},
              onRefresh: () {},
            ),
          ),
        ),
      ),
    );
    await tester.pumpAndSettle();

    expect(tester.takeException(), isNull);
    expect(find.text('加密市场状态晴雨表（4 小时）'), findsOneWidget);
    expect(find.text('平稳上涨 74%'), findsOneWidget);
    expect(find.text('高波动风险 81%'), findsOneWidget);
  });
}
