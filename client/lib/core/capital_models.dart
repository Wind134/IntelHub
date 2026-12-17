import 'package:flutter/material.dart';

double _toDouble(dynamic v) => (v as num?)?.toDouble() ?? 0.0;
int _toInt(dynamic v) => (v as num?)?.toInt() ?? 0;
String _toStr(dynamic v) => (v as String?) ?? '';
bool _toBool(dynamic v) => (v as bool?) ?? false;

class CapitalSyncStatus {
  final String market;
  final String status;
  final int lastSyncAt;
  final String dataAsOf;
  final int itemCount;
  final String errorMsg;
  final String sourceLabel;

  const CapitalSyncStatus({
    required this.market,
    required this.status,
    required this.lastSyncAt,
    required this.dataAsOf,
    required this.itemCount,
    required this.errorMsg,
    required this.sourceLabel,
  });

  factory CapitalSyncStatus.fromJson(Map<String, dynamic> j) => CapitalSyncStatus(
        market: _toStr(j['market']),
        status: _toStr(j['status']),
        lastSyncAt: _toInt(j['last_sync_at']),
        dataAsOf: _toStr(j['data_as_of']),
        itemCount: _toInt(j['item_count']),
        errorMsg: _toStr(j['error_msg']),
        sourceLabel: _toStr(j['source_label']),
      );
}

class CapitalSyncProgress {
  final String market;
  final bool running;
  final String stage;
  final int current;
  final int total;
  final int percent;
  final int startedAt;
  final int finishedAt;
  final String error;

  const CapitalSyncProgress({
    required this.market,
    required this.running,
    required this.stage,
    required this.current,
    required this.total,
    required this.percent,
    required this.startedAt,
    required this.finishedAt,
    required this.error,
  });

  factory CapitalSyncProgress.fromJson(Map<String, dynamic> j) => CapitalSyncProgress(
        market: _toStr(j['market']),
        running: _toBool(j['running']),
        stage: _toStr(j['stage']),
        current: _toInt(j['current']),
        total: _toInt(j['total']),
        percent: _toInt(j['percent']),
        startedAt: _toInt(j['started_at']),
        finishedAt: _toInt(j['finished_at']),
        error: _toStr(j['error']),
      );
}

class CapitalKPI {
  final double cnGovTotalRmbYi;
  final double cnFlow1DRmbYi;
  final int cnSurgeCount;
  final int cnEtfCount;
  final int usInstCount;
  final double usTotalAumUsd;
  final String hkLatestDate;
  final double hkTop50FlowHkd;
  final double cryptoTotalOiUsd;
  final double cryptoStablecoinMcapUsd;
  final double cryptoAvgFundingAnnual;
  final int cryptoCount;

  const CapitalKPI({
    required this.cnGovTotalRmbYi,
    required this.cnFlow1DRmbYi,
    required this.cnSurgeCount,
    required this.cnEtfCount,
    required this.usInstCount,
    required this.usTotalAumUsd,
    required this.hkLatestDate,
    required this.hkTop50FlowHkd,
    this.cryptoTotalOiUsd = 0,
    this.cryptoStablecoinMcapUsd = 0,
    this.cryptoAvgFundingAnnual = 0,
    this.cryptoCount = 0,
  });

  factory CapitalKPI.fromJson(Map<String, dynamic> j) => CapitalKPI(
        cnGovTotalRmbYi: _toDouble(j['cn_gov_total_rmb_yi']),
        cnFlow1DRmbYi: _toDouble(j['cn_flow_1d_rmb_yi']),
        cnSurgeCount: _toInt(j['cn_surge_count']),
        cnEtfCount: _toInt(j['cn_etf_count']),
        usInstCount: _toInt(j['us_inst_count']),
        usTotalAumUsd: _toDouble(j['us_total_aum_usd']),
        hkLatestDate: _toStr(j['hk_latest_date']),
        hkTop50FlowHkd: _toDouble(j['hk_top50_flow_hkd']),
        cryptoTotalOiUsd: _toDouble(j['crypto_total_oi_usd']),
        cryptoStablecoinMcapUsd: _toDouble(j['crypto_stablecoin_mcap_usd']),
        cryptoAvgFundingAnnual: _toDouble(j['crypto_avg_funding_annual']),
        cryptoCount: _toInt(j['crypto_count']),
      );
}

class CapitalOverview {
  final List<CapitalSyncStatus> statuses;
  final Map<String, CapitalSyncProgress> progress;
  final bool tushareEnabled;
  final CapitalKPI kpi;

  const CapitalOverview({
    required this.statuses,
    required this.progress,
    required this.tushareEnabled,
    required this.kpi,
  });

  bool get anySyncRunning => progress.values.any((p) => p.running);

  CapitalSyncProgress? get activeProgress {
    for (final p in progress.values) {
      if (p.running) return p;
    }
    return null;
  }

