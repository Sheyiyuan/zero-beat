import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:zero_beat_core/zero_beat_core.dart';
import 'package:zero_beat_rpc/zero_beat_rpc.dart';

import 'package:zero_beat_gui/app/providers.dart';
import 'package:zero_beat_gui/app/semantics_ids.dart';
import 'package:zero_beat_gui/app/theme.dart';
import 'package:zero_beat_gui/features/content_pages.dart';
import 'package:zero_beat_gui/features/library_actions.dart';
import 'package:zero_beat_gui/features/song_actions.dart';
import 'package:zero_beat_gui/shared/cover_art.dart';

import 'accessibility_agent_test.dart'
    show findSingleSemanticsNodeById;
import 'support/feature_api.dart';
import 'support/pump_app.dart';
import 'support/samples.dart';

Track _sampleTrack({
  required String id,
  required String title,
  String artist = '测试歌手',
  SourceID source = SourceID.valueNetease,
  String? externalId,
}) => Track(
  id: id,
  source: source,
  externalId: externalId ?? id,
  page: 1,
  cid: BigInt.zero,
  partCount: 0,
  title: title,
  artist: artist,
  album: '',
  durationMs: 180000,
  cover: '',
);

class _DiscoverBrowseApi extends FeatureApi {
  _DiscoverBrowseApi({
    this.roots = const <BrowseEntry>[],
    Map<String, BrowsePage>? pages,
    Map<String, TypedSearchPage>? typedResults,
  }) : pages = pages ?? <String, BrowsePage>{},
       typedResults = typedResults ?? <String, TypedSearchPage>{};

  List<BrowseEntry> roots;
  final Map<String, BrowsePage> pages;
  final Map<String, TypedSearchPage> typedResults;

  final List<(String, Map<String, Object?>)> recordedCalls = [];
  final List<({String? songId, List<Song>? queue})> playedRequests = [];

  @override
  Future<Accepted> play({
    String songId = '',
    Song? song,
    List<Song>? queue,
    int queueIndex = -1,
    int startAtMs = 0,
  }) async {
    playedRequests.add((songId: song?.id ?? songId, queue: queue));
    return super.play(
      songId: songId,
      song: song,
      queue: queue,
      queueIndex: queueIndex,
      startAtMs: startAtMs,
    );
  }

  @override
  Future<Map<String, Object?>> featureCall(
    String method,
    Map<String, Object?> params,
  ) async {
    recordedCalls.add((method, params));
    switch (method) {
      case 'browse.roots':
        return ProfileList(entries: roots).toJson();
      case 'browse.page':
        final rawRef = Map<String, Object?>.from(
          params['browse_ref'] as Map,
        );
        final ref = BrowseRef.fromJson(rawRef);
        final key = '${ref.source.value}:${ref.kind.value}:${ref.id}';
        final page =
            pages[key] ??
            pages['${ref.source.value}:${ref.kind.value}'] ??
            BrowsePage(
              title: '默认页',
              description: '',
              cover: '',
              notice: '',
              entries: const [],
              page: 1,
              hasMore: false,
              importable: false,
            );
        return page.toJson();
      case 'search.typed':
        final kind = params['kind']?.toString() ?? '';
        final page =
            typedResults[kind] ??
            TypedSearchPage(entries: const [], hasMore: false, warning: '');
        return page.toJson();
      case 'library.import_browse':
        final rawRef = Map<String, Object?>.from(
          params['browse_ref'] as Map,
        );
        final ref = BrowseRef.fromJson(rawRef);
        final title = (params['title']?.toString() ?? '').isEmpty
            ? ref.kind.value
            : params['title'].toString();
        final remoteId = switch (ref.kind.value) {
          'daily' => 'daily',
          'playlist' => ref.id,
          _ =>
            ref.id.isEmpty
                ? 'browse:${ref.kind.value}'
                : 'browse:${ref.kind.value}:${ref.id}',
        };
        final imported = Playlist(
          id: 'pl-imported-$remoteId',
          source: ref.source,
          title: title,
          kind: PlaylistKind.valueRemote,
          remoteId: remoteId,
          count: 2,
          frozen: false,
          syncExcluded: false,
          rootPath: '',
          scanStatus: '',
          hasScanError: false,
        );
        libraryPlaylists = [...libraryPlaylists, imported];
        return imported.toJson();
      case 'player.fm':
        return {};
      case 'library.batch.start':
        return Work(
          id: 'job-1',
          action: 'batch.add',
          state: 'completed',
          message: '',
        ).toJson();
      case 'tasks.batch_result':
        return {
          'task': Work(
            id: 'job-1',
            action: 'batch.add',
            state: 'completed',
            message: '',
          ).toJson(),
          'result': BatchResult(
            succeeded: ['ok'],
            skipped: [],
            failed: [],
          ).toJson(),
        };
      default:
        return super.featureCall(method, params);
    }
  }
}

