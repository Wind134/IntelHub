import 'package:flutter/material.dart';

import '../design/design_tokens.dart';
import '../design/motion_physics.dart';

enum WinButtonVariant { standard, accent, subtle, danger }

/// Authentic WinUI 3 / Fluent 2 button matching `.win-btn` specs:
/// 32px height, 5px radius, bevel bottom stroke on standard, subtle press scale (0.98).
class WinButton extends StatefulWidget {
  const WinButton({
    super.key,
    required this.onPressed,
    this.label,
    this.icon,
    this.iconColor,
    this.variant = WinButtonVariant.standard,
    this.height = 32,
    this.padding,
    this.active = false,
    this.tooltip,
    this.expand = false,
  });

  final VoidCallback? onPressed;
  final String? label;
  final IconData? icon;
  final Color? iconColor;
  final WinButtonVariant variant;
  final double height;
  final EdgeInsetsGeometry? padding;
  final bool active;
  final String? tooltip;
  final bool expand;

  @override
  State<WinButton> createState() => _WinButtonState();
}

class _WinButtonState extends State<WinButton> {
  bool _hovered = false;
  bool _pressed = false;

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final disabled = widget.onPressed == null;
    final isDark = Theme.of(context).brightness == Brightness.dark;

    Color bg;
    Color fg;
    Border? border;

    switch (widget.variant) {
      case WinButtonVariant.accent:
        bg = disabled
            ? t.accent.withValues(alpha: 0.45)
            : (_pressed
                ? (isDark ? const Color(0xFF3FA0D4) : const Color(0xFF004E8C))
                : (_hovered
                    ? (isDark ? const Color(0xFF47B1E8) : const Color(0xFF005A9E))
                    : t.accent));
        fg = t.onAccent;
        border = Border.all(color: Colors.black.withValues(alpha: 0.08), width: 1);
      case WinButtonVariant.danger:
        bg = _hovered ? t.danger.withValues(alpha: 0.12) : Colors.transparent;
        fg = t.danger;
        border = Border.all(color: t.danger.withValues(alpha: 0.35), width: 1);
      case WinButtonVariant.subtle:
        bg = widget.active
            ? t.accentSoft
            : (_hovered ? t.surfaceSubtleHover : Colors.transparent);
        fg = widget.active ? t.accent : (_hovered ? t.textPrimary : t.textSecondary);
        border = null;
      case WinButtonVariant.standard:
        if (widget.active) {
          bg = t.accentSoft;
          fg = t.accent;
          border = Border.all(color: t.infoBarBorder, width: 1);
        } else {
          bg = _hovered ? t.hoverBg : t.cardBg;
          fg = disabled ? t.textTertiary : t.textPrimary;
          border = Border.all(color: t.borderControl, width: 1);
        }
    }

    final defaultPad = widget.label == null
        ? const EdgeInsets.symmetric(horizontal: 7)
        : const EdgeInsets.symmetric(horizontal: 12);

    Widget btn = MouseRegion(
      cursor: disabled ? SystemMouseCursors.basic : SystemMouseCursors.click,
      onEnter: (_) => setState(() => _hovered = true),
      onExit: (_) => setState(() {
        _hovered = false;
        _pressed = false;
      }),
      child: GestureDetector(
        onTapDown: disabled ? null : (_) => setState(() => _pressed = true),
        onTapUp: disabled ? null : (_) => setState(() => _pressed = false),
        onTapCancel: () => setState(() => _pressed = false),
        onTap: widget.onPressed,
        child: AnimatedContainer(
          duration: const Duration(milliseconds: 80),
          height: widget.height,
          padding: widget.padding ?? defaultPad,
          decoration: BoxDecoration(
            color: bg,
            borderRadius: BorderRadius.circular(5),
            border: border,
          ),
          child: Row(
            mainAxisSize: widget.expand ? MainAxisSize.max : MainAxisSize.min,
            mainAxisAlignment: MainAxisAlignment.center,
            children: [
              if (widget.icon != null)
                Icon(
                  widget.icon,
                  size: widget.label == null ? 15 : 14,
                  color: widget.iconColor ?? fg,
                ),
              if (widget.icon != null && widget.label != null) const SizedBox(width: 6),
              if (widget.label != null)
                Text(
                  widget.label!,
                  style: TextStyle(
                    fontSize: 13,
                    fontWeight: widget.active || widget.variant == WinButtonVariant.accent
                        ? t.wSemiBold
                        : t.wMedium,
                    color: fg,
                    height: 1.15,
                  ),
                ),
            ],
          ),
        ),
      ),
    );

