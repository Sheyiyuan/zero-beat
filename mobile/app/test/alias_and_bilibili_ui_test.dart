import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:zero_beat_core/zero_beat_core.dart';
import 'package:zero_beat_gui/app/providers.dart';
import 'package:zero_beat_gui/app/theme.dart';
import 'package:zero_beat_gui/core/audio_focus.dart';
import 'package:zero_beat_gui/core/interruption_policy.dart';
import 'package:zero_beat_gui/features/content_pages.dart';
import 'package:zero_beat_gui/features/library_actions.dart';
import 'package:zero_beat_gui/features/song_actions.dart';
import 'package:zero_beat_gui/platform/android_audio.dart';
import 'package:zero_beat_gui/shared/playback.dart';
import 'package:zero_beat_gui/shared/search_box.dart';
import 'package:zero_beat_gui/shared/song_tile.dart';
import 'package:zero_beat_rpc/zero_beat_rpc.dart';

import 'support/fake_core.dart';
import 'support/feature_api.dart';
import 'support/pump_app.dart';
import 'support/samples.dart';

Track _track({
  required String id,
  required String title,
  String artist = '测试 UP 主',
  SourceID source = SourceID.valueBilibili,
  int partCount = 0,
  int page = 1,
}) => Track(
  id: id,
  source: source,
  externalId: id,
  page: page,
  cid: BigInt.zero,
  partCount: partCount,
  title: title,
  artist: artist,
  album: '',
  durationMs: 210000,
  cover: '',
);

class _AliasAndBiliApi extends FeatureApi {
  _AliasAndBiliApi({
    this.searchCandidates = const <Candidate>[],
    this.remoteList = const <RemotePlaylist>[],
    Map<String, BrowsePage>? browsePages,
    this.linkResponse,
  }) : browsePages = browsePages ?? <String, BrowsePage>{};

  List<Candidate> searchCandidates;
  List<RemotePlaylist> remoteList;
  final Map<String, BrowsePage> browsePages;
  LinkView? linkResponse;

  final List<(String, Map<String, Object?>)> recordedCalls = [];

  @override
  Future<SearchView> search({
    required String keyword,
    required int page,
    String source = '',
  }) async {
    searchCalls += 1;
    return SearchView(
      candidates: searchCandidates,
      pages: 1,
      hasWarning: false,
      warning: '',
    );
  }

  @override
  Future<LinkView> openLink(String text) async {
    return linkResponse ??
        LinkView(matched: false, kind: 'unknown', ref: null, song: null);
  }

  @override
  Future<Map<String, Object?>> featureCall(
    String method,
    Map<String, Object?> params,
  ) async {
    recordedCalls.add((method, params));
    switch (method) {
      case 'library.alias.set':
        return const <String, Object?>{};
      case 'library.remote':
        return {'playlists': remoteList.map((p) => p.toJson()).toList()};
      case 'browse.page':
        final rawRef = Map<String, Object?>.from(
          params['browse_ref'] as Map,
        );
        final ref = BrowseRef.fromJson(rawRef);
        final key = '${ref.source.value}:${ref.kind.value}:${ref.id}';
        final page =
            browsePages[key] ??
            browsePages['${ref.source.value}:${ref.kind.value}'] ??
            BrowsePage(
              title: '',
              description: '',
              cover: '',
              notice: '',
              entries: const [],
              page: 1,
              hasMore: false,
              importable: false,
            );
        return page.toJson();
      case 'library.batch':
        final songs = params['songs'] as List<Object?>? ?? const [];
        return BatchResult(
          succeeded: [
            for (final item in songs)
              ((item as Map?)?['id']?.toString() ?? 'ok'),
          ],
          skipped: const [],
          failed: const [],
        ).toJson();
      case 'browse.parse':
        throw StateError('browse.parse should not be called when browseRef is present');
      default:
        return super.featureCall(method, params);
    }
  }
}

