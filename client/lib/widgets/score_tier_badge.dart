import 'package:flutter/material.dart';
import 'package:intl/intl.dart';

import '../design/design_tokens.dart';

/// 3-tier semantic score badge strictly aligned with WinUI 3 & Material 3 specs:
/// - >= 8: Amber solid badge (high-impact breaking)
/// - 6..7: Soft blue accent container
/// - <= 5: Neutral gray container
class ScoreTierBadge extends StatelessWidget {
  const ScoreTierBadge({
    super.key,
    required this.score,
    this.compact = false,
  });

  final int score;
  final bool compact;

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final Color bg;
    final Color fg;
    if (score >= 8) {
      bg = t.scoreHighBg;
      fg = t.scoreHighFg;
    } else if (score >= 6) {
      bg = t.scoreMidBg;
      fg = t.scoreMidFg;
    } else {
      bg = t.scoreLowBg;
      fg = t.scoreLowFg;
    }

    return Container(
      padding: EdgeInsets.symmetric(
        horizontal: compact ? 6 : 7,
        vertical: compact ? 1.5 : 2.5,
      ),
      decoration: BoxDecoration(
        color: bg,
        borderRadius: BorderRadius.circular(t.isDesktop ? 4 : 999),
        border: score >= 8 && t.isDesktop
            ? Border.all(color: t.scoreHighBorder, width: 1)
            : null,
      ),
      child: Text(
        '$score/10',
        style: TextStyle(
          color: fg,
          fontSize: compact ? 11 : 11.5,
          fontWeight: FontWeight.w700,
          height: 1.15,
          fontFeatures: const [FontFeature.tabularFigures()],
        ),
      ),
    );
  }
}

class CategoryTagChip extends StatelessWidget {
  const CategoryTagChip({
    super.key,
    required this.label,
    this.compact = false,
  });

  final String label;
  final bool compact;

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    return Container(
      padding: EdgeInsets.symmetric(
        horizontal: compact ? 6 : 8,
        vertical: compact ? 2 : 3,
      ),
      decoration: BoxDecoration(
        color: t.chipBg,
        borderRadius: BorderRadius.circular(t.isDesktop ? 4 : 999),
        border: t.isDesktop ? Border.all(color: t.borderSubtle, width: 0.8) : null,
      ),
      child: Text(
        label,
        style: TextStyle(
          color: t.textSecondary,
          fontSize: compact ? 11 : 11.5,
          fontWeight: t.isDesktop ? FontWeight.w500 : FontWeight.w600,
          height: 1.15,
        ),
      ),
    );
  }
}

String formatRelativeTime(int unixSec) {
  if (unixSec <= 0) return '--:--';
  final dt = DateTime.fromMillisecondsSinceEpoch(unixSec * 1000);
  final diff = DateTime.now().difference(dt);
  if (diff.inSeconds < 60) return '刚刚';
  if (diff.inMinutes < 60) return '${diff.inMinutes}分钟前';
  if (diff.inHours < 24) return '${diff.inHours}小时前';
  if (diff.inDays < 7) return '${diff.inDays}天前';
  return DateFormat('MM-dd HH:mm').format(dt);
}

String formatExactTime(int unixSec) {
  if (unixSec <= 0) return '';
  final dt = DateTime.fromMillisecondsSinceEpoch(unixSec * 1000);
  return DateFormat('yyyy-MM-dd HH:mm').format(dt);
}

String formatSyncClock(DateTime? dt) {
  if (dt == null) return '等待同步';
  return DateFormat('HH:mm:ss').format(dt);
}
