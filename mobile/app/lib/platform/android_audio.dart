import 'dart:async';

import 'package:audio_service/audio_service.dart';
import 'package:audio_session/audio_session.dart';
import 'package:flutter/foundation.dart';
import 'package:zero_beat_core/zero_beat_core.dart';
import 'package:zero_beat_rpc/zero_beat_rpc.dart';

import '../core/interruption_policy.dart';
import '../core/audio_focus.dart';
import '../shared/cover_art.dart';
import '../shared/playback.dart';
import 'background_error_notifier.dart';
import 'floating_lyrics.dart';
import 'mobile_prefs.dart';

/// Notification and headset controls. Every transport call goes to [CoreApi].
class ZeroAudioHandler extends BaseAudioHandler with SeekHandler {
  ZeroAudioHandler(
    this.api,
    this.policy,
    this.focus, {
    ValueListenable<bool>? lockscreenLyrics,
    ValueListenable<bool>? desktopLyrics,
    FloatingLyricsBridge? floatingLyrics,
    BackgroundErrorNotifier? errorNotifier,
  }) : _lockscreenLyricsListenable = lockscreenLyrics,
       _desktopLyricsListenable = desktopLyrics,
       _floatingLyrics = floatingLyrics,
       _errorNotifier = errorNotifier ?? BackgroundErrorNotifier.instance {
    if (lockscreenLyrics != null) {
      _lockscreenLyricsEnabled = lockscreenLyrics.value;
      lockscreenLyrics.addListener(_onLockscreenLyricsPreferenceChanged);
    }
    if (desktopLyrics != null) {
      _desktopLyricsEnabled = desktopLyrics.value;
      desktopLyrics.addListener(_onDesktopLyricsPreferenceChanged);
    }
  }

  /// 自定义媒体动作名，和 [customAction] 的分支一一对应。
  static const restartAction = 'restart';
  static const cycleModeAction = 'cycle_mode';

  // Android 13 起系统媒体面板会从 PlaybackState 读取自定义动作（具体显示
  // 位置由系统决定）；Android 12 及更早的 MediaStyle 通知不会把自定义动作
  // 渲染成按钮，只能显示标准传输动作。把两个自定义动作放在上一首/播放/
  // 下一首之后，并显式固定 compact 索引，旧系统的锁屏和通知不会因此丢掉
  // 最常用的三个按钮。自定义矢量图标由 res/raw/keep.xml 保护不被 R8 裁剪。
  static final _restartControl = MediaControl.custom(
    name: restartAction,
    label: '从头播放',
    androidIcon: 'drawable/ic_media_restart',
  );
  static final _modeListLoopControl = MediaControl.custom(
    name: cycleModeAction,
    label: '列表循环',
    androidIcon: 'drawable/ic_media_mode_list_loop',
  );
  static final _modeLoopOneControl = MediaControl.custom(
    name: cycleModeAction,
    label: '单曲循环',
    androidIcon: 'drawable/ic_media_mode_loop_one',
  );
  static final _modeShuffleControl = MediaControl.custom(
    name: cycleModeAction,
    label: '随机播放',
    androidIcon: 'drawable/ic_media_mode_shuffle',
  );
  static final _modeOrderedControl = MediaControl.custom(
    name: cycleModeAction,
    label: '顺序播放',
    androidIcon: 'drawable/ic_media_mode_ordered',
  );

  static MediaControl _cycleModeControlFor(String mode) => switch (mode) {
    'loop_one' => _modeLoopOneControl,
    'shuffle' => _modeShuffleControl,
    'ordered' => _modeOrderedControl,
    _ => _modeListLoopControl,
  };

  CoreApi api;
  AudioFocusCoordinator focus;
  InterruptionPolicy policy;
  final ValueListenable<bool>? _lockscreenLyricsListenable;
  final ValueListenable<bool>? _desktopLyricsListenable;
  final FloatingLyricsBridge? _floatingLyrics;
  final BackgroundErrorNotifier _errorNotifier;
  bool _lockscreenLyricsEnabled = true;
  bool _desktopLyricsEnabled = false;

  bool get _needsLyrics => _lockscreenLyricsEnabled || _desktopLyricsEnabled;

