import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:zero_beat_core/zero_beat_core.dart';
import 'package:zero_beat_gui/app/icons.dart';
import 'package:zero_beat_gui/app/providers.dart';
import 'package:zero_beat_gui/app/theme.dart';
import 'package:zero_beat_gui/features/lyrics_page.dart';
import 'package:zero_beat_rpc/zero_beat_rpc.dart';

import 'support/fake_core.dart';
import 'support/samples.dart';

class _LyricsDisableApi extends FakeCoreApi implements CoreFeatureTransport {
  _LyricsDisableApi({required this.song});

  final Song song;
  bool disabled = false;
  final _changes = StreamController<String>.broadcast();
  final List<LyricCandidate> boundCandidates = <LyricCandidate>[];
  final List<String> unboundSongIds = <String>[];

  @override
  Stream<String> get changes => _changes.stream;

  LyricsResult _currentResult() {
    if (disabled) {
      return LyricsResult(
        lines: const [],
        offsetMs: 0,
        offsetKey: BindingScope.valuePortable,
        source: '已关闭歌词',
        bound: true,
        degraded: false,
        hasWarning: false,
        binding: LyricBinding(
          kind: BindingKind.valueNone,
          source: const SourceID(''),
          externalId: '',
          page: 0,
          cid: BigInt.zero,
          lrclibId: BigInt.zero,
          path: '',
          songId: '',
          title: '',
          artist: '',
          durationMs: 0,
          offsetMs: 0,
          boundAt: DateTime.utc(2026, 1, 1),
        ),
        bindingKind: BindingScope.valuePortable,
      );
    }
    return LyricsResult(
      lines: [
        LyricLine(
          startMs: 1000,
          endMs: 4000,
          text: '自动匹配到的第一句',
          translation: '',
          words: const [],
        ),
      ],
      offsetMs: 0,
      offsetKey: BindingScope.valueAuto,
      source: 'LRCLIB',
      bound: false,
      degraded: false,
      hasWarning: false,
      bindingKind: BindingScope.valueAuto,
    );
  }

  @override
  Future<Map<String, Object?>> featureCall(
    String method,
    Map<String, Object?> params,
  ) async {
    switch (method) {
      case 'lyrics.get':
        return _currentResult().toJson();
      case 'lyrics.candidates':
        return {'candidates': const <Object?>[]};
      case 'lyrics.bind':
        final cand = LyricCandidate.fromJson(
          Map<String, Object?>.from(params['candidate'] as Map),
        );
        boundCandidates.add(cand);
        disabled = cand.kind == BindingKind.valueNone;
        _changes.add('lyrics.changed');
        return const {};
      case 'lyrics.unbind':
        final id = params['id'] as String? ?? '';
        unboundSongIds.add(id);
        disabled = false;
        _changes.add('lyrics.changed');
        return const {};
      default:
        return const {};
    }
  }

  @override
  Future<void> closeControllers() async {
    await _changes.close();
    await super.closeControllers();
  }
}

Future<void> _pumpLyrics(
  WidgetTester tester, {
  required _LyricsDisableApi api,
  required Song song,
}) async {
  final container = ProviderContainer(
    overrides: [coreApiProvider.overrideWithValue(api)],
  );
  addTearDown(container.dispose);

  await tester.pumpWidget(
    UncontrolledProviderScope(
      container: container,
      child: MaterialApp(
        theme: buildZeroTheme(),
        home: Scaffold(body: LyricsBody(song: song)),
      ),
    ),
  );
  await tester.pumpAndSettle();
}

void main() {
  testWidgets(
    'lyrics page tune sheet disables lyrics for song and empty state restores auto lookup',
    (tester) async {
      final song = sampleSong(id: 'bilibili:BV1disable:1', title: '纯音乐');
      final api = _LyricsDisableApi(song: song);
      addTearDown(api.closeControllers);

      await _pumpLyrics(tester, api: api, song: song);
      expect(find.text('自动匹配到的第一句'), findsOneWidget);

      // Open tune sheet and disable lyrics directly from lyrics view.
      await tester.tap(find.byIcon(AppIcons.tune));
      await tester.pumpAndSettle();
      expect(find.text('关闭此曲歌词（设为无歌词）'), findsOneWidget);

      await tester.tap(find.text('关闭此曲歌词（设为无歌词）'));
      await tester.pumpAndSettle();

      expect(api.boundCandidates, hasLength(1));
      expect(api.boundCandidates.single.kind, BindingKind.valueNone);
      expect(find.text('已关闭此歌曲歌词'), findsOneWidget);
      expect(find.text('恢复自动查找'), findsOneWidget);
      expect(find.text('切换歌词来源'), findsOneWidget);
      expect(find.text('自动匹配到的第一句'), findsNothing);

      // Restore auto lookup from the disabled empty state.
      await tester.tap(find.text('恢复自动查找'));
      await tester.pumpAndSettle();

      expect(api.unboundSongIds, [song.id]);
      expect(find.text('自动匹配到的第一句'), findsOneWidget);
      expect(find.text('已关闭此歌曲歌词'), findsNothing);
    },
  );

  testWidgets(
    'lyrics source picker more-sources sheet can disable lyrics for song',
    (tester) async {
      final song = sampleSong(id: 'bilibili:BV1more:1', title: '纯音乐 2');
      final api = _LyricsDisableApi(song: song);
      addTearDown(api.closeControllers);

      await _pumpLyrics(tester, api: api, song: song);
      expect(find.text('自动匹配到的第一句'), findsOneWidget);

      // Open tune sheet -> navigate to LyricBindingBody.
      await tester.tap(find.byIcon(AppIcons.tune));
      await tester.pumpAndSettle();
      await tester.tap(find.text('更换歌词来源'));
      await tester.pumpAndSettle();

      // Open "更多来源" sheet and verify order + disable action.
      await tester.tap(find.byTooltip('更多来源'));
      await tester.pumpAndSettle();

      final disableFinder = find.text('关闭此曲歌词（设为无歌词）');
      final restoreFinder = find.text('恢复自动查找歌词');
      expect(disableFinder, findsOneWidget);
      expect(restoreFinder, findsOneWidget);
      expect(
        tester.getTopLeft(disableFinder).dy,
        lessThan(tester.getTopLeft(restoreFinder).dy),
      );

      await tester.tap(disableFinder);
      await tester.pumpAndSettle();

      expect(api.boundCandidates, hasLength(1));
      expect(api.boundCandidates.single.kind, BindingKind.valueNone);
      expect(find.text('已关闭此歌曲歌词'), findsOneWidget);
      expect(find.text('恢复自动查找'), findsOneWidget);
      expect(find.text('切换歌词来源'), findsOneWidget);
    },
  );
}
