"""Static, same-origin resources for the DevBench inspector."""
from pathlib import Path

STATIC_DIR = Path(__file__).resolve().parent / "static"
STATIC_ASSETS = {
    "index.html": ("text/html; charset=utf-8", STATIC_DIR / "index.html"),
    "tokens.css": ("text/css; charset=utf-8", STATIC_DIR / "tokens.css"),
    "layout.css": ("text/css; charset=utf-8", STATIC_DIR / "layout.css"),
    "app.js": ("text/javascript; charset=utf-8", STATIC_DIR / "app.js"),
    "views.js": ("text/javascript; charset=utf-8", STATIC_DIR / "views.js"),
    "logo.svg": ("image/svg+xml", STATIC_DIR / "logo.svg"),
}


def read_static_asset(name: str) -> tuple[str, bytes]:
    if name not in STATIC_ASSETS:
        raise FileNotFoundError(name)
    content_type, path = STATIC_ASSETS[name]
    return content_type, path.read_bytes()


def inspector_html() -> str:
    return read_static_asset("index.html")[1].decode("utf-8")
