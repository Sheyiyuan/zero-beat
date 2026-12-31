import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:zero_beat_core/zero_beat_core.dart';
import 'package:zero_beat_gui/app/providers.dart';
import 'package:zero_beat_gui/app/semantics_ids.dart';
import 'package:zero_beat_gui/app/theme.dart';
import 'package:zero_beat_gui/features/content_pages.dart';
import 'package:zero_beat_gui/features/song_actions.dart';
import 'package:zero_beat_gui/features/track_feedback.dart';
import 'package:zero_beat_gui/shared/playback.dart';
import 'package:zero_beat_gui/shared/player_bar.dart';
import 'package:zero_beat_gui/shared/sources.dart';
import 'package:zero_beat_rpc/zero_beat_rpc.dart';

import 'support/feature_api.dart';
import 'support/samples.dart';

class _FeedbackFeatureApi extends FeatureApi {
  _FeedbackFeatureApi({
    Map<String, bool>? initialLiked,
    List<BrowseEntry>? fmEntries,
  }) : _liked = Map<String, bool>.of(initialLiked ?? const {}),
       _fmEntries = fmEntries ?? const [];

  final Map<String, bool> _liked;
  bool failLike = false;
  final List<BrowseEntry> _fmEntries;

  final List<Map<String, Object?>> likeStatusCalls = [];
  final List<Map<String, Object?>> likeCalls = [];
  final List<Map<String, Object?>> trashCalls = [];

  @override
  Future<Map<String, Object?>> featureCall(
    String method,
    Map<String, Object?> params,
  ) async {
    switch (method) {
      case RpcMethod.playerLikeStatus:
        likeStatusCalls.add(Map<String, Object?>.from(params));
        final songMap = params['song'] as Map<String, Object?>?;
        final id =
            songMap?['id']?.toString() ?? params['song_id']?.toString() ?? '';
        return {
          'song_id': id,
          'liked': _liked[id] == true,
          'supported': true,
        };
      case RpcMethod.playerLike:
        likeCalls.add(Map<String, Object?>.from(params));
        if (failLike) {
          throw RpcException(RpcCode.internal, '红心接口繁忙');
        }
        final songMap = params['song'] as Map<String, Object?>?;
        final id =
            songMap?['id']?.toString() ?? params['song_id']?.toString() ?? '';
        final like = params['like'] != false;
        _liked[id] = like;
        return {'song_id': id, 'liked': like};
      case RpcMethod.playerFmTrash:
        trashCalls.add(Map<String, Object?>.from(params));
        final songMap = params['song'] as Map<String, Object?>?;
        final id =
            songMap?['id']?.toString() ?? params['song_id']?.toString() ?? '';
        final skip = params['skip'] != false;
        return {
          'song_id': id,
          'trashed': true,
          'skipped': skip,
          'started': skip,
          'request_id': skip ? 9 : 0,
          'fm_source': 'netease',
        };
      case RpcMethod.tagsGet:
        final id = params['song_id']?.toString() ?? '';
        return {
          'song_id': id,
          'found': false,
          'tags': const <String>[],
          'summary': '',
          'instrumental': null,
          'energy': '',
          'updated_at': '',
        };
      case 'lyrics.get':
        return {
          'lines': const <Object>[],
          'offset_ms': 0,
          'source': '',
          'disabled': false,
        };
      case 'player.clip.get':
        return {'start_ms': 0, 'end_ms': 0};
      case 'browse.page':
        return BrowsePage(
          title: '私人漫游',
          description: '个性化推荐',
          cover: '',
          entries: _fmEntries,
          page: 1,
          hasMore: false,
          importable: false,
          notice: '',
        ).toJson();
      default:
        return super.featureCall(method, params);
    }
  }
}

Widget _wrapNowPlaying(_FeedbackFeatureApi api) => ProviderScope(
  overrides: [coreApiProvider.overrideWithValue(api)],
  child: MaterialApp(
    theme: buildZeroTheme(),
    home: SourceScope(
      sources: api.sources,
      child: const Scaffold(body: NowPlayingBody()),
    ),
  ),
);

