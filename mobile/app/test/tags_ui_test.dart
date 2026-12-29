import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:zero_beat_core/zero_beat_core.dart';
import 'package:zero_beat_gui/app/providers.dart';
import 'package:zero_beat_gui/app/theme.dart';
import 'package:zero_beat_gui/features/song_actions.dart';
import 'package:zero_beat_gui/features/tag_filter_page.dart';
import 'package:zero_beat_gui/features/track_tags_sheet.dart';
import 'package:zero_beat_gui/shared/playback.dart';
import 'package:zero_beat_rpc/zero_beat_rpc.dart';

import 'support/feature_api.dart';
import 'support/pump_app.dart';
import 'support/samples.dart';

class _TagsFeatureApi extends FeatureApi {
  _TagsFeatureApi({
    Map<String, Object?>? facetsResponse,
    Map<String, Map<String, Object?>>? trackTagsById,
    Map<String, Object?> Function(Map<String, Object?> params)? onSearch,
  }) : _facetsResponse = facetsResponse ?? _defaultFacetsJson(),
       _trackTagsById = trackTagsById ?? const {},
       _onSearch = onSearch;

  Map<String, Object?> _facetsResponse;
  final Map<String, Map<String, Object?>> _trackTagsById;
  final Map<String, Object?> Function(Map<String, Object?> params)? _onSearch;

  final List<Map<String, Object?>> facetsCalls = [];
  final List<Map<String, Object?>> getCalls = [];
  final List<Map<String, Object?>> semanticSearchCalls = [];

  void setFacets(Map<String, Object?> next) => _facetsResponse = next;

  @override
  Future<Map<String, Object?>> featureCall(
    String method,
    Map<String, Object?> params,
  ) async {
    switch (method) {
      case RpcMethod.tagsList:
        facetsCalls.add(Map<String, Object?>.from(params));
        return _facetsResponse;
      case RpcMethod.tagsGet:
        getCalls.add(Map<String, Object?>.from(params));
        final songId = params['song_id']?.toString() ?? '';
        return _trackTagsById[songId] ??
            {
              'song_id': songId,
              'found': false,
              'tags': const <String>[],
              'summary': '',
              'instrumental': null,
              'energy': '',
              'updated_at': '',
            };
      case RpcMethod.searchSemantic:
        final copy = Map<String, Object?>.from(params);
        semanticSearchCalls.add(copy);
        if (_onSearch != null) return _onSearch(copy);
        return _defaultSearchJson();
      case 'browse.roots':
        return {'entries': const <Object>[]};
      default:
        return super.featureCall(method, params);
    }
  }
}

Map<String, Object?> _defaultFacetsJson() => {
  'tags': [
    {'tag': '深夜', 'count': 5},
    {'tag': 'Lo-Fi', 'count': 3},
    {'tag': '民谣', 'count': 2},
  ],
  'energies': [
    {'energy': 'low', 'count': 4},
    {'energy': 'medium', 'count': 2},
  ],
  'instrumental_count': 2,
  'vocal_count': 4,
  'tagged_count': 6,
  'total_count': 10,
};

Map<String, Object?> _emptyFacetsJson() => {
  'tags': const <Object>[],
  'energies': const <Object>[],
  'instrumental_count': 0,
  'vocal_count': 0,
  'tagged_count': 0,
  'total_count': 4,
};

Map<String, Object?> _defaultSearchJson({Song? song}) {
  final target =
      song ??
      sampleSong(
        id: 'song-night-1',
        title: '深夜雨声',
        artist: '雨夜乐队',
        source: SourceID.valueNetease,
      );
  return {
    'offset': 0,
    'limit': 50,
    'total': 1,
    'items': [
      {
        'song': target.toJson(),
        'tags': ['深夜', '民谣'],
        'summary': '雨夜散步听的温柔民谣',
        'instrumental': false,
        'energy': 'low',
        'has_lyrics': true,
        'matched_fields': ['tags', 'lyrics'],
        'lyric_snippet': '细雨打湿了窗前的霓虹',
      },
    ],
  };
}

