import 'package:flutter/material.dart';

import '../core/quant_models.dart';
import '../design/design_tokens.dart';
import '../design/motion_physics.dart';
import '../desktop/winui_controls.dart';
import '../views/capital_view.dart';

/// Unified 3-tab broker & exchange connection form (Futu / Crypto / A-share).
class QuantConnectorsDialog extends StatefulWidget {
  const QuantConnectorsDialog({
    super.key,
    required this.isDesktop,
    required this.initialConnectors,
    required this.onSave,
    required this.onTest,
    this.onSyncFutuSubscriptions,
    this.embedded = false,
    this.reducedMotion = false,
  });

  final bool isDesktop;
  final List<QuantConnectorSummary> initialConnectors;
  final Future<QuantConnectorSummary> Function(String broker, Map<String, dynamic> body) onSave;
  final Future<QuantConnectorTestResult> Function(String broker, Map<String, dynamic> body) onTest;
  final Future<Map<String, dynamic>> Function()? onSyncFutuSubscriptions;
  final bool embedded;
  final bool reducedMotion;

  @override
  State<QuantConnectorsDialog> createState() => _QuantConnectorsDialogState();
}

class _QuantConnectorsDialogState extends State<QuantConnectorsDialog> {
  String _activeBroker = 'futu'; // futu | freqtrade | qmt
  final Map<String, bool> _enabled = {};
  final Map<String, TextEditingController> _urlCtrl = {};
  final Map<String, TextEditingController> _tokenCtrl = {};
  final Map<String, TextEditingController> _userCtrl = {};
  final Map<String, TextEditingController> _passCtrl = {};
  final TextEditingController _opendHostCtrl = TextEditingController();
  final TextEditingController _opendPortCtrl = TextEditingController();
  final Map<String, QuantConnectorSummary> _summaries = {};
  final Map<String, QuantConnectorTestResult> _testResults = {};
  bool _busy = false;
  String? _statusMsg;

  @override
  void initState() {
    super.initState();
    for (final b in const ['futu', 'freqtrade', 'qmt']) {
      _enabled[b] = false;
      _urlCtrl[b] = TextEditingController();
      _tokenCtrl[b] = TextEditingController();
      _userCtrl[b] = TextEditingController();
      _passCtrl[b] = TextEditingController();
    }
    _opendHostCtrl.text = '127.0.0.1';
    _opendPortCtrl.text = '11111';
    for (final sum in widget.initialConnectors) {
      _applySummary(sum);
    }
  }

  void _applySummary(QuantConnectorSummary sum) {
    final b = sum.broker.toLowerCase();
    if (!_urlCtrl.containsKey(b)) return;
    _summaries[b] = sum;
    _enabled[b] = sum.enabled;
    _urlCtrl[b]!.text = sum.baseUrl;
    _userCtrl[b]!.text = sum.username;
    if (b == 'futu') {
      _opendHostCtrl.text = sum.opendHost.isNotEmpty ? sum.opendHost : '127.0.0.1';
      _opendPortCtrl.text = (sum.opendPort > 0 ? sum.opendPort : 11111).toString();
    }
  }

  @override
  void didUpdateWidget(covariant QuantConnectorsDialog oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (widget.embedded && oldWidget.initialConnectors != widget.initialConnectors) {
      for (final sum in widget.initialConnectors) {
        final b = sum.broker.toLowerCase();
        if (!_urlCtrl.containsKey(b)) continue;
        if (!_summaries.containsKey(b)) {
          _applySummary(sum);
        } else {
          _summaries[b] = sum;
        }
      }
    }
  }

  @override
  void dispose() {
    for (final c in _urlCtrl.values) {
      c.dispose();
    }
    for (final c in _tokenCtrl.values) {
      c.dispose();
    }
    for (final c in _userCtrl.values) {
      c.dispose();
    }
    for (final c in _passCtrl.values) {
      c.dispose();
    }
    _opendHostCtrl.dispose();
    _opendPortCtrl.dispose();
    super.dispose();
  }

