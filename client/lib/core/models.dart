import 'dart:convert';

class IntelEvent {
  final int id;
  final String eventCode;
  final String sourceName;
  final String category;
  final String rawTitle;
  final String zhTitle;
  final String summary;
  final String impactAnalysis;
  final String canonicalUrl;
  final List<String> entities;
  final List<String> followUps;
  final Map<String, dynamic> quoteSnapshot;
  final int score;
  final String tier;
  final bool isBookmarked;
  final String userNote;
  final String pushStatus;
  final String verificationStatus;
  final String verificationNote;
  final int publishedAt;
  final int createdAt;
  final String snippet;

  const IntelEvent({
    required this.id,
    required this.eventCode,
    required this.sourceName,
    required this.category,
    required this.rawTitle,
    required this.zhTitle,
    required this.summary,
    required this.impactAnalysis,
    required this.canonicalUrl,
    required this.entities,
    this.followUps = const [],
    required this.quoteSnapshot,
    required this.score,
    required this.tier,
    required this.isBookmarked,
    required this.userNote,
    required this.pushStatus,
    required this.verificationStatus,
    required this.verificationNote,
    required this.publishedAt,
    required this.createdAt,
    this.snippet = '',
  });

  factory IntelEvent.fromJson(Map<String, dynamic> j) {
    Map<String, dynamic> quote = {};
    final qRaw = j['quote_snapshot'];
    if (qRaw is String && qRaw.isNotEmpty && qRaw != '{}') {
      try {
        final decoded = jsonDecode(qRaw);
        if (decoded is Map<String, dynamic>) quote = decoded;
      } catch (_) {}
    } else if (qRaw is Map<String, dynamic>) {
      quote = qRaw;
    }

    return IntelEvent(
      id: (j['id'] as num?)?.toInt() ?? 0,
      eventCode: (j['event_code'] as String?) ?? '',
      sourceName: (j['source_name'] as String?) ?? '',
      category: (j['category'] as String?) ?? 'bigtech',
      rawTitle: (j['raw_title'] as String?) ?? '',
      zhTitle: (j['zh_title'] as String?) ?? '',
      summary: (j['summary'] as String?) ?? '',
      impactAnalysis: (j['impact_analysis'] as String?) ?? '',
      canonicalUrl: (j['canonical_url'] as String?) ?? '',
      entities: ((j['entities'] as List?) ?? const []).map((e) => e.toString()).toList(),
      followUps: ((j['follow_ups'] as List?) ?? const []).map((e) => e.toString()).where((e) => e.trim().isNotEmpty).toList(),
      quoteSnapshot: quote,
      score: (j['score'] as num?)?.toInt() ?? 5,
      tier: (j['tier'] as String?) ?? 'P2_DIGEST',
      isBookmarked: (j['is_bookmarked'] as bool?) ?? false,
      userNote: (j['user_note'] as String?) ?? '',
      pushStatus: (j['push_status'] as String?) ?? '',
      verificationStatus: (j['verification_status'] as String?) ?? 'none',
      verificationNote: (j['verification_note'] as String?) ?? '',
      publishedAt: (j['published_at'] as num?)?.toInt() ?? 0,
      createdAt: (j['created_at'] as num?)?.toInt() ?? 0,
      snippet: (j['snippet'] as String?) ?? '',
    );
  }

  bool get isFirsthand {
    if (eventCode.startsWith('CAP-')) return true;
    final s = sourceName.trim().toLowerCase();
    if (s.startsWith('一手')) return true;
    return s == 'finnhub:ws' ||
        s == 'finnhub:news' ||
        s == 'finnhub_ws' ||
        s == 'finnhub' ||
        s == 'cisa-kev' ||
        s == 'usgs-m6' ||
        s.contains('okx') ||
        s.contains('form 4') ||
        s.contains('日本央行') ||
        s.endsWith('-status');
  }

  Map<String, dynamic> toJson() => {
        'id': id,
        'event_code': eventCode,
        'source_name': sourceName,
        'category': category,
        'raw_title': rawTitle,
        'zh_title': zhTitle,
        'summary': summary,
        'impact_analysis': impactAnalysis,
        'canonical_url': canonicalUrl,
        'entities': entities,
        'follow_ups': followUps,
        'quote_snapshot': quoteSnapshot,
        'score': score,
        'tier': tier,
        'is_bookmarked': isBookmarked,
        'user_note': userNote,
        'push_status': pushStatus,
        'verification_status': verificationStatus,
        'verification_note': verificationNote,
        'published_at': publishedAt,
        'created_at': createdAt,
        'snippet': snippet,
      };

