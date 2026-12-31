import 'dart:async';

import 'package:audio_service/audio_service.dart';
import 'package:flutter/foundation.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:zero_beat_core/zero_beat_core.dart';
import 'package:zero_beat_gui/core/audio_focus.dart';
import 'package:zero_beat_gui/core/interruption_policy.dart';
import 'package:zero_beat_gui/platform/android_audio.dart';
import 'package:zero_beat_gui/platform/floating_lyrics.dart';
import 'package:zero_beat_gui/shared/playback.dart';
import 'package:zero_beat_rpc/zero_beat_rpc.dart';

import 'support/fake_core.dart';
import 'support/feature_api.dart';
import 'support/samples.dart';

void main() {
  test('system stop cancels interruption resume and releases focus', () async {
    final api = FakeCoreApi();
    final policy = InterruptionPolicy()..onBegin(active: true);
    final focusChanges = <bool>[];
    final focus = AudioFocusCoordinator((active) async {
      focusChanges.add(active);
      return true;
    });
    final handler = ZeroAudioHandler(api, policy, focus);
    addTearDown(handler.shutdown);
    addTearDown(api.closeControllers);
    await focus.acquire();
    focus.interrupted = true;

    await handler.stop();

    expect(api.stops, 1);
    expect(api.pauses, 0);
    expect(api.quits, 0);
    expect(policy.shouldResume(temporary: true), isFalse);
    expect(focusChanges, [true, false]);
  });

  test('stopped snapshot leaves media service idle, pause remains ready', () {
    final api = FakeCoreApi();
    final handler = ZeroAudioHandler(
      api,
      InterruptionPolicy(),
      AudioFocusCoordinator((_) async => true),
    );
    addTearDown(handler.shutdown);
    addTearDown(api.closeControllers);
    final song = sampleSong();
    handler.publish(
      playerView(
        current: song,
        state: PlaybackStatus.valuePlaying,
        playWhenReady: true,
      ),
    );
    expect(handler.playbackState.value.playing, isTrue);
    handler.publish(
      playerView(current: song, state: PlaybackStatus.valuePaused),
    );
    expect(
      handler.playbackState.value.processingState,
      AudioProcessingState.ready,
    );
    handler.publish(playerView());
    expect(handler.mediaItem.value, isNull);
    expect(handler.playbackState.value.playing, isFalse);
    expect(
      handler.playbackState.value.processingState,
      AudioProcessingState.idle,
    );
    expect(
      handler.playbackState.value.systemActions,
      contains(MediaAction.stop),
    );
  });

  test('system play restarts retained queue after stop', () async {
    final api = FakeCoreApi();
    final handler = ZeroAudioHandler(
      api,
      InterruptionPolicy(),
      AudioFocusCoordinator((_) async => true),
    );
    addTearDown(handler.shutdown);
    addTearDown(api.closeControllers);
    handler.publish(playerView());
    await handler.play();
    expect(api.toggles, 0);
    expect(api.resumes, 1);
    handler.publish(
      playerView(current: sampleSong(), state: PlaybackStatus.valuePaused),
    );
    await handler.play();
    expect(api.toggles, 0);
    expect(api.resumes, 2);
  });

  test('media controls keep transport compact and expose restart/mode', () {
    final api = FakeCoreApi();
    final handler = ZeroAudioHandler(
      api,
      InterruptionPolicy(),
      AudioFocusCoordinator((_) async => true),
    );
    addTearDown(handler.shutdown);
    addTearDown(api.closeControllers);
    handler.publish(
      playerView(
        current: sampleSong(),
        state: PlaybackStatus.valuePaused,
        mode: PlaybackMode.valueLoopOne,
      ),
    );

    final state = handler.playbackState.value;
    expect(state.androidCompactActionIndices, [0, 1, 2]);
    expect(state.controls.take(3).map((control) => control.action).toList(), [
      MediaAction.skipToPrevious,
      MediaAction.play,
      MediaAction.skipToNext,
    ]);
    expect(
      state.controls
          .map((control) => control.customAction?.name)
          .whereType<String>(),
      containsAll([
        ZeroAudioHandler.restartAction,
        ZeroAudioHandler.cycleModeAction,
      ]),
    );
    expect(state.repeatMode, AudioServiceRepeatMode.one);
    expect(state.shuffleMode, AudioServiceShuffleMode.none);
    expect(
      state.systemActions,
      containsAll([
        MediaAction.setRepeatMode,
        MediaAction.setShuffleMode,
        MediaAction.seek,
      ]),
    );
  });

  test('restart control seeks to zero without changing play state', () async {
    final api = FakeCoreApi();
    final handler = ZeroAudioHandler(
      api,
      InterruptionPolicy(),
      AudioFocusCoordinator((_) async => true),
    );
    addTearDown(handler.shutdown);
    addTearDown(api.closeControllers);
    handler.publish(
      playerView(
        current: sampleSong(),
        state: PlaybackStatus.valuePlaying,
        positionMs: 42000,
        playWhenReady: true,
      ),
    );

    await handler.customAction(ZeroAudioHandler.restartAction);

    expect(api.seekPositions, [0]);
    expect(api.pauses, 0);
    expect(api.resumes, 0);
    expect(api.toggles, 0);
    expect(handler.playbackState.value.playing, isTrue);
  });

  test('mode control cycles list, one, shuffle and ordered', () async {
    final api = FakeCoreApi();
    final handler = ZeroAudioHandler(
      api,
      InterruptionPolicy(),
      AudioFocusCoordinator((_) async => true),
    );
    addTearDown(handler.shutdown);
    addTearDown(api.closeControllers);
    var mode = PlaybackMode.valueListLoop;
    for (final want in [
      PlaybackMode.valueLoopOne,
      PlaybackMode.valueShuffle,
      PlaybackMode.valueOrdered,
      PlaybackMode.valueListLoop,
    ]) {
      handler.publish(
        playerView(
          current: sampleSong(),
          state: PlaybackStatus.valuePaused,
          mode: mode,
        ),
      );
      await handler.customAction(ZeroAudioHandler.cycleModeAction);
      expect(api.modes.last, want.value);
      mode = want;
    }
    expect(ZeroAudioHandler.nextPlaybackMode('unexpected'), 'list_loop');
  });

  test('standard repeat and shuffle controls map onto app modes', () async {
    final api = FakeCoreApi();
    final handler = ZeroAudioHandler(
      api,
      InterruptionPolicy(),
      AudioFocusCoordinator((_) async => true),
    );
    addTearDown(handler.shutdown);
    addTearDown(api.closeControllers);

    handler.publish(playerView(mode: PlaybackMode.valueListLoop));
    await handler.setRepeatMode(AudioServiceRepeatMode.one);
    expect(api.modes, ['loop_one']);

    handler.publish(playerView(mode: PlaybackMode.valueLoopOne));
    await handler.setRepeatMode(AudioServiceRepeatMode.all);
    expect(api.modes.last, 'list_loop');

    handler.publish(playerView(mode: PlaybackMode.valueListLoop));
    await handler.setRepeatMode(AudioServiceRepeatMode.none);
    expect(api.modes.last, 'ordered');

    handler.publish(playerView(mode: PlaybackMode.valueOrdered));
    await handler.setShuffleMode(AudioServiceShuffleMode.all);
    expect(api.modes.last, 'shuffle');

    handler.publish(playerView(mode: PlaybackMode.valueShuffle));
    await handler.setShuffleMode(AudioServiceShuffleMode.none);
    expect(api.modes.last, 'ordered');

    // 标准面板关闭随机时恢复进入随机前的模式，而不是固定顺序播放。
    handler.publish(playerView(mode: PlaybackMode.valueLoopOne));
    await handler.setShuffleMode(AudioServiceShuffleMode.all);
    expect(api.modes.last, 'shuffle');
    handler.publish(playerView(mode: PlaybackMode.valueShuffle));
    await handler.setShuffleMode(AudioServiceShuffleMode.none);
    expect(api.modes.last, 'loop_one');

    // 随机状态下 repeat=none 只表示“不额外重复”，不能把随机关掉。
    handler.publish(playerView(mode: PlaybackMode.valueShuffle));
    final calls = api.modes.length;
    await handler.setRepeatMode(AudioServiceRepeatMode.none);
    expect(api.modes, hasLength(calls));

    // 标准面板可能重复上报同一模式；不要产生多余 RPC。
    handler.publish(playerView(mode: PlaybackMode.valueOrdered));
    final orderedCalls = api.modes.length;
    await handler.setShuffleMode(AudioServiceShuffleMode.none);
    expect(api.modes, hasLength(orderedCalls));
  });

  test('custom controls use dedicated restart and dynamic mode icons', () {
    final api = FakeCoreApi();
    final handler = ZeroAudioHandler(
      api,
      InterruptionPolicy(),
      AudioFocusCoordinator((_) async => true),
    );
    addTearDown(handler.shutdown);
    addTearDown(api.closeControllers);

    final cases = <(PlaybackMode, String, String)>[
      (PlaybackMode.valueListLoop, 'drawable/ic_media_mode_list_loop', '列表循环'),
      (PlaybackMode.valueLoopOne, 'drawable/ic_media_mode_loop_one', '单曲循环'),
      (PlaybackMode.valueShuffle, 'drawable/ic_media_mode_shuffle', '随机播放'),
      (PlaybackMode.valueOrdered, 'drawable/ic_media_mode_ordered', '顺序播放'),
    ];
    for (final (mode, icon, label) in cases) {
      handler.publish(
        playerView(
          current: sampleSong(),
          state: PlaybackStatus.valuePlaying,
          mode: mode,
        ),
      );
      final controls = handler.playbackState.value.controls;
      final restart = controls.firstWhere(
        (c) => c.customAction?.name == ZeroAudioHandler.restartAction,
      );
      final cycle = controls.firstWhere(
        (c) => c.customAction?.name == ZeroAudioHandler.cycleModeAction,
      );
      expect(restart.androidIcon, 'drawable/ic_media_restart');
      expect(cycle.androidIcon, icon);
      expect(cycle.label, label);
    }
  });

  test(
    'lockscreen lyrics show original line while playing and fall back on pause or toggle',
    () async {
      final api = _LyricsCoreApi(
        lyricsBySongId: {
          'song-1': LyricsResult(
            lines: [
              LyricLine(
                startMs: 5000,
                endMs: 0,
                text: '第一句原文',
                translation: 'Line 1',
                words: const [],
              ),
              LyricLine(
                startMs: 12000,
                endMs: 0,
                text: '第二句原文',
                translation: 'Line 2',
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
          ),
        },
      );
      final toggle = ValueNotifier<bool>(true);
      final handler = ZeroAudioHandler(
        api,
        InterruptionPolicy(),
        AudioFocusCoordinator((_) async => true),
        lockscreenLyrics: toggle,
      );
      addTearDown(handler.shutdown);
      addTearDown(api.closeControllers);
      addTearDown(toggle.dispose);

      handler.bindPlayback();
      await Future<void>.delayed(Duration.zero);
      final song = sampleSong(id: 'song-1', artist: '原唱歌手');
      handler.publish(
        playerView(
          current: song,
          state: PlaybackStatus.valuePlaying,
          positionMs: 1000,
          durationMs: 180000,
          playWhenReady: true,
        ),
      );
      await Future<void>.delayed(Duration.zero);

      // Before first lyric line starts, falls back to artist.
      expect(handler.mediaItem.value?.artist, '原唱歌手');

      // Entering line 1 shows original text only (no translation).
      api.emitPosition(5500, 180000);
      await Future<void>.delayed(Duration.zero);
      expect(handler.mediaItem.value?.artist, '第一句原文');

      // Advancing to line 2 updates subtitle.
      api.emitPosition(12500, 180000);
      await Future<void>.delayed(Duration.zero);
      expect(handler.mediaItem.value?.artist, '第二句原文');

      // Disabling setting immediately restores artist name.
      toggle.value = false;
      expect(handler.mediaItem.value?.artist, '原唱歌手');

      // Re-enabling restores current lyric, pausing falls back to artist.
      toggle.value = true;
      expect(handler.mediaItem.value?.artist, '第二句原文');
      handler.publish(
        playerView(
          current: song,
          state: PlaybackStatus.valuePaused,
          positionMs: 12500,
          durationMs: 180000,
        ),
      );
      expect(handler.mediaItem.value?.artist, '原唱歌手');

      // Song without synced lyrics keeps artist name.
      final noLyricSong = sampleSong(id: 'song-2', artist: '无歌词歌手');
      handler.publish(
        playerView(
          current: noLyricSong,
          state: PlaybackStatus.valuePlaying,
          positionMs: 10000,
          durationMs: 180000,
          playWhenReady: true,
        ),
      );
      await Future<void>.delayed(Duration.zero);
      expect(handler.mediaItem.value?.artist, '无歌词歌手');
    },
  );

  test(
    'desktop floating lyrics forward original + translation and clear on pause without duplicate RPCs',
    () async {
      TestWidgetsFlutterBinding.ensureInitialized();
      const channel = MethodChannel('zero_beat/floating_lyrics_test');
      final updates = <Map<String, Object?>>[];
      TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
          .setMockMethodCallHandler(channel, (call) async {
            if (call.method == 'updateLine') {
              updates.add(Map<String, Object?>.from(call.arguments as Map));
            }
            return null;
          });
      addTearDown(() {
        TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
            .setMockMethodCallHandler(channel, null);
      });

      final api = _LyricsCoreApi(
        lyricsBySongId: {
          'song-1': LyricsResult(
            lines: [
              LyricLine(
                startMs: 5000,
                endMs: 0,
                text: '第一句原文',
                translation: 'First line translation',
                words: const [],
              ),
              LyricLine(
                startMs: 12000,
                endMs: 0,
                text: '第二句原文',
                translation: 'Second line translation',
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
          ),
        },
      );
      final lockscreenToggle = ValueNotifier<bool>(true);
      final desktopToggle = ValueNotifier<bool>(true);
      final bridge = FloatingLyricsBridge.forTesting(
        channel: channel,
        supported: true,
      );
      final handler = ZeroAudioHandler(
        api,
        InterruptionPolicy(),
        AudioFocusCoordinator((_) async => true),
        lockscreenLyrics: lockscreenToggle,
        desktopLyrics: desktopToggle,
        floatingLyrics: bridge,
      );
      addTearDown(handler.shutdown);
      addTearDown(api.closeControllers);
      addTearDown(lockscreenToggle.dispose);
      addTearDown(desktopToggle.dispose);
      addTearDown(bridge.resetForTesting);

      handler.bindPlayback();
      await Future<void>.delayed(Duration.zero);
      final song = sampleSong(id: 'song-1', artist: '原唱歌手');
      handler.publish(
        playerView(
          current: song,
          state: PlaybackStatus.valuePlaying,
          positionMs: 5500,
          durationMs: 180000,
          playWhenReady: true,
        ),
      );
      await Future<void>.delayed(Duration.zero);

      // Single lyrics.get RPC shared by both lockscreen and desktop lyrics.
      expect(api.lyricsCalls, 1);
      expect(updates.last, {
        'text': '第一句原文',
        'translation': 'First line translation',
        'active': true,
        'playing': true,
      });

      // Advancing to line 2 updates both text and translation.
      api.emitPosition(12500, 180000);
      await Future<void>.delayed(Duration.zero);
      expect(updates.last, {
        'text': '第二句原文',
        'translation': 'Second line translation',
        'active': true,
        'playing': true,
      });

      // Pausing clears the floating line and marks inactive + not playing.
      handler.publish(
        playerView(
          current: song,
          state: PlaybackStatus.valuePaused,
          positionMs: 12500,
          durationMs: 180000,
        ),
      );
      await Future<void>.delayed(Duration.zero);
      expect(updates.last, {
        'text': '',
        'translation': '',
        'active': false,
        'playing': false,
      });

      // Resuming restores current line; disabling toggle clears active while keeping playing=true.
      handler.publish(
        playerView(
          current: song,
          state: PlaybackStatus.valuePlaying,
          positionMs: 12500,
          durationMs: 180000,
          playWhenReady: true,
        ),
      );
      await Future<void>.delayed(Duration.zero);
      expect(updates.last, {
        'text': '第二句原文',
        'translation': 'Second line translation',
        'active': true,
        'playing': true,
      });

      desktopToggle.value = false;
      await Future<void>.delayed(Duration.zero);
      expect(updates.last, {
        'text': '',
        'translation': '',
        'active': false,
        'playing': true,
      });
      expect(api.lyricsCalls, 1);

      // Re-enable desktop lyrics, then simulate disabling lyrics for this song
      // (BindingKind.valueNone -> empty lines + lyrics.changed).
      desktopToggle.value = true;
      await Future<void>.delayed(Duration.zero);
      expect(updates.last['text'], '第二句原文');
      expect(handler.mediaItem.value?.artist, '第二句原文');

      api.lyricsBySongId['song-1'] = LyricsResult(
        lines: const [],
        offsetMs: 0,
        offsetKey: BindingScope.valuePortable,
        source: '已关闭歌词',
        bound: true,
        degraded: false,
        hasWarning: false,
        binding: LyricBinding(
          kind: BindingKind.valueNone,
          source: const SourceID(''),
          externalId: '',
          page: 0,
          cid: BigInt.zero,
          lrclibId: BigInt.zero,
          path: '',
          songId: '',
          title: '',
          artist: '',
          durationMs: 0,
          offsetMs: 0,
          boundAt: DateTime.utc(2026, 1, 1),
        ),
        bindingKind: BindingScope.valuePortable,
      );
      api.emitChange('lyrics.changed');
      await Future<void>.delayed(Duration.zero);
      expect(handler.mediaItem.value?.artist, '原唱歌手');
      expect(updates.last, {
        'text': '',
        'translation': '',
        'active': true,
        'playing': true,
      });
    },
  );

  test(
    'media item upgrades NetEase and Bilibili covers to HTTPS with browser artHeaders',
    () async {
      final api = FeatureApi(
        sources: [
          sampleSource(
            id: 'bilibili',
            headers: const {
              'Referer': 'https://www.bilibili.com/',
              'X-Cover': 'sample',
            },
          ),
        ],
      );
      final handler = ZeroAudioHandler(
        api,
        InterruptionPolicy(),
        AudioFocusCoordinator((_) async => true),
      );
      addTearDown(handler.shutdown);
      addTearDown(api.closeControllers);

      handler.bindPlayback();
      await Future<void>.delayed(Duration.zero);
      final neteaseSong = Song(
        id: 'netease:42',
        source: SourceID.valueNetease,
        remoteId: '42',
        page: 1,
        partCount: 0,
        cid: BigInt.zero,
        title: '奇迹从来没出现',
        customTitle: '',
        artist: '乌托邦P',
        album: '专辑',
        durationMs: 262000,
        cover: 'http://p2.music.126.net/abc/123.jpg',
      );
      handler.publish(
        playerView(
          current: neteaseSong,
          state: PlaybackStatus.valuePlaying,
          playWhenReady: true,
        ),
      );

      final neteaseItem = handler.mediaItem.value!;
      expect(
        neteaseItem.artUri.toString(),
        'https://p2.music.126.net/abc/123.jpg?param=512y512',
      );
      expect(neteaseItem.artHeaders?['user-agent'], isNotEmpty);
      expect(neteaseItem.artHeaders?['user-agent'], isNot(contains('Dart')));

      final biliSong = Song(
        id: 'bili:BV1xx',
        source: SourceID.valueBilibili,
        remoteId: 'BV1xx',
        page: 1,
        partCount: 0,
        cid: BigInt.zero,
        title: 'B站音乐',
        customTitle: '',
        artist: 'UP主',
        album: '',
        durationMs: 180000,
        cover: 'http://i0.hdslb.com/bfs/archive/xyz.jpg',
      );
      handler.publish(
        playerView(
          current: biliSong,
          state: PlaybackStatus.valuePlaying,
          playWhenReady: true,
        ),
      );

      final biliItem = handler.mediaItem.value!;
      expect(
        biliItem.artUri.toString(),
        'https://i0.hdslb.com/bfs/archive/xyz.jpg',
      );
      expect(biliItem.artHeaders?['user-agent'], isNotEmpty);
      expect(neteaseItem.artHeaders?['x-cover'], isNull);
      expect(biliItem.artHeaders?['x-cover'], 'sample');
      expect(biliItem.artHeaders?['referer'], 'https://www.bilibili.com/');
    },
  );

  test(
    'buffering with playWhenReady keeps foreground playing true with zero speed',
    () async {
      final api = FakeCoreApi();
      final handler = ZeroAudioHandler(
        api,
        InterruptionPolicy(),
        AudioFocusCoordinator((_) async => true),
      );
      addTearDown(handler.shutdown);
      addTearDown(api.closeControllers);
      final song = sampleSong();

      handler.publish(
        playerView(
          current: song,
          state: PlaybackStatus.valueBuffering,
          playWhenReady: true,
        ),
      );
      expect(handler.playbackState.value.playing, isTrue);
      expect(
        handler.playbackState.value.processingState,
        AudioProcessingState.buffering,
      );
      expect(handler.playbackState.value.speed, 0);

      // Buffering while paused (playWhenReady false) must NOT stay playing.
      handler.publish(
        playerView(
          current: song,
          state: PlaybackStatus.valueBuffering,
          playWhenReady: false,
        ),
      );
      expect(handler.playbackState.value.playing, isFalse);

      // Transport skip from paused optimistically promotes foreground state.
      handler.publish(
        playerView(
          current: song,
          state: PlaybackStatus.valuePaused,
          playWhenReady: false,
        ),
      );
      expect(handler.playbackState.value.playing, isFalse);
      await handler.skipToNext();
      expect(handler.playbackState.value.playing, isTrue);
      expect(
        handler.playbackState.value.processingState,
        AudioProcessingState.buffering,
      );
      expect(api.nexts, 1);
    },
  );
}

class _LyricsCoreApi extends FakeCoreApi implements CoreFeatureTransport {
  _LyricsCoreApi({required this.lyricsBySongId});

  final Map<String, LyricsResult> lyricsBySongId;
  final _changes = StreamController<String>.broadcast();
  int lyricsCalls = 0;

  @override
  Stream<String> get changes => _changes.stream;

  void emitChange(String kind) => _changes.add(kind);

  @override
  Future<Map<String, Object?>> featureCall(
    String method,
    Map<String, Object?> params,
  ) async {
    if (method == 'lyrics.get') {
      lyricsCalls++;
      final song = params['song'] as Map<String, Object?>?;
      final id = song?['id'] as String? ?? '';
      final result = lyricsBySongId[id];
      if (result != null) return result.toJson();
      return LyricsResult(
        lines: const [],
        offsetMs: 0,
        offsetKey: BindingScope.valueAuto,
        source: '',
        bound: false,
        degraded: false,
        hasWarning: false,
        bindingKind: BindingScope.valueAuto,
      ).toJson();
    }
    return const <String, Object?>{};
  }

  @override
  Future<void> closeControllers() async {
    await _changes.close();
    await super.closeControllers();
  }
}