  Map<String, dynamic> _payloadFor(String broker) => {
        'enabled': _enabled[broker] ?? false,
        'base_url': _urlCtrl[broker]!.text.trim(),
        'bearer_token': _tokenCtrl[broker]!.text.trim(),
        'username': _userCtrl[broker]!.text.trim(),
        'password': _passCtrl[broker]!.text.trim(),
        if (broker == 'futu') ...{
          'opend_host': _opendHostCtrl.text.trim(),
          'opend_port': int.tryParse(_opendPortCtrl.text.trim()) ?? 11111,
        },
      };

  String _brokerTitle(String b) => switch (b) {
        'futu' => '富途',
        'freqtrade' => '加密自动交易',
        _ => 'A股行情与交易',
      };

  Future<void> _testActive() async {
    final broker = _activeBroker;
    setState(() {
      _busy = true;
      _statusMsg = null;
    });
    try {
      final res = await widget.onTest(broker, _payloadFor(broker));
      if (!mounted) return;
      setState(() {
        _testResults[broker] = res;
        _statusMsg = res.ok
            ? '连通成功 (${res.latencyMs}ms) · ${res.message}'
            : '连接失败：${res.error.isNotEmpty ? res.error : "请检查服务是否已启动"}';
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _statusMsg = '测试请求异常：$e';
      });
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  Future<void> _syncFutuSubs() async {
    final fn = widget.onSyncFutuSubscriptions;
    if (fn == null) return;
    setState(() {
      _busy = true;
      _statusMsg = null;
    });
    try {
      final res = await fn();
      if (!mounted) return;
      final syms = (res['subscribed'] as List?)?.length ?? 0;
      final used = (res['quota_used'] as num?)?.toInt() ?? 0;
      final max = (res['quota_max'] as num?)?.toInt() ?? 300;
      setState(() {
        _statusMsg = '同步订阅成功：已订阅 $syms 个港美股标的（额度 $used / $max）';
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _statusMsg = '同步订阅失败：$e';
      });
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  Future<void> _saveActive() async {
    final broker = _activeBroker;
    setState(() {
      _busy = true;
      _statusMsg = null;
    });
    try {
      final saved = await widget.onSave(broker, _payloadFor(broker));
      if (!mounted) return;
      _tokenCtrl[broker]!.clear();
      _passCtrl[broker]!.clear();
      setState(() {
        _applySummary(saved);
        _statusMsg = '已加密保存并立即生效：${_brokerTitle(broker)}';
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _statusMsg = '保存失败：$e';
      });
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  TextStyle _regular(BuildContext ctx, {double size = 12.5, Color? color}) {
    final t = ctx.intelTokens;
    return TextStyle(
      fontSize: size,
      fontWeight: t.wRegular,
      fontVariations: t.varRegular,
      color: color ?? t.textSecondary,
    );
  }

  TextStyle _semi(BuildContext ctx, {double size = 13, Color? color}) {
    final t = ctx.intelTokens;
    return TextStyle(
      fontSize: size,
      fontWeight: t.wSemiBold,
      fontVariations: t.varSemiBold,
      color: color ?? t.textPrimary,
    );
  }

  Widget _field(
    BuildContext context, {
    required String label,
    required TextEditingController controller,
    String? hint,
    bool obscure = false,
    TextInputType? keyboardType,
  }) {
    final t = context.intelTokens;
    if (widget.isDesktop) {
      return Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(label, style: _regular(context, size: 11.5)),
          const SizedBox(height: 4),
          WinTextBox(
            controller: controller,
            height: 32,
            obscureText: obscure,
            placeholder: hint ?? label,
          ),
        ],
      );
    }
    return TextField(
      controller: controller,
      obscureText: obscure,
      keyboardType: keyboardType,
      decoration: InputDecoration(
        isDense: true,
        labelText: label,
        hintText: hint,
        border: OutlineInputBorder(borderRadius: BorderRadius.circular(12)),
      ),
      style: _regular(context, color: t.textPrimary),
    );
  }

  Widget _buildBrokerForm(BuildContext context, String b) {
    final t = context.intelTokens;
    final sum = _summaries[b];
    final tr = _testResults[b];
    final isEnabled = _enabled[b] ?? false;

    final hintUrl = switch (b) {
      'futu' => 'http://127.0.0.1:18820',
      'freqtrade' => 'http://127.0.0.1:8080',
      _ => 'http://127.0.0.1:18821',
    };
    final desc = switch (b) {
      'futu' => '连接富途客户端以获取港股/美股实时行情并执行模拟盘下单（账号验证在富途端完成，服务器不保存交易密码）。',
      'freqtrade' => '连接加密货币自动交易服务（默认仅使用模拟资金，保存后立即生效）。',
      _ => '连接 A 股行情采集或券商交易服务（未启用时默认仅使用本地模拟账户）。',
    };
    final rawEnv = (sum?.trdEnv ?? '').toUpperCase();
    final isRealEnv = rawEnv == 'REAL' || rawEnv == 'LIVE';
    final envLabel = isRealEnv ? '模式：实盘' : '模式：模拟盘';
    final online = tr?.ok ?? sum?.online ?? false;

    return Column(
      key: ValueKey('conn_form_$b'),
      mainAxisSize: MainAxisSize.min,
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Wrap(
          spacing: 8,
          runSpacing: 6,
          crossAxisAlignment: WrapCrossAlignment.center,
          children: [
            CapitalBadge(
              text: online ? '已连接' : '未连接',
              bg: (online ? t.green : t.textTertiary).withValues(alpha: 0.14),
              fg: online ? t.green : t.textSecondary,
            ),
            CapitalBadge(
              text: envLabel,
              bg: (isRealEnv ? t.amber : t.accent).withValues(alpha: 0.12),
              fg: isRealEnv ? t.amber : t.accent,
            ),
            Row(
              mainAxisSize: MainAxisSize.min,
              children: [
                Text('启用连接', style: _regular(context, size: 12)),
                const SizedBox(width: 6),
                if (widget.isDesktop)
                  IgnorePointer(
                    ignoring: _busy,
                    child: Opacity(
                      opacity: _busy ? 0.5 : 1.0,
                      child: WinToggleSwitch(
                        value: isEnabled,
                        reducedMotion: widget.reducedMotion,
                        onChanged: (v) => setState(() => _enabled[b] = v),
                      ),
                    ),
                  )
                else
                  Switch.adaptive(
                    value: isEnabled,
                    onChanged: _busy
                        ? null
                        : (v) {
                            IntelHaptics.selection();
                            setState(() => _enabled[b] = v);
                          },
                  ),
              ],
            ),
          ],
        ),
        const SizedBox(height: 6),
        Text(desc, style: _regular(context, size: 12, color: t.textSecondary)),
        if (b == 'futu') ...[
          const SizedBox(height: 8),
          Container(
            width: double.infinity,
            padding: const EdgeInsets.all(10),
            decoration: BoxDecoration(
              color: t.accentSoft,
              borderRadius: BorderRadius.circular(8),
              border: Border.all(color: t.accent.withValues(alpha: 0.25)),
            ),
            child: Text(
              '接入步骤：① 在本机启动并登录富途 OpenD（完成验证码，默认端口 11111）→ ② 启动富途连接服务（默认 127.0.0.1:18820）→ ③ 填写下方地址与密钥后点击「测试连接」。',
              style: _regular(context, size: 11.5, color: t.textPrimary),
            ),
          ),
          const SizedBox(height: 8),
          Builder(builder: (_) {
            final opendOk = tr?.opendConnected ?? sum?.opendConnected ?? false;
            final captcha = tr?.captchaRequired ?? sum?.captchaRequired ?? false;
            final lv1Hk = tr?.lv1Hk ?? sum?.lv1Hk ?? false;
            final lv1Us = tr?.lv1Us ?? sum?.lv1Us ?? false;
            return Wrap(
              spacing: 6,
              runSpacing: 6,
              children: [
                CapitalBadge(
                  text: opendOk ? 'OpenD 网关：已连通' : 'OpenD 网关：未连通',
                  bg: (opendOk ? t.green : t.textTertiary).withValues(alpha: 0.14),
                  fg: opendOk ? t.green : t.textSecondary,
                ),
                CapitalBadge(
                  text: captcha ? '登录验证：需完成验证码' : '登录验证：正常',
                  bg: (captcha ? t.amber : t.green).withValues(alpha: 0.14),
                  fg: captcha ? t.amber : t.green,
                ),
                CapitalBadge(
                  text: lv1Hk ? '港股行情：实时' : '港股行情：备用源',
                  bg: (lv1Hk ? t.green : t.amber).withValues(alpha: 0.14),
                  fg: lv1Hk ? t.green : t.amber,
                ),
                CapitalBadge(
                  text: lv1Us ? '美股行情：实时' : '美股行情：备用源',
                  bg: (lv1Us ? t.green : t.amber).withValues(alpha: 0.14),
                  fg: lv1Us ? t.green : t.amber,
                ),
              ],
            );
          }),
        ],
        const SizedBox(height: 12),
        _field(
          context,
          label: '服务连接地址 (HTTP / HTTPS)',
          controller: _urlCtrl[b]!,
          hint: hintUrl,
        ),
        const SizedBox(height: 10),
        if (b == 'freqtrade') ...[
          _field(context, label: '用户名', controller: _userCtrl[b]!),
          const SizedBox(height: 10),
          _field(
            context,
            label: (sum?.hasPassword == true) ? '密码（留空保持已加密保存）' : '密码',
            controller: _passCtrl[b]!,
            obscure: true,
          ),
        ] else ...[
          _field(
            context,
            label: (sum?.hasToken == true)
                ? '连接密钥（Token，留空保持 ${sum!.tokenMask}）'
                : '连接密钥（Token）',
            controller: _tokenCtrl[b]!,
            obscure: true,
          ),
        ],
        if (b == 'futu') ...[
          const SizedBox(height: 10),
          Row(
            children: [
              Expanded(
                flex: 3,
                child: _field(context, label: 'OpenD 地址', controller: _opendHostCtrl),
              ),
              const SizedBox(width: 8),
              Expanded(
                flex: 2,
                child: _field(
                  context,
                  label: '端口',
                  controller: _opendPortCtrl,
                  keyboardType: TextInputType.number,
                ),
              ),
            ],
          ),
          if ((tr?.quotaMax ?? sum?.quotaMax ?? 0) > 0) ...[
            const SizedBox(height: 10),
            Builder(builder: (_) {
              final used = tr?.quotaUsed ?? sum?.quotaUsed ?? 0;
              final max = tr?.quotaMax ?? sum?.quotaMax ?? 300;
              final pct = (used / max).clamp(0.0, 1.0);
              return Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Text('富途行情订阅额度：$used / $max', style: _regular(context, size: 11.5)),
                  const SizedBox(height: 4),
                  ClipRRect(
                    borderRadius: BorderRadius.circular(4),
                    child: LinearProgressIndicator(
                      value: pct,
                      minHeight: 6,
                      backgroundColor: t.chipBg,
                      valueColor: AlwaysStoppedAnimation<Color>(pct > 0.85 ? t.amber : t.accent),
                    ),
                  ),
                ],
              );
            }),
          ],
        ],
        if (b == 'qmt' && (sum?.lastTickAt ?? 0) > 0) ...[
          const SizedBox(height: 10),
          Text(
            'A 股最近行情更新时间：${DateTime.fromMillisecondsSinceEpoch(sum!.lastTickAt * 1000).toLocal()}',
            style: _regular(context, size: 11.5),
          ),
        ],
      ],
    );
  }

  Widget _buildBody(BuildContext context) {
    final t = context.intelTokens;
    final b = _activeBroker;
    final tr = _testResults[b];
    final sum = _summaries[b];
    final online = tr?.ok ?? sum?.online ?? false;
    final switchDur = MotionPhysics.resolveWithContext(
      context,
      widget.isDesktop ? MotionPhysics.winuiSelectorSlide : MotionPhysics.m3CategorySlide,
      userReducedMotion: widget.reducedMotion,
    );
    final switchCurve = widget.isDesktop ? MotionPhysics.fluentStandard : MotionPhysics.m3Emphasized;

    return Column(
      mainAxisSize: MainAxisSize.min,
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        SingleChildScrollView(
          scrollDirection: Axis.horizontal,
          child: CapitalSegmentedToggle<String>(
            value: b,
            onChanged: (v) {
              if (!widget.isDesktop) IntelHaptics.selection();
              setState(() {
                _activeBroker = v;
                _statusMsg = null;
              });
            },
            options: const [
              ('futu', '富途（港美股）'),
              ('freqtrade', '加密自动交易'),
              ('qmt', 'A股行情与交易'),
            ],
          ),
        ),
        const SizedBox(height: 12),
        AnimatedSwitcher(
          duration: switchDur,
          switchInCurve: switchCurve,
          switchOutCurve: switchCurve,
          child: _buildBrokerForm(context, b),
        ),
        if (_statusMsg != null) ...[
          const SizedBox(height: 10),
          Container(
            width: double.infinity,
            padding: const EdgeInsets.all(9),
            decoration: BoxDecoration(
              color: t.layerBg,
              borderRadius: BorderRadius.circular(8),
              border: Border.all(
                color: (_statusMsg!.contains('成功') || _statusMsg!.contains('已加密保存'))
                    ? t.green.withValues(alpha: 0.45)
                    : t.amber.withValues(alpha: 0.45),
              ),
            ),
            child: Text(_statusMsg!, style: _regular(context, size: 12, color: t.textPrimary)),
          ),
        ],
        const SizedBox(height: 14),
        Wrap(
          spacing: 8,
          runSpacing: 8,
          alignment: WrapAlignment.end,
          children: [
            if (widget.isDesktop) ...[
              if (b == 'futu' && widget.onSyncFutuSubscriptions != null)
                WinButton(
                  variant: WinButtonVariant.standard,
                  label: '同步港美股订阅',
                  onPressed: (_busy || !online) ? null : _syncFutuSubs,
                ),
              WinButton(
                variant: WinButtonVariant.standard,
                label: _busy ? '测试中…' : '测试连接',
                onPressed: _busy ? null : _testActive,
              ),
              WinButton(
                variant: WinButtonVariant.accent,
                label: '保存并立即生效',
                onPressed: _busy ? null : _saveActive,
              ),
            ] else ...[
              if (b == 'futu' && widget.onSyncFutuSubscriptions != null)
                OutlinedButton(
                  onPressed: (_busy || !online) ? null : _syncFutuSubs,
                  child: const Text('同步港美股订阅'),
                ),
              OutlinedButton(
                onPressed: _busy ? null : _testActive,
                child: Text(_busy ? '测试中…' : '测试连接'),
              ),
              FilledButton(
                onPressed: _busy ? null : _saveActive,
                child: const Text('保存并立即生效'),
              ),
            ],
          ],
        ),
      ],
    );
  }

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    if (widget.embedded) {
      return _buildBody(context);
    }
    if (widget.isDesktop) {
      return Dialog(
        backgroundColor: t.layerBg,
        surfaceTintColor: Colors.transparent,
        shape: RoundedRectangleBorder(
          borderRadius: BorderRadius.circular(10),
          side: BorderSide(color: t.borderSubtle),
        ),
        child: ConstrainedBox(
          constraints: const BoxConstraints(maxWidth: 520),
          child: Padding(
            padding: const EdgeInsets.fromLTRB(20, 18, 20, 16),
            child: SingleChildScrollView(
              child: Column(
                mainAxisSize: MainAxisSize.min,
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  Row(
                    children: [
                      Expanded(child: Text('券商与交易所连接', style: _semi(context, size: 16))),
                      WinButton(
                        variant: WinButtonVariant.subtle,
                        label: '关闭',
                        onPressed: () => Navigator.of(context).pop(),
                      ),
                    ],
                  ),
                  const SizedBox(height: 10),
                  _buildBody(context),
                ],
              ),
            ),
          ),
        ),
      );
    }
    return SafeArea(
      child: Padding(
        padding: EdgeInsets.fromLTRB(16, 14, 16, MediaQuery.of(context).viewInsets.bottom + 16),
        child: SingleChildScrollView(
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Center(
                child: Container(
                  width: 36,
                  height: 4,
                  margin: const EdgeInsets.only(bottom: 12),
                  decoration: BoxDecoration(color: t.borderStrong, borderRadius: BorderRadius.circular(999)),
                ),
              ),
              Row(
                children: [
                  Expanded(child: Text('券商与交易所连接', style: _semi(context, size: 16))),
                  IconButton(
                    icon: const Icon(Icons.close_rounded),
                    color: t.textSecondary,
                    onPressed: () => Navigator.of(context).pop(),
                  ),
                ],
              ),
              const SizedBox(height: 6),
              _buildBody(context),
            ],
          ),
        ),
      ),
    );
  }
}
