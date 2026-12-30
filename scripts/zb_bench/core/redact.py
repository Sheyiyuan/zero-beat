"""Remove credentials at the event boundary without rewriting live requests."""
from __future__ import annotations

from collections.abc import Mapping
import json
import re
from urllib.parse import unquote_plus

REDACTED = "[REDACTED]"
_HEADERS = {
    "cookie", "set-cookie", "authorization", "proxy-authorization",
    "x-auth-token", "x-api-key", "x-csrf-token",
}
_KEYS = _HEADERS | {
    "sessdata", "music_u", "bili_jct", "dedeuserid", "dedeuserid__ckmd5",
    "ac_time_value", "csrf", "token", "access_token", "refresh_token",
    "api_key", "apikey", "password", "passwd", "secret",
}
# Header values may contain spaces, semicolons and multiple credentials.
_HEADER = re.compile(
    r"(?i)(?<![\w-])(" + "|".join(_HEADERS) + r")([ \t]*[:=][ \t]*)[^\r\n]*"
)
_KEY = re.compile(r"""(?<![\w%-])["']?(?P<key>[\w%-]+)["']?[ \t]*[:=][ \t]*""")
_VALUE = re.compile(r'''"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|[^\s&;,#}]*''')
_FORM_VALUE = re.compile(r"[^\s&#]*")
_USERINFO = re.compile(r"(?i)(https?://)[^/\s?#@]+@")
_BEARER = re.compile(r"""(?i)\b(Bearer[ \t]+)[^\s,;"']+""")


def _sensitive(key) -> bool:
    return isinstance(key, str) and unquote_plus(key).strip().casefold() in _KEYS


def redact_text(text: str) -> str:
    if text.lstrip().startswith(("{", "[")):
        try:
            value = json.loads(text)
        except ValueError:
            pass
        else:
            return json.dumps(redact_value(value), ensure_ascii=False, separators=(",", ":"))
    text = _USERINFO.sub(r"\1" + REDACTED + "@", text)
    text = _HEADER.sub(r"\1\2" + REDACTED, text)
    text = _BEARER.sub(r"\1" + REDACTED, text)
    # Scan keys separately so an outer assignment (e.g. url=...) cannot
    # consume an embedded query string before its credentials are checked.
    parts = []
    offset = 0
    for key in _KEY.finditer(text):
        if key.start() < offset or not _sensitive(key["key"]):
            continue
        start = key.end()
        parts.append(text[offset:start])
        if text.startswith(("{", "["), start) and not text.startswith(REDACTED, start):
            try:
                _, offset = json.JSONDecoder().raw_decode(text, start)
            except ValueError:
                offset = len(text)
            parts.append(REDACTED)
            continue
        quoted = text.startswith(("'", '"'), start)
        form = key[0].rstrip().endswith("=") and (
            text[key.start() - 1] in "?&" if key.start() else "&" in text
        )
        value = (_FORM_VALUE if form and not quoted else _VALUE).match(text, start)
        quote = text[start] if quoted else ""
        parts.append(quote + REDACTED + quote)
        offset = value.end()
    return "".join(parts) + text[offset:]


def redact_url(url: str) -> str:
    return redact_text(url)


def redact_value(obj):
    if isinstance(obj, Mapping):
        return {key: REDACTED if _sensitive(key) else redact_value(value)
                for key, value in obj.items()}
    if isinstance(obj, (tuple, list)):
        return [redact_value(value) for value in obj]
    if isinstance(obj, bytes):
        obj = obj.decode("utf-8", errors="replace")
    return redact_text(obj) if isinstance(obj, str) else obj


def redact_headers(headers) -> dict:
    return redact_value(dict(headers))
