import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:zero_beat_core/zero_beat_core.dart';
import 'package:zero_beat_rpc/zero_beat_rpc.dart';

import '../app/chrome.dart';
import '../app/icons.dart';
import '../app/providers.dart';
import '../app/semantics_ids.dart';
import '../app/theme.dart';
import '../features/accounts_page.dart';
import '../features/downloads_page.dart';
import '../features/history_page.dart';
import '../features/navigation.dart';
import '../features/session.dart';
import '../features/settings_page.dart';
import '../features/sync_page.dart';
import '../features/version_page.dart';
import '../shared/account_status.dart';
import '../shared/playback.dart';
import '../shared/zero_toast.dart';

enum _StatusTone { normal, warning, danger }

class MinePage extends ConsumerStatefulWidget {
  const MinePage({super.key});

  @override
  ConsumerState<MinePage> createState() => _MinePageState();
}

class _MinePageState extends ConsumerState<MinePage> {
  StreamSubscription<String>? _events;
  List<SourceInfo>? _sources;
  final Map<String, bool> _seenLoggedIn = {};
  SyncStatus? _syncStatus;
  Object? _syncError;
  List<DownloadEntry>? _downloads;
  List<DownloadTask>? _downloadTasks;
  Object? _downloadError;
  bool _featuresSupported = true;

  @override
  void initState() {
    super.initState();
    final api = ref.read(coreApiProvider);
    _featuresSupported = api is CoreFeatureTransport;
    final hello = ref.read(helloProvider).result;
    for (final entry
        in hello?.accounts.entries ??
            const <MapEntry<String, AccountBrief>>[]) {
      _seenLoggedIn[entry.key] = entry.value.loggedIn;
    }
    _events = api.changes.listen((kind) {
      switch (kind) {
        case 'auth.changed':
          unawaited(_loadAccounts(refresh: false));
        case 'sync.changed':
          unawaited(_loadSync());
        case 'download.changed':
          unawaited(_loadDownloads());
        case 'all.changed':
          unawaited(_loadAccounts(refresh: false));
          unawaited(_loadSync());
          unawaited(_loadDownloads());
      }
    });
    unawaited(_loadAccounts(refresh: true));
    unawaited(_loadSync());
    unawaited(_loadDownloads());
  }

  @override
  void dispose() {
    _events?.cancel();
    super.dispose();
  }

  Future<Object?> _loadAccounts({required bool refresh}) async {
    final api = ref.read(coreApiProvider);
    if (api is! CoreFeatureTransport) return null;
    try {
      final sources = await api.accounts(refresh: refresh);
      if (!mounted) return null;
      final accounts = sources
          .where((source) => source.capabilities.names.contains('account'))
          .toList();
      for (final source in accounts) {
        if (source.user.loggedIn) _seenLoggedIn[source.id.value] = true;
      }
      setState(() => _sources = accounts);
      return null;
    } catch (error) {
      return error;
    }
  }

  Future<Object?> _loadSync() async {
    final api = ref.read(coreApiProvider);
    if (api is! CoreFeatureTransport) return null;
    try {
      final status = await api.syncStatus();
      if (!mounted) return null;
      setState(() {
        _syncStatus = status;
        _syncError = null;
      });
      return null;
    } catch (error) {
      if (!mounted) return null;
      setState(() => _syncError = error);
      return error;
    }
  }

  Future<Object?> _loadDownloads() async {
    final api = ref.read(coreApiProvider);
    if (api is! CoreFeatureTransport) return null;
    try {
      final tasks = await api.downloadTasks();
      final downloads = await api.downloads();
      if (!mounted) return null;
      setState(() {
        _downloadTasks = tasks;
        _downloads = downloads;
        _downloadError = null;
      });
      return null;
    } catch (error) {
      if (!mounted) return null;
      setState(() => _downloadError = error);
      return error;
    }
  }

  Future<void> _refresh() async {
    ref.read(noticeProvider.notifier).clear();
    final results = await Future.wait<Object?>([
      _loadAccounts(refresh: true),
      _loadSync(),
      _loadDownloads(),
    ]);
    final errors = results.whereType<Object>().toList();
    if (errors.isNotEmpty && mounted) {
      showZeroToast(
        context,
        '刷新失败：${errorText(errors.first)}',
        tone: ZeroToastTone.error,
      );
    }
  }

