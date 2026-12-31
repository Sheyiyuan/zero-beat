import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:zero_beat_core/zero_beat_core.dart';
import 'package:zero_beat_rpc/zero_beat_rpc.dart';

import '../app/icons.dart';
import '../app/providers.dart';
import '../app/semantics_ids.dart';
import '../app/theme.dart';
import '../core/developer_log.dart';
import '../shared/playback.dart';
import '../shared/sources.dart';
import '../shared/zero_toast.dart';
import 'session.dart';

bool supportsTrackLike(Song song, SourceInfo? source, TrackPolicy? policy) =>
    song.remoteId.trim().isNotEmpty &&
    source?.id == song.source &&
    source?.supportsLike == true &&
    policy?.supportsFeedback == true;

class _FeedbackVersionController extends Notifier<int> {
  @override
  int build() {
    final api = ref.watch(coreApiProvider);
    final subscription = api.changes.listen((event) {
      if (event == 'auth.changed' || event == 'all.changed') {
        state = state + 1;
      }
    });
    ref.onDispose(subscription.cancel);
    return 0;
  }
}

final _feedbackVersionProvider =
    NotifierProvider<_FeedbackVersionController, int>(
      _FeedbackVersionController.new,
    );

class _FeedbackGuard {
  final Set<String> pendingLikes = <String>{};
  bool trashPending = false;
}

final _feedbackGuardProvider = Provider<_FeedbackGuard>(
  (ref) => _FeedbackGuard(),
);

/// Local optimistic overrides for song liked states so tapping the heart gives
/// immediate visual response and rolls back cleanly on RPC failure.
class TrackLikeOverridesController extends Notifier<Map<String, bool>> {
  @override
  Map<String, bool> build() => const <String, bool>{};

  void setLiked(String songId, bool liked) {
    state = {...state, songId: liked};
  }

  void restore(String songId, bool? previous) {
    if (previous == null) {
      if (!state.containsKey(songId)) return;
      final next = Map<String, bool>.of(state)..remove(songId);
      state = next;
    } else {
      state = {...state, songId: previous};
    }
  }
}

final trackLikeOverridesProvider =
    NotifierProvider<TrackLikeOverridesController, Map<String, bool>>(
      TrackLikeOverridesController.new,
    );

TrackLikeStatus _unsupportedLikeStatus(String songId) =>
    TrackLikeStatus(songId: songId, liked: false, supported: false);

/// Queries whether the track identified by [songId] is liked on its upstream
/// source. Gracefully falls back to `supported: false` on older cores or errors.
final trackLikeStatusProvider = FutureProvider.autoDispose
    .family<TrackLikeStatus, String>((ref, songId) async {
      ref.watch(_feedbackVersionProvider);
      final api = ref.watch(coreApiProvider);
      if (songId.isEmpty || api is! CoreFeatureTransport) {
        return _unsupportedLikeStatus(songId);
      }
      final current = ref.read(playerProvider).snapshot.current;
      final targetSong = current != null && current.id == songId
          ? current
          : null;
      if (targetSong != null &&
          !supportsTrackLike(
            targetSong,
            ref.watch(sourceListProvider).lookup(targetSong.source),
            ref.watch(trackPolicyProvider(trackKey(targetSong))).valueOrNull,
          )) {
        return _unsupportedLikeStatus(songId);
      }
      try {
        return await api.trackLikeStatus(
          song: targetSong,
          songId: targetSong == null ? songId : null,
        );
      } on UnsupportedError {
        return _unsupportedLikeStatus(songId);
      } on RpcException {
        return _unsupportedLikeStatus(songId);
      } catch (_) {
        return _unsupportedLikeStatus(songId);
      }
    });

/// Synchronous best-known liked state for menus and actions.
bool isTrackLikedNow(WidgetRef ref, Song song) {
  final override = ref.read(trackLikeOverridesProvider)[song.id];
  if (override != null) return override;
  return ref.read(trackLikeStatusProvider(song.id)).valueOrNull?.liked ?? false;
}

void _showFeedbackSnack(
  BuildContext context,
  String message, {
  ZeroToastTone tone = ZeroToastTone.info,
}) {
  if (!context.mounted) return;
  showZeroToast(context, message, tone: tone);
}

