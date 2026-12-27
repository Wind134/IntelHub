import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:http/http.dart' as http;
import 'package:web_socket_channel/io.dart';
import 'package:web_socket_channel/web_socket_channel.dart';

import 'capital_models.dart';
import 'diag_reporter.dart';
import 'models.dart';
import 'quant_models.dart';
import 'url_safety.dart';

class IntelApiClient {
  String baseUrl;
  String apiToken;
  final http.Client _http = http.Client();

  IntelApiClient({required this.baseUrl, required this.apiToken});

  void close() => _http.close();

  String get _cleanBase => baseUrl.trim().replaceAll(RegExp(r'/+$'), '');

  String _encodeEventCode(String code) {
    final trimmed = code.trim();
    if (!isValidEventCode(trimmed)) {
      throw FormatException('非法的事件编号：$code');
    }
    return Uri.encodeComponent(trimmed);
  }

  Map<String, String> get _headers => {
        'Content-Type': 'application/json',
        if (apiToken.trim().isNotEmpty) 'Authorization': 'Bearer ${apiToken.trim()}',
      };

  String _extractErrorMessage(http.Response resp) {
    final raw = resp.body.trim();
    if (raw.isNotEmpty) {
      try {
        final decoded = jsonDecode(raw);
        if (decoded is Map<String, dynamic> && decoded['error'] != null) {
          final err = decoded['error'].toString().trim();
          if (err.isNotEmpty) return err;
        }
      } catch (_) {}
      if (raw.startsWith('<') || raw.toLowerCase().contains('<html')) {
        return '网关或服务端暂时不可用 (HTTP ${resp.statusCode})';
      }
      final clean = raw.replaceAll(RegExp(r'\s+'), ' ');
      return 'HTTP ${resp.statusCode}: ${clean.length > 120 ? "${clean.substring(0, 120)}…" : clean}';
    }
    return 'HTTP ${resp.statusCode}';
  }

  Map<String, dynamic> _decodeJsonObject(http.Response resp) {
    try {
      final decoded = jsonDecode(resp.body);
      if (decoded is Map<String, dynamic>) return decoded;
    } catch (_) {}
    throw HttpException(_extractErrorMessage(resp));
  }

  Future<bool> checkHealth() async {
    if (_cleanBase.isEmpty) return false;
    final resp = await _http.get(Uri.parse('$_cleanBase/api/v1/health')).timeout(const Duration(seconds: 6));
    return resp.statusCode == 200;
  }

  Future<Map<String, dynamic>> fetchAuthStatus(String serverUrl) async {
    final clean = serverUrl.trim().replaceAll(RegExp(r'/+$'), '');
    final resp = await _http
        .get(Uri.parse('$clean/api/v1/auth/status'))
        .timeout(const Duration(seconds: 8));
    if (resp.statusCode != 200) {
      throw HttpException(_extractErrorMessage(resp));
    }
    return _decodeJsonObject(resp);
  }

  Future<Map<String, dynamic>> registerAccount({
    required String serverUrl,
    required String username,
    String email = '',
    required String password,
    required String setupKey,
    required String deviceName,
    required String platform,
  }) async {
    final clean = serverUrl.trim().replaceAll(RegExp(r'/+$'), '');
    final resp = await _http
        .post(
          Uri.parse('$clean/api/v1/auth/register'),
          headers: const {'Content-Type': 'application/json'},
          body: jsonEncode({
            'username': username.trim(),
            'display_name': username.trim(),
            'email': email.trim(),
            'password': password,
            'setup_key': setupKey.trim(),
            'device_name': deviceName,
            'platform': platform,
          }),
        )
        .timeout(const Duration(seconds: 15));
    if (resp.statusCode != 200) {
      throw HttpException(_extractErrorMessage(resp));
    }
    return _decodeJsonObject(resp);
  }

  Future<Map<String, dynamic>> loginAccount({
    required String serverUrl,
    required String username,
    required String password,
    required String deviceName,
    required String platform,
  }) async {
    final clean = serverUrl.trim().replaceAll(RegExp(r'/+$'), '');
    final resp = await _http
        .post(
          Uri.parse('$clean/api/v1/auth/login'),
          headers: const {'Content-Type': 'application/json'},
          body: jsonEncode({
            'username': username.trim(),
            'password': password,
            'device_name': deviceName,
            'platform': platform,
          }),
        )
        .timeout(const Duration(seconds: 15));
    if (resp.statusCode != 200) {
      throw HttpException(_extractErrorMessage(resp));
    }
    return _decodeJsonObject(resp);
  }

  Future<void> logoutAccount() async {
    if (_cleanBase.isEmpty) return;
    try {
      await _http
          .post(Uri.parse('$_cleanBase/api/v1/auth/logout'), headers: _headers)
          .timeout(const Duration(seconds: 8));
    } catch (e) {
      DiagReporter.instance.recordWarn(
        module: 'api_client',
        code: 'LOGOUT_ERR',
        detail: '$e',
      );
    }
  }

  Future<Map<String, dynamic>> fetchAuthMe() async {
    final resp = await _http
        .get(Uri.parse('$_cleanBase/api/v1/auth/me'), headers: _headers)
        .timeout(const Duration(seconds: 10));
    if (resp.statusCode == 401) {
      throw const HttpException('401');
    }
    if (resp.statusCode != 200) {
      throw HttpException(_extractErrorMessage(resp));
    }
    return _decodeJsonObject(resp);
  }

