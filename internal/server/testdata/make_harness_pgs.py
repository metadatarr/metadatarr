"""Writes harness_pgs.mkv: a Matroska file with one English PGS subtitle track
of made-up captions, drawn with DejaVu Sans, for the dev harness (#104).

    python3 internal/server/testdata/make_harness_pgs.py

Needs Pillow and the DejaVu fonts. The captions are invented for the harness.
"""
import struct
from pathlib import Path

from PIL import Image, ImageDraw, ImageFont

CAPTIONS = [
    "Nobody leaves the harbour\nbefore the bell.",
    "Then ring it.",
    "The tide charts are wrong again.",
    "Mr. Aldane? The keeper wants you.",
    "Tell him I'm on my way.",
    "♪ Over the grey water ♪",
    "We have until the lamps go out.",
    "Is that a promise or a warning?",
    "Both, I'm afraid.",
    "LIGHTHOUSE KEEPER'S LOG - 1962",
    "Keep the light burning.\nWhatever happens.",
    "I will.",
]
FONT = ImageFont.truetype("/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf", 44)


def picture(text):
    """Colour indexes: 0 transparent, 1 white text, 2 black outline."""
    probe = ImageDraw.Draw(Image.new("L", (1, 1)))
    box = probe.multiline_textbbox((0, 0), text, font=FONT, align="center", stroke_width=3)
    w, h = int(box[2] - box[0]) + 8, int(box[3] - box[1]) + 8
    fill = Image.new("L", (w, h))
    ImageDraw.Draw(fill).multiline_text((4 - box[0], 4 - box[1]), text, font=FONT, fill=255, align="center")
    outline = Image.new("L", (w, h))
    ImageDraw.Draw(outline).multiline_text((4 - box[0], 4 - box[1]), text, font=FONT, fill=255, align="center",
                                           stroke_width=3, stroke_fill=255)
    rows = []
    for y in range(h):
        rows.append([1 if fill.getpixel((x, y)) > 128 else 2 if outline.getpixel((x, y)) > 128 else 0 for x in range(w)])
    return w, h, rows


def rle(rows):
    out = bytearray()
    for row in rows:
        i = 0
        while i < len(row):
            j = i
            while j < len(row) and row[j] == row[i] and j - i < 16383:
                j += 1
            n, c = j - i, row[i]
            if c != 0 and n == 1:
                out.append(c)
            elif c == 0 and n < 64:
                out += bytes([0, n])
            elif c == 0:
                out += bytes([0, 0x40 | n >> 8, n & 0xFF])
            elif n < 64:
                out += bytes([0, 0x80 | n, c])
            else:
                out += bytes([0, 0xC0 | n >> 8, n & 0xFF, c])
            i = j
        out += b"\x00\x00"
    return bytes(out)


def seg(typ, data):
    return bytes([typ]) + struct.pack(">H", len(data)) + data


def show_set(w, h, rows, number):
    x, y = (1920 - w) // 2, 1080 - 60 - h
    pcs = struct.pack(">HHBHBBBB", 1920, 1080, 0x10, number, 0x80, 0, 0, 1) + struct.pack(">HBBHH", 0, 0, 0, x, y)
    wds = bytes([1, 0]) + struct.pack(">HHHH", x, y, w, h)
    pds = bytes([0, 0]) + bytes([1, 235, 128, 128, 255, 2, 16, 128, 128, 255])
    data = rle(rows)
    # One ODS segment holds at most 65535 bytes: split the RLE data.
    first_room = 65535 - 11
    parts = [data[:first_room]] + [data[k:k + 65531] for k in range(first_room, len(data), 65531)]
    out = seg(0x16, pcs) + seg(0x17, wds) + seg(0x14, pds)
    for k, part in enumerate(parts):
        flags = (0x80 if k == 0 else 0) | (0x40 if k == len(parts) - 1 else 0)
        head = struct.pack(">HBB", 0, 0, flags)
        if k == 0:
            head += (len(data) + 4).to_bytes(3, "big") + struct.pack(">HH", w, h)
        out += seg(0x15, head + part)
    return out + seg(0x80, b"")


def clear_set(number):
    pcs = struct.pack(">HHBHBBBB", 1920, 1080, 0x10, number, 0, 0, 0, 0)
    return seg(0x16, pcs) + seg(0x17, bytes([1, 0]) + struct.pack(">HHHH", 0, 0, 1920, 200)) + seg(0x80, b"")


def ebml(id_, *data):
    idb = id_.to_bytes(4, "big").lstrip(b"\x00")
    body = b"".join(data)
    return idb + b"\x01" + len(body).to_bytes(7, "big") + body


def uint(id_, v):
    return ebml(id_, v.to_bytes(8, "big"))


def main():
    sets, at = [], 1000
    for n, text in enumerate(CAPTIONS):
        w, h, rows = picture(text)
        sets.append((at, show_set(w, h, rows, 2 * n)))
        sets.append((at + 2000, clear_set(2 * n + 1)))
        at += 2500
    blocks = [ebml(0xA3, bytes([0x81]) + struct.pack(">h", t) + b"\x80", p) for t, p in sets]
    cluster = ebml(0x1F43B675, uint(0xE7, 0), *blocks)
    tracks = ebml(0x1654AE6B, ebml(0xAE, uint(0xD7, 1), uint(0x83, 17), ebml(0x86, b"S_HDMV/PGS"), ebml(0x22B59C, b"eng")))

    def cues(cluster_pos):
        points, rel = [], len(uint(0xE7, 0))
        for (t, _), b in zip(sets, blocks):
            pos = ebml(0xB7, uint(0xF7, 1), uint(0xF1, cluster_pos), uint(0xF0, rel))
            points.append(ebml(0xBB, uint(0xB3, t), pos))
            rel += len(b)
        return ebml(0x1C53BB6B, *points)

    pos = len(tracks) + len(cues(0))
    mkv = ebml(0x1A45DFA3) + ebml(0x18538067, tracks, cues(pos), cluster)
    Path(__file__).with_name("harness_pgs.mkv").write_bytes(mkv)
    print(len(mkv), "bytes,", len(CAPTIONS), "captions")


main()
