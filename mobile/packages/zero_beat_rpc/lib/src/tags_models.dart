import 'package:zero_beat_core/zero_beat_core.dart';

import 'envelope.dart';

/// Structured semantic tags and summary for a single song from `library.tags.get`.
class TrackTagsInfo {
  const TrackTagsInfo({
    required this.songId,
    required this.found,
    required this.tags,
    required this.summary,
    required this.instrumental,
    required this.energy,
    required this.updatedAt,
  });

  final String songId;
  final bool found;
  final List<String> tags;
  final String summary;
  final bool? instrumental;
  final String energy;
  final String updatedAt;

  static TrackTagsInfo fromJson(Map<String, Object?> json) => TrackTagsInfo(
    songId: json['song_id']?.toString() ?? '',
    found: json['found'] == true,
    tags: _stringListOf(json['tags']),
    summary: json['summary']?.toString() ?? '',
    instrumental: json['instrumental'] is bool
        ? json['instrumental'] as bool
        : null,
    energy: json['energy']?.toString() ?? '',
    updatedAt: json['updated_at']?.toString() ?? '',
  );
}

/// Tag frequency bucket in [TagFacetsResult].
class TagFacet {
  const TagFacet({required this.tag, required this.count});

  final String tag;
  final int count;

  static TagFacet fromJson(Map<String, Object?> json) => TagFacet(
    tag: json['tag']?.toString() ?? '',
    count: (json['count'] as num?)?.toInt() ?? 0,
  );
}

/// Energy level frequency bucket in [TagFacetsResult].
class EnergyFacet {
  const EnergyFacet({required this.energy, required this.count});

  final String energy;
  final int count;

  static EnergyFacet fromJson(Map<String, Object?> json) => EnergyFacet(
    energy: json['energy']?.toString() ?? '',
    count: (json['count'] as num?)?.toInt() ?? 0,
  );
}

/// Aggregated semantic tag and attribute distribution from `library.tags.list`.
class TagFacetsResult {
  const TagFacetsResult({
    required this.tags,
    required this.energies,
    required this.instrumentalCount,
    required this.vocalCount,
    required this.taggedCount,
    required this.totalCount,
  });

  final List<TagFacet> tags;
  final List<EnergyFacet> energies;
  final int instrumentalCount;
  final int vocalCount;
  final int taggedCount;
  final int totalCount;

  static TagFacetsResult fromJson(Map<String, Object?> json) => TagFacetsResult(
    tags: List.unmodifiable([
      for (final item in json['tags'] as List? ?? const [])
        TagFacet.fromJson(objectOf(item, 'tag_facets.tag')),
    ]),
    energies: List.unmodifiable([
      for (final item in json['energies'] as List? ?? const [])
        EnergyFacet.fromJson(objectOf(item, 'tag_facets.energy')),
    ]),
    instrumentalCount: (json['instrumental_count'] as num?)?.toInt() ?? 0,
    vocalCount: (json['vocal_count'] as num?)?.toInt() ?? 0,
    taggedCount: (json['tagged_count'] as num?)?.toInt() ?? 0,
    totalCount: (json['total_count'] as num?)?.toInt() ?? 0,
  );
}

/// A single hit returned by `search.semantic`.
class SemanticSearchHit {
  const SemanticSearchHit({
    required this.song,
    required this.tags,
    required this.summary,
    required this.instrumental,
    required this.energy,
    required this.hasLyrics,
    required this.matchedFields,
    required this.lyricSnippet,
  });

  final Song song;
  final List<String> tags;
  final String summary;
  final bool? instrumental;
  final String energy;
  final bool hasLyrics;
  final List<String> matchedFields;
  final String lyricSnippet;

  static SemanticSearchHit fromJson(Map<String, Object?> json) =>
      SemanticSearchHit(
        song: Song.fromJson(objectOf(json['song'], 'semantic_hit.song')),
        tags: _stringListOf(json['tags']),
        summary: json['summary']?.toString() ?? '',
        instrumental: json['instrumental'] is bool
            ? json['instrumental'] as bool
            : null,
        energy: json['energy']?.toString() ?? '',
        hasLyrics: json['has_lyrics'] == true,
        matchedFields: _stringListOf(json['matched_fields']),
        lyricSnippet: json['lyric_snippet']?.toString() ?? '',
      );
}

/// Paginated semantic search response from `search.semantic`.
class SemanticSearchResult {
  const SemanticSearchResult({
    required this.items,
    required this.offset,
    required this.limit,
    required this.total,
  });

  final List<SemanticSearchHit> items;
  final int offset;
  final int limit;
  final int total;

  static SemanticSearchResult fromJson(Map<String, Object?> json) =>
      SemanticSearchResult(
        items: List.unmodifiable([
          for (final item in json['items'] as List? ?? const [])
            SemanticSearchHit.fromJson(
              objectOf(item, 'semantic_search.item'),
            ),
        ]),
        offset: (json['offset'] as num?)?.toInt() ?? 0,
        limit: (json['limit'] as num?)?.toInt() ?? 0,
        total: (json['total'] as num?)?.toInt() ?? 0,
      );
}

List<String> _stringListOf(Object? raw) {
  if (raw is! List) return const [];
  return List<String>.unmodifiable([
    for (final item in raw) item.toString(),
  ]);
}
