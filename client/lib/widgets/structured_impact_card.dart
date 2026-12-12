import 'package:flutter/material.dart';

import '../core/markdown_view.dart';
import '../core/models.dart';
import '../design/design_tokens.dart';

/// Structured 3-row "核心影响推演" card (核心事实 / 受影响板块 / 推演逻辑).
/// Automatically falls back to rich Markdown rendering if server impactAnalysis
/// contains structured Markdown headings/tables (e.g., ETF post-close reports).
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
    final isHigh = event.score >= 8;

    return Container(
      width: double.infinity,
      padding: EdgeInsets.all(isDesktop ? 14 : 16),
      decoration: BoxDecoration(
        color: isHigh ? t.amberSoft.withValues(alpha: t.isDesktop ? 0.65 : 0.72) : t.accentSoft,
        borderRadius: BorderRadius.circular(isDesktop ? 8 : 20),
        border: Border.all(
          color: isHigh ? t.amber.withValues(alpha: 0.28) : t.accent.withValues(alpha: 0.22),
          width: 1,
        ),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Icon(
                isHigh ? Icons.bolt_rounded : Icons.insights_rounded,
                size: 16,
                color: isHigh ? t.amber : t.accent,
              ),
              const SizedBox(width: 6),
              Text(
                '核心影响推演',
                style: TextStyle(
                  fontSize: 13,
                  fontWeight: FontWeight.w700,
                  color: isHigh ? t.amber : t.accent,
                  letterSpacing: 0.2,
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
                borderRadius: BorderRadius.circular(isDesktop ? 6 : 12),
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
          width: isDesktop ? 74 : 78,
          child: Text(
            label,
            style: TextStyle(
              fontSize: 12.5,
              fontWeight: FontWeight.w600,
              color: t.textSecondary,
              height: 1.55,
            ),
          ),
        ),
        const SizedBox(width: 8),
        Expanded(
          child: SelectableText(
            value,
            style: TextStyle(
              fontSize: isDesktop ? 13.5 : 14,
              color: t.textPrimary,
              height: 1.58,
            ),
          ),
        ),
      ],
    );
  }
}
