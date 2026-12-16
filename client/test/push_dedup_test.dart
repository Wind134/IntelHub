import 'package:flutter_test/flutter_test.dart';
import 'package:shared_preferences/shared_preferences.dart';

import 'package:intel_hub_client/core/models.dart';
import 'package:intel_hub_client/platform/fcm_service.dart';
import 'package:intel_hub_client/platform/native_notifier.dart';
import 'package:intel_hub_client/state/workspace_store.dart';

IntelEvent _sampleBreakingEvent({int id = 101, String eventCode = 'EVT-20261216-101'}) {
  return IntelEvent(
    id: id,
    eventCode: eventCode,
    sourceName: 'reuters',
    category: 'ai',
    rawTitle: 'Sample Breaking News',
    zhTitle: '测试突发事件',
    summary: '摘要内容',
    impactAnalysis: '影响分析',
    canonicalUrl: 'https://example.com/news',
    entities: const ['AI'],
    quoteSnapshot: const {},
    score: 9,
    tier: 'P1_CRITICAL',
    isBookmarked: false,
    userNote: '',
    pushStatus: 'pushed',
    verificationStatus: 'none',
    verificationNote: '',
    publishedAt: 1797430000,
    createdAt: 1797430000,
  );
}

void main() {
  group('Android Push Deduplication Guards', () {
    test('androidNotificationIdFor aligns non-empty eventCode with FCM id=0 slot', () {
      expect(
        NativeNotifier.androidNotificationIdFor(
          _sampleBreakingEvent(id: 6778, eventCode: 'EVT-20261216-6778'),
        ),
        equals(0),
      );
      expect(
        NativeNotifier.androidNotificationIdFor(
          _sampleBreakingEvent(id: 6778, eventCode: ''),
        ),
        equals(26778),
      );
    });

    test('persisted FCM token keeps isAndroidFcmPrimary true across cold start without proxy', () async {
      SharedPreferences.setMockInitialValues({
        kPersistedFcmTokenKey: 'fkZluIQiSLOL1Jca2xxs_sample_token',
      });

      final store = IntelWorkspaceStore();
      store.androidPlatformOverride = true;
      addTearDown(store.dispose);

      // Simulate hydrating persisted FCM token without FcmService.isAvailable being true.
      final prefs = await SharedPreferences.getInstance();
      store.fcmToken = prefs.getString(kPersistedFcmTokenKey) ?? '';

      expect(FcmService.instance.isAvailable, isFalse);
      expect(store.isAndroidFcmPrimary, isTrue);

      // In background mode, incoming WS events must not re-fire local alert and should mark id notified.
      store.appInForeground = false;
      final ev = _sampleBreakingEvent(id: 888, eventCode: 'EVT-20261216-888');
      store.handleIncomingStreamEvent('event.created', ev);

      expect(store.liveEvents.any((e) => e.id == 888), isTrue);
    });
  });
}