    if (widget.tooltip != null) {
      btn = Tooltip(message: widget.tooltip!, waitDuration: const Duration(milliseconds: 450), child: btn);
    }
    return btn;
  }
}

/// Authentic Windows 11 40x20px ToggleSwitch matching `.win-toggle` verbatim.
class WinToggleSwitch extends StatefulWidget {
  const WinToggleSwitch({
    super.key,
    required this.value,
    required this.onChanged,
    this.reducedMotion = false,
  });

  final bool value;
  final ValueChanged<bool>? onChanged;
  final bool reducedMotion;

  @override
  State<WinToggleSwitch> createState() => _WinToggleSwitchState();
}

class _WinToggleSwitchState extends State<WinToggleSwitch> {
  bool _hovered = false;

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final dur = MotionPhysics.resolve(const Duration(milliseconds: 140), reducedMotion: widget.reducedMotion);
    final on = widget.value;

    return MouseRegion(
      cursor: widget.onChanged == null ? SystemMouseCursors.basic : SystemMouseCursors.click,
      onEnter: (_) => setState(() => _hovered = true),
      onExit: (_) => setState(() => _hovered = false),
      child: GestureDetector(
        onTap: widget.onChanged == null ? null : () => widget.onChanged!(!on),
        child: AnimatedContainer(
          duration: dur,
          width: 40,
          height: 20,
          padding: const EdgeInsets.all(3),
          decoration: BoxDecoration(
            color: on
                ? (_hovered ? t.accent.withValues(alpha: 0.9) : t.accent)
                : (_hovered ? t.surfaceSubtleHover : Colors.transparent),
            borderRadius: BorderRadius.circular(99),
            border: Border.all(
              color: on ? t.accent : t.textSecondary,
              width: 1,
            ),
          ),
          child: AnimatedAlign(
            duration: dur,
            curve: MotionPhysics.fluentStandard,
            alignment: on ? Alignment.centerRight : Alignment.centerLeft,
            child: AnimatedContainer(
              duration: dur,
              width: _hovered ? 13.5 : 12,
              height: _hovered ? 13.5 : 12,
              decoration: BoxDecoration(
                color: on ? t.onAccent : t.textSecondary,
                shape: BoxShape.circle,
              ),
            ),
          ),
        ),
      ),
    );
  }
}

/// Authentic WinUI 3 TextBox (34px height, 5px radius, 2px animated bottom accent focus bar).
class WinTextBox extends StatefulWidget {
  const WinTextBox({
    super.key,
    required this.controller,
    this.focusNode,
    this.placeholder,
    this.onChanged,
    this.onSubmitted,
    this.obscureText = false,
    this.prefixIcon,
    this.suffix,
    this.height = 34,
  });

  final TextEditingController controller;
  final FocusNode? focusNode;
  final String? placeholder;
  final ValueChanged<String>? onChanged;
  final ValueChanged<String>? onSubmitted;
  final bool obscureText;
  final IconData? prefixIcon;
  final Widget? suffix;
  final double height;

  @override
  State<WinTextBox> createState() => _WinTextBoxState();
}

class _WinTextBoxState extends State<WinTextBox> {
  late final FocusNode _internalFocus;
  bool _focused = false;

  FocusNode get _effectiveFocus => widget.focusNode ?? _internalFocus;

  @override
  void initState() {
    super.initState();
    _internalFocus = FocusNode();
    _effectiveFocus.addListener(_onFocus);
    _focused = _effectiveFocus.hasFocus;
  }

  @override
  void dispose() {
    _effectiveFocus.removeListener(_onFocus);
    _internalFocus.dispose();
    super.dispose();
  }

  void _onFocus() {
    if (mounted && _focused != _effectiveFocus.hasFocus) {
      setState(() => _focused = _effectiveFocus.hasFocus);
    }
  }

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final isDark = Theme.of(context).brightness == Brightness.dark;
    final inputBg = isDark ? const Color(0x0EFFFFFF) : Colors.white;