  Future<void> updateEncryptedPreferences(Map<String, dynamic> prefs) async {
    if (_cleanBase.isEmpty) return;
    final resp = await _http
        .put(
          Uri.parse('$_cleanBase/api/v1/auth/preferences'),
          headers: _headers,
          body: jsonEncode(prefs),
        )
        .timeout(const Duration(seconds: 10));
    if (resp.statusCode != 200) {
      throw HttpException(_extractErrorMessage(resp));
    }
  }

  Future<void> changePassword({
    required String oldPassword,
    required String newPassword,
  }) async {
    final resp = await _http
        .post(
          Uri.parse('$_cleanBase/api/v1/auth/change-password'),
          headers: _headers,
          body: jsonEncode({
            'old_password': oldPassword,
            'new_password': newPassword,
          }),
        )
        .timeout(const Duration(seconds: 12));
    if (resp.statusCode != 200) {
      throw HttpException(_extractErrorMessage(resp));
    }
  }

  Future<String> sendBindEmailCode({required String email}) async {
    final resp = await _http
        .post(
          Uri.parse('$_cleanBase/api/v1/auth/email/send-code'),
          headers: _headers,
          body: jsonEncode({'email': email.trim()}),
        )
        .timeout(const Duration(seconds: 18));
    if (resp.statusCode != 200) {
      throw HttpException(_extractErrorMessage(resp));
    }
    final data = _decodeJsonObject(resp);
    return (data['message'] as String?) ?? '验证码已发送，请查收邮件';
  }

  Future<Map<String, dynamic>> confirmBindEmail({
    required String email,
    required String code,
  }) async {
    final resp = await _http
        .post(
          Uri.parse('$_cleanBase/api/v1/auth/email/confirm'),
          headers: _headers,
          body: jsonEncode({
            'email': email.trim(),
            'code': code.trim(),
          }),
        )
        .timeout(const Duration(seconds: 12));
    if (resp.statusCode != 200) {
      throw HttpException(_extractErrorMessage(resp));
    }
    return _decodeJsonObject(resp);
  }

  Future<String> requestPasswordReset({
    required String serverUrl,
    required String identifier,
  }) async {
    final clean = serverUrl.trim().replaceAll(RegExp(r'/+$'), '');
    final resp = await _http
        .post(
          Uri.parse('$clean/api/v1/auth/password-reset/request'),
          headers: const {'Content-Type': 'application/json'},
          body: jsonEncode({'identifier': identifier.trim()}),
        )
        .timeout(const Duration(seconds: 18));
    if (resp.statusCode != 200) {
      throw HttpException(_extractErrorMessage(resp));
    }
    final data = _decodeJsonObject(resp);
    return (data['message'] as String?) ?? '重置验证码已发送，请查收邮件';
  }

  Future<String> confirmPasswordReset({
    required String serverUrl,
    required String identifier,
    required String code,
    required String newPassword,
  }) async {
    final clean = serverUrl.trim().replaceAll(RegExp(r'/+$'), '');
    final resp = await _http
        .post(
          Uri.parse('$clean/api/v1/auth/password-reset/confirm'),
          headers: const {'Content-Type': 'application/json'},
          body: jsonEncode({
            'identifier': identifier.trim(),
            'code': code.trim(),
            'new_password': newPassword,
          }),
        )
        .timeout(const Duration(seconds: 15));
    if (resp.statusCode != 200) {
      throw HttpException(_extractErrorMessage(resp));
    }
    final data = _decodeJsonObject(resp);
    return (data['message'] as String?) ?? '密码已重置，请使用新密码登录';
  }

  Future<List<IntelEvent>> fetchEvents({
    String? query,
    List<String>? categories,
    int? minScore,
    int? maxScore,
    int? fromTs,
    int? toTs,
    String? entity,
    bool bookmarkedOnly = false,
    bool primaryOnly = false,
    String sort = 'time_desc',
    int? beforeId,
    int? afterId,
    int limit = 50,
  }) async {
    final params = <String, String>{
      'limit': '$limit',
      'sort': sort,
    };
    if (query != null && query.trim().isNotEmpty) params['q'] = query.trim();
    if (categories != null && categories.isNotEmpty) params['categories'] = categories.join(',');
    if (minScore != null && minScore > 0) params['min_score'] = '$minScore';
    if (maxScore != null && maxScore > 0) params['max_score'] = '$maxScore';
    if (fromTs != null && fromTs > 0) params['from_ts'] = '$fromTs';
    if (toTs != null && toTs > 0) params['to_ts'] = '$toTs';
    if (entity != null && entity.trim().isNotEmpty) params['entity'] = entity.trim();
    if (bookmarkedOnly) params['bookmarked_only'] = '1';
    if (primaryOnly) params['primary_only'] = '1';
    if (beforeId != null && beforeId > 0) params['before_id'] = '$beforeId';
    if (afterId != null && afterId > 0) params['after_id'] = '$afterId';

    final path = (query != null && query.trim().isNotEmpty) ? '/api/v1/events/search' : '/api/v1/events';
    final uri = Uri.parse('$_cleanBase$path').replace(queryParameters: params);
    final resp = await _http.get(uri, headers: _headers).timeout(const Duration(seconds: 12));
    if (resp.statusCode != 200) {
      throw HttpException(_extractErrorMessage(resp));
    }
    final data = _decodeJsonObject(resp);
    final list = (data['items'] as List?) ?? const [];
    return list.map((e) => IntelEvent.fromJson(e as Map<String, dynamic>)).toList();
  }

