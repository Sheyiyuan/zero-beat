import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:zero_beat_gui/app/providers.dart';
import 'package:zero_beat_gui/app/zero_beat_app.dart';
import 'package:zero_beat_gui/features/developer_mode.dart';
import 'package:zero_beat_gui/platform/system_volume.dart';
import 'package:zero_beat_gui/shared/sources.dart';
import 'package:zero_beat_rpc/zero_beat_rpc.dart';

import 'fake_core.dart';
import 'fake_system_volume.dart';
import 'feature_api.dart';
import 'memory_developer_mode_store.dart';

Future<void> pumpApp(
  WidgetTester tester, {
  required FakeCoreApi api,
  Size size = const Size(430, 900),
  List<Override> overrides = const [],
  SystemVolume? systemVolume,
}) async {
  final volume = systemVolume ?? FakeSystemVolume();
  if (systemVolume == null) {
    addTearDown(volume.dispose);
  }
  tester.view.devicePixelRatio = 1;
  tester.view.physicalSize = size;
  addTearDown(tester.view.resetDevicePixelRatio);
  addTearDown(tester.view.resetPhysicalSize);
  await tester.binding.setSurfaceSize(size);
  addTearDown(() => tester.binding.setSurfaceSize(null));
  await tester.pumpWidget(
    ProviderScope(
      overrides: [
        coreApiProvider.overrideWithValue(api),
        if (api is! CoreFeatureTransport)
          sourcesProvider.overrideWith((ref) => sampleSources()),
        developerModeStoreProvider.overrideWithValue(
          MemoryDeveloperModeStore(),
        ),
        quitActionProvider.overrideWith((ref) {
          final core = ref.watch(coreApiProvider);
          return () => core.quit();
        }),
        platformLabelProvider.overrideWithValue('android'),
        systemVolumeProvider.overrideWithValue(volume),
        ...overrides,
      ],
      child: const ZeroBeatApp(),
    ),
  );
  await tester.pumpAndSettle();
}