    return Container(
      height: widget.height,
      decoration: BoxDecoration(
        color: inputBg,
        borderRadius: BorderRadius.circular(5),
        border: Border.all(
          color: _focused ? t.accent.withValues(alpha: 0.55) : t.borderControl,
          width: 1,
        ),
      ),
      child: Stack(
        children: [
          Center(
            child: Row(
              children: [
                if (widget.prefixIcon != null) ...[
                  const SizedBox(width: 10),
                  Icon(widget.prefixIcon, size: 15, color: t.textTertiary),
                ],
                Expanded(
                  child: TextField(
                    controller: widget.controller,
                    focusNode: _effectiveFocus,
                    obscureText: widget.obscureText,
                    onChanged: widget.onChanged,
                    onSubmitted: widget.onSubmitted,
                    style: TextStyle(fontSize: 13, color: t.textPrimary, height: 1.2),
                    decoration: InputDecoration(
                      hintText: widget.placeholder,
                      hintStyle: TextStyle(fontSize: 13, color: t.textTertiary),
                      border: InputBorder.none,
                      enabledBorder: InputBorder.none,
                      focusedBorder: InputBorder.none,
                      isDense: true,
                      filled: false,
                      contentPadding: EdgeInsets.symmetric(
                        horizontal: widget.prefixIcon != null ? 8 : 11,
                        vertical: 7,
                      ),
                    ),
                  ),
                ),
                if (widget.suffix != null) widget.suffix!,
              ],
            ),
          ),
          // Signature 2px bottom WinUI accent focus bar
          Positioned(
            left: 0,
            right: 0,
            bottom: 0,
            child: AnimatedContainer(
              duration: const Duration(milliseconds: 150),
              curve: MotionPhysics.fluentStandard,
              height: _focused ? 2 : 0,
              color: t.accent,
            ),
          ),
        ],
      ),
    );
  }
}

/// Sleek 28px Fluent pill button for Entity Chips & AI Quick Prompts.
class WinPillButton extends StatefulWidget {
  const WinPillButton({
    super.key,
    required this.label,
    required this.onTap,
    this.leadingIcon,
    this.selected = false,
  });

  final String label;
  final VoidCallback? onTap;
  final IconData? leadingIcon;
  final bool selected;

  @override
  State<WinPillButton> createState() => _WinPillButtonState();
}

class _WinPillButtonState extends State<WinPillButton> {
  bool _hovered = false;

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final active = widget.selected || _hovered;
    return MouseRegion(
      cursor: widget.onTap == null ? SystemMouseCursors.basic : SystemMouseCursors.click,
      onEnter: (_) => setState(() => _hovered = true),
      onExit: (_) => setState(() => _hovered = false),
      child: GestureDetector(
        onTap: widget.onTap,
        child: AnimatedContainer(
          duration: const Duration(milliseconds: 85),
          height: 28,
          padding: const EdgeInsets.symmetric(horizontal: 11),
          decoration: BoxDecoration(
            color: active ? t.accentSoft : t.surfaceSubtle,
            borderRadius: BorderRadius.circular(99),
            border: Border.all(
              color: active ? t.infoBarBorder : t.borderControl,
              width: 1,
            ),
          ),
          child: Row(
            mainAxisSize: MainAxisSize.min,
            children: [
              if (widget.leadingIcon != null) ...[
                Icon(widget.leadingIcon, size: 13, color: active ? t.accent : t.textSecondary),
                const SizedBox(width: 5),
              ],
              Text(
                widget.label,
                style: TextStyle(
                  fontSize: 12,
                  fontWeight: widget.selected ? t.wSemiBold : t.wMedium,
                  color: active ? t.accent : t.textSecondary,
                ),
              ),
            ],
          ),
        ),
      ),
    );
  }
}

/// Compact WinUI 3 ComboBox dropdown matching Fluent 2 visual geometry.
class WinComboBox<T> extends StatefulWidget {
  const WinComboBox({
    super.key,
    required this.value,
    required this.items,
    required this.onChanged,
    this.width,
  });

  final T value;
  final List<({T value, String label})> items;
  final ValueChanged<T> onChanged;
  final double? width;

  @override
  State<WinComboBox<T>> createState() => _WinComboBoxState<T>();
}

class _WinComboBoxState<T> extends State<WinComboBox<T>> {
  bool _hovered = false;

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final currentLabel = widget.items.where((e) => e.value == widget.value).firstOrNull?.label ?? '';