  Future<({IntelEvent event, List<EventThreadMsg> threads, List<IntelEvent> related})> fetchEventDetail(
      String code) async {
    final encodedCode = _encodeEventCode(code);
    final resp = await _http
        .get(Uri.parse('$_cleanBase/api/v1/events/$encodedCode'), headers: _headers)
        .timeout(const Duration(seconds: 12));
    if (resp.statusCode != 200) {
      throw HttpException(_extractErrorMessage(resp));
    }
    final data = _decodeJsonObject(resp);
    return (
      event: IntelEvent.fromJson(data['event'] as Map<String, dynamic>),
      threads: ((data['threads'] as List?) ?? const [])
          .map((e) => EventThreadMsg.fromJson(e as Map<String, dynamic>))
          .toList(),
      related: ((data['related'] as List?) ?? const [])
          .map((e) => IntelEvent.fromJson(e as Map<String, dynamic>))
          .toList(),
    );
  }

  /// Resolves a server-relative media path (e.g. `/api/v1/article-image?...`) against [baseUrl].
  String resolveMediaUrl(String pathOrUrl) {
    final trimmed = pathOrUrl.trim();
    if (trimmed.isEmpty) return '';
    if (trimmed.startsWith('http://') || trimmed.startsWith('https://')) {
      return trimmed;
    }
    if (trimmed.startsWith('/')) {
      return '$_cleanBase$trimmed';
    }
    return '$_cleanBase/$trimmed';
  }

  Future<EventArticle> fetchEventArticle(String code, {bool refresh = false}) async {
    final encodedCode = _encodeEventCode(code);
    final query = refresh ? '?refresh=1' : '';
    final resp = await _http
        .get(Uri.parse('$_cleanBase/api/v1/events/$encodedCode/article$query'), headers: _headers)
        .timeout(const Duration(seconds: 22));
    if (resp.statusCode != 200) {
      throw HttpException(_extractErrorMessage(resp));
    }
    return EventArticle.fromJson(_decodeJsonObject(resp));
  }

  Future<EventArticle> translateEventArticle(String code, {bool force = false}) async {
    final encodedCode = _encodeEventCode(code);
    final resp = await _http
        .post(
          Uri.parse('$_cleanBase/api/v1/events/$encodedCode/article/translate'),
          headers: _headers,
          body: jsonEncode({'force': force}),
        )
        .timeout(const Duration(seconds: 125));
    if (resp.statusCode != 200) {
      throw HttpException(_extractErrorMessage(resp));
    }
    return EventArticle.fromJson(_decodeJsonObject(resp));
  }

  Future<List<IntelEvent>> fetchEntityTimeline(String entity, {int? fromTs, int? toTs}) async {
    final params = <String, String>{'limit': '80'};
    if (fromTs != null && fromTs > 0) params['from_ts'] = '$fromTs';
    if (toTs != null && toTs > 0) params['to_ts'] = '$toTs';
    final uri = Uri.parse('$_cleanBase/api/v1/entities/${Uri.encodeComponent(entity)}/timeline')
        .replace(queryParameters: params);
    final resp = await _http.get(uri, headers: _headers).timeout(const Duration(seconds: 12));
    if (resp.statusCode != 200) throw HttpException(_extractErrorMessage(resp));
    final data = _decodeJsonObject(resp);
    return ((data['items'] as List?) ?? const [])
        .map((e) => IntelEvent.fromJson(e as Map<String, dynamic>))
        .toList();
  }

  Future<IntelEvent> setBookmark(String code, {required bool bookmarked, String? userNote}) async {
    final encodedCode = _encodeEventCode(code);
    final body = <String, dynamic>{'is_bookmarked': bookmarked};
    if (userNote != null) body['user_note'] = userNote;
    final resp = await _http
        .patch(Uri.parse('$_cleanBase/api/v1/events/$encodedCode/bookmark'), headers: _headers, body: jsonEncode(body))
        .timeout(const Duration(seconds: 10));
    if (resp.statusCode != 200) throw HttpException(_extractErrorMessage(resp));
    return IntelEvent.fromJson(_decodeJsonObject(resp));
  }

  Future<List<DailyDigest>> fetchDigests({String? month}) async {
    final params = <String, String>{'limit': '60'};
    if (month != null && month.isNotEmpty) params['month'] = month;
    final uri = Uri.parse('$_cleanBase/api/v1/digests').replace(queryParameters: params);
    final resp = await _http.get(uri, headers: _headers).timeout(const Duration(seconds: 12));
    if (resp.statusCode != 200) throw HttpException(_extractErrorMessage(resp));
    final data = _decodeJsonObject(resp);
    return ((data['items'] as List?) ?? const [])
        .map((e) => DailyDigest.fromJson(e as Map<String, dynamic>))
        .toList();
  }

  Future<DailyDigest> generateTodayDigest() async {
    final resp = await _http
        .post(Uri.parse('$_cleanBase/api/v1/digests/generate'), headers: _headers)
        .timeout(const Duration(seconds: 120));
    if (resp.statusCode != 200) throw HttpException(_extractErrorMessage(resp));
    return DailyDigest.fromJson(_decodeJsonObject(resp));
  }

  Future<NotificationPolicy> fetchNotificationPolicy() async {
    final resp = await _http
        .get(Uri.parse('$_cleanBase/api/v1/settings/notifications'), headers: _headers)
        .timeout(const Duration(seconds: 10));
    if (resp.statusCode != 200) throw HttpException(_extractErrorMessage(resp));
    return NotificationPolicy.fromJson(_decodeJsonObject(resp));
  }

