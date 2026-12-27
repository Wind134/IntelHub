import 'package:flutter/material.dart';

import '../core/models.dart';
import '../design/design_tokens.dart';
import '../design/motion_physics.dart';
import '../widgets/score_tier_badge.dart';

/// Material 3 Expressive Feed Card supporting:
/// - Right swipe (> 66px) -> haptic + bookmark toggle
/// - Left swipe -> reveals dual action drawer (`标已读/未读` + `✨ 问 AI`)
/// - Long press -> quick action sheet
/// - Disables horizontal swipe automatically when `swipeEnabled == false` (category PageView mode)
class M3SwipeEventCard extends StatefulWidget {
  const M3SwipeEventCard({
    super.key,
    required this.event,
    required this.isRead,
    required this.swipeEnabled,
    required this.reducedMotion,
    required this.onTap,
    required this.onLongPress,
    required this.onToggleBookmark,
    required this.onToggleRead,
    required this.onAskAI,
  });

  final IntelEvent event;
  final bool isRead;
  final bool swipeEnabled;
  final bool reducedMotion;
  final VoidCallback onTap;
  final VoidCallback onLongPress;
  final VoidCallback onToggleBookmark;
  final VoidCallback onToggleRead;
  final VoidCallback onAskAI;

  @override
  State<M3SwipeEventCard> createState() => _M3SwipeEventCardState();
}

class _M3SwipeEventCardState extends State<M3SwipeEventCard> with SingleTickerProviderStateMixin {
  static const double _rightThreshold = 66.0;
  static const double _leftOpenWidth = 148.0;

  double _dragX = 0;
  bool _rightArmed = false;
  bool _leftOpen = false;

  void _resetSwipe() {
    setState(() {
      _dragX = 0;
      _rightArmed = false;
      _leftOpen = false;
    });
  }

  void _onDragUpdate(DragUpdateDetails d) {
    if (!widget.swipeEnabled) return;
    final next = (_dragX + d.delta.dx).clamp(-_leftOpenWidth - 16, 108.0);
    final armed = next >= _rightThreshold;
    if (armed && !_rightArmed) {
      IntelHaptics.medium();
    }
    setState(() {
      _dragX = next;
      _rightArmed = armed;
    });
  }

  void _onDragEnd(DragEndDetails d) {
    if (!widget.swipeEnabled) return;
    if (_dragX >= _rightThreshold) {
      widget.onToggleBookmark();
      _resetSwipe();
      return;
    }
    if (_dragX <= -64 || (d.primaryVelocity ?? 0) < -360) {
      IntelHaptics.selection();
      setState(() {
        _dragX = -_leftOpenWidth;
        _leftOpen = true;
        _rightArmed = false;
      });
      return;
    }
    _resetSwipe();
  }

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final ev = widget.event;
    final isHigh = ev.score >= 8;

