"""Generate Burrow's "Peek" icon files from design/icon.svg.

Reads design/icon.svg (the one source of truth) and rasterises it with
Microsoft Edge in headless mode (transparent background), then writes:

  build/appicon.png         1024x1024 PNG with transparent rounded corners
  build/windows/icon.ico    16, 20, 24, 32, 40, 48, 64, 128 and 256 px
  frontend/public/icon.svg  copy of design/icon.svg used by the window UI
  frontend/public/icon.png  256x256 PNG used by the window UI

Documented small-size tweak: at 24 px and below the two eyes are drawn with
a slightly larger radius (13 instead of 10.5) so they stay visible after
rasterising to a handful of pixels. 32 px and above use the SVG exactly as
drawn. Nothing else changes.

Run from the repository root:  python scripts/make_icon.py
"""
import shutil
import struct
import subprocess
import tempfile
from pathlib import Path

from PIL import Image

ROOT = Path(__file__).resolve().parent.parent
SRC_SVG = ROOT / "design" / "icon.svg"
OUT_PNG = ROOT / "build" / "appicon.png"
OUT_ICO = ROOT / "build" / "windows" / "icon.ico"
OUT_WEB_SVG = ROOT / "frontend" / "public" / "icon.svg"
OUT_WEB_PNG = ROOT / "frontend" / "public" / "icon.png"
APPICON_SIZE = 1024
ICO_SIZES = [16, 20, 24, 32, 40, 48, 64, 128, 256]

# Eyes tweak: only for sizes at or below 24 px.
SMALL_EYE_MAX = 24
EYE_R_SMALL = "13"

EDGE_CANDIDATES = [
    r"C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe",
    r"C:\Program Files\Microsoft\Edge\Application\msedge.exe",
]


def find_edge():
    for c in EDGE_CANDIDATES:
        if Path(c).is_file():
            return c
    for name in ("msedge", "msedge.exe", "microsoft-edge"):
        p = shutil.which(name)
        if p:
            return p
    raise SystemExit("Microsoft Edge was not found; it is needed to rasterise design/icon.svg")


def svg_for_size(svg, px):
    """Return the SVG text to rasterise at px. Small sizes get bigger eyes."""
    if px <= SMALL_EYE_MAX:
        tweaked = svg.replace('r="10.5"', f'r="{EYE_R_SMALL}"')
        if tweaked == svg:
            raise SystemExit("small-eye tweak did not match design/icon.svg")
        return tweaked
    return svg


def render_svg(edge, svg_text, px, out_png):
    """Rasterise one SVG to a px by px PNG with a transparent background."""
    with tempfile.TemporaryDirectory(prefix="burrow-icon-") as td:
        td = Path(td)
        (td / "icon.svg").write_text(svg_text, encoding="utf-8")
        (td / "icon.html").write_text(
            "<!doctype html><html><head><meta charset='utf-8'><style>"
            "html,body{margin:0;padding:0;background:transparent;overflow:hidden}"
            f"img{{display:block;width:{px}px;height:{px}px}}"
            "</style></head><body><img src='icon.svg' alt=''></body></html>",
            encoding="utf-8",
        )
        shot = td / "shot.png"
        cmd = [
            edge, "--headless=new", "--disable-gpu", "--hide-scrollbars",
            "--no-first-run", "--no-default-browser-check",
            f"--user-data-dir={td / 'profile'}",
            "--default-background-color=00000000",
            f"--window-size={px},{px}",
            f"--screenshot={shot}",
            (td / "icon.html").as_uri(),
        ]
        subprocess.run(cmd, check=True, capture_output=True, timeout=90)
        im = Image.open(shot).convert("RGBA")
        if im.size != (px, px):
            raise SystemExit(f"Edge rendered {im.size}, expected {(px, px)}")
        # Fully transparent pixels carry no colour; zero them for clean files.
        px_data = im.load()
        for y in range(px):
            for x in range(px):
                if px_data[x, y][3] == 0:
                    px_data[x, y] = (0, 0, 0, 0)
        im.save(out_png, format="PNG", optimize=True)
        return im


def bmp_entry(im):
    """One ICO image as a 32-bit BGRA BMP (DIB + AND mask), bottom-up."""
    w, h = im.size
    px = im.convert("RGBA").load()
    rows = []
    for y in range(h - 1, -1, -1):
        row = bytearray()
        for x in range(w):
            r, g, b, a = px[x, y]
            row += bytes((b, g, r, a))
        rows.append(bytes(row))
    xor = b"".join(rows)
    and_stride = ((w + 31) // 32) * 4
    and_mask = b"\x00" * (and_stride * h)
    header = struct.pack("<IiiHHIIiiII", 40, w, h * 2, 1, 32, 0, len(xor), 0, 0, 0, 0)
    return header + xor + and_mask


def write_ico(images, path):
    """Write a multi-size .ico. 256 px is stored as PNG, the rest as BMP."""
    entries = []
    for im in images:
        if im.size[0] >= 256:
            import io
            buf = io.BytesIO()
            im.save(buf, format="PNG", optimize=True)
            data = buf.getvalue()
        else:
            data = bmp_entry(im)
        w, h = im.size
        entries.append((w if w < 256 else 0, h if h < 256 else 0, data))
    offset = 6 + 16 * len(entries)
    out = bytearray(struct.pack("<HHH", 0, 1, len(entries)))
    for w, h, data in entries:
        out += struct.pack("<BBBBHHII", w, h, 0, 0, 1, 32, len(data), offset)
        offset += len(data)
    for _, _, data in entries:
        out += data
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_bytes(bytes(out))


def main():
    svg = SRC_SVG.read_text(encoding="utf-8")
    edge = find_edge()
    OUT_PNG.parent.mkdir(parents=True, exist_ok=True)
    OUT_ICO.parent.mkdir(parents=True, exist_ok=True)

    with tempfile.TemporaryDirectory(prefix="burrow-icon-build-") as td:
        td = Path(td)
        big = render_svg(edge, svg_for_size(svg, APPICON_SIZE), APPICON_SIZE, OUT_PNG)
        images = []
        for size in ICO_SIZES:
            p = td / f"icon-{size}.png"
            images.append(render_svg(edge, svg_for_size(svg, size), size, p))
        write_ico(images, OUT_ICO)
        # 256 px PNG for the web UI.
        web = td / "web.png"
        render_svg(edge, svg_for_size(svg, 256), 256, web)
        OUT_WEB_PNG.write_bytes(web.read_bytes())
    OUT_WEB_SVG.write_text(svg, encoding="utf-8")
    print(f"wrote {OUT_PNG} ({big.size[0]}x{big.size[1]}), {OUT_ICO} ({len(images)} sizes), {OUT_WEB_SVG}, {OUT_WEB_PNG}")


if __name__ == "__main__":
    main()
