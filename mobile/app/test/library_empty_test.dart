import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';

import 'support/fake_core.dart';
import 'support/pump_app.dart';

void main() {
  testWidgets('empty library keeps the header and direct onboarding actions', (
    tester,
  ) async {
    final api = FakeCoreApi();
    addTearDown(api.closeControllers);
    await pumpApp(
      tester,
      api: api,
      size: const Size(800, 900),
    );

    expect(find.byKey(const Key('empty-library')), findsOneWidget);
    expect(find.text('这里还没有歌单'), findsOneWidget);
    expect(find.text('本地音乐与导入的平台歌单。'), findsOneWidget);
    expect(find.text('导入平台歌单'), findsOneWidget);
    expect(find.text('添加本地文件夹'), findsOneWidget);
    expect(find.text('新建歌单'), findsOneWidget);
    expect(find.text('示例歌曲'), findsNothing);
  });
}
