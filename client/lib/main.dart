import 'dart:io';
import 'dart:ui' show PlatformDispatcher, PointerDeviceKind;

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:window_manager/window_manager.dart';

import 'core/app_theme.dart';
import 'core/auth_screen.dart';
import 'core/diag_reporter.dart';
import 'core/fluid_motion.dart';
import 'desktop/winui_shell.dart';
import 'mobile/m3_shell.dart';
import 'state/workspace_store.dart';

/// Compile-time preview switch: `flutter run -d windows --dart-define=PREVIEW_MOBILE=true`
/// launches a phone-sized Android Material 3 shell on Windows with sub-second hot reload.
const bool kPreviewMobile = bool.fromEnvironment('PREVIEW_MOBILE', defaultValue: false);

Future<void> main() async {
  WidgetsFlutterBinding.ensureInitialized();

  final prevOnError = FlutterError.onError;
  FlutterError.onError = (FlutterErrorDetails details) {
    DiagReporter.instance.recordError(
      module: 'client_ui',
      code: 'FLUTTER_ERROR',
      detail: details.exceptionAsString(),
    );
    if (prevOnError != null) {
      prevOnError(details);
    } else {
      FlutterError.presentError(details);
    }
  };
  PlatformDispatcher.instance.onError = (Object error, StackTrace stack) {
    DiagReporter.instance.recordError(
      module: 'client_ui',
      code: 'PLATFORM_ERROR',
      detail: '$error',
    );
    return false;
  };

  if (Platform.isAndroid) {
    await SystemChrome.setEnabledSystemUIMode(SystemUiMode.edgeToEdge);
  }

  if (Platform.isWindows) {
    await windowManager.ensureInitialized();
    const opts = kPreviewMobile
        ? WindowOptions(
            size: Size(412, 915),
            minimumSize: Size(360, 680),
            maximumSize: Size(500, 1040),
            center: true,
            backgroundColor: Color(0xFFF5F7FA),
            skipTaskbar: false,
            titleBarStyle: TitleBarStyle.normal,
            title: 'informationHub · Android M3 预览',
          )
        : WindowOptions(
            size: Size(1240, 800),
            minimumSize: Size(920, 620),
            center: true,
            backgroundColor: Color(0xFFF3F3F3),
            skipTaskbar: false,
            titleBarStyle: TitleBarStyle.hidden,
            title: 'informationHub',
          );
    await windowManager.waitUntilReadyToShow(opts, () async {
      await windowManager.setPreventClose(!kPreviewMobile);
      await windowManager.show();
      await windowManager.focus();
    });
  }

  runApp(const IntelHubApp());
}

class _MobilePreviewScrollBehavior extends MaterialScrollBehavior {
  const _MobilePreviewScrollBehavior();

  @override
  Set<PointerDeviceKind> get dragDevices => {
        PointerDeviceKind.touch,
        PointerDeviceKind.mouse,
        PointerDeviceKind.trackpad,
      };
}

class IntelHubApp extends StatefulWidget {
  const IntelHubApp({super.key});

  @override
  State<IntelHubApp> createState() => _IntelHubAppState();
}

class _IntelHubAppState extends State<IntelHubApp> with WidgetsBindingObserver {
  final IntelWorkspaceStore _store = IntelWorkspaceStore();

  late _AppShellSnapshot _snapshot;
  ThemeData? _cachedLightTheme;
  ThemeData? _cachedDarkTheme;
  String _cachedThemeKey = '';

  @override
  void initState() {
    super.initState();
    _snapshot = _AppShellSnapshot.from(_store);
    _store.addListener(_onStoreChanged);
    WidgetsBinding.instance.addObserver(this);
    _store.bootstrap();
  }

  @override
  void dispose() {
    _store.removeListener(_onStoreChanged);
    WidgetsBinding.instance.removeObserver(this);
    _store.dispose();
    super.dispose();
  }

