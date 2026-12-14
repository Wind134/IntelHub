import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:intel_hub_client/core/api_client.dart';
import 'package:intel_hub_client/core/app_theme.dart';
import 'package:intel_hub_client/core/markdown_view.dart';
import 'package:intel_hub_client/core/models.dart';
import 'package:intel_hub_client/core/updater.dart';
import 'package:intel_hub_client/design/design_tokens.dart';
import 'package:intel_hub_client/design/motion_physics.dart';
import 'package:intel_hub_client/platform/font_service.dart';
import 'package:intel_hub_client/state/workspace_store.dart';

IntelEvent _sampleEvent({
  int id = 1,
  String code = 'EVT-20261212-001',
  String sourceName = 'Reuters',
  String category = 'ai',
  int score = 9,
  String impact = '发布新一代推理模型，大幅降低延迟。影响英伟达与云厂商算力需求。',
  List<String> entities = const ['NVIDIA', 'OpenAI'],
}) {
  return IntelEvent(
    id: id,
    eventCode: code,
    sourceName: sourceName,
    category: category,
    rawTitle: 'Sample Raw Title',
    zhTitle: '示例突发情报 #$id',
    summary: '第一段核心事实摘要。\n\n第二段补充细节说明。',
    impactAnalysis: impact,
    canonicalUrl: 'https://example.com/news/$id',
    entities: entities,
    quoteSnapshot: const {},
    score: score,
    tier: score >= 8 ? 'P1_CRITICAL' : 'P2_NORMAL',
    isBookmarked: false,
    userNote: '',
    pushStatus: 'pushed',
    verificationStatus: 'none',
    verificationNote: '',
    publishedAt: 1765500000 + id * 10,
    createdAt: 1765500000 + id * 10,
  );
}

