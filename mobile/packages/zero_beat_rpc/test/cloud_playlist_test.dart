import 'package:test/test.dart';
import 'package:zero_beat_core/zero_beat_core.dart';
import 'package:zero_beat_rpc/zero_beat_rpc.dart';

class _CloudPlaylistApi implements CoreApi, CoreFeatureTransport {
  final List<(String, Map<String, Object?>)> calls = [];

  @override
  Future<Map<String, Object?>> featureCall(
    String method,
    Map<String, Object?> params,
  ) async {
    calls.add((method, params));
    switch (method) {
      case 'library.create':
        return {
          'id': 'netease-pl-901',
          'source': params['source'] ?? '',
          'title': params['title'] ?? '',
          'kind': params['kind'] == 'cloud' ? 'remote' : (params['kind'] ?? 'local'),
          'remote_id': params['kind'] == 'cloud' ? '901' : '',
          'count': 0,
          'frozen': false,
          'sync_excluded': false,
          'root_path': '',
          'scan_status': '',
          'has_scan_error': false,
          'scanned_at': null,
          'created_at': null,
        };
      case 'library.rename':
      case 'library.delete':
      case RpcMethod.removeSong:
        return {};
      case 'library.batch.start':
        return {
          'id': 'work-cloud-1',
          'action': 'batch.remove',
          'state': 'running',
          'message': '',
        };
      case 'tasks.batch_result':
        return {
          'task': {
            'id': 'work-cloud-1',
            'action': 'batch.remove',
            'state': 'completed',
            'message': '',
          },
          'result': {
            'succeeded': ['netease:1001:1'],
            'skipped': <String>[],
            'failed': <Map<String, Object?>>[],
          },
        };
    }
    throw UnsupportedError('unexpected method: $method');
  }

  @override
  dynamic noSuchMethod(Invocation invocation) => super.noSuchMethod(invocation);
}

void main() {
  test('cloud playlist RPC methods encode parameters and keep defaults safe', () async {
    final api = _CloudPlaylistApi();
    final song = Song(
      id: 'netease:1001:1',
      source: SourceID.valueNetease,
      remoteId: '1001',
      page: 1,
      partCount: 1,
      cid: BigInt.zero,
      title: '晴天',
      customTitle: '',
      artist: '周杰伦',
      album: '叶惠美',
      durationMs: 269000,
      cover: '',
    );

    // 1. Default local createPlaylist keeps backward-compatible payload (no source/private).
    await api.createPlaylist('本地单');
    expect(api.calls.last.$1, 'library.create');
    expect(api.calls.last.$2.containsKey('source'), isFalse);
    expect(api.calls.last.$2.containsKey('private'), isFalse);

    // 2. Cloud createPlaylist forwards source and private.
    final created = await api.createPlaylist(
      '云端单',
      kind: 'cloud',
      source: 'netease',
      private: true,
    );
    expect(created.id, 'netease-pl-901');
    expect(created.kind, PlaylistKind.valueRemote);
    expect(api.calls.last.$2, {
      'title': '云端单',
      'kind': 'cloud',
      'local_only': false,
      'refs': <String>[],
      'source': 'netease',
      'private': true,
    });

    // 3. renamePlaylist defaults syncCloud to false (omitted), sends sync_cloud when true.
    await api.renamePlaylist('local-1', '改名');
    expect(api.calls.last.$1, 'library.rename');
    expect(api.calls.last.$2.containsKey('sync_cloud'), isFalse);

    await api.renamePlaylist('netease-pl-901', '云端新名', syncCloud: true);
    expect(api.calls.last.$1, 'library.rename');
    expect(api.calls.last.$2['sync_cloud'], isTrue);

    // 4. deletePlaylist defaults both flags to false; supports syncCloud and unsubscribe.
    await api.deletePlaylist('netease-pl-901');
    expect(api.calls.last.$1, 'library.delete');
    expect(api.calls.last.$2.containsKey('sync_cloud'), isFalse);
    expect(api.calls.last.$2.containsKey('unsubscribe'), isFalse);

    await api.deletePlaylist('netease-pl-901', syncCloud: true);
    expect(api.calls.last.$2['sync_cloud'], isTrue);
    expect(api.calls.last.$2.containsKey('unsubscribe'), isFalse);

    await api.deletePlaylist('netease-pl-902', unsubscribe: true);
    expect(api.calls.last.$2['unsubscribe'], isTrue);
    expect(api.calls.last.$2.containsKey('sync_cloud'), isFalse);

    // 5. removeSongFromPlaylist defaults syncCloud to false, supports song & songId & syncCloud.
    await api.removeSongFromPlaylist('netease-pl-901', songId: song.id);
    expect(api.calls.last.$1, RpcMethod.removeSong);
    expect(api.calls.last.$2, {
      'playlist_id': 'netease-pl-901',
      'song_id': 'netease:1001:1',
    });

    await api.removeSongFromPlaylist(
      'netease-pl-901',
      song: song,
      syncCloud: true,
    );
    expect(api.calls.last.$1, RpcMethod.removeSong);
    expect(api.calls.last.$2['sync_cloud'], isTrue);
    expect((api.calls.last.$2['song'] as Map)['id'], 'netease:1001:1');

    // 6. batch remove accepts cloud:<source>:<remoteID> and optional syncCloud.
    final batchRes = await api.batch(
      'remove',
      target: 'cloud:netease:901',
      songs: [song],
    );
    expect(batchRes.succeeded, ['netease:1001:1']);
    final startCall = api.calls.firstWhere((c) => c.$1 == 'library.batch.start');
    expect(startCall.$2['action'], 'remove');
    expect(startCall.$2['target'], 'cloud:netease:901');
    expect(startCall.$2.containsKey('sync_cloud'), isFalse);

    await api.batch(
      'remove',
      target: 'netease-pl-901',
      songs: [song],
      syncCloud: true,
    );
    final syncBatchCall = api.calls.lastWhere((c) => c.$1 == 'library.batch.start');
    expect(syncBatchCall.$2['sync_cloud'], isTrue);

    expect(timeoutFor(RpcMethod.removeSong), const Duration(seconds: 20));
  });
}
