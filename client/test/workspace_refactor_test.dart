import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:intel_hub_client/core/app_theme.dart';
import 'package:intel_hub_client/core/markdown_view.dart';
import 'package:intel_hub_client/core/models.dart';
import 'package:intel_hub_client/core/updater.dart';
import 'package:intel_hub_client/design/design_tokens.dart';
import 'package:intel_hub_client/design/motion_physics.dart';
import 'package:intel_hub_client/state/workspace_store.dart';

IntelEvent _sampleEvent({
  int id = 1,
  String code = 'EVT-20261212-001',
  String category = 'ai',
  int score = 9,
  String impact = '发布新一代推理模型，大幅降低延迟。影响英伟达与云厂商算力需求。',
  List<String> entities = const ['NVIDIA', 'OpenAI'],
}) {
  return IntelEvent(
    id: id,
    eventCode: code,
    sourceName: 'Reuters',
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
}
