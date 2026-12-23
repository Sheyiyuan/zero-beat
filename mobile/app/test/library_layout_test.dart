import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';

import 'support/fake_core.dart';
import 'support/pump_app.dart';
import 'support/samples.dart';

void main() {
  testWidgets('playlist detail header, actions, and song rows share a grid', (
    tester,
  ) async {
    final api = FakeCoreApi()
      ..libraryPlaylists = [samplePlaylist(id: 'a', title: '歌单甲', count: 1)]
      ..librarySongs = [sampleSong(id: 'song-1')];
    addTearDown(api.closeControllers);
    await pumpApp(
      tester,
      api: api,
      size: const Size(430, 900),
    );

    await tester.tap(find.text('歌单甲'));
    await tester.pumpAndSettle();

    expect(find.text('本地 · 1 首'), findsOneWidget);
    // The redundant standalone track-count line above the list was removed.
    expect(find.text('1 首'), findsNothing);

    final headerX = tester
        .getTopLeft(find.byKey(const ValueKey('playlist-header-a')))
        .dx;
    final playButtonX = tester
        .getTopLeft(find.byKey(const Key('play-playlist')))
        .dx;
    final songX = tester
        .getTopLeft(find.byKey(const ValueKey('song-cover-song-1')))
        .dx;

    expect(headerX, closeTo(20, 0.1));
    expect(playButtonX, closeTo(headerX, 0.1));
    expect(songX, closeTo(headerX, 0.1));
    expect(find.byKey(const Key('shuffle-playlist')), findsOneWidget);
    expect(find.byKey(const Key('library-pane-refresh')), findsOneWidget);
    expect(tester.takeException(), isNull);
  });
}
