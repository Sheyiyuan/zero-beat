import 'package:zero_beat_core/zero_beat_core.dart';

import 'envelope.dart';

/// A single entry in `history.recent`, combining play-run metrics with song metadata.
class RecentPlayEntry {
  const RecentPlayEntry({
    required this.playId,
    required this.sessionId,
    required this.song,
    required this.playlistId,
    required this.origin,
    required this.startedAt,
    required this.endedAt,
    required this.playedMs,
    required this.durationMs,
    required this.endReason,
    required this.playCount,
    required this.replayCount,
    required this.pauseCount,
    required this.seekCount,
    required this.switchedRepeatOne,
    required this.afterRestart,
    required this.deviceId,
  });

  final String playId;
  final String sessionId;
  final Song song;
  final String playlistId;
  final String origin;
  final int startedAt;
  final int endedAt;
  final int playedMs;
  final int durationMs;
  final String endReason;
  final int playCount;
  final int replayCount;
  final int pauseCount;
  final int seekCount;
  final bool switchedRepeatOne;
  final bool afterRestart;
  final String deviceId;

  static RecentPlayEntry fromJson(Map<String, Object?> json) => RecentPlayEntry(
    playId: json['play_id']?.toString() ?? '',
    sessionId: json['session_id']?.toString() ?? '',
    song: Song.fromJson(objectOf(json['song'], 'recent_play.song')),
    playlistId: json['playlist_id']?.toString() ?? '',
    origin: json['origin']?.toString() ?? '',
    startedAt: (json['started_at'] as num?)?.toInt() ?? 0,
    endedAt: (json['ended_at'] as num?)?.toInt() ?? 0,
    playedMs: (json['played_ms'] as num?)?.toInt() ?? 0,
    durationMs: (json['duration_ms'] as num?)?.toInt() ?? 0,
    endReason: json['end_reason']?.toString() ?? '',
    playCount: (json['play_count'] as num?)?.toInt() ?? 0,
    replayCount: (json['replay_count'] as num?)?.toInt() ?? 0,
    pauseCount: (json['pause_count'] as num?)?.toInt() ?? 0,
    seekCount: (json['seek_count'] as num?)?.toInt() ?? 0,
    switchedRepeatOne: json['switched_repeat_one'] == true,
    afterRestart: json['after_restart'] == true,
    deviceId: json['device_id']?.toString() ?? '',
  );
}

/// A single raw playback/action activity event from `history.events`.
class ActivityEventItem {
  const ActivityEventItem({
    required this.id,
    required this.ts,
    required this.sessionId,
    required this.playId,
    required this.deviceId,
    required this.client,
    required this.eventType,
    required this.songId,
    required this.playlistId,
    required this.positionMs,
    required this.durationMs,
    required this.songTitle,
    required this.songArtist,
    required this.songSource,
    required this.payload,
  });

  final String id;
  final int ts;
  final String sessionId;
  final String playId;
  final String deviceId;
  final String client;
  final String eventType;
  final String songId;
  final String playlistId;
  final int positionMs;
  final int durationMs;
  final String songTitle;
  final String songArtist;
  final String songSource;
  final Map<String, Object?> payload;

  static ActivityEventItem fromJson(Map<String, Object?> json) {
    final rawPayload = json['payload'];
    final payloadMap = rawPayload is Map
        ? Map<String, Object?>.unmodifiable(
            rawPayload.map((key, value) => MapEntry(key.toString(), value)),
          )
        : const <String, Object?>{};
    return ActivityEventItem(
      id: json['id']?.toString() ?? '',
      ts: (json['ts'] as num?)?.toInt() ?? 0,
      sessionId: json['session_id']?.toString() ?? '',
      playId: json['play_id']?.toString() ?? '',
      deviceId: json['device_id']?.toString() ?? '',
      client: json['client']?.toString() ?? '',
      eventType: json['event_type']?.toString() ?? '',
      songId: json['song_id']?.toString() ?? '',
      playlistId: json['playlist_id']?.toString() ?? '',
      positionMs: (json['position_ms'] as num?)?.toInt() ?? 0,
      durationMs: (json['duration_ms'] as num?)?.toInt() ?? 0,
      songTitle: json['song_title']?.toString() ?? '',
      songArtist: json['song_artist']?.toString() ?? '',
      songSource: json['song_source']?.toString() ?? '',
      payload: payloadMap,
    );
  }
}