    return PopupMenuButton<T>(
      initialValue: widget.value,
      onSelected: widget.onChanged,
      offset: const Offset(0, 36),
      constraints: const BoxConstraints(maxHeight: 340),
      color: t.cardBg,
      elevation: 8,
      shape: RoundedRectangleBorder(
        borderRadius: BorderRadius.circular(8),
        side: BorderSide(color: t.borderControl),
      ),
      itemBuilder: (_) => [
        for (final item in widget.items)
          PopupMenuItem<T>(
            value: item.value,
            height: 34,
            child: Row(
              children: [
                if (item.value == widget.value)
                  Container(
                    width: 3,
                    height: 14,
                    margin: const EdgeInsets.only(right: 8),
                    decoration: BoxDecoration(
                      color: t.accent,
                      borderRadius: BorderRadius.circular(2),
                    ),
                  )
                else
                  const SizedBox(width: 11),
                Expanded(
                  child: Text(
                    item.label,
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: TextStyle(
                      fontSize: 12.5,
                      fontWeight: item.value == widget.value ? t.wSemiBold : t.wRegular,
                      fontVariations: item.value == widget.value ? t.varSemiBold : t.varRegular,
                      color: t.textPrimary,
                    ),
                  ),
                ),
              ],
            ),
          ),
      ],
      child: MouseRegion(
        cursor: SystemMouseCursors.click,
        onEnter: (_) => setState(() => _hovered = true),
        onExit: (_) => setState(() => _hovered = false),
        child: Container(
          width: widget.width,
          height: 32,
          padding: const EdgeInsets.symmetric(horizontal: 10),
          decoration: BoxDecoration(
            color: _hovered ? t.hoverBg : t.cardBg,
            borderRadius: BorderRadius.circular(5),
            border: Border.all(color: t.borderControl, width: 1),
          ),
          child: Row(
            mainAxisSize: widget.width == null ? MainAxisSize.min : MainAxisSize.max,
            mainAxisAlignment: MainAxisAlignment.spaceBetween,
            children: [
              if (widget.width != null)
                Expanded(
                  child: Text(
                    currentLabel,
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: TextStyle(fontSize: 12.5, color: t.textPrimary),
                  ),
                )
              else
                Flexible(
                  child: Text(
                    currentLabel,
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: TextStyle(fontSize: 12.5, color: t.textPrimary),
                  ),
                ),
              const SizedBox(width: 8),
              Icon(Icons.keyboard_arrow_down_rounded, size: 15, color: t.textSecondary),
            ],
          ),
        ),
      ),
    );
  }
}

/// Compact WinUI 3 trigger button matching WinComboBox geometry, wired to a Fluent picker dialog.
class WinPickerTriggerButton extends StatefulWidget {
  const WinPickerTriggerButton({
    super.key,
    required this.label,
    required this.onPressed,
    this.width = 220,
    this.placeholder = '点击选择',
  });

  final String label;
  final VoidCallback? onPressed;
  final double? width;
  final String placeholder;

  @override
  State<WinPickerTriggerButton> createState() => _WinPickerTriggerButtonState();
}

class _WinPickerTriggerButtonState extends State<WinPickerTriggerButton> {
  bool _hovered = false;

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final disabled = widget.onPressed == null;
    final hasValue = widget.label.trim().isNotEmpty;

    return MouseRegion(
      cursor: disabled ? SystemMouseCursors.basic : SystemMouseCursors.click,
      onEnter: (_) => setState(() => _hovered = true),
      onExit: (_) => setState(() => _hovered = false),
      child: GestureDetector(
        onTap: widget.onPressed,
        child: AnimatedContainer(
          duration: const Duration(milliseconds: 110),
          curve: Curves.easeOutCubic,
          width: widget.width,
          height: 32,
          padding: const EdgeInsets.symmetric(horizontal: 10),
          decoration: BoxDecoration(
            color: _hovered && !disabled ? t.hoverBg : t.cardBg,
            borderRadius: BorderRadius.circular(5),
            border: Border.all(
              color: _hovered && !disabled ? t.borderStrong : t.borderControl,
              width: 1,
            ),
          ),
          child: Row(
            mainAxisSize: widget.width == null ? MainAxisSize.min : MainAxisSize.max,
            mainAxisAlignment: MainAxisAlignment.spaceBetween,
            children: [
              if (widget.width != null)
                Expanded(
                  child: Text(
                    hasValue ? widget.label : widget.placeholder,
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: TextStyle(
                      fontSize: 12.5,
                      color: hasValue ? t.textPrimary : t.textTertiary,
                    ),
                  ),
                )
              else
                Flexible(
                  child: Text(
                    hasValue ? widget.label : widget.placeholder,
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: TextStyle(
                      fontSize: 12.5,
                      color: hasValue ? t.textPrimary : t.textTertiary,
                    ),
                  ),
                ),
              const SizedBox(width: 8),
              Icon(Icons.unfold_more_rounded, size: 15, color: t.textSecondary),
            ],
          ),
        ),
      ),
    );
  }
}

