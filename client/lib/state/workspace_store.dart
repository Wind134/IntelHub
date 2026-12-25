import 'dart:async';
import 'dart:collection';
import 'dart:convert';
import 'dart:io';

import 'package:flutter/material.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'package:web_socket_channel/web_socket_channel.dart';

import '../core/api_client.dart';
import '../core/auth_screen.dart';
import '../core/diag_reporter.dart';
import '../core/models.dart';
import '../core/quant_models.dart';
import '../core/updater.dart';
import '../core/url_safety.dart';
import '../platform/fcm_service.dart';
import '../platform/native_notifier.dart';
import '../platform/secure_vault.dart';
import '../platform/windows_tray.dart';
import 'capital_store.dart';

enum AppNavTab {
  intel('情报', '情报', Icons.bolt_outlined, Icons.bolt_rounded),
  capital('资金', '资金', Icons.candlestick_chart_outlined, Icons.candlestick_chart_rounded),
  quant('量化', '量化', Icons.auto_graph_outlined, Icons.auto_graph_rounded),
  archive('历史库', '历史', Icons.inventory_2_outlined, Icons.inventory_2_rounded),
  briefing('内参', '内参', Icons.auto_stories_outlined, Icons.auto_stories_rounded),
  settings('系统', '系统', Icons.settings_outlined, Icons.settings_rounded);

  const AppNavTab(this.label, this.compactLabel, this.icon, this.activeIcon);
  final String label;
  final String compactLabel;
  final IconData icon;
  final IconData activeIcon;
}

const List<AppNavTab> kDefaultMobileVisibleTabs = <AppNavTab>[
  AppNavTab.intel,
  AppNavTab.capital,
  AppNavTab.quant,
  AppNavTab.briefing,
  AppNavTab.settings,
];

enum IntelFeedMode {
  all('全部实时'),
  firsthand('一手源');

  const IntelFeedMode(this.label);
  final String label;
}

enum LiveFilterTab {
  all('全部', 'all', 1),
  finance('金融', 'finance', 1),
  ai('AI', 'ai', 1),
  bigtech('大厂', 'bigtech', 1),
  world('全球', 'world', 1),
  breaking8('≥8分突发', 'all', 8);

  const LiveFilterTab(this.label, this.apiCategory, this.minScore);
  final String label;
  final String apiCategory;
  final int minScore;

  bool get isBreaking => this == LiveFilterTab.breaking8;

  bool matches(IntelEvent ev) {
    if (ev.score < minScore) return false;
    if (apiCategory != 'all' && ev.category != apiCategory) return false;
    return true;
  }
}

enum FirsthandFilterTab {
  all('全部'),
  macro('宏观突发'),
  exchange('停牌公告'),
  crypto('加密'),
  tech('AI与科技');

  const FirsthandFilterTab(this.label);
  final String label;

  static bool _isTechOrInfraSource(String src) =>
      src.contains('openai') ||
      src.contains('deepmind') ||
      src.contains('nvidia') ||
      src.contains('huggingface') ||
      src.contains('releases') ||
      src.contains('hn') ||
      src.contains('hacker news') ||
      src.contains('status') ||
      src.contains('cisa');

  bool matches(IntelEvent ev) {
    if (!ev.isFirsthand) return false;
    final src = ev.sourceName.toLowerCase();
    switch (this) {
      case FirsthandFilterTab.all:
        return true;
      case FirsthandFilterTab.macro:
        if (_isTechOrInfraSource(src) ||
            FirsthandFilterTab.exchange._matchesSource(src) ||
            FirsthandFilterTab.crypto._matchesSource(src)) {
          return false;
        }
        return src.contains('美联储') ||
            src.contains('劳工统计') ||
            src.contains('欧洲央行') ||
            src.contains('日本央行') ||
            src.contains('白宫') ||
            src.contains('polymarket') ||
            src.contains('usgs') ||
            ev.category == 'world';
      case FirsthandFilterTab.exchange:
        return _matchesSource(src);
      case FirsthandFilterTab.crypto:
        return _matchesSource(src);
      case FirsthandFilterTab.tech:
        return _isTechOrInfraSource(src) ||
            ev.category == 'ai' ||
            ev.category == 'bigtech';
    }
  }

  bool _matchesSource(String src) {
    switch (this) {
      case FirsthandFilterTab.exchange:
        return src.contains('nasdaq') ||
            src.contains('sec') ||
            src.contains('港交所') ||
            src.contains('巨潮') ||
            src.contains('finnhub');
      case FirsthandFilterTab.crypto:
        return src.contains('okx') ||
            src.contains('币安') ||
            src.contains('加密') ||
            src.contains('稳定币');
      default:
        return false;
    }
  }
}

enum AndroidGestureMode {
  cardSwipe('card', '单卡片左右滑（收藏 / 已读 / 追问）'),
  categoryPager('pager', '左右横滑切换分类标签');

  const AndroidGestureMode(this.storageValue, this.label);
  final String storageValue;
  final String label;

  static AndroidGestureMode fromStorage(String? v) {
    return v == 'pager' ? AndroidGestureMode.categoryPager : AndroidGestureMode.cardSwipe;
  }
}

enum ArchiveQuickFilter {
  all('全部情报'),
  bookmarked('已收藏'),
  read('已读');

  const ArchiveQuickFilter(this.label);
  final String label;
}

/// Ring-bounded read-state tracker (max 2000 IDs) persisted locally.
class ReadStateTracker {
  ReadStateTracker({this.maxSize = 2000});

  final int maxSize;
  final LinkedHashSet<int> _ids = LinkedHashSet<int>();

  int get length => _ids.length;
  Set<int> get ids => UnmodifiableSetView(_ids);

  bool isRead(int id) => _ids.contains(id);

  bool markRead(int id) {
    if (id <= 0) return false;
    if (_ids.contains(id)) return false;
    _ids.add(id);
    while (_ids.length > maxSize) {
      _ids.remove(_ids.first);
    }
    return true;
  }

  bool markUnread(int id) => _ids.remove(id);

  bool toggle(int id) {
    if (id <= 0) return false;
    if (_ids.contains(id)) {
      _ids.remove(id);
      return false;
    }
    markRead(id);
    return true;
  }

  void hydrate(Iterable<String> raw) {
    _ids.clear();
    for (final s in raw) {
      final id = int.tryParse(s);
      if (id != null && id > 0) {
        _ids.add(id);
      }
    }
    while (_ids.length > maxSize) {
      _ids.remove(_ids.first);
    }
  }

  List<String> serialize() => _ids.map((e) => e.toString()).toList(growable: false);

  void clear() => _ids.clear();
}

/// Independent per-event AI conversation & background SSE stream state.
class AiEventSession {
  AiEventSession(this.eventCode);

  final String eventCode;
  List<EventThreadMsg> threads = [];
  String draft = '';
  bool webSearch = false;
  bool asking = false;
  String status = '';
  String streamingText = '';
  int _runGen = 0;

  bool get hasActivity => asking || threads.isNotEmpty || streamingText.isNotEmpty;
}

/// Per-event full-text article reading & bilingual translation state.
class ArticleReadState {
  ArticleReadState(this.eventCode);

  final String eventCode;
  EventArticle? article;
  bool loading = false;
  bool translating = false;
  bool showFullMode = false;
  bool showTranslated = false;
  String? error;
}

/// Stacked in-pane entity timeline drill-down item (WinUI desktop & M3 mobile).
class DrillDownEntry {
  DrillDownEntry({
    required this.entityName,
    required this.parentEvent,
    this.savedScrollOffset = 0,
    this.loading = true,
  });

  final String entityName;
  final IntelEvent parentEvent;
  final double savedScrollOffset;
  List<IntelEvent> items = [];
  IntelEvent? focusEvent;
  bool loading;
  String? error;
}

/// Central reactive store unifying WinUI 3 Desktop & Material 3 Mobile.
/// Preserves 100% of existing SharedPreferences / SecureVault keys for seamless OTA upgrades.
class IntelWorkspaceStore extends ChangeNotifier {
  IntelWorkspaceStore({IntelApiClient? apiClient})
      : api = apiClient ?? IntelApiClient(baseUrl: kDefaultServerUrl, apiToken: '') {
    DiagReporter.instance.configure(api);
  }

  final IntelApiClient api;
  final ReadStateTracker readTracker = ReadStateTracker(maxSize: 2000);
  late final CapitalStore capital = CapitalStore(api);

  // App-wide appearance & UX preferences
  ThemeMode themeMode = ThemeMode.system;
  bool highFpsMotion = true;
  bool reducedMotion = false;
  bool pauseAutoInsert = false;
  AndroidGestureMode androidGestureMode = AndroidGestureMode.cardSwipe;
  double detectedRefreshHz = 60.0;
  // Local-only typography & reader preferences (kept per OS so Windows/Android never conflict)
  String uiFontFamily = '';
  double uiFontScale = 1.0;
  int uiFontWeightBoost = 0; // 0 = standard, 1 = slightly bolder against AA thinness
  bool articleNoImageMode = false;
  double aiDrawerHeight = 310.0;

  // Navigation & Auth
  bool bootstrapped = false;
  bool authenticated = false;
  bool isLegacyAuth = false;
  bool sessionReady = false;
  String loggedInUser = '';
  String loggedInEmail = '';
  bool emailVerified = false;
  int navIndex = 0; // 0=Intel, 1=Capital, 2=Quant, 3=Archive, 4=Briefing, 5=Settings
  List<AppNavTab> visibleMobileTabs = List<AppNavTab>.of(kDefaultMobileVisibleTabs);
  bool quantNotifyPaperAutoFill = true;
  bool quantPopupPendingApproval = true;
  bool quantNotifyReconcileAlerts = true;
  String? requestedSettingsSection;
  void Function(String message)? onQuantToastNotice;
  IntelFeedMode intelFeedMode = IntelFeedMode.all;
  bool unreadLiveNavDot = false;
  bool unreadFirsthandNavDot = false;

  // Connection & Telemetry
  bool wsConnected = false;
  int? lastLatencyMs;
  DateTime? lastSyncAt;
  bool appInForeground = true;
  bool syncingCloudPrefs = false;
  String? loadError;

  // Live Feed State
  LiveFilterTab liveTab = LiveFilterTab.all;
  bool liveUnreadOnly = false;
  String liveSearchQuery = '';
  bool isLiveScrolledDown = false;
  bool loadingLive = false;
  bool loadingMoreLive = false;
  bool hasMoreLive = true;
  List<IntelEvent> liveEvents = [];
  final List<IntelEvent> pendingLiveEvents = [];

  // Firsthand Real-Time Feed State
  FirsthandFilterTab firsthandTab = FirsthandFilterTab.all;
  bool firsthandUnreadOnly = false;
  String firsthandSearchQuery = '';
  bool isFirsthandScrolledDown = false;
  bool loadedFirsthandOnce = false;
  bool loadingFirsthand = false;
  bool loadingMoreFirsthand = false;
  bool hasMoreFirsthand = true;
  List<IntelEvent> firsthandEvents = [];
  final List<IntelEvent> pendingFirsthandEvents = [];

  // Selection, Detail & Per-Event AI Sessions
  IntelEvent? selectedEvent;
  List<IntelEvent> selectedRelated = [];
  bool loadingDetail = false;
  final Map<String, AiEventSession> _aiSessions = {};
  final Map<String, ArticleReadState> _articleStates = {};
  final Map<int, bool> summaryExpandedById = {};
  final List<DrillDownEntry> drillStack = [];

  // Archive State
  bool loadedArchiveOnce = false;
  bool loadingArchive = false;
  bool loadingMoreArchive = false;
  bool hasMoreArchive = true;
  List<IntelEvent> archiveEvents = [];
  ArchiveQuickFilter archiveQuickFilter = ArchiveQuickFilter.all;
  String archiveSearchQuery = '';
  String archiveCategory = 'all';
  int archiveMinScore = 1;
  String archiveSortMode = 'time_desc';
  DateTimeRange? archiveDateRange;
  String? archiveEntity;

  // Briefing / Daily Digests State
  bool loadedDigestsOnce = false;
  bool loadingDigests = false;
  bool generatingDigest = false;
  String digestMonthFilter = '';
  List<DailyDigest> digests = [];
  DailyDigest? selectedDigest;

