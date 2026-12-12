import 'dart:io';

import 'package:flutter/material.dart';
import 'package:flutter_markdown_plus/flutter_markdown_plus.dart';
import 'package:url_launcher/url_launcher.dart';

/// Normalizes CJK Markdown bold spans (`**...**`) so CommonMark flanking-delimiter
/// rules never leave raw `**` unrendered when Chinese punctuation touches `**`
/// (e.g. `理解是：**...判断。**原始信息`, `**科创50ETF（588000） **:`), while leaving
/// fenced code blocks and inline code untouched.
String normalizeCjkMarkdown(String raw) {
  if (!raw.contains('**')) return raw;

  final fenceOrCode = RegExp(r'(```[\s\S]*?```|`[^`\n]+`)');
  final sb = StringBuffer();
  var cursor = 0;
  for (final m in fenceOrCode.allMatches(raw)) {
    if (m.start > cursor) {
      sb.write(_fixBoldOutsideCode(raw.substring(cursor, m.start)));
    }
    sb.write(m.group(0));
    cursor = m.end;
  }
  if (cursor < raw.length) {
    sb.write(_fixBoldOutsideCode(raw.substring(cursor)));
  }
  return sb.toString();
}

final RegExp _kBoldSpanRe = RegExp(r'\*\*([^\n*]+?)\*\*');
final RegExp _kPunctRe = RegExp(
  r'''[。，、：；！？“”‘’（）《》【】「」『』—…·.,:;!?()\[\]{}"'/%+\-]''',
);
final RegExp _kWordOrCjkRe = RegExp(r'[\u4E00-\u9FFF\u3400-\u4DBF0-9A-Za-z]');

String _fixBoldOutsideCode(String segment) {
  if (!segment.contains('**')) return segment;
  final out = StringBuffer();
  var last = 0;

  for (final m in _kBoldSpanRe.allMatches(segment)) {
    final innerRaw = m.group(1) ?? '';
    final inner = innerRaw.trim();
    if (inner.isEmpty) {
      out.write(segment.substring(last, m.end));
      last = m.end;
      continue;
    }

    out.write(segment.substring(last, m.start));

    final charBefore = m.start > 0 ? segment[m.start - 1] : '';
    final charAfter = m.end < segment.length ? segment[m.end] : '';
    final firstInner = inner[0];
    final lastInner = inner[inner.length - 1];

    // CommonMark Rule: `word**“...` fails left-flanking; add space before `**`.
    final needLeadingSpace =
        charBefore.isNotEmpty && _kWordOrCjkRe.hasMatch(charBefore) && _kPunctRe.hasMatch(firstInner);
    // CommonMark Rule: `...。**word` fails right-flanking; add space after `**`.
    final needTrailingSpace =
        charAfter.isNotEmpty && _kWordOrCjkRe.hasMatch(charAfter) && _kPunctRe.hasMatch(lastInner);

    if (needLeadingSpace) out.write(' ');
    out.write('**');
    out.write(inner);
    out.write('**');
    if (needTrailingSpace) out.write(' ');

    last = m.end;
  }

  if (last < segment.length) {
    out.write(segment.substring(last));
  }
  return out.toString();
}

/// Theme-aware GFM Markdown renderer (headings, bold, lists, tables, blockquotes, links, selectable)
/// unified for AI follow-up threads, Historical RAG reports, and Daily Digests.
class IntelMarkdownView extends StatelessWidget {
  final String data;

  const IntelMarkdownView({super.key, required this.data});

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final cs = theme.colorScheme;
    final tt = theme.textTheme;
    final isDark = theme.brightness == Brightness.dark;
    final boldWeight = FontWeight.w600;
    final winRegularVar = Platform.isWindows ? const [FontVariation.weight(440)] : null;
    final winBoldVar = Platform.isWindows ? const [FontVariation.weight(660)] : null;
    final normalized = normalizeCjkMarkdown(data);

    return MarkdownBody(
      data: normalized,
      selectable: true,
      softLineBreak: true,
      onTapLink: (_, href, __) {
        if (href != null && href.isNotEmpty) {
          final uri = Uri.tryParse(href);
          if (uri != null) {
            launchUrl(uri, mode: LaunchMode.externalApplication);
          }
        }
      },
      styleSheet: MarkdownStyleSheet(
        p: tt.bodyMedium?.copyWith(height: 1.68, fontVariations: winRegularVar),
        pPadding: const EdgeInsets.only(bottom: 8),
        h1: tt.headlineSmall?.copyWith(fontSize: 18, fontWeight: boldWeight, fontVariations: winBoldVar),
        h1Padding: const EdgeInsets.only(top: 12, bottom: 6),
        h2: tt.titleLarge?.copyWith(fontSize: 16, fontWeight: boldWeight, fontVariations: winBoldVar),
        h2Padding: const EdgeInsets.only(top: 12, bottom: 6),
        h3: tt.titleMedium?.copyWith(fontSize: 15, fontWeight: boldWeight, fontVariations: winBoldVar),
        h3Padding: const EdgeInsets.only(top: 10, bottom: 4),
        strong: TextStyle(fontWeight: boldWeight, fontVariations: winBoldVar, color: cs.onSurface),
        em: TextStyle(fontStyle: FontStyle.italic, color: cs.onSurface),
        listBullet: tt.bodyMedium?.copyWith(color: cs.primary, fontWeight: boldWeight),
        listIndent: 20,
        blockSpacing: 8,
        a: TextStyle(
          color: cs.primary,
          decoration: TextDecoration.underline,
          decorationColor: cs.primary.withValues(alpha: 0.5),
        ),
        blockquote: tt.bodyMedium?.copyWith(color: cs.onSurface.withValues(alpha: 0.85), height: 1.62),
        blockquotePadding: const EdgeInsets.fromLTRB(14, 10, 14, 10),
        blockquoteDecoration: BoxDecoration(
          color: cs.primary.withValues(alpha: isDark ? 0.1 : 0.05),
          borderRadius: const BorderRadius.only(
            topRight: Radius.circular(8),
            bottomRight: Radius.circular(8),
          ),
          border: Border(left: BorderSide(color: cs.primary, width: 3.5)),
        ),
        horizontalRuleDecoration: BoxDecoration(
          border: Border(top: BorderSide(color: cs.outline, width: 1)),
        ),
        code: TextStyle(
          fontFamily: 'Consolas',
          fontSize: 12,
          color: cs.primary,
          backgroundColor: cs.surfaceContainer,
        ),
        codeblockPadding: const EdgeInsets.all(12),
        codeblockDecoration: BoxDecoration(
          color: cs.surfaceContainerLowest,
          borderRadius: BorderRadius.circular(8),
          border: Border.all(color: cs.outline),
        ),
        tableHead: tt.labelLarge?.copyWith(fontWeight: boldWeight),
        tableBody: tt.bodySmall?.copyWith(color: cs.onSurface),
        tableBorder: TableBorder.all(color: cs.outline, width: 0.8, borderRadius: BorderRadius.circular(6)),
        tableCellsPadding: const EdgeInsets.symmetric(horizontal: 10, vertical: 7),
        tableHeadAlign: TextAlign.left,
      ),
    );
  }
}
