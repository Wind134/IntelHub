import 'package:flutter/material.dart';

import '../core/follow_up_suggestions.dart';
import '../core/markdown_view.dart';
import '../core/models.dart';
import '../design/design_tokens.dart';
import '../state/workspace_store.dart';

/// Shared per-event AI conversation messages list + smart quick prompts.
/// Reused inside WinUI 3 bottom AiDrawer and Android Material 3 draggable AiSheet.
class AiThreadPanel extends StatelessWidget {
  const AiThreadPanel({
    super.key,
    required this.event,
    required this.session,
    required this.strongModel,
    required this.onAskQuickPrompt,
    this.scrollController,
    this.isDesktop = false,
  });

  final IntelEvent event;
  final AiEventSession session;
  final String strongModel;
  final ValueChanged<String> onAskQuickPrompt;
  final ScrollController? scrollController;
  final bool isDesktop;

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final prompts = buildSmartFollowUpPrompts(event).take(3).toList();
    final hasMessages = session.threads.isNotEmpty || session.streamingText.isNotEmpty || session.asking;

    return ListView(
      controller: scrollController,
      padding: EdgeInsets.fromLTRB(isDesktop ? 16 : 16, 10, isDesktop ? 16 : 16, 16),
      children: [
        if (!hasMessages) ...[
          Container(
            padding: EdgeInsets.all(isDesktop ? 12 : 14),
            decoration: BoxDecoration(
              color: t.layerBg,
              borderRadius: BorderRadius.circular(isDesktop ? 8 : 16),
              border: Border.all(color: t.borderSubtle),
            ),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Row(
                  children: [
                    Icon(Icons.auto_awesome_rounded, size: 15, color: t.accent),
                    const SizedBox(width: 6),
                    Text(
                      '针对本事件深度追问',
                      style: TextStyle(fontSize: 13, fontWeight: FontWeight.w700, color: t.textPrimary),
                    ),
                    const Spacer(),
                    Text(
                      strongModel,
                      style: TextStyle(fontSize: 11, color: t.textTertiary),
                    ),
                  ],
                ),
                const SizedBox(height: 6),
                Text(
                  '上下文已绑定 [${event.eventCode}]，切换其他事件时后台仍会继续流式生成并自动保存记录。',
                  style: TextStyle(fontSize: 12.5, height: 1.5, color: t.textSecondary),
                ),
              ],
            ),
          ),
          const SizedBox(height: 12),
          Text(
            '快捷追问',
            style: TextStyle(fontSize: 12, fontWeight: FontWeight.w600, color: t.textSecondary),
          ),
          const SizedBox(height: 8),
          Wrap(
            spacing: 8,
            runSpacing: 8,
            children: [
              for (final p in prompts)
                ActionChip(
                  avatar: Icon(Icons.bolt_rounded, size: 14, color: t.accent),
                  label: Text(
                    p,
                    style: TextStyle(fontSize: 12.5, color: t.textPrimary),
                  ),
                  backgroundColor: t.cardBg,
                  side: BorderSide(color: t.borderSubtle),
                  shape: RoundedRectangleBorder(
                    borderRadius: BorderRadius.circular(isDesktop ? 6 : 999),
                  ),
                  onPressed: session.asking ? null : () => onAskQuickPrompt(p),
                ),
            ],
          ),
        ] else ...[
          for (final msg in session.threads) ...[
            _MessageBubble(msg: msg, isDesktop: isDesktop),
            const SizedBox(height: 10),
          ],
          if (session.asking || session.streamingText.isNotEmpty) ...[
            _StreamingAssistantBubble(
              status: session.status,
              streamingText: session.streamingText,
              asking: session.asking,
              modelLabel: strongModel,
              isDesktop: isDesktop,
            ),
            const SizedBox(height: 10),
          ],
          if (!session.asking && prompts.isNotEmpty) ...[
            const SizedBox(height: 4),
            Wrap(
              spacing: 6,
              runSpacing: 6,
              children: [
                for (final p in prompts)
                  InkWell(
                    borderRadius: BorderRadius.circular(999),
                    onTap: () => onAskQuickPrompt(p),
                    child: Container(
                      padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 5),
                      decoration: BoxDecoration(
                        color: t.chipBg,
                        borderRadius: BorderRadius.circular(isDesktop ? 6 : 999),
                        border: Border.all(color: t.borderSubtle),
                      ),
                      child: Text(
                        p,
                        style: TextStyle(fontSize: 11.5, color: t.textSecondary),
                      ),
                    ),
                  ),
              ],
            ),
          ],
        ],
      ],
    );
  }
}

class _MessageBubble extends StatelessWidget {
  const _MessageBubble({required this.msg, required this.isDesktop});

  final EventThreadMsg msg;
  final bool isDesktop;

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final isUser = msg.role == 'user';

    if (isUser) {
      return Align(
        alignment: Alignment.centerRight,
        child: Container(
          constraints: const BoxConstraints(maxWidth: 520),
          padding: const EdgeInsets.symmetric(horizontal: 13, vertical: 9),
          decoration: BoxDecoration(
            color: t.accent,
            borderRadius: BorderRadius.circular(isDesktop ? 8 : 16),
          ),
          child: SelectableText(
            msg.contentMd,
            style: const TextStyle(fontSize: 13.5, color: Colors.white, height: 1.5),
          ),
        ),
      );
    }

    return Container(
      width: double.infinity,
      padding: EdgeInsets.all(isDesktop ? 13 : 14),
      decoration: BoxDecoration(
        color: t.cardBg,
        borderRadius: BorderRadius.circular(isDesktop ? 8 : 16),
        border: Border.all(color: t.borderSubtle),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Icon(Icons.auto_awesome_rounded, size: 14, color: t.accent),
              const SizedBox(width: 6),
              Text(
                msg.modelUsed.isNotEmpty ? 'AI 研判 · ${msg.modelUsed}' : 'AI 研判',
                style: TextStyle(fontSize: 11.5, fontWeight: FontWeight.w600, color: t.textSecondary),
              ),
            ],
          ),
          const SizedBox(height: 8),
          IntelMarkdownView(data: msg.contentMd),
        ],
      ),
    );
  }
}

class _StreamingAssistantBubble extends StatelessWidget {
  const _StreamingAssistantBubble({
    required this.status,
    required this.streamingText,
    required this.asking,
    required this.modelLabel,
    required this.isDesktop,
  });

  final String status;
  final String streamingText;
  final bool asking;
  final String modelLabel;
  final bool isDesktop;

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    return Container(
      width: double.infinity,
      padding: EdgeInsets.all(isDesktop ? 13 : 14),
      decoration: BoxDecoration(
        color: t.cardBg,
        borderRadius: BorderRadius.circular(isDesktop ? 8 : 16),
        border: Border.all(color: t.accent.withValues(alpha: 0.4)),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              if (asking)
                SizedBox(
                  width: 13,
                  height: 13,
                  child: CircularProgressIndicator(strokeWidth: 2, color: t.accent),
                )
              else
                Icon(Icons.error_outline_rounded, size: 14, color: t.amber),
              const SizedBox(width: 8),
              Expanded(
                child: Text(
                  status.isNotEmpty ? status : 'AI 研判 · $modelLabel',
                  style: TextStyle(fontSize: 12, fontWeight: FontWeight.w600, color: t.accent),
                ),
              ),
            ],
          ),
          if (streamingText.isNotEmpty) ...[
            const SizedBox(height: 8),
            IntelMarkdownView(data: streamingText),
          ],
        ],
      ),
    );
  }
}
