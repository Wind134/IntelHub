import 'package:flutter/material.dart';

import '../design/design_tokens.dart';

/// Returns true when a text input widget currently holds keyboard focus.
bool isEditableTextFocused() {
  final focus = FocusManager.instance.primaryFocus;
  if (focus == null || focus.context == null) return false;
  return focus.context!.widget is EditableText ||
      focus.context!.findAncestorWidgetOfExactType<EditableText>() != null;
}

Future<void> showWinUIShortcutsDialog(BuildContext context) async {
  final t = context.intelTokens;
  const items = <(String, String)>[
    ('J / ↓', '选择下一条情报（停留 1.2 秒自动标已读）'),
    ('K / ↑', '选择上一条情报'),
    ('1 – 6', '快速切换顶部分类标签（全部 / 金融 / AI / 大厂 / 全球 / ≥8分）'),
    ('Space', '展开或收起当前详情正文摘要'),
    ('B', '收藏 / 取消收藏当前情报（支持右下角撤销）'),
    ('O', '打开原文预览弹窗 / 浏览器直达'),
    ('/', '呼出底部 AI 追问抽屉并聚焦输入框'),
    ('R', '立即刷新当前情报流'),
    ('?', '打开或关闭快捷键说明'),
    ('Esc', '分层退回：浮层 → AI 抽屉 → 实体时间线下钻'),
  ];

  await showDialog<void>(
    context: context,
    builder: (ctx) => AlertDialog(
      backgroundColor: t.cardBg,
      shape: RoundedRectangleBorder(
        borderRadius: BorderRadius.circular(8),
        side: BorderSide(color: t.borderSubtle),
      ),
      title: Row(
        children: [
          Icon(Icons.keyboard_rounded, size: 18, color: t.accent),
          const SizedBox(width: 8),
          Text(
            '键盘快捷键',
            style: TextStyle(fontSize: 16, fontWeight: FontWeight.w700, color: t.textPrimary),
          ),
        ],
      ),
      content: SizedBox(
        width: 480,
        child: Column(
          mainAxisSize: MainAxisSize.min,
          children: [
            for (final (keys, desc) in items)
              Padding(
                padding: const EdgeInsets.symmetric(vertical: 5),
                child: Row(
                  children: [
                    Container(
                      width: 82,
                      padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 3),
                      alignment: Alignment.center,
                      decoration: BoxDecoration(
                        color: t.layerBg,
                        borderRadius: BorderRadius.circular(4),
                        border: Border.all(color: t.borderStrong),
                      ),
                      child: Text(
                        keys,
                        style: TextStyle(
                          fontSize: 11.5,
                          fontWeight: FontWeight.w600,
                          color: t.textPrimary,
                          fontFamily: 'Consolas',
                        ),
                      ),
                    ),
                    const SizedBox(width: 12),
                    Expanded(
                      child: Text(
                        desc,
                        style: TextStyle(fontSize: 13, color: t.textSecondary),
                      ),
                    ),
                  ],
                ),
              ),
          ],
        ),
      ),
      actions: [
        FilledButton(
          onPressed: () => Navigator.of(ctx).pop(),
          child: const Text('知道了'),
        ),
      ],
    ),
  );
}