  PlayerView? _view;
  String? _modeBeforeShuffle;
  StreamSubscription<PlayerView>? _states;
  StreamSubscription<PlaybackClock>? _positions;
  StreamSubscription<String>? _changes;
  int _anchorMs = 0;
  DateTime _anchorAt = DateTime.fromMillisecondsSinceEpoch(0);
  bool _anchorPlaying = false;
  int _notifiedDurationMs = 0;
  StreamSubscription<void>? _noisy;
  StreamSubscription<AudioInterruptionEvent>? _interruptions;

  // Synced lyrics state for MediaSession lockscreen/notification subtitle.
  String _lyricsSongId = '';
  int _lyricsGen = 0;
  int _lyricsOffsetMs = 0;
  List<LyricLine> _lyricsLines = const <LyricLine>[];
  String _publishedArtist = '';
  String _publishedTitle = '';
  String _publishedSongId = '';
  int _publishedDurationMs = -1;

  void _onLockscreenLyricsPreferenceChanged() {
    final enabled = _lockscreenLyricsListenable?.value ?? true;
    setLockscreenLyricsEnabled(enabled);
  }

  void _onDesktopLyricsPreferenceChanged() {
    final enabled = _desktopLyricsListenable?.value ?? false;
    setDesktopLyricsEnabled(enabled);
  }

  /// Toggles live lyrics display on the MediaSession card (falls back to artist
  /// name when disabled, paused, or when no synced lyrics exist).
  void setLockscreenLyricsEnabled(bool enabled) {
    if (_lockscreenLyricsEnabled == enabled) return;
    _lockscreenLyricsEnabled = enabled;
    final view = _view;
    if (view == null) return;
    final song = view.snapshot.current;
    if (song == null) return;
    if (enabled && _lyricsSongId != song.id) {
      _requestLyrics(song);
    }
    _emitMediaItem(song, view, _livePositionMs());
  }

  /// Toggles live lyrics forwarding to the native floating desktop overlay.
  void setDesktopLyricsEnabled(bool enabled) {
    if (_desktopLyricsEnabled == enabled) return;
    _desktopLyricsEnabled = enabled;
    final view = _view;
    final song = view?.snapshot.current;
    if (!enabled || view == null || song == null) {
      _emitFloatingLyric(song, view, 0);
      return;
    }
    if (_lyricsSongId != song.id) {
      _requestLyrics(song);
    }
    _emitFloatingLyric(song, view, _livePositionMs());
  }

  Map<SourceID, Map<String, String>> _coverHeaders = const {};

  Future<void> _loadCoverHeaders(CoreApi owner) async {
    try {
      final sources = await owner.sources();
      if (!identical(api, owner)) return;
      _coverHeaders = {
        for (final source in sources) source.id: source.coverHeaders,
      };
      final view = _view;
      final song = view?.snapshot.current;
      if (view != null &&
          song != null &&
          _coverHeaders[song.source]?.isNotEmpty == true) {
        _publishedSongId = '';
        _emitMediaItem(song, view, _livePositionMs());
      }
    } catch (_) {
      // Keep the default user agent if metadata isn't available.
    }
  }

  void bindPlayback() {
    _states ??= api.states.listen(publish);
    _positions ??= api.positions.listen(_notePosition);
    final currentApi = api;
    if (_changes == null && currentApi is CoreFeatureTransport) {
      unawaited(_loadCoverHeaders(currentApi));
      _changes = currentApi.changes.listen((kind) {
        if (kind == 'all.changed') unawaited(_loadCoverHeaders(currentApi));
        if (kind == 'lyrics.changed' || kind == 'all.changed') {
          final song = _view?.snapshot.current;
          if (song != null && _needsLyrics) {
            _lyricsSongId = '';
            _requestLyrics(song);
          }
        }
      });
    }
    unawaited(api.playerState().then(publish, onError: (_) {}));
  }

  Future<void> rebind(CoreApi next) async {
    await _states?.cancel();
    await _positions?.cancel();
    await _changes?.cancel();
    _states = null;
    _positions = null;
    _changes = null;
    _lyricsSongId = '';
    _lyricsLines = const <LyricLine>[];
    _lyricsGen++;
    _coverHeaders = const {};
    api = next;
    bindPlayback();
  }

