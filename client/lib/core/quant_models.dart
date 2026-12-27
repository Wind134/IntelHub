import 'models.dart';

/// Default built-in human-readable names for the core four-market symbol universe.
const Map<String, String> kQuantPresetSymbolNames = <String, String>{
  'CN:600519.SH': '贵州茅台',
  'CN:300750.SZ': '宁德时代',
  'CN:510300.SH': '沪深300ETF',
  'CN:510500.SH': '中证500ETF',
  'CN:159915.SZ': '创业板ETF',
  'CN:588000.SH': '科创50ETF',
  'CN:512890.SH': '红利低波ETF',
  'CN:513100.SH': '纳指100ETF',
  'CN:513500.SH': '标普500ETF',
  'CN:513180.SH': '恒生科技ETF',
  'CN:518880.SH': '黄金ETF',
  'CN:511010.SH': '5年国债ETF',
  'CN:511260.SH': '10年国债ETF',
  'CN:511090.SH': '30年国债ETF',
  'HK:00700.HK': '腾讯控股',
  'HK:09988.HK': '阿里巴巴-W',
  'HK:03690.HK': '美团-W',
  'US:AAPL.US': 'Apple',
  'US:NVDA.US': 'NVIDIA',
  'US:SPY.US': 'SPDR S&P 500 ETF',
  'CRYPTO:BTC/USDT': 'Bitcoin',
  'CRYPTO:ETH/USDT': 'Ethereum',
  'CRYPTO:SOL/USDT': 'Solana',
};

/// Normalizes a watchlist item into a canonical quant ticker (e.g. `CN:600519.SH`, `HK:00700.HK`).
String canonicalizeWatchSymbol(String market, String symbol) {
  final m = market.trim().toUpperCase();
  final sym = symbol.trim().toUpperCase();
  if (sym.isEmpty) return '';
  switch (m) {
    case 'CN':
      if (sym.endsWith('.SH') || sym.endsWith('.SZ') || sym.endsWith('.BJ')) {
        return 'CN:$sym';
      }
      final suffix = (sym.startsWith('5') || sym.startsWith('6'))
          ? '.SH'
          : ((sym.startsWith('4') || sym.startsWith('8') || sym.startsWith('9')) ? '.BJ' : '.SZ');
      return 'CN:$sym$suffix';
    case 'HK':
      final code = sym.endsWith('.HK') ? sym.substring(0, sym.length - 3) : sym;
      return 'HK:${code.padLeft(5, '0')}.HK';
    case 'CRYPTO':
      return 'CRYPTO:${sym.replaceAll('-', '/')}';
    default:
      return sym.endsWith('.US') ? 'US:$sym' : 'US:$sym.US';
  }
}

/// Builds a canonical-ticker -> display-name map merging built-in presets with user watchlist entries.
Map<String, String> buildQuantSymbolNameMap(List<StockWatchItem> items) {
  final names = <String, String>{...kQuantPresetSymbolNames};
  for (final it in items) {
    final canon = canonicalizeWatchSymbol(it.market, it.symbol);
    final displayName = it.name.trim();
    if (canon.isNotEmpty && displayName.isNotEmpty) {
      names[canon.toUpperCase()] = displayName;
    }
  }
  return names;
}

/// Formats a canonical quant ticker (e.g. `US:AAPL.US`) into `Apple (AAPL)` when a real name is known.
String formatQuantSymbolLabel(
  String sym,
  Map<String, String> symbolNames, {
  bool withStar = false,
}) {
  final raw = sym.trim();
  var code = raw;
  final colon = code.indexOf(':');
  if (colon >= 0 && colon + 1 < code.length) code = code.substring(colon + 1);
  for (final suffix in const ['.SH', '.SZ', '.BJ', '.HK', '.US']) {
    if (code.toUpperCase().endsWith(suffix)) {
      code = code.substring(0, code.length - suffix.length);
      break;
    }
  }
  final name = symbolNames[raw.toUpperCase()]?.trim() ?? '';
  final prefix = withStar ? '★ ' : '';
  if (name.isNotEmpty && name.toUpperCase() != code.toUpperCase()) {
    return '$prefix$name ($code)';
  }
  return '$prefix$code';
}

class QuantRiskPolicy {
  final bool dryRunOnly;
  final bool killSwitchActive;
  final bool paperAutoExecute;
  final bool autoExecuteEmergencyStop;
  final bool realRequireApproval;
  final int maxOpenTrades;
  final double maxStakeUsd;
  final double maxDailyLossPct;
  final double maxDrawdownPct;
  final String activeStrategy;
  final String exchange;
  final int updatedAt;

  const QuantRiskPolicy({
    this.dryRunOnly = true,
    this.killSwitchActive = false,
    this.paperAutoExecute = true,
    this.autoExecuteEmergencyStop = true,
    this.realRequireApproval = true,
    this.maxOpenTrades = 3,
    this.maxStakeUsd = 500,
    this.maxDailyLossPct = 3.0,
    this.maxDrawdownPct = 10.0,
    this.activeStrategy = 'MultiTimeframeTrendBreakout',
    this.exchange = 'okx',
    this.updatedAt = 0,
  });

  QuantRiskPolicy copyWith({
    bool? dryRunOnly,
    bool? killSwitchActive,
    bool? paperAutoExecute,
    bool? autoExecuteEmergencyStop,
    bool? realRequireApproval,
    int? maxOpenTrades,
    double? maxStakeUsd,
    double? maxDailyLossPct,
    double? maxDrawdownPct,
    String? activeStrategy,
    String? exchange,
  }) =>
      QuantRiskPolicy(
        dryRunOnly: dryRunOnly ?? this.dryRunOnly,
        killSwitchActive: killSwitchActive ?? this.killSwitchActive,
        paperAutoExecute: paperAutoExecute ?? this.paperAutoExecute,
        autoExecuteEmergencyStop: autoExecuteEmergencyStop ?? this.autoExecuteEmergencyStop,
        realRequireApproval: realRequireApproval ?? this.realRequireApproval,
        maxOpenTrades: maxOpenTrades ?? this.maxOpenTrades,
        maxStakeUsd: maxStakeUsd ?? this.maxStakeUsd,
        maxDailyLossPct: maxDailyLossPct ?? this.maxDailyLossPct,
        maxDrawdownPct: maxDrawdownPct ?? this.maxDrawdownPct,
        activeStrategy: activeStrategy ?? this.activeStrategy,
        exchange: exchange ?? this.exchange,
        updatedAt: updatedAt,
      );

  Map<String, dynamic> toJson() => {
        'dry_run_only': dryRunOnly,
        'kill_switch_active': killSwitchActive,
        'paper_auto_execute': paperAutoExecute,
        'auto_execute_emergency_stop': autoExecuteEmergencyStop,
        'real_require_approval': realRequireApproval,
        'max_open_trades': maxOpenTrades,
        'max_stake_usd': maxStakeUsd,
        'max_daily_loss_pct': maxDailyLossPct,
        'max_drawdown_pct': maxDrawdownPct,
        'active_strategy': activeStrategy,
        'exchange': exchange,
      };

  factory QuantRiskPolicy.fromJson(Map<String, dynamic> j) => QuantRiskPolicy(
        dryRunOnly: (j['dry_run_only'] as bool?) ?? true,
        killSwitchActive: (j['kill_switch_active'] as bool?) ?? false,
        paperAutoExecute: (j['paper_auto_execute'] as bool?) ?? true,
        autoExecuteEmergencyStop: (j['auto_execute_emergency_stop'] as bool?) ?? true,
        realRequireApproval: (j['real_require_approval'] as bool?) ?? true,
        maxOpenTrades: (j['max_open_trades'] as num?)?.toInt() ?? 3,
        maxStakeUsd: (j['max_stake_usd'] as num?)?.toDouble() ?? 500,
        maxDailyLossPct: (j['max_daily_loss_pct'] as num?)?.toDouble() ?? 3.0,
        maxDrawdownPct: (j['max_drawdown_pct'] as num?)?.toDouble() ?? 10.0,
        activeStrategy: (j['active_strategy'] as String?) ?? 'MultiTimeframeTrendBreakout',
        exchange: (j['exchange'] as String?) ?? 'okx',
        updatedAt: (j['updated_at'] as num?)?.toInt() ?? 0,
      );
}

