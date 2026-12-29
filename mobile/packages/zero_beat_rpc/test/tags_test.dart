import 'package:test/test.dart';
import 'package:zero_beat_rpc/zero_beat_rpc.dart';

class _TagsApi implements CoreApi, CoreFeatureTransport {
  final List<(String, Map<String, Object?>)> calls = [];

  @override
  Future<Map<String, Object?>> featureCall(
    String method,
    Map<String, Object?> params,
  ) async {
    calls.add((method, params));
    switch (method) {
      case RpcMethod.tagsList:
        return {
          'tags': [
            {'tag': '深夜', 'count': 5},
            {'tag': 'Lo-Fi', 'count': 3},
          ],
          'energies': [
            {'energy': 'low', 'count': 4},
            {'energy': 'medium', 'count': 2},
          ],
          'instrumental_count': 2,
          'vocal_count': 4,
          'tagged_count': 6,
          'total_count': 10,
        };
      case RpcMethod.tagsGet:
        return {
          'song_id': params['song_id'] ?? 'netease:1001:1',
          'found': true,
          'tags': ['深夜', '民谣'],
          'summary': '雨夜散步听的温柔民谣',
          'instrumental': false,
          'energy': 'low',
          'updated_at': '2026-12-29T10:00:00Z',
        };
      case RpcMethod.searchSemantic:
        return {
          'offset': params['offset'] ?? 0,
          'limit': params['limit'] ?? 50,
          'total': 1,
          'items': [
            {
              'song': {
                'id': 'bilibili:BV1tag01:1',
                'source': 'bilibili',
                'remote_id': 'BV1tag01',
                'page': 1,
                'part_count': 2,
                'cid': '202',
                'title': '深夜雨声',
                'custom_title': '雨声别名',
                'artist': '雨夜乐队',
                'album': '城市夜话',
                'duration_ms': 240000,
                'cover': 'https://example.com/cover.jpg',
                'added_at': null,
              },
              'tags': ['深夜', '民谣'],
              'summary': '雨夜散步听的温柔民谣',
              'instrumental': false,
              'energy': 'low',
              'has_lyrics': true,
              'matched_fields': ['tags', 'lyrics'],
              'lyric_snippet': '细雨打湿了窗前的霓虹',
            },
          ],
        };
    }
    throw UnsupportedError('unexpected method: $method');
  }

  @override
  dynamic noSuchMethod(Invocation invocation) => super.noSuchMethod(invocation);
}

void main() {
  test('tags RPC methods dispatch parameters and decode responses', () async {
    final api = _TagsApi();

    final facets = await api.listTagFacets(playlistId: 'pl-night', limit: 30);
    expect(facets.totalCount, 10);
    expect(facets.taggedCount, 6);
    expect(facets.instrumentalCount, 2);
    expect(facets.vocalCount, 4);
    expect(facets.tags.length, 2);
    expect(facets.tags.first.tag, '深夜');
    expect(facets.tags.first.count, 5);
    expect(facets.energies.length, 2);
    expect(facets.energies.first.energy, 'low');
    expect(facets.energies.first.count, 4);

    final tags = await api.getTrackTags(songId: 'netease:1001:1');
    expect(tags.found, isTrue);
    expect(tags.songId, 'netease:1001:1');
    expect(tags.tags, ['深夜', '民谣']);
    expect(tags.summary, '雨夜散步听的温柔民谣');
    expect(tags.instrumental, isFalse);
    expect(tags.energy, 'low');
    expect(tags.updatedAt, '2026-12-29T10:00:00Z');

    final sem = await api.searchSemantic(
      query: '霓虹',
      tags: const ['深夜', '民谣'],
      matchAnyTag: true,
      instrumental: false,
      energy: 'low',
      playlistId: 'pl-night',
      source: 'bilibili',
      hasLyrics: true,
      limit: 20,
      offset: 5,
    );
    expect(sem.total, 1);
    expect(sem.limit, 20);
    expect(sem.offset, 5);
    final hit = sem.items.single;
    expect(hit.song.id, 'bilibili:BV1tag01:1');
    expect(hit.song.customTitle, '雨声别名');
    expect(hit.song.durationMs, 240000);
    expect(hit.tags, ['深夜', '民谣']);
    expect(hit.instrumental, isFalse);
    expect(hit.energy, 'low');
    expect(hit.hasLyrics, isTrue);
    expect(hit.matchedFields, ['tags', 'lyrics']);
    expect(hit.lyricSnippet, '细雨打湿了窗前的霓虹');

    expect(api.calls.map((c) => c.$1).toList(), [
      'library.tags.list',
      'library.tags.get',
      'search.semantic',
    ]);
    expect(api.calls[0].$2, {'playlist_id': 'pl-night', 'limit': 30});
    expect(api.calls[1].$2, {'song_id': 'netease:1001:1'});
    expect(api.calls[2].$2, {
      'query': '霓虹',
      'tags': ['深夜', '民谣'],
      'match_any_tag': true,
      'instrumental': false,
      'energy': 'low',
      'playlist_id': 'pl-night',
      'source': 'bilibili',
      'has_lyrics': true,
      'limit': 20,
      'offset': 5,
    });

    expect(timeoutFor(RpcMethod.tagsList), const Duration(seconds: 20));
    expect(timeoutFor(RpcMethod.tagsGet), const Duration(seconds: 20));
    expect(timeoutFor(RpcMethod.searchSemantic), const Duration(seconds: 20));
  });
}
