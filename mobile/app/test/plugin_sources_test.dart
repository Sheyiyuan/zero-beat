import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:zero_beat_core/zero_beat_core.dart';
import 'package:zero_beat_gui/app/providers.dart';
import 'package:zero_beat_gui/app/theme.dart';
import 'package:zero_beat_gui/features/accounts_page.dart';
import 'package:zero_beat_gui/features/library_actions.dart';
import 'package:zero_beat_gui/features/lyrics_page.dart';
import 'package:zero_beat_gui/shared/search_box.dart';
import 'package:zero_beat_gui/shared/sources.dart';
import 'package:zero_beat_rpc/zero_beat_rpc.dart';

import 'support/feature_api.dart';
import 'support/samples.dart';

class _PluginApi extends FeatureApi {
  _PluginApi()
    : super(
        sources: [
          sampleSource(
            id: 'studio',
            name: '工作室',
            typed: true,
            capabilities: ['search'],
            hints: ['listen.example', 'studio-audio:'],
            brand: BrandMeta(
              iconKey: 'missing',
              iconSvg: '',
              badgeText: 'S',
              accentHex: '#3268b0',
            ),
          ),
          sampleSource(
            id: 'archive',
            name: '档案馆',
            capabilities: ['remote_playlists'],
          ),
          sampleSource(id: 'live', name: '现场', capabilities: ['search']),
        ],
      );

  TrackPolicy policy = samplePolicy();
  final searches = <(String, String, int)>[];
  final typedSearchSources = <String>[];
  final lyricRequests = <(String, String)>[];
  bool poemsEnabled = true;
  String? importedFrom;

  @override
  Future<SearchView> search({
    required String keyword,
    required int page,
    String source = '',
  }) {
    searches.add((keyword, source, page));
    return super.search(keyword: keyword, page: page, source: source);
  }

  @override
  Future<Map<String, Object?>> featureCall(
    String method,
    Map<String, Object?> params,
  ) async {
    switch (method) {
      case 'search.typed':
        typedSearchSources.add(params['source'] as String);
        return TypedSearchPage(
          entries: const [],
          hasMore: false,
          warning: '',
        ).toJson();
      case 'source.track_policies':
        return {
          'policies': [policy.toJson()],
        };
      case 'lyrics.providers':
        if (failNext.remove(method)) throw StateError('加载失败');
        if (!poemsEnabled) return {'providers': []};
        return {
          'providers': [
            for (final searchable in [true, false])
              LyricProviderInfo(
                id: searchable ? 'poems' : 'disabled',
                name: searchable ? '诗歌' : '不可搜索',
                mark: 'P',
                kind: 'plugin',
                supportsSearch: searchable,
                supportsWordSync: false,
              ).toJson(),
          ],
        };
      case 'lyrics.candidates':
        final filter = params['filter'] as String;
        lyricRequests.add((params['query'] as String, filter));
        return {
          'candidates': [
            if (filter == 'poems')
              LyricCandidate(
                kind: BindingKind.valueSource,
                source: SourceID(filter),
                externalId: '42',
                page: 1,
                cid: BigInt.zero,
                lrclibId: BigInt.zero,
                path: '',
                songId: '',
                title: '诗歌候选',
                artist: '',
                durationMs: 0,
                hasSynced: false,
                known: false,
                mark: '',
              ).toJson(),
          ],
        };
      case 'library.remote':
        importedFrom = params['source'] as String;
        return {'playlists': []};
      default:
        return super.featureCall(method, params);
    }
  }
}

