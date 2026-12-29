import 'package:test/test.dart';
import 'package:zero_beat_rpc/zero_beat_rpc.dart';

class _HistoryApi implements CoreApi, CoreFeatureTransport {
  final List<(String, Map<String, Object?>)> calls = [];

  @override
  Future<Map<String, Object?>> featureCall(
    String method,
    Map<String, Object?> params,
  ) async {
    calls.add((method, params));
    switch (method) {
      case RpcMethod.historyRecent:
        return {
          'dedupe': params['dedupe'] ?? true,
          'total': 1,
          'items': [
            {
              'play_id': 'play-101',
              'session_id': 'sess-1',
              'song': {
                'id': 'netease:1001:1',
                'source': 'netease',
                'remote_id': '1001',
                'page': 1,
                'part_count': 1,
                'cid': '0',
                'title': '夜曲',
                'custom_title': '夜曲别名',
                'artist': '周杰伦',
                'album': '十一月的萧邦',
                'duration_ms': 226000,
                'cover': 'https://example.com/cover.jpg',
                'added_at': null,
              },
              'playlist_id': 'pl-fav',
              'origin': 'playlist',
              'started_at': 1700000000000,
              'ended_at': 1700000226000,
              'played_ms': 226000,
              'duration_ms': 226000,
              'end_reason': 'completed',
              'play_count': 4,
              'replay_count': 2,
              'pause_count': 1,
              'seek_count': 3,
              'switched_repeat_one': true,
              'after_restart': true,
              'device_id': 'android-dev',
            },
          ],
        };
      case RpcMethod.historyEvents:
        return {
          'total': 1,
          'items': [
            {
              'id': 'ev-101',
              'ts': 1700000010000,
              'session_id': 'sess-1',
              'play_id': 'play-101',
              'device_id': 'android-dev',
              'client': 'mobile',
              'event_type': 'replay',
              'song_id': 'netease:1001:1',
              'playlist_id': 'pl-fav',
              'position_ms': 10000,
              'duration_ms': 226000,
              'song_title': '夜曲',
              'song_artist': '周杰伦',
              'song_source': 'netease',
              'payload': {'from_ms': 10000},
            },
          ],
        };
      case RpcMethod.historyStats:
        return {
          'since_ms': 1700000000000,
          'until_ms': 1700009000000,
          'total_plays': 12,
          'total_played_ms': 2400000,
          'completed_count': 9,
          'skipped_count': 2,
          'interrupted_count': 1,
          'replay_count': 3,
          'repeat_one_switches': 2,
          'unique_songs': 5,
          'top_songs': [
            {
              'song_id': 'netease:1001:1',
              'title': '夜曲',
              'custom_title': '夜曲别名',
              'artist': '周杰伦',
              'source': 'netease',
              'play_count': 4,
              'played_ms': 900000,
              'completed_count': 3,
              'replay_count': 2,
            },
          ],
          'top_artists': [
            {
              'artist': '周杰伦',
              'play_count': 8,
              'played_ms': 1700000,
              'unique_songs': 3,
            },
          ],
          'by_source': {'netease': 9, 'bilibili': 3},
          'by_event_type': {'play_start': 12, 'replay': 3},
        };
    }
    throw UnsupportedError('unexpected method: $method');
  }

  @override
  dynamic noSuchMethod(Invocation invocation) => super.noSuchMethod(invocation);
}

void main() {
  test('history RPC methods dispatch parameters and decode responses', () async {
    final api = _HistoryApi();

    final recent = await api.historyRecent(limit: 20, offset: 5, dedupe: false);
    expect(recent.length, 1);
    final entry = recent.single;
    expect(entry.playId, 'play-101');
    expect(entry.song.id, 'netease:1001:1');
    expect(entry.song.customTitle, '夜曲别名');
    expect(entry.song.durationMs, 226000);
    expect(entry.playCount, 4);
    expect(entry.replayCount, 2);
    expect(entry.pauseCount, 1);
    expect(entry.seekCount, 3);
    expect(entry.switchedRepeatOne, isTrue);
    expect(entry.afterRestart, isTrue);
    expect(entry.deviceId, 'android-dev');

    final events = await api.historyEvents(
      limit: 30,
      offset: 2,
      songId: 'netease:1001:1',
      playId: 'play-101',
      eventType: 'replay',
      sinceMs: 1700000000000,
      untilMs: 1700009000000,
    );
    expect(events.length, 1);
    final ev = events.single;
    expect(ev.id, 'ev-101');
    expect(ev.client, 'mobile');
    expect(ev.eventType, 'replay');
    expect(ev.payload['from_ms'], 10000);

    final stats = await api.historyStats(
      sinceMs: 1700000000000,
      untilMs: 1700009000000,
      topLimit: 15,
    );
    expect(stats.totalPlays, 12);
    expect(stats.totalPlayedMs, 2400000);
    expect(stats.completedCount, 9);
    expect(stats.skippedCount, 2);
    expect(stats.interruptedCount, 1);
    expect(stats.replayCount, 3);
    expect(stats.repeatOneSwitches, 2);
    expect(stats.uniqueSongs, 5);
    expect(stats.topSongs.single.displayTitle, '夜曲别名');
    expect(stats.topSongs.single.completedCount, 3);
    expect(stats.topSongs.single.replayCount, 2);
    expect(stats.topArtists.single.artist, '周杰伦');
    expect(stats.topArtists.single.uniqueSongs, 3);
    expect(stats.bySource['netease'], 9);
    expect(stats.byEventType['replay'], 3);

    expect(api.calls.map((c) => c.$1).toList(), [
      'history.recent',
      'history.events',
      'history.stats',
    ]);
    expect(api.calls[0].$2, {'limit': 20, 'offset': 5, 'dedupe': false});
    expect(api.calls[1].$2, {
      'limit': 30,
      'offset': 2,
      'song_id': 'netease:1001:1',
      'play_id': 'play-101',
      'event_type': 'replay',
      'since_ms': 1700000000000,
      'until_ms': 1700009000000,
    });
    expect(api.calls[2].$2, {
      'since_ms': 1700000000000,
      'until_ms': 1700009000000,
      'top_limit': 15,
    });

    expect(timeoutFor(RpcMethod.historyRecent), const Duration(seconds: 20));
    expect(timeoutFor(RpcMethod.historyEvents), const Duration(seconds: 20));
    expect(timeoutFor(RpcMethod.historyStats), const Duration(seconds: 20));
  });
}