  void _run(Future<void> action) {
    unawaited(action.catchError((Object _) {}));
  }

  Future<void> bindSession(AudioSession session) async {
    await _noisy?.cancel();
    await _interruptions?.cancel();
    _noisy = session.becomingNoisyEventStream.listen((_) {
      policy.blockResume();
      focus.interrupted = false;
      _run(focus.release());
      _run(api.pause());
    });
    _interruptions = session.interruptionEventStream.listen((event) {
      final temporary =
          event.type == AudioInterruptionType.pause ||
          event.type == AudioInterruptionType.duck;
      if (event.begin) {
        if (!focus.interrupted) policy.onBegin(active: _active);
        focus.interrupted = temporary;
        if (!temporary) policy.blockResume();
        _run(api.pause());
        return;
      }
      focus.interrupted = false;
      if (policy.shouldResume(temporary: temporary)) {
        _run(api.resume());
      } else {
        _run(focus.release());
      }
    });
  }

  bool get _active {
    final view = _view;
    if (view == null) return false;
    return view.playWhenReady ||
        view.snapshot.state == PlaybackStatus.valuePlaying;
  }

  int _livePositionMs() {
    if (!_anchorPlaying) return _anchorMs;
    final elapsed = DateTime.now().difference(_anchorAt).inMilliseconds;
    return _anchorMs + (elapsed > 0 ? elapsed : 0);
  }

  void _requestLyrics(Song song) {
    final currentApi = api;
    _lyricsSongId = song.id;
    _lyricsLines = const <LyricLine>[];
    _lyricsOffsetMs = 0;
    final gen = ++_lyricsGen;
    if (currentApi is! CoreFeatureTransport) return;
    unawaited(
      currentApi
          .lyrics(song)
          .then((result) {
            if (gen != _lyricsGen) return;
            final current = _view?.snapshot.current;
            if (current == null || current.id != song.id) return;
            _lyricsLines = result.lines;
            _lyricsOffsetMs = result.offsetMs;
            final pos = _livePositionMs();
            if (_lockscreenLyricsEnabled) {
              _emitMediaItem(current, _view!, pos);
            }
            if (_desktopLyricsEnabled) {
              _emitFloatingLyric(current, _view!, pos);
            }
          })
          .catchError((Object _) {}),
    );
  }

  LyricLine? _lyricEntryAt(int positionMs) {
    if (_lyricsLines.isEmpty) return null;
    var idx = -1;
    for (var i = 0; i < _lyricsLines.length; i++) {
      if (_lyricsLines[i].startMs + _lyricsOffsetMs <= positionMs) {
        idx = i;
      }
    }
    if (idx < 0) return null;
    return _lyricsLines[idx];
  }

  String _lyricLineAt(int positionMs) =>
      _lyricEntryAt(positionMs)?.text.trim() ?? '';

  void _emitFloatingLyric(Song? song, PlayerView? view, int positionMs) {
    final bridge = _floatingLyrics;
    if (bridge == null) return;
    final playing =
        view != null &&
        view.snapshot.state == PlaybackStatus.valuePlaying &&
        song != null;
    final active = _desktopLyricsEnabled && playing;
    if (!active) {
      unawaited(
        bridge.updateLine(
          text: '',
          translation: '',
          active: false,
          playing: playing,
        ),
      );
      return;
    }
    final line = _lyricsSongId == song.id ? _lyricEntryAt(positionMs) : null;
    unawaited(
      bridge.updateLine(
        text: line?.text.trim() ?? '',
        translation: line?.translation.trim() ?? '',
        active: true,
        playing: true,
      ),
    );
  }

  static String? _stoppedErrorSubtitle(PlayerView view) {
    final state = view.snapshot.state;
    if (state == PlaybackStatus.valuePlaying ||
        state == PlaybackStatus.valueBuffering) {
      return null;
    }
    if (view.noticeLevel != 'error') return null;
    var text = BackgroundErrorNotifier.normalizeErrorMessage(view.notice);
    if (text.isEmpty) return null;
    for (final prefix in const ['播放失败：', '播放失败:']) {
      if (text.startsWith(prefix)) {
        text = text.substring(prefix.length).trim();
        break;
      }
    }
    if (text.isEmpty) return null;
    const maxChars = 40;
    final runes = text.runes.toList(growable: false);
    if (runes.length <= maxChars) return text;
    return '${String.fromCharCodes(runes.take(maxChars - 1))}…';
  }

