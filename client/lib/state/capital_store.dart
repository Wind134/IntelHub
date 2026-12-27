import 'dart:async';

import 'package:flutter/foundation.dart';

import '../core/api_client.dart';
import '../core/capital_models.dart';
import '../core/diag_reporter.dart';
import '../core/quant_models.dart';

enum CapitalMarketTab {
  cn('A股 ETF'),
  hk('港股 CCASS'),
  us('美股 13F'),
  crypto('加密资金'),
  watchlist('监控池');

  const CapitalMarketTab(this.label);
  final String label;

  String get syncMarketKey => switch (this) {
        CapitalMarketTab.cn => 'cn',
        CapitalMarketTab.hk => 'hk',
        CapitalMarketTab.us => 'us',
        CapitalMarketTab.crypto => 'crypto',
        CapitalMarketTab.watchlist => 'all',
      };
}

/// Isolated reactive store for the Capital Flow dashboard so high-frequency sync progress polls
/// and heavy market tables never trigger rebuilds in the live news feed.
class CapitalStore extends ChangeNotifier {
  CapitalStore(this.api);

  final IntelApiClient api;

  CapitalMarketTab activeTab = CapitalMarketTab.cn;
  CapitalOverview? overview;
  CNETFsPayload? cnData;
  HKSouthboundPayload? hkData;
  USOverviewPayload? usData;
  CryptoOverviewPayload? cryptoData;
  QuantOverviewPayload? quantData;
  QuantPlatformSnapshot? quantPlatform;
  QuantSignalsPayload? quantSignals;
  List<QuantEodReport> quantEodReports = [];
  int signalHorizonDays = 5;
  String selectedQuantMarket = 'ALL'; // ALL | CN | HK | US | CRYPTO
  QuantResonanceReport? lastResonance;
  bool loadingResonance = false;
  QuantStrategiesPayload? quantStrategies;
  QuantCryptoWeatherPayload? quantCryptoWeather;
  bool loadingCryptoWeather = false;
  QuantEtfRotationPayload? quantEtfRotation;
  bool loadingEtfRotation = false;
  bool rebalancingEtfRotation = false;
  String selectedEtfStrategyId = 'etf_risk_parity_trend';
  List<QuantConnectorSummary> quantConnectors = [];
  String selectedQuoteSymbol = 'CN:600519.SH';
  String selectedBarTimeframe = '5m';
  List<MarketBarItem> selectedSymbolBars = [];
  String selectedSymbolBarsSymbol = '';
  int _quoteLoadEpoch = 0;
  bool loadingSymbolBars = false;
  List<CapitalWatchItem> watchlist = [];

  // Selection & detail state
  String selectedCNCode = '';
  CNETFDetailPayload? cnDetail;
  bool loadingCNDetail = false;

  String selectedHKCode = '';
  HKStockDetailPayload? hkDetail;
  bool loadingHKDetail = false;

  String selectedUSCIK = '';
  String selectedUSReportDate = '';
  String selectedUSAssetClass = 'EQUITY';
  USInstitutionDetailPayload? usInstDetail;
  bool loadingUSInstDetail = false;

  String selectedUSSymbol = '';
  List<US13FHolding> usStockHoldings = [];
  bool loadingUSStock = false;

  String selectedCryptoSymbol = '';
  CryptoSymbolDetailPayload? cryptoDetail;
  bool loadingCryptoDetail = false;

  bool loadedOnce = false;
  bool loading = false;
  bool _silentRefreshing = false;
  bool _quantSilentRefreshing = false;
  DateTime? _lastSlowQuantExtrasAt;
  int _consecutiveSilentQuantFailures = 0;
  static const Duration _slowQuantExtrasInterval = Duration(minutes: 2);
  DateTime? lastCapitalSyncAt;
  static const Duration _capitalAutoRefreshStaleAfter = Duration(minutes: 5);
  int _quantMutationCount = 0;
  bool get mutatingQuant => _quantMutationCount > 0;
  bool triggeringSync = false;
  DateTime? lastQuantSyncAt;
  String? error;

  Timer? _progressTimer;
  bool _disposed = false;

  void _safeNotify() {
    if (!_disposed) notifyListeners();
  }