  factory CapitalOverview.fromJson(Map<String, dynamic> j) {
    final progMap = <String, CapitalSyncProgress>{};
    final rawProg = j['progress'];
    if (rawProg is Map) {
      for (final entry in rawProg.entries) {
        if (entry.value is Map) {
          progMap[entry.key.toString()] =
              CapitalSyncProgress.fromJson(Map<String, dynamic>.from(entry.value as Map));
        }
      }
    }
    return CapitalOverview(
      statuses: ((j['statuses'] as List?) ?? const [])
          .whereType<Map>()
          .map((e) => CapitalSyncStatus.fromJson(Map<String, dynamic>.from(e)))
          .toList(),
      progress: progMap,
      tushareEnabled: _toBool(j['tushare_enabled']),
      kpi: CapitalKPI.fromJson(
        j['kpi'] is Map ? Map<String, dynamic>.from(j['kpi'] as Map) : const {},
      ),
    );
  }
}

class CapitalWatchItem {
  final int id;
  final String market; // cn_etf | us_inst | hk_stock
  final String code;
  final String name;
  final String category;
  final String exchange;
  final bool enabled;

  const CapitalWatchItem({
    required this.id,
    required this.market,
    required this.code,
    required this.name,
    required this.category,
    required this.exchange,
    required this.enabled,
  });

  factory CapitalWatchItem.fromJson(Map<String, dynamic> j) => CapitalWatchItem(
        id: _toInt(j['id']),
        market: _toStr(j['market']),
        code: _toStr(j['code']),
        name: _toStr(j['name']),
        category: _toStr(j['category']),
        exchange: _toStr(j['exchange']),
        enabled: j['enabled'] == null ? true : _toBool(j['enabled']),
      );
}

class CNETFHolder {
  final String code;
  final String reportDate;
  final String reportType;
  final String holderName;
  final double sharesHeld;
  final double holdRatioPct;
  final double filingValueYi;
  final String sourceUrl;

  const CNETFHolder({
    required this.code,
    required this.reportDate,
    required this.reportType,
    required this.holderName,
    required this.sharesHeld,
    required this.holdRatioPct,
    required this.filingValueYi,
    required this.sourceUrl,
  });

  factory CNETFHolder.fromJson(Map<String, dynamic> j) => CNETFHolder(
        code: _toStr(j['code']),
        reportDate: _toStr(j['report_date']),
        reportType: _toStr(j['report_type']),
        holderName: _toStr(j['holder_name']),
        sharesHeld: _toDouble(j['shares_held']),
        holdRatioPct: _toDouble(j['hold_ratio_pct']),
        filingValueYi: _toDouble(j['filing_value_yi']),
        sourceUrl: _toStr(j['source_url']),
      );
}

class CNETFSummary {
  final String code;
  final String name;
  final String category;
  final String exchange;
  final String latestDate;
  final double nav;
  final double closePrice;
  final double totalShares;
  final double totalAumYi;
  final double flow1DYi;
  final double flow5DYi;
  final double flow20DYi;
  final double flow60DYi;
  final double volRatio20;
  final String volumeSignal;
  final bool isIntraday;
  final String verifyStatus;
  final String sourceNote;
  final double govShares;
  final double govRatioPct;
  final double govMtmValueYi;
  final String govReportDate;
  final String govReportType;
  final List<CNETFHolder> govHolders;

  const CNETFSummary({
    required this.code,
    required this.name,
    required this.category,
    required this.exchange,
    required this.latestDate,
    required this.nav,
    required this.closePrice,
    required this.totalShares,
    required this.totalAumYi,
    required this.flow1DYi,
    required this.flow5DYi,
    required this.flow20DYi,
    required this.flow60DYi,
    required this.volRatio20,
    required this.volumeSignal,
    required this.isIntraday,
    required this.verifyStatus,
    required this.sourceNote,
    required this.govShares,
    required this.govRatioPct,
    required this.govMtmValueYi,
    required this.govReportDate,
    required this.govReportType,
    required this.govHolders,
  });

  factory CNETFSummary.fromJson(Map<String, dynamic> j) => CNETFSummary(
        code: _toStr(j['code']),
        name: _toStr(j['name']),
        category: _toStr(j['category']),
        exchange: _toStr(j['exchange']),
        latestDate: _toStr(j['latest_date']),
        nav: _toDouble(j['nav']),
        closePrice: _toDouble(j['close_price']),
        totalShares: _toDouble(j['total_shares']),
        totalAumYi: _toDouble(j['total_aum_yi']),
        flow1DYi: _toDouble(j['flow_1d_yi']),
        flow5DYi: _toDouble(j['flow_5d_yi']),
        flow20DYi: _toDouble(j['flow_20d_yi']),
        flow60DYi: _toDouble(j['flow_60d_yi']),
        volRatio20: _toDouble(j['vol_ratio_20']),
        volumeSignal: _toStr(j['volume_signal']),
        isIntraday: _toBool(j['is_intraday']),
        verifyStatus: _toStr(j['verify_status']),
        sourceNote: _toStr(j['source_note']),
        govShares: _toDouble(j['gov_shares']),
        govRatioPct: _toDouble(j['gov_ratio_pct']),
        govMtmValueYi: _toDouble(j['gov_mtm_value_yi']),
        govReportDate: _toStr(j['gov_report_date']),
        govReportType: _toStr(j['gov_report_type']),
        govHolders: ((j['gov_holders'] as List?) ?? const [])
            .whereType<Map>()
            .map((e) => CNETFHolder.fromJson(Map<String, dynamic>.from(e)))
            .toList(),
      );
}

