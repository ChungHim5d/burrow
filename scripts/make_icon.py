"""Generate Burrow's original icon.

Draws a simple arched burrow entrance on a rounded green tile, then writes
build/appicon.png (1024x1024) and build/windows/icon.ico (multi-size).
Run from the repository root:  python scripts/make_icon.py
"""
from pathlib import Path

from PIL import Image, ImageDraw

ROOT = Path(__file__).resolve().parent.parent
OUT_PNG = ROOT / "build" / "appicon.png"
OUT_ICO = ROOT / "build" / "windows" / "icon.ico"
SIZE = 1024


def rounded_mask(size, radius):
    mask = Image.new("L", (size, size), 0)
    ImageDraw.Draw(mask).rounded_rectangle((0, 0, size - 1, size - 1), radius=radius, fill=255)
    return mask


def arch_mask(size, left, right, top, bottom):
    """An arch: rounded top (semicircle) over a straight-sided opening."""
    mask = Image.new("L", (size, size), 0)
    d = ImageDraw.Draw(mask)
    w = right - left
    r = w // 2
    d.ellipse((left, top, right, top + w), fill=255)
    d.rectangle((left, top + r, right, bottom), fill=255)
    return mask


def build(size=SIZE):
    bg = Image.new("RGB", (size, size))
    top = (43, 143, 113)     # soft green
    bottom = (19, 77, 59)    # deep burrow green
    px = bg.load()
    for y in range(size):
        t = y / (size - 1)
        col = tuple(round(top[i] * (1 - t) + bottom[i] * t) for i in range(3))
        for x in range(size):
            px[x, y] = col

    img = Image.new("RGBA", (size, size), (0, 0, 0, 0))
    img.paste(bg, (0, 0), rounded_mask(size, 224))

    # Softer outer ring suggests the tunnel wall.
    ring = arch_mask(size, 232, 792, 248, 820)
    ring_col = Image.new("RGBA", (size, size), (214, 236, 224, 90))
    img = Image.composite(ring_col, img, ring)

    # Cream arch (outer) with a dark tunnel opening inside it.
    outer = arch_mask(size, 300, 724, 330, 812)
    cream = Image.new("RGBA", (size, size), (245, 240, 223, 255))
    img = Image.composite(cream, img, outer)

    tunnel = arch_mask(size, 376, 648, 432, 812)
    dark = Image.new("RGBA", (size, size), (12, 43, 34, 255))
    img = Image.composite(dark, img, tunnel)

    # Two short cream ground marks either side of the entrance.
    d = ImageDraw.Draw(img)
    d.rounded_rectangle((150, 760, 258, 804), radius=22, fill=(245, 240, 223, 210))
    d.rounded_rectangle((766, 760, 874, 804), radius=22, fill=(245, 240, 223, 210))
    return img


def main():
    img = build()
    OUT_PNG.parent.mkdir(parents=True, exist_ok=True)
    OUT_ICO.parent.mkdir(parents=True, exist_ok=True)
    img.save(OUT_PNG)
    img.save(OUT_ICO, format="ICO", sizes=[(16, 16), (24, 24), (32, 32), (48, 48), (64, 64), (128, 128), (256, 256)])
    print(f"wrote {OUT_PNG} and {OUT_ICO}")


if __name__ == "__main__":
    main()
