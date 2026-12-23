import 'dart:convert';
import 'dart:io';

import 'package:test/test.dart';
import 'package:zero_beat_core/zero_beat_core.dart';
import 'package:zero_beat_rpc/zero_beat_rpc.dart';

class _CommentsApi implements CoreApi, CoreFeatureTransport {
  final Map<String, Map<String, Object?>> fixtures;
  _CommentsApi(this.fixtures);

  late Map<String, Object?> params;

  @override
  Future<Map<String, Object?>> featureCall(
    String method,
    Map<String, Object?> params,
  ) async {
    expect(method, 'content.comments');
    this.params = params;
    return fixtures[params.containsKey('comment_id')
        ? 'comment-replies'
        : 'comments']!;
  }

  @override
  dynamic noSuchMethod(Invocation invocation) => super.noSuchMethod(invocation);
}

void main() {
  final file = File('../zero_beat_core/test/fixtures/core.json');
  final entries = jsonDecode(file.readAsStringSync())['fixtures'] as List;
  final fixtures = <String, Map<String, Object?>>{
    for (final entry in entries) entry['name']: entry['value'],
  };
  final ref = TrackRef.fromJson(fixtures['program-ref']!);

  test('comments keeps positional calls and omits empty comment IDs', () async {
    final api = _CommentsApi(fixtures);
    final page = await api.comments(ref, 1);
    expect(api.params, {'ref': ref.toJson(), 'page': 1});
    expect(page.root, isNull);
    final comment = page.comments.single;
    expect(comment.authorLevel, 6);
    expect(comment.authorBadges, ['网易音乐人']);
    expect(comment.location, '上海');
    expect(comment.hot && comment.pinned && comment.upLiked, isTrue);
    expect(comment.replies.first.quoted?.authorRef?.id, '32953014');
    expect(comment.replies.first.quoted?.content, comment.content);
    expect(comment.replies.last.quoted?.deleted, isTrue);
    expect(comment.replies.last.quoted?.content, isEmpty);
    expect(comment.replies.last.replies, isEmpty);
    await api.comments(ref, 2, commentId: '');
    expect(api.params, {'ref': ref.toJson(), 'page': 2});
  });

  test('comments sends a string root ID and decodes the thread', () async {
    final api = _CommentsApi(fixtures);
    const id = '9223372036854775807';
    final page = await api.comments(ref, 1, commentId: id);
    expect(api.params, {'ref': ref.toJson(), 'page': 1, 'comment_id': id});
    expect(page.root?.id, id);
    expect(page.root?.likes, BigInt.parse(id));
    expect(page.comments.first.parentId, id);
    expect(page.comments.last.parentId, '41');
    expect(page.comments.last.rootId, id);
    expect(page.toJson(), fixtures['comment-replies']);
  });
}
