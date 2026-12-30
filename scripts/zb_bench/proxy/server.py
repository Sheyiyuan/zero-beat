"""HTTP forward proxy and named reverse routes for the local workbench."""
from __future__ import annotations

from http.client import HTTPConnection, HTTPException, HTTPSConnection
import re
from urllib.parse import urlsplit

from ..core.config import DEFAULT_MEDIA_PORT, DEFAULT_PROXY_PORT
from ..core.http_service import HTTPService, RequestHandler
from .faults import FaultEngine

DEFAULT_UPSTREAMS = {
    "bili": "https://api.bilibili.com",
    "netease": "https://music.163.com",
    "media": f"http://127.0.0.1:{DEFAULT_MEDIA_PORT}",
}
_HOP = {"connection", "keep-alive", "proxy-authenticate", "proxy-authorization",
        "proxy-connection", "te", "trailer", "transfer-encoding", "upgrade"}


def _end_to_end(headers):
    skip = _HOP | {key.strip().lower() for value in headers.get_all("Connection", [])
                   for key in value.split(",")}
    for name, value in headers.items():
        if name.lower() not in skip:
            yield name, value


def _endpoint(url):
    parts = urlsplit(url)
    if (parts.scheme not in ("http", "https") or not parts.hostname or parts.username is not None
            or parts.port == 0 or parts.fragment):
        raise ValueError("Expected an HTTP(S) URL without credentials or fragment")
    return parts


class _ProxyHandler(RequestHandler):
    def _target(self):
        url = urlsplit(self.path)
        if url.scheme:
            return _endpoint(self.path), url.path or "/"
        route, _, rest = url.path.removeprefix("/p/").partition("/")
        if url.path.startswith("/p/") and route in self.service.upstreams:
            base = _endpoint(self.service.upstreams[route])
            return base, base.path.rstrip("/") + "/" + rest
        return None, url.path

    def _read_body(self):
        encoding = self.headers.get("Transfer-Encoding")
        if encoding:
            if encoding.lower() != "chunked":
                raise ValueError("Unsupported transfer encoding")
            data = bytearray()
            while True:
                line = self.rfile.readline(8192)
                size = int(line.split(b";", 1)[0].strip(), 16)
                if size < 0 or not line.endswith(b"\r\n"):
                    raise ValueError("Invalid chunk")
                if not size:
                    while self.rfile.readline(8192) not in (b"", b"\r\n"):
                        pass
                    return bytes(data)
                data.extend(self.rfile.read(size))
                if self.rfile.read(2) != b"\r\n":
                    raise ValueError("Truncated chunk")
        if "Content-Length" in self.headers:
            length = int(self.headers["Content-Length"])
            if length < 0:
                raise ValueError("Invalid length")
            body = self.rfile.read(length)
            if len(body) != length:
                raise ValueError("Truncated body")
            return body
        return None

    def _reply(self, status, body, headers=None):
        self.event("proxy.response", f"HTTP {status}", status=status, headers=headers or {})
        self.respond(status, body, headers)

    def _fault(self, rule):
        self.event("proxy.fault", f"{rule.name or rule.id} #{rule.hits}",
                   rule=rule.name, rule_id=rule.id, action=rule.action, hits=rule.hits)

    def _dispatch(self):
        self.event("proxy.request", f"{self.command} {self.path}", method=self.command,
                   url=self.path, headers=dict(self.headers))
        try:
            target, path = self._target()
            url = urlsplit(self.path)
            body = self._read_body()
        except (ValueError, OverflowError):
            return self._reply(400, {"error": "Invalid HTTP request"})

        host = target.hostname if target else self.headers.get("Host", "")
        rule = self.service.fault_engine.match_request(self.command, host, url.path)
        if isinstance(rule, dict):
            self.event("proxy.dry_run", "Scripted response", status=rule["status"])
            return self._reply(rule["status"], rule["body"], rule["headers"])
        if rule and rule.action in ("status", "json"):
            self._fault(rule)
            headers = dict(rule.headers)
            if rule.action == "json" and not any(k.lower() == "content-type" for k in headers):
                headers["Content-Type"] = "application/json"
            return self._reply(rule.status, rule.body, headers)
        if target is None:
            return self._reply(404, {"error": "Unknown proxy route"})

        if url.query:
            path += "?" + url.query
        conn_class = HTTPSConnection if target.scheme == "https" else HTTPConnection
        connection = conn_class(target.hostname, target.port, timeout=self.timeout)
        try:
            try:
                connection.putrequest(self.command, path, skip_accept_encoding=True)
                for key, value in _end_to_end(self.headers):
                    if key.lower() not in ("host", "content-length"):
                        connection.putheader(key, value)
                if body is not None:
                    connection.putheader("Content-Length", str(len(body)))
                connection.endheaders(body)
                response = connection.getresponse()
            except (OSError, HTTPException, ValueError):
                return self._reply(502, {"error": "Upstream request failed"})
            with response:
                self._relay(response, rule)
        finally:
            connection.close()

    def _relay(self, response, rule):
        options = {}
        if rule:
            self._fault(rule)
            if self.server.stopping.wait(rule.delay_ms / 1000):
                return
            if rule.action == "slow":
                options.update(chunk_bytes=rule.chunk_bytes, chunk_delay_ms=rule.chunk_delay_ms)
            elif rule.action == "abort":
                options["abort_after"] = rule.abort_after_bytes
        headers = list(_end_to_end(response.headers))
        self.event("proxy.response", f"HTTP {response.status}", status=response.status,
                   headers=dict(headers))
        self.send_response_only(response.status, response.reason)
        for name, value in headers:
            if response.chunked and name.lower() == "content-length":
                continue
            self.send_header(name, value)
        # Responses are dechunked by HTTPResponse. EOF delimits unknown lengths.
        self.send_header("Connection", "close")
        self.end_headers()
        if self.command != "HEAD":
            try:
                self.stream(response, **options)
            except HTTPException:
                self.close_connection = True

    do_GET = do_HEAD = do_POST = do_PUT = do_PATCH = do_DELETE = do_OPTIONS = _dispatch


class BoundaryProxyServer(HTTPService):
    handler = _ProxyHandler

    def __init__(self, host="127.0.0.1", port=DEFAULT_PROXY_PORT, *, upstreams=None,
                 event_bus=None, fault_engine=None):
        super().__init__(host, port, event_bus)
        self.fault_engine = fault_engine if fault_engine is not None else FaultEngine()
        self.upstreams = {**DEFAULT_UPSTREAMS, **(upstreams or {})}
        for name, url in self.upstreams.items():
            if not re.fullmatch(r"[\w.-]+", name) or _endpoint(url).query:
                raise ValueError("Expected an upstream id and HTTP(S) base URL without query")