class CNFlowTrendPoint {
  final String tradeDate;
  final double dailyFlowYi;
  final double cumulativeYi;
  final double coreDailyFlowYi;
  final double coreCumulativeYi;

  const CNFlowTrendPoint({
    required this.tradeDate,
    required this.dailyFlowYi,
    required this.cumulativeYi,
    required this.coreDailyFlowYi,
    required this.coreCumulativeYi,
  });

  factory CNFlowTrendPoint.fromJson(Map<String, dynamic> j) => CNFlowTrendPoint(
        tradeDate: _toStr(j['trade_date']),
        dailyFlowYi: _toDouble(j['daily_flow_yi']),
        cumulativeYi: _toDouble(j['cumulative_yi']),
        coreDailyFlowYi: _toDouble(j['core_daily_flow_yi']),
        coreCumulativeYi: _toDouble(j['core_cumulative_yi']),
      );
}

class CNETFDaily {
  final String code;
  final String tradeDate;
  final double totalShares;
  final double shareDelta;
  final double nav;
  final double closePrice;
  final double turnoverRmb;
  final double netFlowRmb;
  final double volRatio20;
  final String volumeSignal;
  final bool isIntraday;
  final String verifyStatus;
  final String sourceNote;

  const CNETFDaily({
    required this.code,
    required this.tradeDate,
    required this.totalShares,
    required this.shareDelta,
    required this.nav,
    required this.closePrice,
    required this.turnoverRmb,
    required this.netFlowRmb,
    required this.volRatio20,
    required this.volumeSignal,
    required this.isIntraday,
    required this.verifyStatus,
    required this.sourceNote,
  });

  factory CNETFDaily.fromJson(Map<String, dynamic> j) => CNETFDaily(
        code: _toStr(j['code']),
        tradeDate: _toStr(j['trade_date']),
        totalShares: _toDouble(j['total_shares']),
        shareDelta: _toDouble(j['share_delta']),
        nav: _toDouble(j['nav']),
        closePrice: _toDouble(j['close_price']),
        turnoverRmb: _toDouble(j['turnover_rmb']),
        netFlowRmb: _toDouble(j['net_flow_rmb']),
        volRatio20: _toDouble(j['vol_ratio_20']),
        volumeSignal: _toStr(j['volume_signal']),
        isIntraday: _toBool(j['is_intraday']),
        verifyStatus: _toStr(j['verify_status']),
        sourceNote: _toStr(j['source_note']),
      );
}

class CNETFsPayload {
  final List<CNETFSummary> items;
  final List<CNFlowTrendPoint> trend;

  const CNETFsPayload({required this.items, required this.trend});

  factory CNETFsPayload.fromJson(Map<String, dynamic> j) => CNETFsPayload(
        items: ((j['items'] as List?) ?? const [])
            .whereType<Map>()
            .map((e) => CNETFSummary.fromJson(Map<String, dynamic>.from(e)))
            .toList(),
        trend: ((j['trend'] as List?) ?? const [])
            .whereType<Map>()
            .map((e) => CNFlowTrendPoint.fromJson(Map<String, dynamic>.from(e)))
            .toList(),
      );
}

class CNETFDetailPayload {
  final String code;
  final List<CNETFDaily> series;
  final List<CNETFHolder> holders;

  const CNETFDetailPayload({
    required this.code,
    required this.series,
    required this.holders,
  });

  factory CNETFDetailPayload.fromJson(Map<String, dynamic> j) => CNETFDetailPayload(
        code: _toStr(j['code']),
        series: ((j['series'] as List?) ?? const [])
            .whereType<Map>()
            .map((e) => CNETFDaily.fromJson(Map<String, dynamic>.from(e)))
            .toList(),
        holders: ((j['holders'] as List?) ?? const [])
            .whereType<Map>()
            .map((e) => CNETFHolder.fromJson(Map<String, dynamic>.from(e)))
            .toList(),
      );
}

class US13FFiling {
  final String cik;
  final String institutionName;
  final String category;
  final String accessionNumber;
  final String reportDate;
  final String filingDate;
  final double totalValueUsd;
  final int positionCount;
  final int optionCount;
  final String sourceUrl;

  const US13FFiling({
    required this.cik,
    required this.institutionName,
    required this.category,
    required this.accessionNumber,
    required this.reportDate,
    required this.filingDate,
    required this.totalValueUsd,
    required this.positionCount,
    required this.optionCount,
    required this.sourceUrl,
  });

  factory US13FFiling.fromJson(Map<String, dynamic> j) => US13FFiling(
        cik: _toStr(j['cik']),
        institutionName: _toStr(j['institution_name']),
        category: _toStr(j['category']),
        accessionNumber: _toStr(j['accession_number']),
        reportDate: _toStr(j['report_date']),
        filingDate: _toStr(j['filing_date']),
        totalValueUsd: _toDouble(j['total_value_usd']),
        positionCount: _toInt(j['position_count']),
        optionCount: _toInt(j['option_count']),
        sourceUrl: _toStr(j['source_url']),
      );
}

