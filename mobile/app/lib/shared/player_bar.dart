import 'dart:async';
import 'dart:math' as math;

import 'package:flutter/material.dart';
import 'package:flutter/semantics.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:zero_beat_core/zero_beat_core.dart' hide Clip;
import 'package:zero_beat_rpc/zero_beat_rpc.dart';

import '../app/icons.dart';
import '../app/providers.dart';
import '../app/semantics_ids.dart';
import '../app/theme.dart';
import '../engine/playback_host.dart';
import '../features/content_pages.dart';
import '../features/library_actions.dart';
import '../features/lyrics_page.dart';
import '../features/navigation.dart';
import '../features/playback_clip.dart';
import '../features/playback_speed_sheet.dart';
import '../features/session.dart';
import '../features/song_actions.dart';
import '../features/track_feedback.dart';
import '../features/track_tags_sheet.dart';
import '../features/video_parts_sheet.dart';
import '../platform/system_volume.dart';
import 'cover_art.dart';
import 'playback.dart';
import 'progress_ring.dart';
import 'queue_panel.dart';
import 'seek_bar.dart';
import 'song_tile.dart';
import 'swipe_to_skip.dart';
import 'track_swipe_card.dart';

part 'player_controls.dart';
part 'player_volume_control.dart';
part 'now_playing_body.dart';
part 'now_playing_cover_stage.dart';

enum PlayerStage { cover, lyrics, queue }

/// Core playback text that still belongs on the player. Failures and the
/// host's own warnings (compensation, loudnorm, focus) use a toast instead.
String _inlineNotice(PlayerView view) {
  if (view.noticeLevel == 'error') return '';
  return view.notice;
}

class _CompactNotice extends ConsumerWidget {
  const _CompactNotice();

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    return _line(context, ref.watch(playerProvider));
  }

  Widget _line(BuildContext context, PlayerView view) {
    final buffering = view.snapshot.state == PlaybackStatus.valueBuffering;
    final notice = _inlineNotice(view);
    final text = buffering ? '缓冲中' : notice;
    if (text.isEmpty) return const SizedBox.shrink();
    return Text(
      text,
      key: buffering ? Key('buffering-label') : Key('player-notice'),
      maxLines: 1,
      overflow: TextOverflow.ellipsis,
      style: TextStyle(color: context.zero.warning, fontSize: 12),
    );
  }
}

class PlayerBar extends ConsumerStatefulWidget {
  const PlayerBar({this.onOpen, this.onQueue, super.key});

  /// Total vertical footprint of the floating mini-player card including its
  /// outer top/bottom margins (64 card + 8 top + 10 bottom).
  static const double floatingHeight = 82;

  final VoidCallback? onOpen;
  final VoidCallback? onQueue;

  @override
  ConsumerState<PlayerBar> createState() => _PlayerBarState();
}

class _PlayerBarState extends ConsumerState<PlayerBar> {
  double _verticalDragDy = 0;

  void _onVerticalDragStart(DragStartDetails details) {
    _verticalDragDy = 0;
  }

  void _onVerticalDragUpdate(DragUpdateDetails details) {
    _verticalDragDy += details.delta.dy;
  }

  void _onVerticalDragEnd(DragEndDetails details) {
    final dy = _verticalDragDy;
    _verticalDragDy = 0;
    final velocity = details.primaryVelocity ?? 0;
    if (widget.onOpen != null && (dy <= -36 || velocity <= -300)) {
      widget.onOpen!();
    }
  }

  void _onVerticalDragCancel() {
    _verticalDragDy = 0;
  }

  @override
  Widget build(BuildContext context) {
    final view = ref.watch(playerProvider);
    final snapshot = view.snapshot;
    final hasTrack = snapshot.current != null || snapshot.queue.isNotEmpty;
    if (!hasTrack) {
      return const SizedBox.shrink();
    }
    final clip = ref.watch(displayedClipProvider);
    final transport = ref.read(transportProvider);
    final buffering = snapshot.state == PlaybackStatus.valueBuffering;
    final notice = _inlineNotice(view);
    final openStatus = buffering
        ? '缓冲中'
        : notice.isNotEmpty
        ? notice
        : clip != null
        ? formatClipRangeLabel(clip.startMs, clip.endMs)
        : null;
    String openLabel(Song? track) {
      if (track == null ||
          (track.customTitle.trim().isEmpty && track.title.isEmpty)) {
        return '未在播放';
      }
      final display = songDisplayTitle(track);
      if (track.artist.isEmpty) return display;
      return '$display，${track.artist}';
    }

    Widget titleFor(Song? track) {
      final trackTitle =
          track != null &&
              (track.customTitle.trim().isNotEmpty || track.title.isNotEmpty)
          ? songDisplayTitle(track)
          : '未在播放';
      final trackArtist = track?.artist ?? '';
      return Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        mainAxisAlignment: MainAxisAlignment.center,
        children: [
          Text(
            trackTitle,
            maxLines: 1,
            overflow: TextOverflow.ellipsis,
            style: TextStyle(
              fontSize: 14,
              fontWeight: FontWeight.w600,
              color: context.zero.text,
            ),
          ),
          if (clip != null)
            LiveClipSubtitle(
              clipStartMs: clip.startMs,
              clipEndMs: clip.endMs,
              style: TextStyle(color: context.zero.accent, fontSize: 12),
            )
          else if (trackArtist.isNotEmpty)
            Text(
              trackArtist,
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              style: TextStyle(color: context.zero.muted, fontSize: 12),
            ),
        ],
      );
    }

