import 'dart:io';
import 'package:test/test.dart';
import 'package:zero_beat_rpc/client.dart';
import 'package:zero_beat_core/zero_beat_core.dart';
import 'package:zero_beat_rpc/zero_beat_rpc.dart';
import 'client_test.dart' show FakeHost;

void main() {
  for (final platform in ['linux', 'android']) {
    test(
      'real $platform native core reconnects without starting twice and can restart after shutdown',
      () async {
        final dir = await Directory.systemTemp.createTemp(
          'zero-native-regression-',
        );
        addTearDown(() => dir.delete(recursive: true));
        final native = await NativeCore.start(
          platform: platform,
          dataDir: dir.path,
        );
        addTearDown(native.close);
        expect(native.socketPath.isNotEmpty, platform == 'android');
        if (platform == 'android') expect(native.port, 0);
        final first = await native.connect(host: FakeHost());
        final version = first.helloResult!.coreVersion;
        expect(version, isNotEmpty);
        final sources = await first.sources();
        final music = sources.singleWhere((s) => s.id == SourceID.valueNetease);
        expect(music.webLogin?.requiredCookie, 'MUSIC_U');
        expect(music.supportsTypedSearch, isTrue);
        expect(music.brand.accentHex, isNotEmpty);
        expect(
          (await first.lyricsProviders()).map((p) => p.id),
          contains('lrclib'),
        );
        final ref = TrackRef(
          source: SourceID.valueBilibili,
          externalId: 'BV1xx411c7mD',
          page: 2,
          cid: BigInt.zero,
        );
        final link = await first.openTrackLink(ref, 42);
        expect(Uri.parse(link.webUrl).queryParameters, {'p': '2', 't': '42'});
        expect(link.androidPackages, isNotEmpty);
        expect((await first.trackPolicies([ref])).single.canOpenLink, isTrue);
        await first.stop();
        expect((await first.playerState()).playWhenReady, isFalse);
        await first.close();
        final second = await native.connect(host: FakeHost());
        expect(second.connected, isTrue);
        expect(second.helloResult!.coreVersion, version);
        expect((await second.playerState()).playWhenReady, isFalse);
        await second.close();
        await native.close();
        final restarted = await NativeCore.start(
          platform: platform,
          dataDir: dir.path,
        );
        await restarted.close();
      },
      skip: Platform.environment['ZERO_BEAT_NATIVE_TEST'] != '1',
    );
  }
}