  void _emitMediaItem(Song song, PlayerView view, int positionMs) {
    final stoppedError = _stoppedErrorSubtitle(view);
    final playing = view.snapshot.state == PlaybackStatus.valuePlaying;
    final lyric = (_lockscreenLyricsEnabled && playing && _lyricsSongId == song.id)
        ? _lyricLineAt(positionMs)
        : '';
    final artist = stoppedError != null
        ? '播放失败：$stoppedError'
        : (lyric.isNotEmpty ? lyric : song.artist);
    final title = songDisplayTitle(song);
    final durationMs = view.snapshot.durationMs;
    if (_publishedSongId == song.id &&
        _publishedTitle == title &&
        _publishedArtist == artist &&
        _publishedDurationMs == durationMs) {
      return;
    }
    _publishedSongId = song.id;
    _publishedTitle = title;
    _publishedArtist = artist;
    _publishedDurationMs = durationMs;
    final coverUrl = coverImageUrl(song.cover, edge: 512);
    final cover = Uri.tryParse(coverUrl);
    final hasCover = cover != null && cover.hasScheme;
    mediaItem.add(
      MediaItem(
        id: song.id,
        title: title,
        artist: artist,
        album: song.album,
        duration: Duration(milliseconds: durationMs),
        artUri: hasCover ? cover : null,
        artHeaders: hasCover
            ? coverImageHeaders(_coverHeaders[song.source] ?? const {})
            : null,
      ),
    );
  }

  void _notePosition(PlaybackClock clock) {
    final view = _view;
    if (view == null) return;
    final song = view.snapshot.current;
    if (song != null) {
      if (_lockscreenLyricsEnabled) {
        _emitMediaItem(song, view, clock.positionMs);
      }
      if (_desktopLyricsEnabled) {
        _emitFloatingLyric(song, view, clock.positionMs);
      }
    }
    final elapsed = DateTime.now().difference(_anchorAt).inMilliseconds;
    final expected = _anchorPlaying ? _anchorMs + elapsed : _anchorMs;
    final durationChanged = clock.durationMs != _notifiedDurationMs;
    if ((clock.positionMs - expected).abs() < 1500 && !durationChanged) return;
    _notifiedDurationMs = clock.durationMs;
    _anchor(clock.positionMs, _anchorPlaying);
    playbackState.add(
      playbackState.value.copyWith(
        updatePosition: Duration(milliseconds: clock.positionMs),
        speed: _anchorPlaying ? 1 : 0,
      ),
    );
  }

  void _anchor(int positionMs, bool playing) {
    _anchorMs = positionMs;
    _anchorAt = DateTime.now();
    _anchorPlaying = playing;
  }

