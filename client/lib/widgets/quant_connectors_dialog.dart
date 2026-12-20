import 'package:flutter/material.dart';

import '../core/quant_models.dart';
import '../design/design_tokens.dart';
import '../desktop/winui_controls.dart';
import '../views/capital_view.dart';

/// Responsive 3-tab connector configuration dialog/sheet for Futu OpenD, Freqtrade, and CN-Edge/QMT.
class QuantConnectorsDialog extends StatefulWidget {
  const QuantConnectorsDialog({
    super.key,
    required this.isDesktop,
    required this.initialConnectors,
    required this.onSave,
    required this.onTest,
    this.onSyncFutuSubscriptions,
    this.embedded = false,
  });

  final bool isDesktop;
  final List<QuantConnectorSummary> initialConnectors;
  final Future<QuantConnectorSummary> Function(String broker, Map<String, dynamic> body) onSave;
  final Future<QuantConnectorTestResult> Function(String broker, Map<String, dynamic> body) onTest;
  final Future<Map<String, dynamic>> Function()? onSyncFutuSubscriptions;
  final bool embedded;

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
          // Keep live server status/telemetry fresh without overwriting unsaved form inputs.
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
            : '连接失败：${res.error.isNotEmpty ? res.error : "未知错误"}';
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
        _statusMsg = '同步订阅成功：已下发 $syms 个港美股标的（额度水位 $used / $max）';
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
        _statusMsg = '已加密保存并热重载 ${broker.toUpperCase()} 通道';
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