  Future<void> ensureLoaded() async {
    if (!loadedOnce) {
      if (loading) return;
      await refreshActive(includeOverview: true);
      return;
    }
    final stale = lastCapitalSyncAt == null ||
        DateTime.now().difference(lastCapitalSyncAt!) >= _capitalAutoRefreshStaleAfter;
    if (stale) {
      unawaited(refreshActiveSilent(includeOverview: true));
    }
  }

  Future<void> setTab(CapitalMarketTab tab) async {
    if (activeTab == tab) return;
    activeTab = tab;
    _safeNotify();
    final needsLoad = switch (tab) {
      CapitalMarketTab.cn => cnData == null,
      CapitalMarketTab.hk => hkData == null,
      CapitalMarketTab.us => usData == null,
      CapitalMarketTab.crypto => cryptoData == null,
      CapitalMarketTab.watchlist => watchlist.isEmpty,
    };
    if (needsLoad) {
      await refreshActive(includeOverview: overview == null);
    }
  }

  /// Lazily loads or silently refreshes the standalone Quant Trading workbench.
  Future<void> ensureQuantLoaded({bool force = false}) async {
    if (_disposed) return;
    if (!force && quantData != null && quantPlatform != null) {
      unawaited(refreshQuantSilent());
      return;
    }
    error = null;
    try {
      final res = await api.fetchQuantOverview();
      if (_disposed) return;
      quantData = res;
      lastQuantSyncAt = DateTime.now();
      await _syncQuantPlatformExtras();
      _safeNotify();
    } catch (e) {
      if (!_disposed) {
        error = '加载量化数据失败：$e';
        _safeNotify();
      }
    }
  }

  Future<void> refreshActive({bool includeOverview = true}) async {
    if (_disposed) return;
    loading = true;
    error = null;
    _safeNotify();
    try {
      if (includeOverview) {
        overview = await api.fetchCapitalOverview();
        if (_disposed) return;
        if (overview?.anySyncRunning == true) {
          _startProgressPolling();
        }
      }
      await _loadMarketData(activeTab);
      loadedOnce = true;
      lastCapitalSyncAt = DateTime.now();
    } catch (e) {
      if (!_disposed) error = '加载资金数据失败：$e';
    } finally {
      if (!_disposed) {
        loading = false;
        _safeNotify();
      }
    }
  }

  /// Silently refreshes the active Capital Flow market tab without replacing UI with a spinner.
  Future<void> refreshActiveSilent({bool includeOverview = true}) async {
    if (_disposed || loading || _silentRefreshing) return;
    _silentRefreshing = true;
    try {
      if (includeOverview) {
        overview = await api.fetchCapitalOverview();
        if (_disposed) return;
        if (overview?.anySyncRunning == true) {
          _startProgressPolling();
        }
      }
      await _loadMarketData(activeTab);
      if (!_disposed) {
        loadedOnce = true;
        lastCapitalSyncAt = DateTime.now();
      }
    } catch (_) {
      // Keep stale data visible on background silent refresh failures.
    } finally {
      _silentRefreshing = false;
      _safeNotify();
    }
  }

  Future<void> _loadMarketData(CapitalMarketTab tab) async {
    switch (tab) {
      case CapitalMarketTab.cn:
        final res = await api.fetchCapitalCNETFs();
        if (_disposed) return;
        cnData = res;
        if (selectedCNCode.isEmpty && res.items.isNotEmpty) {
          unawaited(selectCNETF(res.items.first.code));
        } else if (selectedCNCode.isNotEmpty) {
          unawaited(selectCNETF(selectedCNCode, force: true));
        }
      case CapitalMarketTab.hk:
        final res = await api.fetchCapitalHKSouthbound();
        if (_disposed) return;
        hkData = res;
        if (selectedHKCode.isEmpty && res.items.isNotEmpty) {
          unawaited(selectHKStock(res.items.first.code));
        } else if (selectedHKCode.isNotEmpty) {
          unawaited(selectHKStock(selectedHKCode, force: true));
        }
      case CapitalMarketTab.us:
        final res = await api.fetchCapitalUSOverview();
        if (_disposed) return;
        usData = res;
        if (selectedUSCIK.isEmpty && res.institutions.isNotEmpty) {
          unawaited(selectUSInstitution(res.institutions.first.cik));
        } else if (selectedUSCIK.isNotEmpty) {
          unawaited(selectUSInstitution(selectedUSCIK, force: true));
        }
      case CapitalMarketTab.crypto:
        final res = await api.fetchCapitalCryptoOverview();
        if (_disposed) return;
        cryptoData = res;
        if (selectedCryptoSymbol.isEmpty && res.items.isNotEmpty) {
          unawaited(selectCryptoSymbol(res.items.first.symbol));
        } else if (selectedCryptoSymbol.isNotEmpty) {
          unawaited(selectCryptoSymbol(selectedCryptoSymbol, force: true));
        }
      case CapitalMarketTab.watchlist:
        final list = await api.fetchCapitalWatchlist();
        if (_disposed) return;
        watchlist = list;
    }
  }