class QuantStrategyTemplate {
  final String id;
  final String name;
  final String sourceRepo;
  final String repoUrl;
  final String timeframe;
  final String style;
  final String riskLevel;
  final String description;

  const QuantStrategyTemplate({
    required this.id,
    required this.name,
    required this.sourceRepo,
    required this.repoUrl,
    required this.timeframe,
    required this.style,
    required this.riskLevel,
    required this.description,
  });

  factory QuantStrategyTemplate.fromJson(Map<String, dynamic> j) => QuantStrategyTemplate(
        id: (j['id'] as String?) ?? '',
        name: (j['name'] as String?) ?? '',
        sourceRepo: (j['source_repo'] as String?) ?? '',
        repoUrl: (j['repo_url'] as String?) ?? '',
        timeframe: (j['timeframe'] as String?) ?? '',
        style: (j['style'] as String?) ?? '',
        riskLevel: (j['risk_level'] as String?) ?? '',
        description: (j['description'] as String?) ?? '',
      );
}

class QuantOpenTrade {
  final int tradeId;
  final String pair;
  final String side;
  final double openRate;
  final double currentRate;
  final double stakeUsd;
  final double profitRatio;
  final double profitUsd;
  final String openDate;

  const QuantOpenTrade({
    required this.tradeId,
    required this.pair,
    required this.side,
    required this.openRate,
    required this.currentRate,
    required this.stakeUsd,
    required this.profitRatio,
    required this.profitUsd,
    required this.openDate,
  });

  factory QuantOpenTrade.fromJson(Map<String, dynamic> j) => QuantOpenTrade(
        tradeId: (j['trade_id'] as num?)?.toInt() ?? 0,
        pair: (j['pair'] as String?) ?? '',
        side: (j['side'] as String?) ?? 'LONG',
        openRate: (j['open_rate'] as num?)?.toDouble() ?? 0,
        currentRate: (j['current_rate'] as num?)?.toDouble() ?? 0,
        stakeUsd: (j['stake_usd'] as num?)?.toDouble() ?? 0,
        profitRatio: (j['profit_ratio'] as num?)?.toDouble() ?? 0,
        profitUsd: (j['profit_usd'] as num?)?.toDouble() ?? 0,
        openDate: (j['open_date'] as String?) ?? '',
      );
}

class QuantClosedTrade {
  final int tradeId;
  final String pair;
  final String side;
  final double openRate;
  final double closeRate;
  final double stakeUsd;
  final double profitRatio;
  final double profitUsd;
  final String openDate;
  final String closeDate;
  final String exitReason;

  const QuantClosedTrade({
    required this.tradeId,
    required this.pair,
    required this.side,
    required this.openRate,
    required this.closeRate,
    required this.stakeUsd,
    required this.profitRatio,
    required this.profitUsd,
    required this.openDate,
    required this.closeDate,
    required this.exitReason,
  });

  factory QuantClosedTrade.fromJson(Map<String, dynamic> j) => QuantClosedTrade(
        tradeId: (j['trade_id'] as num?)?.toInt() ?? 0,
        pair: (j['pair'] as String?) ?? '',
        side: (j['side'] as String?) ?? 'LONG',
        openRate: (j['open_rate'] as num?)?.toDouble() ?? 0,
        closeRate: (j['close_rate'] as num?)?.toDouble() ?? 0,
        stakeUsd: (j['stake_usd'] as num?)?.toDouble() ?? 0,
        profitRatio: (j['profit_ratio'] as num?)?.toDouble() ?? 0,
        profitUsd: (j['profit_usd'] as num?)?.toDouble() ?? 0,
        openDate: (j['open_date'] as String?) ?? '',
        closeDate: (j['close_date'] as String?) ?? '',
        exitReason: (j['exit_reason'] as String?) ?? '',
      );
}

class QuantLogEntry {
  final String time;
  final String level;
  final String logger;
  final String message;

  const QuantLogEntry({
    required this.time,
    required this.level,
    required this.logger,
    required this.message,
  });

  factory QuantLogEntry.fromJson(Map<String, dynamic> j) => QuantLogEntry(
        time: (j['time'] as String?) ?? '',
        level: (j['level'] as String?) ?? 'INFO',
        logger: (j['logger'] as String?) ?? '',
        message: (j['message'] as String?) ?? '',
      );
}

class QuantProfitSummary {
  final double totalClosedUsd;
  final double totalClosedPct;
  final int tradeCount;
  final int winCount;
  final int lossCount;
  final double winRatePct;
  final String bestPair;
  final double maxDrawdownPct;
  final double currentBalanceUsd;

  const QuantProfitSummary({
    this.totalClosedUsd = 0,
    this.totalClosedPct = 0,
    this.tradeCount = 0,
    this.winCount = 0,
    this.lossCount = 0,
    this.winRatePct = 0,
    this.bestPair = '',
    this.maxDrawdownPct = 0,
    this.currentBalanceUsd = 0,
  });

  factory QuantProfitSummary.fromJson(Map<String, dynamic> j) => QuantProfitSummary(
        totalClosedUsd: (j['total_closed_usd'] as num?)?.toDouble() ?? 0,
        totalClosedPct: (j['total_closed_pct'] as num?)?.toDouble() ?? 0,
        tradeCount: (j['trade_count'] as num?)?.toInt() ?? 0,
        winCount: (j['win_count'] as num?)?.toInt() ?? 0,
        lossCount: (j['loss_count'] as num?)?.toInt() ?? 0,
        winRatePct: (j['win_rate_pct'] as num?)?.toDouble() ?? 0,
        bestPair: (j['best_pair'] as String?) ?? '',
        maxDrawdownPct: (j['max_drawdown_pct'] as num?)?.toDouble() ?? 0,
        currentBalanceUsd: (j['current_balance_usd'] as num?)?.toDouble() ?? 0,
      );
}

class QuantSignalCandidate {
  final String symbol;
  final String action;
  final int strengthScore;
  final double priceUsd;
  final double fundingAnnual;
  final double takerNetUsd;
  final double totalOiUsd;
  final String rationale;

  const QuantSignalCandidate({
    required this.symbol,
    required this.action,
    required this.strengthScore,
    required this.priceUsd,
    required this.fundingAnnual,
    required this.takerNetUsd,
    required this.totalOiUsd,
    required this.rationale,
  });

  String get actionLabel => switch (action) {
        'long_bias' => '资金共振做多',
        'short_squeeze_watch' => '负费率轧空',
        'overheat_caution' => '高费率风控警戒',
        _ => action,
      };

  factory QuantSignalCandidate.fromJson(Map<String, dynamic> j) => QuantSignalCandidate(
        symbol: (j['symbol'] as String?) ?? '',
        action: (j['action'] as String?) ?? '',
        strengthScore: (j['strength_score'] as num?)?.toInt() ?? 0,
        priceUsd: (j['price_usd'] as num?)?.toDouble() ?? 0,
        fundingAnnual: (j['funding_annual'] as num?)?.toDouble() ?? 0,
        takerNetUsd: (j['taker_net_usd'] as num?)?.toDouble() ?? 0,
        totalOiUsd: (j['total_oi_usd'] as num?)?.toDouble() ?? 0,
        rationale: (j['rationale'] as String?) ?? '',
      );
}

class QuantSidecarConfig {
  final bool dryRun;
  final int maxOpenTrades;
  final double stakeAmount;
  final String stakeRaw;
  final String stakeCurrency;
  final String exchange;
  final String strategy;
  final String timeframe;
  final String state;

  const QuantSidecarConfig({
    this.dryRun = false,
    this.maxOpenTrades = 0,
    this.stakeAmount = 0,
    this.stakeRaw = '',
    this.stakeCurrency = '',
    this.exchange = '',
    this.strategy = '',
    this.timeframe = '',
    this.state = '',
  });

  factory QuantSidecarConfig.fromJson(Map<String, dynamic> j) => QuantSidecarConfig(
        dryRun: (j['dry_run'] as bool?) ?? false,
        maxOpenTrades: (j['max_open_trades'] as num?)?.toInt() ?? 0,
        stakeAmount: (j['stake_amount'] as num?)?.toDouble() ?? 0,
        stakeRaw: (j['stake_raw'] as String?) ?? '',
        stakeCurrency: (j['stake_currency'] as String?) ?? '',
        exchange: (j['exchange'] as String?) ?? '',
        strategy: (j['strategy'] as String?) ?? '',
        timeframe: (j['timeframe'] as String?) ?? '',
        state: (j['state'] as String?) ?? '',
      );
}

