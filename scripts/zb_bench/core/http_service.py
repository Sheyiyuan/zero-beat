"""HTTP lifecycle and byte streaming shared by the two local services."""
from __future__ import annotations

from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import socket
from threading import Event, Lock, Thread
from uuid import uuid4


class HTTPService:
    handler: type[RequestHandler]

    def __init__(self, host, port, event_bus):
        self.host = host
        self.port = port
        self.event_bus = event_bus
        self._server = None
        self._thread = None
        self._lifecycle = Lock()

    @property
    def base_url(self):
        return f"http://{self.host}:{self.port}"

    @property
    def running(self):
        return bool(self._thread and self._thread.is_alive())

    def start(self):
        with self._lifecycle:
            self._start()
        return self

    def _start(self):
        if self.running:
            return
        server = ThreadingHTTPServer((self.host, self.port), self.handler)
        server.service = self
        self.port = server.server_port
        server.stopping = Event()
        thread = Thread(target=server.serve_forever, args=(0.05,), daemon=True)
        try:
            thread.start()
        except BaseException:
            server.server_close()
            raise
        self._server, self._thread = server, thread

    def serve_forever(self):
        with self._lifecycle:
            self._start()
            thread = self._thread
        try:
            thread.join()
        finally:
            with self._lifecycle:
                if self._thread is thread:
                    self._stop()

    def stop(self):
        with self._lifecycle:
            self._stop()

    def _stop(self):
        if self._server:
            self._server.stopping.set()
            self._server.shutdown()
            self._server.server_close()
            self._thread.join()
            self._server = self._thread = None

    close = stop

    def __enter__(self):
        return self.start()

    def __exit__(self, *exc):
        self.stop()


def encode_body(body):
    if isinstance(body, bytes):
        return body, "application/octet-stream"
    if isinstance(body, str):
        return body.encode(), "text/plain; charset=utf-8"
    return json.dumps(body, ensure_ascii=False, separators=(",", ":")).encode(), "application/json"


class RequestHandler(BaseHTTPRequestHandler):
    timeout = 30

    def log_message(self, *args):
        # BaseHTTPRequestHandler's access log includes the unredacted request URI.
        pass

    def handle(self):
        self.service = self.server.service
        self.trace_id = uuid4().hex
        try:
            super().handle()
        except (ConnectionError, TimeoutError):
            self.close_connection = True

    def event(self, kind, summary, **payload):
        if self.service.event_bus is not None:
            self.service.event_bus.emit(kind, summary, payload, self.trace_id)

    def respond(self, status, body=b"", headers=None):
        data, content_type = encode_body(body)
        self.send_response(status)
        headers = headers or {}
        if not any(key.lower() == "content-type" for key in headers):
            self.send_header("Content-Type", content_type)
        for key, value in headers.items():
            if key.lower() not in ("content-length", "transfer-encoding", "connection"):
                self.send_header(key, str(value))
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        if self.command != "HEAD":
            self.wfile.write(data)

    def stream(self, source, *, chunk_bytes=65536, chunk_delay_ms=0, abort_after=None):
        sent = 0
        while not self.server.stopping.is_set():
            if abort_after is not None and sent >= abort_after:
                self.close_connection = True
                self.connection.shutdown(socket.SHUT_RDWR)
                break
            size = chunk_bytes or 65536
            if abort_after is not None:
                size = min(size, abort_after - sent)
            chunk = source.read1(size)
            if not chunk:
                break
            if sent and chunk_delay_ms and self.server.stopping.wait(chunk_delay_ms / 1000):
                break
            self.wfile.write(chunk)
            sent += len(chunk)
        return sent
