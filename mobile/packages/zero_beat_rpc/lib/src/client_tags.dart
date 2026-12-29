import 'api.dart';
import 'features.dart';
import 'methods.dart';
import 'tags_models.dart';

/// Typed semantic track tags and local semantic search RPC facade.
extension CoreTagFeatures on CoreApi {
  CoreFeatureTransport get _tagsTransport {
    if (this case final CoreFeatureTransport transport) return transport;
    throw UnsupportedError('当前核心未提供此功能');
  }

  /// Lists aggregated tag facets and attribute counts across the library or a playlist.
  Future<TagFacetsResult> listTagFacets({
    String playlistId = '',
    int limit = 100,
  }) async {
    final json = await _tagsTransport.featureCall(RpcMethod.tagsList, {
      if (playlistId.isNotEmpty) 'playlist_id': playlistId,
      'limit': limit,
    });
    return TagFacetsResult.fromJson(json);
  }

  /// Queries structured semantic tags for [songId], or the current playing song when omitted.
  Future<TrackTagsInfo> getTrackTags({String songId = ''}) async {
    final json = await _tagsTransport.featureCall(RpcMethod.tagsGet, {
      if (songId.isNotEmpty) 'song_id': songId,
    });
    return TrackTagsInfo.fromJson(json);
  }

  /// Runs local multi-condition semantic/tag/lyrics search.
  Future<SemanticSearchResult> searchSemantic({
    String query = '',
    List<String> tags = const [],
    bool matchAnyTag = false,
    bool? instrumental,
    String energy = '',
    String playlistId = '',
    String source = '',
    bool? hasLyrics,
    int limit = 50,
    int offset = 0,
  }) async {
    final json = await _tagsTransport.featureCall(RpcMethod.searchSemantic, {
      if (query.isNotEmpty) 'query': query,
      if (tags.isNotEmpty) 'tags': tags,
      if (matchAnyTag) 'match_any_tag': true,
      if (instrumental != null) 'instrumental': instrumental,
      if (energy.isNotEmpty) 'energy': energy,
      if (playlistId.isNotEmpty) 'playlist_id': playlistId,
      if (source.isNotEmpty) 'source': source,
      if (hasLyrics != null) 'has_lyrics': hasLyrics,
      'limit': limit,
      'offset': offset,
    });
    return SemanticSearchResult.fromJson(json);
  }
}
