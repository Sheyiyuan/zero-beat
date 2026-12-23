import 'dart:ui' as ui;

import 'package:flutter/material.dart';
import 'package:flutter/semantics.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:zero_beat_core/zero_beat_core.dart';
import 'package:zero_beat_rpc/zero_beat_rpc.dart';
import 'package:zero_beat_gui/app/semantics_ids.dart';
import 'package:zero_beat_gui/app/theme.dart';
import 'package:zero_beat_gui/features/playback_clip.dart';
import 'package:zero_beat_gui/features/settings_page.dart';
import 'package:zero_beat_gui/shared/playback.dart';
import 'package:zero_beat_gui/shared/player_bar.dart';
import 'package:zero_beat_gui/shared/seek_bar.dart';
import 'package:zero_beat_gui/shared/song_tile.dart';

import 'support/fake_core.dart';
import 'support/feature_api.dart';
import 'support/pump_app.dart';
import 'support/samples.dart';

List<SemanticsNode> findSemanticsNodesById(WidgetTester tester, String id) {
  final root = tester.binding.pipelineOwner.semanticsOwner?.rootSemanticsNode;
  if (root == null) return const [];
  final matches = <SemanticsNode>[];
  void visit(SemanticsNode node) {
    if (node.isMergedIntoParent) return;
    if (node.getSemanticsData().identifier == id) {
      matches.add(node);
    }
    if (node.mergeAllDescendantsIntoThisNode) return;
    node.visitChildren((child) {
      visit(child);
      return true;
    });
  }

  visit(root);
  return matches;
}

SemanticsNode findSingleSemanticsNodeById(WidgetTester tester, String id) {
  final matches = findSemanticsNodesById(tester, id);
  expect(
    matches,
    hasLength(1),
    reason:
        'Expected exactly 1 SemanticsNode with identifier "$id", '
        'found ${matches.length}.',
  );
  return matches.single;
}

List<String> customActionLabels(SemanticsNode node) {
  final ids = node.getSemanticsData().customSemanticsActionIds;
  if (ids == null) return const [];
  return [
    for (final id in ids)
      if (CustomSemanticsAction.getAction(id)?.label case final label?) label,
  ];
}

void performCustomActionByLabel(
  WidgetTester tester,
  SemanticsNode node,
  String label,
) {
  final ids = node.getSemanticsData().customSemanticsActionIds ?? const <int>[];
  int? targetId;
  for (final id in ids) {
    if (CustomSemanticsAction.getAction(id)?.label == label) {
      targetId = id;
      break;
    }
  }
  expect(
    targetId,
    isNotNull,
    reason:
        'CustomSemanticsAction "$label" not found on node '
        '"${node.getSemanticsData().identifier}" '
        '(available: ${customActionLabels(node)}).',
  );
  tester.binding.pipelineOwner.semanticsOwner!.performAction(
    node.id,
    SemanticsAction.customAction,
    targetId,
  );
}

bool isSemanticsSelected(SemanticsNode node) {
  return node.getSemanticsData().flagsCollection.isSelected ==
      ui.Tristate.isTrue;
}

class _AccessibilityFeatureApi extends FeatureApi {
  _AccessibilityFeatureApi({PlayerView? view, LyricsResult? lyrics})
    : lyricsResult =
          lyrics ??
          LyricsResult(
            lines: [
              LyricLine(
                startMs: 0,
                endMs: 0,
                text: '第一句歌词',
                translation: '',
                words: const [],
              ),
              LyricLine(
                startMs: 10000,
                endMs: 0,
                text: '第二句歌词',
                translation: 'Line two',
                words: const [],
              ),
              LyricLine(
                startMs: 25000,
                endMs: 0,
                text: '第三句歌词',
                translation: '',
                words: const [],
              ),
            ],
            offsetMs: 0,
            offsetKey: BindingScope.valueAuto,
            source: 'netease',
            bound: false,
            degraded: false,
            hasWarning: false,
            bindingKind: BindingScope.valueAuto,
          ) {
    if (view != null) {
      this.view = view;
    }
  }

  final LyricsResult lyricsResult;
  GUISettings guiSettings = defaultGUISettings();

