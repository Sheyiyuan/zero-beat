"""Shared, redacted activity stream for the workbench."""
from __future__ import annotations

from collections import deque
from collections.abc import Mapping
from copy import deepcopy
from datetime import datetime, timezone
import json
import logging
import os
from pathlib import Path
from threading import Lock
from typing import Callable

from .config import STATE_DIR
from .redact import redact_text, redact_value

TIMELINE_PATH = STATE_DIR / "timeline.jsonl"


def _records(stream):
    for line in stream:
        try:
            item = json.loads(line)
        except ValueError:
            continue  # A previous process may have stopped in the middle of a write.
        if isinstance(item, dict) and type(item.get("seq")) is int:
            yield item


def read_from_disk(path, limit=50, kind_prefix=None) -> list[dict]:
    try:
        with Path(path).open("rb") as stream:
            records = (item for item in _records(stream)
                       if not kind_prefix or item.get("kind", "").startswith(kind_prefix))
            return list(deque(records, maxlen=max(0, limit)))
    except FileNotFoundError:
        return []


def _lock_writer(stream):
    # Standalone media and proxy processes may share a timeline.
    if os.name == "posix":
        import fcntl
        fcntl.flock(stream, fcntl.LOCK_EX)


class EventBus:
    read_from_disk = staticmethod(read_from_disk)

    def __init__(self, timeline_path=TIMELINE_PATH):
        self.timeline_path = Path(timeline_path)
        self._lock = Lock()
        self._events = deque(maxlen=2000)
        self._callbacks = []
        self._seq = self._offset = 0
        self._last_line = b""
        if self.timeline_path.exists():
            with self.timeline_path.open("rb") as stream:
                _lock_writer(stream)
                self._sync(stream)

    def _sync(self, stream):
        end = stream.seek(0, os.SEEK_END)
        # Another writer may have cleared and regrown the file past our offset.
        if self._offset and self._offset <= end:
            stream.seek(self._offset - len(self._last_line))
            if not self._last_line or stream.read(len(self._last_line)) != self._last_line:
                stream.seek(0)
        else:
            stream.seek(0)
        for item in _records(stream):
            self._seq = max(self._seq, item["seq"])
        self._offset = stream.tell()

    def subscribe(self, callback: Callable[[dict], None]) -> Callable[[], None]:
        with self._lock:
            self._callbacks.append(callback)
        return lambda: self.unsubscribe(callback)

    def unsubscribe(self, callback):
        with self._lock:
            if callback in self._callbacks:
                self._callbacks.remove(callback)

    def emit(self, kind, summary, payload=None, trace_id="") -> dict:
        if payload is not None and not isinstance(payload, Mapping):
            raise TypeError("Event payload must be a mapping")
        safe = dict(kind=redact_text(kind), trace_id=redact_text(trace_id),
                    summary=redact_text(summary), payload=redact_value(payload or {}))
        with self._lock:
            self.timeline_path.parent.mkdir(parents=True, exist_ok=True)
            with self.timeline_path.open("a+b") as stream:
                _lock_writer(stream)
                self._sync(stream)
                event = dict(seq=self._seq + 1, ts=datetime.now(timezone.utc).isoformat(), **safe)
                line = json.dumps(event, ensure_ascii=False, separators=(",", ":"), allow_nan=False)
                if self._offset:
                    stream.seek(-1, os.SEEK_END)
                    if stream.read(1) != b"\n":
                        stream.write(b"\n")
                self._last_line = (line + "\n").encode("utf-8")
                stream.write(self._last_line)
                self._offset = stream.tell()
                self._seq = event["seq"]
            self._events.append(event)
            callbacks = tuple(self._callbacks)
        for callback in callbacks:
            try:
                callback(deepcopy(event))
            except Exception:
                logging.warning("Event subscriber failed for sequence %d", event["seq"])
        return deepcopy(event)

    def list_events(self, limit=50, kind_prefix=None, since_seq=0):
        with self._lock:
            matches = (item for item in self._events if item["seq"] > since_seq
                       and (not kind_prefix or item["kind"].startswith(kind_prefix)))
            return deepcopy(list(deque(matches, maxlen=max(0, limit))))

    def clear(self):
        with self._lock:
            if self.timeline_path.exists():
                with self.timeline_path.open("a+b") as stream:
                    _lock_writer(stream)
                    stream.truncate(0)
            self._events.clear()
            self._offset = 0
            self._last_line = b""
