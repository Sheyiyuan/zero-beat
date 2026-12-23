import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:zero_beat_core/zero_beat_core.dart';
import 'package:zero_beat_gui/features/session.dart';
import 'package:zero_beat_gui/mobile/library_page.dart';
import 'package:zero_beat_rpc/zero_beat_rpc.dart';

import 'support/fake_core.dart';
import 'support/pump_app.dart';
import 'support/samples.dart';

void main() {
  testWidgets(
    'mobile home pulls to refresh, keeps the selection, and works when short',
    (tester) async {
      final api = CountingApi()
        ..libraryPlaylists = [
          samplePlaylist(id: 'a', title: '歌单甲'),
          samplePlaylist(id: 'b', title: '歌单乙'),
        ]
        ..librarySongs = [sampleSong()];
      addTearDown(api.closeControllers);
      addTearDown(api.releaseBlock);
      await pumpApp(
        tester,
        api: api,
        size: const Size(430, 900),
      );
      expect(api.playlistCalls, 1);

      final container = ProviderScope.containerOf(
        tester.element(find.byType(MobileLibraryPage)),
        listen: false,
      );
      await tester.tap(find.text('歌单乙'));
      await tester.pumpAndSettle();
      expect(container.read(libraryProvider).selectedPlaylistId, 'b');
      await tester.binding.handlePopRoute();
      await tester.pumpAndSettle();

      expect(find.byType(RefreshIndicator), findsOneWidget);
      api.block = Completer<void>();
      final list = find.byKey(const PageStorageKey('mobile-playlists'));
      await tester.drag(list, const Offset(0, 320));
      await tester.pump();
      await tester.pump(const Duration(seconds: 1));

      expect(api.playlistCalls, 2);
      expect(find.byType(RefreshProgressIndicator), findsOneWidget);
      expect(
        find.byKey(const Key('mobile-library-refresh-progress')),
        findsOneWidget,
      );

      api.block!.complete();
      await tester.pumpAndSettle();

      expect(api.playlistCalls, 2);
      expect(find.byType(RefreshProgressIndicator), findsNothing);
      expect(
        find.byKey(const Key('mobile-library-refresh-progress')),
        findsNothing,
      );
      expect(container.read(libraryProvider).selectedPlaylistId, 'b');
      expect(find.text('歌单甲'), findsOneWidget);
      expect(find.text('歌单乙'), findsOneWidget);
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets(
    'cloud playlists auto-hydrate on home load and home pull-to-refresh syncs all non-frozen cloud playlists',
    (tester) async {
      final api = CloudRefreshApi();
      addTearDown(api.closeControllers);

      await pumpApp(tester, api: api, size: const Size(430, 900));
      await tester.pumpAndSettle();

      // The unloaded remote playlist (`remote-empty`, count=0) is automatically
      // refreshed on startup without tapping into it, while already-loaded and
      // frozen remote playlists are left alone.
      expect(api.refreshedIds, ['remote-empty']);
      expect(find.text('平台 · 5 首'), findsOneWidget);
      expect(find.text('平台 · 3 首'), findsOneWidget);
      expect(find.text('平台 · 0 首 · 已停止同步'), findsOneWidget);

      // Pulling to refresh on the home page refreshes ALL non-frozen cloud
      // playlists even though the selected playlist is the local playlist.
      api.refreshedIds.clear();
      api.nextCounts['remote-empty'] = 8;
      api.nextCounts['remote-loaded'] = 12;

      final list = find.byKey(const PageStorageKey('mobile-playlists'));
      await tester.drag(list, const Offset(0, 320));
      await tester.pump();
      await tester.pump(const Duration(seconds: 1));
      await tester.pumpAndSettle();

      expect(
        api.refreshedIds,
        unorderedEquals(['remote-empty', 'remote-loaded']),
      );
      expect(find.text('平台 · 8 首'), findsOneWidget);
      expect(find.text('平台 · 12 首'), findsOneWidget);
      expect(tester.takeException(), isNull);
    },
  );
}

class CloudRefreshApi extends FakeCoreApi implements CoreFeatureTransport {
  final _changes = StreamController<String>.broadcast();
  final refreshedIds = <String>[];
  final counts = <String, int>{
    'local-1': 1,
    'remote-empty': 0,
    'remote-loaded': 3,
    'remote-frozen': 0,
  };
  final nextCounts = <String, int>{
    'remote-empty': 5,
    'remote-loaded': 3,
  };

  @override
  Stream<String> get changes => _changes.stream;

  @override
  Future<PlaylistList> playlists() async {
    return PlaylistList(
      playlists: [
        samplePlaylist(id: 'local-1', title: '本地歌单', count: counts['local-1']!),
        Playlist(
          id: 'remote-empty',
          source: SourceID.valueNetease,
          title: '云端未加载',
          kind: PlaylistKind.valueRemote,
          remoteId: 'ne-1',
          count: counts['remote-empty']!,
          frozen: false,
          syncExcluded: false,
          rootPath: '',
          scanStatus: '',
          hasScanError: false,
        ),
        Playlist(
          id: 'remote-loaded',
          source: SourceID.valueBilibili,
          title: '云端已加载',
          kind: PlaylistKind.valueRemote,
          remoteId: 'bili-1',
          count: counts['remote-loaded']!,
          frozen: false,
          syncExcluded: false,
          rootPath: '',
          scanStatus: '',
          hasScanError: false,
        ),
        Playlist(
          id: 'remote-frozen',
          source: SourceID.valueNetease,
          title: '云端已冻结',
          kind: PlaylistKind.valueRemote,
          remoteId: 'ne-2',
          count: counts['remote-frozen']!,
          frozen: true,
          syncExcluded: false,
          rootPath: '',
          scanStatus: '',
          hasScanError: false,
        ),
      ],
      warning: '',
    );
  }

  @override
  Future<SongPage> songs({
    required String playlistId,
    required int offset,
    required int limit,
  }) async {
    final song = sampleSong();
    return SongPage(songs: [song], total: 1, offset: offset, limit: limit);
  }

  @override
  Future<Map<String, Object?>> featureCall(
    String method,
    Map<String, Object?> params,
  ) async {
    if (method == 'library.refresh') {
      final id = params['id'] as String;
      refreshedIds.add(id);
      if (nextCounts.containsKey(id)) {
        counts[id] = nextCounts[id]!;
      }
      return const <String, Object?>{};
    }
    throw UnsupportedError(method);
  }

  @override
  Future<void> closeControllers() async {
    await _changes.close();
    await super.closeControllers();
  }
}

class CountingApi extends FakeCoreApi {
  int playlistCalls = 0;
  int songCalls = 0;
  Completer<void>? block;

  void releaseBlock() {
    final pending = block;
    if (pending != null && !pending.isCompleted) pending.complete();
  }

  @override
  Future<PlaylistList> playlists() async {
    playlistCalls++;
    final pending = block;
    if (playlistCalls > 1 && pending != null) await pending.future;
    return PlaylistList(playlists: libraryPlaylists, warning: '');
  }

  @override
  Future<SongPage> songs({
    required String playlistId,
    required int offset,
    required int limit,
  }) async {
    songCalls++;
    return SongPage(
      songs: librarySongs,
      total: librarySongs.length,
      offset: offset,
      limit: limit,
    );
  }
}