/// Reusable WinUI 3 / Fluent 2 searchable rounded option picker dialog (max 440x500).
Future<T?> showWinOptionPickerDialog<T>({
  required BuildContext context,
  required String title,
  String? subtitle,
  String searchPlaceholder = '搜索选项…',
  required T currentValue,
  required List<({T value, String label, String? badge})> options,
}) {
  return showIntelDialog<T>(
    context: context,
    isDesktop: true,
    barrierColor: Colors.black.withValues(alpha: 0.30),
    builder: (_) => _WinOptionPickerDialog<T>(
      title: title,
      subtitle: subtitle,
      searchPlaceholder: searchPlaceholder,
      currentValue: currentValue,
      options: options,
    ),
  );
}

class _WinOptionPickerDialog<T> extends StatefulWidget {
  const _WinOptionPickerDialog({
    required this.title,
    required this.currentValue,
    required this.options,
    this.subtitle,
    this.searchPlaceholder = '搜索选项…',
  });

  final String title;
  final String? subtitle;
  final String searchPlaceholder;
  final T currentValue;
  final List<({T value, String label, String? badge})> options;

  @override
  State<_WinOptionPickerDialog<T>> createState() => _WinOptionPickerDialogState<T>();
}

class _WinOptionPickerDialogState<T> extends State<_WinOptionPickerDialog<T>> {
  final TextEditingController _searchCtrl = TextEditingController();
  String _query = '';

  @override
  void dispose() {
    _searchCtrl.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final q = _query.trim().toLowerCase();
    final filtered = q.isEmpty
        ? widget.options
        : widget.options.where((o) => o.label.toLowerCase().contains(q)).toList(growable: false);
    final showSearch = widget.options.length > 6;

    return Dialog(
      backgroundColor: Colors.transparent,
      elevation: 0,
      child: ConstrainedBox(
        constraints: const BoxConstraints(maxWidth: 440, maxHeight: 500),
        child: Container(
          decoration: BoxDecoration(
            color: t.layerBg,
            borderRadius: BorderRadius.circular(8),
            border: Border.all(color: t.borderControl),
          ),
          clipBehavior: Clip.hardEdge,
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Padding(
                padding: const EdgeInsets.fromLTRB(18, 15, 12, 11),
                child: Row(
                  children: [
                    Expanded(
                      child: Column(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          Row(
                            children: [
                              Flexible(
                                child: Text(
                                  widget.title,
                                  maxLines: 1,
                                  overflow: TextOverflow.ellipsis,
                                  style: TextStyle(
                                    fontSize: 15.5,
                                    fontWeight: t.wSemiBold,
                                    fontVariations: t.varSemiBold,
                                    color: t.textPrimary,
                                  ),
                                ),
                              ),
                              const SizedBox(width: 8),
                              Text(
                                '${filtered.length} 项',
                                style: TextStyle(fontSize: 11.5, color: t.textTertiary),
                              ),
                            ],
                          ),
                          if (widget.subtitle != null && widget.subtitle!.isNotEmpty) ...[
                            const SizedBox(height: 2),
                            Text(
                              widget.subtitle!,
                              maxLines: 1,
                              overflow: TextOverflow.ellipsis,
                              style: TextStyle(fontSize: 12, color: t.textSecondary),
                            ),
                          ],
                        ],
                      ),
                    ),
                    WinButton(
                      variant: WinButtonVariant.subtle,
                      height: 28,
                      icon: Icons.close_rounded,
                      onPressed: () => Navigator.pop(context),
                    ),
                  ],
                ),
              ),
              if (showSearch)
                Padding(
                  padding: const EdgeInsets.fromLTRB(18, 0, 18, 12),
                  child: WinTextBox(
                    controller: _searchCtrl,
                    prefixIcon: Icons.search_rounded,
                    placeholder: widget.searchPlaceholder,
                    onChanged: (v) => setState(() => _query = v),
                  ),
                ),
              Divider(height: 1, color: t.borderSubtle),
              Flexible(
                child: filtered.isEmpty
                    ? Padding(
                        padding: const EdgeInsets.symmetric(vertical: 32),
                        child: Center(
                          child: Text(
                            '未找到匹配 "$_query" 的选项',
                            style: TextStyle(fontSize: 13, color: t.textSecondary),
                          ),
                        ),
                      )
                    : ListView.separated(
                        shrinkWrap: true,
                        padding: const EdgeInsets.fromLTRB(12, 10, 12, 12),
                        itemCount: filtered.length,
                        separatorBuilder: (_, __) => const SizedBox(height: 4),
                        itemBuilder: (_, i) {
                          final opt = filtered[i];
                          return _WinOptionRow(
                            label: opt.label,
                            badge: opt.badge,
                            selected: opt.value == widget.currentValue,
                            onTap: () => Navigator.pop(context, opt.value),
                          );
                        },
                      ),
              ),
            ],
          ),
        ),
      ),
    );
  }
}