  // Overview, Models & Notification Policy
  SystemOverview? overview;
  bool refreshingOverview = false;
  ModelSettingsResponse? modelSettings;
  String selectedProvider = 'bailian';
  String fastModel = 'qwen-turbo-latest';
  String fallbackModel = 'qwen-plus-latest';
  String strongModel = 'qwen-max-latest';
  bool savingModels = false;
  bool budgetEnabled = true;
  bool budgetEnforceOnLlm = true;
  double budgetMonthlyCapUsd = 2.8;
  double budgetTwitterCapUsd = 2.5;
  bool savingBudgetPolicy = false;

  // Local Notification & Device Sync Settings (existing keys preserved verbatim)
  int minPushScore = 8;
  Set<String> localNotifyCategories = {'finance', 'ai', 'bigtech', 'world'};
  bool androidKeepAlive = false;
  bool winMinimizeToTray = true;
  bool quietHoursEnabled = false;
  String quietHoursRange = '00:30-07:30';
  bool criticalBypassQuiet = true;
  String deviceId = '';
  String fcmToken = '';
  bool serverFcmEnabled = false;
  bool retryingFcm = false;
  bool testingFcm = false;

  // Server Global Notification Policy & Custom Stock Watchlist
  int serverMinScore = 8;
  Set<String> serverNotifyCategories = {'finance', 'ai', 'bigtech', 'world'};
  bool serverEnableFeishu = true;
  bool serverEnableVerify = true;
  bool serverEnableDailyDigest = true;
  String serverPushSourceScope = 'firsthand_plus_p1';
  bool savingNotifyPolicy = false;
  List<StockWatchItem> stockWatchlist = [];
  bool loadingStockWatchlist = false;

  // Internal streaming & sync machinery
  WebSocketChannel? _ws;
  StreamSubscription? _wsSub;
  Timer? _reconnectTimer;
  Timer? _fallbackPollTimer;
  Timer? _latencyTimer;
  int _wsGen = 0;
  int _lastEventId = 0;
  final Set<int> _notifiedIds = <int>{};
  final Set<String> _notifiedQuantIntentIds = <String>{};
  String? _pendingEventCode;
  String? _pendingQuantIntentId;
  QuantOrderIntent? _deferredQuantIntent;
  bool _disposed = false;

  /// Hook invoked by notification taps so Desktop/Mobile shells can navigate/open detail.
  void Function(IntelEvent ev)? onNotificationEventOpened;

  /// Hook invoked when a new pending quant OrderIntent arrives or is tapped from a notification.
  void Function(QuantOrderIntent intent)? onQuantIntentReceived;

