import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../core/developer_log.dart';
import '../core/startup_appearance.dart';
import '../features/session.dart';
import '../features/settings_page.dart';
import '../mobile/mobile_shell.dart';
import '../platform/background_error_notifier.dart';
import '../platform/floating_lyrics.dart';
import '../platform/haptics.dart';
import '../platform/mobile_prefs.dart';
import '../shared/player_bar.dart';
import '../shared/sources.dart';
import '../shared/zero_toast.dart';
import 'developer_log_collectors.dart';
import 'providers.dart';
import 'semantics_ids.dart';
import 'theme.dart';

class ZeroBeatApp extends ConsumerWidget {
  const ZeroBeatApp({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final settings = ref.watch(guiSettingsProvider);
    final sources = ref.watch(sourceListProvider);
    ref.listen(
      guiSettingsProvider.select(
        (s) => StartupAppearance(
          theme: s.theme,
          palette: s.palette,
          accent: s.accent,
        ),
      ),
      (_, next) => next.save(),
    );
    return MaterialApp(
      title: '零拍',
      debugShowCheckedModeBanner: false,
      theme: buildZeroTheme(palette: settings.palette, accent: settings.accent),
      darkTheme: buildZeroTheme(
        brightness: Brightness.dark,
        palette: settings.palette,
        accent: settings.accent,
      ),
      themeMode: zeroThemeMode(settings.theme),
      builder: (context, child) {
        final gated = HapticTapListener(
          enabled: settings.haptics,
          child: SourceScope(
            sources: sources,
            child: _ConnectionGate(child: child!),
          ),
        );
        return DeveloperLogCollectors(
          child: ZeroBannerHost(child: PlaybackErrorToast(child: gated)),
        );
      },
      home: const _LibraryRefreshOnResume(child: MobileShell()),
    );
  }
}

/// Keeps the library reasonably fresh after the window was in the background.
/// A short session switch does not hit the core, and the refresh reuses the
/// selected playlist so it cannot override the user's choice.
class _LibraryRefreshOnResume extends ConsumerStatefulWidget {
  const _LibraryRefreshOnResume({required this.child});

  final Widget child;

  @override
  ConsumerState<_LibraryRefreshOnResume> createState() =>
      _LibraryRefreshOnResumeState();
}

class _LibraryRefreshOnResumeState
    extends ConsumerState<_LibraryRefreshOnResume>
    with WidgetsBindingObserver {
  static const _staleAfter = Duration(seconds: 30);

  DateTime? _backgroundedAt;

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addObserver(this);
    final bridge = FloatingLyricsBridge.instance;
    bridge.attach();
    bridge.setPrefsCallbacks(
      onEnabledChanged: (enabled) => ref
          .read(mobilePrefsProvider.notifier)
          .setDesktopLyricsEnabled(enabled),
      onTranslationChanged: (show) => ref
          .read(mobilePrefsProvider.notifier)
          .setDesktopLyricsShowTranslation(show),
      onLockedChanged: (locked) =>
          ref.read(mobilePrefsProvider.notifier).setDesktopLyricsLocked(locked),
    );
    final lifecycle = WidgetsBinding.instance.lifecycleState;
    final inForeground =
        lifecycle == null || lifecycle == AppLifecycleState.resumed;
    BackgroundErrorNotifier.instance.setForeground(inForeground);
    unawaited(bridge.setAppInForeground(inForeground));
  }

  @override
  void dispose() {
    FloatingLyricsBridge.instance.clearPrefsCallbacks();
    WidgetsBinding.instance.removeObserver(this);
    super.dispose();
  }

  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    final inForeground = state == AppLifecycleState.resumed;
    BackgroundErrorNotifier.instance.setForeground(inForeground);
    unawaited(FloatingLyricsBridge.instance.setAppInForeground(inForeground));
    if (state != AppLifecycleState.resumed) {
      _backgroundedAt ??= DateTime.now();
      return;
    }
    final backgroundedAt = _backgroundedAt;
    _backgroundedAt = null;
    if (backgroundedAt == null) return;
    final away = DateTime.now().difference(backgroundedAt);
    var triggeredRefresh = false;
    if (away >= _staleAfter) {
      final library = ref.read(libraryProvider);
      if (!library.loading && !library.refreshing) {
        triggeredRefresh = true;
        ref.read(libraryProvider.notifier).refresh();
      }
    }
    if (away >= const Duration(seconds: 5)) {
      DeveloperLog.instance.info(
        '生命周期',
        '回到前台（后台停留 ${away.inSeconds}s，${triggeredRefresh ? '已触发自动刷新' : '未触发自动刷新'}）',
      );
    }
  }

  @override
  Widget build(BuildContext context) => widget.child;
}

class _ConnectionGate extends ConsumerWidget {
  const _ConnectionGate({required this.child});
  final Widget child;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final connected = ref.watch(connectionProvider);
    final frozen = !connected;
    return Stack(
      children: [
        ExcludeSemantics(
          excluding: frozen,
          child: ExcludeFocus(
            excluding: frozen,
            child: AbsorbPointer(absorbing: frozen, child: child),
          ),
        ),
        if (frozen)
          Positioned.fill(
            child: Semantics(
              identifier: SemanticsIds.connectionGate,
              container: true,
              explicitChildNodes: true,
              child: ColoredBox(
                color: Colors.black54,
                child: Center(
                  child: Card(
                    child: Padding(
                      padding: const EdgeInsets.all(24),
                      child: Column(
                        mainAxisSize: MainAxisSize.min,
                        children: [
                          const Text('播放服务已断开，播放已停止'),
                          const SizedBox(height: 16),
                          MergeSemantics(
                            child: Semantics(
                              identifier: SemanticsIds.connectionReconnect,
                              child: FilledButton(
                                onPressed: ref.read(reconnectActionProvider),
                                child: const Text('重新连接'),
                              ),
                            ),
                          ),
                        ],
                      ),
                    ),
                  ),
                ),
              ),
            ),
          ),
      ],
    );
  }
}
