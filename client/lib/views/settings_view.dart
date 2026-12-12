import 'dart:io';

import 'package:flutter/material.dart';

import '../core/ai_usage_card.dart';
import '../core/fluid_motion.dart';
import '../core/updater.dart';
import '../design/design_tokens.dart';
import '../platform/fcm_service.dart';
import '../platform/native_notifier.dart';
import '../state/workspace_store.dart';
import '../widgets/ota_update_dialog.dart';

/// Unified Settings & System Control View preserving 100% of production features:
/// Account & Node, Appearance & Motion/Gesture, Local Push & Quiet Hours, FCM diagnostics,
/// Server Global Notification Policy, 3-Slot LLM Models, AI Usage Card, and In-Place OTA Updater.
class SettingsView extends StatefulWidget {
  const SettingsView({
    super.key,
    required this.store,
    required this.isDesktop,
    required this.onShowToast,
  });

  final IntelWorkspaceStore store;
  final bool isDesktop;
  final void Function(String message, {String? actionLabel, VoidCallback? onAction}) onShowToast;

  @override
  State<SettingsView> createState() => _SettingsViewState();
}

class _SettingsViewState extends State<SettingsView> {
  final ScrollController _scrollCtrl = ScrollController();
  late final TextEditingController _urlCtrl;
  late final TextEditingController _tokenCtrl;
  late final TextEditingController _quietCtrl;

  bool _savingLocal = false;
  bool _checkingUpdate = false;

  static const _allCategories = <(String, String)>[
    ('finance', '金融市场'),
    ('ai', 'AI 前沿'),
    ('bigtech', '科技大厂'),
    ('world', '全球宏观'),
  ];

  @override
  void initState() {
    super.initState();
    _urlCtrl = TextEditingController(text: widget.store.api.baseUrl);
    _tokenCtrl = TextEditingController(text: widget.store.api.apiToken);
    _quietCtrl = TextEditingController(text: widget.store.quietHoursRange);
  }

  @override
  void dispose() {
    _scrollCtrl.dispose();
    _urlCtrl.dispose();
    _tokenCtrl.dispose();
    _quietCtrl.dispose();
    super.dispose();
  }

  Future<void> _saveLocalSettings() async {
    setState(() => _savingLocal = true);
    try {
      final msg = await widget.store.saveLocalAndNodeSettings(
        serverUrl: _urlCtrl.text,
        apiToken: _tokenCtrl.text,
        quietHours: _quietCtrl.text,
      );
      widget.onShowToast(msg);
    } catch (e) {
      widget.onShowToast('保存配置失败：$e');
    } finally {
      if (mounted) setState(() => _savingLocal = false);
    }
  }

  Future<void> _checkOtaUpdate() async {
    if (_checkingUpdate) return;
    setState(() => _checkingUpdate = true);
    try {
      final info = await AppUpdater.checkLatest(repoSlug: kDefaultGithubRepo);
      if (!mounted) return;
      if (info.hasUpdate) {
        await showOtaUpdateDialog(context, info);
      } else {
        widget.onShowToast('当前已是最新版本 v$kAppVersion（最新 Release：${info.tagName}）');
      }
    } catch (e) {
      widget.onShowToast('检查更新失败：$e');
    } finally {
      if (mounted) setState(() => _checkingUpdate = false);
    }
  }

