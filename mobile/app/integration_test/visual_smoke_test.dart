import 'package:flutter/foundation.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:integration_test/integration_test.dart';
import 'package:zero_beat_gui/app/providers.dart';
import 'package:zero_beat_gui/app/zero_beat_app.dart';
import 'package:zero_beat_gui/features/developer_mode.dart';
import 'package:zero_beat_gui/platform/system_volume.dart';

import '../test/support/fake_core.dart';
import '../test/support/fake_system_volume.dart';
import '../test/support/memory_developer_mode_store.dart';
import '../test/support/samples.dart';

Future<void> _pumpLiveApp(WidgetTester tester, FakeCoreApi api) async {
  final volume = FakeSystemVolume();
  addTearDown(volume.dispose);
  await tester.pumpWidget(
    ProviderScope(
      overrides: [
        coreApiProvider.overrideWithValue(api),
        developerModeStoreProvider.overrideWithValue(
          MemoryDeveloperModeStore(),
        ),
        quitActionProvider.overrideWith((ref) {
          final core = ref.watch(coreApiProvider);
          return () => core.quit();
        }),
        platformLabelProvider.overrideWithValue('android'),
        systemVolumeProvider.overrideWithValue(volume),
      ],
      child: const ZeroBeatApp(),
    ),
  );
  await tester.pumpAndSettle();
}

Future<void> _holdFrame(WidgetTester tester, String name) async {
  await tester.pumpAndSettle();
  // Let the real device compositor present the settled frame before capture.
  await Future<void>.delayed(const Duration(milliseconds: 300));
  debugPrint('SHOT_READY:$name');
  // Keep the live widget tree mounted on screen while host screencap runs.
  await Future<void>.delayed(const Duration(milliseconds: 2000));
}

void main() {
  final binding = IntegrationTestWidgetsFlutterBinding.ensureInitialized();
  binding.framePolicy = LiveTestWidgetsFlutterBindingFramePolicy.fullyLive;

  testWidgets('empty library', (tester) async {
    final api = FakeCoreApi();
    addTearDown(api.closeControllers);
    await _pumpLiveApp(tester, api);
    expect(find.byKey(const Key('empty-library')), findsOneWidget);
    await _holdFrame(tester, 'library_empty');
  });

  testWidgets('loaded library', (tester) async {
    final api = FakeCoreApi()
      ..libraryPlaylists = [
        samplePlaylist(count: 2),
        samplePlaylist(id: 'list-2', title: '晚间散步', count: 1),
      ]
      ..librarySongs = [sampleSong(), sampleSong(id: 'song-2', title: '夏日微风')];
    addTearDown(api.closeControllers);
    await _pumpLiveApp(tester, api);
    expect(find.text('本地歌曲'), findsOneWidget);
    await _holdFrame(tester, 'library_loaded');
  });
}