  ({String text, _StatusTone tone}) _accountSummary(
    List<MapEntry<String, AccountBrief>> fallback,
  ) {
    final live = _sources;
    if (live != null) {
      if (live.isEmpty) {
        return (text: '未登录，仍可播放公开内容', tone: _StatusTone.normal);
      }
      var hasExpired = false;
      final text = live
          .map((source) {
            final label = accountDisplayName(source.id.value, source.name);
            final expired =
                !source.user.loggedIn && _seenLoggedIn[source.id.value] == true;
            if (expired) hasExpired = true;
            final status = accountCompactStatus(
              loggedIn: source.user.loggedIn,
              expired: expired,
            );
            return '$label $status';
          })
          .join(' · ');
      return (
        text: text,
        tone: hasExpired ? _StatusTone.warning : _StatusTone.normal,
      );
    }
    if (fallback.isEmpty) {
      return (text: '未登录，仍可播放公开内容', tone: _StatusTone.normal);
    }
    final text = fallback
        .map((entry) {
          final label = accountDisplayName(entry.key, entry.value.name);
          final status = entry.value.loggedIn ? '已登录' : '未登录';
          return '$label $status';
        })
        .join(' · ');
    return (text: text, tone: _StatusTone.normal);
  }

  ({String text, _StatusTone tone}) get _syncSummary {
    if (!_featuresSupported) {
      return (text: '当前版本暂不支持查看同步状态', tone: _StatusTone.normal);
    }
    final status = _syncStatus;
    if (status == null) {
      return _syncError == null
          ? (text: '正在读取同步状态', tone: _StatusTone.normal)
          : (text: '无法读取同步状态，请下拉重试', tone: _StatusTone.danger);
    }
    final parts = <String>[status.auto ? '自动同步已开启' : '自动同步已关闭'];
    var tone = _StatusTone.normal;
    if (!status.configured) {
      parts.add('尚未设置同步');
    } else if (status.hasError) {
      parts.add('最近同步失败');
      tone = _StatusTone.danger;
    } else if (status.conflicts > 0) {
      parts.add('${status.conflicts} 项冲突');
      tone = _StatusTone.warning;
    } else {
      parts.add('状态正常');
    }
    return (text: parts.join(' · '), tone: tone);
  }

  ({String text, _StatusTone tone}) get _downloadSummary {
    if (!_featuresSupported) {
      return (text: '当前版本暂不支持查看下载状态', tone: _StatusTone.normal);
    }
    final downloads = _downloads;
    final tasks = _downloadTasks;
    if (downloads == null || tasks == null) {
      return _downloadError == null
          ? (text: '正在读取下载状态', tone: _StatusTone.normal)
          : (text: '无法读取下载状态，请下拉重试', tone: _StatusTone.danger);
    }
    final failed = tasks
        .where((task) => task.state == 'failed' || task.failed)
        .length;
    final count = '已下载 ${downloads.length} 首';
    return failed == 0
        ? (text: count, tone: _StatusTone.normal)
        : (text: '$count · $failed 首下载失败', tone: _StatusTone.warning);
  }

  TextStyle? _toneStyle(BuildContext context, _StatusTone tone) => switch (tone) {
    _StatusTone.normal => null,
    _StatusTone.warning => TextStyle(
      color: context.zero.warning,
      fontWeight: FontWeight.w500,
    ),
    _StatusTone.danger => TextStyle(
      color: context.zero.danger,
      fontWeight: FontWeight.w500,
    ),
  };

