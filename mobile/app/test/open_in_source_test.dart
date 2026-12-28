import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:zero_beat_core/zero_beat_core.dart';
import 'package:zero_beat_gui/app/providers.dart';
import 'package:zero_beat_gui/app/theme.dart';
import 'package:zero_beat_gui/features/session.dart';
import 'package:zero_beat_gui/features/song_actions.dart';
import 'package:zero_beat_gui/shared/playback.dart';
import 'package:zero_beat_rpc/zero_beat_rpc.dart';

import 'support/fake_core.dart';
import 'support/samples.dart';

const _appChannel = MethodChannel('zero_beat/app');

Widget _menuHost({
  required CoreApi api,
  required Song song,
  bool currentPlaying = false,
}) {
  return ProviderScope(
    overrides: [coreApiProvider.overrideWithValue(api)],
    child: MaterialApp(
      theme: buildZeroTheme(),
      home: Scaffold(
        body: Consumer(
          builder: (context, ref, _) {
            ref.watch(playerProvider);
            return Center(
              child: FilledButton(
                onPressed: () => showSongMenu(
                  context,
                  ref,
                  song,
                  currentPlaying: currentPlaying,
                ),
                child: const Text('打开歌曲菜单'),
              ),
            );
          },
        ),
      ),
    ),
  );
}

Future<Finder> _revealOpenSourceTile(WidgetTester tester) async {
  final openTile = find.byKey(const ValueKey('song-menu-open-source'));
  final sheetScrollable = find.descendant(
    of: find.byType(BottomSheet),
    matching: find.byType(Scrollable),
  );
  await tester.scrollUntilVisible(
    openTile,
    200,
    scrollable: sheetScrollable,
  );
  await tester.pumpAndSettle();
  return openTile;
}

