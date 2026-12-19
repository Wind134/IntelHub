import 'package:flutter/material.dart';

import '../core/capital_models.dart';
import '../core/fluid_motion.dart';
import '../core/url_safety.dart';
import '../desktop/winui_controls.dart';
import '../design/design_tokens.dart';
import '../design/motion_physics.dart';
import '../mobile/m3_sheets.dart';
import '../state/capital_store.dart';
import '../state/workspace_store.dart';
import 'capital_cn_tab.dart';
import 'capital_crypto_tab.dart';
import 'capital_hk_tab.dart';
import 'capital_quant_tab.dart';
import 'capital_us_tab.dart';
import 'capital_watchlist_tab.dart';
import '../widgets/sliding_category_bar.dart';

/// Unified Native Capital Flow View (WinUI 3 Master-Detail on Desktop, Material 3 Cards + Sheets on Mobile).
class CapitalView extends StatefulWidget {
  const CapitalView({
    super.key,
    required this.store,
    required this.capital,
    required this.isDesktop,
    required this.onShowToast,
  });

  final IntelWorkspaceStore store;
  final CapitalStore capital;
  final bool isDesktop;
  final void Function(String message, {String? actionLabel, VoidCallback? onAction}) onShowToast;

  @override
  State<CapitalView> createState() => _CapitalViewState();
}

class _CapitalViewState extends State<CapitalView> {
  @override
  void initState() {
    super.initState();
    if (!widget.capital.loadedOnce && !widget.capital.loading) {
      WidgetsBinding.instance.addPostFrameCallback((_) => widget.capital.ensureLoaded());
    }
  }

  Future<void> _openSyncPicker() async {
    const options = <({String value, String label, String? badge})>[
      (value: 'cn', label: '同步 A 股 ETF (官方份额/申赎)', badge: 'A股'),
      (value: 'hk', label: '同步港股南向 + CCASS', badge: '港股'),
      (value: 'us', label: '同步美股 SEC 13F', badge: '美股'),
      (value: 'crypto', label: '同步加密资金 (OKX / Hyperliquid / DeFiLlama)', badge: '加密'),
      (value: 'all', label: '三地全量官方同步', badge: '全量'),
    ];
    final cur = widget.capital.activeTab.syncMarketKey;
    final picked = widget.isDesktop
        ? await showWinOptionPickerDialog<String>(
            context: context,
            title: '同步三地官方资金数据',
            subtitle: '从交易所 / 港交所 / SEC 官方通道拉取最新数据',
            currentValue: cur,
            options: options,
          )
        : await showM3OptionPickerSheet<String>(
            context: context,
            title: '同步三地官方资金数据',
            subtitle: '从交易所 / 港交所 / SEC 官方通道拉取最新数据',
            currentValue: cur,
            options: options,
          );
    if (picked != null && mounted) {
      await _handleSync(picked);
    }
  }

  Future<void> _handleSync(String market) async {
    try {
      await widget.capital.triggerSync(market);
      widget.onShowToast(
        switch (market) {
          'cn' => '已触发 A 股 ETF 官方同步任务',
          'hk' => '已触发港股南向/CCASS 官方同步任务',
          'us' => '已触发美股 SEC 13F 同步任务',
          'crypto' => '已触发加密资金全网数据同步任务',
          _ => '已触发全市场资金同步任务',
        },
      );
    } catch (e) {
      widget.onShowToast('触发同步失败：$e');
    }
  }

