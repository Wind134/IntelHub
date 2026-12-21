import 'dart:async';
import 'dart:io';

import 'package:flutter/material.dart';

import '../core/ai_usage_card.dart';
import '../core/fluid_motion.dart';
import '../core/quant_models.dart';
import '../core/updater.dart';
import '../desktop/winui_controls.dart';
import '../design/design_tokens.dart';
import '../design/motion_physics.dart';
import '../mobile/m3_sheets.dart';
import '../platform/fcm_service.dart';
import '../platform/font_service.dart';
import '../platform/native_notifier.dart';
import '../state/capital_store.dart';
import '../state/workspace_store.dart';
import '../widgets/diag_summary_card.dart';
import '../widgets/ota_update_dialog.dart';
import '../widgets/quant_settings_section.dart';
import '../widgets/stock_watchlist_dialog.dart';

enum _SettingsSectionId {
  appearance('外观与体验', '主题、字体、动效与交互习惯', Icons.palette_outlined, Icons.palette_rounded),
  account('账号与节点', '登录会话与服务端地址', Icons.dns_outlined, Icons.dns_rounded),
  notifications('推送与提醒', '本机弹窗、免打扰与全局策略', Icons.notifications_none_rounded, Icons.notifications_rounded),
  ai('AI 模型与用量', '三槽位模型路由与额度账本', Icons.auto_awesome_outlined, Icons.auto_awesome_rounded),
  quant('量化交易', '执行模式、风控护栏、自选标的与通道', Icons.candlestick_chart_outlined, Icons.candlestick_chart_rounded),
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
    this.capital,
    required this.isDesktop,
    required this.onShowToast,
  });

  final IntelWorkspaceStore store;
  final CapitalStore? capital;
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
  late final TextEditingController _monthlyCapCtrl;
  late final TextEditingController _twitterCapCtrl;
  double? _syncedMonthlyCap;
  double? _syncedTwitterCap;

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
    _tokenCtrl = TextEditingController(text: widget.store.isLegacyAuth ? widget.store.api.apiToken : '');
    _quietCtrl = TextEditingController(text: widget.store.quietHoursRange);
    _monthlyCapCtrl = TextEditingController(text: _fmtBudgetInput(widget.store.budgetMonthlyCapUsd));
    _twitterCapCtrl = TextEditingController(text: _fmtBudgetInput(widget.store.budgetTwitterCapUsd));
    _syncedMonthlyCap = widget.store.budgetMonthlyCapUsd;
    _syncedTwitterCap = widget.store.budgetTwitterCapUsd;
    if (widget.store.consumeRequestedSettingsSection() == 'quant') {
      _activeSection = _SettingsSectionId.quant;
    }
    widget.store.addListener(_consumeRequestedSection);
  }

  void _consumeRequestedSection() {
    final req = widget.store.consumeRequestedSettingsSection();
    if (req == 'quant' && mounted && _activeSection != _SettingsSectionId.quant) {
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (mounted && _activeSection != _SettingsSectionId.quant) {
          _selectSection(_SettingsSectionId.quant);
        }
      });
    }
  }

  static String _fmtBudgetInput(double v) {
    if (v <= 0) return '0';
    return v == v.roundToDouble() ? v.toStringAsFixed(0) : v.toStringAsFixed(2);
  }

  void _syncBudgetControllers(IntelWorkspaceStore store) {
    if (_syncedMonthlyCap != store.budgetMonthlyCapUsd) {
      _syncedMonthlyCap = store.budgetMonthlyCapUsd;
      _monthlyCapCtrl.text = _fmtBudgetInput(store.budgetMonthlyCapUsd);
    }
    if (_syncedTwitterCap != store.budgetTwitterCapUsd) {
      _syncedTwitterCap = store.budgetTwitterCapUsd;
      _twitterCapCtrl.text = _fmtBudgetInput(store.budgetTwitterCapUsd);
    }
  }

  @override
  void dispose() {
    widget.store.removeListener(_consumeRequestedSection);
    _scrollCtrl.dispose();
    _urlCtrl.dispose();
    _tokenCtrl.dispose();
    _quietCtrl.dispose();
    _monthlyCapCtrl.dispose();
    _twitterCapCtrl.dispose();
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
      widget.store.loadBudgetPolicy();
      widget.store.loadOverview();
    } else if (section == _SettingsSectionId.notifications) {
      widget.store.loadNotificationPolicy();
    } else if (section == _SettingsSectionId.quant) {
      final cap = widget.capital ?? widget.store.capital;
      unawaited(cap.loadQuantConnectors().catchError((_) => const <QuantConnectorSummary>[]));
      unawaited(cap.refreshQuantSilent());
      unawaited(widget.store.loadStockWatchlist());
    }
  }

  static const _pushScopeOptions = <({String value, String label, String? badge})>[
    (value: 'firsthand_plus_p1', label: '一手源全推 + 二手源 9~10分兜底', badge: '默认'),
    (value: 'firsthand_only', label: '仅推送一手源与资金异动告警', badge: '极简'),
    (value: 'all', label: '全量推送（所有到达阈值的新闻）', badge: '全量'),
  ];

  String _pushScopeLabel(String v) => switch (v) {
        'firsthand_only' => '仅推一手源',
        'all' => '全量推送',
        _ => '一手源 + 9分兜底',
      };

  Future<void> _saveLocalSettings() async {
    setState(() => _savingLocal = true);
    try {
      final msg = await widget.store.saveLocalAndNodeSettings(
        serverUrl: _urlCtrl.text,
        apiToken: widget.store.isLegacyAuth ? _tokenCtrl.text : '',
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

    await showIntelDialog<void>(
      context: context,
      isDesktop: widget.isDesktop,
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
                          _mobileLabeledInput(
                            t: t,
                            label: '当前密码',
                            hint: '输入当前登录密码',
                            icon: Icons.lock_outline_rounded,
                            controller: oldCtrl,
                            obscureText: true,
                          ),
                          const SizedBox(height: 12),
                          _mobileLabeledInput(
                            t: t,
                            label: '新密码',
                            hint: '至少 8 位字符',
                            icon: Icons.vpn_key_outlined,
                            controller: newCtrl,
                            obscureText: true,
                          ),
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
                        if (widget.isDesktop) ...[
                          WinButton(label: '取消', onPressed: () => Navigator.pop(ctx)),
                          const SizedBox(width: 8),
                          WinButton(
                            variant: WinButtonVariant.accent,
                            label: saving ? '提交中…' : '确认修改',
                            onPressed: saving ? null : () => submit(ctx, setDlg),
                          ),
                        ] else ...[
                          TextButton(onPressed: () => Navigator.pop(ctx), child: const Text('取消')),
                          const SizedBox(width: 8),
                          FilledButton(
                            onPressed: saving ? null : () => submit(ctx, setDlg),
                            child: Text(saving ? '提交中…' : '确认修改'),
                          ),
                        ],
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

  Future<void> _openBindEmailModal() async {
    final t = context.intelTokens;
    final store = widget.store;
    final emailCtrl = TextEditingController(text: store.loggedInEmail);
    final codeCtrl = TextEditingController();
    bool sending = false;
    bool confirming = false;
    bool closed = false;
    int cooldown = 0;
    String? infoMsg;
    String? errMsg;
    Timer? timer;

    void startCooldown(StateSetter setModal) {
      timer?.cancel();
      cooldown = 60;
      timer = Timer.periodic(const Duration(seconds: 1), (tm) {
        if (closed) {
          tm.cancel();
          return;
        }
        if (cooldown <= 1) {
          tm.cancel();
          setModal(() => cooldown = 0);
        } else {
          setModal(() => cooldown -= 1);
        }
      });
    }

    Future<void> sendCode(StateSetter setModal) async {
      final email = emailCtrl.text.trim();
      if (email.isEmpty || !email.contains('@') || !email.contains('.')) {
        setModal(() => errMsg = '请输入有效的邮箱地址');
        return;
      }
      setModal(() {
        sending = true;
        errMsg = null;
        infoMsg = null;
      });
      try {
        final msg = await store.api.sendBindEmailCode(email: email);
        if (!closed) {
          setModal(() {
            sending = false;
            infoMsg = msg;
          });
          startCooldown(setModal);
        }
      } catch (e) {
        if (!closed) {
          setModal(() {
            sending = false;
            errMsg = e.toString().replaceFirst('HttpException: ', '');
          });
        }
      }
    }

    Future<void> confirmBind(BuildContext ctx, StateSetter setModal) async {
      final email = emailCtrl.text.trim();
      final code = codeCtrl.text.trim();
      if (email.isEmpty || !email.contains('@')) {
        setModal(() => errMsg = '请输入有效的邮箱地址');
        return;
      }
      if (code.length != 6) {
        setModal(() => errMsg = '请输入 6 位数字验证码');
        return;
      }
      setModal(() {
        confirming = true;
        errMsg = null;
      });
      try {
        final res = await store.api.confirmBindEmail(email: email, code: code);
        final userMap = res['user'] as Map<String, dynamic>?;
        final boundEmail = (userMap?['email'] as String?) ?? email;
        await store.setBoundEmail(boundEmail, verified: true);
        if (ctx.mounted) Navigator.pop(ctx);
        widget.onShowToast('安全邮箱已绑定并验证');
      } catch (e) {
        if (!closed) {
          setModal(() {
            confirming = false;
            errMsg = e.toString().replaceFirst('HttpException: ', '');
          });
        }
      }
    }

    final title = store.loggedInEmail.isEmpty ? '绑定安全邮箱' : '更换或验证安全邮箱';
    Widget buildBody(StateSetter setModal) {
      return Column(
        mainAxisSize: MainAxisSize.min,
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Text(
            title,
            style: TextStyle(
              fontSize: widget.isDesktop ? 16 : 17,
              fontWeight: widget.isDesktop ? FontWeight.w600 : FontWeight.w800,
              color: t.textPrimary,
            ),
          ),
          const SizedBox(height: 4),
          Text(
            '绑定后支持使用邮箱登录，并在忘记密码时通过 6 位验证码安全找回。',
            style: TextStyle(fontSize: 12.5, color: t.textSecondary, height: 1.45),
          ),
          const SizedBox(height: 14),
          if (widget.isDesktop) ...[
            Text('邮箱地址', style: TextStyle(fontSize: 12, fontWeight: t.wMedium, color: t.textSecondary)),
            const SizedBox(height: 6),
            WinTextBox(
              controller: emailCtrl,
              placeholder: 'name@example.com',
              prefixIcon: Icons.mail_outline_rounded,
              height: 36,
            ),
            const SizedBox(height: 10),
            Row(
              children: [
                Expanded(
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Text('6 位验证码', style: TextStyle(fontSize: 12, fontWeight: t.wMedium, color: t.textSecondary)),
                      const SizedBox(height: 6),
                      WinTextBox(
                        controller: codeCtrl,
                        placeholder: '输入邮件验证码',
                        prefixIcon: Icons.pin_outlined,
                        height: 36,
                      ),
                    ],
                  ),
                ),
                const SizedBox(width: 10),
                Padding(
                  padding: const EdgeInsets.only(top: 22),
                  child: WinButton(
                    height: 36,
                    label: sending
                        ? '发送中…'
                        : cooldown > 0
                            ? '${cooldown}s 后重发'
                            : '发送验证码',
                    onPressed: (sending || cooldown > 0) ? null : () => sendCode(setModal),
                  ),
                ),
              ],
            ),
          ] else ...[
            _mobileLabeledInput(
              t: t,
              label: '邮箱地址',
              hint: 'name@example.com',
              icon: Icons.mail_outline_rounded,
              controller: emailCtrl,
            ),
            const SizedBox(height: 12),
            Row(
              children: [
                Expanded(
                  child: _mobileLabeledInput(
                    t: t,
                    label: '6 位验证码',
                    hint: '输入 6 位数字',
                    icon: Icons.pin_outlined,
                    controller: codeCtrl,
                  ),
                ),
                const SizedBox(width: 10),
                Padding(
                  padding: const EdgeInsets.only(top: 22),
                  child: FilledButton.tonal(
                    onPressed: (sending || cooldown > 0) ? null : () => sendCode(setModal),
                    style: FilledButton.styleFrom(
                      padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 12),
                    ),
                    child: Text(
                      sending
                          ? '发送中…'
                          : cooldown > 0
                              ? '${cooldown}s'
                              : '发送验证码',
                    ),
                  ),
                ),
              ],
            ),
          ],
          if (infoMsg != null) ...[
            const SizedBox(height: 10),
            Container(
              padding: const EdgeInsets.all(10),
              decoration: BoxDecoration(
                color: t.greenSoft,
                borderRadius: BorderRadius.circular(widget.isDesktop ? 6 : 12),
              ),
              child: Text(infoMsg!, style: TextStyle(fontSize: 12, color: t.green, height: 1.4)),
            ),
          ],
          if (errMsg != null) ...[
            const SizedBox(height: 10),
            Text(errMsg!, style: TextStyle(fontSize: 12, color: t.danger)),
          ],
        ],
      );
    }

    if (widget.isDesktop) {
      await showIntelDialog<void>(
        context: context,
        isDesktop: true,
        barrierColor: Colors.black.withValues(alpha: 0.32),
        builder: (ctx) => StatefulBuilder(
          builder: (ctx, setModal) => Dialog(
            backgroundColor: Colors.transparent,
            elevation: 0,
            child: ConstrainedBox(
              constraints: const BoxConstraints(maxWidth: 420),
              child: Container(
                decoration: BoxDecoration(
                  color: t.layerBg,
                  borderRadius: BorderRadius.circular(8),
                  border: Border.all(color: t.borderControl),
                ),
                clipBehavior: Clip.antiAlias,
                child: Column(
                  mainAxisSize: MainAxisSize.min,
                  crossAxisAlignment: CrossAxisAlignment.stretch,
                  children: [
                    Padding(
                      padding: const EdgeInsets.fromLTRB(22, 18, 22, 16),
                      child: buildBody(setModal),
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
                          WinButton(label: '取消', onPressed: confirming ? null : () => Navigator.pop(ctx)),
                          const SizedBox(width: 8),
                          WinButton(
                            variant: WinButtonVariant.accent,
                            label: confirming ? '验证中…' : '确认绑定',
                            onPressed: confirming ? null : () => confirmBind(ctx, setModal),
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
    } else {
      await showIntelBottomSheet<void>(
        context: context,
        isScrollControlled: true,
        backgroundColor: Colors.transparent,
        builder: (ctx) => StatefulBuilder(
          builder: (ctx, setModal) => Padding(
            padding: EdgeInsets.only(bottom: MediaQuery.of(ctx).viewInsets.bottom),
            child: Container(
              margin: const EdgeInsets.fromLTRB(10, 0, 10, 10),
              decoration: BoxDecoration(
                color: t.cardBg,
                borderRadius: BorderRadius.circular(24),
                border: Border.all(color: t.borderSubtle),
              ),
              child: SafeArea(
                top: false,
                child: SingleChildScrollView(
                  padding: const EdgeInsets.fromLTRB(20, 12, 20, 18),
                  child: Column(
                    mainAxisSize: MainAxisSize.min,
                    crossAxisAlignment: CrossAxisAlignment.stretch,
                    children: [
                      Center(
                        child: Container(
                          width: 36,
                          height: 4,
                          margin: const EdgeInsets.only(bottom: 14),
                          decoration: BoxDecoration(
                            color: t.borderControl,
                            borderRadius: BorderRadius.circular(999),
                          ),
                        ),
                      ),
                      buildBody(setModal),
                      const SizedBox(height: 16),
                      Row(
                        children: [
                          Expanded(
                            child: OutlinedButton(
                              onPressed: confirming ? null : () => Navigator.pop(ctx),
                              child: const Text('取消'),
                            ),
                          ),
                          const SizedBox(width: 10),
                          Expanded(
                            flex: 2,
                            child: FilledButton(
                              onPressed: confirming ? null : () => confirmBind(ctx, setModal),
                              child: Text(confirming ? '验证中…' : '确认绑定'),
                            ),
                          ),
                        ],
                      ),
                    ],
                  ),
                ),
              ),
            ),
          ),
        ),
      );
    }

    closed = true;
    timer?.cancel();
    await Future<void>.delayed(const Duration(milliseconds: 220));
    emailCtrl.dispose();
    codeCtrl.dispose();
  }

  Future<void> _openSystemFontPickerDialog() async {
    await showIntelDialog<void>(
      context: context,
      isDesktop: widget.isDesktop,
      barrierColor: Colors.black.withValues(alpha: 0.32),
      builder: (_) => _SystemFontPickerDialog(store: widget.store),
    );
  }

  static const _fontScaleOptions = <({double value, String label})>[
    (value: 0.90, label: '90%（紧凑）'),
    (value: 0.95, label: '95%'),
    (value: 1.00, label: '100%（标准）'),
    (value: 1.05, label: '105%'),
    (value: 1.10, label: '110%（舒适）'),
    (value: 1.15, label: '115%'),
    (value: 1.20, label: '120%（大字）'),
  ];

  static const _androidFontPresets = <(String, String)>[
    ('', '系统默认'),
    ('sans-serif', '无衬线'),
    ('serif', '衬线体'),
    ('monospace', '等宽体'),
  ];

  String _activeFontDisplayName(IntelWorkspaceStore store) {
    if (store.uiFontFamily.isEmpty) {
      return Platform.isWindows ? '系统默认 (Noto Sans SC)' : '系统默认';
    }
    return store.uiFontFamily;
  }

  bool _hasCustomFontPrefs(IntelWorkspaceStore store) {
    return store.uiFontFamily.isNotEmpty ||
        (store.uiFontScale - 1.0).abs() >= 0.005 ||
        store.uiFontWeightBoost != 0;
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
              children: [
                if (store.hiddenMobileTabs.isNotEmpty) _buildHiddenTabsQuickCard(t, store),
                ..._buildMobileActiveSection(t, store),
              ],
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
      case _SettingsSectionId.quant:
        return [
          QuantSettingsSection(
            store: store,
            capital: widget.capital ?? store.capital,
            isDesktop: true,
            onShowToast: widget.onShowToast,
          ),
        ];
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
      _sectionHeading('字体与渲染微调', t),
      _FontPreviewCard(
        fontName: _activeFontDisplayName(store),
        isVariable: t.useVariableFontAxis,
        fontScale: store.uiFontScale,
        showReset: _hasCustomFontPrefs(store),
        isDesktop: true,
        onReset: () {
          store.resetFontPreferences();
          widget.onShowToast('已恢复系统默认字体与渲染参数');
        },
      ),
      const SizedBox(height: 8),
      WinSettingsRowCard(
        icon: Icons.font_download_outlined,
        title: '界面字体',
        description: '当前：${_activeFontDisplayName(store)} · 纯英文字体自动启用清晰中文回退链',
        trailing: WinButton(
          icon: Icons.text_fields_rounded,
          label: '选择系统字体',
          onPressed: _openSystemFontPickerDialog,
        ),
      ),
      const SizedBox(height: 6),
      WinSettingsRowCard(
        icon: Icons.format_size_rounded,
        title: '全局字号缩放',
        description: '适配不同字体的视觉大小（仅本机生效，不会覆盖其他设备）',
        trailing: WinComboBox<double>(
          width: 146,
          value: _fontScaleOptions.any((o) => (o.value - store.uiFontScale).abs() < 0.005)
              ? _fontScaleOptions.firstWhere((o) => (o.value - store.uiFontScale).abs() < 0.005).value
              : 1.00,
          items: _fontScaleOptions,
          onChanged: (v) => store.setUiFontScale(v),
        ),
      ),
      const SizedBox(height: 6),
      WinSettingsRowCard(
        icon: Icons.format_bold_rounded,
        title: '字体笔画微调',
        description: '静态字体（如微软雅黑、霞鹜文楷）发细发虚时可切换为略粗档位',
        trailing: WinSegmentedBar<int>(
          value: store.uiFontWeightBoost,
          options: const [
            (value: 0, label: '标准'),
            (value: 1, label: '略粗防发虚'),
          ],
          onChanged: (v) => store.setUiFontWeightBoost(v),
        ),
      ),
      const SizedBox(height: 6),
      WinSettingsRowCard(
        icon: Icons.hide_image_outlined,
        title: '原文无图省流模式',
        description: '站内阅读原文时默认折叠配图，点击占位条可按需单独展开',
        trailing: WinToggleSwitch(
          value: store.articleNoImageMode,
          reducedMotion: store.reducedMotion,
          onChanged: (v) => store.setArticleNoImageMode(v),
        ),
      ),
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
      _buildMobileNavBarCustomizer(t, store, isDesktop: true),
      const SizedBox(height: 12),
    ];
  }

  Widget _buildHiddenTabsQuickCard(IntelDesignTokens t, IntelWorkspaceStore store) {
    final hidden = store.hiddenMobileTabs;
    return Container(
      margin: const EdgeInsets.only(bottom: 10),
      padding: const EdgeInsets.all(12),
      decoration: BoxDecoration(
        color: t.cardBg,
        borderRadius: BorderRadius.circular(14),
        border: Border.all(color: t.borderSubtle),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(
            '已隐藏页面快捷入口',
            style: TextStyle(fontSize: 12.5, fontWeight: FontWeight.w600, color: t.textSecondary),
          ),
          const SizedBox(height: 8),
          Wrap(
            spacing: 8,
            runSpacing: 6,
            children: hidden.map((tab) {
              return ActionChip(
                avatar: Icon(tab.icon, size: 16, color: t.accent),
                label: Text(tab.label),
                onPressed: () => store.setNavIndex(tab.index),
              );
            }).toList(),
          ),
        ],
      ),
    );
  }

  Widget _buildMobileNavBarCustomizer(IntelDesignTokens t, IntelWorkspaceStore store, {required bool isDesktop}) {
    final vis = store.visibleMobileTabs;
    return Container(
      padding: const EdgeInsets.all(14),
      decoration: BoxDecoration(
        color: t.cardBg,
        borderRadius: BorderRadius.circular(isDesktop ? 8 : 14),
        border: Border.all(color: t.borderSubtle),
      ),
      child: Material(
        type: MaterialType.transparency,
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
          Wrap(
            spacing: 8,
            runSpacing: 4,
            crossAxisAlignment: WrapCrossAlignment.center,
            children: [
              Row(
                mainAxisSize: MainAxisSize.min,
                children: [
                  Icon(Icons.view_carousel_outlined, size: 17, color: t.accent),
                  const SizedBox(width: 7),
                  Text(
                    '移动端底部导航栏自定义',
                    style: TextStyle(
                      fontSize: 13.5,
                      fontWeight: t.wSemiBold,
                      fontVariations: t.varSemiBold,
                      color: t.textPrimary,
                    ),
                  ),
                ],
              ),
              Text(
                '已选 ${vis.length} / ${AppNavTab.values.length}',
                style: TextStyle(fontSize: 11.5, color: t.textSecondary),
              ),
              TextButton(
                style: TextButton.styleFrom(
                  visualDensity: VisualDensity.compact,
                  padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 2),
                ),
                onPressed: () => store.resetMobileVisibleTabs(),
                child: const Text('恢复默认（5项）'),
              ),
            ],
          ),
          Text(
            '勾选要在手机底部导航栏展示的一级页面（最少 2 项，「系统」常驻不可隐藏）；隐藏页仍可从「系统」页顶部快捷打开。',
            style: TextStyle(fontSize: 11.5, color: t.textSecondary),
          ),
          const SizedBox(height: 6),
          for (final tab in AppNavTab.values)
            SwitchListTile(
              contentPadding: EdgeInsets.zero,
              dense: true,
              secondary: Icon(tab.icon, size: 18, color: t.textSecondary),
              title: Row(
                children: [
                  Text(tab.label, style: const TextStyle(fontSize: 13)),
                  if (tab == AppNavTab.settings) ...[
                    const SizedBox(width: 6),
                    Container(
                      padding: const EdgeInsets.symmetric(horizontal: 5, vertical: 1),
                      decoration: BoxDecoration(
                        color: t.chipBg,
                        borderRadius: BorderRadius.circular(4),
                      ),
                      child: Text('常驻', style: TextStyle(fontSize: 10.5, color: t.textSecondary)),
                    ),
                  ],
                ],
              ),
              value: vis.contains(tab),
              onChanged: tab == AppNavTab.settings
                  ? null
                  : (v) {
                      if (!v && vis.length <= 2) {
                        widget.onShowToast('底部导航栏至少保留 2 个页面');
                        return;
                      }
                      unawaited(store.setMobileTabVisible(tab, v));
                    },
            ),
          ],
        ),
      ),
    );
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
                    store.isLegacyAuth
                        ? '传统 Token 鉴权模式'
                        : store.loggedInEmail.isNotEmpty
                            ? '安全邮箱：${store.loggedInEmail}${store.emailVerified ? "（已验证）" : "（待验证）"}'
                            : '未绑定安全邮箱 · 绑定后支持邮箱重置密码',
                    style: TextStyle(fontSize: 12.5, color: t.textSecondary),
                  ),
                ],
              ),
            ),
            if (!store.isLegacyAuth) ...[
              WinButton(
                label: store.loggedInEmail.isEmpty ? '绑定邮箱' : '更换邮箱',
                onPressed: _openBindEmailModal,
              ),
              const SizedBox(width: 8),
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
        icon: Icons.filter_alt_outlined,
        title: '推送信源范围',
        description: '控制飞书、Android FCM 与客户端弹窗的信源准入规则',
        trailing: WinPickerTriggerButton(
          width: 210,
          label: _pushScopeLabel(store.serverPushSourceScope),
          onPressed: () async {
            final picked = await showWinOptionPickerDialog<String>(
              context: context,
              title: '选择推送信源范围',
              subtitle: '保存后将热同步到服务端与多端设备',
              currentValue: store.serverPushSourceScope,
              options: _pushScopeOptions,
            );
            if (picked != null && mounted) {
              store.serverPushSourceScope = picked;
              store.notifyLocalChange();
            }
          },
        ),
      ),
      const SizedBox(height: 6),
      WinSettingsRowCard(
        icon: Icons.candlestick_chart_outlined,
        title: '一手源关注股票池',
        description: store.stockWatchlist.isEmpty
            ? '未指定自选股（当前按默认美/港/A核心池过滤）'
            : '已关注 ${store.stockWatchlist.length} 只股票（个股公告与异动仅推自选）',
        trailing: WinButton(
          variant: WinButtonVariant.standard,
          height: 30,
          label: '管理股票池',
          onPressed: () => showStockWatchlistManager(
            context,
            store,
            isDesktop: true,
            onShowToast: widget.onShowToast,
          ),
        ),
      ),
      const SizedBox(height: 6),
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

  Future<void> _saveBudgetPolicy(IntelWorkspaceStore store) async {
    final monthlyRaw = _monthlyCapCtrl.text.trim();
    final twitterRaw = _twitterCapCtrl.text.trim();
    final monthlyCap = monthlyRaw.isEmpty ? 0.0 : double.tryParse(monthlyRaw);
    final twitterCap = twitterRaw.isEmpty ? 0.0 : double.tryParse(twitterRaw);
    if (monthlyCap == null || twitterCap == null || monthlyCap < 0 || twitterCap < 0) {
      widget.onShowToast('请输入有效的非负美元限额数字（填 0 表示不设上限）');
      return;
    }
    try {
      final msg = await store.saveBudgetPolicy(
        enabled: store.budgetEnabled,
        enforceOnLlm: store.budgetEnforceOnLlm,
        monthlyCapUsd: monthlyCap,
        twitterCapUsd: twitterCap,
      );
      _syncedMonthlyCap = store.budgetMonthlyCapUsd;
      _syncedTwitterCap = store.budgetTwitterCapUsd;
      _monthlyCapCtrl.text = _fmtBudgetInput(store.budgetMonthlyCapUsd);
      _twitterCapCtrl.text = _fmtBudgetInput(store.budgetTwitterCapUsd);
      widget.onShowToast(msg);
    } catch (e) {
      widget.onShowToast('保存预算策略失败：$e');
    }
  }

  ({String label, Color bg, Color fg}) _budgetStatusBadge(IntelDesignTokens t, IntelWorkspaceStore store) {
    final b = store.overview?.budget;
    if (!store.budgetEnabled) {
      return (label: '已关闭熔断', bg: t.neutralBadgeBg, fg: t.textSecondary);
    }
    if (b != null && b.tripped) {
      return (label: '已触发熔断', bg: t.danger.withValues(alpha: 0.14), fg: t.danger);
    }
    return (label: '保护运行中', bg: t.green.withValues(alpha: 0.14), fg: t.green);
  }

  Widget _desktopBudgetCard(IntelDesignTokens t, IntelWorkspaceStore store) {
    _syncBudgetControllers(store);
    final badge = _budgetStatusBadge(t, store);
    final spent = store.overview?.budget.totalUsd ?? 0;
    final capLabel = store.budgetMonthlyCapUsd > 0 ? '\$${store.budgetMonthlyCapUsd.toStringAsFixed(2)}' : '不限';
    const presets = <(String, String)>[('\$5', '5'), ('\$20', '20'), ('\$50', '50'), ('不限 (0)', '0')];

    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        _sectionHeading('月度预算熔断保护', t),
        Container(
          decoration: BoxDecoration(
            color: t.cardBg,
            borderRadius: BorderRadius.circular(8),
            border: t.cardBorder(),
          ),
          child: Column(
            children: [
              Padding(
                padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 12),
                child: Row(
                  children: [
                    Container(
                      width: 30,
                      height: 30,
                      decoration: BoxDecoration(color: t.accentSoft, borderRadius: BorderRadius.circular(6)),
                      alignment: Alignment.center,
                      child: Icon(Icons.savings_outlined, size: 15, color: t.accent),
                    ),
                    const SizedBox(width: 12),
                    Expanded(
                      child: Column(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          Text(
                            '启用月度预算熔断保护',
                            style: TextStyle(fontSize: 13.5, fontWeight: t.wSemiBold, fontVariations: t.varSemiBold, color: t.textPrimary),
                          ),
                          const SizedBox(height: 2),
                          Text(
                            '本月已预估消耗 \$${spent.toStringAsFixed(2)} / 当前上限 $capLabel（填 0 表示不限制）',
                            style: TextStyle(fontSize: 12, color: t.textSecondary),
                          ),
                        ],
                      ),
                    ),
                    Container(
                      padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 3),
                      decoration: BoxDecoration(color: badge.bg, borderRadius: BorderRadius.circular(5)),
                      child: Text(badge.label, style: TextStyle(fontSize: 11, fontWeight: FontWeight.w600, color: badge.fg)),
                    ),
                    const SizedBox(width: 12),
                    WinToggleSwitch(
                      value: store.budgetEnabled,
                      reducedMotion: store.reducedMotion,
                      onChanged: (v) {
                        store.budgetEnabled = v;
                        store.notifyLocalChange();
                      },
                    ),
                  ],
                ),
              ),
              if (store.budgetEnabled) ...[
                Divider(height: 1, color: t.borderSubtle),
                Padding(
                  padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 12),
                  child: Row(
                    children: [
                      const SizedBox(width: 42),
                      Expanded(
                        child: Column(
                          crossAxisAlignment: CrossAxisAlignment.start,
                          children: [
                            Text(
                              '对 LLM / Embedding 调用生效',
                              style: TextStyle(fontSize: 13.5, fontWeight: t.wSemiBold, fontVariations: t.varSemiBold, color: t.textPrimary),
                            ),
                            const SizedBox(height: 2),
                            Text(
                              '若走包月订阅（如 OpenCode Go），可关闭此项以免被估算账本拦截，同时保留 TwitterAPI 额度限制',
                              style: TextStyle(fontSize: 12, color: t.textSecondary),
                            ),
                          ],
                        ),
                      ),
                      const SizedBox(width: 12),
                      WinToggleSwitch(
                        value: store.budgetEnforceOnLlm,
                        reducedMotion: store.reducedMotion,
                        onChanged: (v) {
                          store.budgetEnforceOnLlm = v;
                          store.notifyLocalChange();
                        },
                      ),
                    ],
                  ),
                ),
                Divider(height: 1, color: t.borderSubtle),
                Padding(
                  padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 12),
                  child: Row(
                    crossAxisAlignment: CrossAxisAlignment.center,
                    children: [
                      const SizedBox(width: 42),
                      Expanded(
                        child: Column(
                          crossAxisAlignment: CrossAxisAlignment.start,
                          children: [
                            Text('月度总预算上限 (USD)', style: TextStyle(fontSize: 13, fontWeight: t.wSemiBold, color: t.textPrimary)),
                            const SizedBox(height: 6),
                            Wrap(
                              spacing: 6,
                              runSpacing: 6,
                              children: [
                                for (final p in presets)
                                  WinButton(
                                    height: 26,
                                    label: p.$1,
                                    onPressed: () {
                                      _monthlyCapCtrl.text = p.$2;
                                      setState(() {});
                                    },
                                  ),
                              ],
                            ),
                          ],
                        ),
                      ),
                      const SizedBox(width: 12),
                      SizedBox(width: 110, child: WinTextBox(controller: _monthlyCapCtrl, height: 32, placeholder: '0 = 不限')),
                      const SizedBox(width: 18),
                      Column(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          Text('TwitterAPI 上限', style: TextStyle(fontSize: 12.5, fontWeight: t.wSemiBold, color: t.textPrimary)),
                          const SizedBox(height: 4),
                          SizedBox(width: 100, child: WinTextBox(controller: _twitterCapCtrl, height: 32, placeholder: '2.50')),
                        ],
                      ),
                    ],
                  ),
                ),
              ],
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
                        '支持实时开关或调整限额，保存后立即热生效并持久化至服务端 SQLite',
                        style: TextStyle(fontSize: 12, color: t.textSecondary),
                      ),
                    ),
                    const SizedBox(width: 12),
                    WinButton(
                      variant: WinButtonVariant.accent,
                      icon: Icons.sync_rounded,
                      label: store.savingBudgetPolicy ? '同步中…' : '热同步预算策略',
                      onPressed: store.savingBudgetPolicy ? null : () => _saveBudgetPolicy(store),
                    ),
                  ],
                ),
              ),
            ],
          ),
        ),
      ],
    );
  }

  Widget _mobileBudgetCard(IntelDesignTokens t, IntelWorkspaceStore store) {
    _syncBudgetControllers(store);
    final badge = _budgetStatusBadge(t, store);
    final spent = store.overview?.budget.totalUsd ?? 0;
    final capLabel = store.budgetMonthlyCapUsd > 0 ? '\$${store.budgetMonthlyCapUsd.toStringAsFixed(2)}' : '不限';
    const presets = <(String, String)>[('\$5', '5'), ('\$20', '20'), ('\$50', '50'), ('不限', '0')];

    return _MobileSettingsCard(
      title: '月度预算熔断保护',
      icon: Icons.savings_outlined,
      children: [
        Row(
          children: [
            Expanded(
              child: Text(
                '本月预估消耗 \$${spent.toStringAsFixed(2)} / 上限 $capLabel',
                style: TextStyle(fontSize: 12.5, color: t.textSecondary),
              ),
            ),
            Container(
              padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 3),
              decoration: BoxDecoration(color: badge.bg, borderRadius: BorderRadius.circular(999)),
              child: Text(badge.label, style: TextStyle(fontSize: 11, fontWeight: FontWeight.w600, color: badge.fg)),
            ),
          ],
        ),
        SwitchListTile(
          contentPadding: EdgeInsets.zero,
          title: const Text('启用月度预算熔断保护'),
          subtitle: const Text('关闭后不再触发任何基于估算账本的熔断拦截'),
          value: store.budgetEnabled,
          onChanged: (v) {
            store.budgetEnabled = v;
            store.notifyLocalChange();
          },
        ),
        if (store.budgetEnabled) ...[
          SwitchListTile(
            contentPadding: EdgeInsets.zero,
            title: const Text('对 LLM / Embedding 生效'),
            subtitle: const Text('使用包月订阅模型时可关闭此项，避免评分/翻译被误拦截'),
            value: store.budgetEnforceOnLlm,
            onChanged: (v) {
              store.budgetEnforceOnLlm = v;
              store.notifyLocalChange();
            },
          ),
          const SizedBox(height: 6),
          Row(
            children: [
              Expanded(
                child: _mobileLabeledInput(
                  t: t,
                  label: '月度总上限 (USD, 0=不限)',
                  hint: '20',
                  icon: Icons.attach_money_rounded,
                  controller: _monthlyCapCtrl,
                ),
              ),
              const SizedBox(width: 10),
              Expanded(
                child: _mobileLabeledInput(
                  t: t,
                  label: 'TwitterAPI 上限 (USD)',
                  hint: '2.50',
                  icon: Icons.alternate_email_rounded,
                  controller: _twitterCapCtrl,
                ),
              ),
            ],
          ),
          const SizedBox(height: 8),
          Wrap(
            spacing: 6,
            runSpacing: 6,
            children: [
              for (final p in presets)
                ActionChip(
                  label: Text(p.$1, style: const TextStyle(fontSize: 12)),
                  onPressed: () {
                    _monthlyCapCtrl.text = p.$2;
                    setState(() {});
                  },
                ),
            ],
          ),
        ],
        const SizedBox(height: 12),
        SizedBox(
          width: double.infinity,
          child: FilledButton.icon(
            onPressed: store.savingBudgetPolicy ? null : () => _saveBudgetPolicy(store),
            icon: const Icon(Icons.sync_rounded, size: 17),
            label: Text(store.savingBudgetPolicy ? '正在同步…' : '热同步预算策略'),
          ),
        ),
      ],
    );
  }

  List<Widget> _desktopAiModels(IntelDesignTokens t, IntelWorkspaceStore store) {
    final ms = store.modelSettings;
    final providers = ms?.providers ?? const [];
    final activeProv = providers.where((p) => p.name == store.selectedProvider).firstOrNull ??
        (providers.isNotEmpty ? providers.first : null);
    final modelOptions = activeProv?.models ?? const <String>[];
    List<({String value, String label, String? badge})> modelItems(String cur) {
      final ids = <String>{...modelOptions, if (cur.isNotEmpty) cur};
      return [
        for (final id in ids) (value: id, label: id, badge: id == cur ? '当前' : null),
      ];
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
                picker: WinPickerTriggerButton(
                  width: 220,
                  label: activeProv!.name,
                  onPressed: () async {
                    final picked = await showWinOptionPickerDialog<String>(
                      context: context,
                      title: '选择模型服务商',
                      subtitle: '切换后将同步刷新下方可用模型列表',
                      searchPlaceholder: '搜索服务商…',
                      currentValue: activeProv.name,
                      options: [
                        for (final p in providers)
                          (value: p.name, label: p.name, badge: '${p.models.length} 个模型'),
                      ],
                    );
                    if (picked == null || picked == store.selectedProvider) return;
                    store.selectedProvider = picked;
                    final nextProv = providers.where((p) => p.name == picked).firstOrNull;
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
              picker: WinPickerTriggerButton(
                width: 220,
                label: store.fastModel,
                onPressed: () async {
                  final picked = await showWinOptionPickerDialog<String>(
                    context: context,
                    title: '选择初筛极速模型 (Fast)',
                    subtitle: '用于实时突发流秒级初筛、分类与打分',
                    searchPlaceholder: '搜索模型（如 deepseek、gpt、claude、step）',
                    currentValue: store.fastModel,
                    options: modelItems(store.fastModel),
                  );
                  if (picked == null) return;
                  store.fastModel = picked;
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
              picker: WinPickerTriggerButton(
                width: 220,
                label: store.fallbackModel,
                onPressed: () async {
                  final picked = await showWinOptionPickerDialog<String>(
                    context: context,
                    title: '选择容错兜底模型 (Fallback)',
                    subtitle: '主模型限流或超时时自动平滑接管',
                    searchPlaceholder: '搜索模型（如 deepseek、gpt、claude、qwen）',
                    currentValue: store.fallbackModel,
                    options: modelItems(store.fallbackModel),
                  );
                  if (picked == null) return;
                  store.fallbackModel = picked;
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
              picker: WinPickerTriggerButton(
                width: 220,
                label: store.strongModel,
                onPressed: () async {
                  final picked = await showWinOptionPickerDialog<String>(
                    context: context,
                    title: '选择深度研判模型 (Strong)',
                    subtitle: '用于事件深度追问、每日内参与英文全文精译',
                    searchPlaceholder: '搜索模型（如 gpt、claude、deepseek、glm）',
                    currentValue: store.strongModel,
                    options: modelItems(store.strongModel),
                  );
                  if (picked == null) return;
                  store.strongModel = picked;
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
      const SizedBox(height: 22),
      _desktopBudgetCard(t, store),
      if (store.overview != null) ...[
        const SizedBox(height: 22),
        AiUsageCard(
          usage: store.overview!.llmUsage,
          refreshing: store.refreshingOverview,
          onRefresh: () => store.loadOverview(refreshQuota: true),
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
      const SizedBox(height: 12),
      DiagSummaryCard(
        api: widget.store.api,
        isDesktop: true,
        onShowToast: widget.onShowToast,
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

  Widget _mobileLabeledInput({
    required IntelDesignTokens t,
    required String label,
    required String hint,
    required IconData icon,
    required TextEditingController controller,
    bool obscureText = false,
  }) {
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text(
          label,
          style: TextStyle(fontSize: 12.5, fontWeight: FontWeight.w600, color: t.textSecondary),
        ),
        const SizedBox(height: 6),
        TextField(
          controller: controller,
          obscureText: obscureText,
          style: TextStyle(fontSize: 13.5, color: t.textPrimary),
          decoration: InputDecoration(
            hintText: hint,
            hintStyle: TextStyle(fontSize: 13, color: t.textTertiary),
            prefixIcon: Icon(icon, size: 18, color: t.textSecondary),
            filled: true,
            fillColor: t.surfaceLow,
            isDense: true,
            contentPadding: const EdgeInsets.symmetric(horizontal: 12, vertical: 12),
            border: OutlineInputBorder(
              borderRadius: BorderRadius.circular(12),
              borderSide: BorderSide(color: t.borderSubtle),
            ),
            enabledBorder: OutlineInputBorder(
              borderRadius: BorderRadius.circular(12),
              borderSide: BorderSide(color: t.borderSubtle),
            ),
            focusedBorder: OutlineInputBorder(
              borderRadius: BorderRadius.circular(12),
              borderSide: BorderSide(color: t.accent, width: 1.5),
            ),
          ),
        ),
      ],
    );
  }

  Widget _mobileModelSlotTile({
    required IntelDesignTokens t,
    required IconData icon,
    required Color iconColor,
    required String title,
    required String subtitle,
    required String value,
    required VoidCallback onTap,
  }) {
    return Material(
      color: t.surfaceLow,
      borderRadius: BorderRadius.circular(14),
      child: InkWell(
        borderRadius: BorderRadius.circular(14),
        onTap: () {
          IntelHaptics.selection();
          onTap();
        },
        child: Container(
          padding: const EdgeInsets.fromLTRB(12, 11, 12, 11),
          decoration: BoxDecoration(
            borderRadius: BorderRadius.circular(14),
            border: Border.all(color: t.borderSubtle),
          ),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Row(
                children: [
                  Container(
                    width: 28,
                    height: 28,
                    decoration: BoxDecoration(
                      color: iconColor.withValues(alpha: 0.12),
                      borderRadius: BorderRadius.circular(8),
                    ),
                    alignment: Alignment.center,
                    child: Icon(icon, size: 15, color: iconColor),
                  ),
                  const SizedBox(width: 10),
                  Expanded(
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Text(
                          title,
                          style: TextStyle(
                            fontSize: 13.5,
                            fontWeight: FontWeight.w700,
                            color: t.textPrimary,
                          ),
                        ),
                        const SizedBox(height: 1),
                        Text(
                          subtitle,
                          maxLines: 1,
                          overflow: TextOverflow.ellipsis,
                          style: TextStyle(fontSize: 11.5, color: t.textSecondary),
                        ),
                      ],
                    ),
                  ),
                ],
              ),
              const SizedBox(height: 9),
              Container(
                width: double.infinity,
                padding: const EdgeInsets.symmetric(horizontal: 11, vertical: 8),
                decoration: BoxDecoration(
                  color: t.cardBg,
                  borderRadius: BorderRadius.circular(10),
                  border: Border.all(color: t.borderSubtle),
                ),
                child: Row(
                  children: [
                    Expanded(
                      child: Text(
                        value.isNotEmpty ? value : '点击选择模型',
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: TextStyle(
                          fontSize: 13,
                          fontWeight: FontWeight.w600,
                          color: value.isNotEmpty ? t.textPrimary : t.textTertiary,
                        ),
                      ),
                    ),
                    const SizedBox(width: 6),
                    Icon(Icons.unfold_more_rounded, size: 17, color: t.textSecondary),
                  ],
                ),
              ),
            ],
          ),
        ),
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
    List<({String value, String label, String? badge})> buildModelOptions(String cur) {
      final ids = <String>{...options, if (cur.isNotEmpty) cur};
      return [
        for (final id in ids) (value: id, label: id, badge: id == cur ? '当前' : null),
      ];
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
              if (Platform.isAndroid || !widget.isDesktop) ...[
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
          const SizedBox(height: 12),
          _MobileSettingsCard(
            title: '字体与字号微调',
            icon: Icons.text_fields_rounded,
            children: [
              _FontPreviewCard(
                fontName: _activeFontDisplayName(store),
                isVariable: t.useVariableFontAxis,
                fontScale: store.uiFontScale,
                showReset: _hasCustomFontPrefs(store),
                isDesktop: false,
                onReset: () {
                  store.resetFontPreferences();
                  widget.onShowToast('已恢复默认字体设置');
                },
              ),
              const SizedBox(height: 12),
              Wrap(
                spacing: 8,
                runSpacing: 6,
                children: [
                  for (final (family, label) in _androidFontPresets)
                    ChoiceChip(
                      label: Text(label),
                      selected: store.uiFontFamily == family,
                      onSelected: (_) {
                        IntelHaptics.selection();
                        store.setUiFontFamily(family);
                      },
                    ),
                ],
              ),
              const SizedBox(height: 10),
              Row(
                children: [
                  Text('全局字号缩放', style: TextStyle(fontSize: 13.5, color: t.textPrimary)),
                  const Spacer(),
                  Text(
                    '${(store.uiFontScale * 100).round()}%',
                    style: TextStyle(fontSize: 13, fontWeight: FontWeight.w600, color: t.accent),
                  ),
                ],
              ),
              Slider(
                min: 0.90,
                max: 1.20,
                divisions: 6,
                label: '${(store.uiFontScale * 100).round()}%',
                value: store.uiFontScale.clamp(0.90, 1.20),
                onChanged: (v) => store.setUiFontScale(v),
              ),
              SwitchListTile(
                contentPadding: EdgeInsets.zero,
                title: const Text('笔画略粗防发虚'),
                subtitle: const Text('偏细字体下提升正文对比与阅读清晰度'),
                value: store.uiFontWeightBoost > 0,
                onChanged: (v) => store.setUiFontWeightBoost(v ? 1 : 0),
              ),
              SwitchListTile(
                contentPadding: EdgeInsets.zero,
                title: const Text('原文无图省流模式'),
                subtitle: const Text('阅读原文时默认折叠配图，点按可单独加载'),
                value: store.articleNoImageMode,
                onChanged: (v) => store.setArticleNoImageMode(v),
              ),
            ],
          ),
          const SizedBox(height: 10),
          _buildMobileNavBarCustomizer(t, store, isDesktop: false),
        ];

      case _SettingsSectionId.quant:
        return [
          QuantSettingsSection(
            store: store,
            capital: widget.capital ?? store.capital,
            isDesktop: false,
            onShowToast: widget.onShowToast,
          ),
        ];

      case _SettingsSectionId.account:
        return [
          _MobileSettingsCard(
            title: '账号与节点',
            icon: Icons.dns_outlined,
            children: [
              Container(
                padding: const EdgeInsets.all(12),
                decoration: BoxDecoration(
                  color: t.surfaceLow,
                  borderRadius: BorderRadius.circular(14),
                  border: Border.all(color: t.borderSubtle),
                ),
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.stretch,
                  children: [
                    Row(
                      children: [
                        CircleAvatar(
                          radius: 19,
                          backgroundColor: t.accentSoft,
                          child: Icon(Icons.person_rounded, size: 20, color: t.accent),
                        ),
                        const SizedBox(width: 12),
                        Expanded(
                          child: Column(
                            crossAxisAlignment: CrossAxisAlignment.start,
                            children: [
                              Text(
                                store.loggedInUser.isNotEmpty ? store.loggedInUser : '已登录账号',
                                maxLines: 1,
                                overflow: TextOverflow.ellipsis,
                                style: TextStyle(fontSize: 14.5, fontWeight: FontWeight.w700, color: t.textPrimary),
                              ),
                              const SizedBox(height: 2),
                              Text(
                                store.isLegacyAuth
                                    ? '传统 Token 模式'
                                    : store.loggedInEmail.isNotEmpty
                                        ? '${store.loggedInEmail}${store.emailVerified ? " · 已验证" : " · 待验证"}'
                                        : '未绑定安全邮箱（建议绑定用于找回密码）',
                                maxLines: 1,
                                overflow: TextOverflow.ellipsis,
                                style: TextStyle(fontSize: 12, color: t.textSecondary),
                              ),
                            ],
                          ),
                        ),
                      ],
                    ),
                    const SizedBox(height: 10),
                    Divider(height: 1, color: t.borderSubtle),
                    const SizedBox(height: 6),
                    Row(
                      mainAxisAlignment: MainAxisAlignment.end,
                      children: [
                        if (!store.isLegacyAuth) ...[
                          TextButton.icon(
                            onPressed: _openBindEmailModal,
                            icon: const Icon(Icons.mail_outline_rounded, size: 15),
                            label: Text(store.loggedInEmail.isEmpty ? '绑定邮箱' : '更换邮箱'),
                            style: TextButton.styleFrom(
                              visualDensity: VisualDensity.compact,
                              padding: const EdgeInsets.symmetric(horizontal: 10),
                            ),
                          ),
                          TextButton.icon(
                            onPressed: _openChangePasswordDialog,
                            icon: const Icon(Icons.lock_outline_rounded, size: 15),
                            label: const Text('改密码'),
                            style: TextButton.styleFrom(
                              visualDensity: VisualDensity.compact,
                              padding: const EdgeInsets.symmetric(horizontal: 10),
                            ),
                          ),
                        ],
                        TextButton(
                          onPressed: () => store.handleLogout(remote: true, message: '已退出当前账号'),
                          style: TextButton.styleFrom(
                            foregroundColor: t.danger,
                            visualDensity: VisualDensity.compact,
                            padding: const EdgeInsets.symmetric(horizontal: 10),
                          ),
                          child: const Text('退出登录'),
                        ),
                      ],
                    ),
                  ],
                ),
              ),
              const SizedBox(height: 14),
              _mobileLabeledInput(
                t: t,
                label: '服务端地址',
                hint: 'https://your-domain.example.com',
                icon: Icons.dns_outlined,
                controller: _urlCtrl,
              ),
              if (store.isLegacyAuth) ...[
                const SizedBox(height: 12),
                _mobileLabeledInput(
                  t: t,
                  label: 'Bearer Token',
                  hint: 'INTEL_API_TOKEN',
                  icon: Icons.vpn_key_outlined,
                  controller: _tokenCtrl,
                  obscureText: true,
                ),
              ],
              const SizedBox(height: 14),
              SizedBox(
                width: double.infinity,
                child: FilledButton.icon(
                  onPressed: _savingLocal ? null : _saveLocalSettings,
                  icon: const Icon(Icons.save_outlined, size: 17),
                  label: Text(_savingLocal ? '正在保存…' : '保存节点与本机配置'),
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
                  if (Platform.isAndroid || !widget.isDesktop) ...[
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
              if (Platform.isAndroid || !widget.isDesktop) ...[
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
              InkWell(
                borderRadius: BorderRadius.circular(12),
                onTap: () async {
                  final picked = await showM3OptionPickerSheet<String>(
                    context: context,
                    title: '选择推送信源范围',
                    subtitle: '控制飞书与 Android 推送的信源准入规则',
                    currentValue: store.serverPushSourceScope,
                    options: _pushScopeOptions,
                  );
                  if (picked != null && mounted) {
                    store.serverPushSourceScope = picked;
                    store.notifyLocalChange();
                  }
                },
                child: Padding(
                  padding: const EdgeInsets.symmetric(vertical: 8),
                  child: Row(
                    children: [
                      Expanded(
                        child: Column(
                          crossAxisAlignment: CrossAxisAlignment.start,
                          children: [
                            const Text('推送信源范围', style: TextStyle(fontSize: 14.5)),
                            Text(
                              _pushScopeLabel(store.serverPushSourceScope),
                              style: TextStyle(fontSize: 12.5, color: t.textSecondary),
                            ),
                          ],
                        ),
                      ),
                      Icon(Icons.chevron_right_rounded, color: t.textSecondary),
                    ],
                  ),
                ),
              ),
              InkWell(
                borderRadius: BorderRadius.circular(12),
                onTap: () => showStockWatchlistManager(
                  context,
                  store,
                  isDesktop: false,
                  onShowToast: widget.onShowToast,
                ),
                child: Padding(
                  padding: const EdgeInsets.symmetric(vertical: 8),
                  child: Row(
                    children: [
                      Expanded(
                        child: Column(
                          crossAxisAlignment: CrossAxisAlignment.start,
                          children: [
                            const Text('一手源关注股票池', style: TextStyle(fontSize: 14.5)),
                            Text(
                              store.stockWatchlist.isEmpty
                                  ? '未配置（按默认核心池）'
                                  : '已关注 ${store.stockWatchlist.length} 只股票',
                              style: TextStyle(fontSize: 12.5, color: t.textSecondary),
                            ),
                          ],
                        ),
                      ),
                      Icon(Icons.chevron_right_rounded, color: t.textSecondary),
                    ],
                  ),
                ),
              ),
              const Divider(height: 14),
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
              if (providers.isNotEmpty) ...[
                _mobileModelSlotTile(
                  t: t,
                  icon: Icons.cloud_outlined,
                  iconColor: t.textSecondary,
                  title: '模型服务商',
                  subtitle: '统一路由网关与 API 接入点',
                  value: activeProv!.name,
                  onTap: () async {
                    final picked = await showM3OptionPickerSheet<String>(
                      context: context,
                      title: '选择模型服务商',
                      subtitle: '切换后将同步刷新下方可用模型清单',
                      currentValue: activeProv.name,
                      options: [
                        for (final p in providers)
                          (value: p.name, label: p.name, badge: '${p.models.length} 个模型'),
                      ],
                    );
                    if (picked == null || picked == store.selectedProvider) return;
                    store.selectedProvider = picked;
                    final nextProv = providers.where((p) => p.name == picked).firstOrNull;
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
              _mobileModelSlotTile(
                t: t,
                icon: Icons.bolt_rounded,
                iconColor: t.amberBar,
                title: '初筛极速模型',
                subtitle: 'Fast · 秒级事件初筛、分类与打分',
                value: store.fastModel,
                onTap: () async {
                  final picked = await showM3OptionPickerSheet<String>(
                    context: context,
                    title: '选择初筛极速模型 (Fast)',
                    subtitle: '用于实时突发流秒级初筛、分类与打分',
                    currentValue: store.fastModel,
                    options: buildModelOptions(store.fastModel),
                  );
                  if (picked == null) return;
                  store.fastModel = picked;
                  store.notifyLocalChange();
                },
              ),
              const SizedBox(height: 10),
              _mobileModelSlotTile(
                t: t,
                icon: Icons.shield_outlined,
                iconColor: t.green,
                title: '容错兜底模型',
                subtitle: 'Fallback · 限流或超时自动接管',
                value: store.fallbackModel,
                onTap: () async {
                  final picked = await showM3OptionPickerSheet<String>(
                    context: context,
                    title: '选择容错兜底模型 (Fallback)',
                    subtitle: '主模型限流或超时时自动平滑切换',
                    currentValue: store.fallbackModel,
                    options: buildModelOptions(store.fallbackModel),
                  );
                  if (picked == null) return;
                  store.fallbackModel = picked;
                  store.notifyLocalChange();
                },
              ),
              const SizedBox(height: 10),
              _mobileModelSlotTile(
                t: t,
                icon: Icons.auto_awesome_rounded,
                iconColor: t.accent,
                title: '深度研判模型',
                subtitle: 'Strong · 追问、历史复盘与精译',
                value: store.strongModel,
                onTap: () async {
                  final picked = await showM3OptionPickerSheet<String>(
                    context: context,
                    title: '选择深度研判模型 (Strong)',
                    subtitle: '用于事件追问、每日内参与英文全文精译',
                    currentValue: store.strongModel,
                    options: buildModelOptions(store.strongModel),
                  );
                  if (picked == null) return;
                  store.strongModel = picked;
                  store.notifyLocalChange();
                },
              ),
              const SizedBox(height: 14),
              SizedBox(
                width: double.infinity,
                child: FilledButton.icon(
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
                  icon: const Icon(Icons.sync_rounded, size: 17),
                  label: Text(store.savingModels ? '正在同步…' : '热同步模型配置'),
                ),
              ),
            ],
          ),
          const SizedBox(height: 12),
          _mobileBudgetCard(t, store),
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
          const SizedBox(height: 12),
          DiagSummaryCard(
            api: widget.store.api,
            isDesktop: false,
            onShowToast: widget.onShowToast,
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
      child: Material(
        type: MaterialType.transparency,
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
      ),
    );
  }
}

class _FontPreviewCard extends StatelessWidget {
  const _FontPreviewCard({
    required this.fontName,
    required this.isVariable,
    required this.fontScale,
    required this.showReset,
    required this.isDesktop,
    required this.onReset,
  });

  final String fontName;
  final bool isVariable;
  final double fontScale;
  final bool showReset;
  final bool isDesktop;
  final VoidCallback onReset;

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    return Container(
      padding: EdgeInsets.all(isDesktop ? 16 : 14),
      decoration: BoxDecoration(
        color: isDesktop ? t.cardBg : t.surfaceLow,
        borderRadius: BorderRadius.circular(isDesktop ? 8 : 14),
        border: Border.all(color: t.borderSubtle),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Container(
                padding: const EdgeInsets.symmetric(horizontal: 7, vertical: 2),
                decoration: BoxDecoration(
                  color: t.accentSoft,
                  borderRadius: BorderRadius.circular(4),
                ),
                child: Text(
                  '实时预览',
                  style: TextStyle(
                    fontSize: 11,
                    fontWeight: t.wSemiBold,
                    fontVariations: t.varSemiBold,
                    color: t.accentOnContainer,
                  ),
                ),
              ),
              const SizedBox(width: 8),
              Expanded(
                child: Text(
                  '$fontName · ${isVariable ? "可变字重" : "静态字重"} · ${(fontScale * 100).round()}%',
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: TextStyle(fontSize: 11.5, color: t.textSecondary),
                ),
              ),
              if (showReset) ...[
                const SizedBox(width: 8),
                if (isDesktop)
                  WinButton(
                    variant: WinButtonVariant.subtle,
                    height: 26,
                    icon: Icons.restart_alt_rounded,
                    label: '恢复默认',
                    onPressed: onReset,
                  )
                else
                  TextButton(
                    onPressed: onReset,
                    style: TextButton.styleFrom(
                      visualDensity: VisualDensity.compact,
                      padding: const EdgeInsets.symmetric(horizontal: 8),
                    ),
                    child: const Text('恢复默认', style: TextStyle(fontSize: 12)),
                  ),
              ],
            ],
          ),
          const SizedBox(height: 10),
          Text(
            'OpenAI 与华为昇腾发布 2026 新一代推理架构',
            style: TextStyle(
              fontSize: 15,
              fontWeight: t.wSemiBold,
              fontVariations: t.varSemiBold,
              color: t.textPrimary,
              height: 1.4,
            ),
          ),
          const SizedBox(height: 5),
          Text.rich(
            TextSpan(
              style: TextStyle(
                fontSize: 13,
                fontWeight: t.wRegular,
                fontVariations: t.varRegular,
                color: t.textSecondary,
                height: 1.58,
              ),
              children: [
                const TextSpan(text: '8/10 · 12月12日 · 实测吞吐提升 42.5%，自动适配 '),
                TextSpan(
                  text: '中文加粗防发虚',
                  style: TextStyle(
                    fontWeight: t.wSemiBold,
                    fontVariations: t.varSemiBold,
                    color: t.textPrimary,
                  ),
                ),
                const TextSpan(text: ' 与全平台安全回退链。'),
              ],
            ),
          ),
        ],
      ),
    );
  }
}

class _SystemFontPickerDialog extends StatefulWidget {
  const _SystemFontPickerDialog({required this.store});

  final IntelWorkspaceStore store;

  @override
  State<_SystemFontPickerDialog> createState() => _SystemFontPickerDialogState();
}

class _SystemFontPickerDialogState extends State<_SystemFontPickerDialog> {
  final TextEditingController _searchCtrl = TextEditingController();
  List<SystemFontInfo> _allFonts = const [];
  bool _loading = true;
  bool _cjkOnly = true;
  String _query = '';
  String? _hoverFamily;

  @override
  void initState() {
    super.initState();
    _loadFonts();
  }

  @override
  void dispose() {
    _searchCtrl.dispose();
    super.dispose();
  }

  Future<void> _loadFonts() async {
    final fonts = await FontService.instance.listSystemFonts();
    if (!mounted) return;
    setState(() {
      _allFonts = fonts;
      _loading = false;
    });
  }

  List<SystemFontInfo> get _filteredFonts {
    final q = _query.trim().toLowerCase();
    return _allFonts.where((f) {
      if (_cjkOnly && !f.supportsCjk && q.isEmpty) return false;
      if (q.isNotEmpty && !f.name.toLowerCase().contains(q)) return false;
      return true;
    }).toList(growable: false);
  }

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final store = widget.store;
    final filtered = _filteredFonts;
    final previewFamily = _hoverFamily ?? store.uiFontFamily;
    final resolvedPreview = FontService.resolvePrimaryFamily(previewFamily, isWindowsOverride: true);
    final previewFallback = FontService.resolveFallbackChain(previewFamily, isWindowsOverride: true);
    final previewIsVar = FontService.isVariableFont(previewFamily, isWindowsOverride: true);

    return Dialog(
      backgroundColor: Colors.transparent,
      elevation: 0,
      child: ConstrainedBox(
        constraints: const BoxConstraints(maxWidth: 560, maxHeight: 620),
        child: Container(
          decoration: BoxDecoration(
            color: t.layerBg,
            borderRadius: BorderRadius.circular(8),
            border: Border.all(color: t.borderControl),
          ),
          clipBehavior: Clip.antiAlias,
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              // Header
              Padding(
                padding: const EdgeInsets.fromLTRB(20, 16, 14, 12),
                child: Row(
                  children: [
                    Text(
                      '选择系统字体',
                      style: TextStyle(
                        fontSize: 16,
                        fontWeight: t.wSemiBold,
                        fontVariations: t.varSemiBold,
                        color: t.textPrimary,
                      ),
                    ),
                    const SizedBox(width: 8),
                    if (!_loading)
                      Text(
                        '${filtered.length} / ${_allFonts.length}',
                        style: TextStyle(fontSize: 12, color: t.textTertiary),
                      ),
                    const Spacer(),
                    if (store.uiFontFamily.isNotEmpty)
                      WinButton(
                        variant: WinButtonVariant.subtle,
                        height: 28,
                        icon: Icons.restart_alt_rounded,
                        label: '恢复默认',
                        onPressed: () {
                          store.setUiFontFamily('');
                          setState(() {});
                        },
                      ),
                    const SizedBox(width: 4),
                    WinButton(
                      variant: WinButtonVariant.subtle,
                      height: 28,
                      icon: Icons.close_rounded,
                      onPressed: () => Navigator.pop(context),
                    ),
                  ],
                ),
              ),

              // Search & CJK filter bar
              Padding(
                padding: const EdgeInsets.fromLTRB(20, 0, 20, 12),
                child: Row(
                  children: [
                    Expanded(
                      child: WinTextBox(
                        controller: _searchCtrl,
                        prefixIcon: Icons.search_rounded,
                        placeholder: '搜索系统字体（如 Noto、思源、霞鹜、YaHei、Inter）',
                        onChanged: (v) => setState(() => _query = v),
                      ),
                    ),
                    const SizedBox(width: 10),
                    WinSegmentedBar<bool>(
                      value: _cjkOnly,
                      options: const [
                        (value: true, label: '中文字体'),
                        (value: false, label: '全部'),
                      ],
                      onChanged: (v) => setState(() => _cjkOnly = v),
                    ),
                  ],
                ),
              ),

              // Live hover/active preview bar
              Container(
                margin: const EdgeInsets.fromLTRB(20, 0, 20, 10),
                padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 10),
                decoration: BoxDecoration(
                  color: t.surfaceLow,
                  borderRadius: BorderRadius.circular(6),
                  border: Border.all(color: t.borderSubtle),
                ),
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Row(
                      children: [
                        Text(
                          previewFamily.isEmpty ? '系统默认 (Noto Sans SC)' : previewFamily,
                          style: TextStyle(fontSize: 11.5, fontWeight: t.wSemiBold, color: t.accent),
                        ),
                        const SizedBox(width: 8),
                        Text(
                          previewIsVar ? '可变字体 (支持平滑字重)' : '静态字体 (自动屏蔽可变轴防错乱)',
                          style: TextStyle(fontSize: 11, color: t.textTertiary),
                        ),
                      ],
                    ),
                    const SizedBox(height: 5),
                    Text(
                      '实时突发流 · 英伟达与台积电 2026 封装产能提升 38.5%',
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: TextStyle(
                        fontFamily: resolvedPreview,
                        fontFamilyFallback: previewFallback,
                        fontSize: 14,
                        fontWeight: previewIsVar ? FontWeight.w500 : t.wMedium,
                        fontVariations: previewIsVar ? const [FontVariation.weight(520)] : null,
                        color: t.textPrimary,
                      ),
                    ),
                  ],
                ),
              ),

              Divider(height: 1, color: t.borderSubtle),

              // Font list
              Expanded(
                child: _loading
                    ? Center(child: CircularProgressIndicator(strokeWidth: 2, color: t.accent))
                    : filtered.isEmpty
                        ? Center(
                            child: Text(
                              '未找到匹配 "$_query" 的系统字体',
                              style: TextStyle(fontSize: 13, color: t.textSecondary),
                            ),
                          )
                        : ListView.builder(
                            padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 8),
                            itemCount: filtered.length + (_query.trim().isEmpty ? 1 : 0),
                            itemBuilder: (_, index) {
                              final showDefaultRow = _query.trim().isEmpty;
                              if (showDefaultRow && index == 0) {
                                return _FontOptionTile(
                                  name: '系统默认 (Noto Sans SC)',
                                  sampleFamily: 'Noto Sans SC',
                                  supportsCjk: true,
                                  isVariable: true,
                                  selected: store.uiFontFamily.isEmpty,
                                  onHoverChanged: (h) => setState(() => _hoverFamily = h ? '' : null),
                                  onTap: () {
                                    store.setUiFontFamily('');
                                    setState(() {});
                                  },
                                );
                              }
                              final font = filtered[showDefaultRow ? index - 1 : index];
                              return _FontOptionTile(
                                name: font.label,
                                sampleFamily: font.name,
                                supportsCjk: font.supportsCjk,
                                isVariable: FontService.isVariableFont(font.name, isWindowsOverride: true),
                                selected: store.uiFontFamily.toLowerCase() == font.name.toLowerCase(),
                                onHoverChanged: (h) => setState(() => _hoverFamily = h ? font.name : null),
                                onTap: () {
                                  store.setUiFontFamily(font.name);
                                  setState(() {});
                                },
                              );
                            },
                          ),
              ),

              // Footer
              Container(
                padding: const EdgeInsets.symmetric(horizontal: 20, vertical: 12),
                decoration: BoxDecoration(
                  color: t.micaBg,
                  border: Border(top: BorderSide(color: t.borderSubtle)),
                ),
                child: Row(
                  children: [
                    Expanded(
                      child: Text(
                        '点击字体即可实时生效，若纯英文字体则中文自动平滑回退',
                        style: TextStyle(fontSize: 11.5, color: t.textSecondary),
                      ),
                    ),
                    const SizedBox(width: 10),
                    WinButton(
                      variant: WinButtonVariant.accent,
                      label: '完成',
                      onPressed: () => Navigator.pop(context),
                    ),
                  ],
                ),
              ),
            ],
          ),
        ),
      ),
    );
  }
}

class _FontOptionTile extends StatefulWidget {
  const _FontOptionTile({
    required this.name,
    required this.sampleFamily,
    required this.supportsCjk,
    required this.isVariable,
    required this.selected,
    required this.onHoverChanged,
    required this.onTap,
  });

  final String name;
  final String sampleFamily;
  final bool supportsCjk;
  final bool isVariable;
  final bool selected;
  final ValueChanged<bool> onHoverChanged;
  final VoidCallback onTap;

  @override
  State<_FontOptionTile> createState() => _FontOptionTileState();
}

class _FontOptionTileState extends State<_FontOptionTile> {
  bool _hovered = false;

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final fallback = FontService.resolveFallbackChain(widget.sampleFamily, isWindowsOverride: true);
    final bg = widget.selected
        ? t.accentSoft
        : (_hovered ? t.surfaceSubtle : Colors.transparent);

    return MouseRegion(
      cursor: SystemMouseCursors.click,
      onEnter: (_) {
        setState(() => _hovered = true);
        widget.onHoverChanged(true);
      },
      onExit: (_) {
        setState(() => _hovered = false);
        widget.onHoverChanged(false);
      },
      child: GestureDetector(
        onTap: widget.onTap,
        child: AnimatedContainer(
          duration: const Duration(milliseconds: 110),
          curve: Curves.easeOutCubic,
          margin: const EdgeInsets.only(bottom: 3),
          padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 9),
          decoration: BoxDecoration(
            color: bg,
            borderRadius: BorderRadius.circular(6),
            border: Border.all(
              color: widget.selected ? t.infoBarBorder : Colors.transparent,
            ),
          ),
          child: Row(
            children: [
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(
                      widget.name,
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: TextStyle(
                        fontFamily: widget.sampleFamily,
                        fontFamilyFallback: fallback,
                        fontSize: 13.5,
                        fontWeight: widget.selected ? FontWeight.w600 : FontWeight.w500,
                        fontVariations: widget.isVariable
                            ? [FontVariation.weight(widget.selected ? 620 : 500)]
                            : null,
                        color: widget.selected ? t.accent : t.textPrimary,
                      ),
                    ),
                    const SizedBox(height: 2),
                    Text(
                      '情报枢纽 InformationHub 2026 · 8/10',
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: TextStyle(
                        fontFamily: widget.sampleFamily,
                        fontFamilyFallback: fallback,
                        fontSize: 12,
                        fontWeight: FontWeight.w400,
                        fontVariations: widget.isVariable ? const [FontVariation.weight(440)] : null,
                        color: t.textSecondary,
                      ),
                    ),
                  ],
                ),
              ),
              const SizedBox(width: 8),
              if (widget.supportsCjk)
                _fontTag('中文', t.neutralBadgeBg, t.neutralBadgeFg),
              if (widget.isVariable) ...[
                const SizedBox(width: 4),
                _fontTag('VF', t.accentSoft, t.accentOnContainer),
              ],
              const SizedBox(width: 8),
              SizedBox(
                width: 18,
                child: widget.selected
                    ? Icon(Icons.check_rounded, size: 16, color: t.accent)
                    : null,
              ),
            ],
          ),
        ),
      ),
    );
  }

  Widget _fontTag(String label, Color bg, Color fg) {
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 2),
      decoration: BoxDecoration(
        color: bg,
        borderRadius: BorderRadius.circular(4),
      ),
      child: Text(label, style: TextStyle(fontSize: 10.5, fontWeight: FontWeight.w600, color: fg)),
    );
  }
}
