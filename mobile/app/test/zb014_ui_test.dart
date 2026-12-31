import 'package:flutter/material.dart';
import 'package:flutter/semantics.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:zero_beat_core/zero_beat_core.dart';
import 'package:zero_beat_gui/app/semantics_ids.dart';
import 'package:zero_beat_gui/features/cloud_playlist_actions.dart';
import 'package:zero_beat_gui/features/playback_speed_sheet.dart';
import 'package:zero_beat_gui/shared/playback.dart';
import 'package:zero_beat_rpc/zero_beat_rpc.dart';

import 'support/fake_core.dart';
import 'support/feature_api.dart';
import 'support/pump_app.dart';
import 'support/samples.dart';

class _Zb014FeatureApi extends FakeCoreApi implements CoreFeatureTransport {
  _Zb014FeatureApi({super.view});

  final calls = <(String, Map<String, Object?>)>[];
  bool failNextSpeed = false;
  int playlistsLoads = 0;
  int songsLoads = 0;

  @override
  Stream<String> get changes => const Stream.empty();

  @override
  Future<PlaylistList> playlists() async {
    playlistsLoads++;
    return super.playlists();
  }

  @override
  Future<SongPage> songs({
    required String playlistId,
    required int offset,
    required int limit,
  }) async {
    songsLoads++;
    return super.songs(playlistId: playlistId, offset: offset, limit: limit);
  }

  @override
  Future<Map<String, Object?>> featureCall(
    String method,
    Map<String, Object?> params,
  ) async {
    calls.add((method, Map<String, Object?>.of(params)));
    switch (method) {
      case 'auth.accounts':
        return {
          'sources': [for (final s in sampleSources()) s.toJson()],
        };
      case 'source.track_policies':
        return samplePolicies(params);
      case RpcMethod.playerSpeed:
        if (failNextSpeed) {
          failNextSpeed = false;
          throw RpcException(RpcCode.unavailable, '引擎暂不支持倍速');
        }
        final speed = (params['speed'] as num?)?.toDouble() ?? 1.0;
        return {'speed': speed};
      case 'library.create':
        final isCloud = params['kind'] == 'cloud';
        final created = Playlist(
          id: isCloud ? 'cloud-new-1' : 'local-new-1',
          source: isCloud
              ? SourceID(params['source']?.toString() ?? 'netease')
              : SourceID.valueLocal,
          title: params['title']?.toString() ?? '',
          kind: isCloud ? PlaylistKind.valueRemote : PlaylistKind.valueLocal,
          remoteId: isCloud ? '9001' : '',
          count: 0,
          frozen: false,
          syncExcluded: params['local_only'] == true,
          rootPath: '',
          scanStatus: '',
          hasScanError: false,
        );
        libraryPlaylists = [...libraryPlaylists, created];
        return created.toJson();
      case 'library.rename':
        final id = params['id']?.toString() ?? '';
        final nextTitle = params['title']?.toString() ?? '';
        libraryPlaylists = [
          for (final p in libraryPlaylists)
            if (p.id == id)
              Playlist(
                id: p.id,
                source: p.source,
                title: nextTitle,
                kind: p.kind,
                remoteId: p.remoteId,
                count: p.count,
                frozen: p.frozen,
                syncExcluded: p.syncExcluded,
                rootPath: p.rootPath,
                scanStatus: p.scanStatus,
                hasScanError: p.hasScanError,
              )
            else
              p,
        ];
        return const <String, Object?>{};
      case 'library.delete':
        final id = params['id']?.toString() ?? '';
        libraryPlaylists = libraryPlaylists.where((p) => p.id != id).toList();
        return const <String, Object?>{};
      case RpcMethod.removeSong:
        final songMap = params['song'] as Map<String, Object?>?;
        final removeId =
            songMap?['id']?.toString() ?? params['song_id']?.toString() ?? '';
        librarySongs = librarySongs.where((s) => s.id != removeId).toList();
        return const <String, Object?>{};
      default:
        return const <String, Object?>{};
    }
  }
}

Playlist _remotePlaylist({
  required String id,
  required String title,
  SourceID source = SourceID.valueNetease,
  String remoteId = '12345',
  int count = 1,
}) => Playlist(
  id: id,
  source: source,
  title: title,
  kind: PlaylistKind.valueRemote,
  remoteId: remoteId,
  count: count,
  frozen: false,
  syncExcluded: false,
  rootPath: '',
  scanStatus: '',
  hasScanError: false,
);