void main() {
  late _PluginApi api;

  setUp(() {
    api = _PluginApi();
    addTearDown(api.closeControllers);
  });

  Future<void> show(WidgetTester tester, Widget body) async {
    await tester.pumpWidget(
      ProviderScope(
        overrides: [coreApiProvider.overrideWithValue(api)],
        child: MaterialApp(
          theme: buildZeroTheme(),
          home: Consumer(
            builder: (context, ref, _) => SourceScope(
              sources: ref.watch(sourceListProvider),
              child: Scaffold(body: body),
            ),
          ),
        ),
      ),
    );
    await tester.pumpAndSettle();
  }

  test('link hints honor source IDs, schemes and host boundaries', () {
    for (final input in [
      'studio:item',
      'Studio-Audio:42',
      'm.listen.example/1',
      'https://other.example',
    ]) {
      expect(looksLikeSourceLink(input, api.sources), isTrue);
    }
    expect(looksLikeSourceLink('notlisten.example/1', api.sources), isFalse);
    expect(looksLikeSourceLink('listen.example.invalid', api.sources), isFalse);
  });

  test('reload refreshes a watched track policy with the same key', () async {
    final container = ProviderContainer(
      overrides: [coreApiProvider.overrideWithValue(api)],
    );
    addTearDown(container.dispose);
    final song = sampleSong(source: SourceID('studio'));
    final provider = trackPolicyProvider(trackKey(song));
    final subscription = container.listen(provider, (_, _) {});
    expect((await container.read(provider.future))!.supportsRelated, isTrue);

    api.policy = samplePolicy(episode: true);
    final changed = api.changes.first;
    api.emitChange('all.changed');
    await changed;
    await container.pump();
    final updated = (await container.read(provider.future))!;
    expect(updated.supportsRelated, isFalse);
    expect(updated.supportsFeedback, isFalse);
    expect(updated.canWrite, isFalse);

    subscription.close();
    await container.pump();
    expect(container.exists(provider), isFalse);
  });

  testWidgets(
    'search chips, badge fallback and typed search follow capabilities',
    (tester) async {
      await show(tester, const SearchBox());
      await tester.tap(find.byKey(const Key('search-field')));
      await tester.pumpAndSettle();
      expect(find.text('工作室'), findsOneWidget);
      expect(find.text('档案馆'), findsNothing);
      expect(find.text('S'), findsOneWidget);
      expect(
        tester.widget<Text>(find.text('S')).style?.color,
        const Color(0xff3268b0),
      );
      expect(find.text('播客'), findsOneWidget);
      await tester.tap(find.widgetWithText(ChoiceChip, '现场'));
      await tester.pumpAndSettle();
      expect(find.text('播客'), findsNothing);
      await tester.enterText(
        find.byKey(const Key('search-field')),
        'studio:42',
      );
      await tester.pumpAndSettle();
      expect(find.text('识别到链接，点击直接打开'), findsOneWidget);
    },
  );

  Future<void> selectStudio(WidgetTester tester) async {
    await show(tester, const SearchBox());
    await tester.enterText(find.byKey(const Key('search-field')), '夜航');
    await tester.pumpAndSettle();
    await tester.tap(find.widgetWithText(ChoiceChip, '工作室'));
    await tester.pumpAndSettle();
  }

  testWidgets('removing the selected source reruns the submitted search once', (
    tester,
  ) async {
    await selectStudio(tester);
    await tester.testTextInput.receiveAction(TextInputAction.search);
    await tester.pumpAndSettle();
    api.emitChange('auth.changed');
    await tester.pumpAndSettle();
    expect(api.searches, [('夜航', 'studio', 1)]);

    api.sources.removeWhere((source) => source.id.value == 'studio');
    api.failNext.add('auth.accounts');
    api.emitChange('all.changed');
    await tester.pumpAndSettle();
    expect(api.searches, hasLength(1));

    api.emitChange('all.changed');
    await tester.pumpAndSettle();
    expect(find.text('工作室'), findsNothing);
    final all = find.widgetWithText(ChoiceChip, '全部');
    expect(tester.widget<ChoiceChip>(all).selected, isTrue);
    expect(api.searches, [('夜航', 'studio', 1), ('夜航', '', 1)]);
  });

  testWidgets('removing the last typed source falls back to track search', (
    tester,
  ) async {
    await selectStudio(tester);
    await tester.tap(find.widgetWithText(ChoiceChip, '播客'));
    await tester.pumpAndSettle();
    expect(api.typedSearchSources, ['studio']);

    api.sources.removeWhere((source) => source.id.value == 'studio');
    api.emitChange('all.changed');
    await tester.pumpAndSettle();
    expect(find.text('播客'), findsNothing);
    expect(api.typedSearchSources, ['studio']);
    expect(api.searches, [('夜航', '', 1)]);
  });

  testWidgets('only remote playlist sources are offered for import', (
    tester,
  ) async {
    await show(tester, const ImportBody());
    expect(find.text('档案馆'), findsOneWidget);
    expect(find.text('工作室'), findsNothing);
    expect(api.importedFrom, 'archive');
  });

  testWidgets('non-searchable lyric providers have no filter tab', (
    tester,
  ) async {
    await show(tester, LyricBindingBody(song: sampleSong()));
    expect(find.text('全部'), findsOneWidget);
    expect(find.text('不可搜索'), findsNothing);
    await tester.tap(find.widgetWithText(ChoiceChip, '诗歌'));
    await tester.pumpAndSettle();
    expect(api.lyricRequests.last.$2, 'poems');
  });

  testWidgets('removing a lyric provider clears its candidates and filter', (
    tester,
  ) async {
    await show(tester, LyricBindingBody(song: sampleSong(title: '夜航')));
    await tester.tap(find.widgetWithText(ChoiceChip, '诗歌'));
    await tester.pumpAndSettle();
    api.emitChange('auth.changed');
    await tester.pumpAndSettle();
    expect(find.text('诗歌候选'), findsOneWidget);

    api.poemsEnabled = false;
    api.failNext.add('lyrics.providers');
    api.emitChange('all.changed');
    await tester.pumpAndSettle();
    expect(find.text('诗歌候选'), findsOneWidget);
    expect(api.lyricRequests, hasLength(2));

    api.emitChange('all.changed');
    await tester.pumpAndSettle();
    expect(find.text('诗歌'), findsNothing);
    expect(find.text('诗歌候选'), findsNothing);
    final all = find.widgetWithText(ChoiceChip, '全部');
    expect(tester.widget<ChoiceChip>(all).selected, isTrue);
    expect(api.lyricRequests, [('夜航', ''), ('夜航', 'poems'), ('夜航', '')]);
  });

  testWidgets('login without a web policy keeps QR login available', (
    tester,
  ) async {
    await show(tester, const LoginOptions(source: 'studio', title: '工作室'));
    expect(find.byKey(const Key('login-on-device')), findsNothing);
    expect(find.byKey(const Key('login-qr')), findsOneWidget);
  });
}
