# -*- coding: utf-8 -*-
"""ClashDog icon generator.

Renders a geometric shiba head + lightning-bolt accent on a rounded-square
blue→violet gradient. Drawn at 4× supersampling (2048px) then downscaled.

Outputs (assets/):
  icon.svg            hand-authored vector twin of the raster design
  icon-512/256/128/64/48/32/16.png
  favicon.ico         16/24/32/48/64/128/256 multi-size

Usage:
  python scripts/make-icon.py [--out assets]
"""
import argparse
import math
import os

import numpy as np
from PIL import Image, ImageDraw

SS = 4                 # supersample factor
SIZE = 512 * SS        # drawing canvas (2048)

# palette
C_TOP = np.array([37, 99, 235], dtype=np.float64)     # blue-600
C_BOT = np.array([124, 58, 237], dtype=np.float64)    # violet-600
WHITE = (248, 250, 252)        # slate-50  — dog head
INK = (30, 27, 75)             # indigo-950 — eyes/nose/inner ears
BOLT_Y = (251, 191, 36)        # amber-400 — lightning
BOLT_EDGE = (23, 20, 56)       # dark outline behind the bolt

R_CORNER = 450                 # rounded-square radius (22%)


def rounded_bg() -> Image.Image:
    """Diagonal gradient inside a rounded square, transparent outside."""
    xs = np.linspace(0.0, 1.0, SIZE)[None, :]
    ys = np.linspace(0.0, 1.0, SIZE)[:, None]
    t = (xs + ys) / 2.0
    grad = C_TOP[None, None, :] * (1.0 - t[..., None]) + C_BOT[None, None, :] * t[..., None]
    grad_img = Image.fromarray(grad.astype(np.uint8), "RGB").convert("RGBA")

    mask = Image.new("L", (SIZE, SIZE), 0)
    ImageDraw.Draw(mask).rounded_rectangle([0, 0, SIZE - 1, SIZE - 1], radius=R_CORNER, fill=255)

    img = Image.new("RGBA", (SIZE, SIZE), (0, 0, 0, 0))
    img.paste(grad_img, (0, 0), mask)
    return img


def scale_poly(pts, cx, cy, k):
    return [(cx + (x - cx) * k, cy + (y - cy) * k) for x, y in pts]


def centroid(pts):
    return sum(x for x, _ in pts) / len(pts), sum(y for _, y in pts) / len(pts)


# ---- geometry (2048-space) -------------------------------------------------
EAR_L = [(630, 540), (470, 980), (890, 860)]
EAR_R = [(1418, 540), (1578, 980), (1158, 860)]
# inner ears scaled 0.62 around each ear's centroid — smaller dark accents so
# the white ear rim stays visible at favicon sizes
EAR_IN_L = [(643, 636), (543, 909), (804, 835)]
EAR_IN_R = [(1405, 636), (1505, 909), (1244, 835)]
HEAD_C = (1024, 960)
HEAD_R = 400
JAW_ELLIPSE = [644, 620, 1404, 1620]          # x0,y0,x1,y1
EYE_L, EYE_R, EYE_R_R = (864, 990), (1184, 990), 54
NOSE = [(952, 1148), (1096, 1148), (1024, 1252)]
# lightning bolt, normalized 0..1 box → placed at (BX, BY) with (BW, BH)
BOLT_N = [(0.62, 0.00), (0.16, 0.58), (0.45, 0.58), (0.34, 1.00),
          (0.88, 0.38), (0.56, 0.38), (0.70, 0.00)]
BX, BY, BW, BH = 1250, 1150, 480, 660


def bolt_pts():
    return [(BX + nx * BW, BY + ny * BH) for nx, ny in BOLT_N]