void main() {
  test('neteaseSourceUrl and neteaseAppUrl handle songs and podcast programs', () {
    final neSong = Song(
      id: 'netease:186016:1',
      source: SourceID.valueNetease,
      remoteId: '186016',
      page: 1,
      partCount: 0,
      cid: BigInt.zero,
      title: '晴天',
      customTitle: '',
      artist: '周杰伦',
      album: '',
      durationMs: 269000,
      cover: '',
    );
    expect(neteaseSourceUrl(neSong), 'https://music.163.com/#/song?id=186016');
    expect(neteaseAppUrl(neSong), 'orpheus://song/186016');
    expect(canOpenInSource(neSong), isTrue);

    final programSong = Song(
      id: 'netease:program:987654:1',
      source: SourceID.valueNetease,
      remoteId: 'program:987654',
      page: 1,
      partCount: 0,
      cid: BigInt.zero,
      title: '播客单集',
      customTitle: '',
      artist: '电台主播',
      album: '',
      durationMs: 600000,
      cover: '',
    );
    expect(
      neteaseSourceUrl(programSong),
      'https://music.163.com/#/program?id=987654',
    );
    expect(neteaseAppUrl(programSong), 'orpheus://program/987654');
    expect(canOpenInSource(programSong), isTrue);

    final emptyProgram = Song(
      id: 'netease:program::1',
      source: SourceID.valueNetease,
      remoteId: 'program:   ',
      page: 1,
      partCount: 0,
      cid: BigInt.zero,
      title: '无效节目',
      customTitle: '',
      artist: '',
      album: '',
      durationMs: 0,
      cover: '',
    );
    expect(neteaseSourceUrl(emptyProgram), isNull);
    expect(neteaseAppUrl(emptyProgram), isNull);
    expect(canOpenInSource(emptyProgram), isFalse);
  });

  test('songActionsFor exposes unified 在来源打开 for bilibili, netease, and local', () {
    final bili = Song(
      id: 'bili:BV1xx411c7mD:1',
      source: SourceID.valueBilibili,
      remoteId: 'BV1xx411c7mD',
      page: 1,
      partCount: 0,
      cid: BigInt.zero,
      title: 'B 站测试',
      customTitle: '',
      artist: 'UP',
      album: '',
      durationMs: 120000,
      cover: '',
    );
    final ne = sampleSong(id: '42', source: SourceID.valueNetease, title: '网易云');
    final local = Song(
      id: 'local:m:abc:1',
      source: SourceID.valueLocal,
      remoteId: 'm:abc',
      page: 1,
      partCount: 0,
      cid: BigInt.zero,
      title: '本地曲目',
      customTitle: '',
      artist: '本地歌手',
      album: '',
      durationMs: 180000,
      cover: '',
    );

    for (final song in [bili, ne, local]) {
      final matches = songActionsFor(song).where((a) => a.id == 'open-source');
      expect(matches, hasLength(1));
      expect(matches.first.label, '在来源打开');
    }
  });

  testWidgets(
    'netease song opens via orpheus appUrl + web fallback and pauses when playing',
    (tester) async {
      final neSong = Song(
        id: 'netease:186016:1',
        source: SourceID.valueNetease,
        remoteId: '186016',
        page: 1,
        partCount: 0,
        cid: BigInt.zero,
        title: '晴天',
        customTitle: '',
        artist: '周杰伦',
        album: '',
        durationMs: 269000,
        cover: '',
      );
      final channelCalls = <MethodCall>[];
      TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
          .setMockMethodCallHandler(_appChannel, (call) async {
            channelCalls.add(call);
            return null;
          });
      addTearDown(() {
        TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
            .setMockMethodCallHandler(_appChannel, null);
      });

      final api = FakeCoreApi(
        view: playerView(
          current: neSong,
          queue: [neSong],
          state: PlaybackStatus.valuePlaying,
          positionMs: 15000,
          durationMs: 269000,
        ),
      );
      addTearDown(api.closeControllers);

      await tester.pumpWidget(_menuHost(api: api, song: neSong));
      await tester.pumpAndSettle();

      await tester.tap(find.text('打开歌曲菜单'));
      await tester.pumpAndSettle();

      final openTile = await _revealOpenSourceTile(tester);
      expect(find.text('在来源打开'), findsOneWidget);
      await tester.tap(openTile);
      await tester.pumpAndSettle();

      expect(api.pauses, 1);
      expect(channelCalls, hasLength(1));
      expect(channelCalls.first.method, 'openExternalUrl');
      final args = Map<String, Object?>.from(channelCalls.first.arguments as Map);
      expect(args['url'], 'https://music.163.com/#/song?id=186016');
      expect(args['appUrl'], 'orpheus://song/186016');
      expect(
        args['preferredPackages'],
        contains('com.netease.cloudmusic'),
      );
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets(
    'netease podcast program opens program URL without pausing unrelated playback',
    (tester) async {
      final programSong = Song(
        id: 'netease:program:987654:1',
        source: SourceID.valueNetease,
        remoteId: 'program:987654',
        page: 1,
        partCount: 0,
        cid: BigInt.zero,
        title: '深夜电台',
        customTitle: '',
        artist: '主播',
        album: '',
        durationMs: 360000,
        cover: '',
      );
      final otherSong = sampleSong(id: 'other', title: '别的歌');
      final channelCalls = <MethodCall>[];
      TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
          .setMockMethodCallHandler(_appChannel, (call) async {
            channelCalls.add(call);
            return null;
          });
      addTearDown(() {
        TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
            .setMockMethodCallHandler(_appChannel, null);
      });

      final api = FakeCoreApi(
        view: playerView(
          current: otherSong,
          queue: [otherSong],
          state: PlaybackStatus.valuePlaying,
        ),
      );
      addTearDown(api.closeControllers);

      await tester.pumpWidget(_menuHost(api: api, song: programSong));
      await tester.pumpAndSettle();

      await tester.tap(find.text('打开歌曲菜单'));
      await tester.pumpAndSettle();

      final openTile = await _revealOpenSourceTile(tester);
      await tester.tap(openTile);
      await tester.pumpAndSettle();

      expect(api.pauses, 0);
      expect(channelCalls, hasLength(1));
      final args = Map<String, Object?>.from(channelCalls.first.arguments as Map);
      expect(args['url'], 'https://music.163.com/#/program?id=987654');
      expect(args['appUrl'], 'orpheus://program/987654');
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets(
    'local song opens folder rootPath via openLocalLocation in current-playing menu without pausing',
    (tester) async {
      final localSong = Song(
        id: 'local:m:track1:1',
        source: SourceID.valueLocal,
        remoteId: 'm:track1',
        page: 1,
        partCount: 0,
        cid: BigInt.zero,
        title: '本地无损',
        customTitle: '',
        artist: '本地艺术家',
        album: '',
        durationMs: 200000,
        cover: '',
      );
      final folderPlaylist = Playlist(
        id: 'folder-music',
        source: SourceID.valueLocal,
        title: 'Music',
        kind: PlaylistKind.valueFolder,
        remoteId: '',
        count: 1,
        frozen: false,
        syncExcluded: true,
        rootPath:
            'content://com.android.externalstorage.documents/tree/primary%3AMusic',
        scanStatus: 'ready',
        hasScanError: false,
      );
      final channelCalls = <MethodCall>[];
      TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
          .setMockMethodCallHandler(_appChannel, (call) async {
            channelCalls.add(call);
            return null;
          });
      addTearDown(() {
        TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
            .setMockMethodCallHandler(_appChannel, null);
      });

      final api = FakeCoreApi(
        view: playerView(
          current: localSong,
          queue: [localSong],
          state: PlaybackStatus.valuePlaying,
        ),
      )
        ..libraryPlaylists = [folderPlaylist]
        ..librarySongs = [localSong];
      addTearDown(api.closeControllers);

      await tester.pumpWidget(
        _menuHost(api: api, song: localSong, currentPlaying: true),
      );
      await tester.pumpAndSettle();

      await tester.tap(find.text('打开歌曲菜单'));
      await tester.pumpAndSettle();

      final openTile = await _revealOpenSourceTile(tester);
      expect(find.text('在来源打开'), findsOneWidget);
      await tester.tap(openTile);
      await tester.pumpAndSettle();

      expect(api.pauses, 0);
      expect(channelCalls, hasLength(1));
      expect(channelCalls.first.method, 'openLocalLocation');
      final args = Map<String, Object?>.from(channelCalls.first.arguments as Map);
      expect(
        args['path'],
        'content://com.android.externalstorage.documents/tree/primary%3AMusic',
      );
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets(
    'local song with direct path remoteId uses localLocationOpenerOverride',
    (tester) async {
      final localSong = Song(
        id: 'local:/music/demo.flac:1',
        source: SourceID.valueLocal,
        remoteId: '/music/demo.flac',
        page: 1,
        partCount: 0,
        cid: BigInt.zero,
        title: 'Demo',
        customTitle: '',
        artist: 'Artist',
        album: '',
        durationMs: 120000,
        cover: '',
      );
      final openedPaths = <String>[];
      localLocationOpenerOverride = (path) async => openedPaths.add(path);
      addTearDown(() => localLocationOpenerOverride = null);

      final api = FakeCoreApi();
      addTearDown(api.closeControllers);

      await tester.pumpWidget(_menuHost(api: api, song: localSong));
      await tester.pumpAndSettle();

      await tester.tap(find.text('打开歌曲菜单'));
      await tester.pumpAndSettle();

      final openTile = await _revealOpenSourceTile(tester);
      await tester.tap(openTile);
      await tester.pumpAndSettle();

      expect(openedPaths, ['/music/demo.flac']);
      expect(tester.takeException(), isNull);
    },
  );
}
