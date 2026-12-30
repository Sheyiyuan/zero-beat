"""Small reproducible audio, cover and timed lyric fixtures."""
from __future__ import annotations

from functools import lru_cache
from io import BytesIO
import math
import struct
import wave
import zlib


def generate_wav(duration_sec=3.0, freq_hz=440.0, sample_rate=44100) -> bytes:
    buffer = BytesIO()
    with wave.open(buffer, "wb") as wav:
        wav.setparams((1, 2, sample_rate, 0, "NONE", "not compressed"))
        step = math.tau * freq_hz / sample_rate
        frames = bytearray(2 * int(duration_sec * sample_rate))
        for index in range(len(frames) // 2):
            struct.pack_into("<h", frames, index * 2, int(12000 * math.sin(step * index)))
        wav.writeframes(frames)
    return buffer.getvalue()


def generate_png(width=128, height=128, rgb=(176, 42, 82)) -> bytes:
    def chunk(kind, data):
        return struct.pack(">I", len(data)) + kind + data + struct.pack(">I", zlib.crc32(kind + data))

    header = struct.pack(">IIBBBBB", width, height, 8, 2, 0, 0, 0)
    pixels = (b"\0" + bytes(rgb) * width) * height
    return (b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", header)
            + chunk(b"IDAT", zlib.compress(pixels)) + chunk(b"IEND", b""))


LRC = "[00:00.00]Zero Beat\n[00:01.50]One two three\n"
YRC = ("[0,1500](0,750,0)Zero (750,750,0)Beat\n"
       "[1500,1500](1500,500,0)One (2000,500,0)two (2500,500,0)three\n")

TRACKS = {
    "sample-short": ("Short Tone", 3, 440.0, (176, 42, 82)),
    "sample-long": ("Long Tone", 15, 523.25, (42, 82, 176)),
    "sample-chill": ("Chill Tone", 8, 329.63, (42, 156, 132)),
}


@lru_cache(maxsize=len(TRACKS))
def audio(track_id):
    _, duration, frequency, _ = TRACKS[track_id]
    return generate_wav(duration, frequency)


def manifest():
    return [
        dict(id=key, title=title, artist="Zero Beat", duration_ms=duration * 1000,
             audio_url=f"/audio/{key}.wav", cover_url=f"/covers/{key}.png",
             lrc_url=f"/lyrics/{key}.lrc", yrc_url=f"/lyrics/{key}.yrc")
        for key, (title, duration, _, _) in TRACKS.items()
    ]
