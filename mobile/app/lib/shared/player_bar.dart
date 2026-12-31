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
import 'cover_tint.dart';
import 'playback.dart';
import 'queue_panel.dart';
import 'seek_bar.dart';
import 'song_tile.dart';
import 'sources.dart';
import 'swipe_to_skip.dart';
import 'track_swipe_card.dart';
import 'zero_toast.dart';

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
      style: TextStyle(color: context.zero.warning, fontSize: 11.5, height: 1.2),
    );
  }
}

class PlayerBar extends ConsumerStatefulWidget {
  const PlayerBar({this.onOpen, this.onQueue, super.key});

  /// Total vertical footprint of the floating mini-player card including its
  /// outer top/bottom margins (56 card + 6 top + 10 bottom).
  static const double floatingHeight = 72;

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
    final theme = Theme.of(context);
    final scheme = theme.colorScheme;
    final cover = snapshot.current?.cover.trim() ?? '';
    final extractedSeed = cover.isEmpty
        ? null
        : (cachedCoverSeed(cover) ??
              ref
                  .watch(
                    coverSeedColorProvider((
                      cover,
                      SourceScope.lookup(
                            context,
                            snapshot.current?.source,
                          )?.coverHeaders ??
                          const <String, String>{},
                    )),
                  )
                  .value);
    final tint = CoverTintPalette.fromSeed(
      extractedSeed ?? scheme.primary,
      brightness: theme.brightness,
      scheme: scheme,
    );
    final clip = ref.watch(displayedClipProvider);
    final transport = ref.read(transportProvider);
    final buffering = snapshot.state == PlaybackStatus.valueBuffering;
    final notice = _inlineNotice(view);
    final hasStatus = buffering || notice.isNotEmpty;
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
        mainAxisSize: MainAxisSize.min,
        children: [
          Text(
            trackTitle,
            maxLines: 1,
            overflow: TextOverflow.ellipsis,
            style: TextStyle(
              fontSize: 13.5,
              height: 1.25,
              fontWeight: FontWeight.w600,
              color: tint.titleColor,
            ),
          ),
          if (hasStatus)
            const _CompactNotice()
          else if (clip != null)
            LiveClipSubtitle(
              clipStartMs: clip.startMs,
              clipEndMs: clip.endMs,
              style: TextStyle(
                color: tint.progressFill,
                fontSize: 11.5,
                height: 1.2,
              ),
            )
          else if (trackArtist.isNotEmpty)
            Text(
              trackArtist,
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              style: TextStyle(
                color: tint.subtitleColor,
                fontSize: 11.5,
                height: 1.2,
              ),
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
        surfaceColor: tint.surface,
        child: SizedBox(
          height: 56,
          child: Stack(
            children: [
              Positioned.fill(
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
                            final opacity = ((1 - magnitude) * frame.entrance)
                                .clamp(0.0, 1.0);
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
                                          const SizedBox(width: 8),
                                          CoverArt(
                                            source: frame.current?.source,
                                            cover: frame.current?.cover ?? '',
                                            size: 40,
                                            radius: 8,
                                          ),
                                          const SizedBox(width: 10),
                                          Expanded(
                                            child: titleFor(frame.current),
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
                      color: tint.subtitleColor,
                      constraints: const BoxConstraints.tightFor(
                        width: 40,
                        height: 42,
                      ),
                      padding: EdgeInsets.zero,
                    ),
                    PlayPauseButton(
                      size: 42,
                      iconSize: 22,
                      color: tint.titleColor,
                    ),
                    MergeSemantics(
                      child: Semantics(
                        identifier: SemanticsIds.playerQueue,
                        child: IconButton(
                          key: const Key('queue-button'),
                          tooltip: '队列',
                          iconSize: 20,
                          color: tint.subtitleColor,
                          padding: EdgeInsets.zero,
                          constraints: const BoxConstraints.tightFor(
                            width: 40,
                            height: 42,
                          ),
                          style: IconButton.styleFrom(
                            minimumSize: const Size(40, 42),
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
              Positioned(
                left: 10,
                right: 10,
                bottom: 2,
                child: IgnorePointer(
                  child: _MiniPlayerProgressBar(
                    key: const Key('player-bar-progress'),
                    trackColor: tint.progressTrack,
                    fillColor: tint.progressFill,
                  ),
                ),
              ),
            ],
          ),
        ),
      ),
    );
  }
}

class _MiniPlayerProgressBar extends ConsumerWidget {
  const _MiniPlayerProgressBar({
    required this.trackColor,
    required this.fillColor,
    super.key,
  });

  final Color trackColor;
  final Color fillColor;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final clock = ref.watch(playbackClockProvider);
    final duration = clock.durationMs;
    final progress = duration > 0
        ? (clock.positionMs / duration).clamp(0.0, 1.0)
        : null;
    return ExcludeSemantics(
      child: ClipRRect(
        borderRadius: BorderRadius.circular(1.1),
        child: SizedBox(
          height: 2.2,
          width: double.infinity,
          child: progress == null
              ? const SizedBox.shrink()
              : Stack(
                  fit: StackFit.expand,
                  children: [
                    ColoredBox(color: trackColor),
                    FractionallySizedBox(
                      key: const Key('player-bar-progress-fill'),
                      alignment: Alignment.centerLeft,
                      widthFactor: progress,
                      child: DecoratedBox(
                        decoration: BoxDecoration(
                          color: fillColor,
                          borderRadius: BorderRadius.circular(1.1),
                        ),
                      ),
                    ),
                  ],
                ),
        ),
      ),
    );
  }
}

/// Borderless album-tinted rounded surface for the docked mini-player bar.
class PlayerCard extends StatelessWidget {
  const PlayerCard({required this.child, this.surfaceColor, super.key});

  final Widget child;
  final Color? surfaceColor;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final dark = theme.brightness == Brightness.dark;
    final scheme = theme.colorScheme;
    final surface =
        surfaceColor ??
        CoverTintPalette.fromSeed(
          scheme.primary,
          brightness: theme.brightness,
          scheme: scheme,
        ).surface;
    return Padding(
      padding: const EdgeInsets.fromLTRB(10, 6, 10, 10),
      child: AnimatedContainer(
        duration: const Duration(milliseconds: 280),
        curve: Curves.easeOutCubic,
        decoration: BoxDecoration(
          color: surface,
          borderRadius: BorderRadius.circular(12),
          boxShadow: dark
              ? [
                  BoxShadow(
                    color: Colors.black.withValues(alpha: 0.30),
                    blurRadius: 12,
                    offset: const Offset(0, 4),
                  ),
                ]
              : [
                  BoxShadow(
                    color: Colors.black.withValues(alpha: 0.06),
                    blurRadius: 10,
                    offset: const Offset(0, 3),
                  ),
                ],
        ),
        child: Material(
          type: MaterialType.transparency,
          elevation: 0,
          shape: RoundedRectangleBorder(
            borderRadius: BorderRadius.circular(12),
            side: BorderSide.none,
          ),
          clipBehavior: Clip.antiAlias,
          child: child,
        ),
      ),
    );
  }
}