  @override
  Widget build(BuildContext context) {
    return ListenableBuilder(
      listenable: widget.capital,
      builder: (context, _) {
        final t = context.intelTokens;
        final cap = widget.capital;
        final ov = cap.overview;
        final activeProg = ov?.activeProgress;

        return SafeArea(
          bottom: false,
          child: Container(
            decoration: widget.isDesktop
                ? BoxDecoration(
                    color: t.layerBg,
                    borderRadius: BorderRadius.circular(8),
                    border: Border.all(color: t.borderSubtle),
                  )
                : BoxDecoration(color: t.micaBg),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                _buildHeader(context, t, cap, ov, activeProg),
                if (activeProg != null)
                  Padding(
                    padding: EdgeInsets.fromLTRB(
                      widget.isDesktop ? 16 : 14,
                      0,
                      widget.isDesktop ? 16 : 14,
                      8,
                    ),
                    child: Container(
                      padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 8),
                      decoration: BoxDecoration(
                        color: t.accentSoft,
                        borderRadius: BorderRadius.circular(8),
                        border: Border.all(color: t.infoBarBorder),
                      ),
                      child: Column(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          Row(
                            children: [
                              SizedBox(
                                width: 13,
                                height: 13,
                                child: CircularProgressIndicator(strokeWidth: 2, color: t.accent),
                              ),
                              const SizedBox(width: 8),
                              Expanded(
                                child: Text(
                                  _formatProgressText(activeProg),
                                  maxLines: 1,
                                  overflow: TextOverflow.ellipsis,
                                  style: TextStyle(
                                    fontSize: 12,
                                    fontWeight: t.wSemiBold,
                                    fontVariations: t.varSemiBold,
                                    color: t.accent,
                                  ),
                                ),
                              ),
                              Text(
                                '${activeProg.percent}%',
                                style: TextStyle(fontSize: 12, fontWeight: t.wSemiBold, color: t.accent),
                              ),
                            ],
                          ),
                          const SizedBox(height: 6),
                          ClipRRect(
                            borderRadius: BorderRadius.circular(99),
                            child: LinearProgressIndicator(
                              minHeight: 4,
                              value: activeProg.percent > 0 ? (activeProg.percent / 100.0).clamp(0.0, 1.0) : null,
                              backgroundColor: t.cardBg.withValues(alpha: 0.6),
                              color: t.accent,
                            ),
                          ),
                        ],
                      ),
                    ),
                  ),
                if (cap.error != null)
                  Padding(
                    padding: EdgeInsets.fromLTRB(
                      widget.isDesktop ? 16 : 14,
                      0,
                      widget.isDesktop ? 16 : 14,
                      8,
                    ),
                    child: Container(
                      padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 8),
                      decoration: BoxDecoration(
                        color: t.danger.withValues(alpha: 0.08),
                        borderRadius: BorderRadius.circular(8),
                      ),
                      child: Row(
                        children: [
                          Icon(Icons.error_outline_rounded, size: 16, color: t.danger),
                          const SizedBox(width: 8),
                          Expanded(
                            child: Text(
                              cap.error!,
                              maxLines: 2,
                              overflow: TextOverflow.ellipsis,
                              style: TextStyle(fontSize: 12, color: t.danger),
                            ),
                          ),
                        ],
                      ),
                    ),
                  ),
                Expanded(
                  child: switch (cap.activeTab) {
                    CapitalMarketTab.cn => CapitalCNTab(
                        capital: cap,
                        isDesktop: widget.isDesktop,
                        onShowToast: widget.onShowToast,
                      ),
                    CapitalMarketTab.hk => CapitalHKTab(
                        capital: cap,
                        isDesktop: widget.isDesktop,
                        onShowToast: widget.onShowToast,
                      ),
                    CapitalMarketTab.us => CapitalUSTab(
                        capital: cap,
                        isDesktop: widget.isDesktop,
                        onShowToast: widget.onShowToast,
                      ),
                    CapitalMarketTab.crypto => CapitalCryptoTab(
                        capital: cap,
                        isDesktop: widget.isDesktop,
                        onShowToast: widget.onShowToast,
                      ),
                    CapitalMarketTab.quant => CapitalQuantTab(
                        capital: cap,
                        isDesktop: widget.isDesktop,
                        onShowToast: widget.onShowToast,
                        isIntentNotified: widget.store.hasNotifiedQuantIntent,
                        onMarkIntentNotified: widget.store.markQuantIntentNotified,
                      ),
                    CapitalMarketTab.watchlist => CapitalWatchlistTab(
                        capital: cap,
                        isDesktop: widget.isDesktop,
                        onShowToast: widget.onShowToast,
                      ),
                  },
                ),
              ],
            ),
          ),
        );
      },
    );
  }

  String _formatProgressText(CapitalSyncProgress p) {
    final name = capitalMarketDisplayName(p.market);
    final stage = p.stage.trim();
    final stepPart = p.total > 0 ? ' (${p.current}/${p.total})' : '';
    var etaPart = ' · 预计耗时 ${capitalMarketEtaHint(p.market)}';
    if (p.startedAt > 0) {
      final elapsed = (DateTime.now().millisecondsSinceEpoch ~/ 1000) - p.startedAt;
      if (elapsed >= 2) {
        if (p.percent >= 12 && p.percent < 99) {
          final rem = ((elapsed * (100 - p.percent)) / p.percent).round().clamp(1, 300);
          etaPart = ' · 已耗时 ${elapsed}s / 预计剩余 ~${rem}s';
        } else {
          etaPart = ' · 已耗时 ${elapsed}s（${capitalMarketEtaHint(p.market)}）';
        }
      }
    }
    return '正在更新$name · $stage$stepPart$etaPart';
  }

  Widget _buildHeader(
    BuildContext context,
    IntelDesignTokens t,
    CapitalStore cap,
    CapitalOverview? ov,
    CapitalSyncProgress? activeProg,
  ) {
    final syncing = cap.triggeringSync || activeProg != null;
    final statusBadge = ov != null && ov.statuses.isNotEmpty
        ? ov.statuses
            .where((s) => s.dataAsOf.isNotEmpty)
            .map((s) => '${capitalMarketShortLabel(s.market)} ${s.dataAsOf}')
            .take(3)
            .join(' · ')
        : '';

    final Widget syncActionBtn = widget.isDesktop
        ? WinButton(
            variant: WinButtonVariant.standard,
            height: 28,
            icon: syncing ? Icons.hourglass_top_rounded : Icons.cloud_sync_outlined,
            label: syncing ? '同步中' : '同步',
            tooltip: '同步三地官方资金数据',
            onPressed: syncing ? null : _openSyncPicker,
          )
        : Material(
            color: t.cardBg,
            shape: StadiumBorder(side: BorderSide(color: t.borderSubtle)),
            clipBehavior: Clip.antiAlias,
            child: InkWell(
              onTap: syncing ? null : _openSyncPicker,
              child: Container(
                height: 32,
                padding: const EdgeInsets.symmetric(horizontal: 11),
                child: Row(
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    Icon(
                      syncing ? Icons.hourglass_top_rounded : Icons.cloud_sync_outlined,
                      size: 14,
                      color: syncing ? t.accent : t.textSecondary,
                    ),
                    const SizedBox(width: 5),
                    Text(
                      syncing ? '同步中' : '同步',
                      style: TextStyle(
                        fontSize: 12,
                        fontWeight: t.wSemiBold,
                        fontVariations: t.varSemiBold,
                        color: syncing ? t.textFaint : t.textPrimary,
                      ),
                    ),
                    const SizedBox(width: 2),
                    Icon(Icons.keyboard_arrow_down_rounded, size: 15, color: t.textFaint),
                  ],
                ),
              ),
            ),
          );

    if (widget.isDesktop) {
      return Padding(
        padding: const EdgeInsets.fromLTRB(16, 12, 14, 10),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Row(
              children: [
                Text(
                  '三地资金流向',
                  style: TextStyle(
                    fontSize: 17,
                    fontWeight: t.wSemiBold,
                    fontVariations: t.varSemiBold,
                    color: t.textPrimary,
                  ),
                ),
                const SizedBox(width: 10),
                if (statusBadge.isNotEmpty)
                  Container(
                    padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 3),
                    decoration: BoxDecoration(
                      color: t.chipBg,
                      borderRadius: BorderRadius.circular(99),
                    ),
                    child: Text(
                      statusBadge,
                      style: TextStyle(fontSize: 11.5, color: t.textSecondary),
                    ),
                  ),
                const Spacer(),
                syncActionBtn,
                const SizedBox(width: 6),
                WinButton(
                  variant: WinButtonVariant.subtle,
                  height: 28,
                  icon: Icons.refresh_rounded,
                  tooltip: '刷新资金面板',
                  onPressed: cap.loading ? null : () => cap.refreshActive(includeOverview: true),
                ),
              ],
            ),
            const SizedBox(height: 10),
            SlidingPillTabBar<CapitalMarketTab>(
              values: CapitalMarketTab.values,
              activeValue: cap.activeTab,
              labelOf: (tab) => tab.label,
              reducedMotion: widget.store.reducedMotion,
              isDesktop: true,
              onSelect: (tab) => cap.setTab(tab),
            ),
          ],
        ),
      );
    }

    return Padding(
      padding: const EdgeInsets.fromLTRB(14, 8, 12, 8),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Text(
                '资金看板',
                style: TextStyle(
                  fontSize: 21,
                  fontWeight: t.wSemiBold,
                  fontVariations: t.varSemiBold,
                  color: t.textPrimary,
                  letterSpacing: -0.3,
                ),
              ),
              const Spacer(),
              syncActionBtn,
              const SizedBox(width: 4),
              IconButton(
                tooltip: '刷新',
                icon: Icon(
                  Icons.refresh_rounded,
                  color: cap.loading ? t.accent : t.textPrimary,
                ),
                onPressed: cap.loading ? null : () => cap.refreshActive(includeOverview: true),
              ),
            ],
          ),
          const SizedBox(height: 4),
          SlidingPillTabBar<CapitalMarketTab>(
            values: CapitalMarketTab.values,
            activeValue: cap.activeTab,
            labelOf: (tab) => tab.label,
            reducedMotion: widget.store.reducedMotion,
            isDesktop: false,
            onSelect: (tab) => cap.setTab(tab),
          ),
        ],
      ),
    );
  }
}

