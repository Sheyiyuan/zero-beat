import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';

import 'support/fake_core.dart';
import 'support/pump_app.dart';

void main() {
  testWidgets('discover renders clean fallback entry without Beta mark', (
    tester,
  ) async {
    final api = FakeCoreApi();
    addTearDown(api.closeControllers);
    await pumpApp(
      tester,
      api: api,
      size: const Size(800, 900),
    );

    await tester.tap(find.text('发现'));
    await tester.pumpAndSettle();

    expect(find.text('发现与电台'), findsOneWidget);
    expect(find.text('Beta'), findsNothing);
  });
}