  void publish(PlayerView view) {
    _view = view;
    _errorNotifier.onPlayerView(view);
    final stoppedError = _stoppedErrorSubtitle(view);
    final song = view.snapshot.current;
    if (song != null) {
      if (_needsLyrics && _lyricsSongId != song.id) {
        _requestLyrics(song);
      }
      _emitMediaItem(song, view, view.snapshot.positionMs);
      _emitFloatingLyric(song, view, view.snapshot.positionMs);
    } else {
      _lyricsSongId = '';
      _lyricsLines = const <LyricLine>[];
      _lyricsGen++;
      _publishedSongId = '';
      _publishedTitle = '';
      _publishedArtist = '';
      _publishedDurationMs = -1;
      mediaItem.add(null);
      _emitFloatingLyric(null, view, 0);
    }
    final state = view.snapshot.state;
    final actuallyPlaying = state == PlaybackStatus.valuePlaying;
    final buffering = state == PlaybackStatus.valueBuffering;
    // 切歌解析与缓冲期间（playWhenReady == true）必须维持 playing: true，
    // 否则 audio_service 在 androidStopForegroundOnPause=true 下会立刻调用
    // stopForeground() 并释放 WakeLock，导致 Android 15+/HyperOS 的 netpolicy
    // 瞬间将进程切入 APP_BACKGROUND 断网，进而让下一首取流 DNS 秒报 no such host。
    final keepForeground = actuallyPlaying || (buffering && view.playWhenReady);
    _notifiedDurationMs = view.snapshot.durationMs;
    _anchor(view.snapshot.positionMs, actuallyPlaying);
    final mode = view.snapshot.mode.value;
    playbackState.add(
      playbackState.value.copyWith(
        controls: [
          MediaControl.skipToPrevious,
          keepForeground ? MediaControl.pause : MediaControl.play,
          MediaControl.skipToNext,
          _restartControl,
          _cycleModeControlFor(mode),
        ],
        // 旧版 Android 只认前三个 compact 按钮；固定成上一首/播放/下一首，
        // 防止新增的自定义动作在通知栏把播放键挤出去。
        androidCompactActionIndices: const [0, 1, 2],
        systemActions: const {
          MediaAction.stop,
          MediaAction.seek,
          MediaAction.seekForward,
          MediaAction.seekBackward,
          // 标准重复/随机模式让 Android 13+ 的系统面板可以显示原生循环/随机
          // 控件；应用自己的四模式切换另由 cycleModeAction 精确处理。
          MediaAction.setRepeatMode,
          MediaAction.setShuffleMode,
        },
        repeatMode: _repeatModeFor(mode),
        shuffleMode: _shuffleModeFor(mode),
        processingState: state == PlaybackStatus.valueIdle
            ? AudioProcessingState.idle
            : buffering
            ? AudioProcessingState.buffering
            : AudioProcessingState.ready,
        playing: keepForeground,
        errorMessage: stoppedError,
        updatePosition: Duration(milliseconds: view.snapshot.positionMs),
        speed: actuallyPlaying ? 1 : 0,
      ),
    );
  }

  void _promoteForegroundForTransport() {
    if (playbackState.value.playing) return;
    if (_view?.snapshot.current == null) return;
    playbackState.add(
      playbackState.value.copyWith(
        playing: true,
        processingState: AudioProcessingState.buffering,
        errorMessage: null,
        speed: 0,
      ),
    );
  }

  @override
  Future<void> play() {
    policy.noteUserTransport();
    focus.interrupted = false;
    _promoteForegroundForTransport();
    return api.resume();
  }

  @override
  Future<void> pause() {
    policy.noteUserTransport();
    focus.interrupted = false;
    return api.pause();
  }

  @override
  Future<void> stop() async {
    policy.noteUserTransport();
    focus.interrupted = false;
    try {
      await api.stop();
    } finally {
      await focus.release();
    }
  }

  @override
  Future<void> skipToNext() {
    policy.noteUserTransport();
    focus.interrupted = false;
    _promoteForegroundForTransport();
    return api.next();
  }

  @override
  Future<void> skipToPrevious() {
    policy.noteUserTransport();
    focus.interrupted = false;
    _promoteForegroundForTransport();
    return api.previous();
  }

  @override
  Future<void> seek(Duration position) {
    policy.noteUserTransport();
    focus.interrupted = false;
    return api.seek(position.inMilliseconds);
  }

  @override
  Future<dynamic> customAction(
    String name, [
    Map<String, dynamic>? extras,
  ]) async {
    switch (name) {
      case restartAction:
        // 从头播放只 seek 到 0，不调用 pause/resume，保持当前播放状态。
        policy.noteUserTransport();
        focus.interrupted = false;
        return api.seek(0);
      case cycleModeAction:
        policy.noteUserTransport();
        focus.interrupted = false;
        return _cycleMode();
    }
    return super.customAction(name, extras);
  }

  Future<void> _cycleMode() async {
    var view = _view;
    if (view == null) {
      view = await api.playerState();
      publish(view);
    }
    await api.setMode(nextPlaybackMode(view.snapshot.mode.value));
  }