// =============================================================================
// Shared Capital UI Building Blocks (Zero Duplication Across 4 Market Tabs)
// =============================================================================

class CapitalKpiTile extends StatelessWidget {
  const CapitalKpiTile({
    super.key,
    required this.label,
    required this.value,
    this.sub,
    this.valueColor,
  });

  final String label;
  final String value;
  final String? sub;
  final Color? valueColor;

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 10),
      decoration: BoxDecoration(
        color: t.cardBg,
        borderRadius: BorderRadius.circular(t.cardRadius),
        border: Border.all(color: t.borderSubtle),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        mainAxisSize: MainAxisSize.min,
        children: [
          Text(
            label,
            maxLines: 1,
            overflow: TextOverflow.ellipsis,
            style: TextStyle(fontSize: 11.5, color: t.textSecondary),
          ),
          const SizedBox(height: 4),
          Text(
            value,
            maxLines: 1,
            overflow: TextOverflow.ellipsis,
            style: TextStyle(
              fontSize: 16,
              fontWeight: t.wSemiBold,
              fontVariations: t.varSemiBold,
              color: valueColor ?? t.textPrimary,
            ),
          ),
          if (sub != null && sub!.isNotEmpty) ...[
            const SizedBox(height: 2),
            Text(
              sub!,
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              style: TextStyle(fontSize: 11, color: t.textTertiary),
            ),
          ],
        ],
      ),
    );
  }
}