/// Toggles heart-like state for [song] with duplicate-tap protection,
/// optimistic UI update, rollback on failure, and concise SnackBar feedback.
Future<void> toggleTrackLike(
  BuildContext context,
  WidgetRef ref,
  Song song,
) async {
  if (ref.read(sourceListProvider).lookup(song.source)?.supportsLike != true) {
    return;
  }
  final guard = ref.read(_feedbackGuardProvider);
  if (!guard.pendingLikes.add(song.id)) return;

  final api = ref.read(coreApiProvider);
  if (api is! CoreFeatureTransport) {
    guard.pendingLikes.remove(song.id);
    _showFeedbackSnack(context, '当前核心未提供红心喜欢功能');
    return;
  }

  final overrides = ref.read(trackLikeOverridesProvider);
  final previousOverride = overrides[song.id];
  final remoteLiked =
      ref.read(trackLikeStatusProvider(song.id)).valueOrNull?.liked ?? false;
  final nextLiked = !(previousOverride ?? remoteLiked);

  ref.read(trackLikeOverridesProvider.notifier).setLiked(song.id, nextLiked);
  try {
    final result = await api.likeTrack(song: song, like: nextLiked);
    ref
        .read(trackLikeOverridesProvider.notifier)
        .setLiked(song.id, result.liked);
    if (context.mounted) {
      _showFeedbackSnack(context, result.liked ? '已红心喜欢' : '已取消红心');
    }
  } catch (error) {
    ref
        .read(trackLikeOverridesProvider.notifier)
        .restore(song.id, previousOverride);
    final message = errorText(error);
    DeveloperLog.instance.warning('播放', '红心操作失败：$message');
    if (context.mounted) {
      _showFeedbackSnack(context, message, tone: ZeroToastTone.error);
    }
  } finally {
    guard.pendingLikes.remove(song.id);
  }
}

/// Marks [song] (or current track when omitted) as disliked in Personal FM and
/// optionally skips it. Returns `true` when the RPC call succeeded.
Future<bool> trashFmTrackAction(
  BuildContext context,
  WidgetRef ref, {
  Song? song,
  bool skip = true,
}) async {
  final target = song ?? ref.read(playerProvider).snapshot.current;
  if (target == null ||
      ref.read(sourceListProvider).lookup(target.source)?.supportsFmTrash !=
          true) {
    return false;
  }
  final guard = ref.read(_feedbackGuardProvider);
  if (guard.trashPending) return false;
  guard.trashPending = true;

  final api = ref.read(coreApiProvider);
  if (api is! CoreFeatureTransport) {
    guard.trashPending = false;
    _showFeedbackSnack(context, '当前核心未提供私人漫游不喜欢功能');
    return false;
  }

  if (skip) {
    ref.read(interruptionPolicyProvider).noteUserTransport();
  }
  try {
    final result = await api.trashFmTrack(song: song, skip: skip);
    if (context.mounted) {
      _showFeedbackSnack(
        context,
        result.skipped ? '已移出私人漫游并跳过' : '已标记不喜欢',
      );
    }
    return true;
  } catch (error) {
    final message = errorText(error);
    DeveloperLog.instance.warning('播放', '私人漫游不喜欢失败：$message');
    if (context.mounted) {
      _showFeedbackSnack(context, message, tone: ZeroToastTone.error);
    }
    return false;
  } finally {
    guard.trashPending = false;
  }
}

/// Compact 40dp Heart button for Now Playing title row.
class TrackLikeButton extends ConsumerWidget {
  const TrackLikeButton({required this.song, super.key});

  final Song song;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final override = ref.watch(
      trackLikeOverridesProvider.select((map) => map[song.id]),
    );
    final remoteLiked = ref.watch(
      trackLikeStatusProvider(song.id).select((v) => v.valueOrNull?.liked),
    );
    final liked = override ?? remoteLiked ?? false;
    final palette = context.zero;

    return SizedBox(
      width: 40,
      height: 48,
      child: Center(
        child: MergeSemantics(
          child: Semantics(
            identifier: SemanticsIds.playerLike,
            toggled: liked,
            child: IconButton(
              key: const Key('now-playing-like'),
              tooltip: liked ? '取消红心' : '红心喜欢',
              iconSize: 20,
              padding: EdgeInsets.zero,
              constraints: const BoxConstraints.tightFor(width: 40, height: 40),
              style: IconButton.styleFrom(
                minimumSize: const Size(40, 40),
                tapTargetSize: MaterialTapTargetSize.shrinkWrap,
                backgroundColor: liked
                    ? palette.accentSoft
                    : Colors.transparent,
              ),
              onPressed: () => toggleTrackLike(context, ref, song),
              icon: Icon(
                AppIcons.heart,
                color: liked ? palette.accent : palette.muted,
              ),
            ),
          ),
        ),
      ),
    );
  }
}

/// Dislike & Skip button occupying the leftmost transport slot in FM mode.
class FmTrashButton extends ConsumerWidget {
  const FmTrashButton({required this.song, super.key});

  final Song? song;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    return MergeSemantics(
      child: Semantics(
        identifier: SemanticsIds.playerFmTrash,
        child: IconButton(
          key: const Key('now-playing-fm-trash'),
          tooltip: '不喜欢并跳过',
          onPressed: song == null
              ? null
              : () => trashFmTrackAction(context, ref, song: song, skip: true),
          icon: Icon(AppIcons.dislike, color: context.zero.muted),
        ),
      ),
    );
  }
}