    return Semantics(
      identifier: SemanticsIds.playerMiniBar,
      container: true,
      explicitChildNodes: true,
      customSemanticsActions: {
        const CustomSemanticsAction(label: '上一首'): transport.previous,
        const CustomSemanticsAction(label: '下一首'): transport.next,
      },
      child: PlayerCard(
        child: SizedBox(
          height: 64,
          child: Row(
            children: [
              Expanded(
                child: GestureDetector(
                  behavior: HitTestBehavior.translucent,
                  onVerticalDragStart: _onVerticalDragStart,
                  onVerticalDragUpdate: _onVerticalDragUpdate,
                  onVerticalDragEnd: _onVerticalDragEnd,
                  onVerticalDragCancel: _onVerticalDragCancel,
                  child: SwipeToSkip(
                    key: const Key('player-bar-swipe'),
                    exposeSemanticsActions: false,
                    onNext: transport.next,
                    onPrevious: transport.previous,
                    travelExtent: 200,
                    builder: (context, frame) {
                      final magnitude = frame.magnitude;
                      // The old track drifts out with the finger and fades; the
                      // new one arrives from the side the swipe was heading
                      // towards.
                      final follow =
                          frame.progress * 56 -
                          frame.switchDirection * 56 * (1 - frame.entrance);
                      final opacity = ((1 - magnitude) * frame.entrance).clamp(
                        0.0,
                        1.0,
                      );
                      return Semantics(
                        identifier: SemanticsIds.playerOpen,
                        container: true,
                        button: true,
                        enabled: widget.onOpen != null,
                        label: openLabel(frame.current),
                        value: openStatus,
                        hint: widget.onOpen == null ? null : '打开正在播放',
                        onTap: widget.onOpen,
                        excludeSemantics: true,
                        child: InkWell(
                          key: const Key('open-player'),
                          excludeFromSemantics: true,
                          onTap: widget.onOpen,
                          child: ClipRect(
                            child: Transform.translate(
                              offset: Offset(follow, 0),
                              child: Opacity(
                                opacity: opacity,
                                child: Row(
                                  key: const Key('player-bar-track'),
                                  children: [
                                    const SizedBox(width: 10),
                                    CoverArt(
                                      cover: frame.current?.cover ?? '',
                                      size: 44,
                                    ),
                                    const SizedBox(width: 12),
                                    Expanded(
                                      child: Column(
                                        mainAxisAlignment:
                                            MainAxisAlignment.center,
                                        crossAxisAlignment:
                                            CrossAxisAlignment.start,
                                        children: [
                                          titleFor(frame.current),
                                          const _CompactNotice(),
                                        ],
                                      ),
                                    ),
                                  ],
                                ),
                              ),
                            ),
                          ),
                        ),
                      );
                    },
                  ),
                ),
              ),
              RestartButton(
                key: const Key('player-bar-restart'),
                iconSize: 18,
                color: context.zero.muted,
                constraints: const BoxConstraints.tightFor(
                  width: 40,
                  height: 44,
                ),
                padding: EdgeInsets.zero,
              ),
              const ProgressRingPlayButton(
                size: 44,
                strokeWidth: 2.2,
                iconSize: 22,
              ),
              MergeSemantics(
                child: Semantics(
                  identifier: SemanticsIds.playerQueue,
                  child: IconButton(
                    key: const Key('queue-button'),
                    tooltip: '队列',
                    iconSize: 20,
                    padding: EdgeInsets.zero,
                    constraints: const BoxConstraints.tightFor(
                      width: 40,
                      height: 44,
                    ),
                    style: IconButton.styleFrom(
                      minimumSize: const Size(40, 44),
                      tapTargetSize: MaterialTapTargetSize.shrinkWrap,
                    ),
                    onPressed: widget.onQueue,
                    icon: const Icon(AppIcons.queue),
                  ),
                ),
              ),
              const SizedBox(width: 4),
            ],
          ),
        ),
      ),
    );
  }
}

/// Rounded surface for the docked now-playing bar.
class PlayerCard extends StatelessWidget {
  const PlayerCard({required this.child, super.key});

  final Widget child;

  @override
  Widget build(BuildContext context) {
    final dark = Theme.of(context).brightness == Brightness.dark;
    return Padding(
      padding: const EdgeInsets.fromLTRB(12, 8, 12, 10),
      child: DecoratedBox(
        decoration: BoxDecoration(
          borderRadius: BorderRadius.circular(22),
          boxShadow: dark
              ? [
                  BoxShadow(
                    color: Colors.black.withValues(alpha: 0.42),
                    blurRadius: 16,
                    offset: const Offset(0, 4),
                  ),
                ]
              : [
                  BoxShadow(
                    color: Colors.black.withValues(alpha: 0.10),
                    blurRadius: 18,
                    offset: const Offset(0, 4),
                  ),
                  BoxShadow(
                    color: Colors.black.withValues(alpha: 0.04),
                    blurRadius: 2,
                  ),
                ],
        ),
        child: Material(
          color: context.zero.raised,
          elevation: 0,
          shape: RoundedRectangleBorder(
            borderRadius: BorderRadius.circular(22),
            side: dark
                ? BorderSide(color: context.zero.line.withValues(alpha: 0.5))
                : BorderSide.none,
          ),
          clipBehavior: Clip.antiAlias,
          child: child,
        ),
      ),
    );
  }
}