class _WinOptionRow extends StatefulWidget {
  const _WinOptionRow({
    required this.label,
    required this.selected,
    required this.onTap,
    this.badge,
  });

  final String label;
  final String? badge;
  final bool selected;
  final VoidCallback onTap;

  @override
  State<_WinOptionRow> createState() => _WinOptionRowState();
}

class _WinOptionRowState extends State<_WinOptionRow> {
  bool _hovered = false;

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    final bg = widget.selected
        ? t.accentSoft
        : (_hovered ? t.surfaceSubtle : Colors.transparent);

    return MouseRegion(
      cursor: SystemMouseCursors.click,
      onEnter: (_) => setState(() => _hovered = true),
      onExit: (_) => setState(() => _hovered = false),
      child: GestureDetector(
        onTap: widget.onTap,
        child: AnimatedContainer(
          duration: const Duration(milliseconds: 110),
          curve: Curves.easeOutCubic,
          padding: const EdgeInsets.symmetric(horizontal: 11, vertical: 9),
          decoration: BoxDecoration(
            color: bg,
            borderRadius: BorderRadius.circular(6),
            border: Border.all(
              color: widget.selected ? t.infoBarBorder : Colors.transparent,
            ),
          ),
          child: Row(
            children: [
              Container(
                width: 3,
                height: 15,
                margin: const EdgeInsets.only(right: 9),
                decoration: BoxDecoration(
                  color: widget.selected ? t.accent : Colors.transparent,
                  borderRadius: BorderRadius.circular(2),
                ),
              ),
              Expanded(
                child: Text(
                  widget.label,
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: TextStyle(
                    fontSize: 13,
                    fontWeight: widget.selected ? t.wSemiBold : t.wRegular,
                    fontVariations: widget.selected ? t.varSemiBold : t.varRegular,
                    color: widget.selected ? t.accent : t.textPrimary,
                  ),
                ),
              ),
              if (widget.badge != null && widget.badge!.isNotEmpty) ...[
                const SizedBox(width: 8),
                Container(
                  padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 2),
                  decoration: BoxDecoration(
                    color: widget.selected ? t.accent.withValues(alpha: 0.14) : t.neutralBadgeBg,
                    borderRadius: BorderRadius.circular(4),
                  ),
                  child: Text(
                    widget.badge!,
                    style: TextStyle(
                      fontSize: 10.5,
                      fontWeight: t.wSemiBold,
                      fontVariations: t.varSemiBold,
                      color: widget.selected ? t.accent : t.neutralBadgeFg,
                    ),
                  ),
                ),
              ],
              const SizedBox(width: 8),
              SizedBox(
                width: 16,
                child: widget.selected
                    ? Icon(Icons.check_rounded, size: 15, color: t.accent)
                    : null,
              ),
            ],
          ),
        ),
      ),
    );
  }
}

/// Compact WinUI 3 horizontal segmented selector.
class WinSegmentedBar<T> extends StatelessWidget {
  const WinSegmentedBar({
    super.key,
    required this.value,
    required this.options,
    required this.onChanged,
  });

