import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:zero_beat_core/zero_beat_core.dart';
import 'package:zero_beat_gui/shared/playback.dart';
import 'package:zero_beat_rpc/zero_beat_rpc.dart';

import 'support/feature_api.dart';
import 'support/pump_app.dart';
import 'support/samples.dart';

class _ManageFakeApi extends FeatureApi {
  _ManageFakeApi({
    required this.playlist,
    required this.singleVisible,
    required this.singleHidden,
    required this.multiP1,
    required this.multiP2,
    required this.multiP3,
    this.initialPartsLoaded = false,
    PlayerView? view,
  }) {
    if (view != null) this.view = view;
    libraryPlaylists = [playlist];
    _hiddenIds.add(singleHidden.id);
    _hiddenIds.add(multiP2.id);
    _hiddenIds.add(multiP3.id);
    _unlockedMultiPages.add(1);
    _partsLoaded = initialPartsLoaded;
    _rebuildVisibleSongs();
  }

  final Playlist playlist;
  final Song singleVisible;
  final Song singleHidden;
  final Song multiP1;
  final Song multiP2;
  final Song multiP3;
  final bool initialPartsLoaded;

  final Set<String> _hiddenIds = <String>{};
  final Set<int> _unlockedMultiPages = <int>{};
  bool _partsLoaded = false;

  final List<(String, Map<String, Object?>)> rpcCalls = [];
  int songsCalls = 0;

  List<Song> get _allMultiSongs => [multiP1, multiP2, multiP3];

  void _rebuildVisibleSongs() {
    final visible = <Song>[];
    if (!_hiddenIds.contains(singleVisible.id)) visible.add(singleVisible);
    if (!_hiddenIds.contains(singleHidden.id)) visible.add(singleHidden);
    for (final s in _allMultiSongs) {
      if (_unlockedMultiPages.contains(s.page) && !_hiddenIds.contains(s.id)) {
        visible.add(s);
      }
    }
    librarySongs = visible;
  }

  Map<String, Object?> _managePayload() {
    final multiVisible = _allMultiSongs
        .where(
          (s) =>
              _unlockedMultiPages.contains(s.page) &&
              !_hiddenIds.contains(s.id),
        )
        .length;
    final singleVisibleCount =
        (_hiddenIds.contains(singleVisible.id) ? 0 : 1) +
        (_hiddenIds.contains(singleHidden.id) ? 0 : 1);
    final totalVisible = singleVisibleCount + multiVisible;
    final totalHidden =
        (_hiddenIds.contains(singleVisible.id) ? 1 : 0) +
        (_hiddenIds.contains(singleHidden.id) ? 1 : 0) +
        (_partsLoaded
            ? (3 - multiVisible)
            : (_hiddenIds.contains(multiP1.id) ? 1 : 0));

    return {
      'playlist': playlist.toJson(),
      'entries': [
        {
          'song': singleVisible.toJson(),
          'hidden': _hiddenIds.contains(singleVisible.id),
          'inherited': false,
          'is_multi_part': false,
          'group_title': '',
          'part_count': 0,
          'visible_count': _hiddenIds.contains(singleVisible.id) ? 0 : 1,
          'parts_loaded': false,
          'parts': const <Object?>[],
        },
        {
          'song': singleHidden.toJson(),
          'hidden': _hiddenIds.contains(singleHidden.id),
          'inherited': playlist.kind == PlaylistKind.valueMixin,
          'is_multi_part': false,
          'group_title': '',
          'part_count': 0,
          'visible_count': _hiddenIds.contains(singleHidden.id) ? 0 : 1,
          'parts_loaded': false,
          'parts': const <Object?>[],
        },
        {
          'song': multiP1.toJson(),
          'hidden': multiVisible == 0,
          'inherited': false,
          'is_multi_part': true,
          'group_title': '宇宙冷漠',
          'part_count': 3,
          'visible_count': multiVisible,
          'parts_loaded': _partsLoaded,
          'parts': _partsLoaded
              ? [
                  {
                    'song': multiP1.toJson(),
                    'part_title': 'Vocal',
                    'page': 1,
                    'hidden':
                        !_unlockedMultiPages.contains(1) ||
                        _hiddenIds.contains(multiP1.id),
                    'unlocked':
                        _unlockedMultiPages.contains(1) &&
                        !_hiddenIds.contains(multiP1.id),
                  },
                  {
                    'song': multiP2.toJson(),
                    'part_title': 'Off Vocal',
                    'page': 2,
                    'hidden':
                        !_unlockedMultiPages.contains(2) ||
                        _hiddenIds.contains(multiP2.id),
                    'unlocked':
                        _unlockedMultiPages.contains(2) &&
                        !_hiddenIds.contains(multiP2.id),
                  },
                  {
                    'song': multiP3.toJson(),
                    'part_title': 'Acoustic',
                    'page': 3,
                    'hidden':
                        !_unlockedMultiPages.contains(3) ||
                        _hiddenIds.contains(multiP3.id),
                    'unlocked':
                        _unlockedMultiPages.contains(3) &&
                        !_hiddenIds.contains(multiP3.id),
                  },
                ]
              : const <Object?>[],
        },
      ],
      'total_visible': totalVisible,
      'total_hidden': totalHidden,
    };
  }