void main() {
  test('songDisplayTitle prefers customTitle and falls back to title or 未命名', () {
    expect(
      songDisplayTitle(
        sampleSong(title: '【4K】原始标题', customTitle: '  稻香  '),
      ),
      '稻香',
    );
    expect(
      songDisplayTitle(sampleSong(title: '原始标题', customTitle: '   ')),
      '原始标题',
    );
    expect(
      songDisplayTitle(sampleSong(title: '', customTitle: '')),
      '未命名',
    );
  });

  test('browseKindLabel and isReadOnlyRemotePlaylist cover new Bilibili kinds', () {
    expect(browseKindLabel(BrowseKind.valueSeason), '合集');
    expect(browseKindLabel(BrowseKind.valueSeries), '系列');
    expect(browseKindLabel(BrowseKind.valueFavorite), '收藏夹');
    expect(browseKindLabel(BrowseKind.valueCollected), '订阅的收藏夹与合集');
    expect(browseKindLabel(BrowseKind.valueWatchLater), '稍后再看');
    expect(browseKindLabel(BrowseKind.valueVideoParts), '视频分 P');
    expect(browseKindLabel(BrowseKind.valueUserCollections), '合集与系列');

    Playlist remote(String remoteId) => Playlist(
      id: 'pl-$remoteId',
      source: SourceID.valueBilibili,
      title: remoteId,
      kind: PlaylistKind.valueRemote,
      remoteId: remoteId,
      count: 3,
      frozen: false,
      syncExcluded: false,
      rootPath: '',
      scanStatus: '',
      hasScanError: false,
    );
    final source = sampleSources().last;
    expect(isReadOnlyRemotePlaylist(remote('season:10:20'), source), isTrue);
    expect(isReadOnlyRemotePlaylist(remote('series:10:30'), source), isTrue);
    expect(isReadOnlyRemotePlaylist(remote('watchlater'), source), isTrue);
    expect(isReadOnlyRemotePlaylist(remote('99999'), source), isFalse);
  });

  testWidgets(
    'song action sheet displays original title alongside alias and updates/clears via library.alias.set',
    (tester) async {
      final api = _AliasAndBiliApi();
      addTearDown(api.closeControllers);

      final aliasedSong = sampleSong(
        id: 'bili:BV1alias:1',
        source: SourceID.valueBilibili,
        title: '【4K Hi-Res】周杰伦 晴天 现场版',
        customTitle: '晴天',
        artist: '音乐搬运工',
      );

      await tester.pumpWidget(
        ProviderScope(
          overrides: [coreApiProvider.overrideWithValue(api)],
          child: MaterialApp(
            theme: buildZeroTheme(),
            home: Scaffold(
              body: Consumer(
                builder: (context, ref, _) => Center(
                  child: Column(
                    mainAxisSize: MainAxisSize.min,
                    children: [
                      SongTile(song: aliasedSong),
                      FilledButton(
                        onPressed: () => showSongMenu(context, ref, aliasedSong),
                        child: const Text('打开歌曲菜单'),
                      ),
                    ],
                  ),
                ),
              ),
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();

      // SongTile renders customTitle instead of raw title.
      expect(find.text('晴天'), findsOneWidget);
      expect(find.text('【4K Hi-Res】周杰伦 晴天 现场版'), findsNothing);

      // Open song action sheet: displays alias as title and original title in subtitle.
      await tester.tap(find.text('打开歌曲菜单'));
      await tester.pumpAndSettle();

      expect(find.byKey(const Key('song-menu-original-title')), findsOneWidget);
      expect(find.text('原名：【4K Hi-Res】周杰伦 晴天 现场版'), findsOneWidget);
      expect(find.byKey(const ValueKey('song-menu-alias')), findsOneWidget);
      expect(find.text('修改歌名别名'), findsOneWidget);

      // Tap 修改歌名别名 and submit a new custom title.
      await tester.tap(find.byKey(const ValueKey('song-menu-alias')));
      await tester.pumpAndSettle();

      expect(find.byKey(const Key('song-alias-field')), findsOneWidget);
      expect(find.byKey(const Key('song-alias-restore')), findsOneWidget);
      await tester.enterText(
        find.byKey(const Key('song-alias-field')),
        '晴天（Live）',
      );
      await tester.tap(find.byKey(const Key('song-alias-save')));
      await tester.pumpAndSettle();

      final setCall = api.recordedCalls.lastWhere(
        (c) => c.$1 == 'library.alias.set',
      );
      expect(setCall.$2, {'id': 'bili:BV1alias:1', 'title': '晴天（Live）'});
      expect(find.text('已更新歌名别名'), findsOneWidget);

      // Open again and tap 恢复原名 to clear the alias with an empty string.
      await tester.tap(find.text('打开歌曲菜单'));
      await tester.pumpAndSettle();
      await tester.tap(find.byKey(const ValueKey('song-menu-alias')));
      await tester.pumpAndSettle();
      await tester.tap(find.byKey(const Key('song-alias-restore')));
      await tester.pumpAndSettle();

      final clearCall = api.recordedCalls.lastWhere(
        (c) => c.$1 == 'library.alias.set',
      );
      expect(clearCall.$2, {'id': 'bili:BV1alias:1', 'title': ''});
      expect(find.text('已恢复原歌名'), findsOneWidget);
      expect(tester.takeException(), isNull);
    },
  );

  test(
    'ZeroAudioHandler publishes song.customTitle on MediaItem.title and updates on alias change',
    () {
      final api = FakeCoreApi();
      final handler = ZeroAudioHandler(
        api,
        InterruptionPolicy(),
        AudioFocusCoordinator((_) async => true),
      );
      addTearDown(handler.shutdown);
      addTearDown(api.closeControllers);

      final withAlias = sampleSong(
        id: 'bili:BV1xyz:1',
        title: '【官方MV】原始长标题',
        customTitle: '简短别名',
      );
      handler.publish(
        playerView(
          current: withAlias,
          state: PlaybackStatus.valuePlaying,
          playWhenReady: true,
        ),
      );
      expect(handler.mediaItem.value?.title, '简短别名');

      // Clearing alias on the same song ID must still refresh MediaItem.title.
      final clearedAlias = sampleSong(
        id: 'bili:BV1xyz:1',
        title: '【官方MV】原始长标题',
        customTitle: '',
      );
      handler.publish(
        playerView(
          current: clearedAlias,
          state: PlaybackStatus.valuePlaying,
          playWhenReady: true,
        ),
      );
      expect(handler.mediaItem.value?.title, '【官方MV】原始长标题');
    },
  );

  testWidgets(
    'search results show [NP] badge only for multi-part tracks',
    (tester) async {
      final multiPart = _track(
        id: 'BV1multi',
        title: '多 P 专辑合集',
        partCount: 5,
      );
      final singlePart = _track(
        id: 'BV1single',
        title: '单 P 视频',
        partCount: 1,
      );
      final api = _AliasAndBiliApi(
        searchCandidates: [
          Candidate(track: multiPart, play: BigInt.from(12000), vip: false),
          Candidate(track: singlePart, play: BigInt.from(500), vip: false),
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

      await tester.enterText(find.byKey(const Key('search-field')), '专辑');
      await tester.testTextInput.receiveAction(TextInputAction.search);
      await tester.pumpAndSettle();

      expect(find.text('[5P]'), findsOneWidget);
      expect(find.text('[1P]'), findsNothing);
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets(
    'BrowseBody renders fallback Chinese title, [NP] badge, and enqueue-all action',
    (tester) async {
      final multiPart = _track(
        id: 'BV1multi',
        title: '多 P 专辑合集',
        partCount: 5,
      );
      final singlePart = _track(
        id: 'BV1single',
        title: '单 P 视频',
        partCount: 1,
      );
      final seasonRef = BrowseRef(
        source: SourceID.valueBilibili,
        kind: BrowseKind.valueSeason,
        id: '12345:67890',
      );
      final api = _AliasAndBiliApi(
        browsePages: {
          'bilibili:season:12345:67890': BrowsePage(
            title: '',
            description: '共 2 个视频',
            cover: '',
            notice: '',
            entries: [
              BrowseEntry(
                title: multiPart.title,
                subtitle: multiPart.artist,
                cover: '',
                track: multiPart,
              ),
              BrowseEntry(
                title: singlePart.title,
                subtitle: singlePart.artist,
                cover: '',
                track: singlePart,
              ),
            ],
            page: 1,
            hasMore: false,
            importable: true,
          ),
        },
      );
      addTearDown(api.closeControllers);

      await tester.pumpWidget(
        ProviderScope(
          overrides: [coreApiProvider.overrideWithValue(api)],
          child: MaterialApp(
            theme: buildZeroTheme(),
            home: Scaffold(body: BrowseBody(ref: seasonRef)),
          ),
        ),
      );
      await tester.pumpAndSettle();

      expect(find.text('合集'), findsOneWidget);
      expect(find.text('[5P]'), findsOneWidget);
      expect(find.text('[1P]'), findsNothing);
      expect(find.byKey(const Key('browse-enqueue-all')), findsOneWidget);

      await tester.tap(find.byKey(const Key('browse-enqueue-all')));
      await tester.pumpAndSettle();

      final batchCall = api.recordedCalls.lastWhere(
        (c) => c.$1 == 'library.batch',
      );
      expect(batchCall.$2['action'], 'enqueue');
      expect((batchCall.$2['songs'] as List).length, 2);
      expect(find.text('已将 2 首加入播放队列'), findsOneWidget);
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets(
    'ImportBody shows 只读 tag for read-only RemotePlaylist items',
    (tester) async {
      final api = _AliasAndBiliApi(
        remoteList: [
          RemotePlaylist(
            id: 'bili-own-1',
            source: SourceID.valueBilibili,
            remoteId: '1001',
            title: '我的默认收藏夹',
            count: 25,
            readOnly: false,
          ),
          RemotePlaylist(
            id: 'bili-season-1',
            source: SourceID.valueBilibili,
            remoteId: 'season:60:3003',
            title: '订阅的音乐合集',
            count: 15,
            readOnly: true,
          ),
          RemotePlaylist(
            id: 'bili-watchlater',
            source: SourceID.valueBilibili,
            remoteId: 'watchlater',
            title: '稍后再看',
            count: 0,
            readOnly: true,
          ),
        ],
      );
      addTearDown(api.closeControllers);

      await tester.pumpWidget(
        ProviderScope(
          overrides: [coreApiProvider.overrideWithValue(api)],
          child: MaterialApp(
            theme: buildZeroTheme(),
            home: const Scaffold(body: ImportBody()),
          ),
        ),
      );
      await tester.pumpAndSettle();

      expect(find.text('我的默认收藏夹'), findsOneWidget);
      expect(find.text('订阅的音乐合集'), findsOneWidget);
      expect(find.text('稍后再看'), findsOneWidget);
      expect(find.text('只读'), findsNWidgets(2));
      expect(
        find.byKey(const ValueKey('remote-readonly-bili-own-1')),
        findsNothing,
      );
      expect(
        find.byKey(const ValueKey('remote-readonly-bili-season-1')),
        findsOneWidget,
      );
      expect(
        find.byKey(const ValueKey('remote-readonly-bili-watchlater')),
        findsOneWidget,
      );
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets(
    'openSearchLink uses LinkView.browseRef directly to open BrowseBody without calling browse.parse',
    (tester) async {
      final targetRef = BrowseRef(
        source: SourceID.valueBilibili,
        kind: BrowseKind.valueSeason,
        id: '12345:67890',
      );
      final api = _AliasAndBiliApi(
        linkResponse: LinkView(
          matched: true,
          kind: 'browse',
          ref: null,
          song: null,
          browseRef: targetRef,
        ),
        browsePages: {
          'bilibili:season:12345:67890': BrowsePage(
            title: '精选音乐合集',
            description: '合集描述',
            cover: '',
            notice: '',
            entries: [
              BrowseEntry(
                title: '合集曲目 1',
                subtitle: 'UP 主',
                cover: '',
                track: _track(id: 'BV1ep1', title: '合集曲目 1', partCount: 2),
              ),
            ],
            page: 1,
            hasMore: false,
            importable: true,
          ),
        },
      );
      addTearDown(api.closeControllers);

      await tester.pumpWidget(
        ProviderScope(
          overrides: [coreApiProvider.overrideWithValue(api)],
          child: MaterialApp(
            theme: buildZeroTheme(),
            home: Scaffold(
              body: Consumer(
                builder: (context, ref, _) => Center(
                  child: FilledButton(
                    onPressed: () => openSearchLink(
                      context,
                      ref,
                      'https://space.bilibili.com/12345/lists/67890?type=season',
                    ),
                    child: const Text('打开合集链接'),
                  ),
                ),
              ),
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();

      await tester.tap(find.text('打开合集链接'));
      await tester.pumpAndSettle();

      // Opened BrowseBody directly with browseRef and never invoked browse.parse.
      expect(
        api.recordedCalls.where((c) => c.$1 == 'browse.parse'),
        isEmpty,
      );
      expect(
        api.recordedCalls.where((c) => c.$1 == 'browse.page'),
        hasLength(1),
      );
      expect(find.text('合集'), findsOneWidget);
      expect(find.text('精选音乐合集'), findsOneWidget);
      expect(find.text('合集曲目 1'), findsOneWidget);
      expect(find.text('[2P]'), findsOneWidget);
      expect(tester.takeException(), isNull);
    },
  );
}