class QuantOverviewPayload {
  final bool sidecarConfigured;
  final bool sidecarConnected;
  final String sidecarState;
  final String sidecarError;
  final String strategyRunning;
  final String timeframe;
  final String lastHeartbeat;
  final QuantSidecarConfig? sidecarConfig;
  final List<String> policyMismatches;
  final QuantRiskPolicy policy;
  final QuantProfitSummary profit;
  final List<QuantOpenTrade> openTrades;
  final List<QuantClosedTrade> recentTrades;
  final List<QuantLogEntry> recentLogs;
  final List<String> whitelist;
  final List<QuantSignalCandidate> signals;
  final List<QuantStrategyTemplate> strategies;
  final int updatedAt;

  const QuantOverviewPayload({
    required this.sidecarConfigured,
    required this.sidecarConnected,
    required this.sidecarState,
    required this.sidecarError,
    this.strategyRunning = '',
    this.timeframe = '',
    this.lastHeartbeat = '',
    this.sidecarConfig,
    this.policyMismatches = const [],
    required this.policy,
    required this.profit,
    required this.openTrades,
    this.recentTrades = const [],
    this.recentLogs = const [],
    this.whitelist = const [],
    required this.signals,
    required this.strategies,
    required this.updatedAt,
  });

  factory QuantOverviewPayload.fromJson(Map<String, dynamic> j) => QuantOverviewPayload(
        sidecarConfigured: (j['sidecar_configured'] as bool?) ?? false,
        sidecarConnected: (j['sidecar_connected'] as bool?) ?? false,
        sidecarState: (j['sidecar_state'] as String?) ?? 'offline',
        sidecarError: (j['sidecar_error'] as String?) ?? '',
        strategyRunning: (j['strategy_running'] as String?) ?? '',
        timeframe: (j['timeframe'] as String?) ?? '',
        lastHeartbeat: (j['last_heartbeat'] as String?) ?? '',
        sidecarConfig: j['sidecar_config'] is Map
            ? QuantSidecarConfig.fromJson(Map<String, dynamic>.from(j['sidecar_config'] as Map))
            : null,
        policyMismatches: ((j['policy_mismatches'] as List?) ?? const []).map((e) => e.toString()).toList(),
        policy: QuantRiskPolicy.fromJson(
          j['policy'] is Map ? Map<String, dynamic>.from(j['policy'] as Map) : const {},
        ),
        profit: QuantProfitSummary.fromJson(
          j['profit'] is Map ? Map<String, dynamic>.from(j['profit'] as Map) : const {},
        ),
        openTrades: ((j['open_trades'] as List?) ?? const [])
            .whereType<Map>()
            .map((e) => QuantOpenTrade.fromJson(Map<String, dynamic>.from(e)))
            .toList(),
        recentTrades: ((j['recent_trades'] as List?) ?? const [])
            .whereType<Map>()
            .map((e) => QuantClosedTrade.fromJson(Map<String, dynamic>.from(e)))
            .toList(),
        recentLogs: ((j['recent_logs'] as List?) ?? const [])
            .whereType<Map>()
            .map((e) => QuantLogEntry.fromJson(Map<String, dynamic>.from(e)))
            .toList(),
        whitelist: ((j['whitelist'] as List?) ?? const []).map((e) => e.toString()).toList(),
        signals: ((j['signals'] as List?) ?? const [])
            .whereType<Map>()
            .map((e) => QuantSignalCandidate.fromJson(Map<String, dynamic>.from(e)))
            .toList(),
        strategies: ((j['strategies'] as List?) ?? const [])
            .whereType<Map>()
            .map((e) => QuantStrategyTemplate.fromJson(Map<String, dynamic>.from(e)))
            .toList(),
        updatedAt: (j['updated_at'] as num?)?.toInt() ?? 0,
      );
}

class MarketFreshnessInfo {
  final String market;
  final String status; // FRESH | STALE | CLOSED
  final int lastTickAt;
  final String lastSymbol;
  final int ageSec;
  final int ttlSec;
  final bool inSession;
  final String reason;

  const MarketFreshnessInfo({
    required this.market,
    required this.status,
    required this.lastTickAt,
    this.lastSymbol = '',
    this.ageSec = 0,
    this.ttlSec = 0,
    this.inSession = false,
    this.reason = '',
  });

  factory MarketFreshnessInfo.fromJson(Map<String, dynamic> j) => MarketFreshnessInfo(
        market: (j['market'] as String?) ?? '',
        status: (j['status'] as String?) ?? 'CLOSED',
        lastTickAt: (j['last_tick_at'] as num?)?.toInt() ?? 0,
        lastSymbol: (j['last_symbol'] as String?) ?? '',
        ageSec: (j['age_sec'] as num?)?.toInt() ?? 0,
        ttlSec: (j['ttl_sec'] as num?)?.toInt() ?? 0,
        inSession: (j['in_session'] as bool?) ?? false,
        reason: (j['reason'] as String?) ?? '',
      );
}

class QuantAccountInfo {
  final String accountId;
  final String broker;
  final String trdEnv;
  final String baseCurrency;
  final double equity;
  final double cash;
  final bool reconcileFrozen;
  final String frozenReason;
  final int lastReconciledAt;

  const QuantAccountInfo({
    required this.accountId,
    required this.broker,
    required this.trdEnv,
    required this.baseCurrency,
    required this.equity,
    required this.cash,
    this.reconcileFrozen = false,
    this.frozenReason = '',
    this.lastReconciledAt = 0,
  });

  factory QuantAccountInfo.fromJson(Map<String, dynamic> j) => QuantAccountInfo(
        accountId: (j['account_id'] as String?) ?? '',
        broker: (j['broker'] as String?) ?? '',
        trdEnv: (j['trd_env'] as String?) ?? 'SIMULATE',
        baseCurrency: (j['base_currency'] as String?) ?? 'USD',
        equity: (j['equity'] as num?)?.toDouble() ?? 0,
        cash: (j['cash'] as num?)?.toDouble() ?? 0,
        reconcileFrozen: (j['reconcile_frozen'] as bool?) ?? false,
        frozenReason: (j['frozen_reason'] as String?) ?? '',
        lastReconciledAt: (j['last_reconciled_at'] as num?)?.toInt() ?? 0,
      );
}

class QuantOrderIntent {
  final String intentId;
  final String accountId;
  final String symbol;
  final String market;
  final String side;
  final double qty;
  final double refPrice;
  final double limitPrice;
  final double stopLoss;
  final double maxSlippagePct;
  final String expectedTrdEnv;
  final double riskAmountBase;
  final double riskPct;
  final String status;
  final String rationale;
  final String rejectReason;
  final int expiresAt;
  final int createdAt;

  const QuantOrderIntent({
    required this.intentId,
    required this.accountId,
    required this.symbol,
    required this.market,
    required this.side,
    required this.qty,
    required this.refPrice,
    required this.limitPrice,
    required this.stopLoss,
    this.maxSlippagePct = 1.0,
    this.expectedTrdEnv = 'SIMULATE',
    this.riskAmountBase = 0,
    this.riskPct = 0,
    required this.status,
    this.rationale = '',
    this.rejectReason = '',
    required this.expiresAt,
    this.createdAt = 0,
  });

  factory QuantOrderIntent.fromJson(Map<String, dynamic> j) => QuantOrderIntent(
        intentId: (j['intent_id'] as String?) ?? '',
        accountId: (j['account_id'] as String?) ?? '',
        symbol: (j['symbol'] as String?) ?? '',
        market: (j['market'] as String?) ?? '',
        side: (j['side'] as String?) ?? 'BUY',
        qty: (j['qty'] as num?)?.toDouble() ?? 0,
        refPrice: (j['ref_price'] as num?)?.toDouble() ?? 0,
        limitPrice: (j['limit_price'] as num?)?.toDouble() ?? 0,
        stopLoss: (j['stop_loss'] as num?)?.toDouble() ?? 0,
        maxSlippagePct: (j['max_slippage_pct'] as num?)?.toDouble() ?? 1.0,
        expectedTrdEnv: (j['expected_trd_env'] as String?) ?? 'SIMULATE',
        riskAmountBase: (j['risk_amount_base'] as num?)?.toDouble() ?? 0,
        riskPct: (j['risk_pct'] as num?)?.toDouble() ?? 0,
        status: (j['status'] as String?) ?? 'PENDING',
        rationale: (j['rationale'] as String?) ?? '',
        rejectReason: (j['reject_reason'] as String?) ?? '',
        expiresAt: (j['expires_at'] as num?)?.toInt() ?? 0,
        createdAt: (j['created_at'] as num?)?.toInt() ?? 0,
      );
}

