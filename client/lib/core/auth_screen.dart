import 'dart:async';
import 'dart:io';

import 'package:flutter/material.dart';

import '../desktop/winui_controls.dart';
import '../design/design_tokens.dart';
import '../design/motion_physics.dart';
import 'api_client.dart';
import 'url_safety.dart';

enum AuthMode { login, register, legacyToken }

class AuthResult {
  final String serverUrl;
  final String sessionToken;
  final String username;
  final String email;
  final bool emailVerified;
  final bool isLegacy;
  final Map<String, dynamic> preferences;

  const AuthResult({
    required this.serverUrl,
    required this.sessionToken,
    required this.username,
    this.email = '',
    this.emailVerified = false,
    required this.isLegacy,
    required this.preferences,
  });
}

/// Clean Aquamorphic / Windows 11 Login & First-Time Account Registration view for informationHub.
class InformationHubAuthScreen extends StatefulWidget {
  final IntelApiClient api;
  final String initialServerUrl;
  final ValueChanged<AuthResult> onAuthenticated;

  const InformationHubAuthScreen({
    super.key,
    required this.api,
    required this.initialServerUrl,
    required this.onAuthenticated,
  });

  @override
  State<InformationHubAuthScreen> createState() => _InformationHubAuthScreenState();
}

class _InformationHubAuthScreenState extends State<InformationHubAuthScreen> {
  final TextEditingController _serverCtrl = TextEditingController();
  final TextEditingController _userCtrl = TextEditingController();
  final TextEditingController _emailCtrl = TextEditingController();
  final TextEditingController _passCtrl = TextEditingController();
  final TextEditingController _setupKeyCtrl = TextEditingController();
  final TextEditingController _legacyTokenCtrl = TextEditingController();

  AuthMode _mode = AuthMode.login;
  bool _obscurePass = true;
  bool _submitting = false;
  bool _probed = false;
  String? _errorMsg;
  String? _successMsg;
  String? _serverHint;

  @override
  void initState() {
    super.initState();
    _serverCtrl.text = widget.initialServerUrl;
    if (_serverCtrl.text.trim().isNotEmpty) {
      _probeServerStatus();
    }
  }

  @override
  void dispose() {
    _serverCtrl.dispose();
    _userCtrl.dispose();
    _emailCtrl.dispose();
    _passCtrl.dispose();
    _setupKeyCtrl.dispose();
    _legacyTokenCtrl.dispose();
    super.dispose();
  }

  Future<void> _probeServerStatus() async {
    final url = validateServerBaseUrl(_serverCtrl.text, allowDebugLoopback: true);
    if (url == null) return;
    try {
      final st = await widget.api.fetchAuthStatus(url);
      if (!mounted) return;
      final requiresSetup = st['requires_setup'] == true;
      setState(() {
        _probed = true;
        if (requiresSetup) {
          _mode = AuthMode.register;
          _serverHint = '检测到服务端尚未创建账号，请使用一次服务器密钥创建专属加密账号';
        } else {
          _serverHint = '已连接服务端 · 请输入账号密码登录，自动同步云端加密配置';
        }
      });
    } catch (_) {}
  }

