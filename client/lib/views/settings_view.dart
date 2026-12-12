import 'dart:io';

import 'package:flutter/material.dart';

import '../core/ai_usage_card.dart';
import '../core/fluid_motion.dart';
import '../core/updater.dart';
import '../desktop/winui_controls.dart';
import '../design/design_tokens.dart';
import '../design/motion_physics.dart';
import '../platform/fcm_service.dart';
import '../platform/native_notifier.dart';
import '../state/workspace_store.dart';
import '../widgets/ota_update_dialog.dart';

enum _SettingsSectionId {
  appearance('外观与体验', '主题、动效与交互习惯', Icons.palette_outlined, Icons.palette_rounded),
  account('账号与节点', '登录会话与服务端地址', Icons.dns_outlined, Icons.dns_rounded),
  notifications('推送与提醒', '本机弹窗、免打扰与全局策略', Icons.notifications_none_rounded, Icons.notifications_rounded),
  ai('AI 模型与用量', '三槽位模型路由与额度账本', Icons.auto_awesome_outlined, Icons.auto_awesome_rounded),
  about('关于与更新', '版本信息与无缝 OTA 升级', Icons.system_update_outlined, Icons.system_update_rounded);

  const _SettingsSectionId(this.title, this.subtitle, this.icon, this.activeIcon);
  final String title;
  final String subtitle;
  final IconData icon;
  final IconData activeIcon;
}