  Widget _buildBody(BuildContext context) {
    final t = context.intelTokens;
    final b = _activeBroker;
    final sum = _summaries[b];
    final tr = _testResults[b];
    final isEnabled = _enabled[b] ?? false;

    String hintUrl = switch (b) {
      'futu' => 'http://127.0.0.1:18820',
      'freqtrade' => 'http://127.0.0.1:8080',
      _ => 'http://127.0.0.1:18821',
    };
    String desc = switch (b) {
      'futu' => '港股 / 美股富途 OpenD 侧车通道（默认锁定 SIMULATE；富途账号验证码仍在 OpenD 端完成，服务端不存交易密码）。',
      'freqtrade' => '加密货币 Freqtrade / OKX 执行侧车（默认 Paper 模拟盘，保存后立即热生效）。',
      _ => 'A 股 CN-Edge 采集与可选东方财富 miniQMT 侧车通道（默认仅影子账本运行）。',
    };
    final defaultEnv = b == 'freqtrade' ? 'PAPER' : 'SIMULATE';
    final envLabel = (sum?.trdEnv.isNotEmpty == true) ? sum!.trdEnv : defaultEnv;
    final online = tr?.ok ?? sum?.online ?? false;

    return Column(
      mainAxisSize: MainAxisSize.min,
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        SingleChildScrollView(
          scrollDirection: Axis.horizontal,
          child: CapitalSegmentedToggle<String>(
            value: b,
            onChanged: (v) => setState(() {
              _activeBroker = v;
              _statusMsg = null;
            }),
            options: const [
              ('futu', '富途 OpenD'),
              ('freqtrade', 'Freqtrade 加密'),
              ('qmt', 'A 股 Edge/QMT'),
            ],
          ),
        ),
        const SizedBox(height: 12),
        Wrap(
          spacing: 8,
          runSpacing: 6,
          crossAxisAlignment: WrapCrossAlignment.center,
          children: [
            CapitalBadge(
              text: online ? 'ONLINE 在线' : 'OFFLINE 未连接',
              bg: (online ? t.green : t.textTertiary).withValues(alpha: 0.14),
              fg: online ? t.green : t.textSecondary,
            ),
            CapitalBadge(text: '环境: $envLabel'),
            Row(
              mainAxisSize: MainAxisSize.min,
              children: [
                Text('启用通道', style: _regular(context, size: 12)),
                const SizedBox(width: 4),
                Switch(
                  value: isEnabled,
                  materialTapTargetSize: MaterialTapTargetSize.shrinkWrap,
                  onChanged: _busy ? null : (v) => setState(() => _enabled[b] = v),
                ),
              ],
            ),
          ],
        ),
        const SizedBox(height: 6),
        Text(desc, style: _regular(context, size: 12)),
        if (b == 'futu') ...[
          const SizedBox(height: 8),
          Container(
            width: double.infinity,
            padding: const EdgeInsets.all(9),
            decoration: BoxDecoration(
              color: t.accentSoft,
              borderRadius: BorderRadius.circular(8),
              border: Border.all(color: t.accent.withValues(alpha: 0.25)),
            ),
            child: Text(
              '接入步骤：① 在本机或备机启动并登录 FutuOpenD（完成手机/图形验证码，默认 127.0.0.1:11111）→ ② 启动 deploy/broker-futu 侧车（默认 127.0.0.1:18820）→ ③ 下方填写地址与 Bearer Token 后点击「测试连接」。',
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
                  text: captcha ? '登录验证：需在 OpenD 完成验证码' : '登录验证：正常',
                  bg: (captcha ? t.amber : t.green).withValues(alpha: 0.14),
                  fg: captcha ? t.amber : t.green,
                ),
                CapitalBadge(
                  text: lv1Hk ? '港股行情：已就绪' : '港股行情：降级 Yahoo',
                  bg: (lv1Hk ? t.green : t.amber).withValues(alpha: 0.14),
                  fg: lv1Hk ? t.green : t.amber,
                ),
                CapitalBadge(
                  text: lv1Us ? '美股行情：已就绪' : '美股行情：降级 Yahoo',
                  bg: (lv1Us ? t.green : t.amber).withValues(alpha: 0.14),
                  fg: lv1Us ? t.green : t.amber,
                ),
              ],
            );
          }),
        ],
        const SizedBox(height: 12),
        TextField(
          controller: _urlCtrl[b],
          decoration: InputDecoration(
            isDense: true,
            labelText: '侧车地址 (HTTP / HTTPS)',
            hintText: hintUrl,
            border: const OutlineInputBorder(),
          ),
          style: _regular(context, color: t.textPrimary),
        ),
        const SizedBox(height: 10),
        if (b == 'freqtrade') ...[
          TextField(
            controller: _userCtrl[b],
            decoration: const InputDecoration(
              isDense: true,
              labelText: '用户名',
              border: OutlineInputBorder(),
            ),
            style: _regular(context, color: t.textPrimary),
          ),
          const SizedBox(height: 10),
          TextField(
            controller: _passCtrl[b],
            obscureText: true,
            decoration: InputDecoration(
              isDense: true,
              labelText: (sum?.hasPassword == true) ? '密码（留空保持已加密保存）' : '密码',
              border: const OutlineInputBorder(),
            ),
            style: _regular(context, color: t.textPrimary),
          ),
        ] else ...[
          TextField(
            controller: _tokenCtrl[b],
            obscureText: true,
            decoration: InputDecoration(
              isDense: true,
              labelText: (sum?.hasToken == true)
                  ? 'Bearer Token（留空保持 ${sum!.tokenMask}）'
                  : 'Bearer Token（侧车强制鉴权）',
              border: const OutlineInputBorder(),
            ),
            style: _regular(context, color: t.textPrimary),
          ),
        ],
        if (b == 'futu') ...[
          const SizedBox(height: 10),
          Row(
            children: [
              Expanded(
                flex: 3,
                child: TextField(
                  controller: _opendHostCtrl,
                  decoration: const InputDecoration(
                    isDense: true,
                    labelText: 'OpenD Host',
                    border: OutlineInputBorder(),
                  ),
                  style: _regular(context, color: t.textPrimary),
                ),
              ),
              const SizedBox(width: 8),
              Expanded(
                flex: 2,
                child: TextField(
                  controller: _opendPortCtrl,
                  keyboardType: TextInputType.number,
                  decoration: const InputDecoration(
                    isDense: true,
                    labelText: '端口',
                    border: OutlineInputBorder(),
                  ),
                  style: _regular(context, color: t.textPrimary),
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
                  Text('富途订阅额度水位：$used / $max', style: _regular(context, size: 11.5)),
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
            'A 股最近行情心跳：${DateTime.fromMillisecondsSinceEpoch(sum!.lastTickAt * 1000).toLocal()}',
            style: _regular(context, size: 11.5),
          ),
        ],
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
                label: _busy ? '测活中…' : '测试连接',
                onPressed: _busy ? null : _testActive,
              ),
              WinButton(
                variant: WinButtonVariant.accent,
                label: '保存并热生效',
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
                child: Text(_busy ? '测活中…' : '测试连接'),
              ),
              FilledButton(
                onPressed: _busy ? null : _saveActive,
                child: const Text('保存并热生效'),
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
                      Expanded(child: Text('通道连接与平台配置', style: _semi(context, size: 16))),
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
              Row(
                children: [
                  Expanded(child: Text('通道连接与平台配置', style: _semi(context, size: 16))),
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
