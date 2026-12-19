import 'package:flutter/material.dart';
import 'package:flutter_markdown_plus/flutter_markdown_plus.dart';

import '../design/design_tokens.dart';
import '../design/motion_physics.dart';
import 'url_safety.dart';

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

/// Theme-aware GFM Markdown renderer (headings, bold, lists, tables, blockquotes, links,
/// proxied rounded images with tap-to-zoom lightbox, selectable) unified for AI threads,
/// Historical RAG reports, Daily Digests, and Full Article Reader.
class IntelMarkdownView extends StatelessWidget {
  final String data;
  final String? baseUrl;
  final bool showImages;

  const IntelMarkdownView({
    super.key,
    required this.data,
    this.baseUrl,
    this.showImages = true,
  });

  String _resolveUrl(Uri uri) {
    final raw = uri.toString().trim();
    if (raw.isEmpty) return '';
    if (raw.startsWith('http://') || raw.startsWith('https://')) {
      return raw;
    }
    final cleanBase = (baseUrl ?? '').trim().replaceAll(RegExp(r'/+$'), '');
    if (cleanBase.isEmpty) return raw;
    if (raw.startsWith('/')) return '$cleanBase$raw';
    return '$cleanBase/$raw';
  }

  bool _isTrustedFirstPartyImage(Uri resolvedUri) {
    final cleanBase = (baseUrl ?? '').trim().replaceAll(RegExp(r'/+$'), '');
    if (cleanBase.isEmpty) return false;
    final baseUri = Uri.tryParse(cleanBase);
    if (baseUri == null || baseUri.host.isEmpty) return false;
    return resolvedUri.scheme.toLowerCase() == baseUri.scheme.toLowerCase() &&
        resolvedUri.host.toLowerCase() == baseUri.host.toLowerCase() &&
        resolvedUri.port == baseUri.port;
  }