  @override
  Future<Map<String, Object?>> featureCall(
    String method,
    Map<String, Object?> params,
  ) async {
    switch (method) {
      case 'lyrics.get':
        return lyricsResult.toJson();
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
        return guiSettings.toJson();
      case 'settings.gui.set':
        guiSettings = GUISettings.fromJson(
          Map<String, Object?>.from(params['settings'] as Map),
        );
        return {};
      default:
        return super.featureCall(method, params);
    }
  }
}

void main() {
  testWidgets(
    'SeekBar commits accessibility increase without locking external updates',
    (tester) async {
      final semantics = tester.ensureSemantics();
      try {
        final seekCalls = <int>[];
        Future<void> pumpSeekBar(int positionMs) async {
          await tester.pumpWidget(
            MaterialApp(
              theme: buildZeroTheme(),
              home: Scaffold(
                body: Center(
                  child: SeekBar(
                    positionMs: positionMs,
                    durationMs: 180000,
                    onSeek: seekCalls.add,
                  ),
                ),
              ),
            ),
          );
        }

        await pumpSeekBar(30000);

        final seekNode = findSingleSemanticsNodeById(
          tester,
          SemanticsIds.playerSeek,
        );
        final initialData = seekNode.getSemanticsData();
        expect(initialData.identifier, SemanticsIds.playerSeek);
        expect(initialData.value, '0:30 / 3:00');
        expect(initialData.hasAction(SemanticsAction.increase), isTrue);

        // Direct accessibility increase invokes Slider.onChanged without
        // onChangeStart/onChangeEnd.
        tester.binding.pipelineOwner.semanticsOwner!.performAction(
          seekNode.id,
          SemanticsAction.increase,
        );
        await tester.pump();

        expect(seekCalls, hasLength(1));
        expect(seekCalls.single, greaterThan(30000));
        expect(seekCalls.single, lessThanOrEqualTo(180000));

        // After the settle timeout, external playback ticks must still drive the
        // slider (confirming _drag was never left locked).
        await tester.pump(const Duration(milliseconds: 650));
        await pumpSeekBar(120000);

        expect(tester.widget<Slider>(find.byType(Slider)).value, 120000.0);
        final updatedNode = findSingleSemanticsNodeById(
          tester,
          SemanticsIds.playerSeek,
        );
        expect(updatedNode.getSemanticsData().value, '2:00 / 3:00');
        expect(tester.takeException(), isNull);
      } finally {
        semantics.dispose();
      }
    },
  );

  testWidgets('mini player bar exposes stable IDs and custom skip actions', (
    tester,
  ) async {
    final semantics = tester.ensureSemantics();
    try {
      final song1 = sampleSong(id: 'song-1', title: '第一首', artist: '歌手甲');
      final song2 = sampleSong(id: 'song-2', title: '第二首', artist: '歌手乙');
      final api = FakeCoreApi(
        view: playerView(
          current: song1,
          queue: [song1, song2],
          index: 0,
          durationMs: 180000,
          positionMs: 30000,
          state: PlaybackStatus.valuePlaying,
          playWhenReady: true,
        ),
      );
      addTearDown(api.closeControllers);

      await pumpApp(tester, api: api);

      final miniBar = findSingleSemanticsNodeById(
        tester,
        SemanticsIds.playerMiniBar,
      );
      final openNode = findSingleSemanticsNodeById(
        tester,
        SemanticsIds.playerOpen,
      );
      expect(openNode.getSemanticsData().label, contains('第一首'));
      findSingleSemanticsNodeById(tester, SemanticsIds.playerRestart);
      findSingleSemanticsNodeById(tester, SemanticsIds.playerPlayPause);
      findSingleSemanticsNodeById(tester, SemanticsIds.playerQueue);

      final actions = customActionLabels(miniBar);
      expect(actions, containsAll(['上一首', '下一首']));

      performCustomActionByLabel(tester, miniBar, '下一首');
      await tester.pump();
      expect(api.nexts, 1);
      expect(tester.takeException(), isNull);
    } finally {
      semantics.dispose();
    }
  });

  testWidgets(
    'full player and queue sheet expose stable IDs, mode value, and active item',
    (tester) async {
      final semantics = tester.ensureSemantics();
      try {
        final song1 = sampleSong(id: 'song-1', title: '当前曲目', artist: '歌手甲');
        final song2 = sampleSong(id: 'song-2', title: '下一曲目', artist: '歌手乙');
        final api = FakeCoreApi(
          view: playerView(
            current: song1,
            queue: [song1, song2],
            index: 0,
            durationMs: 180000,
            positionMs: 45000,
            mode: PlaybackMode.valueListLoop,
            state: PlaybackStatus.valuePlaying,
            playWhenReady: true,
          ),
        );
        addTearDown(api.closeControllers);

        await pumpApp(tester, api: api, size: const Size(430, 960));

        await tester.tap(find.byKey(const Key('open-player')));
        await tester.pumpAndSettle();

        findSingleSemanticsNodeById(tester, SemanticsIds.playerPrev);
        findSingleSemanticsNodeById(tester, SemanticsIds.playerNext);
        final modeNode = findSingleSemanticsNodeById(
          tester,
          SemanticsIds.playerMode,
        );
        expect(modeNode.getSemanticsData().value, '列表循环');
        findSingleSemanticsNodeById(tester, SemanticsIds.playerSeek);
        findSingleSemanticsNodeById(tester, SemanticsIds.playerVolumeToggle);
        expect(
          findSemanticsNodesById(tester, SemanticsIds.playerVolume),
          isEmpty,
        );
        expect(
          findSemanticsNodesById(tester, SemanticsIds.playerVolumeMute),
          isEmpty,
        );
        findSingleSemanticsNodeById(tester, SemanticsIds.playerLyrics);
        findSingleSemanticsNodeById(tester, SemanticsIds.playerContent);
        findSingleSemanticsNodeById(tester, SemanticsIds.playerQueue);
        findSingleSemanticsNodeById(tester, SemanticsIds.playerMore);
        // Without an active clip, the clip pill stays hidden and editing lives
        // inside the More sheet.
        expect(findSemanticsNodesById(tester, SemanticsIds.playerClip), isEmpty);

        await tester.tap(find.text('音量'));
        await tester.pumpAndSettle();
        findSingleSemanticsNodeById(tester, SemanticsIds.playerVolume);
        findSingleSemanticsNodeById(tester, SemanticsIds.playerVolumeMute);

        await tester.tap(find.text('音量'));
        await tester.pumpAndSettle();
        expect(
          findSemanticsNodesById(tester, SemanticsIds.playerVolume),
          isEmpty,
        );

        await tester.tap(find.byTooltip('歌曲操作'));
        await tester.pumpAndSettle();
        expect(find.byKey(const ValueKey('song-menu-clip')), findsOneWidget);
        expect(find.text('片段编辑'), findsOneWidget);
        await tester.binding.handlePopRoute();
        await tester.pumpAndSettle();

        final container = ProviderScope.containerOf(
          tester.element(find.byType(NowPlayingBody)),
          listen: false,
        );
        container
            .read(clipUiOverrideProvider.notifier)
            .set(song1.id, null, 10000, 60000);
        await tester.pumpAndSettle();
        final clipNode = findSingleSemanticsNodeById(
          tester,
          SemanticsIds.playerClip,
        );
        expect(clipNode.getSemanticsData().label, contains('片段 0:10–1:00'));

        await tester.tap(find.byKey(const Key('now-playing-collapse')));
        await tester.pumpAndSettle();

        await tester.tap(find.byKey(const Key('queue-button')));
        await tester.pumpAndSettle();

        findSingleSemanticsNodeById(tester, SemanticsIds.queueSheet);
        findSingleSemanticsNodeById(tester, SemanticsIds.queueClear);

        final currentQueueItem = findSingleSemanticsNodeById(
          tester,
          SemanticsIds.queueItem(song1.id),
        );
        expect(isSemanticsSelected(currentQueueItem), isTrue);
        expect(currentQueueItem.getSemanticsData().label, contains('正在播放'));
        expect(customActionLabels(currentQueueItem), contains('从队列移除'));
        expect(
          findSemanticsNodesById(tester, SemanticsIds.songItem(song1.id)),
          isEmpty,
        );

        final nextQueueItem = findSingleSemanticsNodeById(
          tester,
          SemanticsIds.queueItem(song2.id),
        );
        expect(isSemanticsSelected(nextQueueItem), isFalse);
        expect(nextQueueItem.getSemanticsData().label, isNot(contains('正在播放')));
        expect(tester.takeException(), isNull);
      } finally {
        semantics.dispose();
      }
    },
  );

  testWidgets(
    'navigation, playlist row, and song tile expose state and non-swipe removal',
    (tester) async {
      final semantics = tester.ensureSemantics();
      try {
        final playlist = samplePlaylist(id: 'pl-1', title: '我的歌单', count: 2);
        final song1 = sampleSong(id: 'song-1', title: '正在播的歌', artist: '歌手甲');
        final song2 = sampleSong(id: 'song-2', title: '队列里的歌', artist: '歌手乙');
        final api =
            FakeCoreApi(
                view: playerView(
                  current: song1,
                  queue: [song1, song2],
                  index: 0,
                  durationMs: 180000,
                  state: PlaybackStatus.valuePlaying,
                  playWhenReady: true,
                ),
              )
              ..libraryPlaylists = [playlist]
              ..librarySongs = [song1, song2];
        addTearDown(api.closeControllers);

        await pumpApp(tester, api: api);

        findSingleSemanticsNodeById(tester, SemanticsIds.navLibrary);
        findSingleSemanticsNodeById(tester, SemanticsIds.navDiscover);
        findSingleSemanticsNodeById(tester, SemanticsIds.navMine);

        final playlistNode = findSingleSemanticsNodeById(
          tester,
          SemanticsIds.playlistItem(playlist.id),
        );
        expect(customActionLabels(playlistNode), contains('更多操作'));

        await tester.tap(find.text('我的歌单'));
        await tester.pumpAndSettle();

        final currentSongNode = findSingleSemanticsNodeById(
          tester,
          SemanticsIds.songItem(song1.id),
        );
        expect(currentSongNode.getSemanticsData().label, contains('正在播放'));
        expect(isSemanticsSelected(currentSongNode), isTrue);
        expect(customActionLabels(currentSongNode), contains('从歌单移除'));

        final otherSongNode = findSingleSemanticsNodeById(
          tester,
          SemanticsIds.songItem(song2.id),
        );
        expect(otherSongNode.getSemanticsData().label, isNot(contains('正在播放')));
        expect(isSemanticsSelected(otherSongNode), isFalse);

        final firstSongTile = find.byWidgetPredicate(
          (widget) => widget is SongTile && widget.song.id == song1.id,
        );
        await tester.tap(
          find.descendant(of: firstSongTile, matching: find.byTooltip('歌曲操作')),
        );
        await tester.pumpAndSettle();

        expect(find.text('从当前歌单移除'), findsOneWidget);
        expect(tester.takeException(), isNull);
      } finally {
        semantics.dispose();
      }
    },
  );

  testWidgets('lyrics page marks only the active lyric line as selected', (
    tester,
  ) async {
    final semantics = tester.ensureSemantics();
    try {
      final song = sampleSong(id: 'song-lyric', title: '歌词测试曲');
      final api = _AccessibilityFeatureApi(
        view: playerView(
          current: song,
          queue: [song],
          index: 0,
          durationMs: 180000,
          positionMs: 12000,
          state: PlaybackStatus.valuePlaying,
          playWhenReady: true,
        ),
      );
      addTearDown(api.closeControllers);

      await pumpApp(tester, api: api, size: const Size(430, 960));

      await tester.tap(find.byKey(const Key('open-player')));
      await tester.pumpAndSettle();
      await tester.tap(find.text('歌词'));
      await tester.pumpAndSettle();

      final line0 = findSingleSemanticsNodeById(
        tester,
        SemanticsIds.lyricsLine(0),
      );
      final line1 = findSingleSemanticsNodeById(
        tester,
        SemanticsIds.lyricsLine(1),
      );
      final line2 = findSingleSemanticsNodeById(
        tester,
        SemanticsIds.lyricsLine(2),
      );
      expect(isSemanticsSelected(line0), isFalse);
      expect(isSemanticsSelected(line1), isTrue);
      expect(isSemanticsSelected(line2), isFalse);

      api.emitPosition(26000, 180000);
      await tester.pumpAndSettle();

      expect(
        isSemanticsSelected(
          findSingleSemanticsNodeById(tester, SemanticsIds.lyricsLine(1)),
        ),
        isFalse,
      );
      expect(
        isSemanticsSelected(
          findSingleSemanticsNodeById(tester, SemanticsIds.lyricsLine(2)),
        ),
        isTrue,
      );
      expect(tester.takeException(), isNull);
    } finally {
      semantics.dispose();
    }
  });

  testWidgets(
    'connection gate freezes underlying semantics when disconnected',
    (tester) async {
      final semantics = tester.ensureSemantics();
      try {
        final api = FakeCoreApi(
          view: playerView(
            current: sampleSong(),
            durationMs: 180000,
            state: PlaybackStatus.valuePlaying,
            playWhenReady: true,
          ),
        );
        addTearDown(api.closeControllers);

        await pumpApp(tester, api: api);

        findSingleSemanticsNodeById(tester, SemanticsIds.navLibrary);
        findSingleSemanticsNodeById(tester, SemanticsIds.playerPlayPause);
        expect(
          findSemanticsNodesById(tester, SemanticsIds.connectionGate),
          isEmpty,
        );

        api.disconnect();
        await tester.pumpAndSettle();

        findSingleSemanticsNodeById(tester, SemanticsIds.connectionGate);
        findSingleSemanticsNodeById(tester, SemanticsIds.connectionReconnect);
        expect(
          findSemanticsNodesById(tester, SemanticsIds.navLibrary),
          isEmpty,
        );
        expect(
          findSemanticsNodesById(tester, SemanticsIds.navDiscover),
          isEmpty,
        );
        expect(findSemanticsNodesById(tester, SemanticsIds.navMine), isEmpty);
        expect(
          findSemanticsNodesById(tester, SemanticsIds.playerMiniBar),
          isEmpty,
        );
        expect(
          findSemanticsNodesById(tester, SemanticsIds.playerPlayPause),
          isEmpty,
        );
        expect(tester.takeException(), isNull);
      } finally {
        semantics.dispose();
      }
    },
  );

  testWidgets(
    'discover, mine, and settings pages expose all key stable semantics IDs',
    (tester) async {
      final semantics = tester.ensureSemantics();
      try {
        final api = _AccessibilityFeatureApi();
        addTearDown(api.closeControllers);

        await pumpApp(tester, api: api, size: const Size(430, 1200));

        await tester.tap(
          find.descendant(
            of: find.byType(NavigationBar),
            matching: find.text('发现'),
          ),
        );
        await tester.pumpAndSettle();

        findSingleSemanticsNodeById(tester, SemanticsIds.discoverSearch);
        findSingleSemanticsNodeById(tester, SemanticsIds.discoverRadio);

        await tester.tap(
          find.descendant(
            of: find.byType(NavigationBar),
            matching: find.text('我的'),
          ),
        );
        await tester.pumpAndSettle();

        findSingleSemanticsNodeById(tester, SemanticsIds.mineDownloads);
        findSingleSemanticsNodeById(tester, SemanticsIds.mineSync);
        findSingleSemanticsNodeById(tester, SemanticsIds.mineAccounts);
        findSingleSemanticsNodeById(tester, SemanticsIds.mineSettings);
        findSingleSemanticsNodeById(tester, SemanticsIds.mineVersion);

        await tester.tap(find.text('设置'));
        await tester.pumpAndSettle();

        findSingleSemanticsNodeById(tester, SemanticsIds.settingsThemeMode);
        findSingleSemanticsNodeById(tester, SemanticsIds.settingsAccent);
        findSingleSemanticsNodeById(tester, SemanticsIds.settingsHaptics);
        findSingleSemanticsNodeById(tester, SemanticsIds.settingsQuality);
        findSingleSemanticsNodeById(tester, SemanticsIds.settingsLocalOnly);
        findSingleSemanticsNodeById(
          tester,
          SemanticsIds.settingsLockscreenLyrics,
        );
        findSingleSemanticsNodeById(tester, SemanticsIds.settingsLyricStyle);
        // Auto loudness is hidden on devices without loudnorm support.
        expect(
          findSemanticsNodesById(tester, SemanticsIds.settingsLoudness),
          isEmpty,
        );
        expect(tester.takeException(), isNull);
      } finally {
        semantics.dispose();
      }
    },
  );
}
