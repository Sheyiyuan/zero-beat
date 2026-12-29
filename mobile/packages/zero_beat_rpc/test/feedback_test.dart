import 'package:test/test.dart';
import 'package:zero_beat_core/zero_beat_core.dart';
import 'package:zero_beat_rpc/zero_beat_rpc.dart';

class _FeedbackApi implements CoreApi, CoreFeatureTransport {
  final List<(String, Map<String, Object?>)> calls = [];

  @override
  Future<Map<String, Object?>> featureCall(
    String method,
    Map<String, Object?> params,
  ) async {
    calls.add((method, params));
    switch (method) {
      case RpcMethod.playerLike:
        final songMap = params['song'] as Map<String, Object?>?;
        final id =
            songMap?['id']?.toString() ??
            params['song_id']?.toString() ??
            'netease:501:1';
        return {
          'song_id': id,
          'liked': params['like'] ?? true,
          if (songMap != null) 'song': songMap,
        };
      case RpcMethod.playerLikeStatus:
        final songMap = params['song'] as Map<String, Object?>?;
        final id =
            songMap?['id']?.toString() ??
            params['song_id']?.toString() ??
            'netease:501:1';
        return {'song_id': id, 'liked': true, 'supported': true};
      case RpcMethod.playerFmTrash:
        final songMap = params['song'] as Map<String, Object?>?;
        final id =
            songMap?['id']?.toString() ??
            params['song_id']?.toString() ??
            'netease:501:1';
        final skip = params['skip'] != false;
        return {
          'song_id': id,
          'trashed': true,
          'skipped': skip,
          'started': skip,
          'request_id': skip ? 42 : 0,
          'fm_source': 'netease',
        };
    }
    throw UnsupportedError('unexpected method: $method');
  }

  @override
  dynamic noSuchMethod(Invocation invocation) => super.noSuchMethod(invocation);
}

Song _sampleSong() => Song(
  id: 'netease:501:1',
  source: SourceID.valueNetease,
  remoteId: '501',
  page: 1,
  partCount: 0,
  cid: BigInt.zero,
  title: 'FM 漫游曲',
  customTitle: '',
  artist: '示例歌手',
  album: '示例专辑',
  durationMs: 210000,
  cover: '',
);

Map<String, Object?> _emptySnapshotJson() => {
  'queue': const <Object>[],
  'index': 0,
  'current': null,
  'state': 'idle',
  'position_ms': 0,
  'duration_ms': 0,
  'mode': 'list_loop',
  'volume': 0.8,
  'comp_db': 0,
  'song_comp_db': 0,
  'auto_gain': false,
  'muted': false,
  'awaiting': false,
  'request_id': 0,
  'quality': 'auto',
};

void main() {
  test('PlayerView parses fm_source and defaults to empty string', () {
    final fmView = PlayerView.fromJson({
      'playback_id': 'pb-1',
      'play_when_ready': true,
      'notice': '',
      'notice_level': '',
      'fm_source': 'netease',
      'snapshot': _emptySnapshotJson(),
    });
    expect(fmView.fmSource, 'netease');

    final normalView = PlayerView.fromJson({
      'playback_id': null,
      'play_when_ready': false,
      'notice': '',
      'notice_level': '',
      'snapshot': _emptySnapshotJson(),
    });
    expect(normalView.fmSource, '');
  });

  test('feedback RPC methods dispatch params, decode responses, and use 20s timeout', () async {
    final api = _FeedbackApi();
    final song = _sampleSong();

    final status = await api.trackLikeStatus(song: song);
    expect(status.songId, 'netease:501:1');
    expect(status.liked, isTrue);
    expect(status.supported, isTrue);

    final likeRes = await api.likeTrack(song: song, like: true);
    expect(likeRes.songId, 'netease:501:1');
    expect(likeRes.liked, isTrue);
    expect(likeRes.song?.id, 'netease:501:1');

    final unlikeRes = await api.likeTrack(songId: 'netease:502:1', like: false);
    expect(unlikeRes.songId, 'netease:502:1');
    expect(unlikeRes.liked, isFalse);

    final trashSkip = await api.trashFmTrack(song: song, skip: true);
    expect(trashSkip.songId, 'netease:501:1');
    expect(trashSkip.trashed, isTrue);
    expect(trashSkip.skipped, isTrue);
    expect(trashSkip.started, isTrue);
    expect(trashSkip.requestId, 42);
    expect(trashSkip.fmSource, 'netease');

    final trashNoSkip = await api.trashFmTrack(
      songId: 'netease:503:1',
      skip: false,
    );
    expect(trashNoSkip.songId, 'netease:503:1');
    expect(trashNoSkip.trashed, isTrue);
    expect(trashNoSkip.skipped, isFalse);
    expect(trashNoSkip.started, isFalse);
    expect(trashNoSkip.requestId, 0);
    expect(trashNoSkip.fmSource, 'netease');

    expect(api.calls.map((c) => c.$1).toList(), [
      'player.like_status',
      'player.like',
      'player.like',
      'player.fm_trash',
      'player.fm_trash',
    ]);
    expect((api.calls[0].$2['song'] as Map)['id'], 'netease:501:1');
    expect(api.calls[1].$2['like'], isTrue);
    expect(api.calls[2].$2, {'song_id': 'netease:502:1', 'like': false});
    expect(api.calls[3].$2['skip'], isTrue);
    expect(api.calls[4].$2, {'song_id': 'netease:503:1', 'skip': false});

    expect(timeoutFor('player.fm'), const Duration(seconds: 20));
    expect(timeoutFor(RpcMethod.playerLike), const Duration(seconds: 20));
    expect(timeoutFor(RpcMethod.playerLikeStatus), const Duration(seconds: 20));
    expect(timeoutFor(RpcMethod.playerFmTrash), const Duration(seconds: 20));
  });
}