class US13FHolding {
  final String cik;
  final String institutionName;
  final String reportDate;
  final String cusip;
  final String ticker;
  final String issuerName;
  final String assetClass; // EQUITY | CALL | PUT
  final double shares;
  final double prevSharesAdj;
  final double shareDelta;
  final double changePct;
  final String action; // NEW | ADD | REDUCE | SOLD_OUT | HOLD
  final double filingValueUsd;
  final double portfolioWtPct;
  final double quarterVwap;
  final double estFlowUsd;
  final double latestPriceUsd;
  final double mtmValueUsd;
  final String sourceUrl;

  const US13FHolding({
    required this.cik,
    required this.institutionName,
    required this.reportDate,
    required this.cusip,
    required this.ticker,
    required this.issuerName,
    required this.assetClass,
    required this.shares,
    required this.prevSharesAdj,
    required this.shareDelta,
    required this.changePct,
    required this.action,
    required this.filingValueUsd,
    required this.portfolioWtPct,
    required this.quarterVwap,
    required this.estFlowUsd,
    required this.latestPriceUsd,
    required this.mtmValueUsd,
    required this.sourceUrl,
  });

  factory US13FHolding.fromJson(Map<String, dynamic> j) => US13FHolding(
        cik: _toStr(j['cik']),
        institutionName: _toStr(j['institution_name']),
        reportDate: _toStr(j['report_date']),
        cusip: _toStr(j['cusip']),
        ticker: _toStr(j['ticker']),
        issuerName: _toStr(j['issuer_name']),
        assetClass: _toStr(j['asset_class']),
        shares: _toDouble(j['shares']),
        prevSharesAdj: _toDouble(j['prev_shares_adj']),
        shareDelta: _toDouble(j['share_delta']),
        changePct: _toDouble(j['change_pct']),
        action: _toStr(j['action']),
        filingValueUsd: _toDouble(j['filing_value_usd']),
        portfolioWtPct: _toDouble(j['portfolio_wt_pct']),
        quarterVwap: _toDouble(j['quarter_vwap']),
        estFlowUsd: _toDouble(j['est_flow_usd']),
        latestPriceUsd: _toDouble(j['latest_price_usd']),
        mtmValueUsd: _toDouble(j['mtm_value_usd']),
        sourceUrl: _toStr(j['source_url']),
      );
}

class USStockConsensus {
  final String ticker;
  final String cusip;
  final String issuerName;
  final String reportDate;
  final int holderCount;
  final int addCount;
  final int reduceCount;
  final double totalFilingUsd;
  final double aggregateFlowUsd;
  final double totalShares;
  final double netShareDelta;

  const USStockConsensus({
    required this.ticker,
    required this.cusip,
    required this.issuerName,
    required this.reportDate,
    required this.holderCount,
    required this.addCount,
    required this.reduceCount,
    required this.totalFilingUsd,
    required this.aggregateFlowUsd,
    required this.totalShares,
    required this.netShareDelta,
  });

  factory USStockConsensus.fromJson(Map<String, dynamic> j) => USStockConsensus(
        ticker: _toStr(j['ticker']),
        cusip: _toStr(j['cusip']),
        issuerName: _toStr(j['issuer_name']),
        reportDate: _toStr(j['report_date']),
        holderCount: _toInt(j['holder_count']),
        addCount: _toInt(j['add_count']),
        reduceCount: _toInt(j['reduce_count']),
        totalFilingUsd: _toDouble(j['total_filing_usd']),
        aggregateFlowUsd: _toDouble(j['aggregate_flow_usd']),
        totalShares: _toDouble(j['total_shares']),
        netShareDelta: _toDouble(j['net_share_delta']),
      );
}

class USOverviewPayload {
  final List<US13FFiling> institutions;
  final List<USStockConsensus> consensus;

  const USOverviewPayload({required this.institutions, required this.consensus});

  factory USOverviewPayload.fromJson(Map<String, dynamic> j) => USOverviewPayload(
        institutions: ((j['institutions'] as List?) ?? const [])
            .whereType<Map>()
            .map((e) => US13FFiling.fromJson(Map<String, dynamic>.from(e)))
            .toList(),
        consensus: ((j['consensus'] as List?) ?? const [])
            .whereType<Map>()
            .map((e) => USStockConsensus.fromJson(Map<String, dynamic>.from(e)))
            .toList(),
      );
}

class USInstitutionDetailPayload {
  final String cik;
  final List<String> reportDates;
  final List<US13FHolding> holdings;

  const USInstitutionDetailPayload({
    required this.cik,
    required this.reportDates,
    required this.holdings,
  });

  factory USInstitutionDetailPayload.fromJson(Map<String, dynamic> j) => USInstitutionDetailPayload(
        cik: _toStr(j['cik']),
        reportDates: ((j['report_dates'] as List?) ?? const []).map((e) => e.toString()).toList(),
        holdings: ((j['holdings'] as List?) ?? const [])
            .whereType<Map>()
            .map((e) => US13FHolding.fromJson(Map<String, dynamic>.from(e)))
            .toList(),
      );
}