  /// Binds the active shell's quant approval popup handler and flushes any intent that arrived early.
  void attachQuantIntentHandler(void Function(QuantOrderIntent intent) handler) {
    onQuantIntentReceived = handler;
    final deferred = _deferredQuantIntent;
    if (deferred != null) {
      _deferredQuantIntent = null;
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (!_disposed && onQuantIntentReceived == handler) {
          handler(deferred);
        }
      });
    }
  }

  void _deliverQuantIntent(QuantOrderIntent intent) {
    final handler = onQuantIntentReceived;
    if (handler != null) {
      handler(intent);
    } else {
      _deferredQuantIntent = intent;
    }
  }

  bool hasNotifiedQuantIntent(String intentId) =>
      _notifiedQuantIntentIds.contains(intentId.trim());

  /// Optional hook invoked when auth expires or logs out to surface a toast/snackbar.
  void Function(String message)? onSystemMessage;

  @visibleForTesting
  bool suppressNativeNotifications = false;

  @visibleForTesting
  bool? androidPlatformOverride;

  bool get _isAndroidPlatform => androidPlatformOverride ?? Platform.isAndroid;

  bool get _androidFcmPrimary =>
      _isAndroidPlatform && (FcmService.instance.isAvailable || fcmToken.trim().isNotEmpty);

  @visibleForTesting
  bool get isAndroidFcmPrimary => _androidFcmPrimary;

  Future<void> _persistFcmToken(String tok) async {
    final trimmed = tok.trim();
    if (trimmed.isEmpty) return;
    try {
      final prefs = await SharedPreferences.getInstance();
      await prefs.setString(kPersistedFcmTokenKey, trimmed);
    } catch (_) {}
  }

  int dataRevision = 0;

  void _safeNotify({bool navOnly = false}) {
    if (!navOnly) dataRevision++;
    if (!_disposed) notifyListeners();
  }

  /// Filtered view of [liveEvents] applying search query and unread-only toggle.
  List<IntelEvent> get visibleLiveEvents {
    final q = liveSearchQuery.trim().toLowerCase();
    return liveEvents.where((ev) {
      if (!liveTab.matches(ev)) return false;
      if (liveUnreadOnly && readTracker.isRead(ev.id)) return false;
      if (q.isNotEmpty) {
        final inTitle = ev.zhTitle.toLowerCase().contains(q);
        final inSummary = ev.summary.toLowerCase().contains(q);
        final inCode = ev.eventCode.toLowerCase().contains(q);
        final inEntities = ev.entities.any((e) => e.toLowerCase().contains(q));
        if (!inTitle && !inSummary && !inCode && !inEntities) return false;
      }
      return true;
    }).toList(growable: false);
  }

  /// Filtered view of [firsthandEvents] applying active sub-tab, unread-only, and search query.
  List<IntelEvent> get visibleFirsthandEvents {
    final q = firsthandSearchQuery.trim().toLowerCase();
    return firsthandEvents.where((ev) {
      if (!firsthandTab.matches(ev)) return false;
      if (firsthandUnreadOnly && readTracker.isRead(ev.id)) return false;
      if (q.isNotEmpty) {
        final inTitle = ev.zhTitle.toLowerCase().contains(q);
        final inSummary = ev.summary.toLowerCase().contains(q);
        final inSource = ev.sourceName.toLowerCase().contains(q);
        final inCode = ev.eventCode.toLowerCase().contains(q);
        final inEntities = ev.entities.any((e) => e.toLowerCase().contains(q));
        if (!inTitle && !inSummary && !inSource && !inCode && !inEntities) return false;
      }
      return true;
    }).toList(growable: false);
  }

  /// Filtered view of [archiveEvents] applying local `已读` quick filter if selected.
  List<IntelEvent> get visibleArchiveEvents {
    if (archiveQuickFilter == ArchiveQuickFilter.read) {
      return archiveEvents.where((e) => readTracker.isRead(e.id)).toList(growable: false);
    }
    return archiveEvents;
  }

  int get pendingMatchingCount => pendingLiveEvents.where((e) => liveTab.matches(e)).length;

  int get pendingFirsthandMatchingCount =>
      pendingFirsthandEvents.where((e) => firsthandTab.matches(e)).length;

  int get unreadLiveCount => liveEvents.where((e) => !readTracker.isRead(e.id)).length;

  int get unreadFirsthandCount => firsthandEvents.where((e) => !readTracker.isRead(e.id)).length;

  bool isSummaryExpanded(int eventId) => summaryExpandedById[eventId] ?? false;

  void toggleSummaryExpanded(int eventId) {
    summaryExpandedById[eventId] = !(summaryExpandedById[eventId] ?? false);
    _safeNotify();
  }

  void setSummaryExpanded(int eventId, bool expanded) {
    if ((summaryExpandedById[eventId] ?? false) == expanded) return;
    summaryExpandedById[eventId] = expanded;
    _safeNotify();
  }

  AiEventSession sessionFor(String eventCode) {
    return _aiSessions.putIfAbsent(eventCode, () => AiEventSession(eventCode));
  }

  ArticleReadState articleStateFor(String eventCode) {
    return _articleStates.putIfAbsent(eventCode, () => ArticleReadState(eventCode));
  }

  Future<void> loadEventArticle(IntelEvent ev, {bool refresh = false}) async {
    final st = articleStateFor(ev.eventCode);
    st.showFullMode = true;
    if (!refresh && st.article != null && st.article!.isOk) {
      _safeNotify();
      return;
    }
    if (st.loading) {
      _safeNotify();
      return;
    }
    st.loading = true;
    st.error = null;
    _safeNotify();
    try {
      final art = await api.fetchEventArticle(ev.eventCode, refresh: refresh);
      st.article = art;
      if (!art.isOk) {
        st.error = art.errorMsg.isNotEmpty ? art.errorMsg : '未能提取该网页全文';
      } else if (art.hasTranslation && art.isForeignLanguage) {
        st.showTranslated = true;
      }
    } catch (e) {
      st.error = e.toString().replaceFirst('HttpException: ', '');
    } finally {
      st.loading = false;
      _safeNotify();
    }
  }

  Future<void> translateEventArticle(IntelEvent ev, {bool force = false}) async {
    final st = articleStateFor(ev.eventCode);
    if (st.translating) return;
    if (!force && st.article != null && st.article!.hasTranslation) {
      st.showFullMode = true;
      st.showTranslated = true;
      _safeNotify();
      return;
    }
    st.translating = true;
    st.error = null;
    _safeNotify();
    try {
      final art = await api.translateEventArticle(ev.eventCode, force: force);
      st.article = art;
      st.showFullMode = true;
      st.showTranslated = art.hasTranslation;
    } catch (e) {
      final msg = e.toString().replaceFirst('HttpException: ', '');
      st.error = msg;
      onSystemMessage?.call('全文精译失败：$msg');
    } finally {
      st.translating = false;
      _safeNotify();
    }
  }

  void toggleArticleViewMode(String eventCode, {bool? fullMode, bool? translated}) {
    final st = articleStateFor(eventCode);
    if (fullMode != null) st.showFullMode = fullMode;
    if (translated != null) st.showTranslated = translated;
    _safeNotify();
  }

  void updateAiDraft(String eventCode, String text) {
    sessionFor(eventCode).draft = text;
  }

  void toggleAiWebSearch(String eventCode) {
    final s = sessionFor(eventCode);
    s.webSearch = !s.webSearch;
    _safeNotify();
  }

  // ---------------------------------------------------------------------------
  // Bootstrap & Persistence (strictly preserving all legacy OTA keys)
  // ---------------------------------------------------------------------------

  Future<void> bootstrap() async {
    final prefs = await SharedPreferences.getInstance();

    final savedTheme = prefs.getString('theme_mode') ?? 'system';
    themeMode = switch (savedTheme) {
      'light' => ThemeMode.light,
      'dark' => ThemeMode.dark,
      _ => ThemeMode.system,
    };
    highFpsMotion = prefs.getBool('high_fps_motion') ?? true;
    reducedMotion = prefs.getBool('ui_reduced_motion') ?? false;
    pauseAutoInsert = prefs.getBool('live_pause_auto_insert') ?? false;
    liveUnreadOnly = prefs.getBool('live_unread_only') ?? false;
    androidGestureMode = AndroidGestureMode.fromStorage(prefs.getString('android_gesture_mode'));
    uiFontFamily = (prefs.getString('ui_font_family') ?? '').trim();
    uiFontScale = (prefs.getDouble('ui_font_scale') ?? 1.0).clamp(0.90, 1.20);
    uiFontWeightBoost = (prefs.getInt('ui_font_weight_boost') ?? 0).clamp(0, 1);
    articleNoImageMode = prefs.getBool('article_no_image_mode') ?? false;
    aiDrawerHeight = (prefs.getDouble('desktop_ai_drawer_height') ?? 310.0).clamp(200.0, 900.0);
    final savedTabs = prefs.getStringList('mobile_visible_nav_tabs');
    if (savedTabs != null && savedTabs.isNotEmpty) {
      final parsed = savedTabs
          .map((name) => AppNavTab.values.where((t) => t.name == name).firstOrNull)
          .whereType<AppNavTab>()
          .toSet();
      parsed.add(AppNavTab.settings);
      if (parsed.length >= 2) {
        visibleMobileTabs = AppNavTab.values.where(parsed.contains).toList();
      }
    }
    quantNotifyPaperAutoFill = prefs.getBool('quant_notify_paper_auto_fill') ?? true;
    quantPopupPendingApproval = prefs.getBool('quant_popup_pending_approval') ?? true;
    quantNotifyReconcileAlerts = prefs.getBool('quant_notify_reconcile_alerts') ?? true;

    final savedRead = prefs.getStringList('read_event_ids_v1');
    if (savedRead != null) {
      readTracker.hydrate(savedRead);
    }

    final savedUrl = prefs.getString('server_url') ?? kDefaultServerUrl;
    var savedTok = await SecureVault.instance.read('auth_token');
    final legacyTok = prefs.getString('api_token') ?? '';
    if (savedTok.isEmpty && legacyTok.isNotEmpty) {
      savedTok = legacyTok;
      final written = await SecureVault.instance.write('auth_token', savedTok);
      if (written) {
        await prefs.remove('api_token');
      }
    }
    loggedInUser = prefs.getString('auth_username') ?? '';
    loggedInEmail = prefs.getString('auth_email') ?? '';
    emailVerified = prefs.getBool('auth_email_verified') ?? false;
    isLegacyAuth = savedTok.isNotEmpty && !savedTok.startsWith('ihs_');

    minPushScore = prefs.getInt('min_push_score') ?? 8;
    final savedCats = prefs.getStringList('local_notify_categories');
    if (savedCats != null && savedCats.isNotEmpty) {
      localNotifyCategories = savedCats.toSet();
    }
    androidKeepAlive = prefs.getBool('android_keep_alive') ?? false;
    winMinimizeToTray = prefs.getBool('win_minimize_to_tray') ?? true;
    quietHoursEnabled = prefs.getBool('quiet_hours_enabled') ?? false;
    quietHoursRange = prefs.getString('quiet_hours_range') ?? '00:30-07:30';
    criticalBypassQuiet = prefs.getBool('critical_bypass_quiet') ?? true;
    _lastEventId = prefs.getInt('last_seen_event_id') ?? 0;
    fcmToken = prefs.getString(kPersistedFcmTokenKey) ?? '';

    for (final s in prefs.getStringList(kNotifiedEventIdsKey) ?? const <String>[]) {
      final id = int.tryParse(s);
      if (id != null && id > 0) _notifiedIds.add(id);
    }

    deviceId = prefs.getString('client_device_id') ?? '';
    if (deviceId.isEmpty) {
      final plat = Platform.isAndroid ? 'android' : 'win';
      deviceId = '$plat-${DateTime.now().millisecondsSinceEpoch}';
      await prefs.setString('client_device_id', deviceId);
    }

    api.baseUrl = savedUrl;
    api.apiToken = savedTok;
    authenticated = savedUrl.trim().isNotEmpty && savedTok.trim().isNotEmpty;

    final cachedJson = prefs.getString('cached_live_events_v1');
    if (cachedJson != null && cachedJson.isNotEmpty) {
      try {
        final decoded = (jsonDecode(cachedJson) as List)
            .map((e) => IntelEvent.fromJson(e as Map<String, dynamic>))
            .toList();
        if (decoded.isNotEmpty) {
          liveEvents = decoded;
          selectedEvent = decoded.first;
        }
      } catch (_) {}
    }

    bootstrapped = true;
    _safeNotify();

    // Native OS integrations
    if (Platform.isWindows) {
      await WindowsTrayController.instance.init(onTest: fireTestNotification);
    }
    await NativeNotifier.instance.init(onTap: handleNotificationPayload);

    if (Platform.isAndroid) {
      detectedRefreshHz = await NativeNotifier.instance.setAndroidHighRefreshRate(highFpsMotion);
      await FcmService.instance.init(
        onToken: (tok) {
          fcmToken = tok;
          unawaited(_persistFcmToken(tok));
          syncDeviceToServer();
          _safeNotify();
        },
        onEventTap: handleNotificationPayload,
        onForegroundMessage: (msg) {
          if (msg.data['event_type']?.toString() == 'quant.intent') {
            if (!wsConnected) {
              final intentId = msg.data['quant_intent_id']?.toString().trim() ?? '';
              if (intentId.isNotEmpty && !_notifiedQuantIntentIds.contains(intentId)) {
                unawaited(openQuantIntentById(intentId, switchTab: false));
              } else {
                unawaited(capital.refreshQuantSilent());
              }
            }
            return;
          }
          final code = msg.data['event_code']?.toString() ?? '';
          if (code == 'EVT-FCM-TEST') {
            NativeNotifier.instance.showBreakingAlert(IntelEvent(
              id: 999998,
              eventCode: code,
              sourceName: 'fcm',
              category: 'ai',
              rawTitle: msg.notification?.title ?? 'FCM Test',
              zhTitle: msg.notification?.title ?? 'FCM 息屏推送测试成功',
              summary: msg.notification?.body ?? '',
              impactAnalysis: msg.notification?.body ?? 'Google FCM HTTP v1 通道已畅通。',
              canonicalUrl: '',
              entities: const [],
              quoteSnapshot: const {},
              score: 9,
              tier: 'P1_CRITICAL',
              isBookmarked: false,
              userNote: '',
              pushStatus: 'pushed',
              verificationStatus: 'none',
              verificationNote: '',
              publishedAt: DateTime.now().millisecondsSinceEpoch ~/ 1000,
              createdAt: DateTime.now().millisecondsSinceEpoch ~/ 1000,
            ));
            return;
          }
          final evId = int.tryParse(msg.data['event_id']?.toString() ?? '') ?? 0;
          if (evId > 0) {
            _markNotified(evId);
          }
          if (!wsConnected) {
            pollMissedAlerts(allowLocalAlert: false);
          }
        },
      );
      _safeNotify();
    }

    if (authenticated) {
      await startAuthenticatedSession(pullCloudPrefs: !isLegacyAuth);
    }
  }

  // ---------------------------------------------------------------------------
  // Appearance & UX Preference Mutators
  // ---------------------------------------------------------------------------

  Future<void> setThemeMode(ThemeMode mode, {bool syncCloud = true}) async {
    if (themeMode == mode) return;
    themeMode = mode;
    _safeNotify();
    final prefs = await SharedPreferences.getInstance();
    await prefs.setString(
      'theme_mode',
      switch (mode) {
        ThemeMode.light => 'light',
        ThemeMode.dark => 'dark',
        ThemeMode.system => 'system',
      },
    );
    if (syncCloud) unawaited(pushCloudPreferences());
  }

  Future<void> toggleDarkLight(BuildContext context) async {
    final isDark = Theme.of(context).brightness == Brightness.dark;
    await setThemeMode(isDark ? ThemeMode.light : ThemeMode.dark);
  }

  Future<void> setHighFpsMotion(bool enabled, {bool syncCloud = true}) async {
    highFpsMotion = enabled;
    _safeNotify();
    final prefs = await SharedPreferences.getInstance();
    await prefs.setBool('high_fps_motion', enabled);
    if (Platform.isAndroid) {
      detectedRefreshHz = await NativeNotifier.instance.setAndroidHighRefreshRate(enabled);
      _safeNotify();
    }
    if (syncCloud) unawaited(pushCloudPreferences());
  }

  Future<void> setReducedMotion(bool enabled) async {
    if (reducedMotion == enabled) return;
    reducedMotion = enabled;
    _safeNotify();
    final prefs = await SharedPreferences.getInstance();
    await prefs.setBool('ui_reduced_motion', enabled);
  }

  Future<void> setPauseAutoInsert(bool paused) async {
    if (pauseAutoInsert == paused) return;
    pauseAutoInsert = paused;
    _safeNotify();
    final prefs = await SharedPreferences.getInstance();
    await prefs.setBool('live_pause_auto_insert', paused);
    if (!paused && !isLiveScrolledDown && pendingLiveEvents.isNotEmpty) {
      flushPendingEvents();
    }
  }

  Future<void> setLiveUnreadOnly(bool value) async {
    if (liveUnreadOnly == value) return;
    liveUnreadOnly = value;
    _safeNotify();
    final prefs = await SharedPreferences.getInstance();
    await prefs.setBool('live_unread_only', value);
  }

  Future<void> setAndroidGestureMode(AndroidGestureMode mode) async {
    if (androidGestureMode == mode) return;
    androidGestureMode = mode;
    _safeNotify();
    final prefs = await SharedPreferences.getInstance();
    await prefs.setString('android_gesture_mode', mode.storageValue);
  }

  Future<void> setUiFontFamily(String family) async {
    final normalized = family.trim();
    if (uiFontFamily == normalized) return;
    uiFontFamily = normalized;
    _safeNotify();
    final prefs = await SharedPreferences.getInstance();
    if (normalized.isEmpty) {
      await prefs.remove('ui_font_family');
    } else {
      await prefs.setString('ui_font_family', normalized);
    }
  }

  Future<void> setUiFontScale(double scale) async {
    final clamped = double.parse(scale.clamp(0.90, 1.20).toStringAsFixed(2));
    if ((uiFontScale - clamped).abs() < 0.001) return;
    uiFontScale = clamped;
    _safeNotify();
    final prefs = await SharedPreferences.getInstance();
    await prefs.setDouble('ui_font_scale', clamped);
  }

  Future<void> setUiFontWeightBoost(int boost) async {
    final clamped = boost.clamp(0, 1);
    if (uiFontWeightBoost == clamped) return;
    uiFontWeightBoost = clamped;
    _safeNotify();
    final prefs = await SharedPreferences.getInstance();
    await prefs.setInt('ui_font_weight_boost', clamped);
  }

  Future<void> resetFontPreferences() async {
    uiFontFamily = '';
    uiFontScale = 1.0;
    uiFontWeightBoost = 0;
    _safeNotify();
    final prefs = await SharedPreferences.getInstance();
    await prefs.remove('ui_font_family');
    await prefs.remove('ui_font_scale');
    await prefs.remove('ui_font_weight_boost');
  }

  Future<void> setArticleNoImageMode(bool enabled) async {
    if (articleNoImageMode == enabled) return;
    articleNoImageMode = enabled;
    _safeNotify();
    final prefs = await SharedPreferences.getInstance();
    await prefs.setBool('article_no_image_mode', enabled);
  }

  Future<void> setAiDrawerHeight(double height) async {
    final clamped = double.parse(height.clamp(200.0, 900.0).toStringAsFixed(1));
    if ((aiDrawerHeight - clamped).abs() < 0.5) return;
    aiDrawerHeight = clamped;
    _safeNotify();
    final prefs = await SharedPreferences.getInstance();
    await prefs.setDouble('desktop_ai_drawer_height', clamped);
  }

  DateTime? _lastSettingsTabSyncAt;

  void setIntelFeedMode(IntelFeedMode mode) {
    if (intelFeedMode == mode) return;
    intelFeedMode = mode;
    if (mode == IntelFeedMode.all) {
      unreadLiveNavDot = false;
    } else {
      unreadFirsthandNavDot = false;
      if (!loadedFirsthandOnce) {
        unawaited(refreshFirsthandEvents());
      }
    }
    _safeNotify();
  }

  List<AppNavTab> get hiddenMobileTabs =>
      AppNavTab.values.where((t) => !visibleMobileTabs.contains(t)).toList(growable: false);

  Future<void> setMobileTabVisible(AppNavTab tab, bool visible) async {
    if (tab == AppNavTab.settings) return; // settings locked always visible
    final next = visibleMobileTabs.toSet();
    if (visible) {
      next.add(tab);
    } else {
      if (next.length <= 2) return; // keep at least settings + 1 business tab
      next.remove(tab);
    }
    visibleMobileTabs = AppNavTab.values.where(next.contains).toList(growable: false);
    _safeNotify();
    final prefs = await SharedPreferences.getInstance();
    await prefs.setStringList(
      'mobile_visible_nav_tabs',
      visibleMobileTabs.map((e) => e.name).toList(growable: false),
    );
  }

  Future<void> resetMobileVisibleTabs() async {
    visibleMobileTabs = List<AppNavTab>.of(kDefaultMobileVisibleTabs);
    _safeNotify();
    final prefs = await SharedPreferences.getInstance();
    await prefs.setStringList(
      'mobile_visible_nav_tabs',
      visibleMobileTabs.map((e) => e.name).toList(growable: false),
    );
  }

  Future<void> setQuantNotificationPrefs({
    bool? paperAutoFill,
    bool? popupPendingApproval,
    bool? reconcileAlerts,
  }) async {
    if (paperAutoFill != null) quantNotifyPaperAutoFill = paperAutoFill;
    if (popupPendingApproval != null) quantPopupPendingApproval = popupPendingApproval;
    if (reconcileAlerts != null) quantNotifyReconcileAlerts = reconcileAlerts;
    _safeNotify();
    final prefs = await SharedPreferences.getInstance();
    await prefs.setBool('quant_notify_paper_auto_fill', quantNotifyPaperAutoFill);
    await prefs.setBool('quant_popup_pending_approval', quantPopupPendingApproval);
    await prefs.setBool('quant_notify_reconcile_alerts', quantNotifyReconcileAlerts);
  }

  String? consumeRequestedSettingsSection() {
    final s = requestedSettingsSection;
    requestedSettingsSection = null;
    return s;
  }

  void openQuantSettings() {
    requestedSettingsSection = 'quant';
    setNavIndex(AppNavTab.settings.index);
    _safeNotify();
  }

  void setNavIndex(int idx) {
    if (navIndex == idx) return;
    navIndex = idx;
    if (idx == AppNavTab.intel.index) {
      if (intelFeedMode == IntelFeedMode.all) {
        unreadLiveNavDot = false;
      } else {
        unreadFirsthandNavDot = false;
      }
    } else if (idx == AppNavTab.capital.index) {
      Future<void>.delayed(const Duration(milliseconds: 260), () {
        if (!_disposed && navIndex == AppNavTab.capital.index) {
          unawaited(capital.ensureLoaded());
        }
      });
    } else if (idx == AppNavTab.quant.index) {
      Future<void>.delayed(const Duration(milliseconds: 260), () {
        if (!_disposed && navIndex == AppNavTab.quant.index) {
          unawaited(capital.ensureQuantLoaded());
        }
      });
    } else if (idx == AppNavTab.archive.index && !loadedArchiveOnce) {
      Future<void>.delayed(const Duration(milliseconds: 260), () {
        if (!_disposed && navIndex == AppNavTab.archive.index && !loadedArchiveOnce) {
          unawaited(refreshArchiveEvents());
        }
      });
    } else if (idx == AppNavTab.briefing.index && !loadedDigestsOnce) {
      Future<void>.delayed(const Duration(milliseconds: 260), () {
        if (!_disposed && navIndex == AppNavTab.briefing.index && !loadedDigestsOnce) {
          unawaited(loadDigests());
        }
      });
    } else if (idx == AppNavTab.settings.index) {
      final now = DateTime.now();
      final stale = _lastSettingsTabSyncAt == null ||
          now.difference(_lastSettingsTabSyncAt!) > const Duration(seconds: 30) ||
          overview == null;
      if (stale) {
        _lastSettingsTabSyncAt = now;
        Future<void>.delayed(const Duration(milliseconds: 280), () {
          if (_disposed || navIndex != AppNavTab.settings.index) return;
          unawaited(loadOverview());
          if (modelSettings == null) unawaited(loadModelSettings());
          unawaited(loadBudgetPolicy());
          unawaited(loadNotificationPolicy());
          unawaited(loadStockWatchlist());
          unawaited(capital.ensureQuantLoaded());
        });
      }
    }
    _safeNotify(navOnly: true);
  }

  void setLiveScrolledDown(bool scrolledDown) {
    if (isLiveScrolledDown == scrolledDown) return;
    isLiveScrolledDown = scrolledDown;
    if (!scrolledDown && !pauseAutoInsert && pendingLiveEvents.isNotEmpty) {
      flushPendingEvents();
    }
  }

  void setFirsthandScrolledDown(bool scrolledDown) {
    if (isFirsthandScrolledDown == scrolledDown) return;
    isFirsthandScrolledDown = scrolledDown;
    if (!scrolledDown && !pauseAutoInsert && pendingFirsthandEvents.isNotEmpty) {
      flushPendingFirsthandEvents();
    }
  }

  void setLiveSearchQuery(String q) {
    if (liveSearchQuery == q) return;
    liveSearchQuery = q;
    _safeNotify();
  }

  void setFirsthandSearchQuery(String q) {
    if (firsthandSearchQuery == q) return;
    firsthandSearchQuery = q;
    _safeNotify();
  }

  void setFirsthandUnreadOnly(bool v) {
    if (firsthandUnreadOnly == v) return;
    firsthandUnreadOnly = v;
    _safeNotify();
  }

  // ---------------------------------------------------------------------------
  // Read State
  // ---------------------------------------------------------------------------

  bool isRead(int eventId) => readTracker.isRead(eventId);

  Future<void> markRead(int eventId) async {
    if (readTracker.markRead(eventId)) {
      _safeNotify();
      await _persistReadIds();
    }
  }

  Future<bool> toggleRead(int eventId) async {
    final nowRead = readTracker.toggle(eventId);
    _safeNotify();
    await _persistReadIds();
    return nowRead;
  }

  Future<void> _persistReadIds() async {
    try {
      final prefs = await SharedPreferences.getInstance();
      await prefs.setStringList('read_event_ids_v1', readTracker.serialize());
    } catch (_) {}
  }

  // ---------------------------------------------------------------------------
  // Cloud Encrypted Preferences Sync
  // ---------------------------------------------------------------------------

  Map<String, dynamic> _collectSyncablePreferences() {
    return {
      'theme_mode': switch (themeMode) {
        ThemeMode.light => 'light',
        ThemeMode.dark => 'dark',
        ThemeMode.system => 'system',
      },
      'high_fps_motion': highFpsMotion,
      'min_push_score': minPushScore,
      'local_notify_categories': localNotifyCategories.toList(),
      'quiet_hours_enabled': quietHoursEnabled,
      'quiet_hours_range': quietHoursRange,
      'critical_bypass_quiet': criticalBypassQuiet,
      'android_keep_alive': androidKeepAlive,
      'win_minimize_to_tray': winMinimizeToTray,
    };
  }

  Future<void> _applyCloudPreferences(Map<String, dynamic> cloud) async {
    if (cloud.isEmpty) return;
    final prefs = await SharedPreferences.getInstance();

    if (cloud['theme_mode'] is String) {
      final tm = switch (cloud['theme_mode'] as String) {
        'light' => ThemeMode.light,
        'dark' => ThemeMode.dark,
        _ => ThemeMode.system,
      };
      await setThemeMode(tm, syncCloud: false);
    }
    if (cloud['high_fps_motion'] is bool) {
      await setHighFpsMotion(cloud['high_fps_motion'] as bool, syncCloud: false);
    }
    if (cloud['min_push_score'] is num) {
      minPushScore = (cloud['min_push_score'] as num).toInt().clamp(5, 10);
      await prefs.setInt('min_push_score', minPushScore);
    }
    if (cloud['local_notify_categories'] is List) {
      final cats = (cloud['local_notify_categories'] as List)
          .map((e) => e.toString())
          .where((e) => e.isNotEmpty)
          .toSet();
      if (cats.isNotEmpty) {
        localNotifyCategories = cats;
        await prefs.setStringList('local_notify_categories', cats.toList());
      }
    }
    if (cloud['quiet_hours_enabled'] is bool) {
      quietHoursEnabled = cloud['quiet_hours_enabled'] as bool;
      await prefs.setBool('quiet_hours_enabled', quietHoursEnabled);
    }
    if (cloud['quiet_hours_range'] is String && (cloud['quiet_hours_range'] as String).isNotEmpty) {
      quietHoursRange = cloud['quiet_hours_range'] as String;
      await prefs.setString('quiet_hours_range', quietHoursRange);
    }
    if (cloud['critical_bypass_quiet'] is bool) {
      criticalBypassQuiet = cloud['critical_bypass_quiet'] as bool;
      await prefs.setBool('critical_bypass_quiet', criticalBypassQuiet);
    }
    if (cloud['android_keep_alive'] is bool) {
      androidKeepAlive = cloud['android_keep_alive'] as bool;
      await prefs.setBool('android_keep_alive', androidKeepAlive);
    }
    if (cloud['win_minimize_to_tray'] is bool) {
      winMinimizeToTray = cloud['win_minimize_to_tray'] as bool;
      await prefs.setBool('win_minimize_to_tray', winMinimizeToTray);
    }
    _safeNotify();
  }

  Future<void> pushCloudPreferences() async {
    if (!authenticated || isLegacyAuth) return;
    syncingCloudPrefs = true;
    _safeNotify();
    try {
      await api.updateEncryptedPreferences(_collectSyncablePreferences());
    } catch (_) {
    } finally {
      syncingCloudPrefs = false;
      _safeNotify();
    }
  }

  // ---------------------------------------------------------------------------
  // Auth & Session Lifecycle
  // ---------------------------------------------------------------------------

  static String _normUrl(String u) => u.trim().replaceAll(RegExp(r'/+$'), '').toLowerCase();

  Future<void> _clearSessionData(SharedPreferences prefs) async {
    liveEvents = [];
    pendingLiveEvents.clear();
    firsthandEvents = [];
    pendingFirsthandEvents.clear();
    archiveEvents = [];
    digests = [];
    selectedDigest = null;
    overview = null;
    selectedEvent = null;
    selectedRelated = [];
    _aiSessions.clear();
    summaryExpandedById.clear();
    drillStack.clear();
    _notifiedIds.clear();
    _notifiedQuantIntentIds.clear();
    _pendingQuantIntentId = null;
    _deferredQuantIntent = null;
    _lastEventId = 0;
    loadedFirsthandOnce = false;
    loadedArchiveOnce = false;
    loadedDigestsOnce = false;
    hasMoreLive = true;
    hasMoreFirsthand = true;
    hasMoreArchive = true;
    unreadLiveNavDot = false;
    unreadFirsthandNavDot = false;
    intelFeedMode = IntelFeedMode.all;
    stockWatchlist = [];
    capital.reset();
    loadError = null;
    await prefs.remove('last_seen_event_id');
    await prefs.remove('cached_live_events_v1');
  }

  Future<void> startAuthenticatedSession({required bool pullCloudPrefs}) async {
    if (pullCloudPrefs) {
      try {
        final me = await api.fetchAuthMe();
        final userMap = me['user'] as Map<String, dynamic>?;
        final cloudPrefs = (me['preferences'] as Map<String, dynamic>?) ?? const {};
        if (userMap != null) {
          final prefs = await SharedPreferences.getInstance();
          if (userMap['username'] is String) {
            loggedInUser = userMap['username'] as String;
            await prefs.setString('auth_username', loggedInUser);
          }
          if (userMap['email'] is String) {
            loggedInEmail = userMap['email'] as String;
            await prefs.setString('auth_email', loggedInEmail);
          }
          if (userMap['email_verified'] is bool) {
            emailVerified = userMap['email_verified'] as bool;
            await prefs.setBool('auth_email_verified', emailVerified);
          }
          _safeNotify();
        }
        if (cloudPrefs.isNotEmpty) {
          await _applyCloudPreferences(cloudPrefs);
        }
      } catch (e) {
        if (e.toString().contains('401')) {
          await handleLogout(remote: false, message: '登录会话已失效，请重新输入账号密码登录');
          return;
        }
      }
    }

    sessionReady = true;
    await refreshLiveEvents(silent: liveEvents.isNotEmpty);
    connectWebSocket();
    _startFallbackPoller();
    _startLatencyProbe();
    unawaited(loadModelSettings());
    unawaited(loadBudgetPolicy());
    unawaited(loadNotificationPolicy());
    unawaited(loadStockWatchlist());
    unawaited(syncDeviceToServer());
    if (Platform.isAndroid && androidKeepAlive) {
      await NativeNotifier.instance.startAndroidKeepAlive('实时在线 · 突发秒级监测中');
    }
    final pending = _pendingEventCode;
    if (pending != null && pending.isNotEmpty) {
      _pendingEventCode = null;
      unawaited(openEventByCode(pending));
    }
    final pendingIntent = _pendingQuantIntentId;
    if (pendingIntent != null && pendingIntent.isNotEmpty) {
      _pendingQuantIntentId = null;
      unawaited(openQuantIntentById(pendingIntent));
    }
  }

  Future<void> onAuthCompleted(AuthResult res) async {
    final prefs = await SharedPreferences.getInstance();
    final prevUrl = _normUrl(prefs.getString('server_url') ?? api.baseUrl);
    if (prevUrl != _normUrl(res.serverUrl)) {
      await _clearSessionData(prefs);
    }
    await prefs.setString('server_url', res.serverUrl);
    await prefs.setString('auth_username', res.username);
    await prefs.setString('auth_email', res.email);
    await prefs.setBool('auth_email_verified', res.emailVerified);
    final written = await SecureVault.instance.write('auth_token', res.sessionToken);
    if (!written) {
      onSystemMessage?.call('警告：本机安全加密存储不可用，重启应用后需重新登录');
    }

    api.baseUrl = res.serverUrl;
    api.apiToken = res.sessionToken;
    authenticated = true;
    isLegacyAuth = res.isLegacy;
    loggedInUser = res.username;
    loggedInEmail = res.email;
    emailVerified = res.emailVerified;
    navIndex = 0;
    _safeNotify();

    if (res.preferences.isNotEmpty) {
      await _applyCloudPreferences(res.preferences);
    } else if (!res.isLegacy) {
      await pushCloudPreferences();
    }
    await startAuthenticatedSession(pullCloudPrefs: false);
  }

  Future<void> handleLogout({bool remote = true, String? message}) async {
    if (remote && !isLegacyAuth) {
      await api.logoutAccount();
    }
    ++_wsGen;
    sessionReady = false;
    _pendingEventCode = null;
    await _wsSub?.cancel();
    _wsSub = null;
    _ws?.sink.close();
    _ws = null;
    _reconnectTimer?.cancel();
    _fallbackPollTimer?.cancel();
    _latencyTimer?.cancel();
    if (Platform.isAndroid) {
      await NativeNotifier.instance.stopAndroidKeepAlive();
    }
    await SecureVault.instance.delete('auth_token');
    final prefs = await SharedPreferences.getInstance();
    await _clearSessionData(prefs);
    await prefs.remove('api_token');
    await prefs.remove('auth_username');
    await prefs.remove('auth_email');
    await prefs.remove('auth_email_verified');
    api.apiToken = '';
    authenticated = false;
    wsConnected = false;
    loggedInUser = '';
    loggedInEmail = '';
    emailVerified = false;
    _safeNotify();
    if (message != null && message.isNotEmpty) {
      onSystemMessage?.call(message);
    }
  }

  Future<void> setBoundEmail(String email, {bool verified = true}) async {
    loggedInEmail = email.trim().toLowerCase();
    emailVerified = verified;
    final prefs = await SharedPreferences.getInstance();
    await prefs.setString('auth_email', loggedInEmail);
    await prefs.setBool('auth_email_verified', emailVerified);
    _safeNotify();
  }

  void handleLifecycleChanged(AppLifecycleState state) {
    appInForeground = state == AppLifecycleState.resumed;
    if (state == AppLifecycleState.resumed && authenticated && sessionReady) {
      if (!wsConnected) connectWebSocket();
      unawaited(pollMissedAlerts());
      unawaited(probeLatency());
    }
  }

  // ---------------------------------------------------------------------------
  // WebSocket, Latency Probe & Fallback Poller
  // ---------------------------------------------------------------------------

  Future<void> probeLatency() async {
    if (api.baseUrl.trim().isEmpty) return;
    final sw = Stopwatch()..start();
    try {
      final ok = await api.checkHealth();
      sw.stop();
      if (ok) {
        lastLatencyMs = sw.elapsedMilliseconds;
        lastSyncAt = DateTime.now();
        _safeNotify();
      }
    } catch (_) {}
  }

  void _startLatencyProbe() {
    _latencyTimer?.cancel();
    unawaited(probeLatency());
    _latencyTimer = Timer.periodic(const Duration(seconds: 45), (_) {
      if (appInForeground && authenticated && sessionReady) {
        unawaited(probeLatency());
      }
    });
  }

  void connectWebSocket() {
    _wsSub?.cancel();
    _ws?.sink.close();
    _ws = null;
    _reconnectTimer?.cancel();
    if (!sessionReady || api.baseUrl.trim().isEmpty) return;
    final gen = ++_wsGen;
    wsConnected = false;
    _safeNotify();
    () async {
      try {
        final ws = api.connectStream(afterId: _lastEventId);
        await ws.ready;
        if (_disposed || gen != _wsGen) {
          await ws.sink.close();
          return;
        }
        _ws = ws;
        wsConnected = true;
        lastSyncAt = DateTime.now();
        _safeNotify();
        _wsSub = _ws!.stream.listen(
          (raw) {
            if (gen != _wsGen) return;
            try {
              final msg = jsonDecode(raw as String) as Map<String, dynamic>;
              handleRawStreamMessage(msg);
            } catch (_) {}
          },
          onError: (_) {
            if (gen == _wsGen) _scheduleReconnect();
          },
          onDone: () {
            if (gen == _wsGen) _scheduleReconnect();
          },
        );
      } catch (_) {
        if (!_disposed && gen == _wsGen) {
          wsConnected = false;
          _safeNotify();
          _scheduleReconnect();
        }
      }
    }();
  }

  void _scheduleReconnect() {
    if (_disposed || !sessionReady) return;
    if (wsConnected) {
      wsConnected = false;
      _safeNotify();
    }
    _reconnectTimer?.cancel();
    _reconnectTimer = Timer(const Duration(seconds: 5), connectWebSocket);
  }

  void _startFallbackPoller() {
    _fallbackPollTimer?.cancel();
    _fallbackPollTimer = Timer.periodic(const Duration(minutes: 2), (_) => pollMissedAlerts());
  }

  bool _shouldFireLocalAlert(IntelEvent ev, {bool ignoreDedup = false}) {
    if (ev.score < minPushScore) return false;
    if (!localNotifyCategories.contains(ev.category)) return false;
    if (ev.pushStatus == 'cooled_down') return false;
    if (serverPushSourceScope == 'firsthand_only' && !ev.isFirsthand) return false;
    if (serverPushSourceScope == 'firsthand_plus_p1' && !ev.isFirsthand && ev.score < 9) {
      return false;
    }
    if (!ignoreDedup && _notifiedIds.contains(ev.id)) return false;
    if (quietHoursEnabled && NativeNotifier.isInQuietHours(quietHoursRange)) {
      if (!(criticalBypassQuiet && ev.score >= 9)) {
        return false;
      }
    }
    return true;
  }

  @visibleForTesting
  bool shouldFireLocalAlertForTest(IntelEvent ev) => _shouldFireLocalAlert(ev);

  Future<void> _syncPersistedNotifiedIds() async {
    try {
      final prefs = await SharedPreferences.getInstance();
      await prefs.reload();
      for (final s in prefs.getStringList(kNotifiedEventIdsKey) ?? const <String>[]) {
        final id = int.tryParse(s);
        if (id != null && id > 0) _notifiedIds.add(id);
      }
    } catch (_) {}
  }

  void _markNotified(int id) {
    if (id <= 0) return;
    _notifiedIds.add(id);
    if (_notifiedIds.length > 400) {
      final keep = _notifiedIds.toList()..sort();
      _notifiedIds
        ..clear()
        ..addAll(keep.skip(keep.length - 200));
    }
    unawaited(recordPersistedNotifiedEventId(id));
  }

  Future<void> _persistLastEventId(int id) async {
    if (id <= _lastEventId) return;
    _lastEventId = id;
    try {
      final prefs = await SharedPreferences.getInstance();
      await prefs.setInt('last_seen_event_id', id);
    } catch (_) {}
  }

  Future<void> _cacheLiveEvents(List<IntelEvent> list) async {
    try {
      final prefs = await SharedPreferences.getInstance();
      final slice = list.take(50).map((e) => e.toJson()).toList();
      await prefs.setString('cached_live_events_v1', jsonEncode(slice));
    } catch (_) {}
  }

  void markQuantIntentNotified(String intentId) {
    final cleanId = intentId.trim();
    if (cleanId.isEmpty) return;
    _notifiedQuantIntentIds.add(cleanId);
    if (_notifiedQuantIntentIds.length > 200) {
      final dropCount = _notifiedQuantIntentIds.length - 100;
      _notifiedQuantIntentIds.removeAll(_notifiedQuantIntentIds.take(dropCount).toList());
    }
  }

  @visibleForTesting
  void handleRawStreamMessage(Map<String, dynamic> msg) {
    final type = msg['type'] as String? ?? '';
    if (type == 'quant_intent') {
      unawaited(capital.refreshQuantSilent());
      final rawPayload = msg['payload'];
      if (rawPayload is Map<String, dynamic>) {
        final intent = QuantOrderIntent.fromJson(rawPayload);
        final nowUnix = DateTime.now().millisecondsSinceEpoch ~/ 1000;
        final status = intent.status.toUpperCase();
        final isPending = status == 'PENDING';
        final notExpired = intent.expiresAt <= 0 || intent.expiresAt > nowUnix;
        if (intent.intentId.isNotEmpty &&
            isPending &&
            notExpired &&
            !_notifiedQuantIntentIds.contains(intent.intentId)) {
          markQuantIntentNotified(intent.intentId);
          final isAndroidBg = _isAndroidPlatform && !appInForeground;
          if (!suppressNativeNotifications) {
            if (Platform.isWindows || isAndroidBg) {
              unawaited(NativeNotifier.instance.showQuantIntentAlert(intent));
            }
          }
          // On Android background, only fire OS notification to avoid blocking future notification taps.
          if (!isAndroidBg && quantPopupPendingApproval) {
            _deliverQuantIntent(intent);
          }
        } else if (status == 'FILLED' &&
            intent.intentId.isNotEmpty &&
            !_notifiedQuantIntentIds.contains('filled:${intent.intentId}')) {
          final isReal = intent.expectedTrdEnv.toUpperCase() == 'REAL';
          if (isReal || quantNotifyPaperAutoFill) {
            markQuantIntentNotified('filled:${intent.intentId}');
            final sideLabel = intent.side.toUpperCase() == 'BUY' ? '买入' : '卖出';
            final symLabel = formatQuantSymbolLabel(intent.symbol, buildQuantSymbolNameMap(stockWatchlist));
            onQuantToastNotice?.call('${isReal ? "实盘" : "模拟盘"}已自动$sideLabel $symLabel');
          }
        }
      }
      return;
    }
    if (msg['event'] is Map<String, dynamic>) {
      final ev = IntelEvent.fromJson(msg['event'] as Map<String, dynamic>);
      handleIncomingStreamEvent(type, ev);
    }
  }

  /// Inserts or buffers incoming realtime events to prevent reading jump while scrolled/paused.
  void ingestLiveEvent(IntelEvent ev, {bool allowBuffer = true}) {
    lastSyncAt = DateTime.now();
    final idx = liveEvents.indexWhere((e) => e.id == ev.id);
    if (idx >= 0) {
      liveEvents[idx] = ev;
    } else {
      final pIdx = pendingLiveEvents.indexWhere((e) => e.id == ev.id);
      if (pIdx >= 0) {
        pendingLiveEvents[pIdx] = ev;
      } else if (liveTab.matches(ev)) {
        final shouldBuffer = allowBuffer && (pauseAutoInsert || isLiveScrolledDown);
        if (shouldBuffer) {
          pendingLiveEvents.insert(0, ev);
          _sortByNewest(pendingLiveEvents);
        } else {
          liveEvents.insert(0, ev);
          _sortByNewest(liveEvents);
        }
        if (navIndex != 0 || intelFeedMode != IntelFeedMode.all) {
          unreadLiveNavDot = true;
        }
      }
    }
    if (ev.isFirsthand) {
      final fIdx = firsthandEvents.indexWhere((e) => e.id == ev.id);
      if (fIdx >= 0) {
        firsthandEvents[fIdx] = ev;
      } else {
        final fpIdx = pendingFirsthandEvents.indexWhere((e) => e.id == ev.id);
        if (fpIdx >= 0) {
          pendingFirsthandEvents[fpIdx] = ev;
        } else {
          final shouldBufferFh = allowBuffer && (pauseAutoInsert || isFirsthandScrolledDown);
          if (shouldBufferFh) {
            pendingFirsthandEvents.insert(0, ev);
            _sortByNewest(pendingFirsthandEvents);
          } else {
            firsthandEvents.insert(0, ev);
            _sortByNewest(firsthandEvents);
          }
          if (navIndex != 0 || intelFeedMode != IntelFeedMode.firsthand) {
            unreadFirsthandNavDot = true;
          }
        }
      }
    }
    if (selectedEvent?.id == ev.id) {
      selectedEvent = ev;
    }
  }

  void flushPendingEvents() {
    if (pendingLiveEvents.isEmpty) return;
    final existingIds = liveEvents.map((e) => e.id).toSet();
    for (final ev in pendingLiveEvents) {
      if (!existingIds.contains(ev.id)) {
        liveEvents.insert(0, ev);
        existingIds.add(ev.id);
      }
    }
    _sortByNewest(liveEvents);
    pendingLiveEvents.clear();
    _safeNotify();
  }

  void flushPendingFirsthandEvents() {
    if (pendingFirsthandEvents.isEmpty) return;
    final existingIds = firsthandEvents.map((e) => e.id).toSet();
    for (final ev in pendingFirsthandEvents) {
      if (!existingIds.contains(ev.id)) {
        firsthandEvents.insert(0, ev);
        existingIds.add(ev.id);
      }
    }
    _sortByNewest(firsthandEvents);
    pendingFirsthandEvents.clear();
    _safeNotify();
  }

  static void _sortByNewest(List<IntelEvent> list) {
    list.sort(
      (a, b) => b.publishedAt != a.publishedAt ? b.publishedAt.compareTo(a.publishedAt) : b.id.compareTo(a.id),
    );
  }

  void handleIncomingStreamEvent(String type, IntelEvent ev) {
    unawaited(_persistLastEventId(ev.id));
    ingestLiveEvent(ev);
    _safeNotify();

    if (_androidFcmPrimary && !appInForeground) {
      _markNotified(ev.id);
      return;
    }
    if (type == 'event.created' && _shouldFireLocalAlert(ev)) {
      _markNotified(ev.id);
      NativeNotifier.instance.showBreakingAlert(ev);
    } else if (type == 'event.major_update' && _shouldFireLocalAlert(ev, ignoreDedup: true)) {
      _markNotified(ev.id);
      NativeNotifier.instance.showBreakingAlert(ev);
    }
  }

  Future<void> pollMissedAlerts({bool? allowLocalAlert}) async {
    if (api.baseUrl.trim().isEmpty || _lastEventId <= 0) return;
    final shouldAlert = allowLocalAlert ?? !_androidFcmPrimary;
    try {
      await _syncPersistedNotifiedIds();
      final missed = await api.fetchEvents(afterId: _lastEventId, limit: 30);
      if (missed.isEmpty) {
        if (!wsConnected) connectWebSocket();
        return;
      }
      var maxId = _lastEventId;
      final toNotify = <IntelEvent>[];
      for (final ev in missed) {
        if (ev.id > maxId) maxId = ev.id;
        ingestLiveEvent(ev);
        if (shouldAlert && _shouldFireLocalAlert(ev)) {
          _markNotified(ev.id);
          toNotify.add(ev);
        } else {
          _notifiedIds.add(ev.id);
        }
      }
      await _persistLastEventId(maxId);
      _safeNotify();
      if (toNotify.isNotEmpty) {
        await NativeNotifier.instance.showBurstSummary(toNotify);
      }
      if (!wsConnected) connectWebSocket();
    } catch (_) {}
  }

  // ---------------------------------------------------------------------------
  // Live Feed Queries
  // ---------------------------------------------------------------------------

  Future<void> setLiveTab(LiveFilterTab tab) async {
    if (liveTab == tab) return;
    liveTab = tab;
    pendingLiveEvents.clear();
    _safeNotify();
    await refreshLiveEvents();
  }

  Future<void> refreshLiveEvents({bool silent = false}) async {
    if (!silent) {
      loadingLive = true;
      loadError = null;
      _safeNotify();
    }
    final sw = Stopwatch()..start();
    try {
      final list = await api.fetchEvents(
        categories: liveTab.apiCategory == 'all' ? null : [liveTab.apiCategory],
        minScore: liveTab.minScore > 1 ? liveTab.minScore : null,
        sort: 'time_desc',
        limit: 40,
      );
      sw.stop();
      if (_disposed) return;
      lastLatencyMs = sw.elapsedMilliseconds;
      lastSyncAt = DateTime.now();
      final maxId = list.fold<int>(_lastEventId, (m, e) => e.id > m ? e.id : m);
      await _persistLastEventId(maxId);
      liveEvents = list;
      pendingLiveEvents.clear();
      hasMoreLive = list.length >= 40;
      loadError = null;
      if (selectedEvent == null && list.isNotEmpty) {
        unawaited(selectEvent(list.first, markAsRead: false));
      }
      if (liveTab == LiveFilterTab.all) {
        unawaited(_cacheLiveEvents(list));
      }
    } catch (e) {
      if (!_disposed) loadError = '连接服务端失败：$e';
    } finally {
      if (!_disposed) {
        loadingLive = false;
        _safeNotify();
      }
    }
  }

  Future<void> loadMoreLive() async {
    if (liveEvents.isEmpty || loadingMoreLive || !hasMoreLive) return;
    loadingMoreLive = true;
    _safeNotify();
    try {
      final oldestId = liveEvents.map((e) => e.id).reduce((a, b) => a < b ? a : b);
      final more = await api.fetchEvents(
        categories: liveTab.apiCategory == 'all' ? null : [liveTab.apiCategory],
        minScore: liveTab.minScore > 1 ? liveTab.minScore : null,
        beforeId: oldestId,
        sort: 'time_desc',
        limit: 35,
      );
      if (_disposed) return;
      final existing = liveEvents.map((e) => e.id).toSet();
      final fresh = more.where((e) => !existing.contains(e.id)).toList();
      liveEvents.addAll(fresh);
      hasMoreLive = more.length >= 35;
    } catch (_) {
    } finally {
      if (!_disposed) {
        loadingMoreLive = false;
        _safeNotify();
      }
    }
  }

  Future<void> setFirsthandTab(FirsthandFilterTab tab) async {
    if (firsthandTab == tab) return;
    firsthandTab = tab;
    _safeNotify();
    if (!loadedFirsthandOnce) {
      await refreshFirsthandEvents();
    }
  }

  Future<void> refreshFirsthandEvents({bool silent = false}) async {
    if (!silent) {
      loadingFirsthand = true;
      _safeNotify();
    }
    try {
      final list = await api.fetchEvents(
        primaryOnly: true,
        sort: 'time_desc',
        limit: 50,
      );
      if (_disposed) return;
      loadedFirsthandOnce = true;
      firsthandEvents = list;
      pendingFirsthandEvents.clear();
      hasMoreFirsthand = list.length >= 50;
      if (selectedEvent == null && list.isNotEmpty) {
        unawaited(selectEvent(list.first, markAsRead: false));
      }
    } catch (_) {
    } finally {
      if (!_disposed) {
        loadingFirsthand = false;
        _safeNotify();
      }
    }
  }

  Future<void> loadMoreFirsthand() async {
    if (firsthandEvents.isEmpty || loadingMoreFirsthand || !hasMoreFirsthand) return;
    loadingMoreFirsthand = true;
    _safeNotify();
    try {
      final oldestId = firsthandEvents.map((e) => e.id).reduce((a, b) => a < b ? a : b);
      final more = await api.fetchEvents(
        primaryOnly: true,
        beforeId: oldestId,
        sort: 'time_desc',
        limit: 40,
      );
      if (_disposed) return;
      final existing = firsthandEvents.map((e) => e.id).toSet();
      final fresh = more.where((e) => !existing.contains(e.id)).toList();
      firsthandEvents.addAll(fresh);
      hasMoreFirsthand = more.length >= 40;
    } catch (_) {
    } finally {
      if (!_disposed) {
        loadingMoreFirsthand = false;
        _safeNotify();
      }
    }
  }

  // ---------------------------------------------------------------------------
  // Selection, Detail, Optimistic Bookmark, Entity Drill-Down & Per-Event AI
  // ---------------------------------------------------------------------------

  Future<void> handleNotificationPayload(String payload) async {
    final clean = payload.trim();
    if (clean.isEmpty) return;
    if (clean.startsWith(NativeNotifier.quantIntentPayloadPrefix)) {
      await openQuantIntentById(clean.substring(NativeNotifier.quantIntentPayloadPrefix.length));
      return;
    }
    await openEventByCode(clean);
  }

  Future<void> openQuantIntentById(String intentId, {bool switchTab = true}) async {
    final cleanId = intentId.trim();
    if (cleanId.isEmpty) return;
    if (Platform.isWindows && !suppressNativeNotifications) {
      try {
        await WindowsTrayController.instance.showMainWindow();
      } catch (_) {}
    }
    if (!authenticated || !sessionReady) {
      _pendingQuantIntentId = cleanId;
      return;
    }
    if (switchTab) {
      setNavIndex(AppNavTab.quant.index);
      await capital.ensureQuantLoaded();
    }
    try {
      final snap = await capital.api.fetchQuantPlatform();
      if (_disposed || !authenticated || !sessionReady) return;
      capital.quantPlatform = snap;
    } catch (_) {
      if (_disposed || !authenticated || !sessionReady) return;
    }
    QuantOrderIntent? matched;
    for (final it in capital.quantPlatform?.pendingIntents ?? const <QuantOrderIntent>[]) {
      if (it.intentId == cleanId) {
        matched = it;
        break;
      }
    }
    if (matched != null) {
      markQuantIntentNotified(cleanId);
      if (switchTab && matched.market.isNotEmpty) {
        capital.setQuantMarket(matched.market);
      }
      _deliverQuantIntent(matched);
    } else if (switchTab) {
      onSystemMessage?.call('该下单审批单已处理或已超过 5 分钟有效期');
    }
  }

  Future<void> openEventByCode(String code) async {
    final cleanCode = code.trim();
    if (!isValidEventCode(cleanCode)) return;
    if (Platform.isWindows && !suppressNativeNotifications) {
      try {
        await WindowsTrayController.instance.showMainWindow();
      } catch (_) {}
    }
    if (!authenticated || !sessionReady) {
      _pendingEventCode = cleanCode;
      return;
    }
    try {
      final detail = await api.fetchEventDetail(cleanCode);
      if (_disposed || !authenticated || !sessionReady) return;
      drillStack.clear();
      selectedEvent = detail.event;
      selectedRelated = detail.related;
      final sess = sessionFor(detail.event.eventCode);
      if (!sess.asking) {
        sess.threads = detail.threads;
      }
      if (navIndex != AppNavTab.intel.index && navIndex != AppNavTab.archive.index) {
        navIndex = AppNavTab.intel.index;
      }
      await markRead(detail.event.id);
      _safeNotify();
      onNotificationEventOpened?.call(detail.event);
    } catch (_) {}
  }

  Future<void> selectEvent(
    IntelEvent ev, {
    bool markAsRead = true,
    bool clearDrill = true,
  }) async {
    if (clearDrill) drillStack.clear();
    selectedEvent = ev;
    selectedRelated = [];
    loadingDetail = true;
    if (markAsRead) {
      readTracker.markRead(ev.id);
      unawaited(_persistReadIds());
    }
    _safeNotify();

    try {
      final detail = await api.fetchEventDetail(ev.eventCode);
      if (_disposed || selectedEvent?.eventCode != ev.eventCode) return;
      selectedEvent = detail.event;
      selectedRelated = detail.related;
      final sess = sessionFor(detail.event.eventCode);
      if (!sess.asking && detail.threads.length >= sess.threads.length) {
        sess.threads = detail.threads;
      }
    } catch (_) {
    } finally {
      if (!_disposed && selectedEvent?.eventCode == ev.eventCode) {
        loadingDetail = false;
        _safeNotify();
      }
    }
  }

  IntelEvent _withBookmark(IntelEvent ev, bool bookmarked) {
    return IntelEvent(
      id: ev.id,
      eventCode: ev.eventCode,
      sourceName: ev.sourceName,
      category: ev.category,
      rawTitle: ev.rawTitle,
      zhTitle: ev.zhTitle,
      summary: ev.summary,
      impactAnalysis: ev.impactAnalysis,
      canonicalUrl: ev.canonicalUrl,
      entities: ev.entities,
      quoteSnapshot: ev.quoteSnapshot,
      score: ev.score,
      tier: ev.tier,
      isBookmarked: bookmarked,
      userNote: ev.userNote,
      pushStatus: ev.pushStatus,
      verificationStatus: ev.verificationStatus,
      verificationNote: ev.verificationNote,
      publishedAt: ev.publishedAt,
      createdAt: ev.createdAt,
    );
  }

  void _replaceEventEverywhere(IntelEvent updated) {
    final li = liveEvents.indexWhere((e) => e.id == updated.id);
    if (li >= 0) liveEvents[li] = updated;
    final pi = pendingLiveEvents.indexWhere((e) => e.id == updated.id);
    if (pi >= 0) pendingLiveEvents[pi] = updated;
    final fi = firsthandEvents.indexWhere((e) => e.id == updated.id);
    if (fi >= 0) firsthandEvents[fi] = updated;
    final fpi = pendingFirsthandEvents.indexWhere((e) => e.id == updated.id);
    if (fpi >= 0) pendingFirsthandEvents[fpi] = updated;
    final ai = archiveEvents.indexWhere((e) => e.id == updated.id);
    if (ai >= 0) archiveEvents[ai] = updated;
    final ri = selectedRelated.indexWhere((e) => e.id == updated.id);
    if (ri >= 0) selectedRelated[ri] = updated;
    if (selectedEvent?.id == updated.id) selectedEvent = updated;
    for (final d in drillStack) {
      final di = d.items.indexWhere((e) => e.id == updated.id);
      if (di >= 0) d.items[di] = updated;
      if (d.focusEvent?.id == updated.id) d.focusEvent = updated;
    }
  }

  /// Optimistic bookmark toggle with automatic rollback on network failure.
  Future<bool> toggleBookmark(IntelEvent ev) async {
    final target = !ev.isBookmarked;
    final optimistic = _withBookmark(ev, target);
    _replaceEventEverywhere(optimistic);
    _safeNotify();
    try {
      final serverEv = await api.setBookmark(ev.eventCode, bookmarked: target);
      if (!_disposed) {
        _replaceEventEverywhere(serverEv);
        _safeNotify();
      }
      return serverEv.isBookmarked;
    } catch (e) {
      if (!_disposed) {
        _replaceEventEverywhere(ev);
        _safeNotify();
        onSystemMessage?.call('收藏同步失败：$e');
      }
      return ev.isBookmarked;
    }
  }

  /// Pushes an in-pane entity timeline drill-down preserving caller's scroll offset.
  Future<DrillDownEntry> openEntityDrillDown(
    String entity, {
    required IntelEvent parentEvent,
    double savedScrollOffset = 0,
  }) async {
    final entry = DrillDownEntry(
      entityName: entity,
      parentEvent: parentEvent,
      savedScrollOffset: savedScrollOffset,
      loading: true,
    );
    drillStack.add(entry);
    _safeNotify();
    try {
      final items = await api.fetchEntityTimeline(entity);
      if (_disposed) return entry;
      entry.items = items;
      entry.loading = false;
    } catch (e) {
      if (!_disposed) {
        entry.error = '拉取实体的时间线失败：$e';
        entry.loading = false;
      }
    }
    _safeNotify();
    return entry;
  }

  DrillDownEntry? popDrillDown() {
    if (drillStack.isEmpty) return null;
    final popped = drillStack.removeLast();
    _safeNotify();
    return popped;
  }

  void clearDrillDown() {
    if (drillStack.isEmpty) return;
    drillStack.clear();
    _safeNotify();
  }

  /// Per-event isolated SSE follow-up: switching events does NOT cancel in-flight generation!
  Future<void> askEventAI(IntelEvent ev, String question) async {
    final q = question.trim();
    if (q.isEmpty || !isValidEventCode(ev.eventCode)) return;
    final session = sessionFor(ev.eventCode);
    if (session.asking) return;

    final gen = ++session._runGen;
    session.draft = '';
    session.asking = true;
    session.status = session.webSearch ? '正在建立连接并联网检索…' : '正在连接模型深度研判…';
    session.streamingText = '';
    session.threads = [
      ...session.threads,
      EventThreadMsg(
        id: 0,
        role: 'user',
        contentMd: q,
        modelUsed: '',
        createdAt: DateTime.now().millisecondsSinceEpoch ~/ 1000,
      ),
    ];
    _safeNotify();

    final buf = StringBuffer();
    var lastFlush = DateTime.fromMillisecondsSinceEpoch(0);

    try {
      await for (final delta in api.streamAsk(
        endpointPath: '/api/v1/events/${Uri.encodeComponent(ev.eventCode)}/ask',
        payload: {'question': q, 'web_search': session.webSearch},
        onStatus: (st) {
          if (!_disposed && gen == session._runGen) {
            session.status = st;
            _safeNotify();
          }
        },
      )) {
        if (_disposed || gen != session._runGen) break;
        buf.write(delta);
        final now = DateTime.now();
        if (now.difference(lastFlush).inMilliseconds >= 65) {
          lastFlush = now;
          session.streamingText = buf.toString();
          _safeNotify();
        }
      }
      final finalText = buf.toString();
      if (!_disposed && finalText.isNotEmpty && gen == session._runGen) {
        session.streamingText = '';
        session.threads = [
          ...session.threads,
          EventThreadMsg(
            id: 0,
            role: 'assistant',
            contentMd: finalText,
            modelUsed: strongModel,
            createdAt: DateTime.now().millisecondsSinceEpoch ~/ 1000,
          ),
        ];
      }
    } catch (e) {
      if (!_disposed && gen == session._runGen) {
        session.streamingText = '⚠️ 请求失败：$e';
      }
    } finally {
      if (!_disposed && gen == session._runGen) {
        session.asking = false;
        session.status = '';
        _safeNotify();
      }
    }
  }

  // ---------------------------------------------------------------------------
  // Archive Queries
  // ---------------------------------------------------------------------------

  static ({int? fromTs, int? toTs}) dateRangeBounds(DateTimeRange? range) {
    if (range == null) return (fromTs: null, toTs: null);
    final start = DateTime(range.start.year, range.start.month, range.start.day);
    final end = DateTime(range.end.year, range.end.month, range.end.day, 23, 59, 59);
    return (
      fromTs: start.millisecondsSinceEpoch ~/ 1000,
      toTs: end.millisecondsSinceEpoch ~/ 1000,
    );
  }

  Future<void> setArchiveQuickFilter(ArchiveQuickFilter filter) async {
    if (archiveQuickFilter == filter) return;
    archiveQuickFilter = filter;
    _safeNotify();
    await refreshArchiveEvents();
  }

  Future<void> refreshArchiveEvents() async {
    loadedArchiveOnce = true;
    loadingArchive = true;
    loadError = null;
    _safeNotify();
    try {
      final q = archiveSearchQuery.trim();
      final bounds = dateRangeBounds(archiveDateRange);
      final list = await api.fetchEvents(
        query: q.isEmpty ? null : q,
        categories: archiveCategory == 'all' ? null : [archiveCategory],
        minScore: archiveMinScore > 1 ? archiveMinScore : null,
        fromTs: bounds.fromTs,
        toTs: bounds.toTs,
        entity: archiveEntity,
        bookmarkedOnly: archiveQuickFilter == ArchiveQuickFilter.bookmarked,
        sort: (q.isNotEmpty && archiveSortMode == 'time_desc') ? 'relevance' : archiveSortMode,
        limit: archiveQuickFilter == ArchiveQuickFilter.read ? 120 : 45,
      );
      if (_disposed) return;
      archiveEvents = list;
      hasMoreArchive = q.isEmpty && list.length >= 45;
    } catch (e) {
      if (!_disposed) loadError = '检索历史库失败：$e';
    } finally {
      if (!_disposed) {
        loadingArchive = false;
        _safeNotify();
      }
    }
  }

  Future<void> loadMoreArchive() async {
    if (archiveEvents.isEmpty || archiveSearchQuery.trim().isNotEmpty || loadingMoreArchive || !hasMoreArchive) {
      return;
    }
    loadingMoreArchive = true;
    _safeNotify();
    try {
      final bounds = dateRangeBounds(archiveDateRange);
      final existing = archiveEvents.map((e) => e.id).toSet();
      if (archiveSortMode == 'score_desc' && existing.length >= 200) {
        hasMoreArchive = false;
        return;
      }
      final oldestId = archiveEvents.map((e) => e.id).reduce((a, b) => a < b ? a : b);
      final newestId = archiveEvents.map((e) => e.id).reduce((a, b) => a > b ? a : b);
      final requestLimit = archiveSortMode == 'score_desc' ? (existing.length + 40).clamp(40, 200) : 40;
      final more = await api.fetchEvents(
        categories: archiveCategory == 'all' ? null : [archiveCategory],
        minScore: archiveMinScore > 1 ? archiveMinScore : null,
        fromTs: bounds.fromTs,
        toTs: bounds.toTs,
        entity: archiveEntity,
        bookmarkedOnly: archiveQuickFilter == ArchiveQuickFilter.bookmarked,
        beforeId: archiveSortMode == 'time_desc' ? oldestId : null,
        afterId: archiveSortMode == 'time_asc' ? newestId : null,
        sort: archiveSortMode,
        limit: requestLimit,
      );
      if (_disposed) return;
      final added = more.where((e) => !existing.contains(e.id)).toList();
      archiveEvents.addAll(added);
      hasMoreArchive =
          added.isNotEmpty && more.length >= requestLimit && (archiveSortMode != 'score_desc' || archiveEvents.length < 200);
    } catch (_) {
    } finally {
      if (!_disposed) {
        loadingMoreArchive = false;
        _safeNotify();
      }
    }
  }

  // ---------------------------------------------------------------------------
  // Daily Digests (Briefing)
  // ---------------------------------------------------------------------------

  Future<void> loadDigests({String? month}) async {
    loadedDigestsOnce = true;
    if (month != null) digestMonthFilter = month;
    loadingDigests = true;
    _safeNotify();
    try {
      final list = await api.fetchDigests(month: digestMonthFilter.isEmpty ? null : digestMonthFilter);
      if (_disposed) return;
      digests = list;
      if (selectedDigest == null && list.isNotEmpty) {
        selectedDigest = list.first;
      } else if (selectedDigest != null && list.isNotEmpty && !list.any((d) => d.id == selectedDigest!.id)) {
        selectedDigest = list.first;
      }
    } catch (_) {
    } finally {
      if (!_disposed) {
        loadingDigests = false;
        _safeNotify();
      }
    }
  }

  void selectDigest(DailyDigest digest) {
    selectedDigest = digest;
    _safeNotify();
  }

  Future<String> generateTodayDigest() async {
    if (generatingDigest) return '';
    generatingDigest = true;
    _safeNotify();
    try {
      final d = await api.generateTodayDigest();
      await loadDigests();
      if (!_disposed) {
        selectedDigest = d;
        _safeNotify();
      }
      return '已生成 ${d.digestDate}《${d.title}》（共提炼 ${d.eventCount} 条情报）';
    } finally {
      if (!_disposed) {
        generatingDigest = false;
        _safeNotify();
      }
    }
  }

  // ---------------------------------------------------------------------------
  // Overview, Models, Server Notification Policy & Device Settings
  // ---------------------------------------------------------------------------

  Future<void> loadOverview({bool refreshQuota = false}) async {
    if (refreshingOverview) return;
    if (refreshQuota) {
      refreshingOverview = true;
      _safeNotify();
    }
    try {
      final ov = await api.fetchOverview(refreshQuota: refreshQuota);
      if (!_disposed) {
        overview = ov;
        _safeNotify();
      }
    } catch (_) {
    } finally {
      if (refreshQuota && !_disposed) {
        refreshingOverview = false;
        _safeNotify();
      }
    }
  }

  Future<void> loadModelSettings() async {
    try {
      final res = await api.fetchModelSettings();
      if (_disposed) return;
      modelSettings = res;
      selectedProvider = res.active.provider;
      fastModel = res.active.fastModel;
      fallbackModel = res.active.fallbackModel;
      strongModel = res.active.strongModel;
      _safeNotify();
    } catch (_) {}
  }

  Future<String> saveModelSettings() async {
    savingModels = true;
    _safeNotify();
    try {
      final updated = await api.updateModelSettings(ModelSelection(
        provider: selectedProvider,
        fastModel: fastModel,
        fallbackModel: fallbackModel,
        strongModel: strongModel,
      ));
      if (!_disposed) {
        modelSettings = updated;
        selectedProvider = updated.active.provider;
        fastModel = updated.active.fastModel;
        fallbackModel = updated.active.fallbackModel;
        strongModel = updated.active.strongModel;
      }
      unawaited(loadOverview());
      return '已热同步至后端：初筛 $fastModel · 兜底 $fallbackModel · 深度 $strongModel';
    } finally {
      if (!_disposed) {
        savingModels = false;
        _safeNotify();
      }
    }
  }

  Future<void> loadBudgetPolicy() async {
    try {
      final bp = await api.fetchBudgetPolicy();
      if (_disposed) return;
      budgetEnabled = bp.enabled;
      budgetEnforceOnLlm = bp.enforceOnLlm;
      budgetMonthlyCapUsd = bp.monthlyCapUsd;
      budgetTwitterCapUsd = bp.twitterCapUsd;
      _safeNotify();
    } catch (_) {}
  }

  Future<String> saveBudgetPolicy({
    required bool enabled,
    required bool enforceOnLlm,
    required double monthlyCapUsd,
    required double twitterCapUsd,
  }) async {
    savingBudgetPolicy = true;
    _safeNotify();
    try {
      final updated = await api.updateBudgetPolicy(BudgetPolicy(
        enabled: enabled,
        monthlyCapUsd: monthlyCapUsd < 0 ? 0 : monthlyCapUsd,
        twitterCapUsd: twitterCapUsd < 0 ? 0 : twitterCapUsd,
        enforceOnLlm: enforceOnLlm,
      ));
      if (!_disposed) {
        budgetEnabled = updated.enabled;
        budgetEnforceOnLlm = updated.enforceOnLlm;
        budgetMonthlyCapUsd = updated.monthlyCapUsd;
        budgetTwitterCapUsd = updated.twitterCapUsd;
      }
      unawaited(loadOverview());
      if (!updated.enabled) {
        return '月度预算熔断保护已关闭并热同步至后端';
      }
      final capStr = updated.monthlyCapUsd > 0 ? '\$${updated.monthlyCapUsd.toStringAsFixed(2)}/月' : '不限总额';
      return '预算策略已热同步：$capStr（LLM熔断：${updated.enforceOnLlm ? '开启' : '关闭'}）';
    } finally {
      if (!_disposed) {
        savingBudgetPolicy = false;
        _safeNotify();
      }
    }
  }

  Future<void> loadNotificationPolicy() async {
    try {
      final p = await api.fetchNotificationPolicy();
      if (_disposed) return;
      serverMinScore = p.minPushScore;
      serverNotifyCategories = p.categories.toSet();
      serverEnableFeishu = p.enableFeishu;
      serverEnableVerify = p.enableVerificationPush;
      serverEnableDailyDigest = p.enableDailyDigest;
      serverPushSourceScope = p.pushSourceScope;
      _safeNotify();
    } catch (_) {}
  }

  Future<void> loadStockWatchlist() async {
    if (api.baseUrl.trim().isEmpty) return;
    loadingStockWatchlist = true;
    _safeNotify();
    try {
      final items = await api.fetchStockWatchlist();
      if (!_disposed) {
        stockWatchlist = items;
      }
    } catch (_) {
    } finally {
      if (!_disposed) {
        loadingStockWatchlist = false;
        _safeNotify();
      }
    }
  }

  Future<StockWatchItem> addStockWatchItem({
    required String symbol,
    String market = '',
    String name = '',
  }) async {
    final added = await api.addStockWatchItem(symbol: symbol, market: market, name: name);
    await loadStockWatchlist();
    return added;
  }

  Future<void> deleteStockWatchItem({required String market, required String symbol}) async {
    await api.deleteStockWatchItem(market: market, symbol: symbol);
    stockWatchlist.removeWhere((w) => w.market == market && w.symbol == symbol);
    _safeNotify();
  }

  Future<String> saveNotificationPolicy() async {
    savingNotifyPolicy = true;
    _safeNotify();
    try {
      final cats = serverNotifyCategories.isEmpty
          ? ['finance', 'ai', 'bigtech', 'world']
          : serverNotifyCategories.toList();
      final updated = await api.updateNotificationPolicy(NotificationPolicy(
        minPushScore: serverMinScore,
        categories: cats,
        enableFeishu: serverEnableFeishu,
        enableVerificationPush: serverEnableVerify,
        enableDailyDigest: serverEnableDailyDigest,
        pushSourceScope: serverPushSourceScope,
      ));
      if (!_disposed) {
        serverMinScore = updated.minPushScore;
        serverNotifyCategories = updated.categories.toSet();
        serverEnableFeishu = updated.enableFeishu;
        serverEnableVerify = updated.enableVerificationPush;
        serverEnableDailyDigest = updated.enableDailyDigest;
        serverPushSourceScope = updated.pushSourceScope;
      }
      return '全局通知策略已热同步至服务端（≥${updated.minPushScore}分推送）';
    } finally {
      if (!_disposed) {
        savingNotifyPolicy = false;
        _safeNotify();
      }
    }
  }

  Future<String> saveLocalAndNodeSettings({
    required String serverUrl,
    required String apiToken,
    required String quietHours,
  }) async {
    final validatedUrl = validateServerBaseUrl(serverUrl, allowDebugLoopback: true);
    if (validatedUrl == null) {
      throw const FormatException('服务端地址必须使用 https:// 并包含有效主机名');
    }

    quietHoursRange = quietHours.trim().isEmpty ? '00:30-07:30' : quietHours.trim();
    final prefs = await SharedPreferences.getInstance();
    await prefs.setInt('min_push_score', minPushScore);
    await prefs.setStringList('local_notify_categories', localNotifyCategories.toList());
    await prefs.setBool('android_keep_alive', androidKeepAlive);
    await prefs.setBool('win_minimize_to_tray', winMinimizeToTray);
    await prefs.setBool('quiet_hours_enabled', quietHoursEnabled);
    await prefs.setString('quiet_hours_range', quietHoursRange);
    await prefs.setBool('critical_bypass_quiet', criticalBypassQuiet);

    final originChanged = _normUrl(validatedUrl) != _normUrl(api.baseUrl);
    final trimmedToken = apiToken.trim();

    if (originChanged) {
      await prefs.setString('server_url', validatedUrl);
      if (isLegacyAuth && trimmedToken.isNotEmpty && trimmedToken != api.apiToken.trim()) {
        final ok = await SecureVault.instance.write('auth_token', trimmedToken);
        if (!ok) {
          throw const FileSystemException('本机安全凭据库写入失败，未切换节点');
        }
        await _clearSessionData(prefs);
        api.baseUrl = validatedUrl;
        api.apiToken = trimmedToken;
      } else {
        // Never send an existing session token to a different server origin.
        api.baseUrl = validatedUrl;
        await handleLogout(remote: false, message: '服务端地址已变更，请在新节点重新登录');
        return '服务端地址已更新，请重新登录新节点';
      }
    } else {
      await prefs.setString('server_url', validatedUrl);
      api.baseUrl = validatedUrl;
      if (isLegacyAuth && trimmedToken.isNotEmpty) {
        final ok = await SecureVault.instance.write('auth_token', trimmedToken);
        if (!ok) {
          throw const FileSystemException('本机安全凭据库写入失败，未保存 Token');
        }
        api.apiToken = trimmedToken;
      }
    }

    connectWebSocket();
    _startFallbackPoller();
    if (Platform.isAndroid) {
      if (androidKeepAlive && api.baseUrl.isNotEmpty) {
        await NativeNotifier.instance.startAndroidKeepAlive('实时在线 · 突发秒级监测中');
      } else {
        await NativeNotifier.instance.stopAndroidKeepAlive();
      }
      if (fcmToken.isEmpty) {
        await retryFcmToken();
      }
    }
    await Future.wait([
      refreshLiveEvents(),
      loadOverview(),
      loadModelSettings(),
      loadBudgetPolicy(),
      loadNotificationPolicy(),
      syncDeviceToServer(),
      pushCloudPreferences(),
    ]);
    _safeNotify();
    return isLegacyAuth ? '配置已永久保存并重新建立实时流' : '配置已加密同步至云端账号并重新建立实时流';
  }

  Future<void> syncDeviceToServer() async {
    if (api.baseUrl.trim().isEmpty || deviceId.isEmpty) return;
    try {
      final enabled = await api.syncDevice(
        deviceId: deviceId,
        deviceName: Platform.isAndroid ? 'Android (ColorOS)' : 'Windows 11 Desktop',
        platform: Platform.isAndroid ? 'android' : 'windows',
        minPushScore: minPushScore,
        categories: localNotifyCategories.toList(),
        quietHours: quietHoursEnabled ? quietHoursRange : '',
        fcmToken: fcmToken,
      );
      if (!_disposed) {
        serverFcmEnabled = enabled;
        _safeNotify();
      }
    } catch (_) {}
  }

  Future<String?> retryFcmToken() async {
    if (!Platform.isAndroid || retryingFcm) return null;
    retryingFcm = true;
    _safeNotify();
    try {
      final tok = await FcmService.instance.fetchOrRefreshToken(
        onToken: (t) {
          fcmToken = t;
          unawaited(_persistFcmToken(t));
          _safeNotify();
        },
      );
      if (tok != null && tok.isNotEmpty) {
        fcmToken = tok;
        await _persistFcmToken(tok);
        await syncDeviceToServer();
        return 'Android FCM 设备 Token 已获取并同步至服务端！';
      }
      return FcmService.instance.statusNote;
    } finally {
      if (!_disposed) {
        retryingFcm = false;
        _safeNotify();
      }
    }
  }

  Future<String> testFcmPush({int delaySec = 5}) async {
    if (testingFcm) return '';
    testingFcm = true;
    _safeNotify();
    try {
      if (Platform.isAndroid && fcmToken.isEmpty) {
        await retryFcmToken();
      }
      await syncDeviceToServer();
      await api.testFcmPush(deviceId: deviceId, delaySec: delaySec);
      return delaySec > 0
          ? '已预约 $delaySec 秒后发送 FCM 高优推送，现在可立即锁屏或划掉后台验证唤醒！'
          : 'FCM 测试推送已发出，请查看系统通知栏。';
    } finally {
      if (!_disposed) {
        testingFcm = false;
        _safeNotify();
      }
    }
  }

  void fireTestNotification() {
    NativeNotifier.instance.showBreakingAlert(IntelEvent(
      id: 999999,
      eventCode: selectedEvent?.eventCode ?? 'EVT-TEST-LOCAL',
      sourceName: 'local',
      category: 'ai',
      rawTitle: 'Local Native Notification Test',
      zhTitle: '原生系统通知自检成功',
      summary: 'Windows 托盘 WinRT Toast / ColorOS 17 高优横幅通道已就绪',
      impactAnalysis: '收到 P1 突发事件时将通过此通道秒级提醒，点击通知可直达详情页。',
      canonicalUrl: '',
      entities: const [],
      quoteSnapshot: const {},
      score: 9,
      tier: 'P1_CRITICAL',
      isBookmarked: false,
      userNote: '',
      pushStatus: 'pushed',
      verificationStatus: 'none',
      verificationNote: '',
      publishedAt: DateTime.now().millisecondsSinceEpoch ~/ 1000,
      createdAt: DateTime.now().millisecondsSinceEpoch ~/ 1000,
    ));
  }

  void notifyLocalChange() => _safeNotify();

  @override
  void dispose() {
    _disposed = true;
    _reconnectTimer?.cancel();
    _fallbackPollTimer?.cancel();
    _latencyTimer?.cancel();
    _wsSub?.cancel();
    _ws?.sink.close();
    capital.dispose();
    api.close();
    super.dispose();
  }
}