/// Top-played song entry in [ListeningStats].
class RankedSongStat {
  const RankedSongStat({
    required this.songId,
    required this.title,
    required this.customTitle,
    required this.artist,
    required this.source,
    required this.playCount,
    required this.playedMs,
    required this.completedCount,
    this.replayCount = 0,
  });

  final String songId;
  final String title;
  final String customTitle;
  final String artist;
  final String source;
  final int playCount;
  final int playedMs;
  final int completedCount;
  final int replayCount;

  String get displayTitle => customTitle.isNotEmpty ? customTitle : title;

  static RankedSongStat fromJson(Map<String, Object?> json) => RankedSongStat(
    songId: json['song_id']?.toString() ?? '',
    title: json['title']?.toString() ?? '',
    customTitle: json['custom_title']?.toString() ?? '',
    artist: json['artist']?.toString() ?? '',
    source: json['source']?.toString() ?? '',
    playCount: (json['play_count'] as num?)?.toInt() ?? 0,
    playedMs: (json['played_ms'] as num?)?.toInt() ?? 0,
    completedCount:
        ((json['completed_count'] ?? json['completed']) as num?)?.toInt() ?? 0,
    replayCount: (json['replay_count'] as num?)?.toInt() ?? 0,
  );
}

/// Top-played artist entry in [ListeningStats].
class RankedArtistStat {
  const RankedArtistStat({
    required this.artist,
    required this.playCount,
    required this.playedMs,
    this.uniqueSongs = 0,
  });

  final String artist;
  final int playCount;
  final int playedMs;
  final int uniqueSongs;

  static RankedArtistStat fromJson(Map<String, Object?> json) =>
      RankedArtistStat(
        artist: json['artist']?.toString() ?? '',
        playCount: (json['play_count'] as num?)?.toInt() ?? 0,
        playedMs: (json['played_ms'] as num?)?.toInt() ?? 0,
        uniqueSongs: (json['unique_songs'] as num?)?.toInt() ?? 0,
      );
}

/// Aggregated listening & behavior statistics from `history.stats`.
class ListeningStats {
  const ListeningStats({
    required this.sinceMs,
    required this.untilMs,
    required this.totalPlays,
    required this.totalPlayedMs,
    required this.completedCount,
    required this.skippedCount,
    required this.interruptedCount,
    required this.replayCount,
    required this.repeatOneSwitches,
    required this.uniqueSongs,
    required this.topSongs,
    required this.topArtists,
    required this.bySource,
    required this.byEventType,
  });

  final int sinceMs;
  final int untilMs;
  final int totalPlays;
  final int totalPlayedMs;
  final int completedCount;
  final int skippedCount;
  final int interruptedCount;
  final int replayCount;
  final int repeatOneSwitches;
  final int uniqueSongs;
  final List<RankedSongStat> topSongs;
  final List<RankedArtistStat> topArtists;
  final Map<String, int> bySource;
  final Map<String, int> byEventType;

  static ListeningStats fromJson(Map<String, Object?> json) => ListeningStats(
    sinceMs: (json['since_ms'] as num?)?.toInt() ?? 0,
    untilMs: (json['until_ms'] as num?)?.toInt() ?? 0,
    totalPlays: (json['total_plays'] as num?)?.toInt() ?? 0,
    totalPlayedMs: (json['total_played_ms'] as num?)?.toInt() ?? 0,
    completedCount: (json['completed_count'] as num?)?.toInt() ?? 0,
    skippedCount: (json['skipped_count'] as num?)?.toInt() ?? 0,
    interruptedCount: (json['interrupted_count'] as num?)?.toInt() ?? 0,
    replayCount: (json['replay_count'] as num?)?.toInt() ?? 0,
    repeatOneSwitches: (json['repeat_one_switches'] as num?)?.toInt() ?? 0,
    uniqueSongs: (json['unique_songs'] as num?)?.toInt() ?? 0,
    topSongs: List.unmodifiable([
      for (final item in json['top_songs'] as List? ?? const [])
        RankedSongStat.fromJson(objectOf(item, 'history_stats.top_song')),
    ]),
    topArtists: List.unmodifiable([
      for (final item in json['top_artists'] as List? ?? const [])
        RankedArtistStat.fromJson(objectOf(item, 'history_stats.top_artist')),
    ]),
    bySource: _intMapOf(json['by_source']),
    byEventType: _intMapOf(json['by_event_type']),
  );

  static Map<String, int> _intMapOf(Object? raw) {
    if (raw is! Map) return const {};
    return Map<String, int>.unmodifiable({
      for (final entry in raw.entries)
        entry.key.toString(): (entry.value as num?)?.toInt() ?? 0,
    });
  }
}
