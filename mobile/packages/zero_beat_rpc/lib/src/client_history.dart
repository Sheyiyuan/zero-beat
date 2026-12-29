import 'api.dart';
import 'envelope.dart';
import 'features.dart';
import 'history_models.dart';
import 'methods.dart';

/// Typed playback history and listening statistics RPC facade.
extension CoreHistoryFeatures on CoreApi {
  CoreFeatureTransport get _historyTransport {
    if (this case final CoreFeatureTransport transport) return transport;
    throw UnsupportedError('当前核心未提供此功能');
  }

  /// Queries recently played tracks, deduplicated by song by default.
  Future<List<RecentPlayEntry>> historyRecent({
    int limit = 50,
    int offset = 0,
    bool dedupe = true,
  }) async {
    final json = await _historyTransport.featureCall(RpcMethod.historyRecent, {
      'limit': limit,
      'offset': offset,
      'dedupe': dedupe,
    });
    return List.unmodifiable([
      for (final item in json['items'] as List? ?? const [])
        RecentPlayEntry.fromJson(objectOf(item, 'history_recent.item')),
    ]);
  }

  /// Queries raw playback and action activity events with optional filters.
  Future<List<ActivityEventItem>> historyEvents({
    int limit = 100,
    int offset = 0,
    String songId = '',
    String playId = '',
    String eventType = '',
    int sinceMs = 0,
    int untilMs = 0,
  }) async {
    final json = await _historyTransport.featureCall(RpcMethod.historyEvents, {
      'limit': limit,
      'offset': offset,
      if (songId.isNotEmpty) 'song_id': songId,
      if (playId.isNotEmpty) 'play_id': playId,
      if (eventType.isNotEmpty) 'event_type': eventType,
      if (sinceMs > 0) 'since_ms': sinceMs,
      if (untilMs > 0) 'until_ms': untilMs,
    });
    return List.unmodifiable([
      for (final item in json['items'] as List? ?? const [])
        ActivityEventItem.fromJson(objectOf(item, 'history_events.item')),
    ]);
  }

  /// Queries aggregated listening and playback behavior statistics.
  Future<ListeningStats> historyStats({
    int sinceMs = 0,
    int untilMs = 0,
    int topLimit = 10,
  }) async {
    final json = await _historyTransport.featureCall(RpcMethod.historyStats, {
      if (sinceMs > 0) 'since_ms': sinceMs,
      if (untilMs > 0) 'until_ms': untilMs,
      'top_limit': topLimit,
    });
    return ListeningStats.fromJson(json);
  }
}