  Future<void> selectCNETF(String code, {bool force = false}) async {
    final trimmed = code.trim();
    if (trimmed.isEmpty) return;
    if (!force && selectedCNCode == trimmed && cnDetail?.code == trimmed) return;
    selectedCNCode = trimmed;
    loadingCNDetail = true;
    _safeNotify();
    try {
      final detail = await api.fetchCapitalCNETFDetail(trimmed);
      if (_disposed || selectedCNCode != trimmed) return;
      cnDetail = detail;
    } catch (e) {
      DiagReporter.instance.recordWarn(module: 'capital_store', code: 'CN_DETAIL_ERR', symbol: trimmed, detail: '$e');
    } finally {
      if (!_disposed && selectedCNCode == trimmed) {
        loadingCNDetail = false;
        _safeNotify();
      }
    }
  }

  Future<void> selectHKStock(String code, {bool force = false}) async {
    final trimmed = code.trim();
    if (trimmed.isEmpty) return;
    if (!force && selectedHKCode == trimmed && hkDetail?.code == trimmed) return;
    selectedHKCode = trimmed;
    loadingHKDetail = true;
    _safeNotify();
    try {
      final detail = await api.fetchCapitalHKStockDetail(trimmed);
      if (_disposed || selectedHKCode != trimmed) return;
      hkDetail = detail;
    } catch (e) {
      DiagReporter.instance.recordWarn(module: 'capital_store', code: 'HK_DETAIL_ERR', symbol: trimmed, detail: '$e');
    } finally {
      if (!_disposed && selectedHKCode == trimmed) {
        loadingHKDetail = false;
        _safeNotify();
      }
    }
  }

  Future<void> selectUSInstitution(
    String cik, {
    String? reportDate,
    String? assetClass,
    bool force = false,
  }) async {
    final trimmed = cik.trim();
    if (trimmed.isEmpty) return;
    final nextDate = reportDate ?? (trimmed == selectedUSCIK ? selectedUSReportDate : '');
    final nextClass = assetClass ?? selectedUSAssetClass;
    if (!force &&
        trimmed == selectedUSCIK &&
        nextDate == selectedUSReportDate &&
        nextClass == selectedUSAssetClass &&
        usInstDetail?.cik == trimmed) {
      return;
    }
    selectedUSCIK = trimmed;
    selectedUSReportDate = nextDate;
    selectedUSAssetClass = nextClass;
    loadingUSInstDetail = true;
    _safeNotify();
    try {
      final detail = await api.fetchCapitalUSInstitution(
        trimmed,
        reportDate: nextDate.isEmpty ? null : nextDate,
        assetClass: nextClass,
      );
      if (_disposed || selectedUSCIK != trimmed) return;
      usInstDetail = detail;
      if (selectedUSReportDate.isEmpty && detail.reportDates.isNotEmpty) {
        selectedUSReportDate = detail.reportDates.first;
      }
    } catch (e) {
      DiagReporter.instance.recordWarn(module: 'capital_store', code: 'US_INST_ERR', symbol: trimmed, detail: '$e');
    } finally {
      if (!_disposed && selectedUSCIK == trimmed) {
        loadingUSInstDetail = false;
        _safeNotify();
      }
    }
  }