/// Unified Settings View with 5 scalable sub-sections:
/// - Desktop: Windows 11 left sub-navigation sidebar (220px) + focused right content pane
/// - Mobile: Material 3 scrollable section chips + focused single-section content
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

  _SettingsSectionId _activeSection = _SettingsSectionId.appearance;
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

  void _selectSection(_SettingsSectionId section) {
    if (_activeSection == section) return;
    setState(() => _activeSection = section);
    if (_scrollCtrl.hasClients) {
      _scrollCtrl.jumpTo(0);
    }
    if (section == _SettingsSectionId.ai) {
      widget.store.loadModelSettings();
      widget.store.loadOverview();
    } else if (section == _SettingsSectionId.notifications) {
      widget.store.loadNotificationPolicy();
    }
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

    Future<void> submit(BuildContext ctx, StateSetter setDlg) async {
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
    }

    await showDialog<void>(
      context: context,
      barrierColor: Colors.black.withValues(alpha: 0.32),
      builder: (ctx) => StatefulBuilder(
        builder: (ctx, setDlg) => Dialog(
          backgroundColor: Colors.transparent,
          elevation: 0,
          child: ConstrainedBox(
            constraints: const BoxConstraints(maxWidth: 400),
            child: Container(
              decoration: BoxDecoration(
                color: t.layerBg,
                borderRadius: BorderRadius.circular(widget.isDesktop ? 8 : 22),
                border: Border.all(color: t.borderControl),
              ),
              clipBehavior: Clip.antiAlias,
              child: Column(
                mainAxisSize: MainAxisSize.min,
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  Padding(
                    padding: const EdgeInsets.fromLTRB(22, 18, 22, 16),
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      mainAxisSize: MainAxisSize.min,
                      children: [
                        Text('修改登录密码', style: TextStyle(fontSize: 16, fontWeight: FontWeight.w600, color: t.textPrimary)),
                        const SizedBox(height: 14),
                        if (widget.isDesktop) ...[
                          WinTextBox(controller: oldCtrl, obscureText: true, placeholder: '当前密码'),
                          const SizedBox(height: 10),
                          WinTextBox(controller: newCtrl, obscureText: true, placeholder: '新密码（至少 8 位）'),
                        ] else ...[
                          TextField(controller: oldCtrl, obscureText: true, decoration: const InputDecoration(labelText: '当前密码')),
                          const SizedBox(height: 10),
                          TextField(controller: newCtrl, obscureText: true, decoration: const InputDecoration(labelText: '新密码（至少 8 位）')),
                        ],
                        if (err != null) ...[
                          const SizedBox(height: 8),
                          Text(err!, style: TextStyle(color: t.danger, fontSize: 12)),
                        ],
                      ],
                    ),
                  ),
                  Container(
                    padding: const EdgeInsets.symmetric(horizontal: 22, vertical: 13),
                    decoration: BoxDecoration(
                      color: t.micaBg,
                      border: Border(top: BorderSide(color: t.borderSubtle)),
                    ),
                    child: Row(
                      mainAxisAlignment: MainAxisAlignment.end,
                      children: [
                        WinButton(label: '取消', onPressed: () => Navigator.pop(ctx)),
                        const SizedBox(width: 8),
                        WinButton(
                          variant: WinButtonVariant.accent,
                          label: saving ? '提交中…' : '确认修改',
                          onPressed: saving ? null : () => submit(ctx, setDlg),
                        ),
                      ],
                    ),
                  ),
                ],
              ),
            ),
          ),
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

    if (widget.isDesktop) {
      return Row(
        children: [
          // Left WinUI 3 Settings Sub-Navigation Pane (228px)
          RepaintBoundary(
            child: Container(
              width: 228,
              decoration: BoxDecoration(
                color: t.layerBg,
                borderRadius: BorderRadius.circular(8),
                border: Border.all(color: t.borderSubtle),
              ),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Padding(
                    padding: const EdgeInsets.fromLTRB(16, 16, 14, 12),
                    child: Row(
                      children: [
                        Text(
                          '系统设置',
                          style: TextStyle(
                            fontSize: 16,
                            fontWeight: t.wSemiBold,
                            fontVariations: t.varSemiBold,
                            color: t.textPrimary,
                          ),
                        ),
                        const Spacer(),
                        if (store.syncingCloudPrefs)
                          SizedBox(
                            width: 13,
                            height: 13,
                            child: CircularProgressIndicator(strokeWidth: 1.8, color: t.accent),
                          ),
                      ],
                    ),
                  ),
                  Divider(height: 1, color: t.borderSubtle),
                  Expanded(
                    child: ListView(
                      padding: const EdgeInsets.all(8),
                      children: [
                        for (final sec in _SettingsSectionId.values) ...[
                          _DesktopSubNavItem(
                            section: sec,
                            selected: _activeSection == sec,
                            onTap: () => _selectSection(sec),
                          ),
                          const SizedBox(height: 4),
                        ],
                      ],
                    ),
                  ),
                  Divider(height: 1, color: t.borderSubtle),
                  Padding(
                    padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 10),
                    child: Row(
                      children: [
                        Container(
                          width: 24,
                          height: 24,
                          decoration: BoxDecoration(
                            color: t.accentSoft,
                            borderRadius: BorderRadius.circular(99),
                          ),
                          alignment: Alignment.center,
                          child: Icon(Icons.person_outline_rounded, size: 14, color: t.accent),
                        ),
                        const SizedBox(width: 8),
                        Expanded(
                          child: Text(
                            store.loggedInUser.isNotEmpty ? store.loggedInUser : 'v$kAppVersion',
                            maxLines: 1,
                            overflow: TextOverflow.ellipsis,
                            style: TextStyle(fontSize: 12, color: t.textSecondary),
                          ),
                        ),
                        Text('v$kAppVersion', style: TextStyle(fontSize: 11, color: t.textTertiary)),
                      ],
                    ),
                  ),
                ],
              ),
            ),
          ),
          const SizedBox(width: 8),

          // Right Focused Content Pane
          Expanded(
            child: RepaintBoundary(
              child: Container(
                decoration: BoxDecoration(
                  color: t.layerBg,
                  borderRadius: BorderRadius.circular(8),
                  border: Border.all(color: t.borderSubtle),
                ),
                child: FluidScrollArea(
                  controller: _scrollCtrl,
                  child: ListView(
                    controller: _scrollCtrl,
                    padding: const EdgeInsets.fromLTRB(28, 22, 28, 32),
                    children: [
                      _buildDesktopSectionHeader(t),
                      const SizedBox(height: 18),
                      ..._buildDesktopActiveSection(t, store),
                    ],
                  ),
                ),
              ),
            ),
          ),
        ],
      );
    }

    // Mobile Material 3 Expressive: Top scrollable section pills + focused active section
    return SafeArea(
      bottom: false,
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Padding(
            padding: const EdgeInsets.fromLTRB(16, 12, 16, 8),
            child: Text(
              '系统与偏好设置',
              style: TextStyle(fontSize: 21, fontWeight: FontWeight.w800, color: t.textPrimary),
            ),
          ),
          SizedBox(
            height: 44,
            child: ListView.separated(
              padding: const EdgeInsets.symmetric(horizontal: 14),
              scrollDirection: Axis.horizontal,
              itemCount: _SettingsSectionId.values.length,
              separatorBuilder: (_, __) => const SizedBox(width: 8),
              itemBuilder: (_, i) {
                final sec = _SettingsSectionId.values[i];
                final selected = _activeSection == sec;
                return ChoiceChip(
                  avatar: Icon(
                    selected ? sec.activeIcon : sec.icon,
                    size: 16,
                    color: selected ? t.accentOnContainer : t.textSecondary,
                  ),
                  label: Text(sec.title),
                  selected: selected,
                  showCheckmark: false,
                  onSelected: (_) {
                    IntelHaptics.selection();
                    _selectSection(sec);
                  },
                );
              },
            ),
          ),
          const SizedBox(height: 6),
          Expanded(
            child: ListView(
              controller: _scrollCtrl,
              padding: const EdgeInsets.fromLTRB(16, 6, 16, 32),
              children: _buildMobileActiveSection(t, store),
            ),
          ),
        ],
      ),
    );
  }

  Widget _buildDesktopSectionHeader(IntelDesignTokens t) {
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text(
          _activeSection.title,
          style: TextStyle(
            fontSize: 20,
            fontWeight: t.wSemiBold,
            fontVariations: t.varSemiBold,
            color: t.textPrimary,
          ),
        ),
        const SizedBox(height: 3),
        Text(
          _activeSection.subtitle,
          style: TextStyle(fontSize: 12.5, color: t.textSecondary),
        ),
      ],
    );
  }

  // ---------------------------------------------------------------------------
  // Desktop Sub-Sections (clean, zero scroll fatigue, scales infinitely)
  // ---------------------------------------------------------------------------

  List<Widget> _buildDesktopActiveSection(IntelDesignTokens t, IntelWorkspaceStore store) {
    switch (_activeSection) {
      case _SettingsSectionId.appearance:
        return _desktopAppearance(t, store);
      case _SettingsSectionId.account:
        return _desktopAccount(t, store);
      case _SettingsSectionId.notifications:
        return _desktopNotifications(t, store);
      case _SettingsSectionId.ai:
        return _desktopAiModels(t, store);
      case _SettingsSectionId.about:
        return _desktopAbout(t);
    }
  }

  List<Widget> _desktopAppearance(IntelDesignTokens t, IntelWorkspaceStore store) {
    return [
      WinSettingsRowCard(
        icon: Icons.palette_outlined,
        title: '应用外观模式',
        description: '在 Windows 11 浅色云母与深色云母主题之间切换',
        trailing: WinSegmentedBar<ThemeMode>(
          value: store.themeMode,
          options: const [
            (value: ThemeMode.system, label: '系统'),
            (value: ThemeMode.light, label: '浅色'),
            (value: ThemeMode.dark, label: '深色'),
          ],
          onChanged: (m) => store.setThemeMode(m),
        ),
      ),
      const SizedBox(height: 6),
      WinSettingsRowCard(
        icon: Icons.animation_rounded,
        title: '精简动效 (Reduced Motion)',
        description: '关闭导航指示条、筛选滑块与抽屉过渡，切换为 0ms 瞬切',
        trailing: WinToggleSwitch(
          value: store.reducedMotion,
          reducedMotion: store.reducedMotion,
          onChanged: (v) => store.setReducedMotion(v),
        ),
      ),
      const SizedBox(height: 6),
      WinSettingsRowCard(
        icon: Icons.pause_circle_outline_rounded,
        title: '暂停实时自动插入',
        description: '开启后所有新突发暂存于顶部气泡，避免阅读时列表位移',
        trailing: WinToggleSwitch(
          value: store.pauseAutoInsert,
          reducedMotion: store.reducedMotion,
          onChanged: (v) => store.setPauseAutoInsert(v),
        ),
      ),
      const SizedBox(height: 6),
      WinSettingsRowCard(
        icon: Icons.speed_rounded,
        title: '高刷惯性平滑滚动',
        description: '针对 Windows 高刷新率显示器开启滚轮阻尼平滑滚动',
        trailing: WinToggleSwitch(
          value: store.highFpsMotion,
          reducedMotion: store.reducedMotion,
          onChanged: (v) => store.setHighFpsMotion(v),
        ),
      ),
      if (Platform.isWindows) ...[
        const SizedBox(height: 6),
        WinSettingsRowCard(
          icon: Icons.minimize_rounded,
          title: '关闭窗口时隐藏到系统托盘',
          description: '保持后台 WebSocket 秒级监听与 Windows 原生 Toast 弹窗',
          trailing: WinToggleSwitch(
            value: store.winMinimizeToTray,
            reducedMotion: store.reducedMotion,
            onChanged: (v) {
              store.winMinimizeToTray = v;
              store.notifyLocalChange();
            },
          ),
        ),
      ],
      const SizedBox(height: 22),
      _sectionHeading('全局键盘快捷键', t),
      Container(
        padding: const EdgeInsets.all(16),
        decoration: BoxDecoration(
          color: t.cardBg,
          borderRadius: BorderRadius.circular(8),
          border: t.cardBorder(),
        ),
        child: Wrap(
          spacing: 18,
          runSpacing: 10,
          children: [
            for (final (k, desc) in const [
              ('J / ↓', '下一条突发'),
              ('K / ↑', '上一条突发'),
              ('1 – 6', '切换分类标签'),
              ('Space', '展开 / 收起正文'),
              ('B', '收藏 / 取消收藏'),
              ('O', '查看原文预览'),
              ('/', '呼出 AI 追问'),
              ('R', '手动刷新流'),
              ('?', '快捷键弹窗'),
              ('Esc', '分层返回关闭'),
            ])
              Row(
                mainAxisSize: MainAxisSize.min,
                children: [
                  Container(
                    padding: const EdgeInsets.symmetric(horizontal: 7, vertical: 2.5),
                    decoration: BoxDecoration(
                      color: t.surfaceSubtle,
                      borderRadius: BorderRadius.circular(4),
                      border: Border.all(color: t.borderControl),
                    ),
                    child: Text(
                      k,
                      style: TextStyle(fontSize: 11, fontFamily: 'Consolas', color: t.textPrimary),
                    ),
                  ),
                  const SizedBox(width: 6),
                  Text(desc, style: TextStyle(fontSize: 12.5, color: t.textSecondary)),
                ],
              ),
          ],
        ),
      ),
    ];
  }

  List<Widget> _desktopAccount(IntelDesignTokens t, IntelWorkspaceStore store) {
    return [
      Container(
        padding: const EdgeInsets.all(18),
        decoration: BoxDecoration(
          color: t.cardBg,
          borderRadius: BorderRadius.circular(8),
          border: t.cardBorder(),
        ),
        child: Row(
          children: [
            Container(
              width: 40,
              height: 40,
              decoration: BoxDecoration(
                color: t.accentSoft,
                borderRadius: BorderRadius.circular(99),
              ),
              child: Icon(Icons.person_outline_rounded, size: 20, color: t.accent),
            ),
            const SizedBox(width: 14),
            Expanded(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Text(
                    store.loggedInUser.isNotEmpty ? store.loggedInUser : '已登录账号',
                    style: TextStyle(
                      fontSize: 15,
                      fontWeight: t.wSemiBold,
                      fontVariations: t.varSemiBold,
                      color: t.textPrimary,
                    ),
                  ),
                  const SizedBox(height: 2),
                  Text(
                    store.isLegacyAuth ? '传统 Token 鉴权模式' : '云端端到端加密偏好同步已启用',
                    style: TextStyle(fontSize: 12.5, color: t.textSecondary),
                  ),
                ],
              ),
            ),
            if (!store.isLegacyAuth) ...[
              WinButton(label: '修改密码', onPressed: _openChangePasswordDialog),
              const SizedBox(width: 8),
            ],
            WinButton(
              variant: WinButtonVariant.danger,
              label: '退出登录',
              onPressed: () => store.handleLogout(remote: true, message: '已退出当前账号'),
            ),
          ],
        ),
      ),
      const SizedBox(height: 20),
      _sectionHeading('服务端节点连接', t),
      Container(
        padding: const EdgeInsets.all(18),
        decoration: BoxDecoration(
          color: t.cardBg,
          borderRadius: BorderRadius.circular(8),
          border: t.cardBorder(),
        ),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Text('服务端地址', style: TextStyle(fontSize: 12.5, fontWeight: t.wMedium, color: t.textSecondary)),
            const SizedBox(height: 6),
            WinTextBox(controller: _urlCtrl, placeholder: 'https://your-domain.example'),
            if (store.isLegacyAuth) ...[
              const SizedBox(height: 12),
              Text('访问令牌 (Bearer Token)', style: TextStyle(fontSize: 12.5, fontWeight: t.wMedium, color: t.textSecondary)),
              const SizedBox(height: 6),
              WinTextBox(controller: _tokenCtrl, obscureText: true, placeholder: 'Bearer Token'),
            ],
            const SizedBox(height: 14),
            Row(
              children: [
                Text(
                  '设备标识：${store.deviceId}',
                  style: TextStyle(fontSize: 12, fontFamily: 'Consolas', color: t.textTertiary),
                ),
                const Spacer(),
                WinButton(
                  variant: WinButtonVariant.accent,
                  icon: Icons.save_outlined,
                  label: _savingLocal ? '保存并重连中…' : '保存节点并重新连接',
                  onPressed: _savingLocal ? null : _saveLocalSettings,
                ),
              ],
            ),
          ],
        ),
      ),
    ];
  }

  List<Widget> _desktopNotifications(IntelDesignTokens t, IntelWorkspaceStore store) {
    return [
      _sectionHeading('本机桌面弹窗与免打扰', t),
      WinSettingsRowCard(
        icon: Icons.notifications_none_rounded,
        title: '本机弹窗最低评分阈值',
        description: '仅对达到或超过该分数的实时突发弹出 WinRT 系统通知',
        trailing: WinComboBox<int>(
          width: 112,
          value: store.minPushScore.clamp(5, 10),
          items: [for (var s = 5; s <= 10; s++) (value: s, label: '≥ $s 分')],
          onChanged: (v) {
            store.minPushScore = v;
            store.notifyLocalChange();
          },
        ),
      ),
      const SizedBox(height: 6),
      Container(
        padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 13),
        decoration: BoxDecoration(
          color: t.cardBg,
          borderRadius: BorderRadius.circular(8),
          border: t.cardBorder(),
        ),
        child: Row(
          children: [
            Icon(Icons.category_outlined, size: 17, color: t.textSecondary),
            const SizedBox(width: 14),
            Expanded(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Text('本机订阅提醒分类', style: TextStyle(fontSize: 14, fontWeight: t.wSemiBold, color: t.textPrimary)),
                  const SizedBox(height: 7),
                  Wrap(
                    spacing: 6,
                    runSpacing: 6,
                    children: [
                      for (final (key, label) in _allCategories)
                        WinPillButton(
                          label: label,
                          selected: store.localNotifyCategories.contains(key),
                          onTap: () {
                            if (store.localNotifyCategories.contains(key)) {
                              if (store.localNotifyCategories.length > 1) {
                                store.localNotifyCategories.remove(key);
                              }
                            } else {
                              store.localNotifyCategories.add(key);
                            }
                            store.notifyLocalChange();
                          },
                        ),
                    ],
                  ),
                ],
              ),
            ),
            const SizedBox(width: 12),
            WinButton(
              icon: Icons.notifications_active_outlined,
              label: '通知自检',
              onPressed: () {
                store.fireTestNotification();
                widget.onShowToast('已触发 Windows 原生通知自检');
              },
            ),
          ],
        ),
      ),
      const SizedBox(height: 6),
      WinSettingsRowCard(
        icon: Icons.bedtime_outlined,
        title: '夜间免打扰时段',
        description: store.quietHoursEnabled ? '当前静默时段：${store.quietHoursRange}' : '关闭时 24 小时实时弹窗提醒',
        trailing: Row(
          mainAxisSize: MainAxisSize.min,
          children: [
            if (store.quietHoursEnabled) ...[
              SizedBox(width: 120, child: WinTextBox(controller: _quietCtrl, height: 30, placeholder: '00:30-07:30')),
              const SizedBox(width: 10),
            ],
            WinToggleSwitch(
              value: store.quietHoursEnabled,
              reducedMotion: store.reducedMotion,
              onChanged: (v) {
                store.quietHoursEnabled = v;
                store.notifyLocalChange();
              },
            ),
          ],
        ),
      ),
      if (store.quietHoursEnabled) ...[
        const SizedBox(height: 6),
        WinSettingsRowCard(
          icon: Icons.warning_amber_rounded,
          title: '9–10 分特急黑天鹅穿透免打扰',
          description: '遇到极端突发事件时忽略静默时段强提醒',
          trailing: WinToggleSwitch(
            value: store.criticalBypassQuiet,
            reducedMotion: store.reducedMotion,
            onChanged: (v) {
              store.criticalBypassQuiet = v;
              store.notifyLocalChange();
            },
          ),
        ),
      ],
      const SizedBox(height: 10),
      Align(
        alignment: Alignment.centerRight,
        child: WinButton(
          icon: Icons.save_outlined,
          label: _savingLocal ? '保存中…' : '保存本机通知设置',
          onPressed: _savingLocal ? null : _saveLocalSettings,
        ),
      ),
      const SizedBox(height: 22),
      _sectionHeading('服务端全局推送策略（热同步）', t),
      WinSettingsRowCard(
        icon: Icons.campaign_outlined,
        title: '全局推送评分阈值',
        description: '影响服务端向飞书与移动端的统一触发门槛',
        trailing: WinComboBox<int>(
          width: 112,
          value: store.serverMinScore.clamp(5, 10),
          items: [for (var s = 5; s <= 10; s++) (value: s, label: '≥ $s 分')],
          onChanged: (v) {
            store.serverMinScore = v;
            store.notifyLocalChange();
          },
        ),
      ),
      const SizedBox(height: 6),
      WinSettingsRowCard(
        title: '飞书群机器人实时推送',
        trailing: WinToggleSwitch(
          value: store.serverEnableFeishu,
          reducedMotion: store.reducedMotion,
          onChanged: (v) {
            store.serverEnableFeishu = v;
            store.notifyLocalChange();
          },
        ),
      ),
      const SizedBox(height: 6),
      WinSettingsRowCard(
        title: '事件二次核验追推',
        trailing: WinToggleSwitch(
          value: store.serverEnableVerify,
          reducedMotion: store.reducedMotion,
          onChanged: (v) {
            store.serverEnableVerify = v;
            store.notifyLocalChange();
          },
        ),
      ),
      const SizedBox(height: 6),
      WinSettingsRowCard(
        title: '每日早晚内参定时推送',
        trailing: WinToggleSwitch(
          value: store.serverEnableDailyDigest,
          reducedMotion: store.reducedMotion,
          onChanged: (v) {
            store.serverEnableDailyDigest = v;
            store.notifyLocalChange();
          },
        ),
      ),
      const SizedBox(height: 10),
      Align(
        alignment: Alignment.centerRight,
        child: WinButton(
          variant: WinButtonVariant.accent,
          icon: Icons.cloud_upload_outlined,
          label: store.savingNotifyPolicy ? '同步中…' : '热同步全局策略',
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
        ),
      ),
    ];
  }

  List<Widget> _desktopAiModels(IntelDesignTokens t, IntelWorkspaceStore store) {
    final ms = store.modelSettings;
    final providers = ms?.providers ?? const [];
    final activeProv = providers.where((p) => p.name == store.selectedProvider).firstOrNull ??
        (providers.isNotEmpty ? providers.first : null);
    final modelOptions = activeProv?.models ?? const <String>[];
    List<({String value, String label})> modelItems(String cur) {
      final ids = <String>{...modelOptions, if (cur.isNotEmpty) cur};
      return ids.map((id) => (value: id, label: id)).toList();
    }

    return [
      _sectionHeading('三槽位模型路由', t),
      Container(
        decoration: BoxDecoration(
          color: t.cardBg,
          borderRadius: BorderRadius.circular(8),
          border: t.cardBorder(),
        ),
        child: Column(
          children: [
            if (providers.isNotEmpty) ...[
              _modelPickerRow(
                icon: Icons.cloud_outlined,
                title: '模型服务商',
                subtitle: '统一路由网关与 API 接入点',
                picker: WinComboBox<String>(
                  width: 220,
                  value: activeProv!.name,
                  items: [for (final p in providers) (value: p.name, label: p.name)],
                  onChanged: (v) {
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
              ),
              Divider(height: 1, color: t.borderSubtle),
            ],
            _modelPickerRow(
              icon: Icons.bolt_rounded,
              iconColor: t.amberBar,
              title: '初筛极速模型',
              subtitle: 'Fast · 秒级事件初筛、分类与打分',
              picker: WinComboBox<String>(
                width: 220,
                value: store.fastModel,
                items: modelItems(store.fastModel),
                onChanged: (v) {
                  store.fastModel = v;
                  store.notifyLocalChange();
                },
              ),
            ),
            Divider(height: 1, color: t.borderSubtle),
            _modelPickerRow(
              icon: Icons.shield_outlined,
              iconColor: t.green,
              title: '容错兜底模型',
              subtitle: 'Fallback · 限流或超时自动接管',
              picker: WinComboBox<String>(
                width: 220,
                value: store.fallbackModel,
                items: modelItems(store.fallbackModel),
                onChanged: (v) {
                  store.fallbackModel = v;
                  store.notifyLocalChange();
                },
              ),
            ),
            Divider(height: 1, color: t.borderSubtle),
            _modelPickerRow(
              icon: Icons.auto_awesome_rounded,
              iconColor: t.accent,
              title: '深度研判模型',
              subtitle: 'Strong · 事件追问、历史复盘与内参',
              picker: WinComboBox<String>(
                width: 220,
                value: store.strongModel,
                items: modelItems(store.strongModel),
                onChanged: (v) {
                  store.strongModel = v;
                  store.notifyLocalChange();
                },
              ),
            ),
            Container(
              padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 11),
              decoration: BoxDecoration(
                color: t.surfaceSubtle,
                borderRadius: const BorderRadius.vertical(bottom: Radius.circular(7)),
                border: Border(top: BorderSide(color: t.borderSubtle)),
              ),
              child: Row(
                children: [
                  Expanded(
                    child: Text(
                      '修改后实时热同步至后端，无需重启服务',
                      style: TextStyle(fontSize: 12, color: t.textSecondary),
                    ),
                  ),
                  const SizedBox(width: 12),
                  WinButton(
                    variant: WinButtonVariant.accent,
                    icon: Icons.sync_rounded,
                    label: store.savingModels ? '同步中…' : '热同步模型配置',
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
                  ),
                ],
              ),
            ),
          ],
        ),
      ),
      if (store.overview != null) ...[
        const SizedBox(height: 22),
        _sectionHeading('订阅额度与本地 Token 消耗看板', t),
        Container(
          padding: const EdgeInsets.all(18),
          decoration: BoxDecoration(
            color: t.cardBg,
            borderRadius: BorderRadius.circular(8),
            border: t.cardBorder(),
          ),
          child: AiUsageCard(
            usage: store.overview!.llmUsage,
            refreshing: store.refreshingOverview,
            onRefresh: () => store.loadOverview(refreshQuota: true),
          ),
        ),
      ],
    ];
  }

  List<Widget> _desktopAbout(IntelDesignTokens t) {
    return [
      WinSettingsRowCard(
        icon: Icons.system_update_outlined,
        title: 'informationHub v$kAppVersion',
        description: '支持 GitHub Release 原地覆盖安装，完整保留账号会话与全部本地偏好',
        trailing: WinButton(
          variant: WinButtonVariant.accent,
          icon: Icons.update_rounded,
          label: _checkingUpdate ? '检查中…' : '检查更新',
          onPressed: _checkingUpdate ? null : _checkOtaUpdate,
        ),
      ),
      const SizedBox(height: 10),
      Container(
        padding: const EdgeInsets.all(16),
        decoration: BoxDecoration(
          color: t.cardBg,
          borderRadius: BorderRadius.circular(8),
          border: t.cardBorder(),
        ),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Text('更新源与兼容性', style: TextStyle(fontSize: 13.5, fontWeight: t.wSemiBold, color: t.textPrimary)),
            const SizedBox(height: 6),
            Text(
              '更新仓库：github.com/$kDefaultGithubRepo\n升级方式：Windows 自动下载 Setup 安装器覆盖更新，保留原登录态、加密凭据及全部筛选与通知策略。',
              style: TextStyle(fontSize: 12.5, height: 1.6, color: t.textSecondary),
            ),
          ],
        ),
      ),
    ];
  }

  Widget _sectionHeading(String text, IntelDesignTokens t) {
    return Padding(
      padding: const EdgeInsets.only(bottom: 8),
      child: Text(
        text,
        style: TextStyle(
          fontSize: 13,
          fontWeight: t.wSemiBold,
          fontVariations: t.varSemiBold,
          color: t.textPrimary,
        ),
      ),
    );
  }

  Widget _modelPickerRow({
    required IconData icon,
    Color? iconColor,
    required String title,
    required String subtitle,
    required Widget picker,
  }) {
    final t = context.intelTokens;
    return Padding(
      padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 12),
      child: Row(
        children: [
          Container(
            width: 30,
            height: 30,
            decoration: BoxDecoration(
              color: (iconColor ?? t.textSecondary).withValues(alpha: 0.1),
              borderRadius: BorderRadius.circular(6),
            ),
            alignment: Alignment.center,
            child: Icon(icon, size: 15, color: iconColor ?? t.textSecondary),
          ),
          const SizedBox(width: 12),
          Expanded(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text(
                  title,
                  style: TextStyle(
                    fontSize: 13.5,
                    fontWeight: t.wSemiBold,
                    fontVariations: t.varSemiBold,
                    color: t.textPrimary,
                  ),
                ),
                const SizedBox(height: 2),
                Text(
                  subtitle,
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: TextStyle(fontSize: 12, color: t.textSecondary),
                ),
              ],
            ),
          ),
          const SizedBox(width: 12),
          picker,
        ],
      ),
    );
  }

  // ---------------------------------------------------------------------------
  // Mobile Material 3 Expressive Sub-Sections
  // ---------------------------------------------------------------------------

  List<Widget> _buildMobileActiveSection(IntelDesignTokens t, IntelWorkspaceStore store) {
    final ms = store.modelSettings;
    final providers = ms?.providers ?? const [];
    final activeProv = providers.where((p) => p.name == store.selectedProvider).firstOrNull ??
        (providers.isNotEmpty ? providers.first : null);
    final options = activeProv?.models ?? const <String>[];
    List<DropdownMenuItem<String>> buildItems(String cur) {
      final ids = <String>{...options, if (cur.isNotEmpty) cur};
      return ids.map((id) => DropdownMenuItem(value: id, child: Text(id, overflow: TextOverflow.ellipsis))).toList();
    }

    switch (_activeSection) {
      case _SettingsSectionId.appearance:
        return [
          _MobileSettingsCard(
            title: '外观、动效与手势',
            icon: Icons.palette_outlined,
            children: [
              SegmentedButton<ThemeMode>(
                segments: const [
                  ButtonSegment(value: ThemeMode.system, label: Text('系统')),
                  ButtonSegment(value: ThemeMode.light, label: Text('浅色')),
                  ButtonSegment(value: ThemeMode.dark, label: Text('深色')),
                ],
                selected: {store.themeMode},
                onSelectionChanged: (s) => store.setThemeMode(s.first),
              ),
              const SizedBox(height: 8),
              SwitchListTile(
                contentPadding: EdgeInsets.zero,
                title: const Text('高刷新率流畅动效'),
                subtitle: Text('当前屏幕：${store.detectedRefreshHz.toStringAsFixed(0)} Hz'),
                value: store.highFpsMotion,
                onChanged: (v) => store.setHighFpsMotion(v),
              ),
              SwitchListTile(
                contentPadding: EdgeInsets.zero,
                title: const Text('减弱动效'),
                value: store.reducedMotion,
                onChanged: (v) => store.setReducedMotion(v),
              ),
              SwitchListTile(
                contentPadding: EdgeInsets.zero,
                title: const Text('暂停实时流自动顶入'),
                value: store.pauseAutoInsert,
                onChanged: (v) => store.setPauseAutoInsert(v),
              ),
              if (Platform.isAndroid) ...[
                SwitchListTile(
                  contentPadding: EdgeInsets.zero,
                  title: const Text('Android 前台保活通知'),
                  value: store.androidKeepAlive,
                  onChanged: (v) {
                    store.androidKeepAlive = v;
                    store.notifyLocalChange();
                  },
                ),
                const SizedBox(height: 6),
                SegmentedButton<AndroidGestureMode>(
                  segments: const [
                    ButtonSegment(value: AndroidGestureMode.cardSwipe, label: Text('卡片左右滑')),
                    ButtonSegment(value: AndroidGestureMode.categoryPager, label: Text('横滑切分类')),
                  ],
                  selected: {store.androidGestureMode},
                  onSelectionChanged: (s) => store.setAndroidGestureMode(s.first),
                ),
              ],
            ],
          ),
        ];

      case _SettingsSectionId.account:
        return [
          _MobileSettingsCard(
            title: '账号与节点',
            icon: Icons.dns_outlined,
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
                        Text(store.loggedInUser.isNotEmpty ? store.loggedInUser : '已登录账号',
                            style: TextStyle(fontSize: 14.5, fontWeight: FontWeight.w700, color: t.textPrimary)),
                        Text(store.isLegacyAuth ? '传统 Token 模式' : '云端加密偏好同步',
                            style: TextStyle(fontSize: 12, color: t.textSecondary)),
                      ],
                    ),
                  ),
                  if (!store.isLegacyAuth)
                    TextButton(onPressed: _openChangePasswordDialog, child: const Text('改密码')),
                  TextButton(
                    onPressed: () => store.handleLogout(remote: true, message: '已退出当前账号'),
                    style: TextButton.styleFrom(foregroundColor: t.danger),
                    child: const Text('退出'),
                  ),
                ],
              ),
              const SizedBox(height: 10),
              TextField(controller: _urlCtrl, decoration: const InputDecoration(labelText: '服务端地址')),
              if (store.isLegacyAuth) ...[
                const SizedBox(height: 8),
                TextField(controller: _tokenCtrl, obscureText: true, decoration: const InputDecoration(labelText: 'Bearer Token')),
              ],
              const SizedBox(height: 10),
              Align(
                alignment: Alignment.centerRight,
                child: FilledButton(
                  onPressed: _savingLocal ? null : _saveLocalSettings,
                  child: Text(_savingLocal ? '保存中…' : '保存配置'),
                ),
              ),
            ],
          ),
        ];

      case _SettingsSectionId.notifications:
        return [
          _MobileSettingsCard(
            title: '本机通知与 FCM 诊断',
            icon: Icons.notifications_active_outlined,
            children: [
              Text('最低提醒分数：≥ ${store.minPushScore} 分'),
              Slider(
                min: 5,
                max: 10,
                divisions: 5,
                value: store.minPushScore.toDouble(),
                onChanged: (v) {
                  store.minPushScore = v.round();
                  store.notifyLocalChange();
                },
              ),
              Wrap(
                spacing: 8,
                runSpacing: 6,
                children: [
                  OutlinedButton(
                    onPressed: () {
                      store.fireTestNotification();
                      widget.onShowToast('已触发本地通知自检');
                    },
                    child: const Text('本地通知自检'),
                  ),
                  if (Platform.isAndroid) ...[
                    OutlinedButton(
                      onPressed: store.retryingFcm
                          ? null
                          : () async {
                              final msg = await store.retryFcmToken();
                              if (msg != null && msg.isNotEmpty) widget.onShowToast(msg);
                            },
                      child: const Text('刷新 FCM Token'),
                    ),
                    FilledButton.tonal(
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
                      child: const Text('5秒后息屏 FCM 测试'),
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
                const SizedBox(height: 6),
                Text('FCM：${FcmService.instance.statusNote}', style: TextStyle(fontSize: 12, color: t.textSecondary)),
              ],
            ],
          ),
          const SizedBox(height: 12),
          _MobileSettingsCard(
            title: '服务端全局推送策略',
            icon: Icons.campaign_outlined,
            children: [
              Text('全局最低分：≥ ${store.serverMinScore} 分'),
              Slider(
                min: 5,
                max: 10,
                divisions: 5,
                value: store.serverMinScore.toDouble(),
                onChanged: (v) {
                  store.serverMinScore = v.round();
                  store.notifyLocalChange();
                },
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
                child: FilledButton.tonal(
                  onPressed: store.savingNotifyPolicy
                      ? null
                      : () async {
                          try {
                            final msg = await store.saveNotificationPolicy();
                            widget.onShowToast(msg);
                          } catch (e) {
                            widget.onShowToast('保存失败：$e');
                          }
                        },
                  child: Text(store.savingNotifyPolicy ? '同步中…' : '热同步全局策略'),
                ),
              ),
            ],
          ),
        ];

      case _SettingsSectionId.ai:
        return [
          _MobileSettingsCard(
            title: 'AI 三槽位模型路由',
            icon: Icons.memory_rounded,
            children: [
              DropdownButtonFormField<String>(
                initialValue: store.fastModel.isNotEmpty ? store.fastModel : null,
                isExpanded: true,
                decoration: const InputDecoration(labelText: '初筛模型 (Fast)'),
                items: buildItems(store.fastModel),
                onChanged: (v) {
                  if (v == null) return;
                  store.fastModel = v;
                  store.notifyLocalChange();
                },
              ),
              const SizedBox(height: 8),
              DropdownButtonFormField<String>(
                initialValue: store.fallbackModel.isNotEmpty ? store.fallbackModel : null,
                isExpanded: true,
                decoration: const InputDecoration(labelText: '兜底模型 (Fallback)'),
                items: buildItems(store.fallbackModel),
                onChanged: (v) {
                  if (v == null) return;
                  store.fallbackModel = v;
                  store.notifyLocalChange();
                },
              ),
              const SizedBox(height: 8),
              DropdownButtonFormField<String>(
                initialValue: store.strongModel.isNotEmpty ? store.strongModel : null,
                isExpanded: true,
                decoration: const InputDecoration(labelText: '深度模型 (Strong)'),
                items: buildItems(store.strongModel),
                onChanged: (v) {
                  if (v == null) return;
                  store.strongModel = v;
                  store.notifyLocalChange();
                },
              ),
              const SizedBox(height: 10),
              Align(
                alignment: Alignment.centerRight,
                child: FilledButton.tonal(
                  onPressed: store.savingModels
                      ? null
                      : () async {
                          try {
                            final msg = await store.saveModelSettings();
                            widget.onShowToast(msg);
                          } catch (e) {
                            widget.onShowToast('保存失败：$e');
                          }
                        },
                  child: Text(store.savingModels ? '同步中…' : '热同步模型'),
                ),
              ),
            ],
          ),
          if (store.overview != null) ...[
            const SizedBox(height: 12),
            AiUsageCard(
              usage: store.overview!.llmUsage,
              refreshing: store.refreshingOverview,
              onRefresh: () => store.loadOverview(refreshQuota: true),
            ),
          ],
        ];

      case _SettingsSectionId.about:
        return [
          _MobileSettingsCard(
            title: '版本与无缝 OTA 升级',
            icon: Icons.system_update_outlined,
            children: [
              Row(
                children: [
                  Expanded(
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Text('informationHub v$kAppVersion',
                            style: TextStyle(fontSize: 14.5, fontWeight: FontWeight.w700, color: t.textPrimary)),
                        const SizedBox(height: 2),
                        Text('应用内下载 APK 并原地覆盖升级', style: TextStyle(fontSize: 12, color: t.textSecondary)),
                      ],
                    ),
                  ),
                  FilledButton.icon(
                    onPressed: _checkingUpdate ? null : _checkOtaUpdate,
                    icon: const Icon(Icons.update_rounded, size: 17),
                    label: Text(_checkingUpdate ? '检查中…' : '检查更新'),
                  ),
                ],
              ),
            ],
          ),
        ];
    }
  }
}

