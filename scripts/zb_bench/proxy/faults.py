"""Deterministic request decisions shared by HTTP handlers and runtime clients."""
from __future__ import annotations

from copy import deepcopy
from dataclasses import dataclass, field
import re
from threading import Lock
from uuid import uuid4


@dataclass
class FaultRule:
    id: str = field(default_factory=lambda: uuid4().hex)
    name: str = ""
    description: str = ""
    enabled: bool = True
    match_host: str | None = None
    match_path: str | None = None
    match_method: str | None = None
    action: str = "status"
    status: int = 500
    headers: dict = field(default_factory=dict)
    body: bytes | str | dict = b""
    delay_ms: int = 0
    chunk_bytes: int = 8192
    chunk_delay_ms: int = 0
    abort_after_bytes: int = 16384
    times: int | None = None
    hits: int = 0
    host_or_path: bool = False

    def matches(self, method, host, path):
        if not self.enabled or (self.times is not None and self.hits >= self.times):
            return False
        if self.match_method and method.upper() != self.match_method.upper():
            return False
        checks = [_matches(pattern, value) for pattern, value in
                  ((self.match_host, host), (self.match_path, path)) if pattern]
        return any(checks) if self.host_or_path else all(checks)

    def describe(self):
        info = dict(id=self.id, name=self.name, description=self.description,
                    enabled=self.enabled, action=self.action, times=self.times, hits=self.hits)
        for key in ("match_host", "match_path", "match_method", "host_or_path"):
            value = getattr(self, key)
            if value:
                info[key] = value.pattern if isinstance(value, re.Pattern) else value
        if self.action in ("status", "json"):
            info["status"] = self.status
        elif self.action == "slow":
            info.update(chunk_bytes=self.chunk_bytes, chunk_delay_ms=self.chunk_delay_ms)
        elif self.action == "abort":
            info["abort_after_bytes"] = self.abort_after_bytes
        if self.delay_ms:
            info["delay_ms"] = self.delay_ms
        return info


def _matches(pattern, value):
    if isinstance(pattern, re.Pattern):
        return bool(pattern.search(value))
    if pattern.casefold() in value.casefold():
        return True
    try:
        return bool(re.search(pattern, value, re.I))
    except re.error:
        return False


_AUDIO = dict(match_host="bilivideo", match_path=r"/(?:media|audio)/|\.(?:wav|mp3|m4s|flac)(?:$|\?)",
              host_or_path=True)
BUILTIN_PRESETS = {
    "bili-risk-412": dict(
        description="Bilibili risk check, HTTP 412 with code -352 twice, then recover.",
        match_host=r"api\.bilibili\.com", match_path="/x/|/p/bili/", host_or_path=True,
        action="json", status=412, times=2, body={"code": -352, "message": "风控校验失败"}),
    "netease-rate-limit": dict(
        description="NetEase rate limit, HTTP 429 twice with Retry-After of 2 seconds.",
        match_host=r"music\.163\.com", match_path="/weapi/|/api/|/p/netease/", host_or_path=True,
        action="json", status=429, headers={"Retry-After": "2"}, times=2,
        body={"code": 429, "message": "rate limited"}),
    "audio-cdn-403-once": dict(
        description="Reject the first stream with HTTP 403, then pass retries through.",
        **_AUDIO, action="status", status=403, times=1),
    "audio-slow-buffer": dict(
        description="Relay audio in 8192-byte chunks with 150 ms between chunks.",
        **_AUDIO, action="slow", chunk_bytes=8192, chunk_delay_ms=150),
    "audio-mid-abort": dict(
        description="Disconnect the first audio response after 16384 bytes.",
        **_AUDIO, action="abort", abort_after_bytes=16384, times=1),
    "video-parts-fail": dict(
        description="Return HTTP 500 for video part list and view requests.",
        match_path=r"/x/(?:player/pagelist|web-interface/view)(?:$|[/?])",
        action="json", status=500, body={"code": -404, "message": "video parts unavailable"}),
}


def build_preset(name: str) -> FaultRule:
    if name not in BUILTIN_PRESETS:
        raise ValueError(f"Unknown preset: {name}")
    return FaultRule(id=name, name=name, **deepcopy(BUILTIN_PRESETS[name]))


def validate_response(status, headers):
    if type(status) is not int or not 200 <= status <= 599:
        raise ValueError("Expected an HTTP response status between 200 and 599")
    if not isinstance(headers, dict):
        raise ValueError("Expected a response header object")
    for key, value in headers.items():
        if (not isinstance(key, str) or not re.fullmatch(r"[\w-]+", key, re.ASCII)
                or not isinstance(value, (str, int)) or re.search(r"[\r\n]", str(value))):
            raise ValueError("Invalid response header")
        str(value).encode("latin-1")


class FaultEngine:
    def __init__(self, mode="passthrough"):
        self._lock = Lock()
        self._rules = {}
        self._queue = []
        self.set_mode(mode)

    @property
    def mode(self):
        with self._lock:
            return self._mode

    @property
    def dry_run_queue(self):
        with self._lock:
            return deepcopy(self._queue)

    def set_mode(self, mode):
        if mode not in ("passthrough", "dry-run"):
            raise ValueError(f"Unknown mode: {mode}")
        with self._lock:
            self._mode = mode

    def enable_preset(self, name, times=None):
        rule = build_preset(name)
        if times is not None:
            rule.times = times
        return self.add_rule(rule)

    def add_rule(self, rule):
        if rule.action not in ("status", "json", "slow", "abort", "delay_then_pass"):
            raise ValueError("Unknown fault action")
        validate_response(rule.status, rule.headers)
        if any(type(n) is not int or n < 0 for n in (rule.delay_ms, rule.chunk_bytes,
                rule.chunk_delay_ms, rule.abort_after_bytes, rule.times, rule.hits) if n is not None):
            raise ValueError("Fault counts and delays must be non-negative integers")
        with self._lock:
            self._rules[rule.id] = rule
        return rule

    def remove_rule(self, rule_id):
        with self._lock:
            return self._rules.pop(rule_id, None) is not None

    def clear_rules(self):
        with self._lock:
            self._rules.clear()

    def enqueue_dry_run(self, item):
        if not isinstance(item, dict):
            raise ValueError("Expected a scripted response object")
        response = {"status": 200, "headers": {}, "body": b"", **item}
        validate_response(response["status"], response["headers"])
        with self._lock:
            self._queue.append(deepcopy(response))

    def clear_dry_run(self):
        with self._lock:
            self._queue.clear()

    def snapshot_state(self):
        with self._lock:
            return dict(mode=self._mode, dry_run_pending=len(self._queue),
                        rules=[rule.describe() for rule in self._rules.values()])

    def match_request(self, method, host, path) -> FaultRule | dict | None:
        """Decide once under the lock. A rule copy freezes this request's hit number."""
        with self._lock:
            if self._mode == "dry-run":
                if self._queue:
                    return self._queue.pop(0)
                return dict(status=200, headers={}, body={"ok": True, "dry_run": True})
            for rule in self._rules.values():
                if rule.matches(method, host, path):
                    rule.hits += 1
                    return deepcopy(rule)
        return None