  Future<void> selectCryptoSymbol(String symbol, {bool force = false}) async {
    final sym = symbol.trim().toUpperCase();
    if (sym.isEmpty) return;
    if (!force && selectedCryptoSymbol == sym && cryptoDetail?.item.symbol == sym) return;
    selectedCryptoSymbol = sym;
    loadingCryptoDetail = true;
    _safeNotify();
    try {
      final detail = await api.fetchCapitalCryptoDetail(sym);
      if (_disposed || selectedCryptoSymbol != sym) return;
      cryptoDetail = detail;
    } catch (e) {
      DiagReporter.instance.recordWarn(module: 'capital_store', code: 'CRYPTO_DETAIL_ERR', symbol: sym, detail: '$e');
    } finally {
      if (!_disposed && selectedCryptoSymbol == sym) {
        loadingCryptoDetail = false;
        _safeNotify();
      }
    }
  }

  Future<List<String>> _syncQuantPlatformExtras({
    bool includeSlow = true,
    bool silent = false,
  }) async {
    final failed = <String>[];
    final shouldFetchSlow = includeSlow ||
        _lastSlowQuantExtrasAt == null ||
        DateTime.now().difference(_lastSlowQuantExtrasAt!) >= _slowQuantExtrasInterval ||
        quantStrategies == null ||
        quantCryptoWeather == null ||
        quantEtfRotation == null;

    void reportErr(String code, String tag, Object e) {
      failed.add(tag);
      if (!silent) {
        DiagReporter.instance.recordWarn(module: 'capital_store', code: code, detail: '$e');
      }
    }

    try {
      final platformFuture = api.fetchQuantPlatform().then<QuantPlatformSnapshot?>((v) => v).catchError((Object e) {
        reportErr('QUANT_PLATFORM_ERR', 'platform', e);
        return quantPlatform;
      });
      if (!shouldFetchSlow) {
        final plat = await platformFuture;
        if (!_disposed) {
          quantPlatform = plat;
        }
        return failed;
      }

      final slowStartFailed = failed.length;
      final results = await Future.wait([
        platformFuture,
        api.fetchQuantSignals(horizon: signalHorizonDays).then<QuantSignalsPayload?>((v) => v).catchError((Object e) {
          reportErr('QUANT_SIGNALS_ERR', 'signals', e);
          return quantSignals;
        }),
        api.fetchQuantEod().catchError((Object e) {
          reportErr('QUANT_EOD_ERR', 'eod', e);
          return quantEodReports;
        }),
        api.fetchQuantStrategies().then<QuantStrategiesPayload?>((v) => v).catchError((Object e) {
          reportErr('QUANT_STRATEGIES_ERR', 'strategies', e);
          return quantStrategies;
        }),
        api.fetchQuantConnectors().catchError((Object e) {
          reportErr('QUANT_CONNECTORS_ERR', 'connectors', e);
          return quantConnectors;
        }),
        api.fetchQuantCryptoWeather().then<QuantCryptoWeatherPayload?>((v) => v).catchError((Object e) {
          reportErr('CRYPTO_WEATHER_ERR', 'crypto_weather', e);
          return quantCryptoWeather;
        }),
        api.fetchQuantEtfRotation().then<QuantEtfRotationPayload?>((v) => v).catchError((Object e) {
          reportErr('ETF_ROTATION_ERR', 'etf_rotation', e);
          return quantEtfRotation;
        }),
      ]);
      if (_disposed) return failed;
      quantPlatform = results[0] as QuantPlatformSnapshot?;
      quantSignals = results[1] as QuantSignalsPayload?;
      quantEodReports = results[2] as List<QuantEodReport>;
      quantStrategies = results[3] as QuantStrategiesPayload?;
      quantConnectors = results[4] as List<QuantConnectorSummary>;
      quantCryptoWeather = results[5] as QuantCryptoWeatherPayload?;
      quantEtfRotation = results[6] as QuantEtfRotationPayload?;
      if (failed.length == slowStartFailed) {
        _lastSlowQuantExtrasAt = DateTime.now();
      }
    } catch (e) {
      reportErr('QUANT_EXTRAS_ERR', 'extras', e);
    }
    return failed;
  }