class HKSouthboundDaily {
  final String code;
  final String name;
  final String settlementDate;
  final String tradeDate;
  final double sharesHeld;
  final double shareDelta;
  final double holdRatioPct;
  final double closePriceHkd;
  final double vwapHkd;
  final double turnoverHkd;
  final double volumeShares;
  final double holdValueHkdYi;
  final double netFlowHkdYi;
  final double flow5DHkdYi;
  final double flow20DHkdYi;
  final String sourceUrl;

  const HKSouthboundDaily({
    required this.code,
    required this.name,
    required this.settlementDate,
    required this.tradeDate,
    required this.sharesHeld,
    required this.shareDelta,
    required this.holdRatioPct,
    required this.closePriceHkd,
    required this.vwapHkd,
    required this.turnoverHkd,
    required this.volumeShares,
    required this.holdValueHkdYi,
    required this.netFlowHkdYi,
    required this.flow5DHkdYi,
    required this.flow20DHkdYi,
    required this.sourceUrl,
  });

  factory HKSouthboundDaily.fromJson(Map<String, dynamic> j) => HKSouthboundDaily(
        code: _toStr(j['code']),
        name: _toStr(j['name']),
        settlementDate: _toStr(j['settlement_date']),
        tradeDate: _toStr(j['trade_date']),
        sharesHeld: _toDouble(j['shares_held']),
        shareDelta: _toDouble(j['share_delta']),
        holdRatioPct: _toDouble(j['hold_ratio_pct']),
        closePriceHkd: _toDouble(j['close_price_hkd']),
        vwapHkd: _toDouble(j['vwap_hkd']),
        turnoverHkd: _toDouble(j['turnover_hkd']),
        volumeShares: _toDouble(j['volume_shares']),
        holdValueHkdYi: _toDouble(j['hold_value_hkd_yi']),
        netFlowHkdYi: _toDouble(j['net_flow_hkd_yi']),
        flow5DHkdYi: _toDouble(j['flow_5d_hkd_yi']),
        flow20DHkdYi: _toDouble(j['flow_20d_hkd_yi']),
        sourceUrl: _toStr(j['source_url']),
      );
}

class HKCCASSSnapshot {
  final String code;
  final String settlementDate;
  final String tradeDate;
  final double totalCcassShares;
  final double southboundShares;
  final double foreignShares;
  final double cnInstShares;
  final double internetShares;
  final double southboundFlowYi;
  final double foreignCleanFlowYi;
  final double foreignRawFlowYi;
  final double cnInstFlowYi;
  final double internetFlowYi;
  final String anomalyFlag;
  final String anomalyNote;
  final String sourceUrl;

  const HKCCASSSnapshot({
    required this.code,
    required this.settlementDate,
    required this.tradeDate,
    required this.totalCcassShares,
    required this.southboundShares,
    required this.foreignShares,
    required this.cnInstShares,
    required this.internetShares,
    required this.southboundFlowYi,
    required this.foreignCleanFlowYi,
    required this.foreignRawFlowYi,
    required this.cnInstFlowYi,
    required this.internetFlowYi,
    required this.anomalyFlag,
    required this.anomalyNote,
    required this.sourceUrl,
  });

  factory HKCCASSSnapshot.fromJson(Map<String, dynamic> j) => HKCCASSSnapshot(
        code: _toStr(j['code']),
        settlementDate: _toStr(j['settlement_date']),
        tradeDate: _toStr(j['trade_date']),
        totalCcassShares: _toDouble(j['total_ccass_shares']),
        southboundShares: _toDouble(j['southbound_shares']),
        foreignShares: _toDouble(j['foreign_shares']),
        cnInstShares: _toDouble(j['cn_inst_shares']),
        internetShares: _toDouble(j['internet_shares']),
        southboundFlowYi: _toDouble(j['southbound_flow_yi']),
        foreignCleanFlowYi: _toDouble(j['foreign_clean_flow_yi']),
        foreignRawFlowYi: _toDouble(j['foreign_raw_flow_yi']),
        cnInstFlowYi: _toDouble(j['cn_inst_flow_yi']),
        internetFlowYi: _toDouble(j['internet_flow_yi']),
        anomalyFlag: _toStr(j['anomaly_flag']),
        anomalyNote: _toStr(j['anomaly_note']),
        sourceUrl: _toStr(j['source_url']),
      );
}

class HKBrokerPosition {
  final String code;
  final String settlementDate;
  final String participantId;
  final String participantName;
  final String cohort; // southbound | foreign_inst | cn_inst | internet_retail | other
  final double shares;
  final double shareDelta;
  final double holdRatioPct;
  final double flowHkdYi;
  final String transferFlag;

  const HKBrokerPosition({
    required this.code,
    required this.settlementDate,
    required this.participantId,
    required this.participantName,
    required this.cohort,
    required this.shares,
    required this.shareDelta,
    required this.holdRatioPct,
    required this.flowHkdYi,
    required this.transferFlag,
  });