  final T value;
  final List<({T value, String label})> options;
  final ValueChanged<T> onChanged;

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    return Container(
      height: 32,
      padding: const EdgeInsets.all(2),
      decoration: BoxDecoration(
        color: t.surfaceSubtle,
        borderRadius: BorderRadius.circular(6),
        border: Border.all(color: t.borderSubtle),
      ),
      child: Row(
        mainAxisSize: MainAxisSize.min,
        children: [
          for (final opt in options)
            GestureDetector(
              onTap: () => onChanged(opt.value),
              child: MouseRegion(
                cursor: SystemMouseCursors.click,
                child: AnimatedContainer(
                  duration: const Duration(milliseconds: 110),
                  padding: const EdgeInsets.symmetric(horizontal: 12),
                  alignment: Alignment.center,
                  decoration: BoxDecoration(
                    color: opt.value == value ? t.cardBg : Colors.transparent,
                    borderRadius: BorderRadius.circular(4),
                    border: opt.value == value ? Border.all(color: t.borderControl, width: 0.8) : null,
                  ),
                  child: Text(
                    opt.label,
                    style: TextStyle(
                      fontSize: 12,
                      fontWeight: opt.value == value ? FontWeight.w600 : FontWeight.w400,
                      color: opt.value == value ? t.textPrimary : t.textSecondary,
                    ),
                  ),
                ),
              ),
            ),
        ],
      ),
    );
  }
}

/// Authentic Windows 11 SettingsCard row (6px radius, bevel bottom stroke, left text + right control).
class WinSettingsRowCard extends StatelessWidget {
  const WinSettingsRowCard({
    super.key,
    required this.title,
    this.description,
    this.icon,
    required this.trailing,
  });

  final String title;
  final String? description;
  final IconData? icon;
  final Widget trailing;

  @override
  Widget build(BuildContext context) {
    final t = context.intelTokens;
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 13),
      decoration: BoxDecoration(
        color: t.cardBg,
        borderRadius: BorderRadius.circular(8),
        border: t.cardBorder(),
        boxShadow: t.cardShadows(),
      ),
      child: Row(
        children: [
          if (icon != null) ...[
            Icon(icon, size: 17, color: t.textSecondary),
            const SizedBox(width: 14),
          ],
          Expanded(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text(
                  title,
                  style: TextStyle(fontSize: 14, fontWeight: t.wSemiBold, color: t.textPrimary),
                ),
                if (description != null) ...[
                  const SizedBox(height: 2),
                  Text(
                    description!,
                    style: TextStyle(fontSize: 12, color: t.textSecondary, height: 1.4),
                  ),
                ],
              ],
            ),
          ),
          const SizedBox(width: 16),
          trailing,
        ],
      ),
    );
  }
}

/// Authentic Windows 11 ContentDialog with separate Mica footer strip.
Future<T?> showWinContentDialog<T>({
  required BuildContext context,
  required String title,
  required Widget content,
  required List<Widget> actions,
  double maxWidth = 520,
}) {
  return showIntelDialog<T>(
    context: context,
    isDesktop: true,
    barrierColor: Colors.black.withValues(alpha: 0.32),
    builder: (ctx) {
      final t = ctx.intelTokens;
      return Dialog(
        backgroundColor: Colors.transparent,
        elevation: 0,
        child: ConstrainedBox(
          constraints: BoxConstraints(maxWidth: maxWidth),
          child: Container(
            decoration: BoxDecoration(
              color: t.layerBg,
              borderRadius: BorderRadius.circular(8),
              border: Border.all(color: t.borderControl),
              boxShadow: [
                BoxShadow(
                  color: Colors.black.withValues(alpha: 0.24),
                  blurRadius: 40,
                  offset: const Offset(0, 18),
                ),
              ],
            ),
            clipBehavior: Clip.hardEdge,
            child: Column(
              mainAxisSize: MainAxisSize.min,
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                Padding(
                  padding: const EdgeInsets.fromLTRB(24, 20, 24, 18),
                  child: Column(
                    mainAxisSize: MainAxisSize.min,
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Text(
                        title,
                        style: TextStyle(
                          fontSize: 17,
                          fontWeight: t.wSemiBold,
                          fontVariations: t.varSemiBold,
                          color: t.textPrimary,
                        ),
                      ),
                      const SizedBox(height: 12),
                      content,
                    ],
                  ),
                ),
                Container(
                  padding: const EdgeInsets.symmetric(horizontal: 24, vertical: 14),
                  decoration: BoxDecoration(
                    color: t.micaBg,
                    border: Border(top: BorderSide(color: t.borderSubtle)),
                  ),
                  child: Row(
                    mainAxisAlignment: MainAxisAlignment.end,
                    children: [
                      for (var i = 0; i < actions.length; i++) ...[
                        if (i > 0) const SizedBox(width: 8),
                        actions[i],
                      ],
                    ],
                  ),
                ),
              ],
            ),
          ),
        ),
      );
    },
  );
}