  Future<NotificationPolicy> updateNotificationPolicy(NotificationPolicy policy) async {
    final resp = await _http
        .patch(
          Uri.parse('$_cleanBase/api/v1/settings/notifications'),
          headers: _headers,
          body: jsonEncode(policy.toJson()),
        )
        .timeout(const Duration(seconds: 10));
    if (resp.statusCode != 200) throw HttpException(_extractErrorMessage(resp));
    return NotificationPolicy.fromJson(_decodeJsonObject(resp));
  }

  Future<SystemOverview> fetchOverview({bool refreshQuota = false}) async {
    final uri = Uri.parse('$_cleanBase/api/v1/system/overview').replace(
      queryParameters: refreshQuota ? const {'refresh_quota': '1'} : null,
    );
    final resp = await _http.get(uri, headers: _headers).timeout(const Duration(seconds: 12));
    if (resp.statusCode != 200) throw HttpException(_extractErrorMessage(resp));
    return SystemOverview.fromJson(_decodeJsonObject(resp));
  }

  Future<ModelSettingsResponse> fetchModelSettings() async {
    final resp = await _http
        .get(Uri.parse('$_cleanBase/api/v1/settings/models'), headers: _headers)
        .timeout(const Duration(seconds: 10));
    if (resp.statusCode != 200) throw HttpException(_extractErrorMessage(resp));
    return ModelSettingsResponse.fromJson(_decodeJsonObject(resp));
  }

  Future<ModelSettingsResponse> updateModelSettings(ModelSelection sel) async {
    final resp = await _http
        .patch(
          Uri.parse('$_cleanBase/api/v1/settings/models'),
          headers: _headers,
          body: jsonEncode(sel.toJson()),
        )
        .timeout(const Duration(seconds: 10));
    if (resp.statusCode != 200) throw HttpException(_extractErrorMessage(resp));
    return ModelSettingsResponse.fromJson(_decodeJsonObject(resp));
  }

  Future<BudgetPolicy> fetchBudgetPolicy() async {
    final resp = await _http
        .get(Uri.parse('$_cleanBase/api/v1/settings/budget'), headers: _headers)
        .timeout(const Duration(seconds: 10));
    if (resp.statusCode != 200) throw HttpException(_extractErrorMessage(resp));
    return BudgetPolicy.fromJson(_decodeJsonObject(resp));
  }

  Future<BudgetPolicy> updateBudgetPolicy(BudgetPolicy policy) async {
    final resp = await _http
        .patch(
          Uri.parse('$_cleanBase/api/v1/settings/budget'),
          headers: _headers,
          body: jsonEncode(policy.toJson()),
        )
        .timeout(const Duration(seconds: 10));
    if (resp.statusCode != 200) throw HttpException(_extractErrorMessage(resp));
    return BudgetPolicy.fromJson(_decodeJsonObject(resp));
  }

  Future<bool> syncDevice({
    required String deviceId,
    required String deviceName,
    required String platform,
    required int minPushScore,
    List<String> categories = const ['finance', 'ai', 'bigtech', 'world'],
    String quietHours = '',
    String fcmToken = '',
  }) async {
    final resp = await _http
        .post(
          Uri.parse('$_cleanBase/api/v1/devices/sync'),
          headers: _headers,
          body: jsonEncode({
            'device_id': deviceId,
            'device_name': deviceName,
            'platform': platform,
            'min_push_score': minPushScore,
            'categories': categories,
            'quiet_hours': quietHours,
            'fcm_token': fcmToken,
          }),
        )
        .timeout(const Duration(seconds: 10));
    if (resp.statusCode != 200) {
      throw HttpException(_extractErrorMessage(resp));
    }
    final data = _decodeJsonObject(resp);
    return data['fcm_enabled'] == true;
  }

  Future<Map<String, dynamic>> testFcmPush({String deviceId = '', int delaySec = 5}) async {
    final resp = await _http
        .post(
          Uri.parse('$_cleanBase/api/v1/devices/test-fcm'),
          headers: _headers,
          body: jsonEncode({
            'device_id': deviceId,
            'delay_sec': delaySec,
          }),
        )
        .timeout(const Duration(seconds: 15));
    if (resp.statusCode != 200) {
      throw HttpException(_extractErrorMessage(resp));
    }
    return _decodeJsonObject(resp);
  }

  Future<List<StockWatchItem>> fetchStockWatchlist() async {
    final resp = await _http
        .get(Uri.parse('$_cleanBase/api/v1/watchlist/stocks'), headers: _headers)
        .timeout(const Duration(seconds: 10));
    if (resp.statusCode != 200) {
      throw HttpException(_extractErrorMessage(resp));
    }
    final data = _decodeJsonObject(resp);
    return ((data['items'] as List?) ?? const [])
        .whereType<Map>()
        .map((e) => StockWatchItem.fromJson(Map<String, dynamic>.from(e)))
        .toList();
  }

  Future<StockWatchItem> addStockWatchItem({
    required String symbol,
    String market = '',
    String name = '',
  }) async {
    final resp = await _http
        .post(
          Uri.parse('$_cleanBase/api/v1/watchlist/stocks'),
          headers: _headers,
          body: jsonEncode({
            'symbol': symbol.trim(),
            if (market.trim().isNotEmpty) 'market': market.trim(),
            if (name.trim().isNotEmpty) 'name': name.trim(),
          }),
        )
        .timeout(const Duration(seconds: 10));
    if (resp.statusCode != 200) {
      throw HttpException(_extractErrorMessage(resp));
    }
    return StockWatchItem.fromJson(_decodeJsonObject(resp));
  }