class CapitalPanelCard extends StatelessWidget {
  const CapitalPanelCard({
    super.key,
    required this.child,
    this.padding = const EdgeInsets.all(14),
    this.selected = false,
    this.onTap,
  });

  final Widget child;
  final EdgeInsetsGeometry padding;
  final bool selected;
  final VoidCallback? onTap;

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final box = Container(
      padding: padding,
      decoration: BoxDecoration(
        color: selected ? t.selectedBg : t.cardBg,
        borderRadius: BorderRadius.circular(t.cardRadius),
        border: Border.all(
          color: selected ? t.accent.withValues(alpha: 0.45) : t.borderSubtle,
        ),
      ),
      child: child,
    );
    if (onTap == null) return box;
    return InkWell(
      borderRadius: BorderRadius.circular(t.cardRadius),
      onTap: onTap,
      child: box,
    );
  }
}

class CapitalBadge extends StatelessWidget {
  const CapitalBadge({
    super.key,
    required this.text,
    this.bg,
    this.fg,
  });

  final String text;
  final Color? bg;
  final Color? fg;

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 7, vertical: 2),
      decoration: BoxDecoration(
        color: bg ?? t.chipBg,
        borderRadius: BorderRadius.circular(5),
      ),
      child: Text(
        text,
        style: TextStyle(
          fontSize: 11,
          fontWeight: t.wSemiBold,
          fontVariations: t.varSemiBold,
          color: fg ?? t.textSecondary,
        ),
      ),
    );
  }
}

