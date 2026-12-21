import 'dart:async';
import 'dart:io';

import 'api_client.dart';

class DiagEntryPayload {
  final int ts;
  final String level; // WARN | ERROR
  final String source; // client_win | client_android
  final String module;
  final String code;
  final String symbol;
  final String accountId;
  final int latencyMs;
  final String detail;

  const DiagEntryPayload({
    required this.ts,
    required this.level,
    required this.source,
    required this.module,
    required this.code,
    this.symbol = '',
    this.accountId = '',
    this.latencyMs = 0,
    required this.detail,
  });

  Map<String, dynamic> toJson() => {
        'ts': ts,
        'level': level,
        'source': source,
        'module': module,
        'code': code,
        if (symbol.isNotEmpty) 'symbol': symbol,
        if (accountId.isNotEmpty) 'account_id': accountId,
        if (latencyMs > 0) 'latency_ms': latencyMs,
        'detail': detail,
      };
}

class DiagGroupSummary {
  final String source;
  final String module;
  final String code;
  final String level;
  final int count;
  final int firstTs;
  final int lastTs;
  final List<DiagEntryPayload> samples;

  const DiagGroupSummary({
    required this.source,
    required this.module,
    required this.code,
    required this.level,
    required this.count,
    required this.firstTs,
    required this.lastTs,
    required this.samples,
  });

  factory DiagGroupSummary.fromJson(Map<String, dynamic> json) {
    final rawSamples = (json['samples'] as List?) ?? const [];
    return DiagGroupSummary(
      source: (json['source'] ?? '').toString(),
      module: (json['module'] ?? '').toString(),
      code: (json['code'] ?? '').toString(),
      level: (json['level'] ?? 'WARN').toString(),
      count: (json['count'] as num?)?.toInt() ?? 0,
      firstTs: (json['first_ts'] as num?)?.toInt() ?? 0,
      lastTs: (json['last_ts'] as num?)?.toInt() ?? 0,
      samples: rawSamples
          .whereType<Map<String, dynamic>>()
          .map((m) => DiagEntryPayload(
                ts: (m['ts'] as num?)?.toInt() ?? 0,
                level: (m['level'] ?? 'WARN').toString(),
                source: (m['source'] ?? '').toString(),
                module: (m['module'] ?? '').toString(),
                code: (m['code'] ?? '').toString(),
                symbol: (m['symbol'] ?? '').toString(),
                accountId: (m['account_id'] ?? '').toString(),
                latencyMs: (m['latency_ms'] as num?)?.toInt() ?? 0,
                detail: (m['detail'] ?? '').toString(),
              ))
          .toList(),
    );
  }
}

class DiagSummaryPayload {
  final int hours;
  final int generatedAt;
  final int errorCount;
  final int warnCount;
  final List<DiagGroupSummary> groups;

  const DiagSummaryPayload({
    required this.hours,
    required this.generatedAt,
    required this.errorCount,
    required this.warnCount,
    required this.groups,
  });

  factory DiagSummaryPayload.fromJson(Map<String, dynamic> json) {
    final rawGroups = (json['groups'] as List?) ?? const [];
    return DiagSummaryPayload(
      hours: (json['hours'] as num?)?.toInt() ?? 24,
      generatedAt: (json['generated_at'] as num?)?.toInt() ?? 0,
      errorCount: (json['error_count'] as num?)?.toInt() ?? 0,
      warnCount: (json['warn_count'] as num?)?.toInt() ?? 0,
      groups: rawGroups.whereType<Map<String, dynamic>>().map(DiagGroupSummary.fromJson).toList(),
    );
  }
}

/// Lightweight batched client diagnostic reporter with 60s deduplication per (module, code).
/// Never leaves an active timer when the queue is empty and swallows upload failures safely.
class DiagReporter {
  DiagReporter._();
  static final DiagReporter instance = DiagReporter._();

  static const int _flushBatchSize = 5;
  static const int _maxQueueSize = 40;
  static const Duration _flushInterval = Duration(seconds: 15);
  static const Duration _dedupeWindow = Duration(seconds: 60);

  IntelApiClient? _api;
  final List<DiagEntryPayload> _queue = <DiagEntryPayload>[];
  final Map<String, DateTime> _lastSentByKey = <String, DateTime>{};
  final Map<String, int> _suppressedCounts = <String, int>{};
  Timer? _flushTimer;
  bool _flushing = false;

  void configure(IntelApiClient? api) {
    _api = api;
  }

  String get _sourceTag {
    try {
      return Platform.isAndroid ? 'client_android' : 'client_win';
    } catch (_) {
      return 'client_win';
    }
  }

  void recordWarn({
    required String module,
    required String code,
    required String detail,
    String symbol = '',
    String accountId = '',
  }) {
    _record(
      level: 'WARN',
      module: module,
      code: code,
      detail: detail,
      symbol: symbol,
      accountId: accountId,
    );
  }

  void recordError({
    required String module,
    required String code,
    required String detail,
    String symbol = '',
    String accountId = '',
  }) {
    _record(
      level: 'ERROR',
      module: module,
      code: code,
      detail: detail,
      symbol: symbol,
      accountId: accountId,
    );
  }

  void _record({
    required String level,
    required String module,
    required String code,
    required String detail,
    String symbol = '',
    String accountId = '',
  }) {
    if (_api == null) return;
    final key = '${module.toLowerCase()}|${code.toUpperCase()}';
    final now = DateTime.now();
    final prev = _lastSentByKey[key];
    if (prev != null && now.difference(prev) < _dedupeWindow) {
      _suppressedCounts[key] = (_suppressedCounts[key] ?? 0) + 1;
      return;
    }
    final suppressed = _suppressedCounts.remove(key) ?? 0;
    _lastSentByKey[key] = now;
    var msg = detail.trim();
    if (msg.length > 360) msg = '${msg.substring(0, 359)}…';
    if (suppressed > 0) {
      msg = '$msg (+$suppressed suppressed)';
    }
    if (_queue.length >= _maxQueueSize) {
      _queue.removeAt(0);
    }
    _queue.add(DiagEntryPayload(
      ts: now.millisecondsSinceEpoch ~/ 1000,
      level: level,
      source: _sourceTag,
      module: module,
      code: code,
      symbol: symbol,
      accountId: accountId,
      detail: msg,
    ));
    if (_queue.length >= _flushBatchSize) {
      unawaited(flushNow());
    } else {
      _flushTimer ??= Timer(_flushInterval, () {
        _flushTimer = null;
        unawaited(flushNow());
      });
    }
  }

  Future<void> flushNow() async {
    _flushTimer?.cancel();
    _flushTimer = null;
    final api = _api;
    if (_flushing || api == null || _queue.isEmpty) return;
    if (api.baseUrl.trim().isEmpty || api.apiToken.trim().isEmpty) {
      return;
    }
    _flushing = true;
    final batch = _queue.take(20).toList();
    _queue.removeRange(0, batch.length);
    try {
      await api.postClientDiag(batch);
    } catch (_) {
      // Never trigger recursive diagnostics on upload failure.
    } finally {
      _flushing = false;
      if (_queue.isNotEmpty) {
        _flushTimer ??= Timer(_flushInterval, () {
          _flushTimer = null;
          unawaited(flushNow());
        });
      }
    }
  }

  void resetForTest() {
    _flushTimer?.cancel();
    _flushTimer = null;
    _api = null;
    _queue.clear();
    _lastSentByKey.clear();
    _suppressedCounts.clear();
    _flushing = false;
  }
}
