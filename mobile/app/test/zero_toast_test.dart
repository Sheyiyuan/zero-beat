import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:zero_beat_gui/app/chrome.dart';
import 'package:zero_beat_gui/app/icons.dart';
import 'package:zero_beat_gui/app/theme.dart';
import 'package:zero_beat_gui/shared/player_bar.dart';
import 'package:zero_beat_gui/shared/zero_toast.dart';

void main() {
  for (final brightness in Brightness.values) {
    testWidgets(
      'error/warning mount in top ZeroBannerHost and info mounts as centered bottom pill (${brightness.name})',
      (tester) async {
        late BuildContext captured;
        await tester.pumpWidget(
          MaterialApp(
            theme: buildZeroTheme(brightness: brightness),
            builder: (context, child) => ZeroBannerHost(child: child!),
            home: Scaffold(
              body: FloatingBottomInset(
                bottom: PlayerBar.floatingHeight,
                child: Column(
                  mainAxisAlignment: MainAxisAlignment.end,
                  children: [
                    Builder(
                      builder: (context) {
                        captured = context;
                        return const SizedBox.shrink();
                      },
                    ),
                    const PlayerCard(child: SizedBox(height: 56)),
                  ],
                ),
              ),
            ),
          ),
        );

        final screenWidth = tester.getSize(find.byType(Scaffold)).width;
        final playerRect = tester.getRect(find.byType(PlayerCard));

        // 1. Error & warning mount in top ZeroBannerHost with zero bottom overlap.
        for (final tone in [ZeroToastTone.error, ZeroToastTone.warning]) {
          var actionTapped = false;
          showZeroToast(
            captured,
            '顶部提示-${tone.name}',
            tone: tone,
            action: SnackBarAction(
              label: '重试',
              onPressed: () => actionTapped = true,
            ),
          );
          await tester.pump();
          await tester.pump(const Duration(milliseconds: 250));

          final banner = find.byKey(const Key('zero-top-banner'));
          expect(banner, findsOneWidget);
          expect(find.byType(SnackBar), findsNothing);
          expect(find.byIcon(AppIcons.alert), findsOneWidget);
          expect(find.text('顶部提示-${tone.name}'), findsOneWidget);

          final bannerRect = tester.getRect(banner);
          expect(bannerRect.top, lessThan(80));
          expect(bannerRect.bottom, lessThan(playerRect.top));

          await tester.tap(find.text('重试'));
          await tester.pumpAndSettle();
          expect(actionTapped, isTrue);
          expect(banner, findsNothing);
        }

        // 2. Rapid consecutive messages replace instantly with zero stacking.
        showZeroToast(captured, '错误一', tone: ZeroToastTone.error);
        await tester.pump();
        await tester.pump(const Duration(milliseconds: 60));
        showZeroToast(captured, '错误二', tone: ZeroToastTone.warning);
        await tester.pumpAndSettle();
        expect(find.byKey(const Key('zero-top-banner')), findsOneWidget);
        expect(find.text('错误一'), findsNothing);
        expect(find.text('错误二'), findsOneWidget);

        // 3. Swipe-up dismisses top banner.
        await tester.drag(
          find.byKey(const Key('zero-top-banner')),
          const Offset(0, -120),
        );
        await tester.pumpAndSettle();
        expect(find.byKey(const Key('zero-top-banner')), findsNothing);

        // 4. Swipe-horizontal dismisses top banner.
        showZeroToast(captured, '可横向滑走', tone: ZeroToastTone.error);
        await tester.pumpAndSettle();
        await tester.drag(
          find.byKey(const Key('zero-top-banner')),
          const Offset(300, 0),
        );
        await tester.pumpAndSettle();
        expect(find.byKey(const Key('zero-top-banner')), findsNothing);

        // 5. Auto-dismisses after 4.5s.
        showZeroToast(captured, '自动关闭测试', tone: ZeroToastTone.warning);
        await tester.pumpAndSettle();
        expect(find.byKey(const Key('zero-top-banner')), findsOneWidget);
        await tester.pump(const Duration(milliseconds: 4600));
        await tester.pumpAndSettle();
        expect(find.byKey(const Key('zero-top-banner')), findsNothing);

        // 6. Info mounts as compact centered borderless bottom pill above PlayerBar.
        var undoTapped = false;
        showZeroToast(
          captured,
          '已加入播放队列',
          action: SnackBarAction(
            label: '撤销',
            onPressed: () => undoTapped = true,
          ),
        );
        await tester.pumpAndSettle();

        final snackBar = tester.widget<SnackBar>(find.byType(SnackBar));
        expect(snackBar.backgroundColor, Colors.transparent);
        expect(snackBar.elevation, 0);
        expect(
          snackBar.margin,
          const EdgeInsets.fromLTRB(
            16,
            0,
            16,
            PlayerBar.floatingHeight + 8,
          ),
        );

        final pillFinder = find.byKey(const Key('zero-info-pill'));
        expect(pillFinder, findsOneWidget);
        final pillMaterial = tester.widget<Material>(pillFinder);
        final pillShape = pillMaterial.shape! as RoundedRectangleBorder;
        expect(pillShape.borderRadius, BorderRadius.circular(20));
        expect(pillShape.side, BorderSide.none);
        final pillRect = tester.getRect(pillFinder);
        expect(pillRect.width, lessThan(screenWidth * 0.8));
        expect(pillRect.center.dx, closeTo(screenWidth / 2, 1.0));
        expect(find.byIcon(AppIcons.alert), findsNothing);

        await tester.tap(find.text('撤销'));
        await tester.pumpAndSettle();
        expect(undoTapped, isTrue);
      },
    );
  }

  testWidgets('error/warning gracefully fall back to SnackBar without ZeroBannerHost', (
    tester,
  ) async {
    late BuildContext captured;
    await tester.pumpWidget(
      MaterialApp(
        theme: buildZeroTheme(),
        home: Scaffold(
          body: Builder(
            builder: (context) {
              captured = context;
              return const SizedBox.shrink();
            },
          ),
        ),
      ),
    );

    showZeroToast(captured, '降级错误提示', tone: ZeroToastTone.error);
    await tester.pumpAndSettle();
    expect(find.widgetWithText(SnackBar, '降级错误提示'), findsOneWidget);
    expect(find.byIcon(AppIcons.alert), findsOneWidget);
  });
}