  factory HKBrokerPosition.fromJson(Map<String, dynamic> j) => HKBrokerPosition(
        code: _toStr(j['code']),
        settlementDate: _toStr(j['settlement_date']),
        participantId: _toStr(j['participant_id']),
        participantName: _toStr(j['participant_name']),
        cohort: _toStr(j['cohort']),
        shares: _toDouble(j['shares']),
        shareDelta: _toDouble(j['share_delta']),
        holdRatioPct: _toDouble(j['hold_ratio_pct']),
        flowHkdYi: _toDouble(j['flow_hkd_yi']),
        transferFlag: _toStr(j['transfer_flag']),
      );
}

class HKSouthboundPayload {
  final String settlementDate;
  final String tradeDate;
  final List<HKSouthboundDaily> items;
  final List<CapitalWatchItem> ccassWatchlist;

  const HKSouthboundPayload({
    required this.settlementDate,
    required this.tradeDate,
    required this.items,
    required this.ccassWatchlist,
  });

  factory HKSouthboundPayload.fromJson(Map<String, dynamic> j) => HKSouthboundPayload(
        settlementDate: _toStr(j['settlement_date']),
        tradeDate: _toStr(j['trade_date']),
        items: ((j['items'] as List?) ?? const [])
            .whereType<Map>()
            .map((e) => HKSouthboundDaily.fromJson(Map<String, dynamic>.from(e)))
            .toList(),
        ccassWatchlist: ((j['ccass_watchlist'] as List?) ?? const [])
            .whereType<Map>()
            .map((e) => CapitalWatchItem.fromJson(Map<String, dynamic>.from(e)))
            .toList(),
      );
}

class HKStockDetailPayload {
  final String code;
  final List<HKSouthboundDaily> southbound;
  final List<HKCCASSSnapshot> ccassSnapshots;
  final List<HKBrokerPosition> topBrokers;

  const HKStockDetailPayload({
    required this.code,
    required this.southbound,
    required this.ccassSnapshots,
    required this.topBrokers,
  });

  factory HKStockDetailPayload.fromJson(Map<String, dynamic> j) => HKStockDetailPayload(
        code: _toStr(j['code']),
        southbound: ((j['southbound'] as List?) ?? const [])
            .whereType<Map>()
            .map((e) => HKSouthboundDaily.fromJson(Map<String, dynamic>.from(e)))
            .toList(),
        ccassSnapshots: ((j['ccass_snapshots'] as List?) ?? const [])
            .whereType<Map>()
            .map((e) => HKCCASSSnapshot.fromJson(Map<String, dynamic>.from(e)))
            .toList(),
        topBrokers: ((j['top_brokers'] as List?) ?? const [])
            .whereType<Map>()
            .map((e) => HKBrokerPosition.fromJson(Map<String, dynamic>.from(e)))
            .toList(),
      );
}

class CryptoMarketSnapshot {
  final String symbol;
  final String name;
  final String category;
  final double spotPriceUsd;
  final double change24hPct;
  final double spotVol24hUsd;
  final double binancePriceUsd;
  final double binanceVol24hUsd;
  final double okxOiUsd;
  final double okxFundingRate;
  final double okxFundingAnnual;
  final double okxLongShort;
  final double okxTakerBuyUsd;
  final double okxTakerSellUsd;
  final double okxTakerNetUsd;
  final double hlOiUsd;
  final double hlFundingAnnual;
  final double totalOiUsd;
  final String signalTag;
  final int updatedAt;

  const CryptoMarketSnapshot({
    required this.symbol,
    required this.name,
    required this.category,
    required this.spotPriceUsd,
    required this.change24hPct,
    required this.spotVol24hUsd,
    required this.binancePriceUsd,
    required this.binanceVol24hUsd,
    required this.okxOiUsd,
    required this.okxFundingRate,
    required this.okxFundingAnnual,
    required this.okxLongShort,
    required this.okxTakerBuyUsd,
    required this.okxTakerSellUsd,
    required this.okxTakerNetUsd,
    required this.hlOiUsd,
    required this.hlFundingAnnual,
    required this.totalOiUsd,
    required this.signalTag,
    required this.updatedAt,
  });

  String get signalLabel => switch (signalTag) {
        'funding_overheated' => '多头费率过热',
        'funding_negative_squeeze' => '负费率轧空',
        'taker_inflow' => '主动买盘净流入',
        _ => '资金常态',
      };

  factory CryptoMarketSnapshot.fromJson(Map<String, dynamic> j) => CryptoMarketSnapshot(
        symbol: _toStr(j['symbol']),
        name: _toStr(j['name']),
        category: _toStr(j['category']),
        spotPriceUsd: _toDouble(j['spot_price_usd']),
        change24hPct: _toDouble(j['change_24h_pct']),
        spotVol24hUsd: _toDouble(j['spot_vol_24h_usd']),
        binancePriceUsd: _toDouble(j['binance_price_usd']),
        binanceVol24hUsd: _toDouble(j['binance_vol_24h_usd']),
        okxOiUsd: _toDouble(j['okx_oi_usd']),
        okxFundingRate: _toDouble(j['okx_funding_rate']),
        okxFundingAnnual: _toDouble(j['okx_funding_annual']),
        okxLongShort: _toDouble(j['okx_long_short_ratio']),
        okxTakerBuyUsd: _toDouble(j['okx_taker_buy_usd']),
        okxTakerSellUsd: _toDouble(j['okx_taker_sell_usd']),
        okxTakerNetUsd: _toDouble(j['okx_taker_net_usd']),
        hlOiUsd: _toDouble(j['hl_oi_usd']),
        hlFundingAnnual: _toDouble(j['hl_funding_annual']),
        totalOiUsd: _toDouble(j['total_oi_usd']),
        signalTag: _toStr(j['signal_tag']),
        updatedAt: _toInt(j['updated_at']),
      );
}

