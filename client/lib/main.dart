import 'dart:io';

import 'package:flutter/material.dart';
import 'package:window_manager/window_manager.dart';

import 'core/app_theme.dart';
import 'core/auth_screen.dart';
import 'core/fluid_motion.dart';
import 'desktop/winui_shell.dart';
import 'mobile/m3_shell.dart';
import 'state/workspace_store.dart';

Future<void> main() async {
  WidgetsFlutterBinding.ensureInitialized();

  if (Platform.isWindows) {
    await windowManager.ensureInitialized();
    const opts = WindowOptions(
      size: Size(1240, 800),
      minimumSize: Size(920, 620),
      center: true,
      backgroundColor: Color(0xFFF3F3F3),
      skipTaskbar: false,
      titleBarStyle: TitleBarStyle.hidden,
      title: 'informationHub',
    );
    await windowManager.waitUntilReadyToShow(opts, () async {
      await windowManager.setPreventClose(true);
      await windowManager.show();
      await windowManager.focus();
    });
  }

  runApp(const IntelHubApp());
}

class IntelHubApp extends StatefulWidget {
  const IntelHubApp({super.key});

  @override
  State<IntelHubApp> createState() => _IntelHubAppState();
}

class _IntelHubAppState extends State<IntelHubApp> with WidgetsBindingObserver {
  final IntelWorkspaceStore _store = IntelWorkspaceStore();

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addObserver(this);
    _store.bootstrap();
  }

  @override
  void dispose() {
    WidgetsBinding.instance.removeObserver(this);
    _store.dispose();
    super.dispose();
  }

  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    _store.handleLifecycleChanged(state);
  }

  bool get _useDesktopShell => Platform.isWindows || Platform.isMacOS || Platform.isLinux;

  @override
  Widget build(BuildContext context) {
    return AnimatedBuilder(
      animation: _store,
      builder: (context, _) {
        return FluidMotionScope(
          enabled: _store.highFpsMotion && !_store.reducedMotion,
          child: MaterialApp(
            title: 'informationHub',
            locale: const Locale('zh', 'CN'),
            debugShowCheckedModeBanner: false,
            theme: AppTheme.light(
              desktopOverride: _useDesktopShell,
              customFontFamily: _store.uiFontFamily,
              fontWeightBoost: _store.uiFontWeightBoost,
            ),
            darkTheme: AppTheme.dark(
              desktopOverride: _useDesktopShell,
              customFontFamily: _store.uiFontFamily,
              fontWeightBoost: _store.uiFontWeightBoost,
            ),
            themeMode: _store.themeMode,
            builder: (context, child) {
              if (child == null) return const SizedBox.shrink();
              if ((_store.uiFontScale - 1.0).abs() < 0.001) return child;
              final mq = MediaQuery.of(context);
              return MediaQuery(
                data: mq.copyWith(textScaler: TextScaler.linear(_store.uiFontScale)),
                child: child,
              );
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
      },
    );
  }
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
