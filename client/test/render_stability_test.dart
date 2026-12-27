import 'package:flutter/gestures.dart';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:intel_hub_client/core/app_theme.dart';
import 'package:intel_hub_client/core/fluid_motion.dart';
import 'package:intel_hub_client/core/models.dart';
import 'package:intel_hub_client/desktop/winui_controls.dart';
import 'package:intel_hub_client/mobile/m3_swipe_card.dart';
import 'package:intel_hub_client/views/capital_view.dart';

void main() {
  IntelEvent makeEvent() => IntelEvent(
        id: 1,
        eventCode: 'EVT-TEST-1',
        sourceName: '测试信源',
        category: 'finance',
        rawTitle: 'Test event',
        zhTitle: '滚动防斜纹测试卡片',
        summary: '验证静止列表态不挂载多层圆角 ClipRRect，且独立隔离重绘边界。',
        impactAnalysis: '',
        canonicalUrl: 'https://example.com',
        entities: const ['BTC'],
        followUps: const [],
        score: 8,
        tier: 'T1',
        isBookmarked: false,
        userNote: '',
        pushStatus: '',
        verificationStatus: '',
        verificationNote: '',
        quoteSnapshot: const {},
        publishedAt: 1798340000,
        createdAt: 1798340000,
      );

  testWidgets('M3SwipeEventCard omits ClipRRect at rest and wraps in RepaintBoundary', (tester) async {
    await tester.pumpWidget(
      MaterialApp(
        theme: AppTheme.build(brightness: Brightness.light, desktopOverride: false),
        home: Scaffold(
          body: Padding(
            padding: const EdgeInsets.all(14),
            child: M3SwipeEventCard(
              event: makeEvent(),
              isRead: false,
              swipeEnabled: true,
              reducedMotion: false,
              onTap: () {},
              onLongPress: () {},
              onToggleBookmark: () {},
              onToggleRead: () {},
              onAskAI: () {},
            ),
          ),
        ),
      ),
    );
    await tester.pumpAndSettle();

    expect(
      find.descendant(
        of: find.byType(M3SwipeEventCard),
        matching: find.byType(RepaintBoundary),
      ),
      findsWidgets,
    );
    expect(
      find.descendant(
        of: find.byType(M3SwipeEventCard),
        matching: find.byType(ClipRRect),
      ),
      findsNothing,
    );

    // Drag left past touch slop and deliver a follow-up update to verify swipe activates ClipRRect
    final gesture = await tester.startGesture(tester.getCenter(find.byType(M3SwipeEventCard)));
    await gesture.moveBy(const Offset(-30, 0));
    await gesture.moveBy(const Offset(-36, 0));
    await tester.pump();
    expect(
      find.descendant(
        of: find.byType(M3SwipeEventCard),
        matching: find.byType(ClipRRect),
      ),
      findsOneWidget,
    );
    await gesture.up();
    await tester.pumpAndSettle();
  });

  testWidgets('WinLivePulseDot and CapitalPanelCard isolate repaints via RepaintBoundary', (tester) async {
    await tester.pumpWidget(
      MaterialApp(
        theme: AppTheme.light(),
        home: const Scaffold(
          body: Column(
            children: [
              WinLivePulseDot(color: Colors.green, animate: true),
              CapitalPanelCard(child: Text('量化卡片')),
            ],
          ),
        ),
      ),
    );
    await tester.pump(const Duration(milliseconds: 50));

    expect(
      find.descendant(
        of: find.byType(WinLivePulseDot),
        matching: find.byType(RepaintBoundary),
      ),
      findsOneWidget,
    );
    expect(
      find.descendant(
        of: find.byType(CapitalPanelCard),
        matching: find.byType(RepaintBoundary),
      ),
      findsOneWidget,
    );
  });

  testWidgets('FluidScrollArea snaps Windows mouse-wheel settling onto physical pixel grid', (tester) async {
    final ctrl = ScrollController();
    addTearDown(ctrl.dispose);
    tester.view.devicePixelRatio = 1.5;
    addTearDown(tester.view.resetDevicePixelRatio);

    await tester.pumpWidget(
      MaterialApp(
        theme: AppTheme.light(),
        home: Scaffold(
          body: SizedBox(
            height: 400,
            child: FluidScrollArea(
              controller: ctrl,
              forceWindowsOverride: true,
              child: ListView.builder(
                controller: ctrl,
                itemExtent: 50,
                itemCount: 40,
                itemBuilder: (_, i) => Text('Row $i'),
              ),
            ),
          ),
        ),
      ),
    );

    final center = tester.getCenter(find.byType(ListView));
    tester.binding.handlePointerEvent(
      PointerScrollEvent(
        position: center,
        kind: PointerDeviceKind.mouse,
        scrollDelta: const Offset(0, 100),
      ),
    );
    await tester.pump(const Duration(milliseconds: 16));
    await tester.pump(const Duration(milliseconds: 16));
    final midPx = ctrl.offset * 1.5;
    expect((midPx - midPx.roundToDouble()).abs(), lessThan(0.01));

    await tester.pumpAndSettle();
    expect(ctrl.offset, greaterThan(90));
    expect(ctrl.offset, lessThan(130));
  });
}