class StablecoinItem {
  final String symbol;
  final String name;
  final double circulatingUsdM;
  final double change1dUsdM;
  final double change7dUsdM;
  final double sharePct;

  const StablecoinItem({
    required this.symbol,
    required this.name,
    required this.circulatingUsdM,
    required this.change1dUsdM,
    required this.change7dUsdM,
    required this.sharePct,
  });

  factory StablecoinItem.fromJson(Map<String, dynamic> j) => StablecoinItem(
        symbol: _toStr(j['symbol']),
        name: _toStr(j['name']),
        circulatingUsdM: _toDouble(j['circulating_usd_m']),
        change1dUsdM: _toDouble(j['change_1d_usd_m']),
        change7dUsdM: _toDouble(j['change_7d_usd_m']),
        sharePct: _toDouble(j['share_pct']),
      );
}

class CryptoStablecoinOverview {
  final double totalMcapUsd;
  final double change1dUsd;
  final double change7dUsd;
  final double change30dUsd;
  final List<StablecoinItem> topStablecoins;
  final int updatedAt;

  const CryptoStablecoinOverview({
    required this.totalMcapUsd,
    required this.change1dUsd,
    required this.change7dUsd,
    required this.change30dUsd,
    required this.topStablecoins,
    required this.updatedAt,
  });

  factory CryptoStablecoinOverview.fromJson(Map<String, dynamic> j) => CryptoStablecoinOverview(
        totalMcapUsd: _toDouble(j['total_mcap_usd']),
        change1dUsd: _toDouble(j['change_1d_usd']),
        change7dUsd: _toDouble(j['change_7d_usd']),
        change30dUsd: _toDouble(j['change_30d_usd']),
        topStablecoins: ((j['top_stablecoins'] as List?) ?? const [])
            .whereType<Map>()
            .map((e) => StablecoinItem.fromJson(Map<String, dynamic>.from(e)))
            .toList(),
        updatedAt: _toInt(j['updated_at']),
      );
}

class CryptoHistoryPoint {
  final String bucketTime;
  final String symbol;
  final double spotPriceUsd;
  final double totalOiUsd;
  final double okxFundingAnnual;
  final double okxTakerNetUsd;

  const CryptoHistoryPoint({
    required this.bucketTime,
    required this.symbol,
    required this.spotPriceUsd,
    required this.totalOiUsd,
    required this.okxFundingAnnual,
    required this.okxTakerNetUsd,
  });

  factory CryptoHistoryPoint.fromJson(Map<String, dynamic> j) => CryptoHistoryPoint(
        bucketTime: _toStr(j['bucket_time']),
        symbol: _toStr(j['symbol']),
        spotPriceUsd: _toDouble(j['spot_price_usd']),
        totalOiUsd: _toDouble(j['total_oi_usd']),
        okxFundingAnnual: _toDouble(j['okx_funding_annual']),
        okxTakerNetUsd: _toDouble(j['okx_taker_net_usd']),
      );
}

class CryptoOverviewPayload {
  final String currency;
  final String asOf;
  final CryptoStablecoinOverview stablecoins;
  final List<CryptoMarketSnapshot> items;
  final List<CryptoHistoryPoint> trend;

  const CryptoOverviewPayload({
    required this.currency,
    required this.asOf,
    required this.stablecoins,
    required this.items,
    required this.trend,
  });

  factory CryptoOverviewPayload.fromJson(Map<String, dynamic> j) => CryptoOverviewPayload(
        currency: _toStr(j['currency']),
        asOf: _toStr(j['as_of']),
        stablecoins: CryptoStablecoinOverview.fromJson(
          j['stablecoins'] is Map ? Map<String, dynamic>.from(j['stablecoins'] as Map) : const {},
        ),
        items: ((j['items'] as List?) ?? const [])
            .whereType<Map>()
            .map((e) => CryptoMarketSnapshot.fromJson(Map<String, dynamic>.from(e)))
            .toList(),
        trend: ((j['trend'] as List?) ?? const [])
            .whereType<Map>()
            .map((e) => CryptoHistoryPoint.fromJson(Map<String, dynamic>.from(e)))
            .toList(),
      );
}

class CryptoSymbolDetailPayload {
  final CryptoMarketSnapshot item;
  final List<CryptoHistoryPoint> history;

  const CryptoSymbolDetailPayload({
    required this.item,
    required this.history,
  });