  Future<void> _submit() async {
    final serverUrl = validateServerBaseUrl(_serverCtrl.text, allowDebugLoopback: true);
    if (serverUrl == null) {
      setState(() => _errorMsg = '请先填写正确的服务端地址（必须使用 https:// 并含有效主机名）');
      return;
    }

    setState(() {
      _submitting = true;
      _errorMsg = null;
      _successMsg = null;
    });

    final platform = Platform.isAndroid ? 'android' : 'windows';
    final deviceName = Platform.isAndroid ? 'Android (ColorOS)' : 'Windows 11 Desktop';

    try {
      if (_mode == AuthMode.legacyToken) {
        final tok = _legacyTokenCtrl.text.trim();
        if (tok.isEmpty) throw const FormatException('请输入 API Bearer Token');
        widget.api.baseUrl = serverUrl;
        widget.api.apiToken = tok;
        await widget.api.fetchAuthMe();
        widget.onAuthenticated(AuthResult(
          serverUrl: serverUrl,
          sessionToken: tok,
          username: 'API Token 模式',
          isLegacy: true,
          preferences: const {},
        ));
        return;
      }

      final username = _userCtrl.text.trim();
      final password = _passCtrl.text;
      if (username.length < 2) throw const FormatException('用户名至少需要 2 个字符');
      if (password.length < 8) throw const FormatException('密码长度至少 8 位');

      Map<String, dynamic> res;
      if (_mode == AuthMode.register) {
        final email = _emailCtrl.text.trim();
        if (email.isEmpty || !email.contains('@') || !email.contains('.')) {
          throw const FormatException('请输入有效的安全邮箱（用于后续找回密码）');
        }
        final setupKey = _setupKeyCtrl.text.trim();
        if (setupKey.isEmpty) throw const FormatException('创建账号需要提供一次服务器密钥（INTEL_API_TOKEN）');
        res = await widget.api.registerAccount(
          serverUrl: serverUrl,
          username: username,
          email: email,
          password: password,
          setupKey: setupKey,
          deviceName: deviceName,
          platform: platform,
        );
      } else {
        res = await widget.api.loginAccount(
          serverUrl: serverUrl,
          username: username,
          password: password,
          deviceName: deviceName,
          platform: platform,
        );
      }

      final token = (res['token'] as String?) ?? '';
      final userMap = (res['user'] as Map<String, dynamic>?) ?? const {};
      final prefsMap = (res['preferences'] as Map<String, dynamic>?) ?? const {};
      final uname = (userMap['username'] as String?) ?? username;
      final uemail = (userMap['email'] as String?) ?? '';
      final uverified = userMap['email_verified'] == true;
      if (token.isEmpty) throw const HttpException('服务端未返回有效登录凭证');

      widget.onAuthenticated(AuthResult(
        serverUrl: serverUrl,
        sessionToken: token,
        username: uname,
        email: uemail,
        emailVerified: uverified,
        isLegacy: false,
        preferences: prefsMap,
      ));
    } catch (e) {
      if (mounted) {
        setState(() => _errorMsg = e.toString().replaceFirst('HttpException: ', '').replaceFirst('FormatException: ', ''));
      }
    } finally {
      if (mounted) setState(() => _submitting = false);
    }
  }