/// Platform-unified segmented toggle matching WinUI 3 Fluent 2 on Desktop and Material 3 on Mobile.
class CapitalSegmentedToggle<T> extends StatelessWidget {
  const CapitalSegmentedToggle({
    super.key,
    required this.options,
    required this.value,
    required this.onChanged,
  });

  final List<(T value, String label)> options;
  final T value;
  final ValueChanged<T> onChanged;

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    return Container(
      height: t.isDesktop ? 28 : 32,
      padding: const EdgeInsets.all(2.5),
      decoration: BoxDecoration(
        color: t.isDesktop ? t.surfaceSubtle : t.chipBg,
        borderRadius: BorderRadius.circular(t.isDesktop ? 6 : 999),
        border: Border.all(color: t.borderSubtle),
      ),
      child: Row(
        mainAxisSize: MainAxisSize.min,
        children: [
          for (final opt in options)
            _SegmentItem(
              label: opt.$2,
              selected: opt.$1 == value,
              isDesktop: t.isDesktop,
              onTap: () => onChanged(opt.$1),
            ),
        ],
      ),
    );
  }
}

class _SegmentItem extends StatefulWidget {
  const _SegmentItem({
    required this.label,
    required this.selected,
    required this.isDesktop,
    required this.onTap,
  });

  final String label;
  final bool selected;
  final bool isDesktop;
  final VoidCallback onTap;

  @override
  State<_SegmentItem> createState() => _SegmentItemState();
}

class _SegmentItemState extends State<_SegmentItem> {
  bool _hovered = false;

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final bg = widget.selected
        ? (widget.isDesktop ? t.cardBg : t.accentSoft)
        : (_hovered && widget.isDesktop ? t.hoverBg : Colors.transparent);

    return MouseRegion(
      cursor: SystemMouseCursors.click,
      onEnter: (_) => setState(() => _hovered = true),
      onExit: (_) => setState(() => _hovered = false),
      child: GestureDetector(
        onTap: () {
          IntelHaptics.selection();
          widget.onTap();
        },
        child: AnimatedContainer(
          duration: MotionPhysics.resolveIn(
            context,
            widget.isDesktop ? MotionPhysics.winuiSelectorSlide : MotionPhysics.m3CategorySlide,
          ),
          curve: widget.isDesktop ? MotionPhysics.fluentStandard : MotionPhysics.m3Emphasized,
          alignment: Alignment.center,
          padding: EdgeInsets.symmetric(horizontal: widget.isDesktop ? 10 : 9),
          decoration: BoxDecoration(
            color: bg,
            borderRadius: BorderRadius.circular(widget.isDesktop ? 4 : 999),
            border: widget.selected
                ? Border.all(color: widget.isDesktop ? t.borderControl : t.accent.withValues(alpha: 0.25))
                : null,
          ),
          child: Text(
            widget.label,
            maxLines: 1,
            style: TextStyle(
              fontSize: 12,
              fontWeight: widget.selected ? t.wSemiBold : t.wMedium,
              fontVariations: widget.selected ? t.varSemiBold : t.varMedium,
              color: widget.selected
                  ? (widget.isDesktop ? t.textPrimary : t.accentOnContainer)
                  : t.textSecondary,
            ),
          ),
        ),
      ),
    );
  }
}

class CapitalFilterToolbar extends StatelessWidget {
  const CapitalFilterToolbar({
    super.key,
    required this.searchHint,
    required this.onSearchChanged,
    required this.sortOptions,
    required this.activeSort,
    required this.onSortChanged,
    this.extraTrailing,
  });