  IntelEvent copyWith({
    bool? isBookmarked,
    String? userNote,
    String? verificationStatus,
    String? verificationNote,
  }) {
    return IntelEvent(
      id: id,
      eventCode: eventCode,
      sourceName: sourceName,
      category: category,
      rawTitle: rawTitle,
      zhTitle: zhTitle,
      summary: summary,
      impactAnalysis: impactAnalysis,
      canonicalUrl: canonicalUrl,
      entities: entities,
      followUps: followUps,
      quoteSnapshot: quoteSnapshot,
      score: score,
      tier: tier,
      isBookmarked: isBookmarked ?? this.isBookmarked,
      userNote: userNote ?? this.userNote,
      pushStatus: pushStatus,
      verificationStatus: verificationStatus ?? this.verificationStatus,
      verificationNote: verificationNote ?? this.verificationNote,
      publishedAt: publishedAt,
      createdAt: createdAt,
      snippet: snippet,
    );
  }

  String get categoryLabel {
    switch (category) {
      case 'finance':
        return '金融/美股';
      case 'ai':
        return 'AI 行业';
      case 'world':
        return '全球突发';
      default:
        return '大厂动态';
    }
  }

  /// Short category label used on high-density cards and tabs.
  String get shortCategoryLabel {
    switch (category) {
      case 'finance':
        return '金融';
      case 'ai':
        return 'AI';
      case 'world':
        return '全球';
      default:
        return '大厂';
    }
  }

  /// Zero-backend-change structured impact view for the 3-row InfoBar card.
  StructuredImpact get structuredImpact => StructuredImpact.fromEvent(this);
}

class StructuredImpact {
  final String fact;
  final String sectors;
  final String logic;

  const StructuredImpact({
    required this.fact,
    required this.sectors,
    required this.logic,
  });

  bool get isEmpty => fact.isEmpty && sectors.isEmpty && logic.isEmpty;

  factory StructuredImpact.fromEvent(IntelEvent ev) {
    final impact = ev.impactAnalysis.trim();
    final summary = ev.summary.trim();
    final entityText = ev.entities.take(5).join(' · ');

    if (impact.isEmpty && summary.isEmpty) {
      return const StructuredImpact(fact: '', sectors: '', logic: '');
    }

    String fact = '';
    String sectors = '';
    String logic = '';

    final lines = impact
        .split(RegExp(r'\r?\n'))
        .map((e) => e.trim().replaceFirst(RegExp(r'^[•\-\*]\s*'), ''))
        .where((e) => e.isNotEmpty)
        .toList();

    for (final line in lines) {
      final lower = line.toLowerCase();
      if (fact.isEmpty && (line.startsWith('核心事实') || line.startsWith('事实') || line.startsWith('标的'))) {
        fact = _stripPrefix(line);
      } else if (sectors.isEmpty && (line.startsWith('受影响板块') || line.startsWith('影响板块') || line.startsWith('板块') || lower.startsWith('sectors'))) {
        sectors = _stripPrefix(line);
      } else if (logic.isEmpty && (line.startsWith('推演逻辑') || line.startsWith('逻辑推演') || line.startsWith('核心影响') || line.startsWith('说明'))) {
        logic = _stripPrefix(line);
      }
    }

    if (fact.isEmpty) {
      if (summary.isNotEmpty) {
        final firstSentence = _firstSentence(summary);
        fact = firstSentence.isNotEmpty ? firstSentence : ev.zhTitle;
      } else {
        fact = ev.zhTitle;
      }
    }
    if (sectors.isEmpty) {
      sectors = entityText.isNotEmpty ? entityText : ev.categoryLabel;
    }
    if (logic.isEmpty) {
      logic = impact.isNotEmpty ? impact : summary;
    }

    return StructuredImpact(fact: fact, sectors: sectors, logic: logic);
  }

  static String _stripPrefix(String line) {
    final idx = line.indexOf('：');
    if (idx > 0 && idx < 12) return line.substring(idx + 1).trim();
    final idxEn = line.indexOf(':');
    if (idxEn > 0 && idxEn < 12) return line.substring(idxEn + 1).trim();
    return line;
  }