  void _openLightbox(BuildContext context, String imageUrl, String? alt) {
    showIntelDialog<void>(
      context: context,
      isDesktop: context.intelTokens.isDesktop,
      barrierColor: Colors.black.withValues(alpha: 0.82),
      builder: (ctx) => Dialog(
        backgroundColor: Colors.transparent,
        insetPadding: const EdgeInsets.all(20),
        elevation: 0,
        child: Stack(
          alignment: Alignment.center,
          children: [
            InteractiveViewer(
              minScale: 0.8,
              maxScale: 4.5,
              child: ClipRRect(
                borderRadius: BorderRadius.circular(8),
                child: Image.network(
                  imageUrl,
                  fit: BoxFit.contain,
                  errorBuilder: (_, __, ___) => const Padding(
                    padding: EdgeInsets.all(24),
                    child: Text('图片加载失败', style: TextStyle(color: Colors.white70)),
                  ),
                ),
              ),
            ),
            Positioned(
              top: 4,
              right: 4,
              child: Material(
                color: Colors.black54,
                shape: const CircleBorder(),
                child: IconButton(
                  tooltip: '关闭预览',
                  icon: const Icon(Icons.close_rounded, color: Colors.white, size: 20),
                  onPressed: () => Navigator.pop(ctx),
                ),
              ),
            ),
            if (alt != null && alt.trim().isNotEmpty)
              Positioned(
                left: 16,
                right: 16,
                bottom: 8,
                child: Center(
                  child: Container(
                    padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 6),
                    decoration: BoxDecoration(
                      color: Colors.black.withValues(alpha: 0.65),
                      borderRadius: BorderRadius.circular(6),
                    ),
                    child: Text(
                      alt.trim(),
                      maxLines: 2,
                      overflow: TextOverflow.ellipsis,
                      style: const TextStyle(fontSize: 12, color: Colors.white),
                    ),
                  ),
                ),
              ),
          ],
        ),
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final t = context.intelTokens;
    final cs = theme.colorScheme;
    final tt = theme.textTheme;
    final isDark = theme.brightness == Brightness.dark;
    final boldWeight = t.wSemiBold;
    final regVar = t.varRegular;
    final boldVar = t.varSemiBold;
    final isMobile = !t.isDesktopWinUI;
    final normalized = normalizeCjkMarkdown(data);

    return MarkdownBody(
      data: normalized,
      selectable: true,
      softLineBreak: true,
      imageBuilder: (uri, title, alt) {
        final resolved = _resolveUrl(uri);
        final parsed = parseSafeExternalUri(resolved);
        if (parsed == null) {
          return const SizedBox.shrink();
        }
        final isFirstParty = _isTrustedFirstPartyImage(parsed);
        return _ArticleEmbeddedImage(
          imageUrl: parsed.toString(),
          alt: alt ?? title,
          showByDefault: showImages && isFirstParty,
          blockedAsThirdParty: showImages && !isFirstParty,
          onTapZoom: () => _openLightbox(context, parsed.toString(), alt ?? title),
        );
      },
      onTapLink: (_, href, __) {
        if (href != null && href.isNotEmpty) {
          safeLaunchExternalUrl(href);
        }
      },
      styleSheet: MarkdownStyleSheet(
        p: tt.bodyMedium?.copyWith(height: isMobile ? 1.62 : 1.68, fontWeight: t.wRegular, fontVariations: regVar),
        pPadding: EdgeInsets.only(bottom: isMobile ? 6 : 8),
        h1: tt.headlineSmall?.copyWith(fontSize: isMobile ? 17 : 18, fontWeight: boldWeight, fontVariations: boldVar),
        h1Padding: EdgeInsets.only(top: isMobile ? 10 : 12, bottom: 5),
        h2: tt.titleLarge?.copyWith(fontSize: isMobile ? 15.5 : 16, fontWeight: boldWeight, fontVariations: boldVar),
        h2Padding: EdgeInsets.only(top: isMobile ? 10 : 12, bottom: isMobile ? 4 : 6),
        h3: tt.titleMedium?.copyWith(fontSize: isMobile ? 14.5 : 15, fontWeight: boldWeight, fontVariations: boldVar),
        h3Padding: EdgeInsets.only(top: isMobile ? 8 : 10, bottom: 4),
        strong: TextStyle(fontWeight: boldWeight, fontVariations: boldVar, color: cs.onSurface),
        em: TextStyle(fontStyle: FontStyle.italic, color: cs.onSurface),
        listBullet: tt.bodyMedium?.copyWith(color: cs.primary, fontWeight: boldWeight),
        listIndent: isMobile ? 14 : 20,
        blockSpacing: isMobile ? 6 : 8,
        a: TextStyle(
          color: cs.primary,
          decoration: TextDecoration.underline,
          decorationColor: cs.primary.withValues(alpha: 0.5),
        ),
        blockquote: tt.bodyMedium?.copyWith(color: cs.onSurface.withValues(alpha: 0.85), height: 1.58),
        blockquotePadding: isMobile
            ? const EdgeInsets.fromLTRB(10, 8, 10, 8)
            : const EdgeInsets.fromLTRB(14, 10, 14, 10),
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
        codeblockPadding: EdgeInsets.all(isMobile ? 10 : 12),
        codeblockDecoration: BoxDecoration(
          color: cs.surfaceContainerLowest,
          borderRadius: BorderRadius.circular(8),
          border: Border.all(color: cs.outline),
        ),
        tableHead: tt.labelLarge?.copyWith(fontWeight: boldWeight),
        tableBody: tt.bodySmall?.copyWith(color: cs.onSurface),
        tableBorder: TableBorder.all(color: cs.outline, width: 0.8, borderRadius: BorderRadius.circular(6)),
        tableCellsPadding: isMobile
            ? const EdgeInsets.symmetric(horizontal: 6, vertical: 6)
            : const EdgeInsets.symmetric(horizontal: 10, vertical: 7),
        tableHeadAlign: TextAlign.left,
      ),
    );
  }
}

class _ArticleEmbeddedImage extends StatefulWidget {
  const _ArticleEmbeddedImage({
    required this.imageUrl,
    required this.showByDefault,
    required this.onTapZoom,
    this.blockedAsThirdParty = false,
    this.alt,
  });