void main() {
  test('formatPlaybackSpeed formats clean labels without noise', () {
    expect(formatPlaybackSpeed(0.5), '0.5x');
    expect(formatPlaybackSpeed(0.75), '0.75x');
    expect(formatPlaybackSpeed(1.0), '1.0x');
    expect(formatPlaybackSpeed(1.05), '1.05x');
    expect(formatPlaybackSpeed(1.1), '1.1x');
    expect(formatPlaybackSpeed(1.25), '1.25x');
    expect(formatPlaybackSpeed(1.5), '1.5x');
    expect(formatPlaybackSpeed(1.75), '1.75x');
    expect(formatPlaybackSpeed(2.0), '2.0x');
  });

  test(
    'isWritableRemotePlaylist and canRemoveSongFromCloudPlaylist guards',
    () {
      final writable = _remotePlaylist(
        id: 'ne-1',
        title: '网易云自建',
        source: SourceID.valueNetease,
        remoteId: '778899',
      );
      final season = _remotePlaylist(
        id: 'bili-season',
        title: '合集',
        source: SourceID.valueBilibili,
        remoteId: 'season:42',
      );
      final watchLater = _remotePlaylist(
        id: 'bili-wl',
        title: '稍后再看',
        source: SourceID.valueBilibili,
        remoteId: 'watchlater',
      );
      final local = samplePlaylist(id: 'local-1', title: '本地');

      expect(isWritableRemotePlaylist(writable, sampleSources().first), isTrue);
      expect(isWritableRemotePlaylist(season, sampleSources().last), isFalse);
      expect(
        isWritableRemotePlaylist(watchLater, sampleSources().last),
        isFalse,
      );
      expect(isWritableRemotePlaylist(local, sampleSources().first), isFalse);

      final neteaseSong = sampleSong(
        id: 'ne-song',
        source: SourceID.valueNetease,
      );
      final biliSong = sampleSong(
        id: 'bili-song',
        source: SourceID.valueBilibili,
      );
      expect(
        canRemoveSongFromCloudPlaylist(
          writable,
          neteaseSong,
          sampleSources().first,
          samplePolicy(),
        ),
        isTrue,
      );
      expect(
        canRemoveSongFromCloudPlaylist(
          writable,
          biliSong,
          sampleSources().first,
          samplePolicy(),
        ),
        isFalse,
      );
      expect(
        canRemoveSongFromCloudPlaylist(
          season,
          biliSong,
          sampleSources().last,
          samplePolicy(),
        ),
        isFalse,
      );
      expect(
        canRemoveSongFromCloudPlaylist(
          local,
          neteaseSong,
          sampleSources().first,
          samplePolicy(),
        ),
        isFalse,
      );
    },
  );

  testWidgets(
    'NowPlayingBody speed pill renders 1.0x / 1.25x and PlaybackSpeedSheet sends player.speed',
    (tester) async {
      final semantics = tester.ensureSemantics();
      try {
      final song = sampleSong(id: 'song-1', title: '晴天');
      final api =
          _Zb014FeatureApi(
              view: playerView(
                current: song,
                durationMs: song.durationMs,
                state: PlaybackStatus.valuePlaying,
                playWhenReady: true,
                speed: 1.0,
              ),
            )
            ..libraryPlaylists = [samplePlaylist(id: 'list-1', title: '本地歌单')]
            ..librarySongs = [song];
      addTearDown(api.closeControllers);

      await pumpApp(tester, api: api, size: const Size(390, 844));
      await tester.tap(find.byKey(const Key('open-player')));
      await tester.pumpAndSettle();

      final pill = find.byKey(const Key('now-playing-speed-pill'));
      expect(pill, findsOneWidget);
      expect(
        find.descendant(of: pill, matching: find.text('1.0x')),
        findsOneWidget,
      );
      expect(
        find.bySemanticsLabel(RegExp('播放倍速 1\\.0x')),
        findsOneWidget,
      );
      final rootSemantics =
          tester.binding.renderViews.single.owner!.semanticsOwner!.rootSemanticsNode!;
      var matchedSpeedIds = 0;
      void visitSemantics(SemanticsNode node) {
        if (node.isMergedIntoParent) return;
        if (node.getSemanticsData().identifier == SemanticsIds.playerSpeed) {
          matchedSpeedIds++;
        }
        if (node.mergeAllDescendantsIntoThisNode) return;
        node.visitChildren((child) {
          visitSemantics(child);
          return true;
        });
      }
      visitSemantics(rootSemantics);
      expect(matchedSpeedIds, 1);

      // External speed update to 1.25x reflects in pill.
      api.emit(
        playerView(
          current: song,
          durationMs: song.durationMs,
          state: PlaybackStatus.valuePlaying,
          playWhenReady: true,
          speed: 1.25,
        ),
      );
      await tester.pumpAndSettle();
      expect(
        find.descendant(of: pill, matching: find.text('1.25x')),
        findsOneWidget,
      );

      // Open PlaybackSpeedSheet and tap 1.5x preset.
      await tester.tap(pill);
      await tester.pumpAndSettle();
      expect(find.byKey(const Key('speed-readout')), findsOneWidget);
      expect(find.byKey(const Key('speed-reset-button')), findsOneWidget);

      await tester.tap(find.byKey(const ValueKey('speed-preset-1.5x')));
      await tester.pumpAndSettle();

      final speedCalls = api.calls
          .where((call) => call.$1 == RpcMethod.playerSpeed)
          .toList();
      expect(speedCalls, hasLength(1));
      expect(speedCalls.single.$2, {'speed': 1.5});
      expect(
        find.descendant(of: pill, matching: find.text('1.5x')),
        findsOneWidget,
      );

      // Reset to 1.0x.
      await tester.tap(find.byKey(const Key('speed-reset-button')));
      await tester.pumpAndSettle();
      expect(api.calls.last.$1, RpcMethod.playerSpeed);
      expect(api.calls.last.$2, {'speed': 1.0});
      expect(find.byKey(const Key('speed-reset-button')), findsNothing);

      // Failure shows concise top error banner and keeps previous speed.
      api.failNextSpeed = true;
      await tester.tap(find.byKey(const ValueKey('speed-preset-2.0x')));
      await tester.pumpAndSettle();
      expect(
        find.descendant(
          of: find.byKey(const Key('zero-top-banner')),
          matching: find.textContaining('引擎暂不支持倍速'),
        ),
        findsOneWidget,
      );
      expect(
        find.descendant(of: pill, matching: find.text('1.0x')),
        findsOneWidget,
      );
      // Dismiss top banner so it does not cover the top-right header menu.
      await tester.drag(
        find.byKey(const Key('zero-top-banner')),
        const Offset(0, -120),
      );
      await tester.pumpAndSettle();

      // Close sheet and verify More menu also exposes '播放倍速'.
      await tester.binding.handlePopRoute();
      await tester.pumpAndSettle();
      await tester.tap(find.byTooltip('歌曲操作'));
      await tester.pumpAndSettle();
      expect(find.byKey(const ValueKey('song-menu-speed')), findsOneWidget);
      await tester.tap(find.byKey(const ValueKey('song-menu-speed')));
      await tester.pumpAndSettle();
      expect(find.byKey(const Key('speed-slider')), findsOneWidget);
      expect(tester.takeException(), isNull);
      } finally {
        semantics.dispose();
      }
    },
  );

  testWidgets(
    'create-playlist dialog switches to 云端歌单 and invokes library.create with cloud params',
    (tester) async {
      final api = _Zb014FeatureApi()
        ..libraryPlaylists = [samplePlaylist(id: 'list-1', title: '已有歌单')];
      addTearDown(api.closeControllers);

      await pumpApp(tester, api: api, size: const Size(390, 844));
      await tester.tap(find.byTooltip('添加或导入歌单'));
      await tester.pumpAndSettle();
      await tester.tap(find.byKey(const ValueKey('library-add-create')));
      await tester.pumpAndSettle();

      // Default mode is local playlist.
      expect(find.byKey(const Key('create-playlist-local-only')), findsOneWidget);
      expect(find.byKey(const Key('create-playlist-private')), findsNothing);

      // Switch to cloud playlist mode.
      await tester.tap(find.byKey(const ValueKey('create-playlist-mode-cloud')));
      await tester.pumpAndSettle();
      expect(find.byKey(const Key('create-playlist-local-only')), findsNothing);
      expect(find.byKey(const Key('create-playlist-private')), findsOneWidget);

      await tester.enterText(
        find.byKey(const Key('create-playlist-title')),
        '我的 B 站私密夹',
      );
      await tester.tap(
        find.byKey(const ValueKey('create-playlist-source-bilibili')),
      );
      await tester.pumpAndSettle();
      await tester.tap(find.byKey(const Key('create-playlist-private')));
      await tester.pumpAndSettle();

      final loadsBefore = api.playlistsLoads;
      await tester.tap(find.byKey(const Key('create-playlist-submit')));
      await tester.pumpAndSettle();

      final createCall = api.calls.lastWhere((c) => c.$1 == 'library.create');
      expect(createCall.$2, {
        'title': '我的 B 站私密夹',
        'kind': 'cloud',
        'local_only': false,
        'refs': <String>[],
        'source': 'bilibili',
        'private': true,
      });
      expect(api.playlistsLoads, greaterThan(loadsBefore));
      expect(find.text('我的 B 站私密夹'), findsOneWidget);
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets(
    'remote playlist delete dialog defaults to safe local-only and supports explicit cloud delete / unsubscribe',
    (tester) async {
      final api = _Zb014FeatureApi()
        ..libraryPlaylists = [
          _remotePlaylist(id: 'remote-local', title: '仅本地移除测试', remoteId: '101'),
          _remotePlaylist(id: 'remote-del', title: '删除云端测试', remoteId: '102'),
          _remotePlaylist(id: 'remote-unsub', title: '取消收藏测试', remoteId: '103'),
          _remotePlaylist(
            id: 'remote-ro',
            title: '只读合集测试',
            source: SourceID.valueBilibili,
            remoteId: 'season:99',
          ),
        ];
      addTearDown(api.closeControllers);

      await pumpApp(tester, api: api, size: const Size(390, 844));

      // 1. Safe default: '仅从零拍移除' omits sync_cloud & unsubscribe.
      await tester.longPress(
        find.byKey(const ValueKey('playlist-row-remote-local')),
      );
      await tester.pumpAndSettle();
      await tester.tap(find.byKey(const ValueKey('playlist-menu-delete')));
      await tester.pumpAndSettle();
      expect(find.byKey(const Key('delete-cloud-warning')), findsNothing);
      await tester.tap(find.byKey(const Key('delete-playlist-confirm')));
      await tester.pumpAndSettle();

      final localDelete = api.calls.lastWhere((c) => c.$1 == 'library.delete');
      expect(localDelete.$2['id'], 'remote-local');
      expect(localDelete.$2.containsKey('sync_cloud'), isFalse);
      expect(localDelete.$2.containsKey('unsubscribe'), isFalse);

      // 2. Writable remote playlist: opt into '同时删除云端歌单'.
      await tester.longPress(
        find.byKey(const ValueKey('playlist-row-remote-del')),
      );
      await tester.pumpAndSettle();
      await tester.tap(find.byKey(const ValueKey('playlist-menu-delete')));
      await tester.pumpAndSettle();
      await tester.tap(find.byKey(const Key('delete-mode-cloud-delete')));
      await tester.pumpAndSettle();
      expect(find.byKey(const Key('delete-cloud-warning')), findsOneWidget);
      await tester.tap(find.byKey(const Key('delete-playlist-confirm')));
      await tester.pumpAndSettle();

      final cloudDelete = api.calls.lastWhere((c) => c.$1 == 'library.delete');
      expect(cloudDelete.$2['id'], 'remote-del');
      expect(cloudDelete.$2['sync_cloud'], isTrue);
      expect(cloudDelete.$2.containsKey('unsubscribe'), isFalse);

      // 3. Writable remote playlist: opt into '取消平台收藏并移除'.
      await tester.longPress(
        find.byKey(const ValueKey('playlist-row-remote-unsub')),
      );
      await tester.pumpAndSettle();
      await tester.tap(find.byKey(const ValueKey('playlist-menu-delete')));
      await tester.pumpAndSettle();
      await tester.tap(find.byKey(const Key('delete-mode-cloud-unsubscribe')));
      await tester.pumpAndSettle();
      expect(find.byKey(const Key('delete-cloud-warning')), findsOneWidget);
      await tester.tap(find.byKey(const Key('delete-playlist-confirm')));
      await tester.pumpAndSettle();

      final cloudUnsub = api.calls.lastWhere((c) => c.$1 == 'library.delete');
      expect(cloudUnsub.$2['id'], 'remote-unsub');
      expect(cloudUnsub.$2['sync_cloud'], isTrue);
      expect(cloudUnsub.$2['unsubscribe'], isTrue);

      // 4. Read-only remote playlist: hides cloud delete & cloud rename, offers unsubscribe.
      await tester.longPress(
        find.byKey(const ValueKey('playlist-row-remote-ro')),
      );
      await tester.pumpAndSettle();
      expect(find.byKey(const ValueKey('playlist-menu-cloud_rename')), findsNothing);
      await tester.tap(find.byKey(const ValueKey('playlist-menu-delete')));
      await tester.pumpAndSettle();
      expect(find.byKey(const Key('delete-mode-cloud-delete')), findsNothing);
      expect(find.text('同时取消平台收藏'), findsOneWidget);
      await tester.tap(find.byKey(const Key('delete-mode-cloud-unsubscribe')));
      await tester.pumpAndSettle();
      await tester.tap(find.byKey(const Key('delete-playlist-confirm')));
      await tester.pumpAndSettle();

      final roUnsub = api.calls.lastWhere((c) => c.$1 == 'library.delete');
      expect(roUnsub.$2['id'], 'remote-ro');
      expect(roUnsub.$2['sync_cloud'], isTrue);
      expect(roUnsub.$2['unsubscribe'], isTrue);
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets(
    'writable remote playlist supports cloud rename and cloud_remove song action',
    (tester) async {
      final song = sampleSong(
        id: 'netease:1001:1',
        title: '夜曲',
        source: SourceID.valueNetease,
      );
      final api = _Zb014FeatureApi()
        ..libraryPlaylists = [
          _remotePlaylist(
            id: 'ne-pl-1',
            title: '旧云端歌单名',
            source: SourceID.valueNetease,
            remoteId: '888',
          ),
        ]
        ..librarySongs = [song];
      addTearDown(api.closeControllers);

      await pumpApp(tester, api: api, size: const Size(390, 844));

      // Rename writable remote playlist with sync_cloud: true.
      await tester.longPress(find.byKey(const ValueKey('playlist-row-ne-pl-1')));
      await tester.pumpAndSettle();
      expect(
        find.byKey(const ValueKey('playlist-menu-cloud_rename')),
        findsOneWidget,
      );
      await tester.tap(find.byKey(const ValueKey('playlist-menu-cloud_rename')));
      await tester.pumpAndSettle();

      await tester.enterText(
        find.byKey(const Key('cloud-rename-field')),
        '新云端歌单名',
      );
      await tester.tap(find.byKey(const Key('cloud-rename-submit')));
      await tester.pumpAndSettle();

      final renameCall = api.calls.lastWhere((c) => c.$1 == 'library.rename');
      expect(renameCall.$2['id'], 'ne-pl-1');
      expect(renameCall.$2['title'], '新云端歌单名');
      expect(renameCall.$2['sync_cloud'], isTrue);
      expect(find.text('新云端歌单名'), findsOneWidget);

      // Open playlist and invoke song 'cloud_remove'.
      await tester.tap(find.text('新云端歌单名'));
      await tester.pumpAndSettle();

      await tester.longPress(
        find.byKey(const ValueKey('title-netease:1001:1')),
      );
      await tester.pumpAndSettle();
      expect(find.byKey(const ValueKey('song-menu-hide')), findsOneWidget);
      final cloudRemoveTile = find.byKey(
        const ValueKey('song-menu-cloud_remove'),
      );
      expect(cloudRemoveTile, findsOneWidget);
      await tester.ensureVisible(cloudRemoveTile);
      await tester.pumpAndSettle();
      await tester.tap(cloudRemoveTile);
      await tester.pumpAndSettle();

      final songsLoadsBefore = api.songsLoads;
      await tester.tap(find.byKey(const Key('cloud-remove-song-confirm')));
      await tester.pumpAndSettle();

      final removeCall = api.calls.lastWhere(
        (c) => c.$1 == RpcMethod.removeSong,
      );
      expect(removeCall.$2['playlist_id'], 'ne-pl-1');
      expect(removeCall.$2['sync_cloud'], isTrue);
      expect((removeCall.$2['song'] as Map<String, Object?>)['id'], song.id);
      expect(api.songsLoads, greaterThan(songsLoadsBefore));
      expect(tester.takeException(), isNull);
    },
  );
}
