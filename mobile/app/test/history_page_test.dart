import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:zero_beat_core/zero_beat_core.dart';
import 'package:zero_beat_gui/features/history_page.dart';
import 'package:zero_beat_gui/shared/playback.dart';
import 'package:zero_beat_rpc/zero_beat_rpc.dart';

import 'support/feature_api.dart';
import 'support/pump_app.dart';
import 'support/samples.dart';

class _HistoryFeatureApi extends FeatureApi {
  _HistoryFeatureApi({
    this.recentDeduped = const [],
    this.recentStream = const [],
    this.events = const [],
    this.statsByRange = const {},
  });

  final List<Map<String, Object?>> recentDeduped;
  final List<Map<String, Object?>> recentStream;
  final List<Map<String, Object?>> events;
  final Map<String, Map<String, Object?>> statsByRange;

  final List<Map<String, Object?>> recentCalls = [];
  final List<Map<String, Object?>> eventsCalls = [];
  final List<Map<String, Object?>> statsCalls = [];
  int restartCalls = 0;

  @override
  Future<Map<String, Object?>> featureCall(
    String method,
    Map<String, Object?> params,
  ) async {
    switch (method) {
      case RpcMethod.historyRecent:
        recentCalls.add(Map<String, Object?>.from(params));
        final dedupe = params['dedupe'] != false;
        return {'items': dedupe ? recentDeduped : recentStream};
      case RpcMethod.historyEvents:
        eventsCalls.add(Map<String, Object?>.from(params));
        return {'items': events};
      case RpcMethod.historyStats:
        statsCalls.add(Map<String, Object?>.from(params));
        final sinceMs = (params['since_ms'] as num?)?.toInt() ?? 0;
        if (sinceMs == 0) {
          return statsByRange['all'] ?? _sampleStatsJson();
        }
        final ageDays =
            (DateTime.now().millisecondsSinceEpoch - sinceMs) /
            Duration.millisecondsPerDay;
        if (ageDays <= 10) {
          return statsByRange['7d'] ?? _sampleStatsJson(totalPlays: 5);
        }
        return statsByRange['30d'] ?? _sampleStatsJson(totalPlays: 12);
      case RpcMethod.videoParts:
        return {
          'source': 'bilibili',
          'external_id': 'BV1xx411c7mD',
          'title': '多P合集标题',
          'total_parts': 2,
          'parts': [
            {
              'source': 'bilibili',
              'external_id': 'BV1xx411c7mD',
              'page': 1,
              'total_parts': 2,
              'cid': '101',
              'title': '多P合集标题',
              'part_title': '第一集',
              'song_title': '多P合集标题 / 第一集',
              'artist': 'UP主甲',
              'duration_ms': 120000,
              'cover': '',
              'fetched_at': 0,
            },
            {
              'source': 'bilibili',
              'external_id': 'BV1xx411c7mD',
              'page': 2,
              'total_parts': 2,
              'cid': '102',
              'title': '多P合集标题',
              'part_title': '第二集',
              'song_title': '多P合集标题 / 第二集',
              'artist': 'UP主甲',
              'duration_ms': 150000,
              'cover': '',
              'fetched_at': 0,
            },
          ],
        };
      case 'player.restart':
        restartCalls += 1;
        return {};
      default:
        return super.featureCall(method, params);
    }
  }
}

Map<String, Object?> _recentEntryJson({
  required String playId,
  required Song song,
  int startedAt = 0,
  int endedAt = 0,
  int playedMs = 175000,
  String endReason = 'completed',
  int playCount = 4,
  int replayCount = 0,
  bool switchedRepeatOne = false,
  bool afterRestart = false,
}) {
  final ts = endedAt > 0
      ? endedAt
      : DateTime.now()
            .subtract(const Duration(minutes: 5))
            .millisecondsSinceEpoch;
  return {
    'play_id': playId,
    'session_id': 'sess-1',
    'song': song.toJson(),
    'playlist_id': 'pl-1',
    'origin': 'playlist',
    'started_at': startedAt > 0 ? startedAt : ts - 180000,
    'ended_at': ts,
    'played_ms': playedMs,
    'duration_ms': song.durationMs,
    'end_reason': endReason,
    'play_count': playCount,
    'replay_count': replayCount,
    'pause_count': 0,
    'seek_count': 0,
    'switched_repeat_one': switchedRepeatOne,
    'after_restart': afterRestart,
    'device_id': 'dev-1',
  };
}