  static String _firstSentence(String text) {
    final clean = text.replaceAll(RegExp(r'\s+'), ' ').trim();
    if (clean.length <= 88) return clean;
    final match = RegExp(r'[。！？!?；;]').firstMatch(clean);
    if (match != null && match.end >= 18 && match.end <= 110) {
      return clean.substring(0, match.end).trim();
    }
    return '${clean.substring(0, 86).trim()}…';
  }
}

class EventThreadMsg {
  final int id;
  final String role;
  final String contentMd;
  final String modelUsed;
  final int createdAt;

  const EventThreadMsg({
    required this.id,
    required this.role,
    required this.contentMd,
    required this.modelUsed,
    required this.createdAt,
  });

  factory EventThreadMsg.fromJson(Map<String, dynamic> j) => EventThreadMsg(
        id: (j['id'] as num?)?.toInt() ?? 0,
        role: (j['role'] as String?) ?? 'assistant',
        contentMd: (j['content_md'] as String?) ?? '',
        modelUsed: (j['model_used'] as String?) ?? '',
        createdAt: (j['created_at'] as num?)?.toInt() ?? 0,
      );
}

class EventArticle {
  final int eventId;
  final String eventCode;
  final String canonicalUrl;
  final String status; // ok | paywall | failed
  final String title;
  final String byline;
  final String siteName;
  final String leadImage;
  final String language; // zh | en | other
  final String contentMd;
  final String translatedMd;
  final List<String> images;
  final int charCount;
  final String errorMsg;
  final int fetchedAt;
  final int translatedAt;
  final bool cached;

  const EventArticle({
    required this.eventId,
    required this.eventCode,
    required this.canonicalUrl,
    required this.status,
    required this.title,
    required this.byline,
    required this.siteName,
    required this.leadImage,
    required this.language,
    required this.contentMd,
    required this.translatedMd,
    required this.images,
    required this.charCount,
    required this.errorMsg,
    required this.fetchedAt,
    required this.translatedAt,
    required this.cached,
  });

  bool get isOk => status == 'ok' && contentMd.trim().isNotEmpty;
  bool get isPaywall => status == 'paywall';
  bool get hasTranslation => translatedMd.trim().isNotEmpty;
  bool get isForeignLanguage => language == 'en' || language == 'other';

  factory EventArticle.fromJson(Map<String, dynamic> j) => EventArticle(
        eventId: (j['event_id'] as num?)?.toInt() ?? 0,
        eventCode: (j['event_code'] as String?) ?? '',
        canonicalUrl: (j['canonical_url'] as String?) ?? '',
        status: (j['status'] as String?) ?? 'failed',
        title: (j['title'] as String?) ?? '',
        byline: (j['byline'] as String?) ?? '',
        siteName: (j['site_name'] as String?) ?? '',
        leadImage: (j['lead_image'] as String?) ?? '',
        language: (j['language'] as String?) ?? 'zh',
        contentMd: (j['content_md'] as String?) ?? '',
        translatedMd: (j['translated_md'] as String?) ?? '',
        images: ((j['images'] as List?) ?? const []).map((e) => e.toString()).toList(),
        charCount: (j['char_count'] as num?)?.toInt() ?? 0,
        errorMsg: (j['error_msg'] as String?) ?? '',
        fetchedAt: (j['fetched_at'] as num?)?.toInt() ?? 0,
        translatedAt: (j['translated_at'] as num?)?.toInt() ?? 0,
        cached: (j['cached'] as bool?) ?? false,
      );
}

class DailyDigest {
  final int id;
  final String digestDate;
  final String title;
  final String contentMd;
  final int eventCount;
  final int createdAt;

  const DailyDigest({
    required this.id,
    required this.digestDate,
    required this.title,
    required this.contentMd,
    required this.eventCount,
    required this.createdAt,
  });

  factory DailyDigest.fromJson(Map<String, dynamic> j) => DailyDigest(
        id: (j['id'] as num?)?.toInt() ?? 0,
        digestDate: (j['digest_date'] as String?) ?? '',
        title: (j['title'] as String?) ?? '',
        contentMd: (j['content_md'] as String?) ?? '',
        eventCount: (j['event_count'] as num?)?.toInt() ?? 0,
        createdAt: (j['created_at'] as num?)?.toInt() ?? 0,
      );
}

class SourceHealth {
  final String sourceName;
  final String sourceType;
  final int lastSuccessAt;
  final int consecutiveFails;
  final String lastErrorMsg;