class _DesktopSubNavItem extends StatefulWidget {
  const _DesktopSubNavItem({
    required this.section,
    required this.selected,
    required this.onTap,
  });

  final _SettingsSectionId section;
  final bool selected;
  final VoidCallback onTap;

  @override
  State<_DesktopSubNavItem> createState() => _DesktopSubNavItemState();
}

class _DesktopSubNavItemState extends State<_DesktopSubNavItem> {
  bool _hovered = false;

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final bg = widget.selected
        ? t.selectedBg
        : (_hovered ? t.surfaceSubtleHover : Colors.transparent);

    return MouseRegion(
      cursor: SystemMouseCursors.click,
      onEnter: (_) => setState(() => _hovered = true),
      onExit: (_) => setState(() => _hovered = false),
      child: GestureDetector(
        onTap: widget.onTap,
        child: Stack(
          children: [
            AnimatedContainer(
              duration: const Duration(milliseconds: 120),
              curve: Curves.easeOutCubic,
              padding: const EdgeInsets.fromLTRB(14, 10, 12, 10),
              decoration: BoxDecoration(
                color: bg,
                borderRadius: BorderRadius.circular(6),
              ),
              child: Row(
                children: [
                  Icon(
                    widget.selected ? widget.section.activeIcon : widget.section.icon,
                    size: 17,
                    color: widget.selected ? t.accent : t.textSecondary,
                  ),
                  const SizedBox(width: 11),
                  Expanded(
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Text(
                          widget.section.title,
                          style: TextStyle(
                            fontSize: 13.5,
                            fontWeight: widget.selected ? t.wSemiBold : t.wMedium,
                            fontVariations: widget.selected ? t.varSemiBold : t.varMedium,
                            color: widget.selected ? t.accent : t.textPrimary,
                          ),
                        ),
                        const SizedBox(height: 1),
                        Text(
                          widget.section.subtitle,
                          maxLines: 1,
                          overflow: TextOverflow.ellipsis,
                          style: TextStyle(fontSize: 11.5, color: t.textTertiary),
                        ),
                      ],
                    ),
                  ),
                ],
              ),
            ),
            if (widget.selected)
              Positioned(
                left: 0,
                top: 12,
                bottom: 12,
                child: Container(
                  width: 3,
                  decoration: BoxDecoration(
                    color: t.accent,
                    borderRadius: const BorderRadius.horizontal(right: Radius.circular(3)),
                  ),
                ),
              ),
          ],
        ),
      ),
    );
  }
}

class _MobileSettingsCard extends StatelessWidget {
  const _MobileSettingsCard({
    required this.title,
    required this.icon,
    required this.children,
  });

  final String title;
  final IconData icon;
  final List<Widget> children;

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    return Container(
      padding: const EdgeInsets.all(16),
      decoration: BoxDecoration(
        color: t.cardBg,
        borderRadius: BorderRadius.circular(20),
        border: Border.all(color: t.borderSubtle),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Icon(icon, size: 17, color: t.accent),
              const SizedBox(width: 8),
              Text(title, style: TextStyle(fontSize: 14.5, fontWeight: FontWeight.w700, color: t.textPrimary)),
            ],
          ),
          const SizedBox(height: 12),
          ...children,
        ],
      ),
    );
  }
}