class QuantPositionInfo {
  final String accountId;
  final String symbol;
  final String market;
  final String side;
  final double qty;
  final double avgCost;
  final double stopLoss;
  final double lastPrice;
  final double marketValue;
  final double unrealizedPnl;
  final double unrealizedPnlPct;

  const QuantPositionInfo({
    required this.accountId,
    required this.symbol,
    required this.market,
    this.side = 'LONG',
    required this.qty,
    required this.avgCost,
    this.stopLoss = 0,
    this.lastPrice = 0,
    this.marketValue = 0,
    this.unrealizedPnl = 0,
    this.unrealizedPnlPct = 0,
  });

  factory QuantPositionInfo.fromJson(Map<String, dynamic> j) {
    final qty = (j['qty'] as num?)?.toDouble() ?? 0;
    final avg = (j['avg_cost'] as num?)?.toDouble() ?? 0;
    final last = (j['last_price'] as num?)?.toDouble() ?? avg;
    final mv = (j['market_value'] as num?)?.toDouble() ?? (qty * last);
    final pnl = (j['unrealized_pnl'] as num?)?.toDouble() ?? ((last - avg) * qty);
    final pct = (j['unrealized_pnl_pct'] as num?)?.toDouble() ?? (avg > 0 ? (last - avg) / avg * 100.0 : 0.0);
    return QuantPositionInfo(
      accountId: (j['account_id'] as String?) ?? '',
      symbol: (j['symbol'] as String?) ?? '',
      market: (j['market'] as String?) ?? '',
      side: (j['side'] as String?) ?? 'LONG',
      qty: qty,
      avgCost: avg,
      stopLoss: (j['stop_loss'] as num?)?.toDouble() ?? 0,
      lastPrice: last,
      marketValue: mv,
      unrealizedPnl: pnl,
      unrealizedPnlPct: pct,
    );
  }
}

class QuantPlatformSnapshot {
  final bool haSafeMode;
  final String haSafeModeReason;
  final bool killSwitchActive;
  final bool dryRunOnly;
  final List<MarketFreshnessInfo> marketFreshness;
  final List<QuantAccountInfo> accounts;
  final List<QuantOrderIntent> pendingIntents;
  final List<QuantOrderIntent> recentIntents;
  final List<QuantPositionInfo> openPositions;
  final int closedTrades;
  final int winTrades;
  final int lossTrades;
  final double realizedPnl;
  final double winRatePct;
  final int bufferedSymbols;
  final int auditEntries;
  final bool auditValid;
  final int updatedAt;

  const QuantPlatformSnapshot({
    this.haSafeMode = false,
    this.haSafeModeReason = '',
    this.killSwitchActive = false,
    this.dryRunOnly = true,
    this.marketFreshness = const [],
    this.accounts = const [],
    this.pendingIntents = const [],
    this.recentIntents = const [],
    this.openPositions = const [],
    this.closedTrades = 0,
    this.winTrades = 0,
    this.lossTrades = 0,
    this.realizedPnl = 0,
    this.winRatePct = 0,
    this.bufferedSymbols = 0,
    this.auditEntries = 0,
    this.auditValid = false,
    this.updatedAt = 0,
  });

  factory QuantPlatformSnapshot.fromJson(Map<String, dynamic> j) => QuantPlatformSnapshot(
        haSafeMode: (j['ha_safe_mode'] as bool?) ?? false,
        haSafeModeReason: (j['ha_safe_mode_reason'] as String?) ?? '',
        killSwitchActive: (j['kill_switch_active'] as bool?) ?? false,
        dryRunOnly: (j['dry_run_only'] as bool?) ?? true,
        marketFreshness: ((j['market_freshness'] as List?) ?? const [])
            .whereType<Map>()
            .map((e) => MarketFreshnessInfo.fromJson(Map<String, dynamic>.from(e)))
            .toList(),
        accounts: ((j['accounts'] as List?) ?? const [])
            .whereType<Map>()
            .map((e) => QuantAccountInfo.fromJson(Map<String, dynamic>.from(e)))
            .toList(),
        pendingIntents: ((j['pending_intents'] as List?) ?? const [])
            .whereType<Map>()
            .map((e) => QuantOrderIntent.fromJson(Map<String, dynamic>.from(e)))
            .toList(),
        recentIntents: ((j['recent_intents'] as List?) ?? const [])
            .whereType<Map>()
            .map((e) => QuantOrderIntent.fromJson(Map<String, dynamic>.from(e)))
            .toList(),
        openPositions: ((j['open_positions'] as List?) ?? const [])
            .whereType<Map>()
            .map((e) => QuantPositionInfo.fromJson(Map<String, dynamic>.from(e)))
            .toList(),
        closedTrades: (j['closed_trades'] as num?)?.toInt() ?? 0,
        winTrades: (j['win_trades'] as num?)?.toInt() ?? 0,
        lossTrades: (j['loss_trades'] as num?)?.toInt() ?? 0,
        realizedPnl: (j['realized_pnl'] as num?)?.toDouble() ?? 0,
        winRatePct: (j['win_rate_pct'] as num?)?.toDouble() ?? 0,
        bufferedSymbols: (j['buffered_symbols'] as num?)?.toInt() ?? 0,
        auditEntries: (j['audit_entries'] as num?)?.toInt() ?? 0,
        auditValid: (j['audit_valid'] as bool?) ?? false,
        updatedAt: (j['updated_at'] as num?)?.toInt() ?? 0,
      );
}

class FrozenSignalItem {
  final String signalId;
  final String symbol;
  final String market;
  final String sourceName;
  final String bullCase;
  final String invalidationRule;
  final int confidence;
  final double refPrice;
  final int createdAt;

  const FrozenSignalItem({
    required this.signalId,
    required this.symbol,
    required this.market,
    required this.sourceName,
    required this.bullCase,
    required this.invalidationRule,
    required this.confidence,
    required this.refPrice,
    required this.createdAt,
  });

  factory FrozenSignalItem.fromJson(Map<String, dynamic> j) => FrozenSignalItem(
        signalId: (j['signal_id'] as String?) ?? '',
        symbol: (j['symbol'] as String?) ?? '',
        market: (j['market'] as String?) ?? '',
        sourceName: (j['source_name'] as String?) ?? '',
        bullCase: (j['bull_case'] as String?) ?? '',
        invalidationRule: (j['invalidation_rule'] as String?) ?? '',
        confidence: (j['confidence'] as num?)?.toInt() ?? 0,
        refPrice: (j['ref_price'] as num?)?.toDouble() ?? 0,
        createdAt: (j['created_at'] as num?)?.toInt() ?? 0,
      );
}

class SourceWinRateItem {
  final String sourceName;
  final int horizonDays;
  final int evaluatedCount;
  final int winCount;
  final double winRatePct;
  final double avgExcessPct;

  const SourceWinRateItem({
    required this.sourceName,
    required this.horizonDays,
    required this.evaluatedCount,
    required this.winCount,
    required this.winRatePct,
    required this.avgExcessPct,
  });

  factory SourceWinRateItem.fromJson(Map<String, dynamic> j) => SourceWinRateItem(
        sourceName: (j['source_name'] as String?) ?? '',
        horizonDays: (j['horizon_days'] as num?)?.toInt() ?? 5,
        evaluatedCount: (j['evaluated_count'] as num?)?.toInt() ?? 0,
        winCount: (j['win_count'] as num?)?.toInt() ?? 0,
        winRatePct: (j['win_rate_pct'] as num?)?.toDouble() ?? 0,
        avgExcessPct: (j['avg_excess_pct'] as num?)?.toDouble() ?? 0,
      );
}

class QuantSignalsPayload {
  final List<FrozenSignalItem> signals;
  final List<SourceWinRateItem> leaderboard;
  final int horizonDays;

  const QuantSignalsPayload({
    this.signals = const [],
    this.leaderboard = const [],
    this.horizonDays = 5,
  });