def render() -> Image.Image:
    img = rounded_bg()
    d = ImageDraw.Draw(img)

    # dog head: ears behind, then circle + jaw union
    d.polygon(EAR_L, fill=WHITE)
    d.polygon(EAR_R, fill=WHITE)
    d.ellipse([HEAD_C[0] - HEAD_R, HEAD_C[1] - HEAD_R,
               HEAD_C[0] + HEAD_R, HEAD_C[1] + HEAD_R], fill=WHITE)
    d.ellipse(JAW_ELLIPSE, fill=WHITE)

    # inner ears
    d.polygon(EAR_IN_L, fill=INK)
    d.polygon(EAR_IN_R, fill=INK)

    # eyes
    for (ex, ey) in (EYE_L, EYE_R):
        d.ellipse([ex - EYE_R_R, ey - EYE_R_R, ex + EYE_R_R, ey + EYE_R_R], fill=INK)

    # nose + mouth
    d.polygon(NOSE, fill=INK)
    d.line([(1024, 1240), (1024, 1310)], fill=INK, width=20)
    d.arc([1024 - 82, 1240, 1024 + 82, 1360], start=20, end=160, fill=INK, width=20)

    # lightning bolt with dark separation edge
    pts = bolt_pts()
    cx, cy = centroid(pts)
    d.polygon(scale_poly(pts, cx, cy, 1.14), fill=BOLT_EDGE)
    d.polygon(pts, fill=BOLT_Y)

    return img


def export(svg_path: str):
    """Hand-authored SVG twin (512-space = 2048-space / 4)."""
    k = 512 / SIZE

    def poly(pts):
        return " ".join(f"{x * k:.1f},{y * k:.1f}" for x, y in pts)

    bolt = bolt_pts()
    bcx, bcy = centroid(bolt)
    bolt_o = scale_poly(bolt, bcx, bcy, 1.14)
    ex0, ey0 = JAW_ELLIPSE[0] * k, JAW_ELLIPSE[1] * k
    ex1, ey1 = JAW_ELLIPSE[2] * k, JAW_ELLIPSE[3] * k
    svg = f"""<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 512 512">
  <defs>
    <linearGradient id="bg" x1="0" y1="0" x2="1" y2="1">
      <stop offset="0" stop-color="#2563eb"/>
      <stop offset="1" stop-color="#7c3aed"/>
    </linearGradient>
  </defs>
  <rect width="512" height="512" rx="{R_CORNER * k:.0f}" fill="url(#bg)"/>
  <g fill="#f8fafc">
    <polygon points="{poly(EAR_L)}"/>
    <polygon points="{poly(EAR_R)}"/>
    <circle cx="{HEAD_C[0] * k:.0f}" cy="{HEAD_C[1] * k:.0f}" r="{HEAD_R * k:.0f}"/>
    <ellipse cx="{(ex0 + ex1) / 2:.0f}" cy="{(ey0 + ey1) / 2:.0f}" rx="{(ex1 - ex0) / 2:.0f}" ry="{(ey1 - ey0) / 2:.0f}"/>
  </g>
  <g fill="#1e1b4b">
    <polygon points="{poly(EAR_IN_L)}"/>
    <polygon points="{poly(EAR_IN_R)}"/>
    <circle cx="{EYE_L[0] * k:.0f}" cy="{EYE_L[1] * k:.0f}" r="{EYE_R_R * k:.0f}"/>
    <circle cx="{EYE_R[0] * k:.0f}" cy="{EYE_R[1] * k:.0f}" r="{EYE_R_R * k:.0f}"/>
    <polygon points="{poly(NOSE)}"/>
    <path d="M {1024 * k:.1f} {1240 * k:.1f} V {1310 * k:.1f}" stroke="#1e1b4b" stroke-width="{20 * k:.1f}" stroke-linecap="round"/>
    <path d="M {(1024 - 77) * k:.1f} {1320.5 * k:.1f} A {82 * k:.1f} {60 * k:.1f} 0 0 0 {(1024 + 77) * k:.1f} {1320.5 * k:.1f}" fill="none" stroke="#1e1b4b" stroke-width="{20 * k:.1f}" stroke-linecap="round"/>
  </g>
  <polygon points="{poly(bolt_o)}" fill="#171438"/>
  <polygon points="{poly(bolt)}" fill="#fbbf24"/>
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