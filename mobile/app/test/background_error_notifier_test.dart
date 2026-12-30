import 'package:audio_service/audio_service.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:zero_beat_core/zero_beat_core.dart';
import 'package:zero_beat_gui/core/audio_focus.dart';
import 'package:zero_beat_gui/core/interruption_policy.dart';
import 'package:zero_beat_gui/platform/android_audio.dart';
import 'package:zero_beat_gui/platform/background_error_notifier.dart';
import 'package:zero_beat_gui/shared/playback.dart';

import 'support/fake_core.dart';
import 'support/samples.dart';

void main() {
  test('foreground error does not post notification', () {
    final shown = <(String, String)>[];
    var cancels = 0;
    final notifier = BackgroundErrorNotifier(
      onShow: (title, message) => shown.add((title, message)),
      onCancel: () => cancels++,
    );
    notifier.setForeground(true);

    notifier.onPlayerView(
      playerView(
        current: sampleSong(title: '晴天'),
        state: PlaybackStatus.valuePaused,
        notice: '网络连接超时',
        noticeLevel: 'error',
      ),
    );

    expect(shown, isEmpty);
    expect(cancels, 0);
    expect(notifier.hasActiveNotification, isFalse);
  });

  test(
    'background error while playing or buffering does not post notification',
    () {
      final shown = <(String, String)>[];
      final notifier = BackgroundErrorNotifier(
        onShow: (title, message) => shown.add((title, message)),
        onCancel: () {},
      )..setForeground(false);

      // Auto-skipped to next song and already playing.
      notifier.onPlayerView(
        playerView(
          current: sampleSong(title: '下一首'),
          state: PlaybackStatus.valuePlaying,
          playWhenReady: true,
          notice: '上一首版权受限，已自动跳过',
          noticeLevel: 'error',
        ),
      );
      // Auto-skipped to next song and buffering.
      notifier.onPlayerView(
        playerView(
          current: sampleSong(title: '再下一首'),
          state: PlaybackStatus.valueBuffering,
          playWhenReady: true,
          notice: '上一首取流失败，正在切换',
          noticeLevel: 'error',
        ),
      );
      // Non-error info notice while stopped.
      notifier.onPlayerView(
        playerView(
          current: sampleSong(title: '普通提示'),
          state: PlaybackStatus.valuePaused,
          notice: '已暂停',
          noticeLevel: 'info',
        ),
      );
      // Empty error notice while stopped.
      notifier.onPlayerView(
        playerView(
          current: sampleSong(title: '空白提示'),
          state: PlaybackStatus.valueIdle,
          notice: '   ',
          noticeLevel: 'error',
        ),
      );

      expect(shown, isEmpty);
      expect(notifier.hasActiveNotification, isFalse);
    },
  );

  test(
    'background error when stopped or paused posts notification with track title and message',
    () {
      final shown = <(String, String)>[];
      final notifier = BackgroundErrorNotifier(
        onShow: (title, message) => shown.add((title, message)),
        onCancel: () {},
      )..setForeground(false);

      notifier.onPlayerView(
        playerView(
          current: sampleSong(title: '夜曲'),
          state: PlaybackStatus.valuePaused,
          notice: '登录状态已失效，请重新登录',
          noticeLevel: 'error',
        ),
      );

      expect(shown, [('播放中断 · 夜曲', '登录状态已失效，请重新登录')]);
      expect(notifier.hasActiveNotification, isTrue);

      // Without a current song, falls back to the default title.
      notifier.onPlayerView(
        playerView(
          state: PlaybackStatus.valueIdle,
          notice: '无法连接网络',
          noticeLevel: 'error',
        ),
      );

      expect(shown.last, ('播放已中断', '无法连接网络'));
    },
  );

  test(
    'repeated identical error within 60s is throttled; after 60s or different error updates',
    () {
      var now = DateTime.utc(2026, 12, 30, 12, 0, 0);
      final shown = <(String, String)>[];
      final notifier = BackgroundErrorNotifier(
        onShow: (title, message) => shown.add((title, message)),
        onCancel: () {},
        now: () => now,
      )..setForeground(false);
      final song = sampleSong(title: '晴天');

      notifier.onPlayerView(
        playerView(
          current: song,
          state: PlaybackStatus.valuePaused,
          notice: '网络超时  请重试',
          noticeLevel: 'error',
        ),
      );
      expect(shown, hasLength(1));

      // Same normalized error within 60 seconds is suppressed.
      now = now.add(const Duration(seconds: 59));
      notifier.onPlayerView(
        playerView(
          current: song,
          state: PlaybackStatus.valuePaused,
          notice: ' 网络超时 请重试 ',
          noticeLevel: 'error',
        ),
      );
      expect(shown, hasLength(1));

      // After 60 seconds, same error is allowed again.
      now = now.add(const Duration(seconds: 1));
      notifier.onPlayerView(
        playerView(
          current: song,
          state: PlaybackStatus.valuePaused,
          notice: '网络超时 请重试',
          noticeLevel: 'error',
        ),
      );
      expect(shown, hasLength(2));

      // A different error within 60 seconds immediately updates in place.
      now = now.add(const Duration(seconds: 5));
      notifier.onPlayerView(
        playerView(
          current: song,
          state: PlaybackStatus.valueIdle,
          notice: '触发风控限制，请稍后再试',
          noticeLevel: 'error',
        ),
      );
      expect(shown, hasLength(3));
      expect(shown.last, ('播放中断 · 晴天', '触发风控限制，请稍后再试'));
    },
  );

  test('returning to foreground cancels active notification', () {
    final shown = <(String, String)>[];
    var cancels = 0;
    final notifier = BackgroundErrorNotifier(
      onShow: (title, message) => shown.add((title, message)),
      onCancel: () => cancels++,
    )..setForeground(false);

    // No-op cancel when no notification is active.
    notifier.setForeground(true);
    expect(cancels, 0);

    notifier.setForeground(false);
    notifier.onPlayerView(
      playerView(
        current: sampleSong(title: '稻香'),
        state: PlaybackStatus.valuePaused,
        notice: '网络中断',
        noticeLevel: 'error',
      ),
    );
    expect(shown, hasLength(1));
    expect(notifier.hasActiveNotification, isTrue);

    notifier.setForeground(true);
    expect(cancels, 1);
    expect(notifier.hasActiveNotification, isFalse);

    // Repeated foreground calls do not double-cancel.
    notifier.setForeground(true);
    expect(cancels, 1);
  });

  test(
    'resuming playback cancels active notification and clears dedup state',
    () {
      var now = DateTime.utc(2026, 12, 30, 12, 0, 0);
      final shown = <(String, String)>[];
      var cancels = 0;
      final notifier = BackgroundErrorNotifier(
        onShow: (title, message) => shown.add((title, message)),
        onCancel: () => cancels++,
        now: () => now,
      )..setForeground(false);
      final song = sampleSong(title: '七里香');

      notifier.onPlayerView(
        playerView(
          current: song,
          state: PlaybackStatus.valuePaused,
          notice: '网络断开',
          noticeLevel: 'error',
        ),
      );
      expect(shown, hasLength(1));
      expect(notifier.hasActiveNotification, isTrue);

      now = now.add(const Duration(seconds: 10));
      notifier.onPlayerView(
        playerView(
          current: song,
          state: PlaybackStatus.valuePlaying,
          playWhenReady: true,
        ),
      );
      expect(cancels, 1);
      expect(notifier.hasActiveNotification, isFalse);

      // Same error after playback actually recovered should notify again.
      now = now.add(const Duration(seconds: 5));
      notifier.onPlayerView(
        playerView(
          current: song,
          state: PlaybackStatus.valuePaused,
          notice: '网络断开',
          noticeLevel: 'error',
        ),
      );
      expect(shown, hasLength(2));
    },
  );

  test(
    'ZeroAudioHandler reflects error subtitle when stopped and restores artist on resume',
    () {
      final shown = <(String, String)>[];
      var cancels = 0;
      final notifier = BackgroundErrorNotifier(
        onShow: (title, message) => shown.add((title, message)),
        onCancel: () => cancels++,
      )..setForeground(false);
      final api = FakeCoreApi();
      final handler = ZeroAudioHandler(
        api,
        InterruptionPolicy(),
        AudioFocusCoordinator((_) async => true),
        errorNotifier: notifier,
      );
      addTearDown(handler.shutdown);
      addTearDown(api.closeControllers);

      final song = sampleSong(title: '兰亭序', artist: '周杰伦');

      // Stopped with error: lockscreen subtitle + PlaybackState.errorMessage,
      // play control stays intact, and background notification is posted.
      handler.publish(
        playerView(
          current: song,
          state: PlaybackStatus.valuePaused,
          notice: '网络已断开，无法获取音频流',
          noticeLevel: 'error',
        ),
      );
      expect(handler.mediaItem.value?.artist, '播放失败：网络已断开，无法获取音频流');
      expect(handler.playbackState.value.errorMessage, '网络已断开，无法获取音频流');
      expect(
        handler.playbackState.value.controls
            .take(3)
            .map((c) => c.action)
            .toList(),
        [MediaAction.skipToPrevious, MediaAction.play, MediaAction.skipToNext],
      );
      expect(shown, [('播放中断 · 兰亭序', '网络已断开，无法获取音频流')]);

      // Buffering with error notice (auto-skipping/retrying) clears error subtitle.
      handler.publish(
        playerView(
          current: song,
          state: PlaybackStatus.valueBuffering,
          playWhenReady: true,
          notice: '正在重试',
          noticeLevel: 'error',
        ),
      );
      expect(handler.mediaItem.value?.artist, '周杰伦');
      expect(handler.playbackState.value.errorMessage, isNull);
      expect(shown, hasLength(1));

      // Resuming playback restores artist, clears errorMessage, and cancels notification.
      handler.publish(
        playerView(
          current: song,
          state: PlaybackStatus.valuePlaying,
          playWhenReady: true,
          notice: '网络已断开，无法获取音频流',
          noticeLevel: 'error',
        ),
      );
      expect(handler.mediaItem.value?.artist, '周杰伦');
      expect(handler.playbackState.value.errorMessage, isNull);
      expect(cancels, 1);
    },
  );
}