  factory QuantSignalsPayload.fromJson(Map<String, dynamic> j) => QuantSignalsPayload(
        signals: ((j['signals'] as List?) ?? const [])
            .whereType<Map>()
            .map((e) => FrozenSignalItem.fromJson(Map<String, dynamic>.from(e)))
            .toList(),
        leaderboard: ((j['leaderboard'] as List?) ?? const [])
            .whereType<Map>()
            .map((e) => SourceWinRateItem.fromJson(Map<String, dynamic>.from(e)))
            .toList(),
        horizonDays: (j['horizon_days'] as num?)?.toInt() ?? 5,
      );
}

class QuantEodReport {
  final String reportDate;
  final String accountId;
  final double equity;
  final double dailyPnl;
  final double dailyReturnPct;
  final double maxDrawdownPct;
  final double winRatePct;
  final double totalFees;
  final bool needsLlmPostmortem;
  final String summaryText;

  const QuantEodReport({
    required this.reportDate,
    required this.accountId,
    required this.equity,
    required this.dailyPnl,
    required this.dailyReturnPct,
    required this.maxDrawdownPct,
    required this.winRatePct,
    required this.totalFees,
    this.needsLlmPostmortem = false,
    this.summaryText = '',
  });

  factory QuantEodReport.fromJson(Map<String, dynamic> j) => QuantEodReport(
        reportDate: (j['report_date'] as String?) ?? '',
        accountId: (j['account_id'] as String?) ?? '',
        equity: (j['equity'] as num?)?.toDouble() ?? 0,
        dailyPnl: (j['daily_pnl'] as num?)?.toDouble() ?? 0,
        dailyReturnPct: (j['daily_return_pct'] as num?)?.toDouble() ?? 0,
        maxDrawdownPct: (j['max_drawdown_pct'] as num?)?.toDouble() ?? 0,
        winRatePct: (j['win_rate_pct'] as num?)?.toDouble() ?? 0,
        totalFees: (j['total_fees'] as num?)?.toDouble() ?? 0,
        needsLlmPostmortem: (j['needs_llm_postmortem'] as bool?) ?? false,
        summaryText: (j['summary_text'] as String?) ?? '',
      );
}

class QuantResonanceReport {
  final String symbol;
  final String market;
  final int score;
  final bool aligned;
  final bool macroTrendUp;
  final bool microSetupReady;
  final double latestClose;
  final double ema95m;
  final double ema215m;
  final double ema930m;
  final double ema2130m;
  final double atr;
  final double adx;
  final double suggestedStopLoss;
  final int barsCount5m;
  final int barsCount30m;
  final int barsCount1d;
  final bool sampleSufficient;
  final String sampleWarning;
  final List<String> reasons;

  const QuantResonanceReport({
    required this.symbol,
    required this.market,
    this.score = 0,
    this.aligned = false,
    this.macroTrendUp = false,
    this.microSetupReady = false,
    this.latestClose = 0,
    this.ema95m = 0,
    this.ema215m = 0,
    this.ema930m = 0,
    this.ema2130m = 0,
    this.atr = 0,
    this.adx = 0,
    this.suggestedStopLoss = 0,
    this.barsCount5m = 0,
    this.barsCount30m = 0,
    this.barsCount1d = 0,
    this.sampleSufficient = true,
    this.sampleWarning = '',
    this.reasons = const [],
  });

  factory QuantResonanceReport.fromJson(Map<String, dynamic> j) => QuantResonanceReport(
        symbol: (j['symbol'] as String?) ?? '',
        market: (j['market'] as String?) ?? '',
        score: (j['score'] as num?)?.toInt() ?? 0,
        aligned: (j['aligned'] as bool?) ?? false,
        macroTrendUp: (j['macro_trend_up'] as bool?) ?? false,
        microSetupReady: (j['micro_setup_ready'] as bool?) ?? false,
        latestClose: (j['latest_close'] as num?)?.toDouble() ?? 0,
        ema95m: (j['ema9_5m'] as num?)?.toDouble() ?? 0,
        ema215m: (j['ema21_5m'] as num?)?.toDouble() ?? 0,
        ema930m: (j['ema9_30m'] as num?)?.toDouble() ?? 0,
        ema2130m: (j['ema21_30m'] as num?)?.toDouble() ?? 0,
        atr: (j['atr'] as num?)?.toDouble() ?? 0,
        adx: (j['adx'] as num?)?.toDouble() ?? 0,
        suggestedStopLoss: (j['suggested_stop_loss'] as num?)?.toDouble() ?? 0,
        barsCount5m: (j['bars_count_5m'] as num?)?.toInt() ?? 0,
        barsCount30m: (j['bars_count_30m'] as num?)?.toInt() ?? 0,
        barsCount1d: (j['bars_count_1d'] as num?)?.toInt() ?? 0,
        sampleSufficient: (j['sample_sufficient'] as bool?) ?? true,
        sampleWarning: (j['sample_warning'] as String?) ?? '',
        reasons: ((j['reasons'] as List?) ?? const []).map((e) => e.toString()).toList(),
      );
}

class SymbolLookupResult {
  final bool found;
  final String canonicalSymbol;
  final String market;
  final String code;
  final String name;
  final String enName;
  final String exchange;
  final String currency;
  final double lastPrice;
  final double changePct;
  final int lotSize;
  final String source;
  final bool alreadyWatched;
  final String error;

  const SymbolLookupResult({
    required this.found,
    this.canonicalSymbol = '',
    this.market = '',
    this.code = '',
    this.name = '',
    this.enName = '',
    this.exchange = '',
    this.currency = '',
    this.lastPrice = 0,
    this.changePct = 0,
    this.lotSize = 1,
    this.source = '',
    this.alreadyWatched = false,
    this.error = '',
  });

  factory SymbolLookupResult.fromJson(Map<String, dynamic> j) => SymbolLookupResult(
        found: (j['found'] as bool?) ?? false,
        canonicalSymbol: (j['canonical_symbol'] as String?) ?? '',
        market: (j['market'] as String?) ?? '',
        code: (j['code'] as String?) ?? '',
        name: (j['name'] as String?) ?? '',
        enName: (j['en_name'] as String?) ?? '',
        exchange: (j['exchange'] as String?) ?? '',
        currency: (j['currency'] as String?) ?? '',
        lastPrice: (j['last_price'] as num?)?.toDouble() ?? 0,
        changePct: (j['change_pct'] as num?)?.toDouble() ?? 0,
        lotSize: (j['lot_size'] as num?)?.toInt() ?? 1,
        source: (j['source'] as String?) ?? '',
        alreadyWatched: (j['already_watched'] as bool?) ?? false,
        error: (j['error'] as String?) ?? '',
      );
}

class MarketBarItem {
  final String symbol;
  final String timeframe;
  final int closeTimeMs;
  final double open;
  final double high;
  final double low;
  final double close;
  final double volume;
  final String source;

  const MarketBarItem({
    required this.symbol,
    required this.timeframe,
    required this.closeTimeMs,
    required this.open,
    required this.high,
    required this.low,
    required this.close,
    this.volume = 0,
    this.source = '',
  });

  factory MarketBarItem.fromJson(Map<String, dynamic> j) => MarketBarItem(
        symbol: (j['symbol'] as String?) ?? '',
        timeframe: (j['timeframe'] as String?) ?? '1m',
        closeTimeMs: (j['close_time_ms'] as num?)?.toInt() ?? 0,
        open: (j['open'] as num?)?.toDouble() ?? 0,
        high: (j['high'] as num?)?.toDouble() ?? 0,
        low: (j['low'] as num?)?.toDouble() ?? 0,
        close: (j['close'] as num?)?.toDouble() ?? 0,
        volume: (j['volume'] as num?)?.toDouble() ?? 0,
        source: (j['source'] as String?) ?? '',
      );
}

class QuantMarketStrategySpec {
  final String id;
  final String name;
  final List<String> markets;
  final String style;
  final String riskLevel;
  final String timeframes;
  final String summary;
  final String detailGuide;
  final String evRule;
  final String sgRule;
  final String mmRule;
  final String stTpRule;
  final String validationStatus;

  const QuantMarketStrategySpec({
    required this.id,
    required this.name,
    this.markets = const [],
    this.style = '',
    this.riskLevel = '',
    this.timeframes = '',
    this.summary = '',
    this.detailGuide = '',
    this.evRule = '',
    this.sgRule = '',
    this.mmRule = '',
    this.stTpRule = '',
    this.validationStatus = '',
  });