  Future<void> deleteStockWatchItem({required String market, required String symbol}) async {
    final m = Uri.encodeComponent(market.trim());
    final s = Uri.encodeComponent(symbol.trim());
    final resp = await _http
        .delete(Uri.parse('$_cleanBase/api/v1/watchlist/stocks/$m/$s'), headers: _headers)
        .timeout(const Duration(seconds: 10));
    if (resp.statusCode != 200) {
      throw HttpException(_extractErrorMessage(resp));
    }
  }

  /// Streams SSE token deltas using a dedicated fresh HTTP client per request (eliminates
  /// stale keep-alive socket drops after sleep / Wi-Fi↔5G switch) with automatic 1-time retry.
  Stream<String> streamAsk({
    required String endpointPath,
    required Map<String, dynamic> payload,
    void Function(String status)? onStatus,
  }) async* {
    const maxAttempts = 2;
    for (var attempt = 1; attempt <= maxAttempts; attempt++) {
      final streamClient = http.Client();
      var yieldedAny = false;
      try {
        final req = http.Request('POST', Uri.parse('$_cleanBase$endpointPath'));
        req.headers.addAll({
          ..._headers,
          'Accept': 'text/event-stream',
          'Cache-Control': 'no-cache',
          'Connection': 'close',
        });
        req.body = jsonEncode(payload);

        final resp = await streamClient.send(req).timeout(const Duration(seconds: 30));
        if (resp.statusCode != 200) {
          final errBody = await resp.stream.bytesToString().timeout(const Duration(seconds: 5), onTimeout: () => '');
          throw HttpException(_extractErrorMessage(http.Response(errBody, resp.statusCode)));
        }
        await for (final line in resp.stream.transform(utf8.decoder).transform(const LineSplitter())) {
          if (!line.startsWith('data:')) continue;
          final raw = line.substring(5).trim();
          if (raw.isEmpty) continue;
          try {
            final obj = jsonDecode(raw) as Map<String, dynamic>;
            if (obj['status'] is String) {
              onStatus?.call(obj['status'] as String);
            }
            if (obj['delta'] is String) {
              yieldedAny = true;
              yield obj['delta'] as String;
            }
            if (obj['error'] is String) {
              yieldedAny = true;
              yield '\n\n⚠️ ${obj['error']}';
            }
          } catch (e) {
            DiagReporter.instance.recordWarn(
              module: 'api_client',
              code: 'SSE_DECODE_ERR',
              detail: '$e',
            );
          }
        }
        return;
      } catch (e) {
        if (yieldedAny || attempt >= maxAttempts) {
          rethrow;
        }
        onStatus?.call('连接波动，正在自动重连重试…');
        await Future.delayed(const Duration(milliseconds: 1100));
      } finally {
        streamClient.close();
      }
    }
  }

  /// Opens a realtime WebSocket connection to /api/v1/stream with cursor replay.
  WebSocketChannel connectStream({int afterId = 0}) {
    var wsBase = _cleanBase;
    if (wsBase.startsWith('https://')) {
      wsBase = 'wss://${wsBase.substring(8)}';
    } else if (wsBase.startsWith('http://')) {
      wsBase = 'ws://${wsBase.substring(7)}';
    }
    final params = <String, String>{
      if (afterId > 0) 'after_id': '$afterId',
    };
    final uri = Uri.parse('$wsBase/api/v1/stream')
        .replace(queryParameters: params.isEmpty ? null : params);
    final headers = <String, dynamic>{
      if (apiToken.trim().isNotEmpty) 'Authorization': 'Bearer ${apiToken.trim()}',
    };
    return IOWebSocketChannel.connect(
      uri,
      headers: headers.isEmpty ? null : headers,
      pingInterval: const Duration(seconds: 25),
    );
  }

  // ---------------------------------------------------------------------------
  // Capital Flow API (/api/v1/capital/* mounted on main server)
  // ---------------------------------------------------------------------------

  Future<Map<String, dynamic>> _capitalGet(
    String path, {
    Map<String, String>? query,
  }) async {
    final uri = Uri.parse('$_cleanBase$path').replace(
      queryParameters: (query != null && query.isNotEmpty) ? query : null,
    );
    final resp = await _http.get(uri, headers: _headers).timeout(const Duration(seconds: 15));
    if (resp.statusCode != 200) {
      throw HttpException(_extractErrorMessage(resp));
    }
    return _decodeJsonObject(resp);
  }

  Future<CapitalOverview> fetchCapitalOverview() async {
    return CapitalOverview.fromJson(await _capitalGet('/api/v1/capital/overview'));
  }

  Future<CNETFsPayload> fetchCapitalCNETFs() async {
    return CNETFsPayload.fromJson(await _capitalGet('/api/v1/capital/cn/etfs'));
  }

  Future<CNETFDetailPayload> fetchCapitalCNETFDetail(String code) async {
    final safeCode = Uri.encodeComponent(code.trim());
    return CNETFDetailPayload.fromJson(await _capitalGet('/api/v1/capital/cn/etfs/$safeCode'));
  }

  Future<HKSouthboundPayload> fetchCapitalHKSouthbound() async {
    return HKSouthboundPayload.fromJson(await _capitalGet('/api/v1/capital/hk/southbound'));
  }

  Future<HKStockDetailPayload> fetchCapitalHKStockDetail(String code) async {
    final safeCode = Uri.encodeComponent(code.trim());
    return HKStockDetailPayload.fromJson(await _capitalGet('/api/v1/capital/hk/stocks/$safeCode'));
  }

  Future<CryptoOverviewPayload> fetchCapitalCryptoOverview() async {
    return CryptoOverviewPayload.fromJson(await _capitalGet('/api/v1/capital/crypto/overview'));
  }