  Future<void> _openChangePasswordDialog() async {
    final oldCtrl = TextEditingController();
    final newCtrl = TextEditingController();
    String? err;
    var saving = false;
    var dialogClosed = false;
    final t = context.intelTokens;

    await showDialog<void>(
      context: context,
      builder: (ctx) => StatefulBuilder(
        builder: (ctx, setDlg) => AlertDialog(
          backgroundColor: t.cardBg,
          shape: RoundedRectangleBorder(
            borderRadius: BorderRadius.circular(widget.isDesktop ? 8 : 22),
            side: BorderSide(color: t.borderSubtle),
          ),
          title: const Text('修改登录密码'),
          content: SizedBox(
            width: 360,
            child: Column(
              mainAxisSize: MainAxisSize.min,
              children: [
                TextField(
                  controller: oldCtrl,
                  obscureText: true,
                  decoration: const InputDecoration(labelText: '当前密码'),
                ),
                const SizedBox(height: 12),
                TextField(
                  controller: newCtrl,
                  obscureText: true,
                  decoration: const InputDecoration(labelText: '新密码（至少 8 位）'),
                ),
                if (err != null) ...[
                  const SizedBox(height: 10),
                  Text(err!, style: TextStyle(color: t.danger, fontSize: 12.5)),
                ],
              ],
            ),
          ),
          actions: [
            TextButton(onPressed: () => Navigator.pop(ctx), child: const Text('取消')),
            FilledButton(
              onPressed: saving
                  ? null
                  : () async {
                      if (newCtrl.text.length < 8) {
                        setDlg(() => err = '新密码长度至少 8 位');
                        return;
                      }
                      setDlg(() {
                        saving = true;
                        err = null;
                      });
                      try {
                        await widget.store.api.changePassword(
                          oldPassword: oldCtrl.text,
                          newPassword: newCtrl.text,
                        );
                        if (ctx.mounted) Navigator.pop(ctx);
                        widget.onShowToast('密码已更新，其他设备旧会话已自动下线');
                      } catch (e) {
                        if (!dialogClosed) {
                          setDlg(() {
                            saving = false;
                            err = e.toString().replaceFirst('HttpException: ', '');
                          });
                        }
                      }
                    },
              child: Text(saving ? '提交中…' : '确认修改'),
            ),
          ],
        ),
      ),
    );
    dialogClosed = true;
    await Future<void>.delayed(const Duration(milliseconds: 260));
    oldCtrl.dispose();
    newCtrl.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final store = widget.store;

    final list = ListView(
      controller: _scrollCtrl,
      padding: EdgeInsets.fromLTRB(
        widget.isDesktop ? 24 : 16,
        widget.isDesktop ? 18 : 12,
        widget.isDesktop ? 24 : 16,
        32,
      ),
      children: [
        Row(
          children: [
            Text(
              '系统与偏好设置',
              style: TextStyle(
                fontSize: widget.isDesktop ? 20 : 22,
                fontWeight: FontWeight.w800,
                color: t.textPrimary,
              ),
            ),
            const Spacer(),
            if (store.syncingCloudPrefs)
              Row(
                mainAxisSize: MainAxisSize.min,
                children: [
                  SizedBox(width: 13, height: 13, child: CircularProgressIndicator(strokeWidth: 2, color: t.accent)),
                  const SizedBox(width: 6),
                  Text('云端同步中…', style: TextStyle(fontSize: 12, color: t.accent)),
                ],
              ),
          ],
        ),
        const SizedBox(height: 16),

        // 1. Account & Node
        _SettingsSection(
          title: '账号与服务端节点',
          icon: Icons.dns_outlined,
          isDesktop: widget.isDesktop,
          children: [
            Row(
              children: [
                CircleAvatar(
                  radius: 18,
                  backgroundColor: t.accentSoft,
                  child: Icon(Icons.person_rounded, size: 19, color: t.accent),
                ),
                const SizedBox(width: 12),
                Expanded(
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Text(
                        store.loggedInUser.isNotEmpty ? store.loggedInUser : '已登录账号',
                        style: TextStyle(fontSize: 14.5, fontWeight: FontWeight.w700, color: t.textPrimary),
                      ),
                      Text(
                        store.isLegacyAuth ? '传统 Token 鉴权模式' : '云端加密偏好同步已启用',
                        style: TextStyle(fontSize: 12, color: t.textSecondary),
                      ),
                    ],
                  ),
                ),
                if (!store.isLegacyAuth)
                  TextButton(
                    onPressed: _openChangePasswordDialog,
                    child: const Text('改密码'),
                  ),
                TextButton(
                  onPressed: () => store.handleLogout(remote: true, message: '已退出当前账号'),
                  style: TextButton.styleFrom(foregroundColor: t.danger),
                  child: const Text('退出登录'),
                ),
              ],
            ),
            const SizedBox(height: 12),
            TextField(
              controller: _urlCtrl,
              decoration: const InputDecoration(
                labelText: '后端服务端地址',
                hintText: 'https://your-domain.example',
              ),
            ),
            if (store.isLegacyAuth) ...[
              const SizedBox(height: 10),
              TextField(
                controller: _tokenCtrl,
                obscureText: true,
                decoration: const InputDecoration(labelText: '访问令牌 (Bearer Token)'),
              ),
            ],
            const SizedBox(height: 12),
            Align(
              alignment: Alignment.centerRight,
              child: FilledButton.icon(
                onPressed: _savingLocal ? null : _saveLocalSettings,
                icon: const Icon(Icons.save_rounded, size: 16),
                label: Text(_savingLocal ? '保存并重连中…' : '保存节点与本机通知配置'),
              ),
            ),
          ],
        ),
        const SizedBox(height: 14),

        // 2. Appearance, Motion & Platform Interaction
        _SettingsSection(
          title: '外观、动效与交互体验',
          icon: Icons.palette_outlined,
          isDesktop: widget.isDesktop,
          children: [
            Row(
              children: [
                Text('主题模式', style: TextStyle(fontSize: 13.5, color: t.textPrimary)),
                const Spacer(),
                SegmentedButton<ThemeMode>(
                  segments: const [
                    ButtonSegment(value: ThemeMode.system, label: Text('系统')),
                    ButtonSegment(value: ThemeMode.light, label: Text('浅色')),
                    ButtonSegment(value: ThemeMode.dark, label: Text('深色')),
                  ],
                  selected: {store.themeMode},
                  onSelectionChanged: (sel) => store.setThemeMode(sel.first),
                ),
              ],
            ),
            const SizedBox(height: 8),
            SwitchListTile(
              contentPadding: EdgeInsets.zero,
              title: const Text('高刷新率流畅动效'),
              subtitle: Text(
                Platform.isAndroid
                    ? '当前屏幕协商刷新率：${store.detectedRefreshHz.toStringAsFixed(0)} Hz'
                    : '启用 Windows 惯性平滑滚动与高帧率动画',
              ),
              value: store.highFpsMotion,
              onChanged: (v) => store.setHighFpsMotion(v),
            ),
            SwitchListTile(
              contentPadding: EdgeInsets.zero,
              title: const Text('减弱动效'),
              subtitle: const Text('关闭滑块与抽屉的弹性动画，切换即刻完成'),
              value: store.reducedMotion,
              onChanged: (v) => store.setReducedMotion(v),
            ),
            SwitchListTile(
              contentPadding: EdgeInsets.zero,
              title: const Text('暂停实时流自动顶入'),
              subtitle: const Text('新突发先暂存顶部提示条，手动点击再插入列表'),
              value: store.pauseAutoInsert,
              onChanged: (v) => store.setPauseAutoInsert(v),
            ),
            if (Platform.isWindows)
              SwitchListTile(
                contentPadding: EdgeInsets.zero,
                title: const Text('关闭窗口时最小化到系统托盘'),
                subtitle: const Text('保持后台 WebSocket 实时监听与桌面弹窗提醒'),
                value: store.winMinimizeToTray,
                onChanged: (v) {
                  store.winMinimizeToTray = v;
                  store.notifyLocalChange();
                },
              ),
            if (Platform.isAndroid) ...[
              SwitchListTile(
                contentPadding: EdgeInsets.zero,
                title: const Text('Android 前台保活通知'),
                subtitle: const Text('ColorOS / 国产 ROM 后台长连接保活（已配 FCM 可按需关闭）'),
                value: store.androidKeepAlive,
                onChanged: (v) {
                  store.androidKeepAlive = v;
                  store.notifyLocalChange();
                },
              ),
              const SizedBox(height: 6),
              Text('实时流滑动手势模式', style: TextStyle(fontSize: 13.5, color: t.textPrimary)),
              const SizedBox(height: 8),
              SegmentedButton<AndroidGestureMode>(
                segments: const [
                  ButtonSegment(value: AndroidGestureMode.cardSwipe, label: Text('卡片左右滑')),
                  ButtonSegment(value: AndroidGestureMode.categoryPager, label: Text('横滑切分类')),
                ],
                selected: {store.androidGestureMode},
                onSelectionChanged: (sel) => store.setAndroidGestureMode(sel.first),
              ),
            ],
          ],
        ),
        const SizedBox(height: 14),

        // 3. Local Push & Quiet Hours + Android FCM Diagnostics
        _SettingsSection(
          title: '本机推送提醒与免打扰',
          icon: Icons.notifications_active_outlined,
          isDesktop: widget.isDesktop,
          children: [
            Row(
              children: [
                Text('本机弹窗最低分值：≥ ${store.minPushScore} 分', style: TextStyle(fontSize: 13.5, color: t.textPrimary)),
                Expanded(
                  child: Slider(
                    min: 5,
                    max: 10,
                    divisions: 5,
                    value: store.minPushScore.toDouble(),
                    label: '${store.minPushScore}分',
                    onChanged: (v) {
                      store.minPushScore = v.round();
                      store.notifyLocalChange();
                    },
                  ),
                ),
              ],
            ),
            Wrap(
              spacing: 8,
              runSpacing: 6,
              children: [
                for (final (key, label) in _allCategories)
                  FilterChip(
                    label: Text(label),
                    selected: store.localNotifyCategories.contains(key),
                    onSelected: (sel) {
                      if (sel) {
                        store.localNotifyCategories.add(key);
                      } else if (store.localNotifyCategories.length > 1) {
                        store.localNotifyCategories.remove(key);
                      }
                      store.notifyLocalChange();
                    },
                  ),
              ],
            ),
            const SizedBox(height: 8),
            SwitchListTile(
              contentPadding: EdgeInsets.zero,
              title: const Text('启用夜间免打扰时段'),
              value: store.quietHoursEnabled,
              onChanged: (v) {
                store.quietHoursEnabled = v;
                store.notifyLocalChange();
              },
            ),
            if (store.quietHoursEnabled) ...[
              TextField(
                controller: _quietCtrl,
                decoration: const InputDecoration(
                  labelText: '免打扰时段 (HH:mm-HH:mm)',
                  hintText: '00:30-07:30',
                ),
              ),
              SwitchListTile(
                contentPadding: EdgeInsets.zero,
                title: const Text('9–10 分特急黑天鹅穿透免打扰'),
                value: store.criticalBypassQuiet,
                onChanged: (v) {
                  store.criticalBypassQuiet = v;
                  store.notifyLocalChange();
                },
              ),
            ],
            const SizedBox(height: 8),
            Wrap(
              spacing: 8,
              runSpacing: 8,
              children: [
                OutlinedButton.icon(
                  onPressed: () {
                    store.fireTestNotification();
                    widget.onShowToast('已触发本地系统通知自检');
                  },
                  icon: const Icon(Icons.notifications_outlined, size: 16),
                  label: const Text('本地通知自检'),
                ),
                if (Platform.isAndroid) ...[
                  OutlinedButton.icon(
                    onPressed: store.retryingFcm
                        ? null
                        : () async {
                            final msg = await store.retryFcmToken();
                            if (msg != null && msg.isNotEmpty) widget.onShowToast(msg);
                          },
                    icon: const Icon(Icons.sync_rounded, size: 16),
                    label: Text(store.retryingFcm ? '拉取中…' : '刷新 FCM Token'),
                  ),
                  FilledButton.tonalIcon(
                    onPressed: store.testingFcm
                        ? null
                        : () async {
                            try {
                              final msg = await store.testFcmPush(delaySec: 5);
                              if (msg.isNotEmpty) widget.onShowToast(msg);
                            } catch (e) {
                              widget.onShowToast('FCM 测试失败：$e');
                            }
                          },
                    icon: const Icon(Icons.phonelink_ring_rounded, size: 16),
                    label: Text(store.testingFcm ? '预约中…' : '5秒后息屏 FCM 测试'),
                  ),
                  TextButton(
                    onPressed: () => NativeNotifier.instance.openAndroidNotificationSettings(),
                    child: const Text('系统通知权限'),
                  ),
                  TextButton(
                    onPressed: () => NativeNotifier.instance.openAndroidBatterySettings(),
                    child: const Text('电池白名单'),
                  ),
                ],
              ],
            ),
            if (Platform.isAndroid) ...[
              const SizedBox(height: 8),
              Text(
                'FCM 状态：${FcmService.instance.statusNote} · 服务端回执：${store.serverFcmEnabled ? '已启用' : '未就绪'}',
                style: TextStyle(fontSize: 12, color: t.textSecondary),
              ),
            ],
          ],
        ),
        const SizedBox(height: 14),

        // 4. Server Global Notification Policy
        _SettingsSection(
          title: '服务端全局推送策略（热同步）',
          icon: Icons.campaign_outlined,
          isDesktop: widget.isDesktop,
          children: [
            Row(
              children: [
                Text('服务端全局最低分：≥ ${store.serverMinScore} 分', style: TextStyle(fontSize: 13.5, color: t.textPrimary)),
                Expanded(
                  child: Slider(
                    min: 5,
                    max: 10,
                    divisions: 5,
                    value: store.serverMinScore.toDouble(),
                    onChanged: (v) {
                      store.serverMinScore = v.round();
                      store.notifyLocalChange();
                    },
                  ),
                ),
              ],
            ),
            Wrap(
              spacing: 8,
              runSpacing: 6,
              children: [
                for (final (key, label) in _allCategories)
                  FilterChip(
                    label: Text(label),
                    selected: store.serverNotifyCategories.contains(key),
                    onSelected: (sel) {
                      if (sel) {
                        store.serverNotifyCategories.add(key);
                      } else if (store.serverNotifyCategories.length > 1) {
                        store.serverNotifyCategories.remove(key);
                      }
                      store.notifyLocalChange();
                    },
                  ),
              ],
            ),
            SwitchListTile(
              contentPadding: EdgeInsets.zero,
              title: const Text('飞书群机器人实时推送'),
              value: store.serverEnableFeishu,
              onChanged: (v) {
                store.serverEnableFeishu = v;
                store.notifyLocalChange();
              },
            ),
            SwitchListTile(
              contentPadding: EdgeInsets.zero,
              title: const Text('事件二次核验追推'),
              value: store.serverEnableVerify,
              onChanged: (v) {
                store.serverEnableVerify = v;
                store.notifyLocalChange();
              },
            ),
            SwitchListTile(
              contentPadding: EdgeInsets.zero,
              title: const Text('每日早晚内参定时推送'),
              value: store.serverEnableDailyDigest,
              onChanged: (v) {
                store.serverEnableDailyDigest = v;
                store.notifyLocalChange();
              },
            ),
            Align(
              alignment: Alignment.centerRight,
              child: FilledButton.tonalIcon(
                onPressed: store.savingNotifyPolicy
                    ? null
                    : () async {
                        try {
                          final msg = await store.saveNotificationPolicy();
                          widget.onShowToast(msg);
                        } catch (e) {
                          widget.onShowToast('保存服务端通知策略失败：$e');
                        }
                      },
                icon: const Icon(Icons.cloud_upload_outlined, size: 16),
                label: Text(store.savingNotifyPolicy ? '同步中…' : '热同步全局策略'),
              ),
            ),
          ],
        ),
        const SizedBox(height: 14),

        // 5. LLM Model 3-Slot Orchestration & AI Usage Dashboard
        _buildModelsSection(t),
        if (store.overview != null) ...[
          const SizedBox(height: 14),
          AiUsageCard(
            usage: store.overview!.llmUsage,
            refreshing: store.refreshingOverview,
            onRefresh: () => store.loadOverview(refreshQuota: true),
          ),
        ],
        const SizedBox(height: 14),

        // 6. Client OTA Upgrade Card
        _SettingsSection(
          title: '版本与无缝 OTA 升级',
          icon: Icons.system_update_outlined,
          isDesktop: widget.isDesktop,
          children: [
            Row(
              children: [
                Expanded(
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Text(
                        'informationHub v$kAppVersion',
                        style: TextStyle(fontSize: 14.5, fontWeight: FontWeight.w700, color: t.textPrimary),
                      ),
                      const SizedBox(height: 3),
                      Text(
                        Platform.isWindows
                            ? 'Windows 原地覆盖安装，保留全部登录态与本地配置'
                            : 'Android 应用内直下 APK 并拉起系统覆盖安装，保留登录态与配置',
                        style: TextStyle(fontSize: 12, color: t.textSecondary),
                      ),
                    ],
                  ),
                ),
                const SizedBox(width: 12),
                FilledButton.icon(
                  onPressed: _checkingUpdate ? null : _checkOtaUpdate,
                  icon: _checkingUpdate
                      ? const SizedBox(
                          width: 14,
                          height: 14,
                          child: CircularProgressIndicator(strokeWidth: 2, color: Colors.white),
                        )
                      : const Icon(Icons.update_rounded, size: 17),
                  label: Text(_checkingUpdate ? '检查中…' : '检查更新'),
                ),
              ],
            ),
          ],
        ),
      ],
    );

    if (widget.isDesktop) {
      return Container(
        decoration: BoxDecoration(
          color: t.layerBg,
          borderRadius: BorderRadius.circular(8),
          border: Border.all(color: t.borderSubtle),
        ),
        child: FluidScrollArea(
          controller: _scrollCtrl,
          child: Center(
            child: ConstrainedBox(
              constraints: const BoxConstraints(maxWidth: 880),
              child: list,
            ),
          ),
        ),
      );
    }

    return SafeArea(bottom: false, child: list);
  }

  Widget _buildModelsSection(IntelDesignTokens t) {
    final store = widget.store;
    final ms = store.modelSettings;
    final providers = ms?.providers ?? const [];
    final activeProv = providers.where((p) => p.name == store.selectedProvider).firstOrNull ??
        (providers.isNotEmpty ? providers.first : null);
    final options = activeProv?.models ?? const <String>[];

    List<DropdownMenuItem<String>> buildItems(String current) {
      final ids = <String>{...options, if (current.isNotEmpty) current};
      return ids
          .map((id) => DropdownMenuItem(value: id, child: Text(id, overflow: TextOverflow.ellipsis)))
          .toList();
    }

    return _SettingsSection(
      title: 'AI 三槽位模型路由',
      icon: Icons.memory_rounded,
      isDesktop: widget.isDesktop,
      children: [
        if (providers.isNotEmpty) ...[
          DropdownButtonFormField<String>(
            initialValue: activeProv?.name,
            decoration: const InputDecoration(labelText: '模型服务商'),
            items: [
              for (final p in providers)
                DropdownMenuItem(
                  value: p.name,
                  child: Text(p.name),
                ),
            ],
            onChanged: (v) {
              if (v == null) return;
              store.selectedProvider = v;
              final nextProv = providers.where((p) => p.name == v).firstOrNull;
              if (nextProv != null && nextProv.models.isNotEmpty) {
                store.fastModel = nextProv.models.first;
                store.fallbackModel = nextProv.models.first;
                store.strongModel = nextProv.models.last;
              }
              store.notifyLocalChange();
            },
          ),
          const SizedBox(height: 10),
        ],
        DropdownButtonFormField<String>(
          initialValue: store.fastModel.isNotEmpty ? store.fastModel : null,
          isExpanded: true,
          decoration: const InputDecoration(labelText: '初筛极速模型 (Fast)'),
          items: buildItems(store.fastModel),
          onChanged: (v) {
            if (v == null) return;
            store.fastModel = v;
            store.notifyLocalChange();
          },
        ),
        const SizedBox(height: 10),
        DropdownButtonFormField<String>(
          initialValue: store.fallbackModel.isNotEmpty ? store.fallbackModel : null,
          isExpanded: true,
          decoration: const InputDecoration(labelText: '容错兜底模型 (Fallback)'),
          items: buildItems(store.fallbackModel),
          onChanged: (v) {
            if (v == null) return;
            store.fallbackModel = v;
            store.notifyLocalChange();
          },
        ),
        const SizedBox(height: 10),
        DropdownButtonFormField<String>(
          initialValue: store.strongModel.isNotEmpty ? store.strongModel : null,
          isExpanded: true,
          decoration: const InputDecoration(labelText: '深度研判 / 追问模型 (Strong)'),
          items: buildItems(store.strongModel),
          onChanged: (v) {
            if (v == null) return;
            store.strongModel = v;
            store.notifyLocalChange();
          },
        ),
        const SizedBox(height: 12),
        Align(
          alignment: Alignment.centerRight,
          child: FilledButton.tonalIcon(
            onPressed: store.savingModels
                ? null
                : () async {
                    try {
                      final msg = await store.saveModelSettings();
                      widget.onShowToast(msg);
                    } catch (e) {
                      widget.onShowToast('保存模型配置失败：$e');
                    }
                  },
            icon: const Icon(Icons.auto_awesome_rounded, size: 16),
            label: Text(store.savingModels ? '同步中…' : '热同步模型配置'),
          ),
        ),
      ],
    );
  }
}

class _SettingsSection extends StatelessWidget {
  const _SettingsSection({
    required this.title,
    required this.icon,
    required this.isDesktop,
    required this.children,
  });

  final String title;
  final IconData icon;
  final bool isDesktop;
  final List<Widget> children;

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    return Container(
      padding: EdgeInsets.all(isDesktop ? 16 : 16),
      decoration: BoxDecoration(
        color: t.cardBg,
        borderRadius: BorderRadius.circular(isDesktop ? 8 : 20),
        border: isDesktop ? t.cardBorder() : Border.all(color: t.borderSubtle),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Icon(icon, size: 17, color: t.accent),
              const SizedBox(width: 8),
              Text(
                title,
                style: TextStyle(fontSize: 14.5, fontWeight: FontWeight.w700, color: t.textPrimary),
              ),
            ],
          ),
          const SizedBox(height: 12),
          ...children,
        ],
      ),
    );
  }
}