Map<String, Object?> _eventJson({
  required String id,
  required String eventType,
  String songTitle = '测试曲目',
  String songArtist = '歌手甲',
  int positionMs = 0,
  Map<String, Object?> payload = const {},
}) {
  return {
    'id': id,
    'ts': DateTime.now().millisecondsSinceEpoch,
    'session_id': 'sess-1',
    'play_id': 'play-1',
    'device_id': 'dev-1',
    'client': 'mobile',
    'event_type': eventType,
    'song_id': 'song-1',
    'playlist_id': 'pl-1',
    'position_ms': positionMs,
    'duration_ms': 200000,
    'song_title': songTitle,
    'song_artist': songArtist,
    'song_source': 'bilibili',
    'payload': payload,
  };
}

Map<String, Object?> _sampleStatsJson({
  int totalPlays = 24,
  int totalPlayedMs = 5400000,
  int completedCount = 18,
  int skippedCount = 4,
  int interruptedCount = 2,
  int replayCount = 5,
  int repeatOneSwitches = 3,
  int uniqueSongs = 9,
}) {
  return {
    'since_ms': 0,
    'until_ms': DateTime.now().millisecondsSinceEpoch,
    'total_plays': totalPlays,
    'total_played_ms': totalPlayedMs,
    'completed_count': completedCount,
    'skipped_count': skippedCount,
    'interrupted_count': interruptedCount,
    'replay_count': replayCount,
    'repeat_one_switches': repeatOneSwitches,
    'unique_songs': uniqueSongs,
    'top_songs': [
      {
        'song_id': 'top-song-1',
        'title': '原曲名甲',
        'custom_title': '最爱循环曲',
        'artist': 'UP主甲',
        'source': 'bilibili',
        'play_count': 11,
        'played_ms': 2400000,
        'completed_count': 9,
        'replay_count': 3,
      },
      {
        'song_id': 'top-song-2',
        'title': '单曲乙',
        'custom_title': '',
        'artist': '歌手乙',
        'source': 'netease',
        'play_count': 7,
        'played_ms': 1500000,
        'completed_count': 6,
        'replay_count': 1,
      },
    ],
    'top_artists': [
      {
        'artist': 'UP主甲',
        'play_count': 14,
        'played_ms': 3000000,
        'unique_songs': 4,
      },
      {
        'artist': '歌手乙',
        'play_count': 10,
        'played_ms': 2400000,
        'unique_songs': 5,
      },
    ],
    'by_source': {'bilibili': 15, 'netease': 6, 'local': 3},
    'by_event_type': {'play_start': totalPlays},
  };
}