  Future<void> _openPasswordResetModal() async {
    final serverUrl = validateServerBaseUrl(_serverCtrl.text, allowDebugLoopback: true);
    if (serverUrl == null) {
      setState(() => _errorMsg = '请先填写正确的服务端地址（必须使用 https:// 并含有效主机名）');
      return;
    }

    final t = context.intelTokens;
    final identCtrl = TextEditingController(text: _userCtrl.text.trim());
    final codeCtrl = TextEditingController();
    final newPassCtrl = TextEditingController();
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
      final ident = identCtrl.text.trim();
      if (ident.isEmpty) {
        setModal(() => errMsg = '请输入用户名或绑定邮箱');
        return;
      }
      setModal(() {
        sending = true;
        errMsg = null;
        infoMsg = null;
      });
      try {
        final msg = await widget.api.requestPasswordReset(
          serverUrl: serverUrl,
          identifier: ident,
        );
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

    Future<void> confirmReset(BuildContext ctx, StateSetter setModal) async {
      final ident = identCtrl.text.trim();
      final code = codeCtrl.text.trim();
      final newPass = newPassCtrl.text;
      if (ident.isEmpty) {
        setModal(() => errMsg = '请输入用户名或绑定邮箱');
        return;
      }
      if (code.length != 6) {
        setModal(() => errMsg = '请输入邮件收到的 6 位数字验证码');
        return;
      }
      if (newPass.length < 8) {
        setModal(() => errMsg = '新密码长度至少 8 位');
        return;
      }
      setModal(() {
        confirming = true;
        errMsg = null;
      });
      try {
        final msg = await widget.api.confirmPasswordReset(
          serverUrl: serverUrl,
          identifier: ident,
          code: code,
          newPassword: newPass,
        );
        if (ctx.mounted) Navigator.pop(ctx);
        if (mounted) {
          setState(() {
            _userCtrl.text = ident;
            _passCtrl.clear();
            _errorMsg = null;
            _successMsg = msg;
          });
        }
      } catch (e) {
        if (!closed) {
          setModal(() {
            confirming = false;
            errMsg = e.toString().replaceFirst('HttpException: ', '');
          });
        }
      }
    }

    Widget buildBody(BuildContext ctx, StateSetter setModal) {
      return Column(
        mainAxisSize: MainAxisSize.min,
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Text(
            '通过邮箱重置密码',
            style: TextStyle(
              fontSize: t.isDesktop ? 16 : 17,
              fontWeight: t.isDesktop ? FontWeight.w600 : FontWeight.w800,
              color: t.textPrimary,
            ),
          ),
          const SizedBox(height: 4),
          Text(
            '输入账号名或已绑定的安全邮箱获取 6 位验证码，重置后云端加密配置保留不变。',
            style: TextStyle(fontSize: 12.5, color: t.textSecondary, height: 1.45),
          ),
          const SizedBox(height: 14),
          _buildAuthField(
            t: t,
            label: '用户名或绑定邮箱',
            hint: '如 yourname 或 name@example.com',
            icon: Icons.mail_outline_rounded,
            controller: identCtrl,
          ),
          const SizedBox(height: 10),
          Row(
            children: [
              Expanded(
                child: _buildAuthField(
                  t: t,
                  label: '6 位邮箱验证码',
                  hint: '输入 6 位数字',
                  icon: Icons.pin_outlined,
                  controller: codeCtrl,
                ),
              ),
              const SizedBox(width: 10),
              Padding(
                padding: const EdgeInsets.only(top: 22),
                child: t.isDesktop
                    ? WinButton(
                        height: 36,
                        label: sending
                            ? '发送中…'
                            : cooldown > 0
                                ? '${cooldown}s 后重发'
                                : '发送验证码',
                        onPressed: (sending || cooldown > 0) ? null : () => sendCode(setModal),
                      )
                    : FilledButton.tonal(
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
          const SizedBox(height: 10),
          _buildAuthField(
            t: t,
            label: '新密码',
            hint: '至少 8 位字符',
            icon: Icons.lock_reset_rounded,
            controller: newPassCtrl,
            obscureText: true,
          ),
          if (infoMsg != null) ...[
            const SizedBox(height: 10),
            Container(
              padding: const EdgeInsets.all(10),
              decoration: BoxDecoration(
                color: t.greenSoft,
                borderRadius: BorderRadius.circular(t.isDesktop ? 6 : 12),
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

    if (t.isDesktop) {
      await showIntelDialog<void>(
        context: context,
        isDesktop: true,
        barrierColor: Colors.black.withValues(alpha: 0.32),
        builder: (ctx) => StatefulBuilder(
          builder: (ctx, setModal) => Dialog(
            backgroundColor: Colors.transparent,
            elevation: 0,
            child: ConstrainedBox(
              constraints: const BoxConstraints(maxWidth: 430),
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
                      child: buildBody(ctx, setModal),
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
                            label: confirming ? '重置中…' : '确认重置密码',
                            onPressed: confirming ? null : () => confirmReset(ctx, setModal),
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
                      buildBody(ctx, setModal),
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
                              onPressed: confirming ? null : () => confirmReset(ctx, setModal),
                              child: Text(confirming ? '重置中…' : '确认重置密码'),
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
    identCtrl.dispose();
    codeCtrl.dispose();
    newPassCtrl.dispose();
  }

  Widget _buildAuthField({
    required IntelDesignTokens t,
    required String label,
    required String hint,
    required IconData icon,
    required TextEditingController controller,
    bool obscureText = false,
    TextInputAction? textInputAction,
    VoidCallback? onEditingComplete,
    ValueChanged<String>? onSubmitted,
    Widget? suffix,
    String? helper,
  }) {
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text(
          label,
          style: TextStyle(
            fontSize: t.isDesktop ? 12 : 12.5,
            fontWeight: t.isDesktop ? t.wMedium : FontWeight.w600,
            color: t.textSecondary,
          ),
        ),
        const SizedBox(height: 6),
        if (t.isDesktop)
          WinTextBox(
            controller: controller,
            placeholder: hint,
            prefixIcon: icon,
            obscureText: obscureText,
            height: 36,
            onSubmitted: onSubmitted,
            suffix: suffix,
          )
        else
          TextField(
            controller: controller,
            obscureText: obscureText,
            textInputAction: textInputAction,
            onEditingComplete: onEditingComplete,
            onSubmitted: onSubmitted,
            style: TextStyle(fontSize: 14, color: t.textPrimary),
            decoration: InputDecoration(
              hintText: hint,
              hintStyle: TextStyle(fontSize: 13, color: t.textTertiary),
              prefixIcon: Icon(icon, size: 18, color: t.textSecondary),
              suffixIcon: suffix,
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
        if (helper != null && helper.isNotEmpty) ...[
          const SizedBox(height: 4),
          Text(helper, style: TextStyle(fontSize: 11.5, color: t.textTertiary)),
        ],
      ],
    );
  }

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final submitLabel = _submitting
        ? '安全认证中…'
        : switch (_mode) {
            AuthMode.register => '创建加密账号并登录',
            AuthMode.legacyToken => '使用 Token 直连',
            AuthMode.login => '加密登录并同步配置',
          };

    return Scaffold(
      backgroundColor: t.micaBg,
      body: SafeArea(
        child: Center(
          child: SingleChildScrollView(
            padding: EdgeInsets.all(t.isDesktop ? 24 : 20),
            child: ConstrainedBox(
              constraints: const BoxConstraints(maxWidth: 440),
              child: Container(
                padding: EdgeInsets.fromLTRB(t.isDesktop ? 26 : 22, 26, t.isDesktop ? 26 : 22, 22),
                decoration: BoxDecoration(
                  color: t.cardBg,
                  borderRadius: BorderRadius.circular(t.isDesktop ? 8 : 24),
                  border: Border.all(color: t.borderSubtle),
                ),
                child: Column(
                  mainAxisSize: MainAxisSize.min,
                  crossAxisAlignment: CrossAxisAlignment.stretch,
                  children: [
                    Row(
                      children: [
                        ClipRRect(
                          borderRadius: BorderRadius.circular(t.isDesktop ? 10 : 14),
                          child: Image.asset(
                            'assets/app_icon_squircle.png',
                            width: 46,
                            height: 46,
                            filterQuality: FilterQuality.high,
                          ),
                        ),
                        const SizedBox(width: 14),
                        Expanded(
                          child: Column(
                            crossAxisAlignment: CrossAxisAlignment.start,
                            children: [
                              Text(
                                'informationHub',
                                style: TextStyle(
                                  fontSize: 20,
                                  fontWeight: t.isDesktop ? t.wSemiBold : FontWeight.w800,
                                  fontVariations: t.varSemiBold,
                                  color: t.textPrimary,
                                ),
                              ),
                              const SizedBox(height: 2),
                              Text(
                                '账号加密认证 · 跨设备配置云端绑定',
                                style: TextStyle(fontSize: 12.5, color: t.textSecondary),
                              ),
                            ],
                          ),
                        ),
                      ],
                    ),
                    const SizedBox(height: 20),
                    if (t.isDesktop)
                      WinSegmentedBar<AuthMode>(
                        value: _mode == AuthMode.register ? AuthMode.register : AuthMode.login,
                        options: const [
                          (value: AuthMode.login, label: '账号登录'),
                          (value: AuthMode.register, label: '创建账号'),
                        ],
                        onChanged: (m) => setState(() {
                          _mode = m;
                          _errorMsg = null;
                        }),
                      )
                    else
                      SegmentedButton<AuthMode>(
                        segments: const [
                          ButtonSegment(value: AuthMode.login, label: Text('账号登录')),
                          ButtonSegment(value: AuthMode.register, label: Text('创建账号')),
                        ],
                        selected: {_mode == AuthMode.register ? AuthMode.register : AuthMode.login},
                        onSelectionChanged: (s) => setState(() {
                          _mode = s.first;
                          _errorMsg = null;
                        }),
                      ),
                    const SizedBox(height: 16),
                    _buildAuthField(
                      t: t,
                      label: '服务端地址',
                      hint: 'https://your-domain.example.com',
                      icon: Icons.dns_outlined,
                      controller: _serverCtrl,
                      onEditingComplete: _probeServerStatus,
                      suffix: IconButton(
                        tooltip: '检测服务端状态',
                        visualDensity: VisualDensity.compact,
                        icon: Icon(
                          _probed ? Icons.verified_rounded : Icons.sync_rounded,
                          size: 17,
                          color: _probed ? t.green : t.textSecondary,
                        ),
                        onPressed: _probeServerStatus,
                      ),
                    ),
                    if (_serverHint != null) ...[
                      const SizedBox(height: 6),
                      Text(_serverHint!, style: TextStyle(fontSize: 11.5, color: t.accent)),
                    ],
                    const SizedBox(height: 12),
                    if (_mode == AuthMode.legacyToken) ...[
                      _buildAuthField(
                        t: t,
                        label: '传统 API Bearer Token',
                        hint: 'INTEL_API_TOKEN',
                        icon: Icons.vpn_key_outlined,
                        controller: _legacyTokenCtrl,
                        obscureText: true,
                        onSubmitted: (_) => _submit(),
                      ),
                    ] else ...[
                      _buildAuthField(
                        t: t,
                        label: _mode == AuthMode.register ? '用户名' : '用户名或邮箱',
                        hint: _mode == AuthMode.register ? '如 admin / 你的昵称' : '输入用户名或已绑定邮箱',
                        icon: Icons.person_outline_rounded,
                        controller: _userCtrl,
                        textInputAction: TextInputAction.next,
                      ),
                      if (_mode == AuthMode.register) ...[
                        const SizedBox(height: 12),
                        _buildAuthField(
                          t: t,
                          label: '安全邮箱',
                          hint: 'name@example.com（用于找回密码）',
                          icon: Icons.mail_outline_rounded,
                          controller: _emailCtrl,
                          textInputAction: TextInputAction.next,
                        ),
                      ],
                      const SizedBox(height: 12),
                      _buildAuthField(
                        t: t,
                        label: '密码',
                        hint: '至少 8 位字符',
                        icon: Icons.lock_outline_rounded,
                        controller: _passCtrl,
                        obscureText: _obscurePass,
                        textInputAction: _mode == AuthMode.register ? TextInputAction.next : TextInputAction.done,
                        onSubmitted: _mode == AuthMode.login ? (_) => _submit() : null,
                        suffix: IconButton(
                          visualDensity: VisualDensity.compact,
                          icon: Icon(
                            _obscurePass ? Icons.visibility_outlined : Icons.visibility_off_outlined,
                            size: 17,
                            color: t.textSecondary,
                          ),
                          onPressed: () => setState(() => _obscurePass = !_obscurePass),
                        ),
                      ),
                      if (_mode == AuthMode.login) ...[
                        const SizedBox(height: 6),
                        Align(
                          alignment: Alignment.centerRight,
                          child: t.isDesktop
                              ? WinButton(
                                  variant: WinButtonVariant.subtle,
                                  height: 26,
                                  label: '忘记密码？通过邮箱重置',
                                  onPressed: _submitting ? null : _openPasswordResetModal,
                                )
                              : TextButton(
                                  onPressed: _submitting ? null : _openPasswordResetModal,
                                  style: TextButton.styleFrom(
                                    visualDensity: VisualDensity.compact,
                                    padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 2),
                                  ),
                                  child: Text(
                                    '忘记密码？通过邮箱重置',
                                    style: TextStyle(fontSize: 12.5, color: t.accent, fontWeight: FontWeight.w600),
                                  ),
                                ),
                        ),
                      ],
                      if (_mode == AuthMode.register) ...[
                        const SizedBox(height: 12),
                        _buildAuthField(
                          t: t,
                          label: '服务器初始化密钥',
                          hint: 'INTEL_API_TOKEN',
                          icon: Icons.shield_outlined,
                          controller: _setupKeyCtrl,
                          obscureText: true,
                          helper: '仅首次建号校验一次，之后所有设备只需账号密码登录',
                          onSubmitted: (_) => _submit(),
                        ),
                      ],
                    ],
                    if (_successMsg != null) ...[
                      const SizedBox(height: 12),
                      Container(
                        padding: const EdgeInsets.all(10),
                        decoration: BoxDecoration(
                          color: t.greenSoft,
                          borderRadius: BorderRadius.circular(t.isDesktop ? 6 : 12),
                          border: Border.all(color: t.green.withValues(alpha: 0.3)),
                        ),
                        child: Text(_successMsg!, style: TextStyle(color: t.green, fontSize: 12.5)),
                      ),
                    ],
                    if (_errorMsg != null) ...[
                      const SizedBox(height: 12),
                      Container(
                        padding: const EdgeInsets.all(10),
                        decoration: BoxDecoration(
                          color: t.danger.withValues(alpha: 0.1),
                          borderRadius: BorderRadius.circular(t.isDesktop ? 6 : 12),
                          border: Border.all(color: t.danger.withValues(alpha: 0.35)),
                        ),
                        child: Text(_errorMsg!, style: TextStyle(color: t.danger, fontSize: 12.5)),
                      ),
                    ],
                    const SizedBox(height: 18),
                    if (t.isDesktop)
                      WinButton(
                        variant: WinButtonVariant.accent,
                        height: 38,
                        expand: true,
                        icon: _submitting
                            ? null
                            : (_mode == AuthMode.register
                                ? Icons.person_add_alt_1_rounded
                                : Icons.login_rounded),
                        label: submitLabel,
                        onPressed: _submitting ? null : _submit,
                      )
                    else
                      FilledButton.icon(
                        onPressed: _submitting ? null : _submit,
                        style: FilledButton.styleFrom(padding: const EdgeInsets.symmetric(vertical: 13)),
                        icon: _submitting
                            ? const SizedBox(
                                width: 16,
                                height: 16,
                                child: CircularProgressIndicator(strokeWidth: 2, color: Colors.white),
                              )
                            : Icon(
                                _mode == AuthMode.register
                                    ? Icons.person_add_alt_1_rounded
                                    : Icons.login_rounded,
                                size: 18,
                              ),
                        label: Text(submitLabel),
                      ),
                    const SizedBox(height: 12),
                    Container(
                      padding: const EdgeInsets.all(10),
                      decoration: BoxDecoration(
                        color: t.surfaceInfoBar,
                        borderRadius: BorderRadius.circular(t.isDesktop ? 6 : 12),
                        border: Border.all(color: t.infoBarBorder),
                      ),
                      child: Row(
                        children: [
                          Icon(Icons.verified_user_outlined, size: 15, color: t.accent),
                          const SizedBox(width: 8),
                          Expanded(
                            child: Text(
                              '密码经 PBKDF2-SHA256 哈希；云端个人配置采用 AES-256-GCM 加密存储；本机凭据由 '
                              '${Platform.isAndroid ? "Android Keystore" : "Windows DPAPI"} 硬件级保护。',
                              style: TextStyle(fontSize: 11.5, height: 1.45, color: t.textSecondary),
                            ),
                          ),
                        ],
                      ),
                    ),
                    const SizedBox(height: 8),
                    Align(
                      alignment: Alignment.center,
                      child: t.isDesktop
                          ? WinButton(
                              variant: WinButtonVariant.subtle,
                              height: 28,
                              label: _mode == AuthMode.legacyToken
                                  ? '返回账号密码登录'
                                  : '兼容模式：使用旧版 API Token 直连',
                              onPressed: () => setState(() {
                                _mode = _mode == AuthMode.legacyToken ? AuthMode.login : AuthMode.legacyToken;
                                _errorMsg = null;
                              }),
                            )
                          : TextButton(
                              onPressed: () => setState(() {
                                _mode = _mode == AuthMode.legacyToken ? AuthMode.login : AuthMode.legacyToken;
                                _errorMsg = null;
                              }),
                              child: Text(
                                _mode == AuthMode.legacyToken
                                    ? '返回账号密码登录'
                                    : '兼容模式：使用旧版 API Token 直连',
                                style: TextStyle(fontSize: 12.5, color: t.textSecondary),
                              ),
                            ),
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
}
