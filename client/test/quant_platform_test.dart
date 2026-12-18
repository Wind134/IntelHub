import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:intel_hub_client/core/app_theme.dart';
import 'package:intel_hub_client/core/quant_models.dart';
import 'package:intel_hub_client/widgets/quant_platform_cards.dart';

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
    expect(find.text('TTL 已过期'), findsOneWidget);
    expect(find.text('批准下单'), findsOneWidget);
    expect(find.text('已过期'), findsOneWidget);

    await tester.tap(find.text('批准下单'));
    await tester.pump();
    expect(approved?.intentId, 'INT-LIVE');
  });
}
