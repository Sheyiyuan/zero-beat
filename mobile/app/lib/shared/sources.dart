import 'dart:convert';

import 'package:flutter/foundation.dart';
import 'package:flutter/widgets.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:zero_beat_core/zero_beat_core.dart';
import 'package:zero_beat_rpc/zero_beat_rpc.dart';

import '../app/providers.dart';

void _invalidateOnSourceChanges(Ref ref, CoreApi api) {
  final subscription = api.changes.listen((event) {
    if (event == 'all.changed' || event == 'auth.changed') ref.invalidateSelf();
  });
  ref.onDispose(subscription.cancel);
}

final sourcesProvider = FutureProvider<List<SourceInfo>>((ref) async {
  final api = ref.watch(coreApiProvider);
  if (api is! CoreFeatureTransport) return const [];
  _invalidateOnSourceChanges(ref, api);
  return api.sources();
});

final sourceListProvider = Provider<List<SourceInfo>>(
  (ref) => ref.watch(sourcesProvider).valueOrNull ?? const [],
);

final lyricProvidersProvider = FutureProvider<List<LyricProviderInfo>>((
  ref,
) async {
  final api = ref.watch(coreApiProvider);
  if (api is CoreFeatureTransport) _invalidateOnSourceChanges(ref, api);
  return api.lyricsProviders();
});

extension SourceMetadata on SourceInfo {
  String get displayName => name.trim().isEmpty ? id.value : name;
  bool has(String capability) => capabilities.names.contains(capability);
}

extension SourceLookup on List<SourceInfo> {
  SourceInfo? lookup(SourceID id) => where((s) => s.id == id).firstOrNull;

  bool supportsTypedSearch(String id) => any(
    (s) =>
        (id.isEmpty || s.id.value == id) &&
        s.has('search') &&
        s.supportsTypedSearch,
  );
}

/// Share the same registry snapshot with stateless rows, dialogs and overlays.
class SourceScope extends InheritedWidget {
  SourceScope({
    required List<SourceInfo> sources,
    required super.child,
    super.key,
  }) : _sources = {for (final s in sources) s.id: s};

  final Map<SourceID, SourceInfo> _sources;

  static SourceInfo? lookup(BuildContext context, SourceID? id) =>
      context.dependOnInheritedWidgetOfExactType<SourceScope>()?._sources[id];

  @override
  bool updateShouldNotify(SourceScope oldWidget) =>
      !mapEquals(_sources, oldWidget._sources);
}

TrackRef songRef(Song song) => TrackRef(
  source: song.source,
  externalId: song.remoteId,
  page: song.page < 1 ? 1 : song.page,
  cid: song.cid,
  extra: song.extra,
);

// Use a value key so playback snapshots don't trigger repeated lookups.
typedef TrackKey = ({
  SourceID source,
  String id,
  int page,
  BigInt cid,
  String? extraJson,
});

TrackKey trackKey(Song song) => (
  source: song.source,
  id: song.remoteId,
  page: song.page,
  cid: song.cid,
  extraJson: song.extra == null ? null : jsonEncode(song.extra),
);

final trackPolicyProvider = FutureProvider.autoDispose
    .family<TrackPolicy?, TrackKey>((ref, key) async {
      final api = ref.watch(coreApiProvider);
      if (api is! CoreFeatureTransport ||
          key.source == SourceID.valueLocal ||
          key.id.trim().isEmpty) {
        return null;
      }
      _invalidateOnSourceChanges(ref, api);
      final policies = await api.trackPolicies([
        TrackRef(
          source: key.source,
          externalId: key.id,
          page: key.page < 1 ? 1 : key.page,
          cid: key.cid,
          extra: key.extraJson == null
              ? null
              : jsonDecode(key.extraJson!) as Map<String, Object?>,
        ),
      ]);
      return policies.firstOrNull;
    });
