import 'dart:io';

import 'package:flutter/material.dart';

import '../desktop/winui_controls.dart';
import '../design/design_tokens.dart';
import 'api_client.dart';

enum AuthMode { login, register, legacyToken }

class AuthResult {
  final String serverUrl;
  final String sessionToken;
  final String username;
  final bool isLegacy;
  final Map<String, dynamic> preferences;

  const AuthResult({
    required this.serverUrl,
    required this.sessionToken,
    required this.username,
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
  final TextEditingController _passCtrl = TextEditingController();
  final TextEditingController _setupKeyCtrl = TextEditingController();
  final TextEditingController _legacyTokenCtrl = TextEditingController();

  AuthMode _mode = AuthMode.login;
  bool _obscurePass = true;
  bool _submitting = false;
  bool _probed = false;
  String? _errorMsg;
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
    _passCtrl.dispose();
    _setupKeyCtrl.dispose();
    _legacyTokenCtrl.dispose();
    super.dispose();
  }

  Future<void> _probeServerStatus() async {
    final url = _serverCtrl.text.trim();
    if (url.isEmpty) return;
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
    final serverUrl = _serverCtrl.text.trim().replaceAll(RegExp(r'/+$'), '');
    if (serverUrl.isEmpty || (!serverUrl.startsWith('http://') && !serverUrl.startsWith('https://'))) {
      setState(() => _errorMsg = '请先填写正确的服务端地址（以 https:// 开头）');
      return;
    }

    setState(() {
      _submitting = true;
      _errorMsg = null;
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
        final setupKey = _setupKeyCtrl.text.trim();
        if (setupKey.isEmpty) throw const FormatException('创建账号需要提供一次服务器密钥（INTEL_API_TOKEN）');
        res = await widget.api.registerAccount(
          serverUrl: serverUrl,
          username: username,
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
      if (token.isEmpty) throw const HttpException('服务端未返回有效登录凭证');

      widget.onAuthenticated(AuthResult(
        serverUrl: serverUrl,
        sessionToken: token,
        username: uname,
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
                        label: '用户名',
                        hint: '如 admin / 你的昵称',
                        icon: Icons.person_outline_rounded,
                        controller: _userCtrl,
                        textInputAction: TextInputAction.next,
                      ),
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