  Future<CryptoSymbolDetailPayload> fetchCapitalCryptoDetail(String symbol) async {
    final safeSym = Uri.encodeComponent(symbol.trim().toUpperCase());
    return CryptoSymbolDetailPayload.fromJson(await _capitalGet('/api/v1/capital/crypto/$safeSym'));
  }

  Future<USOverviewPayload> fetchCapitalUSOverview() async {
    return USOverviewPayload.fromJson(await _capitalGet('/api/v1/capital/us/overview'));
  }

  Future<USInstitutionDetailPayload> fetchCapitalUSInstitution(
    String cik, {
    String? reportDate,
    String assetClass = 'EQUITY',
  }) async {
    final safeCik = Uri.encodeComponent(cik.trim());
    final query = <String, String>{
      'asset_class': assetClass,
      if (reportDate != null && reportDate.trim().isNotEmpty) 'report_date': reportDate.trim(),
    };
    return USInstitutionDetailPayload.fromJson(
      await _capitalGet('/api/v1/capital/us/institutions/$safeCik', query: query),
    );
  }

  Future<List<US13FHolding>> fetchCapitalUSStock(String symbol) async {
    final safeSym = Uri.encodeComponent(symbol.trim());
    final data = await _capitalGet('/api/v1/capital/us/stocks/$safeSym');
    return ((data['holdings'] as List?) ?? const [])
        .whereType<Map>()
        .map((e) => US13FHolding.fromJson(Map<String, dynamic>.from(e)))
        .toList();
  }

  Future<List<CapitalWatchItem>> fetchCapitalWatchlist({String? market}) async {
    final query = <String, String>{
      if (market != null && market.trim().isNotEmpty) 'market': market.trim(),
    };
    final data = await _capitalGet('/api/v1/capital/watchlist', query: query);
    return ((data['items'] as List?) ?? const [])
        .whereType<Map>()
        .map((e) => CapitalWatchItem.fromJson(Map<String, dynamic>.from(e)))
        .toList();
  }

  Future<void> addCapitalWatchItem({
    required String market,
    required String code,
    required String name,
    String category = '',
  }) async {
    final resp = await _http
        .post(
          Uri.parse('$_cleanBase/api/v1/capital/watchlist'),
          headers: _headers,
          body: jsonEncode({
            'market': market.trim(),
            'code': code.trim(),
            'name': name.trim(),
            'category': category.trim(),
          }),
        )
        .timeout(const Duration(seconds: 12));
    if (resp.statusCode != 200) {
      throw HttpException(_extractErrorMessage(resp));
    }
  }

  Future<void> deleteCapitalWatchItem({
    required String market,
    required String code,
  }) async {
    final safeMarket = Uri.encodeComponent(market.trim());
    final safeCode = Uri.encodeComponent(code.trim());
    final resp = await _http
        .delete(
          Uri.parse('$_cleanBase/api/v1/capital/watchlist/$safeMarket/$safeCode'),
          headers: _headers,
        )
        .timeout(const Duration(seconds: 12));
    if (resp.statusCode != 200) {
      throw HttpException(_extractErrorMessage(resp));
    }
  }

  Future<void> triggerCapitalSync(String market) async {
    final resp = await _http
        .post(
          Uri.parse('$_cleanBase/api/v1/capital/sync'),
          headers: _headers,
          body: jsonEncode({'market': market.trim().isEmpty ? 'all' : market.trim()}),
        )
        .timeout(const Duration(seconds: 12));
    if (resp.statusCode != 200 && resp.statusCode != 202) {
      throw HttpException(_extractErrorMessage(resp));
    }
  }

  // ---------------------------------------------------------------------------
  // Quant Sidecar Control Plane (/api/v1/quant/*)
  // ---------------------------------------------------------------------------

  Future<QuantOverviewPayload> fetchQuantOverview() async {
    return QuantOverviewPayload.fromJson(await _capitalGet('/api/v1/quant/overview'));
  }

  Future<QuantRiskPolicy> updateQuantRisk(QuantRiskPolicy policy) async {
    final resp = await _http
        .patch(
          Uri.parse('$_cleanBase/api/v1/quant/risk'),
          headers: _headers,
          body: jsonEncode(policy.toJson()),
        )
        .timeout(const Duration(seconds: 12));
    return QuantRiskPolicy.fromJson(_decodeJsonObject(resp));
  }

  Future<QuantRiskPolicy> setQuantKillSwitch(bool active) async {
    final resp = await _http
        .post(
          Uri.parse('$_cleanBase/api/v1/quant/kill-switch'),
          headers: _headers,
          body: jsonEncode({'active': active}),
        )
        .timeout(const Duration(seconds: 15));
    final data = _decodeJsonObject(resp);
    return QuantRiskPolicy.fromJson(
      data['policy'] is Map ? Map<String, dynamic>.from(data['policy'] as Map) : const {},
    );
  }

  Future<void> sendQuantControl(String action) async {
    final resp = await _http
        .post(
          Uri.parse('$_cleanBase/api/v1/quant/control'),
          headers: _headers,
          body: jsonEncode({'action': action}),
        )
        .timeout(const Duration(seconds: 12));
    if (resp.statusCode != 200) {
      throw HttpException(_extractErrorMessage(resp));
    }
  }

  Future<QuantPlatformSnapshot> fetchQuantPlatform() async {
    return QuantPlatformSnapshot.fromJson(await _capitalGet('/api/v1/quant/platform'));
  }