    final cardContent = Material(
      color: t.cardBg,
      borderRadius: BorderRadius.circular(18),
      elevation: 0,
      child: InkWell(
        borderRadius: BorderRadius.circular(18),
        onTap: () {
          if (_leftOpen) {
            _resetSwipe();
            return;
          }
          widget.onTap();
        },
        onLongPress: () {
          IntelHaptics.medium();
          widget.onLongPress();
        },
        child: Container(
          decoration: BoxDecoration(
            borderRadius: BorderRadius.circular(18),
            border: Border.all(color: t.borderSubtle, width: 1),
          ),
          child: Stack(
            children: [
              if (isHigh)
                Positioned(
                  left: 5,
                  top: 13,
                  bottom: 13,
                  width: 3.5,
                  child: DecoratedBox(
                    decoration: BoxDecoration(
                      color: t.amber,
                      borderRadius: BorderRadius.circular(4),
                    ),
                  ),
                ),
              Padding(
                padding: EdgeInsets.fromLTRB(isHigh ? 18.5 : 15, 13, 14, 13),
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                        Row(
                          children: [
                            if (!widget.isRead) ...[
                              Container(
                                width: 7,
                                height: 7,
                                decoration: BoxDecoration(color: t.accent, shape: BoxShape.circle),
                              ),
                              const SizedBox(width: 6),
                            ],
                            ScoreTierBadge(score: ev.score, compact: true),
                            const SizedBox(width: 6),
                            CategoryTagChip(label: ev.shortCategoryLabel, compact: true),
                            const Spacer(),
                            if (ev.isBookmarked) ...[
                              Icon(Icons.bookmark_rounded, size: 14, color: t.amber),
                              const SizedBox(width: 4),
                            ],
                            Text(
                              formatRelativeTime(ev.publishedAt),
                              style: TextStyle(fontSize: 11.5, color: t.textTertiary),
                            ),
                          ],
                        ),
                        const SizedBox(height: 8),
                        Text(
                          ev.zhTitle,
                          maxLines: 2,
                          overflow: TextOverflow.ellipsis,
                          style: TextStyle(
                            fontSize: 15.5,
                            height: 1.42,
                            fontWeight: widget.isRead ? FontWeight.w500 : FontWeight.w700,
                            color: widget.isRead ? t.readTitle : t.textPrimary,
                          ),
                        ),
                        if (ev.summary.isNotEmpty) ...[
                          const SizedBox(height: 5),
                          Text(
                            ev.summary,
                            maxLines: 2,
                            overflow: TextOverflow.ellipsis,
                            style: TextStyle(fontSize: 13, height: 1.48, color: t.textSecondary),
                          ),
                        ],
                        if (ev.sourceName.isNotEmpty || ev.entities.isNotEmpty) ...[
                          const SizedBox(height: 8),
                          Row(
                            children: [
                              if (ev.sourceName.isNotEmpty)
                                Flexible(
                                  child: Text(
                                    ev.sourceName,
                                    maxLines: 1,
                                    overflow: TextOverflow.ellipsis,
                                    style: TextStyle(
                                      fontSize: 11.5,
                                      fontWeight: ev.isFirsthand ? FontWeight.w600 : FontWeight.w400,
                                      color: ev.isFirsthand ? t.accent : t.textTertiary,
                                    ),
                                  ),
                                ),
                              if (ev.entities.isNotEmpty) ...[
                                if (ev.sourceName.isNotEmpty)
                                  Text(' · ', style: TextStyle(fontSize: 11.5, color: t.textTertiary)),
                                Flexible(
                                  child: Text(
                                    ev.entities.take(3).join(' · '),
                                    maxLines: 1,
                                    overflow: TextOverflow.ellipsis,
                                    style: TextStyle(
                                      fontSize: 11.5,
                                      fontWeight: FontWeight.w500,
                                      color: t.accent,
                                    ),
                                  ),
                                ),
                              ],
                            ],
                          ),
                        ],
                      ],
                    ),
                  ),
            ],
          ),
        ),
      ),
    );

    if (!widget.swipeEnabled) {
      return RepaintBoundary(child: cardContent);
    }

    final animDuration = MotionPhysics.resolve(
      const Duration(milliseconds: 190),
      reducedMotion: widget.reducedMotion,
    );

    final Widget swipeBody = _dragX == 0
        ? cardContent
        : ClipRRect(
            borderRadius: BorderRadius.circular(18),
            child: Stack(
        children: [
          // Right swipe background (Bookmark)
          if (_dragX > 0)
            Positioned.fill(
              child: Container(
                padding: const EdgeInsets.only(left: 18),
                alignment: Alignment.centerLeft,
                color: _rightArmed ? t.amber : t.amberSoft,
                child: Row(
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    Icon(
                      ev.isBookmarked ? Icons.bookmark_remove_rounded : Icons.bookmark_add_rounded,
                      color: _rightArmed ? Colors.white : t.amber,
                      size: 20,
                    ),
                    const SizedBox(width: 6),
                    Text(
                      ev.isBookmarked ? '取消收藏' : '收藏',
                      style: TextStyle(
                        fontSize: 13,
                        fontWeight: FontWeight.w700,
                        color: _rightArmed ? Colors.white : t.amber,
                      ),
                    ),
                  ],
                ),
              ),
            ),

          // Left swipe background (Read toggle + Ask AI)
          if (_dragX < 0)
            Positioned.fill(
              child: Container(
                color: t.layerBg,
                alignment: Alignment.centerRight,
                child: Row(
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    _SwipeActionTile(
                      width: _leftOpenWidth / 2,
                      color: t.chipBg,
                      fg: t.textPrimary,
                      icon: widget.isRead ? Icons.mark_email_unread_outlined : Icons.done_all_rounded,
                      label: widget.isRead ? '标未读' : '标已读',
                      onTap: () {
                        _resetSwipe();
                        widget.onToggleRead();
                      },
                    ),
                    _SwipeActionTile(
                      width: _leftOpenWidth / 2,
                      color: t.accent,
                      fg: Colors.white,
                      icon: Icons.auto_awesome_rounded,
                      label: '问 AI',
                      onTap: () {
                        _resetSwipe();
                        widget.onAskAI();
                      },
                    ),
                  ],
                ),
              ),
            ),

          // Foreground draggable card
          AnimatedContainer(
            duration: _dragX == 0 || _dragX == -_leftOpenWidth ? animDuration : Duration.zero,
            curve: MotionPhysics.m3Emphasized,
            transform: Matrix4.translationValues(_dragX, 0, 0),
            child: cardContent,
          ),
        ],
      ),
    );

    return RepaintBoundary(
      child: GestureDetector(
        onHorizontalDragUpdate: _onDragUpdate,
        onHorizontalDragEnd: _onDragEnd,
        child: swipeBody,
      ),
    );
  }
}

class _SwipeActionTile extends StatelessWidget {
  const _SwipeActionTile({
    required this.width,
    required this.color,
    required this.fg,
    required this.icon,
    required this.label,
    required this.onTap,
  });

  final double width;
  final Color color;
  final Color fg;
  final IconData icon;
  final String label;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    return Material(
      color: color,
      child: InkWell(
        onTap: onTap,
        child: SizedBox(
          width: width,
          height: double.infinity,
          child: Column(
            mainAxisAlignment: MainAxisAlignment.center,
            children: [
              Icon(icon, size: 19, color: fg),
              const SizedBox(height: 4),
              Text(label, style: TextStyle(fontSize: 12, fontWeight: FontWeight.w600, color: fg)),
            ],
          ),
        ),
      ),
    );
  }
}
