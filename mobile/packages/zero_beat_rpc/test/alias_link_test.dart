import 'package:test/test.dart';
import 'package:zero_beat_core/zero_beat_core.dart';
import 'package:zero_beat_rpc/zero_beat_rpc.dart';

class _AliasApi implements CoreApi, CoreFeatureTransport {
  final List<(String, Map<String, Object?>)> calls = [];
  String storedAlias = '';

  @override
  Future<Map<String, Object?>> featureCall(
    String method,
    Map<String, Object?> params,
  ) async {
    calls.add((method, params));
    switch (method) {
      case 'library.alias.get':
        return {'custom_title': storedAlias};
      case 'library.alias.set':
        storedAlias = (params['title']?.toString() ?? '').trim();
        return {};
    }
    throw UnsupportedError('unexpected method: $method');
  }

  @override
  dynamic noSuchMethod(Invocation invocation) => super.noSuchMethod(invocation);
}

void main() {
  test('customTitle and setCustomTitle call library.alias.* RPCs', () async {
    final api = _AliasApi();
    expect(await api.customTitle('bilibili:BV1alias:1'), '');
    await api.setCustomTitle('bilibili:BV1alias:1', '星晴');
    expect(await api.customTitle('bilibili:BV1alias:1'), '星晴');
    await api.setCustomTitle('bilibili:BV1alias:1', '');
    expect(await api.customTitle('bilibili:BV1alias:1'), '');

    expect(
      [
        for (final (method, params) in api.calls)
          {'method': method, 'params': params},
      ],
      [
        {
          'method': 'library.alias.get',
          'params': {'id': 'bilibili:BV1alias:1'},
        },
        {
          'method': 'library.alias.set',
          'params': {'id': 'bilibili:BV1alias:1', 'title': '星晴'},
        },
        {
          'method': 'library.alias.get',
          'params': {'id': 'bilibili:BV1alias:1'},
        },
        {
          'method': 'library.alias.set',
          'params': {'id': 'bilibili:BV1alias:1', 'title': ''},
        },
        {
          'method': 'library.alias.get',
          'params': {'id': 'bilibili:BV1alias:1'},
        },
      ],
    );
    expect(timeoutFor('library.alias.get'), const Duration(seconds: 20));
    expect(timeoutFor('library.alias.set'), const Duration(seconds: 20));
  });

  test('LinkView decodes browse_ref when kind is browse', () {
    final link = LinkView.fromJson({
      'matched': true,
      'kind': 'browse',
      'ref': null,
      'song': null,
      'browse_ref': {
        'source': 'bilibili',
        'kind': 'season',
        'id': '12345:67890',
      },
    });
    expect(link.matched, isTrue);
    expect(link.kind, 'browse');
    expect(link.ref, isNull);
    expect(link.song, isNull);
    expect(link.browseRef, isNotNull);
    expect(link.browseRef!.source, SourceID.valueBilibili);
    expect(link.browseRef!.kind, BrowseKind.valueSeason);
    expect(link.browseRef!.id, '12345:67890');
  });

  test('LinkView keeps browseRef null when absent or null', () {
    final omitted = LinkView.fromJson({
      'matched': false,
      'kind': 'unknown',
      'ref': null,
      'song': null,
    });
    expect(omitted.matched, isFalse);
    expect(omitted.browseRef, isNull);
  });
}
