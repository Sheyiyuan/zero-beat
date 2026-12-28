part of 'client.dart';

/// Owns a successful native start and its in-memory connection credentials.
/// Socket reconnection never starts a second native core.
class NativeCore {
  NativeCore._(
    this.port,
    this.socketPath,
    this._token,
    this.platform,
    this._stop,
  );
  final int port;
  final String socketPath;
  final String _token;
  final String platform;
  final Future<void> Function() _stop;
  bool _closed = false;

  static Future<NativeCore> start({
    required String platform,
    String dataDir = '',
    bool lock = true,
    Future<String> Function(String)? startNative,
    Future<void> Function()? stopNative,
  }) async {
    final raw = await (startNative ?? startZeroNative)(
      jsonEncode({'data_dir': dataDir, 'platform': platform, 'lock': lock}),
    );
    final body = jsonDecode(raw);
    if (body is! Map || body['ok'] != true) {
      throw RpcException(
        RpcCode.unavailable,
        body is Map ? body['message']?.toString() ?? '核心启动失败' : '核心启动失败',
        data: body is Map
            ? {
                'code': body['code'],
                if (body['pid'] != null) 'pid': body['pid'],
              }
            : {},
      );
    }
    final stop = stopNative ?? stopZeroNative;
    try {
      if (body['api'] != rpcApiVersion)
        throw RpcException(RpcCode.version, '需要升级客户端');
      final port = (body['port'] as num?)?.toInt() ?? 0;
      final socketPath = body['socket_path'] as String? ?? '';
      final token = body['token'] as String;
      final validAddress = socketPath.isEmpty
          ? port >= 1 && port <= 65535
          : platform == 'android' && socketPath.startsWith('/') && port == 0;
      if (!validAddress || token.isEmpty) throw FormatException('核心连接参数无效');
      return NativeCore._(port, socketPath, token, platform, stop);
    } catch (_) {
      await stop();
      rethrow;
    }
  }

  Future<RpcClient> connect({
    required EngineHost host,
    int queueLimit = 64,
    void Function(RpcLogEvent event)? onLog,
  }) async {
    if (_closed) throw StateError('核心已关闭');
    // The owner must stop the old engine before handing it to a new connection.
    final state = host.reportState();
    if (state.state != 'idle' || state.playbackId != null)
      throw StateError('旧播放尚未停止');
    for (var attempt = 0; ; attempt++) {
      final socket = await Socket.connect(
        socketPath.isEmpty
            ? InternetAddress.loopbackIPv4
            : InternetAddress(socketPath, type: InternetAddressType.unix),
        port,
        timeout: const Duration(seconds: 3),
      );
      final client = RpcClient(
        socket: socket,
        host: host,
        queueLimit: queueLimit,
        onLog: onLog,
      );
      try {
        await client.hello(
          token: _token,
          platform: platform,
          engineCapabilities: host.capabilities,
        );
        return client;
      } catch (error) {
        await client.close();
        // A just-closed peer may still be persisting its final snapshot.
        if (error is! RpcException ||
            error.code != RpcCode.unavailable ||
            attempt >= 9)
          rethrow;
        await Future<void>.delayed(const Duration(milliseconds: 100));
      }
    }
  }

  Future<void> close() async {
    if (_closed) return;
    _closed = true;
    await _stop();
  }
}

/// Convenience for a single connection. Use NativeCore for runtime ownership
/// and reconnecting to the same native session.
Future<CoreApi> openCore({
  required EngineHost host,
  required String platform,
  String dataDir = '',
  bool lock = true,
  Future<String> Function(String configJson)? startNative,
  Future<void> Function()? stopNative,
  int queueLimit = 64,
  void Function(RpcLogEvent event)? onLog,
}) async {
  final native = await NativeCore.start(
    platform: platform,
    dataDir: dataDir,
    lock: lock,
    startNative: startNative,
    stopNative: stopNative,
  );
  try {
    return await native.connect(
      host: host,
      queueLimit: queueLimit,
      onLog: onLog,
    );
  } catch (_) {
    await native.close();
    rethrow;
  }
}
