import 'package:flutter/foundation.dart';
import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:zero_beat_gui/app/providers.dart';
import 'package:zero_beat_core/zero_beat_core.dart';
import 'package:zero_beat_gui/app/theme.dart';
import 'package:zero_beat_gui/features/accounts_page.dart';
import 'package:zero_beat_gui/features/web_login_page.dart';
import 'package:zero_beat_gui/features/web_login_policy.dart';

import 'full_feature_test.dart';

final policy = WebLoginPolicy(
  mobileUrl: 'https://id.example.org/mobile',
  wideUrl: 'https://example.org/',
  mobileUserAgent: 'phone',
  wideUserAgent: 'desktop',
  wideViewportOnMobile: true,
  cookieUrls: [
    'https://id.example.org',
    'https://elsewhere.invalid',
    'about:blank',
  ],
  allowedDomains: ['example.org'],
  allowedCookies: ['SESSION', 'token'],
  requiredCookie: 'SESSION',
);

void main() {
  test('same-device login only keeps the official session cookies', () {
    expect(allowedLoginNavigation(policy, policy.mobileUrl), isTrue);
    expect(allowedLoginNavigation(policy, policy.wideUrl), isTrue);
    for (final url in [
      'http://example.org/',
      'https://fakeexample.org',
      'https://example.org.evil.net',
      'https://example.org@evil.net',
    ]) {
      expect(allowedLoginNavigation(policy, url), isFalse);
    }
    expect(loginCookieUrls(policy), ['https://id.example.org']);
    expect(
      sessionCookies(policy, {
        'SESSION': 'ok',
        'token': 'yes',
        'password': 'no',
      }),
      {'SESSION': 'ok', 'token': 'yes'},
    );
    expect(sessionCookies(policy, {'token': 'missing'}), isEmpty);
    expect(sessionCookies(policy, {'SESSION': 'bad;value'}), isEmpty);
    expect(loginPageUrl(policy, phone: true), policy.mobileUrl);
    expect(loginPageUrl(policy, phone: false), policy.wideUrl);
    expect(loginUserAgent(policy, phone: true), 'phone');
    expect(loginUserAgent(policy, phone: false), 'desktop');
  });

  testWidgets('android login offers the official page before a qr code', (
    tester,
  ) async {
    debugDefaultTargetPlatformOverride = TargetPlatform.android;
    try {
      await _pumpOptions(tester);
      expect(
        tester.getTopLeft(find.byKey(const Key('login-on-device'))).dy,
        lessThan(tester.getTopLeft(find.byKey(const Key('login-qr'))).dy),
      );
      expect(find.text('在本机登录'), findsOneWidget);
    } finally {
      debugDefaultTargetPlatformOverride = null;
    }
  });

  testWidgets(
    'completed official login is submitted without showing the cookie',
    (tester) async {
      const secret = 'music-u-secret';
      final api = FeatureApi();
      addTearDown(api.closeControllers);
      debugDefaultTargetPlatformOverride = TargetPlatform.android;
      try {
        await _pumpOptions(
          tester,
          api: api,
          cookies: (_) async => {'SESSION': secret, 'password': 'hidden'},
          viewport: const Text('official-login'),
        );
        await tester.tap(find.text('在本机登录'));
        await tester.pump();
        await tester.pump(const Duration(milliseconds: 400));
        expect(find.text('official-login'), findsOneWidget);
        expect(find.textContaining(secret), findsNothing);
        await tester.pump(const Duration(seconds: 2));
        await tester.pump();
        await tester.pump();
        expect(find.textContaining(secret), findsNothing);
        final commit = api.calls.where((call) => call.$1 == 'auth.web.commit');
        expect(commit, isNotEmpty);
        final sent = Map<String, Object?>.from(
          commit.first.$2['cookies'] as Map,
        );
        expect(sent['SESSION'], secret);
        expect(sent.containsKey('password'), isFalse);
      } finally {
        debugDefaultTargetPlatformOverride = null;
      }
    },
  );
}

Future<void> _pumpOptions(
  WidgetTester tester, {
  FeatureApi? api,
  WebCookieReader? cookies,
  Widget? viewport,
}) {
  return tester.pumpWidget(
    ProviderScope(
      overrides: [coreApiProvider.overrideWithValue(api ?? FeatureApi())],
      child: MaterialApp(
        theme: buildZeroTheme(),
        home: Scaffold(
          body: LoginOptions(
            source: 'custom',
            policy: policy,
            title: '网易云',
            cookies: cookies,
            viewport: viewport,
          ),
        ),
      ),
    ),
  );
}
