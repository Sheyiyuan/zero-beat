/// Diagnostic log categories emitted by [RpcClient].
enum RpcLogKind { callError, callTimeout, callSlow, socketDrop }

/// Immutable diagnostic event from the JSON-RPC transport.
class RpcLogEvent {
  const RpcLogEvent({
    required this.kind,
    this.method = '',
    this.elapsedMs = 0,
    this.code,
    this.message = '',
  });

  final RpcLogKind kind;
  final String method;
  final int elapsedMs;
  final int? code;
  final String message;

  @override
  String toString() =>
      'RpcLogEvent(kind: $kind, method: $method, elapsedMs: $elapsedMs, '
      'code: $code, message: $message)';
}
