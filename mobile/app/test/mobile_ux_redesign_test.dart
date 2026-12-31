import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:zero_beat_core/zero_beat_core.dart';
import 'package:zero_beat_gui/features/lyrics_page.dart';
import 'package:zero_beat_gui/features/song_actions.dart';
import 'package:zero_beat_gui/shared/playback.dart';
import 'package:zero_beat_gui/shared/player_bar.dart';
import 'package:zero_beat_rpc/zero_beat_rpc.dart';

import 'support/fake_core.dart';
import 'support/feature_api.dart';
import 'support/fake_system_volume.dart';
import 'support/pump_app.dart';
import 'support/samples.dart';

class _RedesignFeatureApi extends FakeCoreApi implements CoreFeatureTransport {
  _RedesignFeatureApi({
    super.view,
    LyricsResult? lyrics,
    CommentPage? mainComments,
    Map<String, CommentPage>? threadComments,
  }) : lyricsResult = lyrics ?? _sampleLyrics(),
       mainCommentsPage =
           mainComments ??
           CommentPage(
             comments: const [],
             page: 1,
             hasMore: false,
             notice: '',
           ),
       threadCommentPages = threadComments ?? const {};

  final _changes = StreamController<String>.broadcast();
  final LyricsResult lyricsResult;
  final CommentPage mainCommentsPage;
  final Map<String, CommentPage> threadCommentPages;

  int mainCommentCalls = 0;
  final threadCommentCalls = <String>[];

  @override
  Stream<String> get changes => _changes.stream;

  @override
  Future<Map<String, Object?>> featureCall(
    String method,
    Map<String, Object?> params,
  ) async {
    switch (method) {
      case 'auth.accounts':
        return {
          'sources': [for (final s in sampleSources()) s.toJson()],
        };
      case 'source.track_policies':
        return samplePolicies(params);
      case 'source.open_track_link':
        final ref = params['track_ref'] as Map;
        expect(ref['page'], 2);
        expect(params['position_sec'], 42);
        return ExternalLink(
          webUrl: 'https://www.bilibili.com/video/BV1xx411c7mD?p=2&t=42',
          appUrl: '',
          androidPackages: [],
          label: '视频',
        ).toJson();
      case 'lyrics.get':
        return lyricsResult.toJson();
      case 'content.comments':
        final commentId = params['comment_id'] as String?;
        if (commentId != null && commentId.isNotEmpty) {
          threadCommentCalls.add(commentId);
          final page =
              threadCommentPages[commentId] ??
              CommentPage(
                comments: const [],
                page: 1,
                hasMore: false,
                notice: '',
              );
          return page.toJson();
        }
        mainCommentCalls += 1;
        return mainCommentsPage.toJson();
      default:
        throw UnsupportedError(method);
    }
  }

  @override
  Future<void> closeControllers() async {
    await _changes.close();
    await super.closeControllers();
  }
}

LyricsResult _sampleLyrics({int count = 24, bool withTranslation = true}) {
  return LyricsResult(
    lines: [
      for (var i = 0; i < count; i++)
        LyricLine(
          startMs: i * 5000,
          endMs: 0,
          text: '第 ${i + 1} 句歌词',
          translation: withTranslation ? 'Translation $i' : '',
          words: const [],
        ),
    ],
    offsetMs: 0,
    offsetKey: BindingScope.valueAuto,
    source: 'netease',
    bound: false,
    degraded: false,
    hasWarning: false,
    bindingKind: BindingScope.valueAuto,
  );
}

Comment _sampleComment({
  required String id,
  required String author,
  required String content,
  int likes = 0,
  int replyCount = 0,
  String parentId = '',
  String rootId = '',
  CommentQuote? quoted,
  List<Comment> replies = const [],
  int authorLevel = 0,
  List<String> authorBadges = const [],
  String location = '',
  bool hot = false,
  bool pinned = false,
  bool upLiked = false,
}) {
  return Comment(
    id: id,
    author: author,
    avatar: '',
    content: content,
    likes: BigInt.from(likes),
    replyCount: replyCount,
    parentId: parentId,
    rootId: rootId,
    quoted: quoted,
    replies: replies,
    authorLevel: authorLevel,
    authorBadges: authorBadges,
    location: location,
    hot: hot,
    pinned: pinned,
    upLiked: upLiked,
  );
}