  Future<void> refreshCryptoWeather({bool force = true}) async {
    if (_disposed || loadingCryptoWeather || api.baseUrl.trim().isEmpty) return;
    loadingCryptoWeather = true;
    _safeNotify();
    try {
      final res = await api.fetchQuantCryptoWeather(force: force);
      if (!_disposed) {
        quantCryptoWeather = res;
      }
    } catch (e) {
      DiagReporter.instance.recordWarn(module: 'capital_store', code: 'CRYPTO_WEATHER_ERR', detail: '$e');
    } finally {
      if (!_disposed) {
        loadingCryptoWeather = false;
        _safeNotify();
      }
    }
  }

  void setSelectedEtfStrategy(String id) {
    final trimmed = id.trim();
    if (trimmed.isEmpty || selectedEtfStrategyId == trimmed) return;
    selectedEtfStrategyId = trimmed;
    _safeNotify();
  }

  Future<void> refreshEtfRotation({bool force = true}) async {
    if (_disposed || loadingEtfRotation || api.baseUrl.trim().isEmpty) return;
    loadingEtfRotation = true;
    _safeNotify();
    try {
      final res = await api.fetchQuantEtfRotation(force: force);
      if (!_disposed) {
        quantEtfRotation = res;
      }
    } catch (e) {
      DiagReporter.instance.recordWarn(module: 'capital_store', code: 'ETF_ROTATION_ERR', detail: '$e');
    } finally {
      if (!_disposed) {
        loadingEtfRotation = false;
        _safeNotify();
      }
    }
  }

  Future<void> rebalanceEtfRotation({String strategy = ''}) async {
    if (_disposed || rebalancingEtfRotation || api.baseUrl.trim().isEmpty) return;
    rebalancingEtfRotation = true;
    _safeNotify();
    try {
      final res = await api.rebalanceQuantEtfRotation(strategy: strategy);
      if (!_disposed) {
        quantEtfRotation = res;
      }
    } finally {
      if (!_disposed) {
        rebalancingEtfRotation = false;
        _safeNotify();
      }
    }
  }

  Future<void> refreshQuantSilent() async {
    if (_disposed || mutatingQuant || _quantSilentRefreshing || api.baseUrl.trim().isEmpty) return;
    _quantSilentRefreshing = true;
    try {
      final res = await api.fetchQuantOverview();
      if (_disposed) return;
      quantData = res;
      lastQuantSyncAt = DateTime.now();
      final failed = await _syncQuantPlatformExtras(includeSlow: false, silent: true);
      if (failed.isEmpty) {
        _consecutiveSilentQuantFailures = 0;
      } else {
        _consecutiveSilentQuantFailures++;
        if (_consecutiveSilentQuantFailures >= 2) {
          DiagReporter.instance.recordWarn(
            module: 'capital_store',
            code: 'QUANT_SILENT_SYNC_ERR',
            detail: 'consecutive=$_consecutiveSilentQuantFailures failed=${failed.join(',')}',
          );
        }
      }
      _safeNotify();
    } catch (e) {
      _consecutiveSilentQuantFailures++;
      if (_consecutiveSilentQuantFailures >= 2) {
        DiagReporter.instance.recordWarn(
          module: 'capital_store',
          code: 'QUANT_REFRESH_ERR',
          detail: 'consecutive=$_consecutiveSilentQuantFailures $e',
        );
      }
    } finally {
      _quantSilentRefreshing = false;
    }
  }

  Future<void> saveQuantRisk(QuantRiskPolicy next) async {
    _quantMutationCount++;
    _safeNotify();
    try {
      await api.updateQuantRisk(next);
      quantData = await api.fetchQuantOverview();
      await _syncQuantPlatformExtras();
    } finally {
      if (!_disposed) {
        if (_quantMutationCount > 0) _quantMutationCount--;
        _safeNotify();
      }
    }
  }

  Future<void> toggleQuantKillSwitch(bool active) async {
    _quantMutationCount++;
    _safeNotify();
    try {
      await api.setQuantKillSwitch(active);
      quantData = await api.fetchQuantOverview();
      await _syncQuantPlatformExtras();
    } finally {
      if (!_disposed) {
        if (_quantMutationCount > 0) _quantMutationCount--;
        _safeNotify();
      }
    }
  }

