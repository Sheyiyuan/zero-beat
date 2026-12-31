import 'package:flutter/widgets.dart';
import 'package:zero_beat_core/zero_beat_core.dart';
import 'package:zero_beat_rpc/zero_beat_rpc.dart';

import 'sources.dart';

String sourceLabel(BuildContext context, SourceID source) =>
    SourceScope.lookup(context, source)?.displayName ??
    (source == SourceID.valueLocal ? '本机' : source.value);

String sourceShortLabel(BuildContext context, SourceID source) {
  final info = SourceScope.lookup(context, source);
  return info != null && info.mark.isNotEmpty
      ? info.mark
      : sourceLabel(context, source);
}

String formatClipRangeLabel(int startMs, int endMs) {
  final start = formatClock(startMs);
  if (endMs <= 0) return '片段 $start–结尾';
  return '片段 $start–${formatClock(endMs)}';
}

String? playbackClipSubtitle({
  required int clipStartMs,
  required int clipEndMs,
  required int positionMs,
}) {
  if (clipStartMs <= 0 && clipEndMs <= 0) return null;
  return '${formatClipRangeLabel(clipStartMs, clipEndMs)} · 原曲 ${formatClock(positionMs)}';
}

String formatClock(int ms) {
  final safe = ms < 0 ? 0 : ms;
  final total = safe ~/ 1000;
  final minutes = total ~/ 60;
  final seconds = total % 60;
  return '$minutes:${seconds.toString().padLeft(2, '0')}';
}

String errorText(Object error) {
  if (error is RpcException) {
    return error.message.isEmpty ? '请求失败' : error.message;
  }
  final text = error.toString();
  const prefix = 'Exception: ';
  if (text.startsWith(prefix)) return text.substring(prefix.length);
  return text;
}

String songDisplayTitle(Song song) {
  final custom = song.customTitle.trim();
  if (custom.isNotEmpty) return custom;
  return song.title.isNotEmpty ? song.title : '未命名';
}

Song songFromTrack(Track track) {
  return Song(
    id: track.id,
    source: track.source,
    remoteId: track.externalId,
    page: track.page,
    partCount: track.partCount,
    cid: track.cid,
    extra: track.extra,
    title: track.title,
    customTitle: '',
    artist: track.artist,
    album: track.album,
    durationMs: track.durationMs,
    cover: track.cover,
  );
}

Song songFromVideoPart(
  VideoPartInfo part, {
  int? totalParts,
  String fallbackArtist = '',
  String fallbackCover = '',
}) {
  final page = part.page > 0 ? part.page : 1;
  final resolvedTotal = part.totalParts > 0
      ? part.totalParts
      : (totalParts ?? 0);
  final videoTitle = part.title.trim();
  final partTitle = part.partTitle.trim();
  final resolvedTitle = part.songTitle.trim().isNotEmpty
      ? part.songTitle.trim()
      : (resolvedTotal > 1 && partTitle.isNotEmpty && partTitle != videoTitle
            ? (videoTitle.isNotEmpty ? '$videoTitle / $partTitle' : partTitle)
            : (videoTitle.isNotEmpty ? videoTitle : 'P$page'));
  return Song(
    id: '${part.source.value}:${part.externalId}:$page',
    source: part.source,
    remoteId: part.externalId,
    page: page,
    partCount: resolvedTotal,
    cid: part.cid,
    title: resolvedTitle,
    customTitle: '',
    artist: part.artist.trim().isNotEmpty ? part.artist : fallbackArtist,
    album: videoTitle,
    durationMs: part.durationMs,
    cover: part.cover.trim().isNotEmpty ? part.cover : fallbackCover,
  );
}

PlayerView playerView({
  PlaybackStatus state = PlaybackStatus.valueIdle,
  int positionMs = 0,
  int durationMs = 0,
  double volume = 0.8,
  List<Song> queue = const <Song>[],
  int index = 0,
  Song? current,
  String notice = '',
  String? noticeLevel,
  bool playWhenReady = false,
  String? playbackId,
  PlaybackMode mode = PlaybackMode.valueListLoop,
  String fmSource = '',
  double speed = 1.0,
}) {
  return PlayerView(
    playbackId: playbackId,
    playWhenReady: playWhenReady,
    notice: notice,
    noticeLevel: noticeLevel ?? (notice.isEmpty ? '' : 'info'),
    fmSource: fmSource,
    speed: speed,
    snapshot: PlaybackSnapshot(
      queue: queue,
      index: index,
      current: current,
      state: state,
      positionMs: positionMs,
      durationMs: durationMs,
      mode: mode,
      volume: volume,
      compDb: 0,
      songCompDb: 0,
      autoGain: false,
      muted: false,
      awaiting: false,
      requestId: 0,
      quality: Quality.valueAuto,
    ),
  );
}

PlayerView playerViewWithVolume(PlayerView view, double volume) {
  final snapshot = view.snapshot;
  return PlayerView(
    playbackId: view.playbackId,
    playWhenReady: view.playWhenReady,
    notice: view.notice,
    noticeLevel: view.noticeLevel,
    fmSource: view.fmSource,
    speed: view.speed,
    snapshot: PlaybackSnapshot(
      queue: snapshot.queue,
      index: snapshot.index,
      current: snapshot.current,
      state: snapshot.state,
      positionMs: snapshot.positionMs,
      durationMs: snapshot.durationMs,
      mode: snapshot.mode,
      volume: volume,
      compDb: snapshot.compDb,
      songCompDb: snapshot.songCompDb,
      autoGain: snapshot.autoGain,
      muted: snapshot.muted,
      awaiting: snapshot.awaiting,
      requestId: snapshot.requestId,
      sleepUntil: snapshot.sleepUntil,
      quality: snapshot.quality,
    ),
  );
}

bool isPlaying(PlayerView view) =>
    view.snapshot.state == PlaybackStatus.valuePlaying;