  factory QuantMarketStrategySpec.fromJson(Map<String, dynamic> j) => QuantMarketStrategySpec(
        id: (j['id'] as String?) ?? '',
        name: (j['name'] as String?) ?? '',
        markets: ((j['markets'] as List?) ?? const []).map((e) => e.toString()).toList(),
        style: (j['style'] as String?) ?? '',
        riskLevel: (j['risk_level'] as String?) ?? '',
        timeframes: (j['timeframes'] as String?) ?? '',
        summary: (j['summary'] as String?) ?? '',
        detailGuide: (j['detail_guide'] as String?) ?? '',
        evRule: (j['ev_rule'] as String?) ?? '',
        sgRule: (j['sg_rule'] as String?) ?? '',
        mmRule: (j['mm_rule'] as String?) ?? '',
        stTpRule: (j['st_tp_rule'] as String?) ?? '',
        validationStatus: (j['validation_status'] as String?) ?? '',
      );
}

class QuantMarketStrategyState {
  final String market;
  final String activeStrategyId;
  final List<String> activeStrategyIds;
  final String regime;
  final double regimeAdx;
  final double maxExposurePct;
  final double crowdingStopPct;
  final double crowdingTrimPct;

  const QuantMarketStrategyState({
    required this.market,
    required this.activeStrategyId,
    this.activeStrategyIds = const [],
    this.regime = 'NEUTRAL',
    this.regimeAdx = 22.0,
    this.maxExposurePct = 0.6,
    this.crowdingStopPct = 96.0,
    this.crowdingTrimPct = 99.0,
  });

  factory QuantMarketStrategyState.fromJson(Map<String, dynamic> j) {
    final reg = j['regime'] is Map ? Map<String, dynamic>.from(j['regime'] as Map) : const <String, dynamic>{};
    final single = (j['active_strategy_id'] as String?) ?? '';
    final list = ((j['active_strategy_ids'] as List?) ?? const []).map((e) => e.toString()).toList();
    if (list.isEmpty && single.isNotEmpty) {
      list.add(single);
    }
    return QuantMarketStrategyState(
      market: (j['market'] as String?) ?? '',
      activeStrategyId: single.isNotEmpty ? single : (list.isNotEmpty ? list.first : ''),
      activeStrategyIds: list,
      regime: (reg['regime'] as String?) ?? 'NEUTRAL',
      regimeAdx: (reg['adx'] as num?)?.toDouble() ?? 22.0,
      maxExposurePct: (reg['max_exposure_pct'] as num?)?.toDouble() ?? 0.6,
      crowdingStopPct: (j['crowding_stop_pct'] as num?)?.toDouble() ?? 96.0,
      crowdingTrimPct: (j['crowding_trim_pct'] as num?)?.toDouble() ?? 99.0,
    );
  }
}

class QuantRunnerMarketStat {
  final String market;
  final int lastScanAt;
  final int symbolsScanned;
  final int activeStrategies;
  final int hitsGenerated;
  final int exitsGenerated;
  final String lastNote;

  const QuantRunnerMarketStat({
    required this.market,
    this.lastScanAt = 0,
    this.symbolsScanned = 0,
    this.activeStrategies = 0,
    this.hitsGenerated = 0,
    this.exitsGenerated = 0,
    this.lastNote = '',
  });

  factory QuantRunnerMarketStat.fromJson(Map<String, dynamic> j) => QuantRunnerMarketStat(
        market: (j['market'] as String?) ?? '',
        lastScanAt: (j['last_scan_at'] as num?)?.toInt() ?? 0,
        symbolsScanned: (j['symbols_scanned'] as num?)?.toInt() ?? 0,
        activeStrategies: (j['active_strategies'] as num?)?.toInt() ?? 0,
        hitsGenerated: (j['hits_generated'] as num?)?.toInt() ?? 0,
        exitsGenerated: (j['exits_generated'] as num?)?.toInt() ?? 0,
        lastNote: (j['last_note'] as String?) ?? '',
      );
}

class QuantRunnerStatus {
  final bool running;
  final int intervalSec;
  final int lastScanAt;
  final int totalScans;
  final Map<String, QuantRunnerMarketStat> byMarket;

  const QuantRunnerStatus({
    this.running = false,
    this.intervalSec = 60,
    this.lastScanAt = 0,
    this.totalScans = 0,
    this.byMarket = const {},
  });

  factory QuantRunnerStatus.fromJson(Map<String, dynamic> j) {
    final raw = j['by_market'] is Map ? Map<String, dynamic>.from(j['by_market'] as Map) : const <String, dynamic>{};
    final bm = <String, QuantRunnerMarketStat>{};
    for (final e in raw.entries) {
      if (e.value is Map) {
        bm[e.key.toUpperCase()] = QuantRunnerMarketStat.fromJson(Map<String, dynamic>.from(e.value as Map));
      }
    }
    return QuantRunnerStatus(
      running: (j['running'] as bool?) ?? false,
      intervalSec: (j['interval_sec'] as num?)?.toInt() ?? 60,
      lastScanAt: (j['last_scan_at'] as num?)?.toInt() ?? 0,
      totalScans: (j['total_scans'] as num?)?.toInt() ?? 0,
      byMarket: bm,
    );
  }
}

class QuantConnectorSummary {
  final String broker; // futu | freqtrade | qmt
  final bool enabled;
  final bool configured;
  final String baseUrl;
  final bool hasToken;
  final String tokenMask;
  final String username;
  final bool hasPassword;
  final String opendHost;
  final int opendPort;
  final String trdEnv;
  final bool online;
  final String statusText;
  final bool opendConnected;
  final bool captchaRequired;
  final bool lv1Hk;
  final bool lv1Us;
  final int quotaUsed;
  final int quotaMax;
  final int lastTickAt;

  const QuantConnectorSummary({
    required this.broker,
    this.enabled = false,
    this.configured = false,
    this.baseUrl = '',
    this.hasToken = false,
    this.tokenMask = '',
    this.username = '',
    this.hasPassword = false,
    this.opendHost = '127.0.0.1',
    this.opendPort = 11111,
    this.trdEnv = 'SIMULATE',
    this.online = false,
    this.statusText = '未启用',
    this.opendConnected = false,
    this.captchaRequired = false,
    this.lv1Hk = false,
    this.lv1Us = false,
    this.quotaUsed = 0,
    this.quotaMax = 0,
    this.lastTickAt = 0,
  });

  factory QuantConnectorSummary.fromJson(Map<String, dynamic> j) => QuantConnectorSummary(
        broker: (j['broker'] as String?) ?? '',
        enabled: (j['enabled'] as bool?) ?? false,
        configured: (j['configured'] as bool?) ?? false,
        baseUrl: (j['base_url'] as String?) ?? '',
        hasToken: (j['has_token'] as bool?) ?? false,
        tokenMask: (j['token_mask'] as String?) ?? '',
        username: (j['username'] as String?) ?? '',
        hasPassword: (j['has_password'] as bool?) ?? false,
        opendHost: (j['opend_host'] as String?) ?? '127.0.0.1',
        opendPort: (j['opend_port'] as num?)?.toInt() ?? 11111,
        trdEnv: (j['trd_env'] as String?) ?? 'SIMULATE',
        online: (j['online'] as bool?) ?? false,
        statusText: (j['status_text'] as String?) ?? '未启用',
        opendConnected: (j['opend_connected'] as bool?) ?? false,
        captchaRequired: (j['captcha_required'] as bool?) ?? false,
        lv1Hk: (j['lv1_hk'] as bool?) ?? false,
        lv1Us: (j['lv1_us'] as bool?) ?? false,
        quotaUsed: (j['quota_used'] as num?)?.toInt() ?? 0,
        quotaMax: (j['quota_max'] as num?)?.toInt() ?? 0,
        lastTickAt: (j['last_tick_at'] as num?)?.toInt() ?? 0,
      );
}

class QuantConnectorTestResult {
  final String broker;
  final bool ok;
  final int latencyMs;
  final String trdEnv;
  final bool dryRun;
  final bool connected;
  final bool opendConnected;
  final bool captchaRequired;
  final bool lv1Hk;
  final bool lv1Us;
  final int quotaUsed;
  final int quotaMax;
  final String message;
  final String error;

