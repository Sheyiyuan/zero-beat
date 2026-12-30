"""Local offline fixture endpoints with single byte ranges."""
from __future__ import annotations

from io import BytesIO
import re
from urllib.parse import parse_qs, urlsplit

from ..core.config import DEFAULT_MEDIA_PORT
from ..core.http_service import HTTPService, RequestHandler
from .generator import LRC, TRACKS, YRC, audio, generate_png, manifest


def byte_range(header, total):
    match = re.fullmatch(r"bytes=(\d*)-(\d*)", header.strip(), re.I)
    if not match or not any(match.groups()):
        raise ValueError("Invalid range")
    first, last = match.groups()
    if first:
        start = int(first)
        end = min(int(last), total - 1) if last else total - 1
    else:
        start, end = max(total - int(last), 0), total - 1
    if start > end:
        raise ValueError("Unsatisfiable range")
    return start, end


class _MediaHandler(RequestHandler):
    def do_GET(self):
        self.event("media.request", f"{self.command} {self.path}", method=self.command,
                   path=self.path, headers=dict(self.headers))
        url = urlsplit(self.path)
        if url.path == "/health":
            return self.respond(200, dict(ok=True, service="media-fixture", tracks=list(TRACKS)))
        if url.path == "/manifest.json":
            return self.respond(200, manifest())
        directory, _, filename = url.path[1:].partition("/")
        track, _, ext = filename.rpartition(".")
        if track in TRACKS:
            if (directory, ext) == ("audio", "wav"):
                return self._audio(track, parse_qs(url.query))
            if (directory, ext) == ("covers", "png"):
                return self.respond(200, generate_png(rgb=TRACKS[track][3]), {"Content-Type": "image/png"})
            if directory == "lyrics" and ext in ("lrc", "yrc"):
                return self.respond(200, LRC if ext == "lrc" else YRC)
        self.respond(404, {"error": "Unknown fixture"})

    do_HEAD = do_GET

    def _audio(self, track, params):
        def number(key, default, maximum):
            if key not in params:
                return default
            value = int(params[key][0])
            if not 0 <= value <= maximum:
                raise ValueError(key)
            return value

        try:
            status = number("status", 200, 599)
            if status < 200:
                raise ValueError("status")
            if status != 200:
                return self.respond(status, {"status": status})
            delay = number("delay_ms", 0, 3600000)
            chunk = number("chunk_bytes", 65536, 2**31 - 1)
            pause = number("chunk_delay_ms", 0, 3600000)
            abort = number("abort_after", None, 2**63 - 1)
        except ValueError:
            return self.respond(400, {"error": "Invalid fixture option"})

        data = audio(track)
        total = len(data)
        start, end = 0, total - 1
        if "Range" in self.headers:
            try:
                start, end = byte_range(self.headers["Range"], total)
            except ValueError:
                return self.respond(416, headers={"Content-Range": f"bytes */{total}", "Accept-Ranges": "bytes"})
            status = 206

        self.send_response(status)
        self.send_header("Content-Type", "audio/wav")
        self.send_header("Accept-Ranges", "bytes")
        if status == 206:
            self.send_header("Content-Range", f"bytes {start}-{end}/{total}")
        self.send_header("Content-Length", str(end - start + 1))
        self.end_headers()
        if self.command != "HEAD" and not self.server.stopping.wait(delay / 1000):
            self.stream(BytesIO(data[start:end + 1]), chunk_bytes=chunk, chunk_delay_ms=pause,
                        abort_after=abort)


class MediaFixtureServer(HTTPService):
    handler = _MediaHandler

    def __init__(self, host="127.0.0.1", port=DEFAULT_MEDIA_PORT, event_bus=None):
        super().__init__(host, port, event_bus)
