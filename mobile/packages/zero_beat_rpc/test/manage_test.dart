import 'package:test/test.dart';
import 'package:zero_beat_rpc/zero_beat_rpc.dart';

class _ManageApi implements CoreApi, CoreFeatureTransport {
  final List<(String, Map<String, Object?>)> calls = [];

  @override
  Future<Map<String, Object?>> featureCall(
    String method,
    Map<String, Object?> params,
  ) async {
    calls.add((method, params));
    switch (method) {
      case RpcMethod.playlistManage:
        return {
          'playlist': {
            'id': 'bili-fav-1',
            'source': 'bilibili',
            'title': 'B站收藏',
            'kind': 'remote',
            'remote_id': '1',
            'count': 1,
            'frozen': false,
            'sync_excluded': false,
            'root_path': '',
            'scan_status': '',
            'has_scan_error': false,
            'scanned_at': null,
            'created_at': null,
          },
          'entries': [
            {
              'song': {
                'id': 'bilibili:BV1manage001:1',
                'source': 'bilibili',
                'remote_id': 'BV1manage001',
                'page': 1,
                'part_count': 2,
                'cid': '101',
                'title': '宇宙冷漠',
                'custom_title': '',
                'artist': 'UP',
                'album': '宇宙冷漠',
                'duration_ms': 200000,
                'cover': '',
                'added_at': null,
              },
              'hidden': false,
              'inherited': false,
              'is_multi_part': true,
              'group_title': '宇宙冷漠',
              'part_count': 2,
              'visible_count': 1,
              'parts_loaded': true,
              'parts': [
                {
                  'song': {
                    'id': 'bilibili:BV1manage001:1',
                    'source': 'bilibili',
                    'remote_id': 'BV1manage001',
                    'page': 1,
                    'part_count': 2,
                    'cid': '101',
                    'title': '宇宙冷漠',
                    'custom_title': '',
                    'artist': 'UP',
                    'album': '宇宙冷漠',
                    'duration_ms': 200000,
                    'cover': '',
                    'added_at': null,
                  },
                  'part_title': 'Vocal',
                  'page': 1,
                  'hidden': false,
                  'unlocked': true,
                },
                {
                  'song': {
                    'id': 'bilibili:BV1manage001:2',
                    'source': 'bilibili',
                    'remote_id': 'BV1manage001',
                    'page': 2,
                    'part_count': 2,
                    'cid': '102',
                    'title': '宇宙冷漠 / Off Vocal',
                    'custom_title': '',
                    'artist': 'UP',
                    'album': '宇宙冷漠',
                    'duration_ms': 198000,
                    'cover': '',
                    'added_at': null,
                  },
                  'part_title': 'Off Vocal',
                  'page': 2,
                  'hidden': true,
                  'unlocked': false,
                },
              ],
            },
          ],
          'total_visible': 1,
          'total_hidden': 1,
        };
      case RpcMethod.videoParts:
        return {
          'source': 'bilibili',
          'external_id': 'BV1manage001',
          'title': '宇宙冷漠',
          'total_parts': 2,
          'parts': [
            {
              'source': 'bilibili',
              'external_id': 'BV1manage001',
              'page': 1,
              'cid': '101',
              'title': '宇宙冷漠',
              'part_title': 'Vocal',
              'song_title': '宇宙冷漠 / Vocal',
              'duration_ms': 200000,
              'artist': 'UP',
              'cover': '',
              'total_parts': 2,
              'fetched_at': 1700000000,
            },
            {
              'source': 'bilibili',
              'external_id': 'BV1manage001',
              'page': 2,
              'cid': '102',
              'title': '宇宙冷漠',
              'part_title': 'Off Vocal',
              'song_title': '宇宙冷漠 / Off Vocal',
              'duration_ms': 198000,
              'artist': 'UP',
              'cover': '',
              'total_parts': 2,
              'fetched_at': 1700000000,
            },
          ],
        };
      case RpcMethod.playlistHide:
      case RpcMethod.playlistPartsMode:
        return {};
    }
    throw UnsupportedError('unexpected method: $method');
  }

  @override
  dynamic noSuchMethod(Invocation invocation) => super.noSuchMethod(invocation);
}

void main() {
  test('playlist management and video parts RPC methods decode and dispatch', () async {
    final api = _ManageApi();

    final view = await api.playlistManage('bili-fav-1');
    expect(view.playlist.id, 'bili-fav-1');
    expect(view.totalVisible, 1);
    expect(view.totalHidden, 1);
    expect(view.entries.single.isMultiPart, isTrue);
    expect(view.entries.single.parts.length, 2);
    expect(view.entries.single.parts[1].song.partCount, 2);
    expect(view.entries.single.parts[1].song.title, '宇宙冷漠 / Off Vocal');
    expect(view.entries.single.parts[1].hidden, isTrue);
    expect(view.entries.single.parts[1].unlocked, isFalse);

    final parts = await api.videoParts('bilibili', 'BV1manage001', forceRefresh: true);
    expect(parts.totalParts, 2);
    expect(parts.parts[1].cid, BigInt.from(102));
    expect(parts.parts[1].songTitle, '宇宙冷漠 / Off Vocal');

    await api.setPlaylistSongHidden(
      'bili-fav-1',
      song: view.entries.single.parts[1].song,
      hidden: false,
    );
    await api.setVideoPartsMode('bili-fav-1', 'bilibili', 'BV1manage001', 'all');

    expect(api.calls.map((c) => c.$1).toList(), [
      'library.playlist.manage',
      'library.video_parts',
      'library.playlist.hide',
      'library.playlist.parts_mode',
    ]);
    expect(timeoutFor(RpcMethod.playlistManage), const Duration(seconds: 20));
    expect(timeoutFor(RpcMethod.playlistHide), const Duration(seconds: 20));
    expect(timeoutFor(RpcMethod.videoParts), const Duration(seconds: 20));
    expect(timeoutFor(RpcMethod.playlistPartsMode), const Duration(seconds: 20));
  });
}
