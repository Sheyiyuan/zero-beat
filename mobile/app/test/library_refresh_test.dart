import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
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
