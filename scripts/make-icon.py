# -*- coding: utf-8 -*-
"""ClashDog icon generator — Border Collie puppy peeking over a wall.

A geometric black-and-white border collie head (blaze, folded ears, amber
eyes) peeking over a deep-indigo wall with a coping strip, two white paws
draped over the edge — on the blue→violet rounded-square gradient.
Drawn at 4× supersampling (2048px) then downscaled.

Outputs (assets/):
  icon.svg            hand-authored vector twin of the raster design
  icon-512/256/128/64/48/32/16.png
  favicon.ico         16/24/32/48/64/128/256 multi-size

Usage:
  python scripts/make-icon.py [--out assets]
"""
import argparse
import os

import numpy as np
from PIL import Image, ImageDraw

SS = 4                 # supersample factor
SIZE = 512 * SS        # drawing canvas (2048)

# palette
C_TOP = np.array([37, 99, 235], dtype=np.float64)     # blue-600
C_BOT = np.array([124, 58, 237], dtype=np.float64)    # violet-600
WHITE = (248, 250, 252)        # slate-50  — coat
INK = (30, 27, 75)             # indigo-950 — mask/ears/nose
FOLD = (64, 58, 140)           # ear-fold crease
AMBER = (251, 191, 36)         # amber-400 — eyes
WALL = (38, 32, 87)            # deep indigo wall
COPING = (52, 45, 115)         # wall coping strip

R_CORNER = 450                 # rounded-square radius (22%)

# geometry (2048-space) ------------------------------------------------------
HEAD_C = (1024, 1010)
HEAD_RX, HEAD_RY = 400, 470
WALL_TOP = 1380
COPING_H = 60
EAR_L = [(612, 478), (556, 846), (872, 672)]
EAR_R = [(1436, 478), (1492, 846), (1176, 672)]
CREASE_L = ((628, 545), (676, 706))
CREASE_R = ((1420, 545), (1372, 706))
PATCH_L = (800, 890, 140, 230)   # cx, cy, rx, ry — dark face mask
PATCH_R = (1248, 890, 140, 230)
EYE_L, EYE_R = (812, 935), (1236, 935)
EYE_R_R = 46
NOSE = [(952, 1180), (1096, 1180), (1024, 1284)]
MOUTH_LINE = ((1024, 1276), (1024, 1316))
MOUTH_ARC = [972, 1284, 1076, 1356]
PAW_L = [762, 1306, 942, 1662]   # x0, y0, x1, y1
PAW_R = [1106, 1306, 1286, 1662]
PAW_RADIUS = 84
PAW_OUTLINE = 16
TOES_L = [((822, 1576), (822, 1652)), ((882, 1576), (882, 1652))]
TOES_R = [((1166, 1576), (1166, 1652)), ((1226, 1576), (1226, 1652))]


def render() -> Image.Image:
    # full-bleed diagonal gradient (rounded alpha applied at the end)
    xs = np.linspace(0.0, 1.0, SIZE)[None, :]
    ys = np.linspace(0.0, 1.0, SIZE)[:, None]
    t = (xs + ys) / 2.0
    grad = C_TOP[None, None, :] * (1.0 - t[..., None]) + C_BOT[None, None, :] * t[..., None]
    img = Image.fromarray(grad.astype(np.uint8), "RGB").convert("RGBA")
    d = ImageDraw.Draw(img)

    # ears behind the head
    d.polygon(EAR_L, fill=INK)
    d.polygon(EAR_R, fill=INK)

    # head
    d.ellipse([HEAD_C[0] - HEAD_RX, HEAD_C[1] - HEAD_RY,
               HEAD_C[0] + HEAD_RX, HEAD_C[1] + HEAD_RY], fill=WHITE)

    # ear-fold creases (on the visible ear portion)
    d.line(list(CREASE_L), fill=FOLD, width=14)
    d.line(list(CREASE_R), fill=FOLD, width=14)

    # dark face mask (blaze stays white between them)
    for cx, cy, rx, ry in (PATCH_L, PATCH_R):
        d.ellipse([cx - rx, cy - ry, cx + rx, cy + ry], fill=INK)

    # eyes
    for ex, ey in (EYE_L, EYE_R):
        d.ellipse([ex - EYE_R_R, ey - EYE_R_R, ex + EYE_R_R, ey + EYE_R_R], fill=AMBER)

    # nose + mouth
    d.polygon(NOSE, fill=INK)
    d.line(list(MOUTH_LINE), fill=INK, width=18)
    d.arc(MOUTH_ARC, start=20, end=160, fill=INK, width=18)

    # wall + coping — drawn AFTER the face so the head sits behind the wall
    d.rectangle([0, WALL_TOP, SIZE, SIZE], fill=WALL)
    d.rectangle([0, WALL_TOP, SIZE, WALL_TOP + COPING_H], fill=COPING)

    # paws draped over the wall edge
    for paw, toes in ((PAW_L, TOES_L), (PAW_R, TOES_R)):
        d.rounded_rectangle(paw, radius=PAW_RADIUS, fill=WHITE,
                            outline=INK, width=PAW_OUTLINE)
        for a, b in toes:
            d.line([a, b], fill=INK, width=12)

    # rounded-square alpha
    mask = Image.new("L", (SIZE, SIZE), 0)
    ImageDraw.Draw(mask).rounded_rectangle([0, 0, SIZE - 1, SIZE - 1],
                                           radius=R_CORNER, fill=255)
    img.putalpha(mask)
    return img


