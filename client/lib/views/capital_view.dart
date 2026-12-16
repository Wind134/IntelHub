import 'package:flutter/material.dart';

import '../core/capital_models.dart';
import '../core/fluid_motion.dart';
import '../core/url_safety.dart';
import '../desktop/winui_controls.dart';
import '../design/design_tokens.dart';
import '../state/capital_store.dart';
import '../state/workspace_store.dart';
import 'capital_cn_tab.dart';
import 'capital_hk_tab.dart';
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

  Future<void> _handleSync(String market) async {
    try {
      await widget.capital.triggerSync(market);
      widget.onShowToast(
        switch (market) {
          'cn' => '已触发 A 股 ETF 官方同步任务',
          'hk' => '已触发港股南向/CCASS 官方同步任务',
          'us' => '已触发美股 SEC 13F 同步任务',
          _ => '已触发三地全量官方同步任务',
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
                                  '正在同步 ${activeProg.market.toUpperCase()} · ${activeProg.stage}'
                                  '${activeProg.total > 0 ? ' (${activeProg.current}/${activeProg.total})' : ''}',
                                  maxLines: 1,
                                  overflow: TextOverflow.ellipsis,
                                  style: TextStyle(
                                    fontSize: 12,
                                    fontWeight: t.wSemiBold,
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
            .map((s) => '${s.market.toUpperCase()} ${s.dataAsOf}')
            .take(2)
            .join(' · ')
        : '';

    final syncActionBtn = PopupMenuButton<String>(
      tooltip: '同步三地官方资金数据',
      enabled: !syncing,
      onSelected: _handleSync,
      itemBuilder: (_) => const [
        PopupMenuItem(value: 'cn', child: Text('同步 A 股 ETF (官方份额/申赎)')),
        PopupMenuItem(value: 'hk', child: Text('同步港股南向 + CCASS')),
        PopupMenuItem(value: 'us', child: Text('同步美股 SEC 13F')),
        PopupMenuDivider(),
        PopupMenuItem(value: 'all', child: Text('三地全量官方同步')),
      ],
      child: widget.isDesktop
          ? Container(
              height: 28,
              padding: const EdgeInsets.symmetric(horizontal: 10),
              decoration: BoxDecoration(
                color: t.cardBg,
                borderRadius: BorderRadius.circular(6),
                border: Border.all(color: t.borderSubtle),
              ),
              child: Row(
                mainAxisSize: MainAxisSize.min,
                children: [
                  Icon(
                    syncing ? Icons.hourglass_top_rounded : Icons.cloud_sync_outlined,
                    size: 14,
                    color: syncing ? t.accent : t.textSecondary,
                  ),
                  const SizedBox(width: 6),
                  Text(
                    syncing ? '同步中' : '同步',
                    style: TextStyle(
                      fontSize: 12,
                      fontWeight: t.wMedium,
                      color: syncing ? t.textFaint : t.textPrimary,
                    ),
                  ),
                  const SizedBox(width: 3),
                  Icon(Icons.keyboard_arrow_down_rounded, size: 15, color: t.textFaint),
                ],
              ),
            )
          : Container(
              height: 32,
              padding: const EdgeInsets.symmetric(horizontal: 10),
              decoration: BoxDecoration(
                color: t.cardBg,
                borderRadius: BorderRadius.circular(999),
                border: Border.all(color: t.borderSubtle),
              ),
              child: Row(
                mainAxisSize: MainAxisSize.min,
                children: [
                  Icon(
                    syncing ? Icons.hourglass_top_rounded : Icons.cloud_sync_outlined,
                    size: 14,
                    color: syncing ? t.accent : t.textSecondary,
                  ),
                  const SizedBox(width: 4),
                  Text(
                    syncing ? '同步中' : '同步',
                    style: TextStyle(fontSize: 12, fontWeight: FontWeight.w600, color: t.textPrimary),
                  ),
                ],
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
                  fontWeight: FontWeight.w800,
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
          color: fg ?? t.textSecondary,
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
            child: Row(
              children: [
                for (final opt in sortOptions)
                  Padding(
                    padding: const EdgeInsets.only(right: 6),
                    child: ChoiceChip(
                      label: Text(opt.$2),
                      selected: activeSort == opt.$1,
                      onSelected: (_) => onSortChanged(opt.$1),
                      visualDensity: VisualDensity.compact,
                      labelStyle: TextStyle(
                        fontSize: 11.5,
                        fontWeight: activeSort == opt.$1 ? t.wSemiBold : t.wMedium,
                        color: activeSort == opt.$1 ? t.accent : t.textSecondary,
                      ),
                    ),
                  ),
              ],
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
  return showModalBottomSheet<void>(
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
                        style: TextStyle(fontSize: 16, fontWeight: t.wSemiBold, color: t.textPrimary),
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