  const SourceHealth({
    required this.sourceName,
    required this.sourceType,
    required this.lastSuccessAt,
    required this.consecutiveFails,
    required this.lastErrorMsg,
  });

  factory SourceHealth.fromJson(Map<String, dynamic> j) => SourceHealth(
        sourceName: (j['source_name'] as String?) ?? '',
        sourceType: (j['source_type'] as String?) ?? '',
        lastSuccessAt: (j['last_success_at'] as num?)?.toInt() ?? 0,
        consecutiveFails: (j['consecutive_fails'] as num?)?.toInt() ?? 0,
        lastErrorMsg: (j['last_error_msg'] as String?) ?? '',
      );
}

class BudgetOverview {
  final String monthKey;
  final double totalUsd;
  final double monthlyCapUsd;
  final bool tripped;

  const BudgetOverview({
    required this.monthKey,
    required this.totalUsd,
    required this.monthlyCapUsd,
    required this.tripped,
  });

  factory BudgetOverview.fromJson(Map<String, dynamic> j) => BudgetOverview(
        monthKey: (j['month_key'] as String?) ?? '',
        totalUsd: (j['total_usd'] as num?)?.toDouble() ?? 0,
        monthlyCapUsd: (j['monthly_cap_usd'] as num?)?.toDouble() ?? 2.8,
        tripped: (j['tripped'] as bool?) ?? false,
      );
}

class BudgetPolicy {
  final bool enabled;
  final double monthlyCapUsd;
  final double twitterCapUsd;
  final bool enforceOnLlm;

  const BudgetPolicy({
    required this.enabled,
    required this.monthlyCapUsd,
    required this.twitterCapUsd,
    required this.enforceOnLlm,
  });

  factory BudgetPolicy.fromJson(Map<String, dynamic> j) => BudgetPolicy(
        enabled: (j['enabled'] as bool?) ?? true,
        monthlyCapUsd: (j['monthly_cap_usd'] as num?)?.toDouble() ?? 2.8,
        twitterCapUsd: (j['twitter_cap_usd'] as num?)?.toDouble() ?? 2.5,
        enforceOnLlm: (j['enforce_on_llm'] as bool?) ?? true,
      );

  Map<String, dynamic> toJson() => {
        'enabled': enabled,
        'monthly_cap_usd': monthlyCapUsd,
        'twitter_cap_usd': twitterCapUsd,
        'enforce_on_llm': enforceOnLlm,
      };
}

class LlmUsageBucket {
  final String key;
  final String label;
  final int requestCount;
  final int promptTokens;
  final int completionTokens;
  final int totalTokens;
  final int estimatedCount;

  const LlmUsageBucket({
    required this.key,
    required this.label,
    required this.requestCount,
    required this.promptTokens,
    required this.completionTokens,
    required this.totalTokens,
    required this.estimatedCount,
  });

  factory LlmUsageBucket.fromJson(Map<String, dynamic> j) => LlmUsageBucket(
        key: (j['key'] as String?) ?? '',
        label: (j['label'] as String?) ?? (j['key'] as String?) ?? '',
        requestCount: (j['request_count'] as num?)?.toInt() ?? 0,
        promptTokens: (j['prompt_tokens'] as num?)?.toInt() ?? 0,
        completionTokens: (j['completion_tokens'] as num?)?.toInt() ?? 0,
        totalTokens: (j['total_tokens'] as num?)?.toInt() ?? 0,
        estimatedCount: (j['estimated_count'] as num?)?.toInt() ?? 0,
      );
}

class QuotaWindow {
  final String status;
  final double usedPercent;
  final double remainingPercent;
  final String resetsAt;

  const QuotaWindow({
    required this.status,
    required this.usedPercent,
    required this.remainingPercent,
    required this.resetsAt,
  });

  factory QuotaWindow.fromJson(Map<String, dynamic> j) => QuotaWindow(
        status: (j['status'] as String?) ?? 'ok',
        usedPercent: (j['used_percent'] as num?)?.toDouble() ?? 0,
        remainingPercent: (j['remaining_percent'] as num?)?.toDouble() ?? 100,
        resetsAt: (j['resets_at'] as String?) ?? '',
      );
}

class SubscriptionQuota {
  final String provider;
  final bool available;
  final int fetchedAt;
  final String error;
  final QuotaWindow? rolling;
  final QuotaWindow? weekly;
  final QuotaWindow? monthly;

