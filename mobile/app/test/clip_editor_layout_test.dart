import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:zero_beat_gui/app/providers.dart';
import 'package:zero_beat_gui/features/lyrics_page.dart';
import 'package:zero_beat_gui/shared/playback.dart';

import 'full_feature_test.dart';
import 'support/pump_app.dart';
import 'support/samples.dart';

Future<void> _enterClipPoint(
  WidgetTester tester,
  Key key,
  String value,
) async {
  final target = find.byKey(key);
  await tester.ensureVisible(target);
  await tester.tap(target);
  await tester.pumpAndSettle();
  await tester.enterText(find.byType(TextField), value);
  await tester.tap(find.widgetWithText(FilledButton, '确定'));
  await tester.pump();
  await tester.pump(const Duration(milliseconds: 300));
  await tester.pumpAndSettle();
}

void main() {
  testWidgets('clip editor disables save for invalid range', (tester) async {
    final song = sampleSong();
    final api = FeatureApi()
      ..view = playerView(current: song, durationMs: 180000);
    addTearDown(api.closeControllers);
    await tester.pumpWidget(
      ProviderScope(
        overrides: [coreApiProvider.overrideWithValue(api)],
        child: MaterialApp(
          home: Scaffold(body: ClipEditor(song: song)),
        ),
      ),
    );
    await tester.pumpAndSettle();
    await _enterClipPoint(tester, const Key('clip-start'), '72');
    await _enterClipPoint(tester, const Key('clip-end'), '40');
    expect(find.text('结束时间必须晚于开始时间。'), findsOneWidget);
    expect(
      tester
          .widget<FilledButton>(find.widgetWithText(FilledButton, '保存片段'))
          .onPressed,
      isNull,
    );
  });

  testWidgets('clip editor can save when duration is not known yet', (
    tester,
  ) async {
    final song = sampleSong(durationMs: 0);
    final api = FeatureApi()..view = playerView(current: song, durationMs: 0);
    addTearDown(api.closeControllers);
    await tester.pumpWidget(
      ProviderScope(
        overrides: [coreApiProvider.overrideWithValue(api)],
        child: MaterialApp(
          home: Scaffold(body: ClipEditor(song: song)),
        ),
      ),
    );
    await tester.pumpAndSettle();
    api.emit(playerView(current: song, durationMs: 0));
    await tester.pumpAndSettle();
    await _enterClipPoint(tester, const Key('clip-start'), '10');
    await _enterClipPoint(tester, const Key('clip-end'), '20');
    expect(
      tester
          .widget<FilledButton>(find.widgetWithText(FilledButton, '保存片段'))
          .onPressed,
      isNotNull,
    );
  });

  testWidgets('clip editor sheet opens from player menu and survives insets', (
    tester,
  ) async {
    final song = sampleSong();
    final api = FeatureApi()
      ..libraryPlaylists = [samplePlaylist()]
      ..view = playerView(
        current: song,
        queue: [song],
        durationMs: 180000,
        positionMs: 5000,
      );
    addTearDown(api.closeControllers);
    await pumpApp(
      tester,
      api: api,
      size: const Size(390, 844),
    );
    await tester.tap(find.byKey(const Key('open-player')));
    await tester.pumpAndSettle();
    await tester.tap(find.byTooltip('歌曲操作'));
    await tester.pumpAndSettle();
    await tester.tap(find.byKey(const ValueKey('song-menu-clip')));
    await tester.pumpAndSettle();

    expect(find.byType(ClipEditor), findsOneWidget);
    expect(find.byKey(const Key('clip-start')), findsOneWidget);
    expect(find.byKey(const Key('clip-end')), findsOneWidget);
    expect(find.text('设为当前'), findsNWidgets(2));

    // Tap "设为当前" on the start card to stamp the live playback position.
    await tester.tap(find.text('设为当前').first);
    await tester.pump();
    expect(
      find.descendant(
        of: find.byKey(const Key('clip-start')),
        matching: find.text('0:05.0'),
      ),
      findsOneWidget,
    );

    final previousInsets = tester.view.viewInsets;
    final previousSize = tester.view.physicalSize;
    addTearDown(() {
      tester.view.viewInsets = previousInsets;
      tester.view.physicalSize = previousSize;
    });
    tester.view.viewInsets = const FakeViewPadding(bottom: 320);
    await tester.pump();

    final editorScroll = find.descendant(
      of: find.byType(ClipEditor),
      matching: find.byType(Scrollable),
    );
    await tester.scrollUntilVisible(
      find.byKey(const Key('clip-end')),
      120,
      scrollable: editorScroll.first,
    );
    expect(find.text('保存片段'), findsOneWidget);
    expect(find.text('试听片段'), findsOneWidget);
    expect(tester.takeException(), isNull);
  });
}
