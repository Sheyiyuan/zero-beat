import 'dart:async';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:zero_beat_gui/app/providers.dart';
import 'package:zero_beat_gui/features/lyrics_page.dart';
import 'package:zero_beat_gui/shared/playback.dart';
import 'package:zero_beat_core/zero_beat_core.dart';
import 'package:zero_beat_rpc/zero_beat_rpc.dart';
import 'package:zero_beat_gui/features/settings_page.dart';
import 'support/fake_core.dart';
import 'support/pump_app.dart';
import 'support/samples.dart';

class FeatureApi extends FakeCoreApi implements CoreFeatureTransport {
  final calls = <(String, Map<String, Object?>)>[];
  final updates = StreamController<String>.broadcast();
  GUISettings preferences = defaultGUISettings();
  @override
  Stream<String> get changes => updates.stream;
  @override
  Future<Map<String, Object?>> featureCall(
    String method,
    Map<String, Object?> params,
  ) async {
    calls.add((method, params));
    switch (method) {
      case 'settings.get':
        return Preferences(
          volume: 0.8,
          compDb: 0,
          autoGain: false,
          quality: Quality.valueAuto,
          mode: PlaybackMode.valueListLoop,
          playingPlaylist: '',
          localFirst: true,
          mouse: true,
        ).toJson();
      case 'settings.gui.get':
        return preferences.toJson();
      case 'settings.gui.set':
        preferences = GUISettings.fromJson(
          Map<String, Object?>.from(params['settings'] as Map),
        );
        return {};
      case 'library.batch':
        return BatchResult(
          succeeded: ['song-1'],
          skipped: [],
          failed: [],
        ).toJson();
      case 'library.batch.start':
      case 'download.batch.start':
        return Work(
          id: 'job-1',
          action: 'batch.add',
          state: 'running',
          message: '',
        ).toJson();
      case 'tasks.batch_result':
        return {
          'task': Work(
            id: 'job-1',
            action: 'batch.add',
            state: 'completed',
            message: '',
          ).toJson(),
          'result': BatchResult(
            succeeded: ['song-1'],
            skipped: [],
            failed: [],
          ).toJson(),
        };
      case 'player.clip.begin':
        return {
          'token': 'epoch-1',
          'clip': Clip(startMs: 1000, endMs: 8000).toJson(),
        };
      case 'player.clip.edit':
        return {};
      case 'auth.accounts':
        return {'sources': <Object>[]};
      case 'auth.web.commit':
        return {'logged_in': true, 'name': '园'};
      case 'browse.roots':
        return {'entries': <Object>[]};
      case 'content.comments':
        return {
          'source': 'netease',
          'page': 1,
          'has_more': false,
          'total': '0',
          'comments': <Object>[],
          'notice': '',
        };
      default:
        throw UnsupportedError(method);
    }
  }

  @override
  Future<void> closeControllers() async {
    await updates.close();
    await super.closeControllers();
  }
}

