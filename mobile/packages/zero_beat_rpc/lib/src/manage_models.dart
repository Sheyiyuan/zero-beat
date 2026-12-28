import 'package:zero_beat_core/zero_beat_core.dart';

import 'envelope.dart';

/// A single part item under a multi-part video entry in [PlaylistManageView].
class ManagedPartItem {
  const ManagedPartItem({
    required this.song,
    required this.partTitle,
    required this.page,
    required this.hidden,
    required this.unlocked,
  });

  final Song song;
  final String partTitle;
  final int page;
  final bool hidden;
  final bool unlocked;

  static ManagedPartItem fromJson(Map<String, Object?> json) => ManagedPartItem(
    song: Song.fromJson(objectOf(json['song'], 'managed_part.song')),
    partTitle: json['part_title']?.toString() ?? '',
    page: (json['page'] as num?)?.toInt() ?? 1,
    hidden: json['hidden'] == true,
    unlocked: json['unlocked'] == true,
  );
}

/// A single track or multi-part video group in [PlaylistManageView].
class ManagedEntry {
  const ManagedEntry({
    required this.song,
    required this.hidden,
    required this.inherited,
    required this.isMultiPart,
    required this.groupTitle,
    required this.partCount,
    required this.visibleCount,
    required this.partsLoaded,
    required this.parts,
  });

  final Song song;
  final bool hidden;
  final bool inherited;
  final bool isMultiPart;
  final String groupTitle;
  final int partCount;
  final int visibleCount;
  final bool partsLoaded;
  final List<ManagedPartItem> parts;

  static ManagedEntry fromJson(Map<String, Object?> json) => ManagedEntry(
    song: Song.fromJson(objectOf(json['song'], 'managed_entry.song')),
    hidden: json['hidden'] == true,
    inherited: json['inherited'] == true,
    isMultiPart: json['is_multi_part'] == true,
    groupTitle: json['group_title']?.toString() ?? '',
    partCount: (json['part_count'] as num?)?.toInt() ?? 0,
    visibleCount: (json['visible_count'] as num?)?.toInt() ?? 0,
    partsLoaded: json['parts_loaded'] == true,
    parts: List.unmodifiable([
      for (final item in json['parts'] as List? ?? const [])
        ManagedPartItem.fromJson(objectOf(item, 'managed_entry.part')),
    ]),
  );
}

/// Full management view for a playlist, including hidden tracks and multi-part expansion.
class PlaylistManageView {
  const PlaylistManageView({
    required this.playlist,
    required this.entries,
    required this.totalVisible,
    required this.totalHidden,
  });

  final Playlist playlist;
  final List<ManagedEntry> entries;
  final int totalVisible;
  final int totalHidden;

  static PlaylistManageView fromJson(Map<String, Object?> json) =>
      PlaylistManageView(
        playlist: Playlist.fromJson(
          objectOf(json['playlist'], 'playlist_manage.playlist'),
        ),
        entries: List.unmodifiable([
          for (final item in json['entries'] as List? ?? const [])
            ManagedEntry.fromJson(objectOf(item, 'playlist_manage.entry')),
        ]),
        totalVisible: (json['total_visible'] as num?)?.toInt() ?? 0,
        totalHidden: (json['total_hidden'] as num?)?.toInt() ?? 0,
      );
}

/// Cached or freshly fetched part metadata for a multi-part video.
class VideoPartInfo {
  const VideoPartInfo({
    required this.source,
    required this.externalId,
    required this.page,
    required this.cid,
    required this.title,
    required this.partTitle,
    required this.songTitle,
    required this.durationMs,
    required this.artist,
    required this.cover,
    required this.totalParts,
    required this.fetchedAt,
  });

  final SourceID source;
  final String externalId;
  final int page;
  final BigInt cid;
  final String title;
  final String partTitle;
  final String songTitle;
  final int durationMs;
  final String artist;
  final String cover;
  final int totalParts;
  final int fetchedAt;

  static VideoPartInfo fromJson(Map<String, Object?> json) => VideoPartInfo(
    source: SourceID(json['source']?.toString() ?? ''),
    externalId: json['external_id']?.toString() ?? '',
    page: (json['page'] as num?)?.toInt() ?? 1,
    cid: BigInt.tryParse(json['cid']?.toString() ?? '0') ?? BigInt.zero,
    title: json['title']?.toString() ?? '',
    partTitle: json['part_title']?.toString() ?? '',
    songTitle: json['song_title']?.toString() ?? '',
    durationMs: (json['duration_ms'] as num?)?.toInt() ?? 0,
    artist: json['artist']?.toString() ?? '',
    cover: json['cover']?.toString() ?? '',
    totalParts: (json['total_parts'] as num?)?.toInt() ?? 0,
    fetchedAt: (json['fetched_at'] as num?)?.toInt() ?? 0,
  );
}

/// Response payload for `library.video_parts`.
class VideoPartsResult {
  const VideoPartsResult({
    required this.source,
    required this.externalId,
    required this.title,
    required this.totalParts,
    required this.parts,
  });

  final SourceID source;
  final String externalId;
  final String title;
  final int totalParts;
  final List<VideoPartInfo> parts;

  static VideoPartsResult fromJson(Map<String, Object?> json) =>
      VideoPartsResult(
        source: SourceID(json['source']?.toString() ?? ''),
        externalId: json['external_id']?.toString() ?? '',
        title: json['title']?.toString() ?? '',
        totalParts: (json['total_parts'] as num?)?.toInt() ?? 0,
        parts: List.unmodifiable([
          for (final item in json['parts'] as List? ?? const [])
            VideoPartInfo.fromJson(objectOf(item, 'video_parts.part')),
        ]),
      );
}