  Future<QuantSignalsPayload> fetchQuantSignals({int horizon = 5}) async {
    return QuantSignalsPayload.fromJson(
      await _capitalGet('/api/v1/quant/signals', query: {'horizon': '$horizon'}),
    );
  }

  Future<List<QuantEodReport>> fetchQuantEod() async {
    final data = await _capitalGet('/api/v1/quant/eod');
    return ((data['reports'] as List?) ?? const [])
        .whereType<Map>()
        .map((e) => QuantEodReport.fromJson(Map<String, dynamic>.from(e)))
        .toList();
  }

  Future<QuantOrderIntent> approveOrderIntent(String intentId, {double? currentPrice}) async {
    final body = <String, dynamic>{
      if (currentPrice != null && currentPrice > 0) 'current_price': currentPrice,
    };
    final resp = await _http
        .post(
          Uri.parse('$_cleanBase/api/v1/quant/intents/$intentId/approve'),
          headers: _headers,
          body: jsonEncode(body),
        )
        .timeout(const Duration(seconds: 15));
    if (resp.statusCode != 200) {
      throw HttpException(_extractErrorMessage(resp));
    }
    return QuantOrderIntent.fromJson(_decodeJsonObject(resp));
  }

  Future<QuantOrderIntent> rejectOrderIntent(String intentId, {String reason = ''}) async {
    final resp = await _http
        .post(
          Uri.parse('$_cleanBase/api/v1/quant/intents/$intentId/reject'),
          headers: _headers,
          body: jsonEncode({'reason': reason}),
        )
        .timeout(const Duration(seconds: 12));
    if (resp.statusCode != 200) {
      throw HttpException(_extractErrorMessage(resp));
    }
    return QuantOrderIntent.fromJson(_decodeJsonObject(resp));
  }

  Future<void> setQuantHASafeMode(bool active, {String reason = ''}) async {
    final resp = await _http
        .post(
          Uri.parse('$_cleanBase/api/v1/quant/ha-safemode'),
          headers: _headers,
          body: jsonEncode({'active': active, 'reason': reason}),
        )
        .timeout(const Duration(seconds: 10));
    if (resp.statusCode != 200) {
      throw HttpException(_extractErrorMessage(resp));
    }
  }

  Future<int> triggerQuantReconcile() async {
    final resp = await _http
        .post(
          Uri.parse('$_cleanBase/api/v1/quant/reconcile'),
          headers: _headers,
          body: jsonEncode(const <String, dynamic>{}),
        )
        .timeout(const Duration(seconds: 15));
    if (resp.statusCode != 200) {
      throw HttpException(_extractErrorMessage(resp));
    }
    final data = _decodeJsonObject(resp);
    return ((data['results'] as List?) ?? const []).length;
  }

  Future<QuantResonanceReport> fetchQuantResonance(String symbol) async {
    return QuantResonanceReport.fromJson(
      await _capitalGet('/api/v1/quant/resonance', query: {'symbol': symbol.trim()}),
    );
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
    final payload = <String, dynamic>{
      'account_id': accountId.trim(),
      'symbol': symbol.trim(),
      'side': side.trim().toUpperCase(),
      'ref_price': refPrice,
      'stop_loss': stopLoss,
      if (qty != null && qty > 0) 'qty': qty,
      if (rationale.trim().isNotEmpty) 'rationale': rationale.trim(),
    };
    final resp = await _http
        .post(
          Uri.parse('$_cleanBase/api/v1/quant/intents/propose'),
          headers: _headers,
          body: jsonEncode(payload),
        )
        .timeout(const Duration(seconds: 12));
    if (resp.statusCode != 200 && resp.statusCode != 201) {
      throw HttpException(_extractErrorMessage(resp));
    }
    return QuantOrderIntent.fromJson(_decodeJsonObject(resp));
  }

  Future<List<MarketBarItem>> fetchMarketBars(
    String symbol, {
    String timeframe = '5m',
    int limit = 500,
  }) async {
    final data = await _capitalGet(
      '/api/v1/market/bars',
      query: {
        'symbol': symbol.trim(),
        'timeframe': timeframe,
        'limit': '$limit',
      },
    );
    return ((data['bars'] as List?) ?? const [])
        .whereType<Map>()
        .map((e) => MarketBarItem.fromJson(Map<String, dynamic>.from(e)))
        .toList();
  }

  Future<QuantStrategiesPayload> fetchQuantStrategies({String? market}) async {
    final q = (market != null && market.trim().isNotEmpty && market != 'ALL')
        ? {'market': market.trim()}
        : null;
    return QuantStrategiesPayload.fromJson(
      await _capitalGet('/api/v1/quant/strategies', query: q),
    );
  }

  Future<QuantCryptoWeatherPayload> fetchQuantCryptoWeather({bool force = false}) async {
    return QuantCryptoWeatherPayload.fromJson(
      await _capitalGet(
        '/api/v1/quant/crypto-weather',
        query: force ? const {'force': '1'} : null,
      ),
    );
  }

  Future<QuantEtfRotationPayload> fetchQuantEtfRotation({bool force = false}) async {
    return QuantEtfRotationPayload.fromJson(
      await _capitalGet(
        '/api/v1/quant/etf-rotation',
        query: force ? const {'refresh': '1'} : null,
      ),
    );
  }

  Future<QuantEtfRotationPayload> rebalanceQuantEtfRotation({String strategy = ''}) async {
    final resp = await _http
        .post(
          Uri.parse('$_cleanBase/api/v1/quant/etf-rotation/rebalance'),
          headers: _headers,
          body: jsonEncode({
            if (strategy.trim().isNotEmpty) 'strategy': strategy.trim(),
          }),
        )
        .timeout(const Duration(seconds: 20));
    if (resp.statusCode != 200) {
      throw HttpException(_extractErrorMessage(resp));
    }
    return QuantEtfRotationPayload.fromJson(_decodeJsonObject(resp));
  }