  Map<String, Object?> _videoPartsPayload() => {
    'source': 'bilibili',
    'external_id': 'BV1manage001',
    'title': '宇宙冷漠',
    'total_parts': 3,
    'parts': [
      {
        'source': 'bilibili',
        'external_id': 'BV1manage001',
        'page': 1,
        'cid': '101',
        'title': '宇宙冷漠',
        'part_title': 'Vocal',
        'song_title': '宇宙冷漠 / Vocal',
        'duration_ms': 200000,
        'artist': 'UP主',
        'cover': '',
        'total_parts': 3,
        'fetched_at': 1700000000,
      },
      {
        'source': 'bilibili',
        'external_id': 'BV1manage001',
        'page': 2,
        'cid': '102',
        'title': '宇宙冷漠',
        'part_title': 'Off Vocal',
        'song_title': '宇宙冷漠 / Off Vocal',
        'duration_ms': 198000,
        'artist': 'UP主',
        'cover': '',
        'total_parts': 3,
        'fetched_at': 1700000000,
      },
      {
        'source': 'bilibili',
        'external_id': 'BV1manage001',
        'page': 3,
        'cid': '103',
        'title': '宇宙冷漠',
        'part_title': 'Acoustic',
        'song_title': '宇宙冷漠 / Acoustic',
        'duration_ms': 210000,
        'artist': 'UP主',
        'cover': '',
        'total_parts': 3,
        'fetched_at': 1700000000,
      },
    ],
  };

  @override
  Future<SongPage> songs({
    required String playlistId,
    required int offset,
    required int limit,
  }) async {
    songsCalls++;
    return super.songs(playlistId: playlistId, offset: offset, limit: limit);
  }

  @override
  Future<Map<String, Object?>> featureCall(
    String method,
    Map<String, Object?> params,
  ) async {
    rpcCalls.add((method, params));
    switch (method) {
      case RpcMethod.playlistManage:
        return _managePayload();
      case RpcMethod.videoParts:
        _partsLoaded = true;
        return _videoPartsPayload();
      case RpcMethod.playlistHide:
        final hidden = params['hidden'] == true;
        final songJson = params['song'] as Map<String, Object?>?;
        final songId =
            songJson?['id']?.toString() ?? params['song_id']?.toString() ?? '';
        if (hidden) {
          _hiddenIds.add(songId);
        } else {
          _hiddenIds.remove(songId);
          for (final s in _allMultiSongs) {
            if (s.id == songId) _unlockedMultiPages.add(s.page);
          }
        }
        _rebuildVisibleSongs();
        return {};
      case RpcMethod.playlistPartsMode:
        final mode = params['mode']?.toString() ?? '';
        _partsLoaded = true;
        switch (mode) {
          case 'all':
            _unlockedMultiPages
              ..clear()
              ..addAll([1, 2, 3]);
            for (final s in _allMultiSongs) {
              _hiddenIds.remove(s.id);
            }
          case 'first_only':
            _unlockedMultiPages
              ..clear()
              ..add(1);
            _hiddenIds.remove(multiP1.id);
            _hiddenIds.add(multiP2.id);
            _hiddenIds.add(multiP3.id);
          case 'none':
            for (final s in _allMultiSongs) {
              _hiddenIds.add(s.id);
            }
        }
        _rebuildVisibleSongs();
        return {};
      case 'library.batch':
        return {
          'succeeded': const <String>[],
          'skipped': const <String>[],
          'failed': const <Object?>[],
        };
    }
    return super.featureCall(method, params);
  }
}

