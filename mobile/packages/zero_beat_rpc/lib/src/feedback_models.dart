import 'package:zero_beat_core/zero_beat_core.dart';

import 'envelope.dart';

/// Result returned by `player.like`.
class TrackLikeResult {
  const TrackLikeResult({
    required this.songId,
    required this.liked,
    this.song,
  });

  final String songId;
  final bool liked;
  final Song? song;

  static TrackLikeResult fromJson(Map<String, Object?> json) => TrackLikeResult(
    songId: json['song_id']?.toString() ?? '',
    liked: json['liked'] == true,
    song: json['song'] is Map
        ? Song.fromJson(objectOf(json['song'], 'player.like.song'))
        : null,
  );
}

/// Current heart-like status and capability returned by `player.like_status`.
class TrackLikeStatus {
  const TrackLikeStatus({
    required this.songId,
    required this.liked,
    required this.supported,
  });

  final String songId;
  final bool liked;
  final bool supported;

  static TrackLikeStatus fromJson(Map<String, Object?> json) => TrackLikeStatus(
    songId: json['song_id']?.toString() ?? '',
    liked: json['liked'] == true,
    supported: json['supported'] == true,
  );
}

/// Result returned by `player.fm_trash`.
class FmTrashResult {
  const FmTrashResult({
    required this.songId,
    required this.trashed,
    required this.skipped,
    required this.started,
    required this.requestId,
    required this.fmSource,
  });

  final String songId;
  final bool trashed;
  final bool skipped;
  final bool started;
  final int requestId;
  final String fmSource;

  static FmTrashResult fromJson(Map<String, Object?> json) => FmTrashResult(
    songId: json['song_id']?.toString() ?? '',
    trashed: json['trashed'] == true,
    skipped: json['skipped'] == true,
    started: json['started'] == true,
    requestId: (json['request_id'] as num?)?.toInt() ?? 0,
    fmSource: json['fm_source'] as String? ?? '',
  );
}