  const QuantConnectorTestResult({
    required this.broker,
    this.ok = false,
    this.latencyMs = 0,
    this.trdEnv = '',
    this.dryRun = true,
    this.connected = false,
    this.opendConnected = false,
    this.captchaRequired = false,
    this.lv1Hk = false,
    this.lv1Us = false,
    this.quotaUsed = 0,
    this.quotaMax = 0,
    this.message = '',
    this.error = '',
  });

  factory QuantConnectorTestResult.fromJson(Map<String, dynamic> j) => QuantConnectorTestResult(
        broker: (j['broker'] as String?) ?? '',
        ok: (j['ok'] as bool?) ?? false,
        latencyMs: (j['latency_ms'] as num?)?.toInt() ?? 0,
        trdEnv: (j['trd_env'] as String?) ?? '',
        dryRun: (j['dry_run'] as bool?) ?? true,
        connected: (j['connected'] as bool?) ?? false,
        opendConnected: (j['opend_connected'] as bool?) ?? false,
        captchaRequired: (j['captcha_required'] as bool?) ?? false,
        lv1Hk: (j['lv1_hk'] as bool?) ?? false,
        lv1Us: (j['lv1_us'] as bool?) ?? false,
        quotaUsed: (j['quota_used'] as num?)?.toInt() ?? 0,
        quotaMax: (j['quota_max'] as num?)?.toInt() ?? 0,
        message: (j['message'] as String?) ?? '',
        error: (j['error'] as String?) ?? '',
      );
}

class QuantStrategiesPayload {
  final List<QuantMarketStrategySpec> catalog;
  final List<QuantMarketStrategyState> states;
  final QuantRunnerStatus? runner;

  const QuantStrategiesPayload({
    this.catalog = const [],
    this.states = const [],
    this.runner,
  });

  factory QuantStrategiesPayload.fromJson(Map<String, dynamic> j) => QuantStrategiesPayload(
        catalog: ((j['catalog'] as List?) ?? const [])
            .whereType<Map>()
            .map((e) => QuantMarketStrategySpec.fromJson(Map<String, dynamic>.from(e)))
            .toList(),
        states: ((j['states'] as List?) ?? const [])
            .whereType<Map>()
            .map((e) => QuantMarketStrategyState.fromJson(Map<String, dynamic>.from(e)))
            .toList(),
        runner: j['runner'] is Map
            ? QuantRunnerStatus.fromJson(Map<String, dynamic>.from(j['runner'] as Map))
            : null,
      );
}

class QuantCryptoWeatherItem {
  final String symbol;
  final String displayName;
  final double price;
  final double change4HPct;
  final String state; // TREND_UP | CHOP_RANGE | HIGH_RISK | WARMING_UP
  final String stateLabel;
  final double stateProbPct;
  final double nextRiskProbPct;
  final bool buyAllowed;
  final String actionTip;
  final String newsWarning;
  final int barCloseTimeMs;
  final String source;

  const QuantCryptoWeatherItem({
    required this.symbol,
    this.displayName = '',
    this.price = 0,
    this.change4HPct = 0,
    this.state = 'WARMING_UP',
    this.stateLabel = '数据准备中',
    this.stateProbPct = 0,
    this.nextRiskProbPct = 0,
    this.buyAllowed = false,
    this.actionTip = '',
    this.newsWarning = '',
    this.barCloseTimeMs = 0,
    this.source = '',
  });

  factory QuantCryptoWeatherItem.fromJson(Map<String, dynamic> j) => QuantCryptoWeatherItem(
        symbol: (j['symbol'] as String?) ?? '',
        displayName: (j['display_name'] as String?) ?? '',
        price: (j['price'] as num?)?.toDouble() ?? 0,
        change4HPct: (j['change_4h_pct'] as num?)?.toDouble() ?? 0,
        state: (j['state'] as String?) ?? 'WARMING_UP',
        stateLabel: (j['state_label'] as String?) ?? '数据准备中',
        stateProbPct: (j['state_prob_pct'] as num?)?.toDouble() ?? 0,
        nextRiskProbPct: (j['next_risk_prob_pct'] as num?)?.toDouble() ?? 0,
        buyAllowed: (j['buy_allowed'] as bool?) ?? false,
        actionTip: (j['action_tip'] as String?) ?? '',
        newsWarning: (j['news_warning'] as String?) ?? '',
        barCloseTimeMs: (j['bar_close_time_ms'] as num?)?.toInt() ?? 0,
        source: (j['source'] as String?) ?? '',
      );
}

class QuantCryptoWeatherPayload {
  final int updatedAt;
  final bool fngAvailable;
  final int fngValue;
  final String fngLabel;
  final int fngChange5D;
  final String fngStatusNote;
  final List<QuantCryptoWeatherItem> items;

  const QuantCryptoWeatherPayload({
    this.updatedAt = 0,
    this.fngAvailable = false,
    this.fngValue = 0,
    this.fngLabel = '',
    this.fngChange5D = 0,
    this.fngStatusNote = '',
    this.items = const [],
  });

  factory QuantCryptoWeatherPayload.fromJson(Map<String, dynamic> j) => QuantCryptoWeatherPayload(
        updatedAt: (j['updated_at'] as num?)?.toInt() ?? 0,
        fngAvailable: (j['fng_available'] as bool?) ?? false,
        fngValue: (j['fng_value'] as num?)?.toInt() ?? 0,
        fngLabel: (j['fng_label'] as String?) ?? '',
        fngChange5D: (j['fng_change_5d'] as num?)?.toInt() ?? 0,
        fngStatusNote: (j['fng_status_note'] as String?) ?? '',
        items: ((j['items'] as List?) ?? const [])
            .whereType<Map>()
            .map((e) => QuantCryptoWeatherItem.fromJson(Map<String, dynamic>.from(e)))
            .toList(),
      );
}

class QuantEtfAllocationItem {
  final String symbol;
  final String code;
  final String name;
  final String category;
  final bool isBond;
  final double targetWeightPct;
  final double currentWeightPct;
  final double price;
  final double ret20dPct;
  final double ret60dPct;
  final bool aboveMa60;

  const QuantEtfAllocationItem({
    required this.symbol,
    this.code = '',
    this.name = '',
    this.category = '',
    this.isBond = false,
    this.targetWeightPct = 0,
    this.currentWeightPct = 0,
    this.price = 0,
    this.ret20dPct = 0,
    this.ret60dPct = 0,
    this.aboveMa60 = false,
  });

  factory QuantEtfAllocationItem.fromJson(Map<String, dynamic> j) => QuantEtfAllocationItem(
        symbol: (j['symbol'] as String?) ?? '',
        code: (j['code'] as String?) ?? '',
        name: (j['name'] as String?) ?? '',
        category: (j['category'] as String?) ?? '',
        isBond: (j['is_bond'] as bool?) ?? false,
        targetWeightPct: (j['target_weight_pct'] as num?)?.toDouble() ?? 0,
        currentWeightPct: (j['current_weight_pct'] as num?)?.toDouble() ?? 0,
        price: (j['price'] as num?)?.toDouble() ?? 0,
        ret20dPct: (j['ret_20d_pct'] as num?)?.toDouble() ?? 0,
        ret60dPct: (j['ret_60d_pct'] as num?)?.toDouble() ?? 0,
        aboveMa60: (j['above_ma60'] as bool?) ?? false,
      );
}

class QuantEtfRebalanceDiff {
  final String symbol;
  final String name;
  final double fromPct;
  final double toPct;
  final double deltaPct;
  final String actionLabel;

  const QuantEtfRebalanceDiff({
    required this.symbol,
    this.name = '',
    this.fromPct = 0,
    this.toPct = 0,
    this.deltaPct = 0,
    this.actionLabel = '',
  });

  factory QuantEtfRebalanceDiff.fromJson(Map<String, dynamic> j) => QuantEtfRebalanceDiff(
        symbol: (j['symbol'] as String?) ?? '',
        name: (j['name'] as String?) ?? '',
        fromPct: (j['from_pct'] as num?)?.toDouble() ?? 0,
        toPct: (j['to_pct'] as num?)?.toDouble() ?? 0,
        deltaPct: (j['delta_pct'] as num?)?.toDouble() ?? 0,
        actionLabel: (j['action_label'] as String?) ?? '',
      );
}

class QuantEtfPaperPoint {
  final String date;
  final double nav;
  final double retPct;

  const QuantEtfPaperPoint({
    required this.date,
    this.nav = 1.0,
    this.retPct = 0,
  });

