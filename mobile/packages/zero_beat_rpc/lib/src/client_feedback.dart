import 'package:zero_beat_core/zero_beat_core.dart';

import 'api.dart';
import 'features.dart';
import 'feedback_models.dart';
import 'methods.dart';

/// Typed Personal FM & track feedback RPC facade (`player.like`,
/// `player.like_status`, `player.fm_trash`).
extension CoreFeedbackFeatures on CoreApi {
  CoreFeatureTransport get _feedbackTransport {
    if (this case final CoreFeatureTransport transport) return transport;
    throw UnsupportedError('当前核心未提供此功能');
  }

  /// Marks [song] (or [songId], or the current playing song when omitted) as
  /// liked or unliked on its upstream source.
  Future<TrackLikeResult> likeTrack({
    Song? song,
    String? songId,
    bool like = true,
  }) async {
    final id = songId?.trim() ?? '';
    final json = await _feedbackTransport.featureCall(RpcMethod.playerLike, {
      if (song != null) 'song': song.toJson(),
      if (song == null && id.isNotEmpty) 'song_id': id,
      'like': like,
    });
    return TrackLikeResult.fromJson(json);
  }

  /// Queries whether [song] (or [songId], or the current playing song when
  /// omitted) is liked and whether heart-like feedback is supported.
  Future<TrackLikeStatus> trackLikeStatus({
    Song? song,
    String? songId,
  }) async {
    final id = songId?.trim() ?? '';
    final json = await _feedbackTransport
        .featureCall(RpcMethod.playerLikeStatus, {
          if (song != null) 'song': song.toJson(),
          if (song == null && id.isNotEmpty) 'song_id': id,
        });
    return TrackLikeStatus.fromJson(json);
  }

  /// Marks [song] (or [songId], or the current playing song when omitted) as
  /// disliked (`fm_trash`) in Personal FM and optionally skips it when playing.
  Future<FmTrashResult> trashFmTrack({
    Song? song,
    String? songId,
    bool skip = true,
  }) async {
    final id = songId?.trim() ?? '';
    final json = await _feedbackTransport.featureCall(RpcMethod.playerFmTrash, {
      if (song != null) 'song': song.toJson(),
      if (song == null && id.isNotEmpty) 'song_id': id,
      'skip': skip,
    });
    return FmTrashResult.fromJson(json);
  }
}