Map<String, Object?> _taggedTrackJson(String songId) => {
  'song_id': songId,
  'found': true,
  'tags': ['深夜', '民谣', '舒缓'],
  'summary': '雨夜散步听的温柔民谣，适合深夜放空。',
  'instrumental': false,
  'energy': 'low',
  'updated_at': '2026-12-29T10:00:00Z',
};

void main() {
  testWidgets(
    'TagFilterBody renders facets, filters by tag without query, shows summary & lyric snippet, and clears filters',
    (tester) async {
      final api = _TagsFeatureApi();
      addTearDown(api.closeControllers);

      await tester.pumpWidget(
        ProviderScope(
          overrides: [coreApiProvider.overrideWithValue(api)],
          child: MaterialApp(
            theme: buildZeroTheme(),
            home: const Scaffold(body: TagFilterBody()),
          ),
        ),
      );
      await tester.pumpAndSettle();

      // Facet chips render and no search runs before any criteria is active.
      expect(api.facetsCalls, hasLength(1));
      expect(api.semanticSearchCalls, isEmpty);
      expect(find.text('深夜 (5)'), findsOneWidget);
      expect(find.text('Lo-Fi (3)'), findsOneWidget);
      expect(find.text('纯音乐 (2)'), findsOneWidget);
      expect(find.text('人声 (4)'), findsOneWidget);
      expect(find.text('能量:低 (4)'), findsOneWidget);

      // Tapping a tag chip triggers search.semantic even with an empty query.
      await tester.tap(find.byKey(const ValueKey('tag-facet-chip-深夜')));
      await tester.pumpAndSettle();

      expect(api.semanticSearchCalls, hasLength(1));
      expect(api.semanticSearchCalls.last['query'], isNull);
      expect(api.semanticSearchCalls.last['tags'], ['深夜']);
      expect(find.text('深夜雨声'), findsOneWidget);
      expect(
        find.byKey(const ValueKey('semantic-summary-song-night-1')),
        findsOneWidget,
      );
      expect(find.text('雨夜散步听的温柔民谣'), findsOneWidget);
      expect(
        find.byKey(const ValueKey('semantic-lyric-song-night-1')),
        findsOneWidget,
      );
      expect(find.textContaining('细雨打湿了窗前的霓虹'), findsOneWidget);

      // Selecting a second tag reveals the 全部匹配 / 任一匹配 toggle.
      await tester.tap(find.byKey(const ValueKey('tag-facet-chip-Lo-Fi')));
      await tester.pumpAndSettle();
      expect(find.byKey(const Key('tag-filter-match-mode')), findsOneWidget);
      expect(find.text('全部匹配'), findsOneWidget);
      expect(api.semanticSearchCalls.last['tags'], ['深夜', 'Lo-Fi']);
      expect(api.semanticSearchCalls.last['match_any_tag'], isNull);

      await tester.tap(find.byKey(const Key('tag-filter-match-mode')));
      await tester.pumpAndSettle();
      expect(find.text('任一匹配'), findsOneWidget);
      expect(api.semanticSearchCalls.last['match_any_tag'], isTrue);

      // Instrumental and energy facets pass through to search.semantic.
      await tester.tap(find.byKey(const Key('tag-filter-instrumental-true')));
      await tester.pumpAndSettle();
      expect(api.semanticSearchCalls.last['instrumental'], isTrue);

      await tester.tap(find.byKey(const ValueKey('tag-filter-energy-low')));
      await tester.pumpAndSettle();
      expect(api.semanticSearchCalls.last['energy'], 'low');

      // Clearing filters resets back to idle state.
      await tester.tap(find.byKey(const Key('tag-filter-clear')));
      await tester.pumpAndSettle();
      expect(find.byKey(const Key('tag-filter-idle')), findsOneWidget);
      expect(find.byKey(const Key('tag-filter-clear')), findsNothing);
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets(
    'TagFilterBody handles untagged library and zero-hit empty state with reset',
    (tester) async {
      final api = _TagsFeatureApi(
        facetsResponse: _emptyFacetsJson(),
        onSearch: (_) => const {
          'offset': 0,
          'limit': 50,
          'total': 0,
          'items': <Object>[],
        },
      );
      addTearDown(api.closeControllers);

      await tester.pumpWidget(
        ProviderScope(
          overrides: [coreApiProvider.overrideWithValue(api)],
          child: MaterialApp(
            theme: buildZeroTheme(),
            home: const Scaffold(body: TagFilterBody()),
          ),
        ),
      );
      await tester.pumpAndSettle();

      expect(find.text('暂无 AI 语义标签'), findsOneWidget);

      await tester.enterText(
        find.byKey(const Key('tag-filter-search-field')),
        '不存在的歌',
      );
      await tester.testTextInput.receiveAction(TextInputAction.search);
      await tester.pumpAndSettle();

      expect(api.semanticSearchCalls, hasLength(1));
      expect(api.semanticSearchCalls.last['query'], '不存在的歌');
      expect(find.byKey(const Key('tag-filter-empty')), findsOneWidget);
      expect(find.text('没有匹配的歌曲'), findsOneWidget);

      await tester.tap(find.byKey(const Key('tag-filter-empty-reset')));
      await tester.pumpAndSettle();
      expect(find.byKey(const Key('tag-filter-idle')), findsOneWidget);
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets(
    'TrackTagsSheet renders tags, summary, badges, empty state, and invokes onSelectTag',
    (tester) async {
      final taggedSong = sampleSong(
        id: 'song-tagged',
        title: '夜行散步',
        artist: '民谣歌手',
      );
      final untaggedSong = sampleSong(id: 'song-plain', title: '无标签曲');
      final api = _TagsFeatureApi(
        trackTagsById: {'song-tagged': _taggedTrackJson('song-tagged')},
      );
      addTearDown(api.closeControllers);

      final picked = <String>[];
      await tester.pumpWidget(
        ProviderScope(
          overrides: [coreApiProvider.overrideWithValue(api)],
          child: MaterialApp(
            theme: buildZeroTheme(),
            home: Scaffold(
              body: TrackTagsSheet(song: taggedSong, onSelectTag: picked.add),
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();

      expect(find.byKey(const Key('track-tags-instrumental')), findsOneWidget);
      expect(find.text('人声'), findsOneWidget);
      expect(find.byKey(const Key('track-tags-energy')), findsOneWidget);
      expect(find.text('低能量'), findsOneWidget);
      expect(find.byKey(const Key('track-tags-updated-at')), findsOneWidget);
      expect(find.byKey(const Key('track-tags-summary')), findsOneWidget);
      expect(find.text('雨夜散步听的温柔民谣，适合深夜放空。'), findsOneWidget);

      await tester.tap(find.byKey(const ValueKey('track-tag-chip-民谣')));
      await tester.pumpAndSettle();
      expect(picked, ['民谣']);

      // Untagged song renders graceful empty state.
      await tester.pumpWidget(
        ProviderScope(
          overrides: [coreApiProvider.overrideWithValue(api)],
          child: MaterialApp(
            theme: buildZeroTheme(),
            home: Scaffold(body: TrackTagsSheet(song: untaggedSong)),
          ),
        ),
      );
      await tester.pumpAndSettle();
      expect(find.byKey(const Key('track-tags-empty')), findsOneWidget);
      expect(find.text('暂无 AI 语义标签'), findsOneWidget);
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets(
    'songActionsFor includes AI tags, Library entry opens TagFilterBody, and NowPlayingCoverStage shows tags strip only when tagged',
    (tester) async {
      final taggedSong = sampleSong(
        id: 'song-playing-tagged',
        title: '正在播的标注曲',
        artist: '雨夜乐队',
      );
      expect(
        songActionsFor(taggedSong).any(
          (a) => a.id == 'tags' && a.label == 'AI 标签与摘要',
        ),
        isTrue,
      );

      final api = _TagsFeatureApi(
        trackTagsById: {
          'song-playing-tagged': _taggedTrackJson('song-playing-tagged'),
        },
      )
        ..libraryPlaylists = [samplePlaylist(id: 'pl-1', title: '深夜歌单', count: 6)]
        ..view = playerView(
          current: taggedSong,
          queue: [taggedSong],
          durationMs: taggedSong.durationMs,
        );
      addTearDown(api.closeControllers);

      await pumpApp(tester, api: api, size: const Size(430, 900));

      // MobileLibraryPage shows AI tag filter entry with tagged count.
      expect(find.byKey(const Key('library-tags-entry')), findsOneWidget);
      expect(find.text('AI 标签筛选'), findsOneWidget);
      expect(find.text('已标注 6 首'), findsOneWidget);

      await tester.tap(find.byKey(const Key('library-tags-entry')));
      await tester.pumpAndSettle();
      expect(find.byType(TagFilterBody), findsOneWidget);

      // Navigate back and open Full Player.
      await tester.binding.handlePopRoute();
      await tester.pumpAndSettle();
      await tester.tap(find.byKey(const Key('open-player')));
      await tester.pumpAndSettle();

      // Tagged track displays subtle single-line tags strip.
      expect(find.byKey(const Key('now-playing-tags-strip')), findsOneWidget);
      expect(find.text('深夜 · 民谣 · 舒缓'), findsOneWidget);

      // Tapping strip opens TrackTagsSheet; tapping a tag navigates to TagFilterBody.
      await tester.tap(find.byKey(const Key('now-playing-tags-strip')));
      await tester.pumpAndSettle();
      expect(find.byKey(const Key('track-tags-sheet')), findsOneWidget);

      await tester.tap(find.byKey(const ValueKey('track-tag-chip-深夜')));
      await tester.pumpAndSettle();
      expect(find.byType(TagFilterBody), findsOneWidget);
      expect(api.semanticSearchCalls.last['tags'], ['深夜']);

      // Switching to an untagged song hides the strip completely.
      await tester.binding.handlePopRoute();
      await tester.pumpAndSettle();
      final untagged = sampleSong(id: 'song-untagged', title: '未标注曲目');
      api.emit(
        playerView(
          current: untagged,
          queue: [untagged],
          durationMs: untagged.durationMs,
        ),
      );
      await tester.pumpAndSettle();
      expect(find.byKey(const Key('now-playing-tags-strip')), findsNothing);
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets(
    'SearchBox local mode uses search.semantic and shows AI summary & tag filter shortcut',
    (tester) async {
      final api = _TagsFeatureApi();
      addTearDown(api.closeControllers);

      await pumpApp(tester, api: api, size: const Size(430, 900));

      await tester.tap(
        find.descendant(
          of: find.byType(NavigationBar),
          matching: find.text('发现'),
        ),
      );
      await tester.pumpAndSettle();

      await tester.tap(find.byKey(const Key('search-field')));
      await tester.pumpAndSettle();

      final localChip = find.widgetWithText(ChoiceChip, '本机曲库');
      await tester.ensureVisible(localChip);
      await tester.pumpAndSettle();
      await tester.tap(localChip);
      await tester.pumpAndSettle();
      expect(find.byKey(const Key('search-local-tag-filter')), findsOneWidget);

      await tester.enterText(find.byKey(const Key('search-field')), '雨夜');
      await tester.testTextInput.receiveAction(TextInputAction.search);
      await tester.pumpAndSettle();

      expect(api.semanticSearchCalls, hasLength(1));
      expect(api.semanticSearchCalls.last['query'], '雨夜');
      expect(find.text('深夜雨声'), findsOneWidget);
      expect(find.text('雨夜散步听的温柔民谣'), findsOneWidget);
      expect(tester.takeException(), isNull);
    },
  );
}
