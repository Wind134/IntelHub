class QuantRiskPolicy {
  final bool dryRunOnly;
  final bool killSwitchActive;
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