  Future<void> controlQuantEngine(String action) async {
    _quantMutationCount++;
    _safeNotify();
    try {
      await api.sendQuantControl(action);
      quantData = await api.fetchQuantOverview();
      await _syncQuantPlatformExtras();
    } finally {
      if (!_disposed) {
        if (_quantMutationCount > 0) _quantMutationCount--;
        _safeNotify();
      }
    }
  }

  Future<void> approveOrderIntent(String intentId, {double? currentPrice}) async {
    _quantMutationCount++;
    _safeNotify();
    try {
      await api.approveOrderIntent(intentId, currentPrice: currentPrice);
      await _syncQuantPlatformExtras();
    } finally {
      if (!_disposed) {
        if (_quantMutationCount > 0) _quantMutationCount--;
        _safeNotify();
      }
    }
  }

  Future<void> rejectOrderIntent(String intentId, {String reason = ''}) async {
    _quantMutationCount++;
    _safeNotify();
    try {
      await api.rejectOrderIntent(intentId, reason: reason);
      await _syncQuantPlatformExtras();
    } finally {
      if (!_disposed) {
        if (_quantMutationCount > 0) _quantMutationCount--;
        _safeNotify();
      }
    }
  }

  Future<void> toggleHASafeMode(bool active, {String reason = ''}) async {
    _quantMutationCount++;
    _safeNotify();
    try {
      await api.setQuantHASafeMode(active, reason: reason);
      await _syncQuantPlatformExtras();
    } finally {
      if (!_disposed) {
        if (_quantMutationCount > 0) _quantMutationCount--;
        _safeNotify();
      }
    }
  }

  Future<int> triggerReconcile() async {
    _quantMutationCount++;
    _safeNotify();
    try {
      final count = await api.triggerQuantReconcile();
      await _syncQuantPlatformExtras();
      return count;
    } finally {
      if (!_disposed) {
        if (_quantMutationCount > 0) _quantMutationCount--;
        _safeNotify();
      }
    }
  }

  Future<void> setSignalHorizon(int days) async {
    if (days != 1 && days != 5 && days != 20) return;
    signalHorizonDays = days;
    _safeNotify();
    try {
      quantSignals = await api.fetchQuantSignals(horizon: days);
      _safeNotify();
    } catch (e) {
      DiagReporter.instance.recordWarn(module: 'capital_store', code: 'SIGNAL_HORIZON_ERR', detail: '$e');
    }
  }

  void setQuantMarket(String market, {String? initialSymbol}) {
    final m = market.trim().toUpperCase();
    if (!const {'ALL', 'CN', 'HK', 'US', 'CRYPTO'}.contains(m)) return;
    final targetInit = initialSymbol?.trim().toUpperCase() ?? '';
    if (selectedQuantMarket == m) {
      if (targetInit.isNotEmpty) {
        unawaited(loadSymbolQuote(targetInit));
      }
      return;
    }
    selectedQuantMarket = m;
    final defaultSym = targetInit.isNotEmpty
        ? targetInit
        : switch (m) {
            'CN' => 'CN:600519.SH',
            'HK' => 'HK:00700.HK',
            'US' => 'US:AAPL.US',
            'CRYPTO' => 'CRYPTO:BTC/USDT',
            _ => selectedQuoteSymbol,
          };
    _safeNotify();
    if (m != 'ALL' || targetInit.isNotEmpty) {
      unawaited(loadSymbolQuote(defaultSym));
    }
  }