_ManageFakeApi _buildApi({
  PlaylistKind kind = PlaylistKind.valueMixin,
  bool initialPartsLoaded = false,
  PlayerView? view,
}) {
  final playlist = Playlist(
    id: 'pl-1',
    source: SourceID.valueLocal,
    title: '综合歌单',
    kind: kind,
    remoteId: '',
    count: 2,
    frozen: false,
    syncExcluded: false,
    rootPath: '',
    scanStatus: '',
    hasScanError: false,
  );
  final singleVisible = sampleSong(
    id: 'netease:100:1',
    remoteId: '100',
    title: '普通可见单曲',
    artist: '歌手甲',
  );
  final singleHidden = sampleSong(
    id: 'netease:200:1',
    remoteId: '200',
    title: '已隐藏单曲',
    artist: '歌手乙',
  );
  final multiP1 = Song(
    id: 'bilibili:BV1manage001:1',
    source: SourceID.valueBilibili,
    remoteId: 'BV1manage001',
    page: 1,
    partCount: 3,
    cid: BigInt.from(101),
    title: '宇宙冷漠 / Vocal',
    customTitle: '',
    artist: 'UP主',
    album: '宇宙冷漠',
    durationMs: 200000,
    cover: '',
  );
  final multiP2 = Song(
    id: 'bilibili:BV1manage001:2',
    source: SourceID.valueBilibili,
    remoteId: 'BV1manage001',
    page: 2,
    partCount: 3,
    cid: BigInt.from(102),
    title: '宇宙冷漠 / Off Vocal',
    customTitle: '',
    artist: 'UP主',
    album: '宇宙冷漠',
    durationMs: 198000,
    cover: '',
  );
  final multiP3 = Song(
    id: 'bilibili:BV1manage001:3',
    source: SourceID.valueBilibili,
    remoteId: 'BV1manage001',
    page: 3,
    partCount: 3,
    cid: BigInt.from(103),
    title: '宇宙冷漠 / Acoustic',
    customTitle: '',
    artist: 'UP主',
    album: '宇宙冷漠',
    durationMs: 210000,
    cover: '',
  );
  return _ManageFakeApi(
    playlist: playlist,
    singleVisible: singleVisible,
    singleHidden: singleHidden,
    multiP1: multiP1,
    multiP2: multiP2,
    multiP3: multiP3,
    initialPartsLoaded: initialPartsLoaded,
    view: view,
  );
}