  @override
  Widget build(BuildContext context) {
    final hello = ref.watch(helloProvider);
    final notice = ref.watch(noticeProvider);
    final result = hello.result;
    final fallback = result?.accounts.entries.toList() ?? const [];
    final account = _accountSummary(fallback);
    final sync = _syncSummary;
    final download = _downloadSummary;

    final topInset = MediaQuery.paddingOf(context).top;
    final bottomInset = FloatingBottomInset.of(context);
    return RefreshIndicator(
      key: const Key('mine-refresh'),
      edgeOffset: topInset,
      onRefresh: _refresh,
      child: ListView(
        physics: const AlwaysScrollableScrollPhysics(),
        padding: EdgeInsets.fromLTRB(20, topInset + 12, 20, 24 + bottomInset),
        children: [
          const PageHeader(title: '我的', subtitle: '账号、下载、同步与本机偏好。'),
          const GroupLabel('内容与同步'),
          InsetGroup(
            children: [
              MergeSemantics(
                child: Semantics(
                  identifier: SemanticsIds.mineHistory,
                  child: ListTile(
                    key: const Key('mine-history-entry'),
                    title: const Text('播放记录'),
                    subtitle: const Text('最近播放、操作时间线与听歌统计'),
                    leading: const Icon(AppIcons.history),
                    trailing: const Icon(AppIcons.chevronRight, size: 18),
                    onTap: () => openHistoryPage(context),
                  ),
                ),
              ),
              MergeSemantics(
                child: Semantics(
                  identifier: SemanticsIds.mineAccounts,
                  child: ListTile(
                    key: const Key('mine-account-entry'),
                    title: const Text('账号与登录'),
                    subtitle: Text(
                      account.text,
                      key: const Key('mine-account-status'),
                      style: _toneStyle(context, account.tone),
                    ),
                    leading: const Icon(AppIcons.account),
                    trailing: const Icon(AppIcons.chevronRight, size: 18),
                    onTap: () =>
                        openFeature(context, '账号', const AccountsBody()),
                  ),
                ),
              ),
              MergeSemantics(
                child: Semantics(
                  identifier: SemanticsIds.mineDownloads,
                  child: ListTile(
                    key: const Key('mine-download-entry'),
                    title: const Text('下载管理'),
                    subtitle: Text(
                      download.text,
                      key: const Key('mine-download-status'),
                      style: _toneStyle(context, download.tone),
                    ),
                    leading: const Icon(AppIcons.download),
                    trailing: const Icon(AppIcons.chevronRight, size: 18),
                    onTap: () =>
                        openFeature(context, '下载管理', const DownloadsBody()),
                  ),
                ),
              ),
              MergeSemantics(
                child: Semantics(
                  identifier: SemanticsIds.mineSync,
                  child: ListTile(
                    key: const Key('mine-sync-entry'),
                    title: const Text('曲库同步'),
                    subtitle: Text(
                      sync.text,
                      key: const Key('mine-sync-status'),
                      style: _toneStyle(context, sync.tone),
                    ),
                    leading: const Icon(AppIcons.sync),
                    trailing: const Icon(AppIcons.chevronRight, size: 18),
                    onTap: () =>
                        openFeature(context, '曲库同步', const SyncBody()),
                  ),
                ),
              ),
            ],
          ),
          const SizedBox(height: 24),
          const GroupLabel('应用'),
          InsetGroup(
            children: [
              MergeSemantics(
                child: Semantics(
                  identifier: SemanticsIds.mineSettings,
                  child: ListTile(
                    title: const Text('设置'),
                    leading: const Icon(AppIcons.settings),
                    trailing: const Icon(AppIcons.chevronRight, size: 18),
                    onTap: () =>
                        openFeature(context, '设置', const SettingsBody()),
                  ),
                ),
              ),
              MergeSemantics(
                child: Semantics(
                  identifier: SemanticsIds.mineVersion,
                  child: ListTile(
                    key: const Key('mine-version-entry'),
                    title: const Text('版本信息'),
                    subtitle: const Text('应用版本与诊断信息'),
                    leading: const Icon(AppIcons.info),
                    trailing: const Icon(AppIcons.chevronRight, size: 18),
                    onTap: () =>
                        openFeature(context, '版本信息', const VersionBody()),
                  ),
                ),
              ),
            ],
          ),
          if (hello.error.isNotEmpty) ...[
            const SizedBox(height: 12),
            Text(hello.error, style: TextStyle(color: context.zero.danger)),
          ],
          if (notice.isNotEmpty) ...[
            const SizedBox(height: 12),
            Text(
              notice,
              key: const Key('core-notice'),
              style: TextStyle(color: context.zero.warning),
            ),
          ],
        ],
      ),
    );
  }
}
