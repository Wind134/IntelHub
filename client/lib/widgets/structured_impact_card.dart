import 'package:flutter/material.dart';

import '../core/markdown_view.dart';
import '../core/models.dart';
import '../design/design_tokens.dart';

/// Structured 3-row "核心影响推演" card (核心事实 / 受影响板块 / 推演逻辑).
/// Matches WinUI 3 Fluent InfoBar (`#F0F6FC` calm blue) on desktop and M3 tonal card on mobile.
class StructuredImpactCard extends StatelessWidget {
  const StructuredImpactCard({
    super.key,
    required this.event,
    this.isDesktop = false,
  });

  final IntelEvent event;
  final bool isDesktop;

  bool get _hasRichMarkdown {
    final raw = event.impactAnalysis.trim();
    return raw.startsWith('#') || raw.contains('\n### ') || raw.contains('\n- **') || raw.contains('| ---');
  }

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final structured = event.structuredImpact;
    final useAmber = !isDesktop && event.score >= 8;

    return Container(
      width: double.infinity,
      padding: isDesktop ? const EdgeInsets.symmetric(horizontal: 16, vertical: 13) : const EdgeInsets.all(16),
      decoration: BoxDecoration(
        color: isDesktop ? t.surfaceInfoBar : (useAmber ? t.amberSoft.withValues(alpha: 0.72) : t.accentSoft),
        borderRadius: BorderRadius.circular(isDesktop ? 6 : 20),
        border: Border.all(
          color: isDesktop
              ? t.infoBarBorder
              : (useAmber ? t.amber.withValues(alpha: 0.28) : t.accent.withValues(alpha: 0.22)),
          width: 1,
        ),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Icon(
                useAmber ? Icons.bolt_rounded : Icons.insights_rounded,
                size: 15,
                color: useAmber ? t.amber : t.accent,
              ),
              const SizedBox(width: 7),
              Text(
                '核心影响推演',
                style: TextStyle(
                  fontSize: 13,
                  fontWeight: FontWeight.w600,
                  color: useAmber ? t.amber : t.accent,
                ),
              ),
              const Spacer(),
              if (event.verificationNote.isNotEmpty)
                Container(
                  padding: const EdgeInsets.symmetric(horizontal: 7, vertical: 2),
                  decoration: BoxDecoration(
                    color: t.greenSoft,
                    borderRadius: BorderRadius.circular(999),
                  ),
                  child: Text(
                    event.verificationStatus == 'verified' ? '已二次核验' : '核验跟踪',
                    style: TextStyle(fontSize: 10.5, fontWeight: FontWeight.w600, color: t.green),
                  ),
                ),
            ],
          ),
          const SizedBox(height: 10),
          if (_hasRichMarkdown)
            IntelMarkdownView(data: event.impactAnalysis.trim())
          else ...[
            _ImpactRow(label: '核心事实', value: structured.fact, isDesktop: isDesktop),
            const SizedBox(height: 7),
            _ImpactRow(label: '受影响板块', value: structured.sectors, isDesktop: isDesktop),
            const SizedBox(height: 7),
            _ImpactRow(label: '推演逻辑', value: structured.logic, isDesktop: isDesktop),
          ],
          if (event.verificationNote.isNotEmpty) ...[
            const SizedBox(height: 10),
            Container(
              width: double.infinity,
              padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 8),
              decoration: BoxDecoration(
                color: t.greenSoft.withValues(alpha: 0.75),
                borderRadius: BorderRadius.circular(isDesktop ? 5 : 12),
              ),
              child: Text(
                '核验注记：${event.verificationNote}',
                style: TextStyle(fontSize: 12.5, height: 1.5, color: t.textPrimary),
              ),
            ),
          ],
        ],
      ),
    );
  }
}

class _ImpactRow extends StatelessWidget {
  const _ImpactRow({
    required this.label,
    required this.value,
    required this.isDesktop,
  });

  final String label;
  final String value;
  final bool isDesktop;

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    return Row(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
          SizedBox(
            width: isDesktop ? 72 : 78,
            child: Text(
              label,
              style: TextStyle(
                fontSize: 12.5,
                fontWeight: t.wSemiBold,
                fontVariations: t.varSemiBold,
                color: t.textSecondary,
                height: 1.58,
              ),
            ),
          ),
          const SizedBox(width: 10),
          Expanded(
            child: SelectableText(
              value,
              style: TextStyle(
                fontSize: isDesktop ? 13.5 : 14,
                fontVariations: t.varRegular,
                color: t.textPrimary,
                height: 1.58,
              ),
            ),
          ),
      ],
    );
  }
}