  Future<QuantMarketStrategyState> activateMarketStrategy(String market, String strategyId) async {
    final resp = await _http
        .patch(
          Uri.parse('$_cleanBase/api/v1/quant/strategies'),
          headers: _headers,
          body: jsonEncode({
            'market': market.trim().toUpperCase(),
            'strategy_id': strategyId.trim(),
          }),
        )
        .timeout(const Duration(seconds: 12));
    if (resp.statusCode != 200) {
      throw HttpException(_extractErrorMessage(resp));
    }
    return QuantMarketStrategyState.fromJson(_decodeJsonObject(resp));
  }

  Future<QuantMarketStrategyState> toggleMarketStrategy(
    String market,
    String strategyId,
    bool enabled,
  ) async {
    final resp = await _http
        .post(
          Uri.parse('$_cleanBase/api/v1/quant/strategies/toggle'),
          headers: _headers,
          body: jsonEncode({
            'market': market.trim().toUpperCase(),
            'strategy_id': strategyId.trim(),
            'enabled': enabled,
          }),
        )
        .timeout(const Duration(seconds: 12));
    if (resp.statusCode != 200) {
      throw HttpException(_extractErrorMessage(resp));
    }
    return QuantMarketStrategyState.fromJson(_decodeJsonObject(resp));
  }

  Future<List<QuantConnectorSummary>> fetchQuantConnectors() async {
    final data = await _capitalGet('/api/v1/quant/connectors');
    final raw = (data['connectors'] as List?) ?? const [];
    return raw
        .whereType<Map>()
        .map((e) => QuantConnectorSummary.fromJson(Map<String, dynamic>.from(e)))
        .toList();
  }

  Future<QuantConnectorSummary> saveQuantConnector(
    String broker,
    Map<String, dynamic> body,
  ) async {
    final resp = await _http
        .put(
          Uri.parse('$_cleanBase/api/v1/quant/connectors/${Uri.encodeComponent(broker.trim().toLowerCase())}'),
          headers: _headers,
          body: jsonEncode(body),
        )
        .timeout(const Duration(seconds: 12));
    if (resp.statusCode != 200) {
      throw HttpException(_extractErrorMessage(resp));
    }
    return QuantConnectorSummary.fromJson(_decodeJsonObject(resp));
  }

  Future<QuantConnectorTestResult> testQuantConnector(
    String broker, {
    Map<String, dynamic>? body,
  }) async {
    final resp = await _http
        .post(
          Uri.parse('$_cleanBase/api/v1/quant/connectors/${Uri.encodeComponent(broker.trim().toLowerCase())}/test'),
          headers: _headers,
          body: jsonEncode(body ?? const <String, dynamic>{}),
        )
        .timeout(const Duration(seconds: 12));
    if (resp.statusCode != 200) {
      throw HttpException(_extractErrorMessage(resp));
    }
    return QuantConnectorTestResult.fromJson(_decodeJsonObject(resp));
  }

  Future<Map<String, dynamic>> syncFutuSubscriptions() async {
    final resp = await _http
        .post(
          Uri.parse('$_cleanBase/api/v1/quant/connectors/futu/sync-subscriptions'),
          headers: _headers,
          body: jsonEncode(const {}),
        )
        .timeout(const Duration(seconds: 12));
    if (resp.statusCode != 200) {
      throw HttpException(_extractErrorMessage(resp));
    }
    return _decodeJsonObject(resp);
  }

  Future<SymbolLookupResult> lookupQuantSymbol(String query, {String market = ''}) async {
    final q = query.trim();
    final qp = <String, String>{'q': q};
    if (market.trim().isNotEmpty && market.trim().toLowerCase() != 'auto') {
      qp['market'] = market.trim().toLowerCase();
    }
    final data = await _capitalGet('/api/v1/quant/symbols/lookup', query: qp);
    return SymbolLookupResult.fromJson(data);
  }

  Future<void> postClientDiag(List<DiagEntryPayload> entries) async {
    if (_cleanBase.isEmpty || entries.isEmpty) return;
    await _http
        .post(
          Uri.parse('$_cleanBase/api/v1/client/diag'),
          headers: _headers,
          body: jsonEncode({
            'entries': entries.map((e) => e.toJson()).toList(),
          }),
        )
        .timeout(const Duration(seconds: 6));
  }

  Future<DiagSummaryPayload> fetchDiagSummary({int hours = 24}) async {
    final resp = await _http
        .get(
          Uri.parse('$_cleanBase/api/v1/diag/summary?hours=$hours&format=json'),
          headers: _headers,
        )
        .timeout(const Duration(seconds: 10));
    if (resp.statusCode != 200) {
      throw HttpException(_extractErrorMessage(resp));
    }
    return DiagSummaryPayload.fromJson(_decodeJsonObject(resp));
  }

  Future<String> fetchDiagSummaryMarkdown({int hours = 24}) async {
    final resp = await _http
        .get(
          Uri.parse('$_cleanBase/api/v1/diag/summary?hours=$hours&format=md'),
          headers: _headers,
        )
        .timeout(const Duration(seconds: 10));
    if (resp.statusCode != 200) {
      throw HttpException(_extractErrorMessage(resp));
    }
    return utf8.decode(resp.bodyBytes);
  }
}