void main() {
  testWidgets('clip editor stays invalid after another song then same song', (
    tester,
  ) async {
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
    api.emit(playerView(current: sampleSong(id: 'other')));
    api.emit(playerView(current: song));
    await tester.pumpAndSettle();
    expect(
      tester
          .widget<FilledButton>(find.widgetWithText(FilledButton, '保存片段'))
          .onPressed,
      isNull,
    );
    expect(find.text('歌曲已切换，请返回后重新打开片段编辑。'), findsOneWidget);
    expect(api.calls.where((c) => c.$1 == 'player.clip.edit'), isEmpty);
  });

  testWidgets('playlist track playback sends the full playlist identity', (
    tester,
  ) async {
    final api = FeatureApi()
      ..libraryPlaylists = [samplePlaylist()]
      ..librarySongs = [sampleSong()];
    addTearDown(api.closeControllers);
    await pumpApp(tester, api: api);
    await tester.tap(find.text('本地歌曲'));
    await tester.pumpAndSettle();
    await tester.tap(find.byKey(const ValueKey('title-song-1')));
    await tester.pumpAndSettle();
    expect(api.calls.where((c) => c.$1 == 'library.batch'), isNotEmpty);
    final call = api.calls.lastWhere((c) => c.$1 == 'library.batch');
    expect(call.$2['playlist_id'], 'list-1');
    expect(call.$2['target'], 'song-1');
    expect(call.$2['songs'], isEmpty);
  });

  testWidgets('mobile tabs retain independent feature routes', (tester) async {
    final song = sampleSong();
    final api = FeatureApi()
      ..view = playerView(
        current: song,
        queue: [song],
        durationMs: song.durationMs,
      );
    addTearDown(api.closeControllers);
    await pumpApp(
      tester,
      api: api,
      size: const Size(430, 900),
    );
    await tester.tap(find.text('我的').last);
    await tester.pumpAndSettle();
    await tester.tap(find.text('账号与登录'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('发现').last);
    await tester.pumpAndSettle();
    expect(find.byKey(const Key('search-field')), findsOneWidget);
    await tester.tap(find.text('我的').last);
    await tester.pumpAndSettle();
    expect(find.text('账号'), findsOneWidget);
    expect(find.byKey(const Key('play-pause')), findsOneWidget);
    await tester.binding.handlePopRoute();
    await tester.pumpAndSettle();
    expect(find.text('账号与登录'), findsOneWidget);
    expect(api.pauses, 0);
  });

  testWidgets('disconnect blocks the root full player route too', (
    tester,
  ) async {
    final song = sampleSong();
    final api = FeatureApi()
      ..view = playerView(
        current: song,
        queue: [song],
        durationMs: song.durationMs,
      );
    addTearDown(api.closeControllers);
    await pumpApp(
      tester,
      api: api,
      size: const Size(430, 900),
    );
    await tester.tap(find.byKey(const Key('open-player')));
    await tester.pumpAndSettle();
    api.disconnect();
    await tester.pumpAndSettle();
    expect(find.text('播放服务已断开，播放已停止'), findsOneWidget);
    final button = tester.getCenter(find.byKey(const Key('play-pause')));
    await tester.tapAt(button);
    await tester.pump();
    expect(api.toggles, 0);
  });

  testWidgets('saved dark blue theme reaches app content and player', (
    tester,
  ) async {
    final song = sampleSong();
    final api = FeatureApi()
      ..view = playerView(
        current: song,
        queue: [song],
        durationMs: song.durationMs,
      )
      ..preferences = GUISettings(
        theme: 'dark',
        palette: 'hanpai-blue',
        accent: '',
        closeAction: 'background',
        shortcuts: {},
        window: '',
        haptics: true,
      );
    addTearDown(api.closeControllers);
    await pumpApp(tester, api: api);
    final theme = Theme.of(tester.element(find.byKey(const Key('play-pause'))));
    expect(theme.brightness, Brightness.dark);
    await tester.tap(find.text('我的').last);
    await tester.pumpAndSettle();
    await tester.tap(find.text('设置'));
    await tester.pumpAndSettle();
    expect(find.text('半拍蓝'), findsOneWidget);
    await tester.tap(find.text('配色'));
    await tester.pumpAndSettle();
    expect(find.text('选择配色'), findsOneWidget);
    expect(find.text('佐洛红'), findsOneWidget);
    expect(find.text('零拍红'), findsNothing);
    expect(find.text('寒拍蓝'), findsNothing);
    await tester.tap(find.text('佐洛红'));
    await tester.pumpAndSettle();
    expect(api.preferences.palette, 'zero-red');
    await tester.tap(find.text('主题'));
    await tester.pumpAndSettle();
    expect(find.text('选择主题'), findsOneWidget);
    await tester.tap(find.text('浅色'));
    await tester.pumpAndSettle();
    expect(api.preferences.theme, 'light');
    expect(tester.takeException(), isNull);
  });
}