void main() {
  testWidgets(
    'full player fits 360x780 without overflow and switches cover/lyrics/queue in place',
    (tester) async {
      final song1 = sampleSong(id: 'song-1', title: '第一首示例歌曲', artist: '歌手甲');
      final song2 = sampleSong(id: 'song-2', title: '第二首示例歌曲', artist: '歌手乙');
      final api = _RedesignFeatureApi(
        view: playerView(
          current: song1,
          queue: [song1, song2],
          index: 0,
          durationMs: 180000,
          positionMs: 12000,
          state: PlaybackStatus.valuePlaying,
          playWhenReady: true,
        ),
      );
      addTearDown(api.closeControllers);

      await pumpApp(tester, api: api, size: const Size(360, 780));

      await tester.tap(find.byKey(const Key('open-player')));
      await tester.pumpAndSettle();

      expect(find.byType(NowPlayingBody), findsOneWidget);
      expect(find.byKey(const ValueKey(PlayerStage.cover)), findsWidgets);
      expect(find.byKey(const Key('now-playing-swipe')), findsOneWidget);
      expect(find.byKey(const Key('play-pause')), findsOneWidget);
      expect(tester.takeException(), isNull);

      // Cover -> Lyrics in place.
      await tester.tap(find.text('歌词'));
      await tester.pumpAndSettle();
      expect(find.byType(NowPlayingBody), findsOneWidget);
      expect(find.byKey(const ValueKey(PlayerStage.lyrics)), findsWidgets);
      expect(find.byKey(const Key('now-playing-mini-header')), findsOneWidget);
      expect(find.byType(LyricsBody), findsOneWidget);
      expect(api.pauses, 0);
      expect(tester.takeException(), isNull);

      // Lyrics -> Queue in place.
      await tester.tap(find.text('队列'));
      await tester.pumpAndSettle();
      expect(find.byType(NowPlayingBody), findsOneWidget);
      expect(find.byKey(const ValueKey(PlayerStage.queue)), findsWidgets);
      expect(find.text('待播队列 (2)'), findsOneWidget);
      expect(find.text('第二首示例歌曲'), findsOneWidget);
      expect(api.pauses, 0);
      expect(tester.takeException(), isNull);

      // Mini header returns to Cover stage in place.
      await tester.tap(find.byKey(const Key('now-playing-mini-header')));
      await tester.pumpAndSettle();
      expect(find.byKey(const ValueKey(PlayerStage.cover)), findsWidgets);
      expect(find.byKey(const Key('now-playing-swipe')), findsOneWidget);
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets('empty queue collapses PlayerBar until a track is loaded', (
    tester,
  ) async {
    final api = FakeCoreApi();
    addTearDown(api.closeControllers);

    await pumpApp(tester, api: api, size: const Size(360, 780));
    expect(find.byKey(const Key('open-player')), findsNothing);
    expect(find.byKey(const Key('play-pause')), findsNothing);

    final song = sampleSong(title: '新加载歌曲');
    api.emit(playerView(current: song, queue: [song], durationMs: 180000));
    await tester.pumpAndSettle();
    expect(find.byKey(const Key('open-player')), findsOneWidget);
    expect(find.text('新加载歌曲'), findsOneWidget);
  });

  testWidgets(
    'lyrics stage supports translation toggle, 4.5s auto-return, and multi-select copy',
    (tester) async {
      final song = sampleSong(id: 'song-lyric', title: '歌词测试');
      final api = _RedesignFeatureApi(
        view: playerView(
          current: song,
          queue: [song],
          index: 0,
          durationMs: 180000,
          positionMs: 0,
          state: PlaybackStatus.valuePlaying,
          playWhenReady: true,
        ),
        lyrics: _sampleLyrics(count: 24),
      );
      addTearDown(api.closeControllers);

      String? copiedText;
      tester.binding.defaultBinaryMessenger.setMockMethodCallHandler(
        SystemChannels.platform,
        (call) async {
          if (call.method == 'Clipboard.setData') {
            copiedText = (call.arguments as Map)['text'] as String?;
          }
          return null;
        },
      );
      addTearDown(
        () => tester.binding.defaultBinaryMessenger.setMockMethodCallHandler(
          SystemChannels.platform,
          null,
        ),
      );

      await pumpApp(tester, api: api, size: const Size(360, 780));
      await tester.tap(find.byKey(const Key('open-player')));
      await tester.pumpAndSettle();
      await tester.tap(find.text('歌词'));
      await tester.pumpAndSettle();

      // Translation toggle `[译]`.
      expect(find.text('Translation 0'), findsOneWidget);
      await tester.tap(find.text('译'));
      await tester.pumpAndSettle();
      expect(find.text('Translation 0'), findsNothing);
      await tester.tap(find.text('译'));
      await tester.pumpAndSettle();
      expect(find.text('Translation 0'), findsOneWidget);

      // Manual scroll pauses auto-follow and resumes after 4.5s of inactivity.
      expect(find.text('回到当前行'), findsNothing);
      final lyricScroll = find.descendant(
        of: find.byType(LyricsBody),
        matching: find.byType(SingleChildScrollView),
      );
      final gesture = await tester.startGesture(tester.getCenter(lyricScroll));
      await gesture.moveBy(const Offset(0, -220));
      await tester.pump(const Duration(milliseconds: 100));
      await gesture.up();
      await tester.pump();
      expect(find.text('回到当前行'), findsOneWidget);

      await tester.pump(const Duration(seconds: 3));
      expect(find.text('回到当前行'), findsOneWidget);

      await tester.pump(const Duration(milliseconds: 1600));
      await tester.pumpAndSettle();
      expect(find.text('回到当前行'), findsNothing);

      // Long-press enters multi-select and copies selected lines with translation.
      await tester.longPress(find.text('第 1 句歌词'));
      await tester.pumpAndSettle();
      expect(find.text('已选 1 句'), findsOneWidget);
      expect(find.text('复制歌词'), findsOneWidget);

      await tester.tap(find.text('第 2 句歌词'));
      await tester.pumpAndSettle();
      expect(find.text('已选 2 句'), findsOneWidget);

      await tester.tap(find.text('复制歌词'));
      await tester.pumpAndSettle();
      expect(copiedText, '第 1 句歌词\nTranslation 0\n第 2 句歌词\nTranslation 1');
      expect(find.text('已复制 2 句歌词'), findsOneWidget);
      expect(find.text('复制歌词'), findsNothing);
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets('lyrics translation toggle is hidden when lyrics have no translation', (
    tester,
  ) async {
    final song = sampleSong(id: 'song-no-tr', title: '无翻译歌曲');
    final api = _RedesignFeatureApi(
      view: playerView(
        current: song,
        queue: [song],
        index: 0,
        durationMs: 180000,
      ),
      lyrics: _sampleLyrics(count: 6, withTranslation: false),
    );
    addTearDown(api.closeControllers);

    await pumpApp(tester, api: api, size: const Size(360, 780));
    await tester.tap(find.byKey(const Key('open-player')));
    await tester.pumpAndSettle();
    await tester.tap(find.text('歌词'));
    await tester.pumpAndSettle();

    expect(find.text('第 1 句歌词'), findsOneWidget);
    expect(find.text('译'), findsNothing);
    expect(find.byTooltip('歌词校时与来源'), findsOneWidget);
    expect(tester.takeException(), isNull);
  });

  testWidgets(
    'rich comments sheet renders badges, opens in-sheet reply thread with quotes, and returns preserving state',
    (tester) async {
      final song = sampleSong(id: 'song-comment', title: '评论测试曲');
      final previewReply = _sampleComment(
        id: 'c-preview-1',
        author: '路人甲',
        content: '同感同感',
        rootId: 'c-root',
      );
      final rootComment = _sampleComment(
        id: 'c-root',
        author: '听歌的园',
        content: '副歌太好听了',
        likes: 12345,
        replyCount: 5,
        replies: [previewReply],
        authorLevel: 6,
        authorBadges: const ['VIP'],
        location: 'IP属地：北京',
        hot: true,
        pinned: true,
        upLiked: true,
      );
      final threadReply = _sampleComment(
        id: 'c-reply-1',
        author: '楼中楼回复者',
        content: '确实单曲循环了',
        rootId: 'c-root',
        parentId: 'c-prev',
        quoted: CommentQuote(
          id: 'c-prev',
          author: '被引用者',
          content: '前面说的很对',
          deleted: false,
        ),
      );
      final api = _RedesignFeatureApi(
        view: playerView(
          current: song,
          queue: [song],
          durationMs: song.durationMs,
        ),
        mainComments: CommentPage(
          comments: [rootComment],
          page: 1,
          hasMore: false,
          notice: '',
        ),
        threadComments: {
          'c-root': CommentPage(
            root: rootComment,
            comments: [threadReply],
            page: 1,
            hasMore: false,
            notice: '',
          ),
        },
      );
      addTearDown(api.closeControllers);

      await pumpApp(tester, api: api, size: const Size(390, 844));
      await tester.tap(find.byKey(const Key('open-player')));
      await tester.pumpAndSettle();

      await tester.tap(find.text('评论·相关'));
      await tester.pumpAndSettle();

      expect(api.mainCommentCalls, 1);
      expect(find.text('置顶'), findsOneWidget);
      expect(find.text('热评'), findsOneWidget);
      expect(find.text('UP主觉得很赞'), findsOneWidget);
      expect(find.text('VIP'), findsOneWidget);
      expect(find.text('LV6'), findsOneWidget);
      expect(find.text('1.2万 赞'), findsOneWidget);
      expect(
        find.textContaining('副歌太好听了', findRichText: true),
        findsOneWidget,
      );
      expect(
        find.textContaining('同感同感', findRichText: true),
        findsOneWidget,
      );
      expect(find.text('共 5 条回复 ›'), findsOneWidget);

      // Open second-level reply thread in place inside the same sheet.
      await tester.tap(find.text('共 5 条回复 ›'));
      await tester.pumpAndSettle();

      expect(api.threadCommentCalls, ['c-root']);
      expect(find.text('回复详情 (5)'), findsOneWidget);
      expect(find.text('被引用者：前面说的很对'), findsOneWidget);
      expect(
        find.textContaining('确实单曲循环了', findRichText: true),
        findsOneWidget,
      );
      expect(find.text('相关推荐'), findsOneWidget);

      // Return to main comments without refetching page 1.
      await tester.tap(find.byTooltip('返回评论列表'));
      await tester.pumpAndSettle();

      expect(find.text('回复详情 (5)'), findsNothing);
      expect(find.text('共 5 条回复 ›'), findsOneWidget);
      expect(find.text('置顶'), findsOneWidget);
      expect(api.mainCommentCalls, 1);
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets('volume overlay expands on tap and auto-hides after 3 seconds', (
    tester,
  ) async {
    final song = sampleSong();
    final api = FakeCoreApi(
      view: playerView(current: song, queue: [song], durationMs: 180000),
    );
    addTearDown(api.closeControllers);
    final system = FakeSystemVolume(volume: 10, max: 20);
    addTearDown(system.dispose);

    await pumpApp(
      tester,
      api: api,
      size: const Size(390, 844),
      systemVolume: system,
    );
    await tester.tap(find.byKey(const Key('open-player')));
    await tester.pumpAndSettle();

    expect(find.byKey(const Key('volume-overlay')), findsNothing);
    expect(find.byKey(const Key('volume-slider')), findsNothing);

    await tester.tap(find.text('音量'));
    await tester.pumpAndSettle();
    expect(find.byKey(const Key('volume-overlay')), findsOneWidget);
    expect(find.byKey(const Key('volume-slider')), findsOneWidget);

    // Still open after 2s, and interacting resets the 3s auto-hide timer.
    await tester.pump(const Duration(seconds: 2));
    expect(find.byKey(const Key('volume-overlay')), findsOneWidget);

    await tester.tap(find.byKey(const Key('volume-mute')));
    await tester.pump();
    await tester.pump(const Duration(seconds: 2));
    expect(find.byKey(const Key('volume-overlay')), findsOneWidget);

    // Auto-hides after 3s of inactivity since the last interaction.
    await tester.pump(const Duration(milliseconds: 1100));
    await tester.pumpAndSettle();
    expect(find.byKey(const Key('volume-overlay')), findsNothing);
    expect(find.byKey(const Key('volume-slider')), findsNothing);
    expect(tester.takeException(), isNull);
  });

  testWidgets(
    'paused consecutive lyric taps do not roll back on stale seek events',
    (tester) async {
      final song = sampleSong();
      final completers = <Completer<void>>[];
      final api = _DelayedSeekApi(
        completers: completers,
        view: playerView(
          current: song,
          queue: [song],
          state: PlaybackStatus.valuePaused,
          positionMs: 1000,
          durationMs: 180000,
        ),
      );
      addTearDown(api.closeControllers);

      await pumpApp(tester, api: api, size: const Size(390, 844));
      await tester.tap(find.byKey(const Key('open-player')));
      await tester.pumpAndSettle();
      await tester.tap(find.text('歌词'));
      await tester.pumpAndSettle();

      // Tap line 1 (5s), then immediately tap line 3 (15s) while seek 1 is
      // still in flight and emits a stale 5s position update.
      await tester.tap(find.text('第 2 句歌词'));
      await tester.pump();
      await tester.tap(find.text('第 4 句歌词'));
      await tester.pump();

      expect(completers.length, 1);
      api.emitPosition(5000, 180000);
      completers[0].complete();
      await tester.pump();

      // Second seek is now dispatched with the latest target (15s) and line 3
      // stays selected without snapping back to line 1.
      expect(api.seekPositions, [5000, 15000]);
      final line1Style = tester
          .widget<AnimatedDefaultTextStyle>(
            find
                .ancestor(
                  of: find.text('第 2 句歌词'),
                  matching: find.byType(AnimatedDefaultTextStyle),
                )
                .first,
          )
          .style;
      final line3Style = tester
          .widget<AnimatedDefaultTextStyle>(
            find
                .ancestor(
                  of: find.text('第 4 句歌词'),
                  matching: find.byType(AnimatedDefaultTextStyle),
                )
                .first,
          )
          .style;
      expect(line3Style.fontSize, 22);
      expect(line1Style.fontSize, 17);

      completers[1].complete();
      // Even if decoder lands slightly before the exact line boundary (14.85s),
      // the tapped line stays highlighted instead of rolling back by one line.
      api.emitPosition(14850, 180000);
      await tester.pumpAndSettle();
      final settledStyle = tester
          .widget<AnimatedDefaultTextStyle>(
            find
                .ancestor(
                  of: find.text('第 4 句歌词'),
                  matching: find.byType(AnimatedDefaultTextStyle),
                )
                .first,
          )
          .style;
      expect(settledStyle.fontSize, 22);
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets(
    'queue drag reorder updates optimistically without snapping back',
    (tester) async {
      final songs = [
        sampleSong(id: 'q-0', title: '队列首曲'),
        sampleSong(id: 'q-1', title: '队列次曲'),
        sampleSong(id: 'q-2', title: '队列末曲'),
      ];
      final moveCompleter = Completer<void>();
      final api = _DelayedMoveQueueApi(
        moveCompleter: moveCompleter,
        view: playerView(
          current: songs[0],
          queue: songs,
          index: 0,
          durationMs: 180000,
        ),
      );
      addTearDown(api.closeControllers);

      await pumpApp(tester, api: api, size: const Size(390, 844));
      await tester.tap(find.byKey(const Key('open-player')));
      await tester.pumpAndSettle();
      await tester.tap(find.text('队列'));
      await tester.pumpAndSettle();

      final list = tester.widget<ReorderableListView>(
        find.byKey(const Key('queue-list')),
      );
      list.onReorderItem!(0, 2);
      await tester.pump();

      // Immediately after drop (before moveQueue RPC finishes), the row order
      // is already updated instead of snapping back to the old order.
      final queueList = find.byKey(const Key('queue-list'));
      final yFirst = tester
          .getTopLeft(
            find.descendant(of: queueList, matching: find.text('队列首曲')),
          )
          .dy;
      final ySecond = tester
          .getTopLeft(
            find.descendant(of: queueList, matching: find.text('队列次曲')),
          )
          .dy;
      final yThird = tester
          .getTopLeft(
            find.descendant(of: queueList, matching: find.text('队列末曲')),
          )
          .dy;
      expect(ySecond, lessThan(yThird));
      expect(yThird, lessThan(yFirst));

      // Complete the RPC and emit the server snapshot.
      moveCompleter.complete();
      api.emit(
        playerView(
          current: songs[0],
          queue: [songs[1], songs[2], songs[0]],
          index: 2,
          durationMs: 180000,
        ),
      );
      await tester.pumpAndSettle();
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets(
    'volume overlay opens with live volume on first frame without 0% flash',
    (tester) async {
      final song = sampleSong();
      final api = FakeCoreApi(
        view: playerView(current: song, queue: [song], durationMs: 180000),
      );
      addTearDown(api.closeControllers);
      final system = FakeSystemVolume(volume: 12, max: 20)
        ..readDelay = const Duration(milliseconds: 50);
      addTearDown(system.dispose);

      await pumpApp(
        tester,
        api: api,
        size: const Size(390, 844),
        systemVolume: system,
      );
      await tester.tap(find.byKey(const Key('open-player')));
      await tester.pumpAndSettle();

      // Simulate a hardware volume change before opening the overlay.
      system.emit(14);
      await tester.tap(find.text('音量'));
      // Advance just past the async read so the overlay mounts on its first
      // visible frame.
      await tester.pump(const Duration(milliseconds: 60));

      expect(find.byKey(const Key('volume-overlay')), findsOneWidget);
      final slider = tester.widget<Slider>(
        find.byKey(const Key('volume-slider')),
      );
      expect(slider.value, closeTo(0.7, 0.001));
      expect(find.text('70%'), findsOneWidget);
      expect(find.text('--%'), findsNothing);
      await tester.pump(const Duration(seconds: 4));
      await tester.pumpAndSettle();
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets(
    'bilibili open-in-app action carries timestamp and pauses active playback',
    (tester) async {
      final biliSong = Song(
        id: 'bili:BV1xx411c7mD:2',
        source: SourceID.valueBilibili,
        remoteId: 'BV1xx411c7mD',
        page: 2,
        partCount: 0,
        cid: BigInt.zero,
        title: 'B 站测试 MV',
        customTitle: '',
        artist: 'UP主',
        album: '',
        durationMs: 180000,
        cover: '',
      );
      final neSong = sampleSong(
        id: '42',
        source: SourceID.valueNetease,
        title: '网易云单曲',
      );
      expect(
        songActionsFor(
          biliSong,
          policy: samplePolicy(),
        ).any((a) => a.id == 'open-source'),
        isTrue,
      );
      expect(
        songActionsFor(
          neSong,
          policy: samplePolicy(),
        ).any((a) => a.id == 'open-source'),
        isTrue,
      );

      final opened = <String>[];
      externalUrlOpenerOverride = (url) async => opened.add(url);
      addTearDown(() => externalUrlOpenerOverride = null);

      final api = _RedesignFeatureApi(
        view: playerView(
          current: biliSong,
          queue: [biliSong],
          state: PlaybackStatus.valuePlaying,
          positionMs: 42800,
          durationMs: 180000,
        ),
      );
      addTearDown(api.closeControllers);

      await pumpApp(tester, api: api, size: const Size(390, 844));
      await tester.tap(find.byKey(const Key('open-player')));
      await tester.pumpAndSettle();

      await tester.tap(find.byType(SongActions).last);
      await tester.pumpAndSettle();
      await tester.ensureVisible(find.text('在来源打开'));
      expect(find.text('在来源打开'), findsOneWidget);

      await tester.tap(find.text('在来源打开'));
      await tester.pumpAndSettle();

      expect(opened, ['https://www.bilibili.com/video/BV1xx411c7mD?p=2&t=42']);
      expect(api.pauses, 1);
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets(
    'YRC word-level lyrics interpolate per-word colors smoothly as playback advances',
    (tester) async {
      final song = sampleSong(id: 'song-yrc', title: '逐字测试');
      final yrcLyrics = LyricsResult(
        lines: [
          LyricLine(
            startMs: 1000,
            endMs: 4000,
            text: '你好世界',
            translation: '',
            words: [
              LyricWord(startMs: 1000, durationMs: 1000, text: '你好'),
              LyricWord(startMs: 2000, durationMs: 1000, text: '世界'),
            ],
          ),
          LyricLine(
            startMs: 5000,
            endMs: 8000,
            text: '下一句',
            translation: '',
            words: [
              LyricWord(startMs: 5000, durationMs: 1000, text: '下一句'),
            ],
          ),
        ],
        offsetMs: 0,
        offsetKey: BindingScope.valueAuto,
        source: 'netease',
        bound: false,
        degraded: false,
        hasWarning: false,
        bindingKind: BindingScope.valueAuto,
      );
      final api = _RedesignFeatureApi(
        view: playerView(
          current: song,
          queue: [song],
          index: 0,
          durationMs: 180000,
          positionMs: 1500,
          state: PlaybackStatus.valuePlaying,
          playWhenReady: true,
        ),
        lyrics: yrcLyrics,
      );
      addTearDown(api.closeControllers);

      await pumpApp(tester, api: api, size: const Size(360, 780));
      await tester.tap(find.byKey(const Key('open-player')));
      await tester.pumpAndSettle();
      await tester.tap(find.text('歌词'));
      // Active YRC line runs a 60fps Ticker while playing; advance frames
      // explicitly rather than calling pumpAndSettle.
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 50));
      await tester.pump();

      final yrcFinder = find.byKey(const Key('lyric-yrc-line-0'));
      expect(yrcFinder, findsOneWidget);
      expect(
        find.descendant(
          of: find.byType(LyricsBody),
          matching: find.text('你好世界'),
        ),
        findsOneWidget,
      );

      List<Color> wordColors() {
        final widget = tester.widget<Text>(yrcFinder);
        final span = widget.textSpan! as TextSpan;
        return span.children!
            .cast<TextSpan>()
            .map((child) => child.style!.color!)
            .toList();
      }

      // Around 1550ms: word 0 ("你好", 1000..2000ms) is partially illuminated;
      // word 1 ("世界", 2000..3000ms) is still at dim alpha (0.42).
      final initialColors = wordColors();
      expect(initialColors.length, 2);
      expect(initialColors[0].a, greaterThan(initialColors[1].a));
      expect(initialColors[0].a, lessThan(0.95));
      expect(initialColors[1].a, closeTo(0.42, 0.02));

      // Advance playback to 2500ms: word 0 is fully highlighted (theme primary),
      // word 1 is midway through its sweep.
      api.emitPosition(2500, 180000);
      await tester.pump();
      final themePrimary = Theme.of(
        tester.element(yrcFinder),
      ).colorScheme.primary;
      final midColors = wordColors();
      expect(midColors[0], themePrimary);
      expect(midColors[1].a, greaterThan(0.6));
      expect(midColors[1].a, lessThan(0.92));

      // Advance via local 60fps Ticker interpolation (+600ms -> 3100ms) without
      // another engine clock tick: both words reach full theme primary color.
      await tester.pump(const Duration(milliseconds: 600));
      final endColors = wordColors();
      expect(endColors[0], themePrimary);
      expect(endColors[1], themePrimary);

      expect(tester.takeException(), isNull);
    },
  );

  testWidgets(
    'plain LRC defaults to smoothFade and switches to lineSweep and plain from tune sheet',
    (tester) async {
      final song = sampleSong(id: 'song-fallback', title: '兜底测试');
      final api = _RedesignFeatureApi(
        view: playerView(
          current: song,
          queue: [song],
          index: 0,
          durationMs: 180000,
          positionMs: 2000,
          state: PlaybackStatus.valuePlaying,
          playWhenReady: true,
        ),
        lyrics: _sampleLyrics(count: 6, withTranslation: false),
      );
      addTearDown(api.closeControllers);

      await pumpApp(tester, api: api, size: const Size(360, 780));
      await tester.tap(find.byKey(const Key('open-player')));
      await tester.pumpAndSettle();
      await tester.tap(find.text('歌词'));
      // Default fallback style is smoothFade (finite progress deepening per line),
      // so pumpAndSettle completes cleanly once the active line reaches t=1.
      await tester.pumpAndSettle();

      expect(find.byKey(const Key('lyric-fade-line-0')), findsOneWidget);
      final fadeFinder = find.byKey(const Key('lyric-fade-line-0'));
      final fadeText = tester.widget<Text>(fadeFinder);
      final themePrimary = Theme.of(tester.element(fadeFinder)).colorScheme.primary;
      expect(fadeText.style?.color, themePrimary);
      expect(find.byKey(const Key('lyric-sweep-line-0')), findsNothing);
      expect(find.byKey(const Key('lyric-yrc-line-0')), findsNothing);

      // Open lyrics tune sheet and switch to lineSweep ('逐行扫色').
      await tester.tap(find.byTooltip('歌词校时与来源'));
      await tester.pumpAndSettle();
      expect(find.text('整行渐变'), findsOneWidget);
      expect(find.text('逐行扫色'), findsOneWidget);
      expect(find.text('简洁高亮'), findsOneWidget);

      await tester.tap(find.text('逐行扫色'));
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 50));

      // Active plain LRC line now renders with per-character smooth sweep.
      expect(find.byKey(const Key('lyric-sweep-line-0')), findsOneWidget);
      final sweepText = tester.widget<Text>(
        find.byKey(const Key('lyric-sweep-line-0')),
      );
      expect(sweepText.textSpan, isA<TextSpan>());
      expect((sweepText.textSpan! as TextSpan).children, isNotEmpty);

      // Switch to plain ('简洁高亮'): sweep and fade stop cleanly.
      await tester.tap(find.text('简洁高亮'));
      await tester.pumpAndSettle();
      expect(find.byKey(const Key('lyric-sweep-line-0')), findsNothing);
      expect(find.byKey(const Key('lyric-fade-line-0')), findsNothing);

      // Restore default smoothFade ('整行渐变') cleanly.
      await tester.tap(find.text('整行渐变'));
      await tester.pumpAndSettle();
      expect(find.byKey(const Key('lyric-sweep-line-0')), findsNothing);
      expect(find.byKey(const Key('lyric-fade-line-0')), findsOneWidget);
      expect(tester.takeException(), isNull);
    },
  );
}

class _DelayedSeekApi extends _RedesignFeatureApi {
  _DelayedSeekApi({required this.completers, super.view});

  final List<Completer<void>> completers;

  @override
  Future<void> seek(int positionMs) {
    seeks++;
    seekPositions.add(positionMs);
    final c = Completer<void>();
    completers.add(c);
    return c.future;
  }
}

class _DelayedMoveQueueApi extends FakeCoreApi {
  _DelayedMoveQueueApi({required this.moveCompleter, super.view});

  final Completer<void> moveCompleter;

  @override
  Future<void> moveQueue(int index, int delta) => moveCompleter.future;
}