  const SubscriptionQuota({
    required this.provider,
    required this.available,
    required this.fetchedAt,
    required this.error,
    this.rolling,
    this.weekly,
    this.monthly,
  });

  factory SubscriptionQuota.fromJson(Map<String, dynamic> j) => SubscriptionQuota(
        provider: (j['provider'] as String?) ?? 'opencode-go',
        available: (j['available'] as bool?) ?? false,
        fetchedAt: (j['fetched_at'] as num?)?.toInt() ?? 0,
        error: (j['error'] as String?) ?? '',
        rolling: j['rolling'] is Map<String, dynamic>
            ? QuotaWindow.fromJson(j['rolling'] as Map<String, dynamic>)
            : null,
        weekly: j['weekly'] is Map<String, dynamic>
            ? QuotaWindow.fromJson(j['weekly'] as Map<String, dynamic>)
            : null,
        monthly: j['monthly'] is Map<String, dynamic>
            ? QuotaWindow.fromJson(j['monthly'] as Map<String, dynamic>)
            : null,
      );
}

class LlmUsageSummary {
  final LlmUsageBucket today;
  final LlmUsageBucket month;
  final List<LlmUsageBucket> daily7d;
  final List<LlmUsageBucket> byScene;
  final List<LlmUsageBucket> byModel;
  final SubscriptionQuota? quota;

  const LlmUsageSummary({
    required this.today,
    required this.month,
    required this.daily7d,
    required this.byScene,
    required this.byModel,
    this.quota,
  });

  factory LlmUsageSummary.fromJson(Map<String, dynamic> j) => LlmUsageSummary(
        today: LlmUsageBucket.fromJson((j['today'] as Map<String, dynamic>?) ?? const {}),
        month: LlmUsageBucket.fromJson((j['month'] as Map<String, dynamic>?) ?? const {}),
        daily7d: ((j['daily_7d'] as List?) ?? const [])
            .map((e) => LlmUsageBucket.fromJson(e as Map<String, dynamic>))
            .toList(),
        byScene: ((j['by_scene'] as List?) ?? const [])
            .map((e) => LlmUsageBucket.fromJson(e as Map<String, dynamic>))
            .toList(),
        byModel: ((j['by_model'] as List?) ?? const [])
            .map((e) => LlmUsageBucket.fromJson(e as Map<String, dynamic>))
            .toList(),
        quota: j['quota'] is Map<String, dynamic>
            ? SubscriptionQuota.fromJson(j['quota'] as Map<String, dynamic>)
            : null,
      );
}

class SystemOverview {
  final int totalEvents;
  final int p1Events24h;
  final int bookmarkedEvents;
  final int totalDigests;
  final int dbSizeBytes;
  final int activeWsClients;
  final List<SourceHealth> sources;
  final BudgetOverview budget;
  final LlmUsageSummary? llmUsage;

  const SystemOverview({
    required this.totalEvents,
    required this.p1Events24h,
    required this.bookmarkedEvents,
    required this.totalDigests,
    required this.dbSizeBytes,
    required this.activeWsClients,
    required this.sources,
    required this.budget,
    this.llmUsage,
  });

  factory SystemOverview.fromJson(Map<String, dynamic> j) => SystemOverview(
        totalEvents: (j['total_events'] as num?)?.toInt() ?? 0,
        p1Events24h: (j['p1_events_24h'] as num?)?.toInt() ?? 0,
        bookmarkedEvents: (j['bookmarked_events'] as num?)?.toInt() ?? 0,
        totalDigests: (j['total_digests'] as num?)?.toInt() ?? 0,
        dbSizeBytes: (j['db_size_bytes'] as num?)?.toInt() ?? 0,
        activeWsClients: (j['active_ws_clients'] as num?)?.toInt() ?? 0,
        sources: ((j['sources'] as List?) ?? const [])
            .map((e) => SourceHealth.fromJson(e as Map<String, dynamic>))
            .toList(),
        budget: BudgetOverview.fromJson((j['budget'] as Map<String, dynamic>?) ?? const {}),
        llmUsage: j['llm_usage'] is Map<String, dynamic>
            ? LlmUsageSummary.fromJson(j['llm_usage'] as Map<String, dynamic>)
            : null,
      );
}

class ModelSelection {
  final String provider;
  final String fastModel;
  final String fallbackModel;
  final String strongModel;

