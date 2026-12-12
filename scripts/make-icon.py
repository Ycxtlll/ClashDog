#!/usr/bin/env python3
"""Generate the ClashDog app icon set from assets/icon-source.png.

The source is a 1254x1254 RGBA illustration (orange rounded square, a border
collie puppy peeking over a white wall). We trim the transparent border, pad
back to a square, then emit:

    assets/icon-512.png … assets/icon-16.png   (PNG icon set)
    assets/favicon.ico                          (multi-size Windows icon)
    assets/icon.svg                             (SVG wrapper embedding the PNG)

Run with the bundled Python (Pillow required):

    python scripts/make-icon.py
"""

from __future__ import annotations

import base64
import io
import struct
from pathlib import Path

from PIL import Image

ROOT = Path(__file__).resolve().parent.parent
ASSETS = ROOT / "assets"
SOURCE = ASSETS / "icon-source.png"
SIZES = [512, 256, 128, 64, 48, 32, 16]
ICO_SIZES = [16, 24, 32, 48, 64, 128, 256]


def load_square() -> Image.Image:
    im = Image.open(SOURCE).convert("RGBA")
    bbox = im.getbbox()
    if bbox:
        im = im.crop(bbox)
    side = max(im.size)
    canvas = Image.new("RGBA", (side, side), (0, 0, 0, 0))
    canvas.paste(im, ((side - im.width) // 2, (side - im.height) // 2), im)
    # A 1.5% transparent margin keeps the visual weight right in small sizes.
    margin = round(side * 0.015)
    inner = canvas.crop((margin, margin, side - margin, side - margin))
    final = Image.new("RGBA", (side, side), (0, 0, 0, 0))
    final.paste(inner, (margin, margin), inner)
    return final


def main() -> None:
    square = load_square()
    ASSETS.mkdir(parents=True, exist_ok=True)

    pngs: dict[int, bytes] = {}
    for size in SIZES:
        img = square.resize((size, size), Image.LANCZOS)
        out = ASSETS / f"icon-{size}.png"
        img.save(out, "PNG", optimize=True)
        pngs[size] = out.read_bytes()
        print(f"wrote {out.relative_to(ROOT)} ({size}x{size})")

    ico_path = ASSETS / "favicon.ico"
    square.resize((256, 256), Image.LANCZOS).save(
        ico_path, format="ICO", sizes=[(s, s) for s in ICO_SIZES]
    )
    print(f"wrote {ico_path.relative_to(ROOT)} {ico_path.stat().st_size} bytes")

    # SVG wrapper: embed the 512 PNG so the vector file stays a single asset.
    b64 = base64.b64encode(pngs[512]).decode("ascii")
    svg = (
        '<svg xmlns="http://www.w3.org/2000/svg" '
        'xmlns:xlink="http://www.w3.org/1999/xlink" '
        'viewBox="0 0 512 512" width="512" height="512">\n'
        "  <title>ClashDog</title>\n"
        f'  <image width="512" height="512" '
        f'xlink:href="data:image/png;base64,{b64}"/>\n'
        "</svg>\n"
    )
    (ASSETS / "icon.svg").write_text(svg, encoding="utf-8")
    print("wrote assets/icon.svg")


if __name__ == "__main__":
    main()
