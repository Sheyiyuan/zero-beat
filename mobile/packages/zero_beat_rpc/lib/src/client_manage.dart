import 'package:zero_beat_core/zero_beat_core.dart';

import 'api.dart';
import 'features.dart';
import 'manage_models.dart';
import 'methods.dart';

/// Typed playlist management and multi-part video RPC facade.
extension CoreManageFeatures on CoreApi {
  CoreFeatureTransport get _manageTransport {
    if (this case final CoreFeatureTransport transport) return transport;
    throw UnsupportedError('当前核心未提供此功能');
  }

  /// Loads the playlist management view including hidden items and cached multi-part details.
  Future<PlaylistManageView> playlistManage(String playlistId) async =>
      PlaylistManageView.fromJson(
        await _manageTransport.featureCall(RpcMethod.playlistManage, {
          'playlist_id': playlistId,
        }),
      );

  /// Locally hides or unhides/unlocks a song (or multi-part episode) in a playlist without touching origin.
  Future<void> setPlaylistSongHidden(
    String playlistId, {
    Song? song,
    String songId = '',
    required bool hidden,
  }) async {
    await _manageTransport.featureCall(RpcMethod.playlistHide, {
      'playlist_id': playlistId,
      if (song != null) 'song': song.toJson(),
      if (song == null && songId.isNotEmpty) 'song_id': songId,
      'hidden': hidden,
    });
  }

  /// Reads all parts of a multi-part video (7-day cache unless [forceRefresh] is true).
  Future<VideoPartsResult> videoParts(
    String source,
    String externalId, {
    bool forceRefresh = false,
  }) async => VideoPartsResult.fromJson(
    await _manageTransport.featureCall(RpcMethod.videoParts, {
      'source': source,
      'external_id': externalId,
      'force_refresh': forceRefresh,
    }),
  );

  /// Applies a bulk multi-part visibility mode (`all`, `first_only`, or `none`) in a playlist.
  Future<void> setVideoPartsMode(
    String playlistId,
    String source,
    String externalId,
    String mode,
  ) async {
    await _manageTransport.featureCall(RpcMethod.playlistPartsMode, {
      'playlist_id': playlistId,
      'source': source,
      'external_id': externalId,
      'mode': mode,
    });
  }
}