  factory QuantEtfPaperPoint.fromJson(Map<String, dynamic> j) => QuantEtfPaperPoint(
        date: (j['date'] as String?) ?? '',
        nav: (j['nav'] as num?)?.toDouble() ?? 1.0,
        retPct: (j['ret_pct'] as num?)?.toDouble() ?? 0,
      );
}

class QuantEtfRebalanceLog {
  final String date;
  final String summary;
  final double turnoverPct;
  final double feePct;

  const QuantEtfRebalanceLog({
    required this.date,
    this.summary = '',
    this.turnoverPct = 0,
    this.feePct = 0,
  });

  factory QuantEtfRebalanceLog.fromJson(Map<String, dynamic> j) => QuantEtfRebalanceLog(
        date: (j['date'] as String?) ?? '',
        summary: (j['summary'] as String?) ?? '',
        turnoverPct: (j['turnover_pct'] as num?)?.toDouble() ?? 0,
        feePct: (j['fee_pct'] as num?)?.toDouble() ?? 0,
      );
}

class QuantEtfPaperTrack {
  final double initialCapital;
  final double currentValue;
  final double nav;
  final double totalRetPct;
  final double maxDdPct;
  final String startedDate;
  final String lastMarkDate;
  final String lastRebalDate;
  final int rebalCount;
  final int tradingDaysSinceRebal;
  final int nextRebalInDays;
  final List<QuantEtfPaperPoint> history;
  final List<QuantEtfRebalanceLog> rebalanceLog;

  const QuantEtfPaperTrack({
    this.initialCapital = 100000,
    this.currentValue = 100000,
    this.nav = 1.0,
    this.totalRetPct = 0,
    this.maxDdPct = 0,
    this.startedDate = '',
    this.lastMarkDate = '',
    this.lastRebalDate = '',
    this.rebalCount = 0,
    this.tradingDaysSinceRebal = 0,
    this.nextRebalInDays = 10,
    this.history = const [],
    this.rebalanceLog = const [],
  });

  factory QuantEtfPaperTrack.fromJson(Map<String, dynamic> j) => QuantEtfPaperTrack(
        initialCapital: (j['initial_capital'] as num?)?.toDouble() ?? 100000,
        currentValue: (j['current_value'] as num?)?.toDouble() ?? 100000,
        nav: (j['nav'] as num?)?.toDouble() ?? 1.0,
        totalRetPct: (j['total_ret_pct'] as num?)?.toDouble() ?? 0,
        maxDdPct: (j['max_dd_pct'] as num?)?.toDouble() ?? 0,
        startedDate: (j['started_date'] as String?) ?? '',
        lastMarkDate: (j['last_mark_date'] as String?) ?? '',
        lastRebalDate: (j['last_rebal_date'] as String?) ?? '',
        rebalCount: (j['rebal_count'] as num?)?.toInt() ?? 0,
        tradingDaysSinceRebal: (j['trading_days_since_rebal'] as num?)?.toInt() ?? 0,
        nextRebalInDays: (j['next_rebal_in_days'] as num?)?.toInt() ?? 10,
        history: ((j['history'] as List?) ?? const [])
            .whereType<Map>()
            .map((e) => QuantEtfPaperPoint.fromJson(Map<String, dynamic>.from(e)))
            .toList(),
        rebalanceLog: ((j['rebalance_log'] as List?) ?? const [])
            .whereType<Map>()
            .map((e) => QuantEtfRebalanceLog.fromJson(Map<String, dynamic>.from(e)))
            .toList(),
      );
}

class QuantEtfStrategyPlan {
  final String id;
  final String name;
  final String tagline;
  final String statusNote;
  final String riskTone;
  final double bondWeightPct;
  final List<QuantEtfAllocationItem> allocations;
  final List<QuantEtfRebalanceDiff> rebalanceDiffs;
  final QuantEtfPaperTrack paper;

  const QuantEtfStrategyPlan({
    required this.id,
    this.name = '',
    this.tagline = '',
    this.statusNote = '',
    this.riskTone = 'calm',
    this.bondWeightPct = 0,
    this.allocations = const [],
    this.rebalanceDiffs = const [],
    this.paper = const QuantEtfPaperTrack(),
  });

  factory QuantEtfStrategyPlan.fromJson(Map<String, dynamic> j) => QuantEtfStrategyPlan(
        id: (j['id'] as String?) ?? '',
        name: (j['name'] as String?) ?? '',
        tagline: (j['tagline'] as String?) ?? '',
        statusNote: (j['status_note'] as String?) ?? '',
        riskTone: (j['risk_tone'] as String?) ?? 'calm',
        bondWeightPct: (j['bond_weight_pct'] as num?)?.toDouble() ?? 0,
        allocations: ((j['allocations'] as List?) ?? const [])
            .whereType<Map>()
            .map((e) => QuantEtfAllocationItem.fromJson(Map<String, dynamic>.from(e)))
            .toList(),
        rebalanceDiffs: ((j['rebalance_diffs'] as List?) ?? const [])
            .whereType<Map>()
            .map((e) => QuantEtfRebalanceDiff.fromJson(Map<String, dynamic>.from(e)))
            .toList(),
        paper: j['paper'] is Map
            ? QuantEtfPaperTrack.fromJson(Map<String, dynamic>.from(j['paper'] as Map))
            : const QuantEtfPaperTrack(),
      );
}

class QuantEtfAssetStatus {
  final String symbol;
  final String code;
  final String name;
  final String category;
  final bool isBond;
  final double price;
  final double change1dPct;
  final double ret20dPct;
  final double ret60dPct;
  final double vol20dPct;
  final bool aboveMa60;
  final double score;
  final String lastDate;
  final String source;

  const QuantEtfAssetStatus({
    required this.symbol,
    this.code = '',
    this.name = '',
    this.category = '',
    this.isBond = false,
    this.price = 0,
    this.change1dPct = 0,
    this.ret20dPct = 0,
    this.ret60dPct = 0,
    this.vol20dPct = 0,
    this.aboveMa60 = false,
    this.score = 0,
    this.lastDate = '',
    this.source = '',
  });

  factory QuantEtfAssetStatus.fromJson(Map<String, dynamic> j) => QuantEtfAssetStatus(
        symbol: (j['symbol'] as String?) ?? '',
        code: (j['code'] as String?) ?? '',
        name: (j['name'] as String?) ?? '',
        category: (j['category'] as String?) ?? '',
        isBond: (j['is_bond'] as bool?) ?? false,
        price: (j['price'] as num?)?.toDouble() ?? 0,
        change1dPct: (j['change_1d_pct'] as num?)?.toDouble() ?? 0,
        ret20dPct: (j['ret_20d_pct'] as num?)?.toDouble() ?? 0,
        ret60dPct: (j['ret_60d_pct'] as num?)?.toDouble() ?? 0,
        vol20dPct: (j['vol_20d_pct'] as num?)?.toDouble() ?? 0,
        aboveMa60: (j['above_ma60'] as bool?) ?? false,
        score: (j['score'] as num?)?.toDouble() ?? 0,
        lastDate: (j['last_date'] as String?) ?? '',
        source: (j['source'] as String?) ?? '',
      );
}

class QuantEtfRotationPayload {
  final int updatedAt;
  final String asOfDate;
  final int readyCount;
  final int totalCount;
  final List<QuantEtfStrategyPlan> strategies;
  final List<QuantEtfAssetStatus> assets;

  const QuantEtfRotationPayload({
    this.updatedAt = 0,
    this.asOfDate = '',
    this.readyCount = 0,
    this.totalCount = 12,
    this.strategies = const [],
    this.assets = const [],
  });

  factory QuantEtfRotationPayload.fromJson(Map<String, dynamic> j) => QuantEtfRotationPayload(
        updatedAt: (j['updated_at'] as num?)?.toInt() ?? 0,
        asOfDate: (j['as_of_date'] as String?) ?? '',
        readyCount: (j['ready_count'] as num?)?.toInt() ?? 0,
        totalCount: (j['total_count'] as num?)?.toInt() ?? 12,
        strategies: ((j['strategies'] as List?) ?? const [])
            .whereType<Map>()
            .map((e) => QuantEtfStrategyPlan.fromJson(Map<String, dynamic>.from(e)))
            .toList(),
        assets: ((j['assets'] as List?) ?? const [])
            .whereType<Map>()
            .map((e) => QuantEtfAssetStatus.fromJson(Map<String, dynamic>.from(e)))
            .toList(),
      );
}