  const ModelSelection({
    required this.provider,
    required this.fastModel,
    required this.fallbackModel,
    required this.strongModel,
  });

  factory ModelSelection.fromJson(Map<String, dynamic> j) => ModelSelection(
        provider: (j['provider'] as String?) ?? 'opencode-go',
        fastModel: (j['fast_model'] as String?) ?? '',
        fallbackModel: (j['fallback_model'] as String?) ?? '',
        strongModel: (j['strong_model'] as String?) ?? '',
      );

  Map<String, dynamic> toJson() => {
        'provider': provider,
        'fast_model': fastModel,
        'fallback_model': fallbackModel,
        'strong_model': strongModel,
      };
}

class ModelProviderCatalog {
  final String name;
  final String baseUrl;
  final List<String> models;

  const ModelProviderCatalog({
    required this.name,
    required this.baseUrl,
    required this.models,
  });

  factory ModelProviderCatalog.fromJson(Map<String, dynamic> j) => ModelProviderCatalog(
        name: (j['name'] as String?) ?? '',
        baseUrl: (j['base_url'] as String?) ?? '',
        models: ((j['models'] as List?) ?? const []).map((e) => e.toString()).toList(),
      );
}

class ModelSettingsResponse {
  final ModelSelection active;
  final List<ModelProviderCatalog> providers;

  const ModelSettingsResponse({
    required this.active,
    required this.providers,
  });

  factory ModelSettingsResponse.fromJson(Map<String, dynamic> j) => ModelSettingsResponse(
        active: ModelSelection.fromJson((j['active'] as Map<String, dynamic>?) ?? const {}),
        providers: ((j['providers'] as List?) ?? const [])
            .map((e) => ModelProviderCatalog.fromJson(e as Map<String, dynamic>))
            .toList(),
      );
}

class NotificationPolicy {
  final int minPushScore;
  final List<String> categories;
  final bool enableFeishu;
  final bool enableVerificationPush;
  final bool enableDailyDigest;
  final String pushSourceScope; // firsthand_plus_p1 | firsthand_only | all

  const NotificationPolicy({
    required this.minPushScore,
    required this.categories,
    required this.enableFeishu,
    required this.enableVerificationPush,
    required this.enableDailyDigest,
    this.pushSourceScope = 'firsthand_plus_p1',
  });

  factory NotificationPolicy.fromJson(Map<String, dynamic> j) => NotificationPolicy(
        minPushScore: (j['min_push_score'] as num?)?.toInt() ?? 8,
        categories: ((j['categories'] as List?) ?? const ['finance', 'ai', 'bigtech', 'world'])
            .map((e) => e.toString())
            .toList(),
        enableFeishu: (j['enable_feishu'] as bool?) ?? true,
        enableVerificationPush: (j['enable_verification_push'] as bool?) ?? true,
        enableDailyDigest: (j['enable_daily_digest'] as bool?) ?? true,
        pushSourceScope: _normalizePushScope(j['push_source_scope']?.toString()),
      );

  static String _normalizePushScope(String? raw) {
    switch (raw?.trim().toLowerCase()) {
      case 'firsthand_only':
        return 'firsthand_only';
      case 'all':
        return 'all';
      default:
        return 'firsthand_plus_p1';
    }
  }

  Map<String, dynamic> toJson() => {
        'min_push_score': minPushScore,
        'categories': categories,
        'enable_feishu': enableFeishu,
        'enable_verification_push': enableVerificationPush,
        'enable_daily_digest': enableDailyDigest,
        'push_source_scope': pushSourceScope,
      };
}

class StockWatchItem {
  final String market; // us | hk | cn
  final String symbol;
  final String name;
  final int createdAt;

  const StockWatchItem({
    required this.market,
    required this.symbol,
    required this.name,
    this.createdAt = 0,
  });

  String get marketLabel => switch (market) {
        'us' => '美股',
        'hk' => '港股',
        'cn' => 'A股',
        'crypto' => '加密',
        _ => market.toUpperCase(),
      };

  factory StockWatchItem.fromJson(Map<String, dynamic> j) => StockWatchItem(
        market: (j['market'] as String?) ?? 'us',
        symbol: (j['symbol'] as String?) ?? '',
        name: (j['name'] as String?) ?? '',
        createdAt: (j['created_at'] as num?)?.toInt() ?? 0,
      );
}