  void _onStoreChanged() {
    final next = _AppShellSnapshot.from(_store);
    if (next == _snapshot) return;
    setState(() => _snapshot = next);
  }

  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    _store.handleLifecycleChanged(state);
  }

  bool get _useDesktopShell =>
      !kPreviewMobile && (Platform.isWindows || Platform.isMacOS || Platform.isLinux);

  void _ensureThemes() {
    final key = '$_useDesktopShell|${_store.uiFontFamily}|${_store.uiFontWeightBoost}';
    if (key == _cachedThemeKey && _cachedLightTheme != null && _cachedDarkTheme != null) {
      return;
    }
    _cachedThemeKey = key;
    _cachedLightTheme = AppTheme.light(
      desktopOverride: _useDesktopShell,
      customFontFamily: _store.uiFontFamily,
      fontWeightBoost: _store.uiFontWeightBoost,
    );
    _cachedDarkTheme = AppTheme.dark(
      desktopOverride: _useDesktopShell,
      customFontFamily: _store.uiFontFamily,
      fontWeightBoost: _store.uiFontWeightBoost,
    );
  }

  @override
  Widget build(BuildContext context) {
    _ensureThemes();
    return FluidMotionScope(
      enabled: _store.highFpsMotion && !_store.reducedMotion,
      child: MaterialApp(
        title: 'informationHub',
        locale: const Locale('zh', 'CN'),
        debugShowCheckedModeBanner: false,
        scrollBehavior: kPreviewMobile ? const _MobilePreviewScrollBehavior() : null,
        theme: _cachedLightTheme,
        darkTheme: _cachedDarkTheme,
        themeMode: _store.themeMode,
        builder: (context, child) {
          if (child == null) return const SizedBox.shrink();
          Widget wrapped = child;
          final hasScale = (_store.uiFontScale - 1.0).abs() >= 0.001;
          if (hasScale || kPreviewMobile || _store.reducedMotion) {
            final mq = MediaQuery.of(context);
            wrapped = MediaQuery(
              data: mq.copyWith(
                textScaler: hasScale ? TextScaler.linear(_store.uiFontScale) : mq.textScaler,
                disableAnimations: mq.disableAnimations || _store.reducedMotion,
                padding: kPreviewMobile && mq.padding.top == 0
                    ? const EdgeInsets.only(top: 12)
                    : mq.padding,
              ),
              child: wrapped,
            );
          }
          if (Platform.isAndroid) {
            final isDark = Theme.of(context).brightness == Brightness.dark;
            final iconBrightness = isDark ? Brightness.light : Brightness.dark;
            wrapped = AnnotatedRegion<SystemUiOverlayStyle>(
              value: SystemUiOverlayStyle(
                statusBarColor: Colors.transparent,
                statusBarIconBrightness: iconBrightness,
                statusBarBrightness: isDark ? Brightness.dark : Brightness.light,
                systemNavigationBarColor: Colors.transparent,
                systemNavigationBarDividerColor: Colors.transparent,
                systemNavigationBarIconBrightness: iconBrightness,
                systemStatusBarContrastEnforced: false,
                systemNavigationBarContrastEnforced: false,
              ),
              child: wrapped,
            );
          }
          return wrapped;
        },
        home: !_store.bootstrapped
            ? const _BootstrapSplash()
            : !_store.authenticated
                ? InformationHubAuthScreen(
                    api: _store.api,
                    initialServerUrl: _store.api.baseUrl,
                    onAuthenticated: _store.onAuthCompleted,
                  )
                : _useDesktopShell
                    ? WinUIShell(store: _store)
                    : M3Shell(store: _store),
      ),
    );
  }
}

class _AppShellSnapshot {
  const _AppShellSnapshot({
    required this.bootstrapped,
    required this.authenticated,
    required this.themeMode,
    required this.highFpsMotion,
    required this.reducedMotion,
    required this.uiFontFamily,
    required this.uiFontScale,
    required this.uiFontWeightBoost,
  });

  factory _AppShellSnapshot.from(IntelWorkspaceStore s) => _AppShellSnapshot(
        bootstrapped: s.bootstrapped,
        authenticated: s.authenticated,
        themeMode: s.themeMode,
        highFpsMotion: s.highFpsMotion,
        reducedMotion: s.reducedMotion,
        uiFontFamily: s.uiFontFamily,
        uiFontScale: s.uiFontScale,
        uiFontWeightBoost: s.uiFontWeightBoost,
      );

  final bool bootstrapped;
  final bool authenticated;
  final ThemeMode themeMode;
  final bool highFpsMotion;
  final bool reducedMotion;
  final String uiFontFamily;
  final double uiFontScale;
  final int uiFontWeightBoost;

  @override
  bool operator ==(Object other) =>
      other is _AppShellSnapshot &&
      other.bootstrapped == bootstrapped &&
      other.authenticated == authenticated &&
      other.themeMode == themeMode &&
      other.highFpsMotion == highFpsMotion &&
      other.reducedMotion == reducedMotion &&
      other.uiFontFamily == uiFontFamily &&
      other.uiFontScale == uiFontScale &&
      other.uiFontWeightBoost == uiFontWeightBoost;

  @override
  int get hashCode => Object.hash(
        bootstrapped,
        authenticated,
        themeMode,
        highFpsMotion,
        reducedMotion,
        uiFontFamily,
        uiFontScale,
        uiFontWeightBoost,
      );
}

class _BootstrapSplash extends StatelessWidget {
  const _BootstrapSplash();

  @override
  Widget build(BuildContext context) {
    final cs = Theme.of(context).colorScheme;
    return Scaffold(
      body: Center(
        child: Column(
          mainAxisSize: MainAxisSize.min,
          children: [
            Container(
              width: 48,
              height: 48,
              decoration: BoxDecoration(
                color: cs.primary,
                borderRadius: BorderRadius.circular(14),
              ),
              child: const Icon(Icons.radar_rounded, color: Colors.white, size: 28),
            ),
            const SizedBox(height: 12),
            const Text('informationHub', style: TextStyle(fontSize: 16, fontWeight: FontWeight.w700)),
            const SizedBox(height: 14),
            SizedBox(
              width: 24,
              height: 24,
              child: CircularProgressIndicator(strokeWidth: 2.2, color: cs.primary),
            ),
          ],
        ),
      ),
    );
  }
}
