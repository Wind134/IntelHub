import 'package:flutter/material.dart';

import '../design/design_tokens.dart';
import 'winui_controls.dart';

/// Returns true when a text input widget currently holds keyboard focus.
bool isEditableTextFocused() {
  final focus = FocusManager.instance.primaryFocus;
  if (focus == null || focus.context == null) return false;
  return focus.context!.widget is EditableText ||
      focus.context!.findAncestorWidgetOfExactType<EditableText>() != null;
}

Future<void> showWinUIShortcutsDialog(BuildContext context) async {
  const items = <(String, String)>[
    ('J / ↓', '切换下一条突发事件（停留 1.2s 自动标已读）'),
    ('K / ↑', '切换上一条突发事件'),
    ('1 – 6', '切换中栏 6 个分类筛选标签'),
    ('Alt+1–6', '切换左侧 6 个一级工作台标签'),
    ('Space', '展开 / 收起「正文摘要」'),
    ('B', '收藏 / 取消收藏当前事件'),
    ('O', '打开原文预览对话框'),
    ('/', '聚焦底部 AI 追问输入框并抬起对话抽屉'),
    ('R', '手动刷新实时流'),
    ('?', '打开键盘快捷键说明'),
    ('Esc', '依次关闭浮层 / 对话框 / AI 抽屉 / 退出实体时间轴'),
  ];

  await showWinContentDialog<void>(
    context: context,
    title: '键盘快捷键',
    maxWidth: 500,
    content: Builder(
      builder: (ctx) {
        final t = ctx.intelTokens;
        return Column(
          mainAxisSize: MainAxisSize.min,
          children: [
            for (final (keys, desc) in items)
              Container(
                padding: const EdgeInsets.symmetric(vertical: 7),
                decoration: BoxDecoration(
                  border: Border(bottom: BorderSide(color: t.borderSubtle)),
                ),
                child: Row(
                  children: [
                    Container(
                      width: 78,
                      padding: const EdgeInsets.symmetric(horizontal: 7, vertical: 3),
                      alignment: Alignment.center,
                      decoration: BoxDecoration(
                        color: t.surfaceSubtle,
                        borderRadius: BorderRadius.circular(4),
                        border: Border.all(color: t.borderControl),
                      ),
                      child: Text(
                        keys,
                        style: TextStyle(
                          fontSize: 11,
                          fontWeight: FontWeight.w500,
                          color: t.textSecondary,
                          fontFamily: 'Consolas',
                        ),
                      ),
                    ),
                    const SizedBox(width: 14),
                    Expanded(
                      child: Text(
                        desc,
                        style: TextStyle(fontSize: 13, color: t.textPrimary),
                      ),
                    ),
                  ],
                ),
              ),
          ],
        );
      },
    ),
    actions: [
      WinButton(
        label: '关闭',
        variant: WinButtonVariant.accent,
        onPressed: () => Navigator.of(context).pop(),
      ),
    ],
  );
}