  final String imageUrl;
  final bool showByDefault;
  final bool blockedAsThirdParty;
  final VoidCallback onTapZoom;
  final String? alt;

  @override
  State<_ArticleEmbeddedImage> createState() => _ArticleEmbeddedImageState();
}

class _ArticleEmbeddedImageState extends State<_ArticleEmbeddedImage> {
  late bool _revealed;

  @override
  void initState() {
    super.initState();
    _revealed = widget.showByDefault;
  }

  @override
  void didUpdateWidget(covariant _ArticleEmbeddedImage oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.showByDefault != widget.showByDefault) {
      _revealed = widget.showByDefault;
    }
  }

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final caption = (widget.alt ?? '').trim();

    if (!_revealed) {
      return Padding(
        padding: const EdgeInsets.symmetric(vertical: 6),
        child: MouseRegion(
          cursor: SystemMouseCursors.click,
          child: GestureDetector(
            onTap: () => setState(() => _revealed = true),
            child: Container(
              padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 8),
              decoration: BoxDecoration(
                color: t.surfaceLow,
                borderRadius: BorderRadius.circular(8),
                border: Border.all(color: t.borderSubtle),
              ),
              child: Row(
                mainAxisSize: MainAxisSize.min,
                children: [
                  Icon(Icons.image_outlined, size: 15, color: t.accent),
                  const SizedBox(width: 7),
                  Flexible(
                    child: Text(
                      widget.blockedAsThirdParty
                          ? (caption.isNotEmpty ? '第三方外链图片：$caption（点击加载）' : '第三方外链图片（点击加载）')
                          : (caption.isNotEmpty ? '已省流隐藏配图：$caption（点击加载）' : '已省流隐藏配图（点击加载）'),
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: TextStyle(fontSize: 12, color: t.textSecondary),
                    ),
                  ),
                ],
              ),
            ),
          ),
        ),
      );
    }

    return Padding(
      padding: const EdgeInsets.symmetric(vertical: 8),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          MouseRegion(
            cursor: SystemMouseCursors.click,
            child: GestureDetector(
              onTap: widget.onTapZoom,
              child: ConstrainedBox(
                constraints: const BoxConstraints(maxHeight: 460),
                child: Container(
                  decoration: BoxDecoration(
                    color: t.surfaceLow,
                    borderRadius: BorderRadius.circular(8),
                    border: Border.all(color: t.borderSubtle),
                  ),
                  clipBehavior: Clip.antiAlias,
                  child: Image.network(
                    widget.imageUrl,
                    fit: BoxFit.contain,
                    loadingBuilder: (context, child, progress) {
                      if (progress == null) return child;
                      return Container(
                        height: 150,
                        width: double.infinity,
                        alignment: Alignment.center,
                        child: SizedBox(
                          width: 20,
                          height: 20,
                          child: CircularProgressIndicator(
                            strokeWidth: 2,
                            color: t.accent,
                            value: progress.expectedTotalBytes != null && progress.expectedTotalBytes! > 0
                                ? progress.cumulativeBytesLoaded / progress.expectedTotalBytes!
                                : null,
                          ),
                        ),
                      );
                    },
                    errorBuilder: (_, __, ___) => const SizedBox.shrink(),
                  ),
                ),
              ),
            ),
          ),
          if (caption.isNotEmpty) ...[
            const SizedBox(height: 5),
            Text(
              caption,
              style: TextStyle(fontSize: 11.5, color: t.textTertiary, height: 1.4),
            ),
          ],
        ],
      ),
    );
  }
}