void main() {
  group('StructuredImpact parsing', () {
    test('extracts 3 structured rows cleanly from event fields', () {
      final ev = _sampleEvent();
      final impact = ev.structuredImpact;
      expect(impact.fact, isNotEmpty);
      expect(impact.sectors, contains('NVIDIA'));
      expect(impact.logic, isNotEmpty);
    });

    test('handles empty impactAnalysis with graceful fallback', () {
      final ev = _sampleEvent(impact: '', entities: const []);
      final impact = ev.structuredImpact;
      expect(impact.fact, isNotEmpty);
      expect(impact.sectors, equals(ev.categoryLabel));
      expect(impact.logic, isNotEmpty);
    });
  });

  group('IntelDesignTokens & AppTheme', () {
    test('provides distinct WinUI 3 and Material 3 tokens for Light & Dark', () {
      final winLight = AppTheme.light(desktopOverride: true).extension<IntelDesignTokens>()!;
      final winDark = AppTheme.dark(desktopOverride: true).extension<IntelDesignTokens>()!;
      final m3Light = AppTheme.light(desktopOverride: false).extension<IntelDesignTokens>()!;
      final m3Dark = AppTheme.dark(desktopOverride: false).extension<IntelDesignTokens>()!;

      expect(winLight.isDesktop, isTrue);
      expect(winLight.micaBg, equals(const Color(0xFFF3F3F3)));
      expect(winDark.micaBg, equals(const Color(0xFF202020)));
      expect(m3Light.isDesktop, isFalse);
      expect(m3Light.micaBg, equals(const Color(0xFFF5F7FA)));
      expect(m3Dark.micaBg, equals(const Color(0xFF0F131A)));
    });

    test('MotionPhysics.resolve collapses durations to zero when reducedMotion is enabled', () {
      expect(
        MotionPhysics.resolve(MotionPhysics.m3CategorySlide, reducedMotion: true),
        equals(Duration.zero),
      );
      expect(
        MotionPhysics.resolve(MotionPhysics.winuiSelectorSlide, reducedMotion: false),
        equals(MotionPhysics.winuiSelectorSlide),
      );
    });
  });

  group('ReadStateTracker bounded ring', () {
    test('enforces maxSize cap and round-trips serialization', () {
      final tracker = ReadStateTracker(maxSize: 5);
      for (var i = 1; i <= 8; i++) {
        tracker.markRead(i);
      }
      expect(tracker.length, equals(5));
      expect(tracker.isRead(1), isFalse);
      expect(tracker.isRead(3), isFalse);
      expect(tracker.isRead(4), isTrue);
      expect(tracker.isRead(8), isTrue);

      final serialized = tracker.serialize();
      final restored = ReadStateTracker(maxSize: 5)..hydrate(serialized);
      expect(restored.ids, equals(tracker.ids));
    });
  });

  group('IntelWorkspaceStore pending buffer & per-event AI isolation', () {
    test('buffers incoming events when paused or scrolled down and flushes cleanly', () {
      final store = IntelWorkspaceStore();
      addTearDown(store.dispose);

      store.liveEvents = [_sampleEvent(id: 10)];
      store.pauseAutoInsert = true;
      store.ingestLiveEvent(_sampleEvent(id: 11));

      expect(store.liveEvents.length, equals(1));
      expect(store.pendingLiveEvents.length, equals(1));
      expect(store.pendingMatchingCount, equals(1));

      store.flushPendingEvents();
      expect(store.pendingLiveEvents, isEmpty);
      expect(store.liveEvents.length, equals(2));
      expect(store.liveEvents.first.id, equals(11));
    });

    test('maintains isolated drafts and webSearch flags per eventCode', () {
      final store = IntelWorkspaceStore();
      addTearDown(store.dispose);

      store.updateAiDraft('EVT-A', '分析对算力链影响');
      store.toggleAiWebSearch('EVT-A');
      store.updateAiDraft('EVT-B', '对比历史同类事件');

      expect(store.sessionFor('EVT-A').draft, equals('分析对算力链影响'));
      expect(store.sessionFor('EVT-A').webSearch, isTrue);
      expect(store.sessionFor('EVT-B').draft, equals('对比历史同类事件'));
      expect(store.sessionFor('EVT-B').webSearch, isFalse);
    });

    test('LiveFilterTab matches category and breaking score threshold', () {
      final highAi = _sampleEvent(id: 1, category: 'ai', score: 9);
      final lowFinance = _sampleEvent(id: 2, category: 'finance', score: 6);

      expect(LiveFilterTab.breaking8.matches(highAi), isTrue);
      expect(LiveFilterTab.breaking8.matches(lowFinance), isFalse);
      expect(LiveFilterTab.finance.matches(lowFinance), isTrue);
      expect(LiveFilterTab.finance.matches(highAi), isFalse);
    });
  });

  group('OTA SemVer comparison', () {
    test('detects newer versions including v-prefix and build suffixes', () {
      expect(AppUpdater.isNewer('v1.7.0', '1.6.0'), isTrue);
      expect(AppUpdater.isNewer('v1.7.0', 'v1.7.0'), isFalse);
      expect(AppUpdater.isNewer('1.6.9', '1.7.0+107009'), isFalse);
    });
  });

  group('CJK Markdown bold normalization', () {
    test('fixes CommonMark flanking failures around Chinese punctuation and trailing spaces', () {
      const sample1 = '因此，现阶段较稳妥的理解是：**关税风险上升，尚不能从这条简讯判断。**原始信息也标为“none”。';
      expect(
        normalizeCjkMarkdown(sample1),
        equals('因此，现阶段较稳妥的理解是：**关税风险上升，尚不能从这条简讯判断。** 原始信息也标为“none”。'),
      );

      const sample2 = '- **科创50ETF华夏（588000） **: +¥18.88亿';
      expect(
        normalizeCjkMarkdown(sample2),
        equals('- **科创50ETF华夏（588000）**: +¥18.88亿'),
      );

      const sample3 = '正文`keep **raw** inside code`以及称**“关税”**风险';
      expect(
        normalizeCjkMarkdown(sample3),
        equals('正文`keep **raw** inside code`以及称 **“关税”** 风险'),
      );
    });

    testWidgets('IntelMarkdownView renders CJK bold span without literal asterisks', (tester) async {
      const sample = '因此，现阶段较稳妥的理解是：**关税风险上升，尚不能判断。**原始信息仍待核验。';
      await tester.pumpWidget(
        const MaterialApp(
          home: Scaffold(body: IntelMarkdownView(data: sample)),
        ),
      );
      final selectableTexts = tester.widgetList<SelectableText>(find.byType(SelectableText));
      final rendered = selectableTexts.map((w) => w.textSpan?.toPlainText() ?? w.data ?? '').join();
      expect(rendered, isNot(contains('**')));
      expect(rendered, contains('关税风险上升'));
    });
  });

  group('FontService & adaptive font rendering', () {
    test('classifies variable vs static fonts and preserves CJK-safe fallback chain', () {
      expect(FontService.isVariableFont('Noto Sans SC'), isTrue);
      expect(FontService.isVariableFont('Segoe UI Variable'), isTrue);
      expect(FontService.isVariableFont('Inter'), isTrue);
      expect(FontService.isVariableFont('Microsoft YaHei UI'), isFalse);
      expect(FontService.isVariableFont('LXGW WenKai'), isFalse);
      expect(FontService.isVariableFont('Winter Sans'), isFalse);

      expect(FontService.resolvePrimaryFamily('', isWindowsOverride: true), equals('Noto Sans SC'));
      expect(FontService.resolvePrimaryFamily('Inter', isWindowsOverride: true), equals('Inter'));

      final fallback = FontService.resolveFallbackChain('Inter', isWindowsOverride: true)!;
      expect(fallback, contains('Noto Sans SC'));
      expect(fallback, contains('Microsoft YaHei UI'));
      expect(fallback, isNot(contains('Inter')));
    });

    test('prioritizes recommended CJK fonts over Latin fonts when sorting', () {
      final sorted = FontService.sortSystemFonts(const [
        SystemFontInfo(name: 'Arial', supportsCjk: false),
        SystemFontInfo(name: 'LXGW WenKai', supportsCjk: true),
        SystemFontInfo(name: 'Microsoft YaHei UI', supportsCjk: true),
        SystemFontInfo(name: 'Noto Sans SC', supportsCjk: true),
      ]);
      expect(sorted.first.name, equals('Noto Sans SC'));
      expect(sorted.last.name, equals('Arial'));
    });

    test('disables FontVariation axes on static custom fonts and steps up FontWeight on boost', () {
      final staticTheme = AppTheme.light(
        desktopOverride: true,
        customFontFamily: 'Microsoft YaHei UI',
        fontWeightBoost: 1,
      );
      final staticTokens = staticTheme.extension<IntelDesignTokens>()!;
      expect(staticTokens.useVariableFontAxis, isFalse);
      expect(staticTokens.varRegular, isNull);
      expect(staticTokens.varSemiBold, isNull);
      expect(staticTokens.wRegular, equals(FontWeight.w500));
      expect(staticTokens.wSemiBold, equals(FontWeight.w700));
      expect(staticTheme.textTheme.bodyMedium?.fontFamily, equals('Microsoft YaHei UI'));
      expect(staticTheme.textTheme.bodyMedium?.fontVariations, isNull);

      final varTheme = AppTheme.light(
        desktopOverride: true,
        customFontFamily: '',
        fontWeightBoost: 1,
      );
      final varTokens = varTheme.extension<IntelDesignTokens>()!;
      expect(varTokens.useVariableFontAxis, isTrue);
      expect(varTokens.varRegular?.first.value, equals(490));
      expect(varTokens.varSemiBold?.first.value, equals(700));
    });
  });

  group('Full article reader & no-image mode', () {
    test('parses EventArticle and resolves relative proxy media URLs', () {
      final art = EventArticle.fromJson({
        'event_id': 42,
        'event_code': 'EVT-42',
        'canonical_url': 'https://example.com/post',
        'status': 'ok',
        'title': 'Sample',
        'language': 'en',
        'content_md': 'Hello\n\n![chart](/api/v1/article-image?url=a&sig=b)',
        'translated_md': '你好\n\n![图表](/api/v1/article-image?url=a&sig=b)',
        'images': ['/api/v1/article-image?url=a&sig=b'],
        'char_count': 300,
        'cached': true,
      });
      expect(art.isOk, isTrue);
      expect(art.isForeignLanguage, isTrue);
      expect(art.hasTranslation, isTrue);

      final api = IntelApiClient(baseUrl: 'https://intel.example.com/', apiToken: '');
      expect(
        api.resolveMediaUrl('/api/v1/article-image?url=a&sig=b'),
        equals('https://intel.example.com/api/v1/article-image?url=a&sig=b'),
      );
    });

    testWidgets('IntelMarkdownView collapses embedded images when showImages is false', (tester) async {
      await tester.pumpWidget(
        const MaterialApp(
          home: Scaffold(
            body: IntelMarkdownView(
              data: '正文段落\n\n![架构图](/api/v1/article-image?url=x&sig=y)',
              baseUrl: 'https://intel.example.com',
              showImages: false,
            ),
          ),
        ),
      );
      expect(find.textContaining('已省流隐藏配图：架构图'), findsOneWidget);
    });
  });

  group('Firsthand real-time source tab & classification', () {
    test('identifies firsthand events and routes them into macro/exchange/tech sub-tabs', () {
      final fed = _sampleEvent(id: 101, sourceName: '一手 · 美联储货币政策', category: 'finance');
      final sec = _sampleEvent(id: 102, sourceName: '一手 · SEC 8-K 重大公告', category: 'finance');
      final hf = _sampleEvent(id: 103, sourceName: '一手 · HuggingFace 前沿模型', category: 'ai');
      final media = _sampleEvent(id: 104, sourceName: '36kr', category: 'bigtech');

      expect(fed.isFirsthand, isTrue);
      expect(sec.isFirsthand, isTrue);
      expect(hf.isFirsthand, isTrue);
      expect(media.isFirsthand, isFalse);

      expect(FirsthandFilterTab.macro.matches(fed), isTrue);
      expect(FirsthandFilterTab.exchange.matches(fed), isFalse);
      expect(FirsthandFilterTab.exchange.matches(sec), isTrue);
      expect(FirsthandFilterTab.tech.matches(hf), isTrue);
      expect(FirsthandFilterTab.all.matches(media), isFalse);
    });

    test('mirrors incoming firsthand stream events into firsthandEvents and sets unread dot', () {
      final store = IntelWorkspaceStore();
      addTearDown(store.dispose);

      store.navIndex = 0;
      store.ingestLiveEvent(_sampleEvent(id: 201, sourceName: '36kr', category: 'bigtech'));
      expect(store.firsthandEvents, isEmpty);
      expect(store.unreadFirsthandNavDot, isFalse);

      store.ingestLiveEvent(_sampleEvent(id: 202, sourceName: '一手 · 港交所披露易', category: 'finance'));
      expect(store.firsthandEvents.length, equals(1));
      expect(store.firsthandEvents.first.id, equals(202));
      expect(store.unreadFirsthandNavDot, isTrue);
    });
  });
}