void main() {
  testWidgets(
    'DiscoverPage renders grouped NetEase and Bilibili roots without Beta badge',
    (tester) async {
      final semantics = tester.ensureSemantics();
      try {
        final api = _DiscoverBrowseApi(
          roots: [
            BrowseEntry(
              title: '每日推荐',
              subtitle: '根据你的听歌口味生成',
              cover: '',
              ref: BrowseRef(
                source: SourceID.valueNetease,
                kind: BrowseKind.valueDaily,
                id: '',
              ),
            ),
            BrowseEntry(
              title: '播客与电台',
              subtitle: '发现精选播客频道',
              cover: '',
              ref: BrowseRef(
                source: SourceID.valueNetease,
                kind: BrowseKind.valueRadios,
                id: '',
              ),
            ),
            BrowseEntry(
              title: '全站排行榜',
              subtitle: '哔哩哔哩热门榜单',
              cover: '',
              ref: BrowseRef(
                source: SourceID.valueBilibili,
                kind: BrowseKind.valueRanking,
                id: '',
              ),
            ),
          ],
        );
        addTearDown(api.closeControllers);

        await pumpApp(tester, api: api, size: const Size(430, 960));

        await tester.tap(
          find.descendant(
            of: find.byType(NavigationBar),
            matching: find.text('发现'),
          ),
        );
        await tester.pumpAndSettle();

        expect(find.text('Beta'), findsNothing);
        expect(find.text('网易云'), findsOneWidget);
        expect(find.text('哔哩哔哩'), findsWidgets);
        expect(find.text('每日推荐'), findsOneWidget);
        expect(find.text('播客与电台'), findsOneWidget);
        expect(find.text('全站排行榜'), findsOneWidget);

        findSingleSemanticsNodeById(tester, SemanticsIds.discoverRadio);
        findSingleSemanticsNodeById(
          tester,
          SemanticsIds.discoverRoot('netease.daily'),
        );
        findSingleSemanticsNodeById(
          tester,
          SemanticsIds.discoverRoot('bilibili.ranking'),
        );
        expect(tester.takeException(), isNull);
      } finally {
        semantics.dispose();
      }
    },
  );

  testWidgets(
    'SearchBox switches to 播客 and 声音, calls search.typed, and opens podcast page',
    (tester) async {
      final radioRef = BrowseRef(
        source: SourceID.valueNetease,
        kind: BrowseKind.valueRadio,
        id: 'radio-42',
      );
      final programTrack = _sampleTrack(
        id: 'prog-1',
        externalId: 'program:9001',
        title: '第 1 期：声音电台',
        artist: '深夜播客',
      );
      final api = _DiscoverBrowseApi(
        typedResults: {
          'radio': TypedSearchPage(
            entries: [
              BrowseEntry(
                title: '半拍夜话',
                subtitle: '每周更新的音乐播客',
                cover: '',
                ref: radioRef,
              ),
            ],
            hasMore: false,
            warning: '',
          ),
          'program': TypedSearchPage(
            entries: [
              BrowseEntry(
                title: programTrack.title,
                subtitle: programTrack.artist,
                cover: '',
                track: programTrack,
              ),
            ],
            hasMore: false,
            warning: '',
          ),
        },
        pages: {
          'netease:radio:radio-42': BrowsePage(
            title: '半拍夜话',
            description: '每周更新的音乐播客',
            cover: '',
            notice: '',
            entries: [
              BrowseEntry(
                title: programTrack.title,
                subtitle: programTrack.artist,
                cover: '',
                track: programTrack,
              ),
            ],
            page: 1,
            hasMore: false,
            importable: true,
          ),
        },
      );
      addTearDown(api.closeControllers);

      await pumpApp(tester, api: api, size: const Size(430, 960));

      await tester.tap(
        find.descendant(
          of: find.byType(NavigationBar),
          matching: find.text('发现'),
        ),
      );
      await tester.pumpAndSettle();

      // Search filters stay collapsed until the user taps into the search bar.
      expect(find.text('播客'), findsNothing);
      expect(find.text('声音'), findsNothing);
      expect(find.byKey(const Key('search-cancel')), findsNothing);

      await tester.enterText(find.byKey(const Key('search-field')), '夜话');
      await tester.pumpAndSettle();

      expect(find.byKey(const Key('search-cancel')), findsOneWidget);
      await tester.tap(find.text('播客'));
      await tester.pumpAndSettle();

      final radioCall = api.recordedCalls.lastWhere(
        (c) => c.$1 == 'search.typed',
      );
      expect(radioCall.$2['kind'], 'radio');
      expect(radioCall.$2['query'], '夜话');
      expect(radioCall.$2['source'], '');
      expect(find.text('半拍夜话'), findsOneWidget);

      await tester.tap(find.text('声音'));
      await tester.pumpAndSettle();

      final programCall = api.recordedCalls.lastWhere(
        (c) => c.$1 == 'search.typed',
      );
      expect(programCall.$2['kind'], 'program');
      expect(find.text('第 1 期：声音电台'), findsOneWidget);

      // Switch back to podcast results and open the radio page.
      await tester.tap(find.text('播客'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('半拍夜话'));
      await tester.pumpAndSettle();

      expect(find.text('每周更新的音乐播客'), findsOneWidget);
      expect(find.text('加入曲库'), findsOneWidget);
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets(
    'BrowseBody renders cover, plays all as queue, imports to library, and starts FM',
    (tester) async {
      final t1 = _sampleTrack(id: 'trk-1', title: '曲目一', artist: '歌手甲');
      final t2 = _sampleTrack(id: 'trk-2', title: '曲目二', artist: '歌手乙');
      final dailyRef = BrowseRef(
        source: SourceID.valueNetease,
        kind: BrowseKind.valueDaily,
        id: '',
      );
      final fmRef = BrowseRef(
        source: SourceID.valueNetease,
        kind: BrowseKind.valueFm,
        id: '',
      );
      final api = _DiscoverBrowseApi(
        pages: {
          'netease:daily': BrowsePage(
            title: '每日推荐',
            description: '今日精选 2 首',
            cover: 'local-cover-placeholder',
            notice: '',
            entries: [
              BrowseEntry(
                title: t1.title,
                subtitle: t1.artist,
                cover: '',
                track: t1,
              ),
              BrowseEntry(
                title: t2.title,
                subtitle: t2.artist,
                cover: '',
                track: t2,
              ),
            ],
            page: 1,
            hasMore: false,
            importable: true,
          ),
          'netease:fm': BrowsePage(
            title: '私人漫游',
            description: '持续为你推荐相似口味歌曲',
            cover: '',
            notice: '',
            entries: [
              BrowseEntry(
                title: t1.title,
                subtitle: t1.artist,
                cover: '',
                track: t1,
              ),
            ],
            page: 1,
            hasMore: false,
            importable: false,
          ),
        },
      );
      addTearDown(api.closeControllers);

      await tester.pumpWidget(
        ProviderScope(
          overrides: [coreApiProvider.overrideWithValue(api)],
          child: MaterialApp(
            theme: buildZeroTheme(),
            home: Scaffold(body: BrowseBody(ref: dailyRef)),
          ),
        ),
      );
      await tester.pumpAndSettle();

      expect(
        find.byWidgetPredicate(
          (w) => w is CoverArt && w.cover == 'local-cover-placeholder',
        ),
        findsOneWidget,
      );
      expect(find.text('每日推荐'), findsOneWidget);
      expect(find.text('播放全部'), findsOneWidget);
      expect(find.text('加入曲库'), findsOneWidget);

      await tester.tap(find.text('播放全部'));
      await tester.pumpAndSettle();
      expect(api.playedRequests, hasLength(1));
      expect(api.playedRequests.single.songId, 'trk-1');
      expect(
        api.playedRequests.single.queue?.map((s) => s.id).toList(),
        ['trk-1', 'trk-2'],
      );

      await tester.tap(find.text('加入曲库'));
      await tester.pumpAndSettle();
      expect(
        api.recordedCalls.where((c) => c.$1 == 'library.import_browse'),
        hasLength(1),
      );
      expect(find.text('已在曲库'), findsOneWidget);
      expect(find.text('加入曲库'), findsNothing);

      // Now verify BrowseKind.valueFm triggers player.fm.
      await tester.pumpWidget(
        ProviderScope(
          overrides: [coreApiProvider.overrideWithValue(api)],
          child: MaterialApp(
            theme: buildZeroTheme(),
            home: Scaffold(body: BrowseBody(ref: fmRef)),
          ),
        ),
      );
      await tester.pumpAndSettle();

      expect(find.text('开启私人漫游'), findsOneWidget);
      expect(find.text('换一批'), findsOneWidget);

      await tester.tap(find.text('开启私人漫游'));
      await tester.pumpAndSettle();

      final fmCall = api.recordedCalls.lastWhere((c) => c.$1 == 'player.fm');
      expect(fmCall.$2['source'], 'netease');
      expect(find.text('已开启私人漫游'), findsOneWidget);
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets(
    'addSongs filters out read-only remote playlists and NetEase cloud target for program tracks',
    (tester) async {
      final api = _DiscoverBrowseApi()
        ..libraryPlaylists = [
          samplePlaylist(id: 'local-1', title: '我的本地歌单'),
          Playlist(
            id: 'ro-daily',
            source: SourceID.valueNetease,
            title: '每日推荐',
            kind: PlaylistKind.valueRemote,
            remoteId: 'daily',
            count: 30,
            frozen: false,
            syncExcluded: false,
            rootPath: '',
            scanStatus: '',
            hasScanError: false,
          ),
          Playlist(
            id: 'ro-browse',
            source: SourceID.valueBilibili,
            title: '全站排行榜',
            kind: PlaylistKind.valueRemote,
            remoteId: 'browse:ranking',
            count: 50,
            frozen: false,
            syncExcluded: false,
            rootPath: '',
            scanStatus: '',
            hasScanError: false,
          ),
          Playlist(
            id: 'rw-remote',
            source: SourceID.valueNetease,
            title: '可写云端歌单',
            kind: PlaylistKind.valueRemote,
            remoteId: '123456',
            count: 10,
            frozen: false,
            syncExcluded: false,
            rootPath: '',
            scanStatus: '',
            hasScanError: false,
          ),
        ];
      addTearDown(api.closeControllers);

      final programSong = Song(
        id: 'netease-prog-1',
        source: SourceID.valueNetease,
        remoteId: 'program:555',
        page: 1,
        partCount: 0,
        cid: BigInt.zero,
        title: '播客单集',
        customTitle: '',
        artist: '主播甲',
        album: '',
        durationMs: 300000,
        cover: '',
      );

      final policy = samplePolicy(episode: true);
      expect(
        songActionsFor(
          programSong,
          source: api.sources.first,
          policy: policy,
        ).any((a) => a.id == 'related'),
        isFalse,
      );
      expect(
        isReadOnlyRemotePlaylist(api.libraryPlaylists[1], api.sources.first),
        isTrue,
      );
      expect(
        isReadOnlyRemotePlaylist(api.libraryPlaylists[2], api.sources.last),
        isTrue,
      );
      expect(
        isReadOnlyRemotePlaylist(api.libraryPlaylists[3], api.sources.first),
        isFalse,
      );

      await tester.pumpWidget(
        ProviderScope(
          overrides: [coreApiProvider.overrideWithValue(api)],
          child: MaterialApp(
            theme: buildZeroTheme(),
            home: Builder(
              builder: (context) => Scaffold(
                body: Center(
                  child: FilledButton(
                    onPressed: () => addSongs(context, api, [programSong]),
                    child: const Text('打开歌单选择'),
                  ),
                ),
              ),
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();

      await tester.tap(find.text('打开歌单选择'));
      await tester.pumpAndSettle();

      expect(find.text('我的本地歌单'), findsOneWidget);
      expect(find.text('可写云端歌单'), findsNothing);
      expect(find.text('每日推荐'), findsNothing);
      expect(find.text('全站排行榜'), findsNothing);
      expect(find.text('网易云歌单'), findsNothing);
      expect(find.text('哔哩哔哩收藏夹'), findsNothing);
      expect(tester.takeException(), isNull);
    },
  );
}