void main() {
  test(
    'supportsTrackLike and songActionsFor include like only for NetEase songs',
    () {
      final neSong = sampleSong(
        id: 'netease:1001:1',
        remoteId: '1001',
        source: SourceID.valueNetease,
      );
      final neProgram = sampleSong(
        id: 'netease:program:2001:1',
        remoteId: 'program:2001',
        source: SourceID.valueNetease,
      );
      final biliSong = sampleSong(
        id: 'bilibili:BV1xx:1',
        remoteId: 'BV1xx',
        source: SourceID.valueBilibili,
      );
      final localSong = sampleSong(
        id: 'local:file.mp3:1',
        remoteId: '/music/file.mp3',
        source: SourceID.valueLocal,
      );

      final sources = sampleSources();
      expect(supportsTrackLike(neSong, sources.first, samplePolicy()), isTrue);
      expect(
        supportsTrackLike(
          neProgram,
          sources.first,
          samplePolicy(episode: true),
        ),
        isFalse,
      );
      expect(
        supportsTrackLike(biliSong, sources.last, samplePolicy()),
        isFalse,
      );
      expect(supportsTrackLike(localSong, null, null), isFalse);

      expect(
        songActionsFor(
          neSong,
          source: sources.first,
          policy: samplePolicy(),
        ).any((a) => a.id == 'like' && a.label == '红心喜欢'),
        isTrue,
      );
      expect(
        songActionsFor(
          neProgram,
          source: sources.first,
          policy: samplePolicy(episode: true),
        ).any((a) => a.id == 'like'),
        isFalse,
      );
      expect(
        songActionsFor(
          biliSong,
          source: sources.last,
          policy: samplePolicy(),
        ).any((a) => a.id == 'like'),
        isFalse,
      );
      expect(
        songActionsFor(
          localSong,
          source: null,
          policy: null,
        ).any((a) => a.id == 'like'),
        isFalse,
      );
    },
  );

  testWidgets(
    'NowPlayingCoverStage shows Heart for NetEase only, toggles liked state, rolls back on error, and swaps transport slot in FM mode',
    (tester) async {
      tester.view.physicalSize = const Size(430, 900);
      tester.view.devicePixelRatio = 1.0;
      addTearDown(tester.view.reset);

      final neSong = sampleSong(
        id: 'netease:1001:1',
        remoteId: '1001',
        title: '漫游单曲',
        artist: '网易歌手',
        source: SourceID.valueNetease,
      );
      final biliSong = sampleSong(
        id: 'bilibili:BV1test:1',
        remoteId: 'BV1test',
        title: 'B站曲目',
        artist: 'UP主',
        source: SourceID.valueBilibili,
      );
      final podcastSong = sampleSong(
        id: 'netease:program:9001:1',
        remoteId: 'program:9001',
        title: '深夜播客',
        artist: '播客主播',
        source: SourceID.valueNetease,
      );

      final api = _FeedbackFeatureApi()
        ..view = playerView(
          current: neSong,
          queue: [neSong],
          durationMs: neSong.durationMs,
        );
      addTearDown(api.closeControllers);

      await tester.pumpWidget(_wrapNowPlaying(api));
      await tester.pumpAndSettle();

      // Normal mode: source label shown, PlaybackModeButton shown, Heart shown.
      expect(find.text('私人漫游 FM'), findsNothing);
      expect(find.text('网易云'), findsWidgets);
      expect(find.byKey(const Key('playback-mode')), findsOneWidget);
      expect(find.byKey(const Key('now-playing-fm-trash')), findsNothing);
      expect(find.byKey(const Key('now-playing-like')), findsOneWidget);
      expect(find.byTooltip('红心喜欢'), findsOneWidget);

      final likeSemantics = tester.widget<Semantics>(
        find.byWidgetPredicate(
          (w) => w is Semantics && w.properties.identifier == SemanticsIds.playerLike,
        ),
      );
      expect(likeSemantics.properties.toggled, isFalse);

      // Tap Heart -> likes track.
      await tester.tap(find.byKey(const Key('now-playing-like')));
      await tester.pumpAndSettle();
      expect(api.likeCalls, hasLength(1));
      expect(api.likeCalls.last['like'], isTrue);
      expect(find.text('已红心喜欢'), findsOneWidget);

      final likedSemantics = tester.widget<Semantics>(
        find.byWidgetPredicate(
          (w) => w is Semantics && w.properties.identifier == SemanticsIds.playerLike,
        ),
      );
      expect(likedSemantics.properties.toggled, isTrue);

      // Tap Heart while failing -> rolls back to liked=true and displays error.
      api.failLike = true;
      await tester.tap(find.byKey(const Key('now-playing-like')));
      await tester.pumpAndSettle();
      expect(api.likeCalls, hasLength(2));
      expect(api.likeCalls.last['like'], isFalse);
      expect(find.text('红心接口繁忙'), findsOneWidget);
      final rolledBackSemantics = tester.widget<Semantics>(
        find.byWidgetPredicate(
          (w) => w is Semantics && w.properties.identifier == SemanticsIds.playerLike,
        ),
      );
      expect(rolledBackSemantics.properties.toggled, isTrue);

      // Tap Heart again when healthy -> unlikes track.
      api.failLike = false;
      await tester.tap(find.byKey(const Key('now-playing-like')));
      await tester.pumpAndSettle();
      expect(api.likeCalls, hasLength(3));
      expect(api.likeCalls.last['like'], isFalse);
      expect(find.text('已取消红心'), findsOneWidget);

      // Switch to Bilibili -> Heart button is hidden.
      api.emit(
        playerView(
          current: biliSong,
          queue: [biliSong],
          durationMs: biliSong.durationMs,
        ),
      );
      await tester.pumpAndSettle();
      expect(find.byKey(const Key('now-playing-like')), findsNothing);

      // Switch to NetEase podcast -> Heart button is hidden.
      api.emit(
        playerView(
          current: podcastSong,
          queue: [podcastSong],
          durationMs: podcastSong.durationMs,
        ),
      );
      await tester.pumpAndSettle();
      expect(find.byKey(const Key('now-playing-like')), findsNothing);

      // Switch to Personal FM mode -> context label shows 私人漫游 FM and
      // leftmost transport slot becomes Dislike & Skip button.
      api.emit(
        playerView(
          current: neSong,
          queue: [neSong],
          durationMs: neSong.durationMs,
          fmSource: 'netease',
        ),
      );
      await tester.pumpAndSettle();

      expect(find.text('私人漫游 FM'), findsOneWidget);
      expect(find.byKey(const Key('playback-mode')), findsNothing);
      expect(find.byKey(const Key('now-playing-fm-trash')), findsOneWidget);
      expect(
        find.byWidgetPredicate(
          (w) =>
              w is Semantics &&
              w.properties.identifier == SemanticsIds.playerFmTrash,
        ),
        findsOneWidget,
      );

      // Tapping Dislike & Skip invokes player.fm_trash with skip: true.
      await tester.tap(find.byKey(const Key('now-playing-fm-trash')));
      await tester.pumpAndSettle();
      expect(api.trashCalls, hasLength(1));
      expect(api.trashCalls.last['skip'], isTrue);
      expect((api.trashCalls.last['song'] as Map)['id'], 'netease:1001:1');
      expect(find.text('已移出私人漫游并跳过'), findsOneWidget);

      // Open current-playing overflow menu in FM mode -> exposes like & fm_trash.
      await tester.tap(find.byTooltip('歌曲操作'));
      await tester.pumpAndSettle();
      expect(find.byKey(const ValueKey('song-menu-like')), findsOneWidget);
      expect(find.byKey(const ValueKey('song-menu-fm_trash')), findsOneWidget);
      expect(find.text('不喜欢并跳过（私人漫游）'), findsOneWidget);
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets(
    'FM BrowseBody exposes dislike menu entry calling player.fm_trash with skip=false for non-playing track',
    (tester) async {
      final fmTrack = Track(
        id: 'netease:777:1',
        source: SourceID.valueNetease,
        externalId: '777',
        page: 1,
        partCount: 0,
        cid: BigInt.zero,
        title: 'FM 预览曲',
        artist: '预览歌手',
        album: '预览专辑',
        durationMs: 180000,
        cover: '',
      );
      final api = _FeedbackFeatureApi(
        fmEntries: [
          BrowseEntry(
            title: fmTrack.title,
            subtitle: fmTrack.artist,
            cover: '',
            track: fmTrack,
          ),
        ],
      );
      addTearDown(api.closeControllers);

      await tester.pumpWidget(
        ProviderScope(
          overrides: [coreApiProvider.overrideWithValue(api)],
          child: MaterialApp(
            theme: buildZeroTheme(),
            home: Scaffold(
              body: BrowseBody(
                ref: BrowseRef(
                  source: SourceID.valueNetease,
                  kind: BrowseKind.valueFm,
                  id: '',
                ),
              ),
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();

      expect(find.text('FM 预览曲'), findsOneWidget);
      await tester.tap(find.byTooltip('歌曲操作'));
      await tester.pumpAndSettle();

      expect(find.byKey(const ValueKey('song-menu-fm_trash')), findsOneWidget);
      expect(find.text('不喜欢（移出私人漫游）'), findsOneWidget);

      await tester.ensureVisible(
        find.byKey(const ValueKey('song-menu-fm_trash')),
      );
      await tester.pumpAndSettle();
      await tester.tap(find.byKey(const ValueKey('song-menu-fm_trash')));
      await tester.pumpAndSettle();

      expect(api.trashCalls, hasLength(1));
      expect(api.trashCalls.last['skip'], isFalse);
      expect((api.trashCalls.last['song'] as Map)['id'], 'netease:777:1');
      expect(find.text('已标记不喜欢'), findsOneWidget);
      expect(find.text('FM 预览曲'), findsNothing);
      expect(tester.takeException(), isNull);
    },
  );
}
