import 'dart:async';

import 'package:flutter/foundation.dart';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import '../app/icons.dart';
import '../app/semantics_ids.dart';
import '../app/theme.dart';
import '../features/navigation.dart';
import '../shared/player_bar.dart';
import '../shared/queue_panel.dart';
import 'discover_page.dart';
import 'full_player_page.dart';
import 'library_page.dart';
import 'mine_page.dart';

const _appChannel = MethodChannel('zero_beat/app');

class MobileShell extends StatefulWidget {
  const MobileShell({super.key});

  @override
  State<MobileShell> createState() => _MobileShellState();
}

class _MobileShellState extends State<MobileShell> {
  int _tab = 0;
  final _navigators = List.generate(3, (_) => GlobalKey<NavigatorState>());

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
    return PopScope(
      canPop: false,
      onPopInvokedWithResult: (didPop, _) {
        if (!didPop) unawaited(_handleBack());
      },
      child: Scaffold(
        backgroundColor: context.zero.canvas,
        body: SafeArea(
          bottom: false,
          child: IndexedStack(
            index: _tab,
            children: [
              for (var i = 0; i < 3; i++)
                FeatureNavigation(
                  navigatorKey: _navigators[i],
                  child: Navigator(
                    key: _navigators[i],
                    onGenerateRoute: (_) => MaterialPageRoute(
                      builder: (context) => Material(
                        color: context.zero.canvas,
                        child: i == 0
                            ? const MobileLibraryPage()
                            : i == 1
                            ? const DiscoverPage()
                            : const MinePage(),
                      ),
                    ),
                  ),
                ),
            ],
          ),
        ),
        bottomNavigationBar: ColoredBox(
          color: context.zero.canvas,
          child: Column(
            mainAxisSize: MainAxisSize.min,
            children: [
              PlayerBar(
                onOpen: _openPlayer,
                onQueue: () => showQueueSheet(context),
              ),
              NavigationBar(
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
            ],
          ),
        ),
      ),
    );
  }
}