void main() {
  testWidgets(
    'playlist manage view toggles single & mixin hidden tracks and refreshes on exit',
    (tester) async {
      final api = _buildApi(kind: PlaylistKind.valueMixin);
      addTearDown(api.closeControllers);

      await pumpApp(tester, api: api, size: const Size(430, 900));

      await tester.tap(find.text('综合歌单'));
      await tester.pumpAndSettle();

      // Regular view shows visible tracks and hides the hidden one.
      expect(find.text('普通可见单曲'), findsOneWidget);
      expect(find.text('已隐藏单曲'), findsNothing);

      // Enter manage tree view via top-bar button.
      await tester.tap(find.byKey(const Key('playlist-manage-toggle')));
      await tester.pumpAndSettle();

      expect(find.byKey(const Key('playlist-manage-view')), findsOneWidget);
      expect(find.text('管理视图 · 可见 2 / 隐藏 1'), findsOneWidget);
      expect(find.text('已隐藏单曲'), findsOneWidget);
      expect(
        find.byKey(const ValueKey('manage-hidden-badge-netease:200:1')),
        findsOneWidget,
      );

      // Unlock the hidden mixin track.
      await tester.tap(
        find.byKey(const ValueKey('manage-toggle-netease:200:1')),
      );
      await tester.pumpAndSettle();

      expect(
        api.rpcCalls.any(
          (c) =>
              c.$1 == RpcMethod.playlistHide &&
              (c.$2['song'] as Map<String, Object?>)['id'] == 'netease:200:1' &&
              c.$2['hidden'] == false,
        ),
        isTrue,
      );
      expect(find.text('管理视图 · 可见 3 / 隐藏 0'), findsOneWidget);

      // Hide the previously visible single track.
      await tester.tap(
        find.byKey(const ValueKey('manage-toggle-netease:100:1')),
      );
      await tester.pumpAndSettle();

      expect(find.text('管理视图 · 可见 2 / 隐藏 1'), findsOneWidget);

      final callsBeforeDone = api.songsCalls;
      await tester.tap(find.byKey(const Key('playlist-manage-done')));
      await tester.pumpAndSettle();

      // Exited manage view and refreshed regular playlist list.
      expect(find.byKey(const Key('playlist-manage-view')), findsNothing);
      expect(api.songsCalls, greaterThan(callsBeforeDone));
      expect(find.text('已隐藏单曲'), findsOneWidget);
      expect(find.text('普通可见单曲'), findsNothing);
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets(
    'multi-part video renders directory tree, lazy-loads parts, toggles P2/P1, and supports bulk modes',
    (tester) async {
      final api = _buildApi(initialPartsLoaded: false);
      addTearDown(api.closeControllers);

      await pumpApp(tester, api: api, size: const Size(430, 900));

      await tester.tap(find.text('综合歌单'));
      await tester.pumpAndSettle();

      // Open manage view from playlist overflow menu as well.
      await tester.tap(find.byTooltip('更多歌单操作'));
      await tester.pumpAndSettle();
      expect(find.text('管理（含隐藏与分 P）'), findsOneWidget);
      await tester.tap(find.byKey(const ValueKey('playlist-menu-manage')));
      await tester.pumpAndSettle();

      // Multi-part directory header shows <Title>/ and NP · visible/total.
      expect(find.text('宇宙冷漠/'), findsOneWidget);
      expect(find.text('3P · 1/3'), findsOneWidget);
      expect(find.text('P1 Vocal'), findsNothing);

      // Tap to expand -> lazy loads videoParts.
      await tester.tap(
        find.byKey(const ValueKey('manage-group-bilibili:BV1manage001')),
      );
      await tester.pumpAndSettle();

      expect(
        api.rpcCalls.where((c) => c.$1 == RpcMethod.videoParts),
        hasLength(1),
      );
      expect(find.text('P1 Vocal'), findsOneWidget);
      expect(find.text('P2 Off Vocal'), findsOneWidget);
      expect(find.text('P3 Acoustic'), findsOneWidget);

      // Tap P2 play button -> starts playback of P2.
      await tester.tap(
        find.byKey(const ValueKey('manage-part-play-bilibili:BV1manage001:2')),
      );
      await tester.pumpAndSettle();
      expect(api.played, contains('bilibili:BV1manage001:2'));

      // Unlock P2.
      await tester.tap(
        find.byKey(const ValueKey('manage-toggle-bilibili:BV1manage001:2')),
      );
      await tester.pumpAndSettle();
      expect(find.text('3P · 2/3'), findsOneWidget);

      // Hide P1.
      await tester.tap(
        find.byKey(const ValueKey('manage-toggle-bilibili:BV1manage001:1')),
      );
      await tester.pumpAndSettle();
      expect(find.text('3P · 1/3'), findsOneWidget);

      // Bulk mode: all -> 3/3.
      await tester.tap(
        find.byKey(const ValueKey('manage-group-mode-bilibili:BV1manage001')),
      );
      await tester.pumpAndSettle();
      await tester.tap(find.text('全部解锁'));
      await tester.pumpAndSettle();
      expect(find.text('3P · 3/3'), findsOneWidget);
      expect(
        api.rpcCalls.lastWhere((c) => c.$1 == RpcMethod.playlistPartsMode).$2['mode'],
        'all',
      );

      // Bulk mode: first_only -> 1/3.
      await tester.tap(
        find.byKey(const ValueKey('manage-group-mode-bilibili:BV1manage001')),
      );
      await tester.pumpAndSettle();
      await tester.tap(find.text('仅留 P1'));
      await tester.pumpAndSettle();
      expect(find.text('3P · 1/3'), findsOneWidget);
      expect(
        api.rpcCalls.lastWhere((c) => c.$1 == RpcMethod.playlistPartsMode).$2['mode'],
        'first_only',
      );

      // Bulk mode: none -> 0/3.
      await tester.tap(
        find.byKey(const ValueKey('manage-group-mode-bilibili:BV1manage001')),
      );
      await tester.pumpAndSettle();
      await tester.tap(find.text('全部隐藏'));
      await tester.pumpAndSettle();
      expect(find.text('3P · 0/3'), findsOneWidget);
      expect(
        api.rpcCalls.lastWhere((c) => c.$1 == RpcMethod.playlistPartsMode).$2['mode'],
        'none',
      );

      // Unlock all again and exit -> regular list shows P2 formatted title.
      await tester.tap(
        find.byKey(const ValueKey('manage-group-mode-bilibili:BV1manage001')),
      );
      await tester.pumpAndSettle();
      await tester.tap(find.text('全部解锁'));
      await tester.pumpAndSettle();
      await tester.tap(find.byKey(const Key('playlist-manage-done')));
      await tester.pumpAndSettle();

      expect(find.text('宇宙冷漠 / Off Vocal'), findsOneWidget);
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets(
    'playlist song tile [NP] pill and now-playing P1/N capsule open video parts drawer and switch to P2',
    (tester) async {
      final api = _buildApi();
      api.view = playerView(
        current: api.multiP1,
        queue: [api.multiP1],
        state: PlaybackStatus.valuePlaying,
        playWhenReady: true,
        durationMs: api.multiP1.durationMs,
      );
      addTearDown(api.closeControllers);

      await pumpApp(tester, api: api, size: const Size(430, 900));

      // Open playlist and verify [3P] badge on SongTile opens parts sheet.
      await tester.tap(find.text('综合歌单'));
      await tester.pumpAndSettle();

      final pill = find.byKey(
        const ValueKey('song-parts-bilibili:BV1manage001:1'),
      );
      expect(pill, findsOneWidget);
      expect(find.text('[3P]'), findsOneWidget);

      await tester.tap(pill);
      await tester.pumpAndSettle();
      expect(find.byKey(const Key('video-parts-sheet')), findsOneWidget);
      expect(find.text('Off Vocal'), findsOneWidget);

      // Enqueue all parts from the sheet.
      await tester.tap(find.byKey(const Key('video-parts-enqueue-all')));
      await tester.pumpAndSettle();
      expect(
        api.rpcCalls.any(
          (c) => c.$1 == 'library.batch' && c.$2['action'] == 'enqueue',
        ),
        isTrue,
      );

      // Dismiss sheet and wait for enqueue snackbar to clear the mini player bar.
      await tester.binding.handlePopRoute();
      await tester.pump(const Duration(seconds: 5));
      await tester.pumpAndSettle();
      expect(find.byKey(const Key('video-parts-sheet')), findsNothing);

      // Open full now-playing player and verify P1/3 capsule pill.
      await tester.tap(find.byKey(const Key('open-player')));
      await tester.pumpAndSettle();

      final partsPill = find.byKey(const Key('now-playing-parts-pill'));
      expect(partsPill, findsOneWidget);
      expect(find.text('P1/3'), findsOneWidget);

      // Tap P1/3 capsule -> opens parts sheet with P1 highlighted.
      await tester.tap(partsPill);
      await tester.pumpAndSettle();

      expect(find.byKey(const Key('video-parts-sheet')), findsOneWidget);
      expect(
        find.byKey(const ValueKey('video-part-current-1')),
        findsOneWidget,
      );
      expect(find.byKey(const ValueKey('video-part-item-2')), findsOneWidget);

      // Tap P2 -> immediately starts playing P2 and closes sheet.
      await tester.tap(find.byKey(const ValueKey('video-part-item-2')));
      await tester.pumpAndSettle();

      expect(api.played, contains('bilibili:BV1manage001:2'));
      expect(find.byKey(const Key('video-parts-sheet')), findsNothing);
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets(
    'playlist song menu separates local hide (no origin write) from remove',
    (tester) async {
      final api = _buildApi();
      addTearDown(api.closeControllers);

      await pumpApp(tester, api: api, size: const Size(430, 900));

      await tester.tap(find.text('综合歌单'));
      await tester.pumpAndSettle();

      expect(find.text('普通可见单曲'), findsOneWidget);

      // Long-press song to open menu in playlist context.
      await tester.longPress(
        find.byKey(const ValueKey('title-netease:100:1')),
      );
      await tester.pumpAndSettle();

      final sheetScrollable = find.descendant(
        of: find.byType(BottomSheet),
        matching: find.byType(Scrollable),
      );
      final hideTile = find.byKey(const ValueKey('song-menu-hide'));
      await tester.scrollUntilVisible(
        hideTile,
        200,
        scrollable: sheetScrollable,
      );
      await tester.pumpAndSettle();

      expect(find.text('本地隐藏（不回源）'), findsOneWidget);
      expect(find.text('从当前歌单移除'), findsOneWidget);

      // Tap local hide -> calls library.playlist.hide and refreshes list.
      await tester.tap(hideTile);
      await tester.pumpAndSettle();

      expect(
        api.rpcCalls.any(
          (c) =>
              c.$1 == RpcMethod.playlistHide &&
              c.$2['playlist_id'] == 'pl-1' &&
              (c.$2['song'] as Map<String, Object?>)['id'] == 'netease:100:1' &&
              c.$2['hidden'] == true,
        ),
        isTrue,
      );
      expect(find.text('普通可见单曲'), findsNothing);
      expect(tester.takeException(), isNull);
    },
  );
}
