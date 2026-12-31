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

  String? lyricFilter;
  String? importedFrom;

  @override
  Future<Map<String, Object?>> featureCall(
    String method,
    Map<String, Object?> params,
  ) async {
    switch (method) {
      case 'lyrics.providers':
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
        lyricFilter = params['filter'] as String;
        return {'candidates': []};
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
    expect(api.lyricFilter, 'poems');
  });

  testWidgets('login without a web policy keeps QR login available', (
    tester,
  ) async {
    await show(tester, const LoginOptions(source: 'studio', title: '工作室'));
    expect(find.byKey(const Key('login-on-device')), findsNothing);
    expect(find.byKey(const Key('login-qr')), findsOneWidget);
  });
}