  factory CryptoSymbolDetailPayload.fromJson(Map<String, dynamic> j) => CryptoSymbolDetailPayload(
        item: CryptoMarketSnapshot.fromJson(
          j['item'] is Map ? Map<String, dynamic>.from(j['item'] as Map) : const {},
        ),
        history: ((j['history'] as List?) ?? const [])
            .whereType<Map>()
            .map((e) => CryptoHistoryPoint.fromJson(Map<String, dynamic>.from(e)))
            .toList(),
      );
}

// -----------------------------------------------------------------------------
// Native currency formatting & Chinese financial semantic colors (Red up / Green down)
// -----------------------------------------------------------------------------

String fmtRMBYi(double yi, {bool signed = false}) {
  if (!yi.isFinite || yi.abs() < 5e-7) return '¥0万';
  final sign = yi < 0 ? '-' : (signed ? '+' : '');
  final abs = yi.abs();
  if (abs >= 1) return '$sign¥${abs.toStringAsFixed(2)}亿';
  return '$sign¥${(abs * 10000).toStringAsFixed(0)}万';
}

String fmtHKDYi(double yi, {bool signed = false}) {
  if (!yi.isFinite || yi.abs() < 5e-7) return 'HK\$0万';
  final sign = yi < 0 ? '-' : (signed ? '+' : '');
  final abs = yi.abs();
  if (abs >= 1) return '${sign}HK\$${abs.toStringAsFixed(2)}亿';
  return '${sign}HK\$${(abs * 10000).toStringAsFixed(0)}万';
}

String fmtUSD(double usd, {bool signed = false}) {
  if (!usd.isFinite || usd.abs() < 0.5) return '\$0';
  final abs = usd.abs();
  final sign = usd < 0 ? '-' : (signed && usd > 0 ? '+' : '');
  if (abs >= 1e9) return '$sign\$${(abs / 1e9).toStringAsFixed(2)}B';
  if (abs >= 1e6) return '$sign\$${(abs / 1e6).toStringAsFixed(2)}M';
  if (abs >= 1e3) return '$sign\$${(abs / 1e3).toStringAsFixed(1)}K';
  return '$sign\$${abs.toStringAsFixed(0)}';
}

String fmtCryptoPrice(double px) {
  if (!px.isFinite || px <= 0) return '\$0';
  if (px >= 1000) return '\$${px.toStringAsFixed(1)}';
  if (px >= 1) return '\$${px.toStringAsFixed(2)}';
  return '\$${px.toStringAsFixed(4)}';
}

String fmtSharesCN(double shares) {
  final abs = shares.abs();
  final sign = shares < 0 ? '-' : '';
  if (abs >= 1e8) return '$sign${(abs / 1e8).toStringAsFixed(2)}亿份';
  if (abs >= 1e4) return '$sign${(abs / 1e4).toStringAsFixed(1)}万份';
  return '$sign${abs.toStringAsFixed(0)}份';
}

String fmtSharesStock(double shares) {
  final abs = shares.abs();
  final sign = shares < 0 ? '-' : '';
  if (abs >= 1e8) return '$sign${(abs / 1e8).toStringAsFixed(2)}亿股';
  if (abs >= 1e4) return '$sign${(abs / 1e4).toStringAsFixed(1)}万股';
  return '$sign${abs.toStringAsFixed(0)}股';
}

Color capitalInflowColor(BuildContext context) {
  final dark = Theme.of(context).brightness == Brightness.dark;
  return dark ? const Color(0xFFFB7185) : const Color(0xFFE11D48);
}

Color capitalOutflowColor(BuildContext context) {
  final dark = Theme.of(context).brightness == Brightness.dark;
  return dark ? const Color(0xFF34D399) : const Color(0xFF059669);
}

Color capitalFlowColor(double val, BuildContext context, {Color? neutral}) {
  if (val > 0.0001) return capitalInflowColor(context);
  if (val < -0.0001) return capitalOutflowColor(context);
  return neutral ?? Theme.of(context).textTheme.bodySmall?.color ?? const Color(0xFF64748B);
}

String capitalMarketDisplayName(String market) => switch (market.trim().toLowerCase()) {
      'cn' || 'cn_etf' => 'A股 ETF 资金',
      'hk' || 'hk_flow' || 'hk_stock' => '港股南向与 CCASS',
      'us' || 'us_13f' || 'us_inst' => '美股 SEC 13F',
      'crypto' || 'crypto_flow' => '加密市场资金',
      _ => market.toUpperCase(),
    };

String capitalMarketShortLabel(String market) => switch (market.trim().toLowerCase()) {
      'cn' || 'cn_etf' => 'A股',
      'hk' || 'hk_flow' || 'hk_stock' => '港股',
      'us' || 'us_13f' || 'us_inst' => '美股',
      'crypto' || 'crypto_flow' => '加密',
      _ => market.toUpperCase(),
    };

String capitalMarketEtaHint(String market) => switch (market.trim().toLowerCase()) {
      'crypto' || 'crypto_flow' => '约 10–15 秒',
      'cn' || 'cn_etf' => '约 15–30 秒',
      'hk' || 'hk_flow' || 'hk_stock' => '约 30–60 秒',
      'us' || 'us_13f' || 'us_inst' => '约 1–2 分钟',
      _ => '约 30 秒内',
    };