def export(svg_path: str):
    """Hand-authored SVG twin (512-space = 2048-space / 4)."""
    k = 512 / SIZE

    def poly(pts):
        return " ".join(f"{x * k:.1f},{y * k:.1f}" for x, y in pts)

    def ell(cx, cy, rx, ry):
        return (f'<ellipse cx="{cx * k:.1f}" cy="{cy * k:.1f}" '
                f'rx="{rx * k:.1f}" ry="{ry * k:.1f}"/>')

    def rrect(r, radius, fill, stroke, sw):
        return (f'<rect x="{r[0] * k:.1f}" y="{r[1] * k:.1f}" '
                f'width="{(r[2] - r[0]) * k:.1f}" height="{(r[3] - r[1]) * k:.1f}" '
                f'rx="{radius * k:.1f}" fill="{fill}" stroke="{stroke}" '
                f'stroke-width="{sw * k:.1f}"/>')

    def line(a, b, color, w):
        return (f'<path d="M {a[0] * k:.1f} {a[1] * k:.1f} '
                f'L {b[0] * k:.1f} {b[1] * k:.1f}" stroke="{color}" '
                f'stroke-width="{w * k:.1f}" stroke-linecap="round"/>')

    toes = "".join(line(a, b, "#1e1b4b", 12) for a, b in TOES_L + TOES_R)
    svg = f"""<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 512 512">
  <defs>
    <linearGradient id="bg" x1="0" y1="0" x2="1" y2="1">
      <stop offset="0" stop-color="#2563eb"/>
      <stop offset="1" stop-color="#7c3aed"/>
    </linearGradient>
    <clipPath id="round"><rect width="512" height="512" rx="{R_CORNER * k:.1f}"/></clipPath>
  </defs>
  <rect width="512" height="512" rx="{R_CORNER * k:.1f}" fill="url(#bg)"/>
  <g fill="#1e1b4b">
    <polygon points="{poly(EAR_L)}"/>
    <polygon points="{poly(EAR_R)}"/>
  </g>
  <g fill="#f8fafc">
    {ell(*HEAD_C, HEAD_RX, HEAD_RY)}
  </g>
  <g stroke="#403a8c" stroke-width="{14 * k:.1f}" stroke-linecap="round" fill="none">
    {line(*CREASE_L, "#403a8c", 14)}
    {line(*CREASE_R, "#403a8c", 14)}
  </g>
  <g fill="#1e1b4b">
    {ell(*PATCH_L)}
    {ell(*PATCH_R)}
    <polygon points="{poly(NOSE)}"/>
  </g>
  <g fill="#fbbf24">
    <circle cx="{EYE_L[0] * k:.1f}" cy="{EYE_L[1] * k:.1f}" r="{EYE_R_R * k:.1f}"/>
    <circle cx="{EYE_R[0] * k:.1f}" cy="{EYE_R[1] * k:.1f}" r="{EYE_R_R * k:.1f}"/>
  </g>
  <g stroke="#1e1b4b" stroke-width="{18 * k:.1f}" stroke-linecap="round" fill="none">
    {line(*MOUTH_LINE, "#1e1b4b", 18)}
    <path d="M {(MOUTH_ARC[0] + 10) * k:.1f} {(MOUTH_ARC[1] + 14) * k:.1f} A {(MOUTH_ARC[2] - MOUTH_ARC[0]) / 2 * k:.1f} {(MOUTH_ARC[3] - MOUTH_ARC[1]) / 2 * k:.1f} 0 0 0 {(MOUTH_ARC[2] - 10) * k:.1f} {(MOUTH_ARC[1] + 14) * k:.1f}"/>
  </g>
  <g clip-path="url(#round)">
    <rect y="{WALL_TOP * k:.1f}" width="512" height="{(512 - WALL_TOP * k):.1f}" fill="#262057"/>
    <rect y="{WALL_TOP * k:.1f}" width="512" height="{COPING_H * k:.1f}" fill="#342d73"/>
  </g>
  {rrect(PAW_L, PAW_RADIUS, "#f8fafc", "#1e1b4b", PAW_OUTLINE)}
  {rrect(PAW_R, PAW_RADIUS, "#f8fafc", "#1e1b4b", PAW_OUTLINE)}
  {toes}
</svg>
"""
    with open(svg_path, "w", encoding="utf-8") as f:
        f.write(svg)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--out", default=os.path.join(os.path.dirname(__file__), "..", "assets"))
    args = ap.parse_args()
    out = os.path.abspath(args.out)
    os.makedirs(out, exist_ok=True)

    big = render()
    base = big.resize((512, 512), Image.LANCZOS)
    base.save(os.path.join(out, "icon-512.png"))
    for s in (256, 128, 64, 48, 32, 16):
        base.resize((s, s), Image.LANCZOS).save(os.path.join(out, f"icon-{s}.png"))
    base.save(os.path.join(out, "favicon.ico"),
              sizes=[(16, 16), (24, 24), (32, 32), (48, 48), (64, 64), (128, 128), (256, 256)])
    export(os.path.join(out, "icon.svg"))
    print("wrote assets to", out)
    for f in sorted(os.listdir(out)):
        print(" ", f, os.path.getsize(os.path.join(out, f)))


if __name__ == "__main__":
    main()