/// Animated pulsing online dot matching `.live-dot::after` (`livePulse 2s infinite`).
class WinLivePulseDot extends StatefulWidget {
  const WinLivePulseDot({
    super.key,
    required this.color,
    required this.animate,
  });

  final Color color;
  final bool animate;

  @override
  State<WinLivePulseDot> createState() => _WinLivePulseDotState();
}

class _WinLivePulseDotState extends State<WinLivePulseDot> with SingleTickerProviderStateMixin {
  late final AnimationController _ctrl;

  @override
  void initState() {
    super.initState();
    _ctrl = AnimationController(vsync: this, duration: const Duration(milliseconds: 2000));
    if (widget.animate) _ctrl.repeat();
  }

  @override
  void didUpdateWidget(covariant WinLivePulseDot oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (widget.animate && !_ctrl.isAnimating) {
      _ctrl.repeat();
    } else if (!widget.animate && _ctrl.isAnimating) {
      _ctrl.stop();
      _ctrl.value = 0;
    }
  }

  @override
  void dispose() {
    _ctrl.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    return RepaintBoundary(
      child: SizedBox(
        width: 12,
        height: 12,
        child: Stack(
          alignment: Alignment.center,
          children: [
            if (widget.animate)
              AnimatedBuilder(
                animation: _ctrl,
                builder: (_, __) {
                  final scale = 0.8 + _ctrl.value * 1.1;
                  final opacity = (1.0 - _ctrl.value) * 0.7;
                  return Transform.scale(
                    scale: scale,
                    child: Container(
                      width: 8,
                      height: 8,
                      decoration: BoxDecoration(
                        shape: BoxShape.circle,
                        border: Border.all(
                          color: widget.color.withValues(alpha: opacity.clamp(0.0, 1.0)),
                          width: 1.4,
                        ),
                      ),
                    ),
                  );
                },
              ),
            Container(
              width: 6,
              height: 6,
              decoration: BoxDecoration(color: widget.color, shape: BoxShape.circle),
            ),
          ],
        ),
      ),
    );
  }
}

/// Sharp 1px-stroke Windows 11 caption glyph painter (Minimize, Maximize/Restore, Close).
class WinCaptionGlyph extends StatelessWidget {
  const WinCaptionGlyph({
    super.key,
    required this.type,
    required this.color,
  });

  final String type; // 'min' | 'max' | 'restore' | 'close'
  final Color color;

  @override
  Widget build(BuildContext context) {
    return CustomPaint(
      size: const Size(10, 10),
      painter: _WinCaptionPainter(type: type, color: color),
    );
  }
}

class _WinCaptionPainter extends CustomPainter {
  _WinCaptionPainter({required this.type, required this.color});

  final String type;
  final Color color;

  @override
  void paint(Canvas canvas, Size size) {
    final p = Paint()
      ..color = color
      ..strokeWidth = 1.0
      ..strokeCap = StrokeCap.round
      ..style = PaintingStyle.stroke
      ..isAntiAlias = true;

    switch (type) {
      case 'min':
        canvas.drawLine(Offset(0.5, size.height / 2), Offset(size.width - 0.5, size.height / 2), p);
      case 'max':
        canvas.drawRRect(
          RRect.fromRectAndRadius(
            Rect.fromLTWH(0.5, 0.5, size.width - 1, size.height - 1),
            const Radius.circular(1.3),
          ),
          p,
        );
      case 'restore':
        canvas.drawRRect(
          RRect.fromRectAndRadius(
            const Rect.fromLTWH(0.5, 2.5, 7, 7),
            const Radius.circular(1.2),
          ),
          p,
        );
        final path = Path()
          ..moveTo(2.5, 2.5)
          ..lineTo(2.5, 1.5)
          ..quadraticBezierTo(2.5, 0.5, 3.5, 0.5)
          ..lineTo(8.5, 0.5)
          ..quadraticBezierTo(9.5, 0.5, 9.5, 1.5)
          ..lineTo(9.5, 6.5)
          ..quadraticBezierTo(9.5, 7.5, 8.5, 7.5)
          ..lineTo(7.5, 7.5);
        canvas.drawPath(path, p);
      case 'close':
        canvas.drawLine(const Offset(1, 1), Offset(size.width - 1, size.height - 1), p);
        canvas.drawLine(Offset(size.width - 1, 1), Offset(1, size.height - 1), p);
    }
  }

  @override
  bool shouldRepaint(covariant _WinCaptionPainter oldDelegate) =>
      oldDelegate.type != type || oldDelegate.color != color;
}
