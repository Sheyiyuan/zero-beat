import 'dart:async';

import 'package:flutter/foundation.dart';
import 'package:flutter/material.dart';
import 'package:flutter/scheduler.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../app/chrome.dart';
import '../app/icons.dart';
import '../app/semantics_ids.dart';
import '../app/theme.dart';
import '../features/navigation.dart';
import '../features/session.dart';
import '../shared/player_bar.dart';
import '../shared/queue_panel.dart';
import 'discover_page.dart';
import 'full_player_page.dart';
import 'library_page.dart';
import 'mine_page.dart';

const _appChannel = MethodChannel('zero_beat/app');

class _TabModalObserver extends NavigatorObserver {
  _TabModalObserver(this.onChanged);

  final VoidCallback onChanged;
  int modalCount = 0;

  bool _isBottomSheet(Route<dynamic>? route) => route is ModalBottomSheetRoute;

  @override
  void didPush(Route<dynamic> route, Route<dynamic>? previousRoute) {
    if (_isBottomSheet(route)) {
      modalCount++;
      onChanged();
    }
  }

  @override
  void didPop(Route<dynamic> route, Route<dynamic>? previousRoute) {
    if (_isBottomSheet(route) && modalCount > 0) {
      modalCount--;
      onChanged();
    }
  }

  @override
  void didRemove(Route<dynamic> route, Route<dynamic>? previousRoute) {
    if (_isBottomSheet(route) && modalCount > 0) {
      modalCount--;
      onChanged();
    }
  }

  @override
  void didReplace({Route<dynamic>? newRoute, Route<dynamic>? oldRoute}) {
    final removed = _isBottomSheet(oldRoute) ? 1 : 0;
    final added = _isBottomSheet(newRoute) ? 1 : 0;
    if (removed != added) {
      modalCount = (modalCount - removed + added).clamp(0, 999);
      onChanged();
    }
  }
}

class MobileShell extends ConsumerStatefulWidget {
  const MobileShell({super.key});

  @override
  ConsumerState<MobileShell> createState() => _MobileShellState();
}

class _MobileShellState extends ConsumerState<MobileShell> {
  int _tab = 0;
  final _navigators = List.generate(3, (_) => GlobalKey<NavigatorState>());
  late final List<_TabModalObserver> _modalObservers = List.generate(
    3,
    (_) => _TabModalObserver(_onModalStateChanged),
  );

  void _onModalStateChanged() {
    if (!mounted) return;
    final phase = SchedulerBinding.instance.schedulerPhase;
    if (phase == SchedulerPhase.persistentCallbacks ||
        phase == SchedulerPhase.midFrameMicrotasks) {
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (mounted) setState(() {});
      });
    } else {
      setState(() {});
    }
  }

  void _openPlayer() {
    showFullPlayerSheet(context);
  }

  void _selectTab(int index) {
    if (index == _tab) {
      final nav = _navigators[index].currentState;
      if (nav != null && nav.canPop()) {
        nav.popUntil((route) => route.isFirst);
      }
      return;
    }
    setState(() => _tab = index);
  }

  Future<void> _handleBack() async {
    final nested = _navigators[_tab].currentState;
    if (nested != null && await nested.maybePop()) {
      return;
    }
    if (!mounted) return;
    if (_tab != 0) {
      setState(() => _tab = 0);
      return;
    }
    await _moveToBackground();
  }

  Future<void> _moveToBackground() async {
    if (kIsWeb || defaultTargetPlatform != TargetPlatform.android) return;
    try {
      await _appChannel.invokeMethod<void>('moveToBack');
    } on MissingPluginException {
      // Safe no-op in widget tests or environments without the Android channel.
    } on PlatformException {
      // Ignore if the platform declines moving the task to the background.
    }
  }

  @override
  Widget build(BuildContext context) {
    final hasTrack = ref.watch(
      playerProvider.select(
        (view) =>
            view.snapshot.current != null || view.snapshot.queue.isNotEmpty,
      ),
    );
    final hideFloatingPlayer = _modalObservers[_tab].modalCount > 0;

    return PopScope(
      canPop: false,
      onPopInvokedWithResult: (didPop, _) {
        if (!didPop) unawaited(_handleBack());
      },
      child: Scaffold(
        backgroundColor: context.zero.canvas,
        body: Stack(
          children: [
            Positioned.fill(
              child: FloatingBottomInset(
                bottom: hasTrack ? PlayerBar.floatingHeight : 0,
                child: IndexedStack(
                  index: _tab,
                  children: [
                    for (var i = 0; i < 3; i++)
                      FeatureNavigation(
                        navigatorKey: _navigators[i],
                        child: Navigator(
                          key: _navigators[i],
                          observers: [_modalObservers[i]],
                          onGenerateRoute: (_) => MaterialPageRoute(
                            builder: (context) => Material(
                              color: context.zero.canvas,
                              child: Stack(
                                children: [
                                  Positioned.fill(
                                    child: i == 0
                                        ? const MobileLibraryPage()
                                        : i == 1
                                        ? const DiscoverPage()
                                        : const MinePage(),
                                  ),
                                  const Positioned(
                                    top: 0,
                                    left: 0,
                                    right: 0,
                                    child: TopEdgeFade(),
                                  ),
                                ],
                              ),
                            ),
                          ),
                        ),
                      ),
                  ],
                ),
              ),
            ),
            Positioned(
              left: 0,
              right: 0,
              bottom: 0,
              child: ExcludeSemantics(
                excluding: hideFloatingPlayer,
                child: IgnorePointer(
                  ignoring: hideFloatingPlayer,
                  child: AnimatedOpacity(
                    opacity: hideFloatingPlayer ? 0 : 1,
                    duration: const Duration(milliseconds: 150),
                    child: PlayerBar(
                      onOpen: _openPlayer,
                      onQueue: () => showQueueSheet(context),
                    ),
                  ),
                ),
              ),
            ),
          ],
        ),
        bottomNavigationBar: NavigationBar(
          selectedIndex: _tab,
          onDestinationSelected: _selectTab,
          destinations: [
            MergeSemantics(
              child: Semantics(
                identifier: SemanticsIds.navLibrary,
                child: const NavigationDestination(
                  icon: Icon(AppIcons.library),
                  label: '曲库',
                ),
              ),
            ),
            MergeSemantics(
              child: Semantics(
                identifier: SemanticsIds.navDiscover,
                child: const NavigationDestination(
                  icon: Icon(AppIcons.discover),
                  label: '发现',
                ),
              ),
            ),
            MergeSemantics(
              child: Semantics(
                identifier: SemanticsIds.navMine,
                child: const NavigationDestination(
                  icon: Icon(AppIcons.person),
                  label: '我的',
                ),
              ),
            ),
          ],
        ),
      ),
    );
  }
}