void main() {
  testWidgets(
    'library and mine entries open HistoryPage without adding a bottom tab',
    (tester) async {
      final song = sampleSong(id: 'song-a', title: '最近听过');
      final api = _HistoryFeatureApi(
        recentDeduped: [_recentEntryJson(playId: 'p-1', song: song)],
      )..libraryPlaylists = [samplePlaylist(id: 'pl-1', title: '常听歌单', count: 1)];
      addTearDown(api.closeControllers);

      await pumpApp(tester, api: api, size: const Size(430, 900));

      // Bottom navigation stays at 3 destinations.
      expect(
        find.descendant(
          of: find.byType(NavigationBar),
          matching: find.byType(NavigationDestination),
        ),
        findsNWidgets(3),
      );

      // Open from Library top card.
      await tester.tap(find.byKey(const Key('library-history-entry')));
      await tester.pumpAndSettle();
      expect(find.byType(HistoryPage), findsOneWidget);
      expect(find.text('最近听过'), findsOneWidget);

      // Navigate back and open from Mine page.
      await tester.binding.handlePopRoute();
      await tester.pumpAndSettle();
      await tester.tap(
        find.descendant(
          of: find.byType(NavigationBar),
          matching: find.text('我的'),
        ),
      );
      await tester.pumpAndSettle();

      await tester.tap(find.byKey(const Key('mine-history-entry')));
      await tester.pumpAndSettle();
      expect(find.byType(HistoryPage), findsOneWidget);
      expect(find.byKey(const Key('history-tab-recent')), findsOneWidget);
      expect(find.byKey(const Key('history-tab-timeline')), findsOneWidget);
      expect(find.byKey(const Key('history-tab-stats')), findsOneWidget);
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets(
    'recent tab supports alias, [NP] parts sheet, dedupe/stream switch, and tap-to-play',
    (tester) async {
      final multiPartSong = sampleSong(
        id: 'bili:BV1xx411c7mD:1',
        title: '原始视频标题',
        customTitle: '自定义别名曲',
        artist: 'UP主甲',
        source: SourceID.valueBilibili,
        remoteId: 'BV1xx411c7mD',
        partCount: 3,
      );
      final streamSong = sampleSong(
        id: 'song-stream',
        title: '流水专属曲',
        artist: '歌手乙',
      );
      final api =
          _HistoryFeatureApi(
              recentDeduped: [
                _recentEntryJson(
                  playId: 'p-dedupe-1',
                  song: multiPartSong,
                  playCount: 7,
                  switchedRepeatOne: true,
                ),
              ],
              recentStream: [
                _recentEntryJson(
                  playId: 'p-stream-1',
                  song: streamSong,
                  playedMs: 95000,
                  endReason: 'interrupted',
                  replayCount: 2,
                  afterRestart: true,
                ),
              ],
            )
            ..libraryPlaylists = [
              samplePlaylist(id: 'pl-1', title: '歌单', count: 1),
            ];
      addTearDown(api.closeControllers);

      await pumpApp(tester, api: api, size: const Size(430, 900));
      await tester.tap(find.byKey(const Key('library-history-entry')));
      await tester.pumpAndSettle();

      expect(api.recentCalls.length, 1);
      expect(api.recentCalls.first['dedupe'], isTrue);
      expect(find.text('自定义别名曲'), findsOneWidget);
      expect(find.text('[3P]'), findsOneWidget);
      expect(find.textContaining('累计 7 次'), findsOneWidget);

      // Tap [3P] pill opens video parts sheet without starting playback.
      await tester.tap(find.byKey(ValueKey('song-parts-${multiPartSong.id}')));
      await tester.pumpAndSettle();
      expect(find.byKey(const Key('video-parts-sheet')), findsOneWidget);
      expect(find.text('第一集'), findsOneWidget);
      await tester.binding.handlePopRoute();
      await tester.pumpAndSettle();

      // Tap song row plays the song.
      await tester.tap(find.text('自定义别名曲'));
      await tester.pumpAndSettle();
      expect(api.played, [multiPartSong.id]);

      // Switch to playback stream mode.
      await tester.tap(find.byKey(const Key('history-mode-stream')));
      await tester.pumpAndSettle();
      expect(api.recentCalls.length, 2);
      expect(api.recentCalls.last['dedupe'], isFalse);
      expect(find.text('流水专属曲'), findsOneWidget);
      expect(find.textContaining('硬退出中断'), findsOneWidget);
      expect(find.textContaining('重播 ×2'), findsOneWidget);
      expect(find.textContaining('重启续播'), findsOneWidget);
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets(
    'timeline tab renders Chinese labels for all event kinds and filters by category',
    (tester) async {
      final api =
          _HistoryFeatureApi(
              events: [
                _eventJson(
                  id: 'e-1',
                  eventType: 'session_interrupted',
                  songTitle: '中断的歌',
                  positionMs: 65000,
                  payload: {'played_ms': 60000},
                ),
                _eventJson(
                  id: 'e-2',
                  eventType: 'resume',
                  songTitle: '续播的歌',
                  positionMs: 65000,
                  payload: {'after_restart': true},
                ),
                _eventJson(
                  id: 'e-3',
                  eventType: 'mode_change',
                  songTitle: '循环的歌',
                  payload: {'from': 'list_loop', 'to': 'repeat_one'},
                ),
                _eventJson(
                  id: 'e-4',
                  eventType: 'queue_add',
                  songTitle: '排队歌曲',
                  payload: {'action': 'enqueue'},
                ),
                _eventJson(
                  id: 'e-5',
                  eventType: 'song_hide',
                  songTitle: '隐藏歌曲',
                ),
                _eventJson(
                  id: 'e-6',
                  eventType: 'alias_set',
                  songTitle: '原名曲',
                  payload: {'custom_title': '新名字', 'cleared': false},
                ),
                _eventJson(
                  id: 'e-7',
                  eventType: 'clip_edit',
                  songTitle: '片段曲',
                  payload: {'start_ms': 15000, 'end_ms': 90000},
                ),
              ],
            )
            ..libraryPlaylists = [
              samplePlaylist(id: 'pl-1', title: '歌单', count: 1),
            ];
      addTearDown(api.closeControllers);

      await pumpApp(tester, api: api, size: const Size(430, 960));
      await tester.tap(find.byKey(const Key('library-history-entry')));
      await tester.pumpAndSettle();

      // Switch to Timeline tab.
      await tester.tap(find.byKey(const Key('history-tab-timeline')));
      await tester.pumpAndSettle();

      expect(api.eventsCalls.length, 1);
      expect(find.text('硬退出中断'), findsOneWidget);
      expect(find.text('暂停重启续播'), findsOneWidget);
      expect(find.text('切换单曲循环'), findsOneWidget);
      expect(find.text('加入播放队列'), findsOneWidget);
      expect(find.text('本地隐藏'), findsOneWidget);

      // Filter by Queue.
      await tester.tap(find.byKey(const ValueKey('history-filter-queue')));
      await tester.pumpAndSettle();
      expect(find.text('加入播放队列'), findsOneWidget);
      expect(find.text('硬退出中断'), findsNothing);
      expect(find.text('本地隐藏'), findsNothing);

      // Filter by Library.
      await tester.tap(find.byKey(const ValueKey('history-filter-library')));
      await tester.pumpAndSettle();
      expect(find.text('本地隐藏'), findsOneWidget);
      expect(find.text('设置歌名别名'), findsOneWidget);
      expect(find.text('编辑播放片段'), findsOneWidget);
      expect(find.text('加入播放队列'), findsNothing);
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets(
    'stats tab displays metrics, switches time ranges with sinceMs, and plays top songs',
    (tester) async {
      final api =
          _HistoryFeatureApi(
              statsByRange: {
                'all': _sampleStatsJson(
                  totalPlays: 24,
                  totalPlayedMs: 5400000,
                  completedCount: 18,
                  interruptedCount: 2,
                  replayCount: 5,
                  repeatOneSwitches: 3,
                ),
                '7d': _sampleStatsJson(
                  totalPlays: 6,
                  totalPlayedMs: 1200000,
                  completedCount: 6,
                  interruptedCount: 0,
                  replayCount: 1,
                  repeatOneSwitches: 2,
                ),
                '30d': _sampleStatsJson(
                  totalPlays: 15,
                  totalPlayedMs: 3600000,
                  completedCount: 12,
                  interruptedCount: 1,
                  replayCount: 3,
                  repeatOneSwitches: 2,
                ),
              },
            )
            ..libraryPlaylists = [
              samplePlaylist(id: 'pl-1', title: '歌单', count: 1),
            ];
      addTearDown(api.closeControllers);

      await pumpApp(tester, api: api, size: const Size(430, 1000));
      await tester.tap(find.byKey(const Key('library-history-entry')));
      await tester.pumpAndSettle();

      await tester.tap(find.byKey(const Key('history-tab-stats')));
      await tester.pumpAndSettle();

      expect(api.statsCalls.length, 1);
      expect(api.statsCalls.first['since_ms'], isNull);
      expect(find.text('1 小时 30 分'), findsOneWidget);
      expect(find.text('24 次'), findsOneWidget);
      expect(find.text('完播率 75%'), findsOneWidget);
      expect(find.text('切单曲循环'), findsOneWidget);
      expect(find.text('从头重播'), findsOneWidget);
      expect(find.text('硬退出中断'), findsOneWidget);
      expect(find.byKey(const Key('stats-source-distribution')), findsOneWidget);
      expect(find.text('最爱循环曲'), findsOneWidget);
      expect(find.text('UP主甲'), findsOneWidget);

      // Tap Top song plays by songId.
      await tester.tap(find.byKey(const ValueKey('stats-top-song-top-song-1')));
      await tester.pumpAndSettle();
      expect(api.played, ['top-song-1']);

      // Switch to 7 days.
      await tester.tap(find.byKey(const ValueKey('history-stats-range-7d')));
      await tester.pumpAndSettle();
      expect(api.statsCalls.length, 2);
      expect((api.statsCalls.last['since_ms'] as int), greaterThan(0));
      expect(find.text('6 次'), findsOneWidget);
      expect(find.text('完播率 100%'), findsOneWidget);

      // Switch to 30 days.
      await tester.tap(find.byKey(const ValueKey('history-stats-range-30d')));
      await tester.pumpAndSettle();
      expect(api.statsCalls.length, 3);
      expect((api.statsCalls.last['since_ms'] as int), greaterThan(0));
      expect(find.text('15 次'), findsOneWidget);
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets('RestartButton uses player.restart when CoreFeatureTransport is available', (
    tester,
  ) async {
    final song = sampleSong();
    final api = _HistoryFeatureApi()
      ..view = playerView(
        current: song,
        queue: [song],
        durationMs: song.durationMs,
        positionMs: 35000,
        state: PlaybackStatus.valuePlaying,
        playWhenReady: true,
      );
    addTearDown(api.closeControllers);

    await pumpApp(tester, api: api, size: const Size(430, 900));
    await tester.tap(find.byKey(const Key('player-bar-restart')));
    await tester.pumpAndSettle();

    expect(api.restartCalls, 1);
    expect(api.seekPositions, isEmpty);
    expect(tester.takeException(), isNull);
  });
}