  Future<void> loadSymbolQuote(String symbol, {String? timeframe}) async {
    final sym = symbol.trim().toUpperCase();
    if (sym.isEmpty) return;
    final tf = (timeframe ?? selectedBarTimeframe).trim().toLowerCase();
    final epoch = ++_quoteLoadEpoch;
    final symbolChanged = selectedQuoteSymbol != sym;
    final needResonance = symbolChanged ||
        lastResonance == null ||
        lastResonance!.symbol.toUpperCase() != sym;
    selectedQuoteSymbol = sym;
    selectedBarTimeframe = tf;
    if (symbolChanged || selectedSymbolBarsSymbol != sym) {
      selectedSymbolBars = [];
      selectedSymbolBarsSymbol = '';
      lastResonance = null;
    }
    loadingSymbolBars = true;
    _safeNotify();
    try {
      final bars = await api.fetchMarketBars(sym, timeframe: tf, limit: 500);
      if (!_disposed && epoch == _quoteLoadEpoch && selectedQuoteSymbol == sym && selectedBarTimeframe == tf) {
        selectedSymbolBars = bars;
        selectedSymbolBarsSymbol = sym;
        loadingSymbolBars = false;
        _safeNotify();
      }
    } catch (e) {
      DiagReporter.instance.recordWarn(module: 'capital_store', code: 'BARS_LOAD_ERR', symbol: sym, detail: '$e');
      if (!_disposed && epoch == _quoteLoadEpoch && selectedQuoteSymbol == sym) {
        selectedSymbolBars = [];
        selectedSymbolBarsSymbol = '';
        loadingSymbolBars = false;
        _safeNotify();
      }
    }
    if (needResonance && !_disposed && epoch == _quoteLoadEpoch && api.baseUrl.trim().isNotEmpty) {
      try {
        final rep = await api.fetchQuantResonance(sym);
        if (!_disposed && epoch == _quoteLoadEpoch && selectedQuoteSymbol == sym) {
          lastResonance = rep;
          _safeNotify();
        }
      } catch (e) {
        DiagReporter.instance.recordWarn(module: 'capital_store', code: 'RESONANCE_ERR', symbol: sym, detail: '$e');
      }
    }
  }

  Future<void> activateMarketStrategy(String market, String strategyId) async {
    _quantMutationCount++;
    _safeNotify();
    try {
      await api.activateMarketStrategy(market, strategyId);
      quantStrategies = await api.fetchQuantStrategies();
    } finally {
      if (!_disposed) {
        if (_quantMutationCount > 0) _quantMutationCount--;
        _safeNotify();
      }
    }
  }

  Future<void> toggleMarketStrategy(String market, String strategyId, bool enabled) async {
    _quantMutationCount++;
    _safeNotify();
    try {
      await api.toggleMarketStrategy(market, strategyId, enabled);
      quantStrategies = await api.fetchQuantStrategies();
    } finally {
      if (!_disposed) {
        if (_quantMutationCount > 0) _quantMutationCount--;
        _safeNotify();
      }
    }
  }

  Future<List<QuantConnectorSummary>> loadQuantConnectors() async {
    final list = await api.fetchQuantConnectors();
    if (!_disposed) {
      quantConnectors = list;
      _safeNotify();
    }
    return list;
  }

  Future<QuantConnectorSummary> saveQuantConnector(
    String broker,
    Map<String, dynamic> body,
  ) async {
    final saved = await api.saveQuantConnector(broker, body);
    if (!_disposed) {
      await Future.wait([
        loadQuantConnectors(),
        refreshQuantSilent(),
      ]);
    }
    return saved;
  }

  Future<QuantConnectorTestResult> testQuantConnector(
    String broker, {
    Map<String, dynamic>? body,
  }) {
    return api.testQuantConnector(broker, body: body);
  }

  Future<Map<String, dynamic>> syncFutuSubscriptions() async {
    final res = await api.syncFutuSubscriptions();
    if (!_disposed) {
      await loadQuantConnectors();
    }
    return res;
  }

  Future<QuantResonanceReport> queryResonance(String symbol) async {
    loadingResonance = true;
    _safeNotify();
    try {
      final rep = await api.fetchQuantResonance(symbol);
      if (!_disposed) {
        lastResonance = rep;
      }
      return rep;
    } finally {
      if (!_disposed) {
        loadingResonance = false;
        _safeNotify();
      }
    }
  }

  Future<QuantOrderIntent> proposeOrderIntent({
    required String accountId,
    required String symbol,
    required String side,
    required double refPrice,
    required double stopLoss,
    double? qty,
    String rationale = '',
  }) async {
    _quantMutationCount++;
    _safeNotify();
    try {
      final created = await api.proposeOrderIntent(
        accountId: accountId,
        symbol: symbol,
        side: side,
        refPrice: refPrice,
        stopLoss: stopLoss,
        qty: qty,
        rationale: rationale,
      );
      await _syncQuantPlatformExtras();
      return created;
    } finally {
      if (!_disposed) {
        if (_quantMutationCount > 0) _quantMutationCount--;
        _safeNotify();
      }
    }
  }