  @override
  Future<void> setRepeatMode(AudioServiceRepeatMode repeatMode) async {
    // Android 的重复模式是独立属性；应用只有四个互斥模式，因此一次写入
    // 会明确落到其中一个模式。随机开启时系统仍可单独关闭随机。
    switch (repeatMode) {
      case AudioServiceRepeatMode.one:
        await _setMode('loop_one');
      case AudioServiceRepeatMode.all:
        await _setMode('list_loop');
      case AudioServiceRepeatMode.none:
        // 随机是一种独立的应用模式；系统同时把 repeat 设为 none 时不应
        // 把随机关掉，只有非随机状态才落到“顺序播放”。
        if (_view?.snapshot.mode.value != 'shuffle') {
          await _setMode('ordered');
        }
      case AudioServiceRepeatMode.group:
        break;
    }
  }

  @override
  Future<void> setShuffleMode(AudioServiceShuffleMode shuffleMode) async {
    switch (shuffleMode) {
      case AudioServiceShuffleMode.all:
        await _setMode('shuffle');
      case AudioServiceShuffleMode.none:
        if (_view?.snapshot.mode.value == 'shuffle') {
          // 标准面板只是关闭随机；恢复进入随机前的模式，拿不到就回列表循环。
          await _setMode(_modeBeforeShuffle ?? 'list_loop');
        }
      case AudioServiceShuffleMode.group:
        break;
    }
  }

  Future<void> _setMode(String mode) async {
    final current = _view?.snapshot.mode.value;
    if (current == mode) return;
    if (mode == 'shuffle' && current != null) {
      _modeBeforeShuffle = current;
    }
    policy.noteUserTransport();
    focus.interrupted = false;
    await api.setMode(mode);
  }

  static String nextPlaybackMode(String mode) => switch (mode) {
    'list_loop' => 'loop_one',
    'loop_one' => 'shuffle',
    'shuffle' => 'ordered',
    _ => 'list_loop',
  };

  static AudioServiceRepeatMode _repeatModeFor(String mode) => switch (mode) {
    'loop_one' => AudioServiceRepeatMode.one,
    'ordered' || 'shuffle' => AudioServiceRepeatMode.none,
    _ => AudioServiceRepeatMode.all,
  };

  static AudioServiceShuffleMode _shuffleModeFor(String mode) =>
      mode == 'shuffle'
      ? AudioServiceShuffleMode.all
      : AudioServiceShuffleMode.none;

  Future<void> shutdown() async {
    _lockscreenLyricsListenable?.removeListener(
      _onLockscreenLyricsPreferenceChanged,
    );
    _desktopLyricsListenable?.removeListener(
      _onDesktopLyricsPreferenceChanged,
    );
    _emitFloatingLyric(null, null, 0);
    _errorNotifier.cancel();
    await _states?.cancel();
    await _positions?.cancel();
    await _changes?.cancel();
    _states = null;
    _positions = null;
    _changes = null;
    _lyricsGen++;
    await _noisy?.cancel();
    await _interruptions?.cancel();
    await focus.close();
    playbackState.add(
      playbackState.value.copyWith(
        playing: false,
        processingState: AudioProcessingState.idle,
      ),
    );
  }
}

Future<ZeroAudioHandler> startAndroidAudio({
  required CoreApi api,
  required InterruptionPolicy policy,
  required AudioFocusCoordinator focus,
}) async {
  final prefs = await MobilePrefs.load();
  syncMobilePrefNotifiers(prefs);
  FloatingLyricsBridge.instance.attach();
  final session = await AudioSession.instance;
  await session.configure(const AudioSessionConfiguration.music());
  final handler = await AudioService.init(
    builder: () => ZeroAudioHandler(
      api,
      policy,
      focus,
      lockscreenLyrics: lockscreenLyricsEnabled,
      desktopLyrics: desktopLyricsEnabledNotifier,
      floatingLyrics: FloatingLyricsBridge.instance,
    ),
    config: const AudioServiceConfig(
      androidNotificationChannelId: 'dev.sheyiyuan.zero_beat_gui.playback',
      androidNotificationChannelName: '零拍播放',
      androidNotificationChannelDescription: '播放与切歌',
      androidStopForegroundOnPause: true,
    ),
  );
  handler.bindPlayback();
  await handler.bindSession(session);
  return handler;
}