  final String searchHint;
  final ValueChanged<String> onSearchChanged;
  final List<(String key, String label)> sortOptions;
  final String activeSort;
  final ValueChanged<String> onSortChanged;
  final Widget? extraTrailing;

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Row(
          children: [
            Expanded(
              child: TextField(
                onChanged: onSearchChanged,
                style: TextStyle(fontSize: 13, color: t.textPrimary),
                decoration: InputDecoration(
                  hintText: searchHint,
                  hintStyle: TextStyle(fontSize: 12.5, color: t.textTertiary),
                  isDense: true,
                  filled: true,
                  fillColor: t.cardBg,
                  prefixIcon: Icon(Icons.search_rounded, size: 17, color: t.textTertiary),
                  contentPadding: const EdgeInsets.symmetric(vertical: 8, horizontal: 10),
                  border: OutlineInputBorder(
                    borderRadius: BorderRadius.circular(t.isDesktop ? 6 : 999),
                    borderSide: BorderSide(color: t.borderSubtle),
                  ),
                  enabledBorder: OutlineInputBorder(
                    borderRadius: BorderRadius.circular(t.isDesktop ? 6 : 999),
                    borderSide: BorderSide(color: t.borderSubtle),
                  ),
                ),
              ),
            ),
            if (extraTrailing != null) ...[
              const SizedBox(width: 8),
              extraTrailing!,
            ],
          ],
        ),
        if (sortOptions.isNotEmpty) ...[
          const SizedBox(height: 8),
          SingleChildScrollView(
            scrollDirection: Axis.horizontal,
            child: CapitalSegmentedToggle<String>(
              options: sortOptions,
              value: activeSort,
              onChanged: onSortChanged,
            ),
          ),
        ],
      ],
    );
  }
}

class CapitalScrollFrame extends StatelessWidget {
  const CapitalScrollFrame({
    super.key,
    required this.controller,
    required this.child,
  });

  final ScrollController controller;
  final Widget child;

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    if (t.isDesktop) {
      return FluidScrollArea(controller: controller, child: child);
    }
    return child;
  }
}

Future<void> openCapitalSourceLink(
  BuildContext context,
  String url,
  void Function(String message, {String? actionLabel, VoidCallback? onAction}) onShowToast,
) async {
  final ok = await safeLaunchExternalUrl(url);
  if (!ok) {
    onShowToast('无法打开外部公告链接');
  }
}

Future<void> showCapitalDetailBottomSheet({
  required BuildContext context,
  required String title,
  String? subtitle,
  required WidgetBuilder bodyBuilder,
}) {
  final t = context.intelTokens;
  return showIntelBottomSheet<void>(
    context: context,
    isScrollControlled: true,
    useSafeArea: true,
    backgroundColor: t.layerBg,
    shape: RoundedRectangleBorder(
      borderRadius: BorderRadius.vertical(top: Radius.circular(t.sheetRadius)),
    ),
    builder: (ctx) => DraggableScrollableSheet(
      expand: false,
      initialChildSize: 0.78,
      minChildSize: 0.45,
      maxChildSize: 0.94,
      builder: (_, scrollCtrl) => Column(
        children: [
          const SizedBox(height: 8),
          Container(
            width: 38,
            height: 4,
            decoration: BoxDecoration(
              color: t.borderStrong,
              borderRadius: BorderRadius.circular(99),
            ),
          ),
          Padding(
            padding: const EdgeInsets.fromLTRB(16, 12, 12, 8),
            child: Row(
              children: [
                Expanded(
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Text(
                        title,
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: TextStyle(
                          fontSize: 16,
                          fontWeight: t.wSemiBold,
                          fontVariations: t.varSemiBold,
                          color: t.textPrimary,
                        ),
                      ),
                      if (subtitle != null && subtitle.isNotEmpty) ...[
                        const SizedBox(height: 2),
                        Text(subtitle, style: TextStyle(fontSize: 12, color: t.textSecondary)),
                      ],
                    ],
                  ),
                ),
                IconButton(
                  icon: Icon(Icons.close_rounded, color: t.textSecondary),
                  onPressed: () => Navigator.of(ctx).pop(),
                ),
              ],
            ),
          ),
          Divider(height: 1, color: t.borderSubtle),
          Expanded(
            child: SingleChildScrollView(
              controller: scrollCtrl,
              padding: const EdgeInsets.fromLTRB(16, 14, 16, 28),
              child: bodyBuilder(ctx),
            ),
          ),
        ],
      ),
    ),
  );
}