  Future<void> selectUSStock(String symbol) async {
    final sym = symbol.trim().toUpperCase();
    if (sym.isEmpty) return;
    selectedUSSymbol = sym;
    loadingUSStock = true;
    usStockHoldings = [];
    _safeNotify();
    try {
      final list = await api.fetchCapitalUSStock(sym);
      if (_disposed || selectedUSSymbol != sym) return;
      usStockHoldings = list;
    } catch (e) {
      DiagReporter.instance.recordWarn(module: 'capital_store', code: 'US_STOCK_ERR', symbol: sym, detail: '$e');
    } finally {
      if (!_disposed && selectedUSSymbol == sym) {
        loadingUSStock = false;
        _safeNotify();
      }
    }
  }

  Future<void> addWatchItem({
    required String market,
    required String code,
    required String name,
    String category = '',
  }) async {
    await api.addCapitalWatchItem(
      market: market,
      code: code,
      name: name,
      category: category,
    );
    watchlist = await api.fetchCapitalWatchlist();
    // Invalidate corresponding market list so newly added target appears on switch
    if (market == 'cn_etf') cnData = null;
    if (market == 'hk_stock') hkData = null;
    if (market == 'us_inst') usData = null;
    _safeNotify();
  }

  Future<void> deleteWatchItem({required String market, required String code}) async {
    await api.deleteCapitalWatchItem(market: market, code: code);
    watchlist = await api.fetchCapitalWatchlist();
    if (market == 'cn_etf') cnData = null;
    if (market == 'hk_stock') hkData = null;
    if (market == 'us_inst') usData = null;
    _safeNotify();
  }

  Future<void> triggerSync(String market) async {
    if (triggeringSync) return;
    triggeringSync = true;
    _safeNotify();
    try {
      await api.triggerCapitalSync(market);
      overview = await api.fetchCapitalOverview();
      _startProgressPolling();
    } finally {
      if (!_disposed) {
        triggeringSync = false;
        _safeNotify();
      }
    }
  }

  void _startProgressPolling() {
    if (_progressTimer != null && _progressTimer!.isActive) return;
    _progressTimer = Timer.periodic(const Duration(milliseconds: 2500), (_) async {
      if (_disposed) {
        _progressTimer?.cancel();
        return;
      }
      try {
        final ov = await api.fetchCapitalOverview();
        if (_disposed) return;
        overview = ov;
        _safeNotify();
        if (!ov.anySyncRunning) {
          _progressTimer?.cancel();
          _progressTimer = null;
          // Clear stale cached market payloads and reload current tab
          cnData = null;
          hkData = null;
          usData = null;
          await _loadMarketData(activeTab);
          _safeNotify();
        }
      } catch (e) {
        DiagReporter.instance.recordWarn(module: 'capital_store', code: 'SYNC_POLL_ERR', detail: '$e');
      }
    });
  }

  void reset() {
    _progressTimer?.cancel();
    _progressTimer = null;
    _quoteLoadEpoch++;
    activeTab = CapitalMarketTab.cn;
    overview = null;
    cnData = null;
    hkData = null;
    usData = null;
    cryptoData = null;
    cryptoDetail = null;
    selectedCryptoSymbol = '';
    quantData = null;
    quantPlatform = null;
    quantSignals = null;
    quantEodReports = [];
    quantStrategies = null;
    quantConnectors = [];
    selectedQuantMarket = 'ALL';
    selectedSymbolBars = [];
    selectedSymbolBarsSymbol = '';
    lastResonance = null;
    lastQuantSyncAt = null;
    watchlist = [];
    selectedCNCode = '';
    cnDetail = null;
    selectedHKCode = '';
    hkDetail = null;
    selectedUSCIK = '';
    selectedUSReportDate = '';
    selectedUSAssetClass = 'EQUITY';
    usInstDetail = null;
    selectedUSSymbol = '';
    usStockHoldings = [];
    loadedOnce = false;
    loading = false;
    _quantMutationCount = 0;
    triggeringSync = false;
    error = null;
  }

  @override
  void dispose() {
    _disposed = true;
    _progressTimer?.cancel();
    super.dispose();
  }
}
