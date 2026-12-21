#!/usr/bin/env python3
"""Generate the application icon (PNG, ICNS, ICO) with PIL.

The mark is a three-node network topology: it stays legible down to 16 px and
reads as "network monitoring" without any text.
"""
import os
import subprocess
import sys

from PIL import Image, ImageDraw

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
ASSETS = os.path.join(ROOT, "assets")
SIZE = 1024


def vertical_gradient(size, top, bottom):
    img = Image.new("RGB", (1, size), top)
    px = img.load()
    for y in range(size):
        t = y / max(size - 1, 1)
        px[0, y] = tuple(int(top[i] + (bottom[i] - top[i]) * t) for i in range(3))
    return img.resize((size, size))


def build_master():
    bg = vertical_gradient(SIZE, (52, 110, 240), (28, 71, 173)).convert("RGBA")

    mask = Image.new("L", (SIZE, SIZE), 0)
    ImageDraw.Draw(mask).rounded_rectangle([0, 0, SIZE - 1, SIZE - 1], radius=228, fill=255)

    icon = Image.new("RGBA", (SIZE, SIZE), (0, 0, 0, 0))
    icon.paste(bg, (0, 0), mask)

    overlay = Image.new("RGBA", (SIZE, SIZE), (0, 0, 0, 0))
    d = ImageDraw.Draw(overlay)

    # Faint range ring for depth.
    d.ellipse([112, 112, SIZE - 112, SIZE - 112], outline=(255, 255, 255, 46), width=12)

    nodes = [(512, 268), (286, 742), (738, 742)]
    edge = (255, 255, 255, 232)
    for i in range(3):
        d.line([nodes[i], nodes[(i + 1) % 3]], fill=edge, width=40)

    for (x, y) in nodes:
        d.ellipse([x - 92, y - 92, x + 92, y + 92], fill=(255, 255, 255, 255))

    # A smaller hub node at the centroid implies an SNMP manager polling agents.
    cx, cy, r = 512, 566, 52
    d.ellipse([cx - r, cy - r, cx + r, cy + r], fill=(255, 255, 255, 255))

    icon = Image.alpha_composite(icon, overlay)
    return icon


def main():
    os.makedirs(ASSETS, exist_ok=True)
    master = build_master()
    png = os.path.join(ASSETS, "icon_1024.png")
    master.save(png)

    # Windows .ico
    ico = os.path.join(ASSETS, "icon.ico")
    sizes = [(16, 16), (24, 24), (32, 32), (48, 48), (64, 64), (128, 128), (256, 256)]
    master.save(ico, format="ICO", sizes=sizes)

    # macOS .icns via iconset
    iconset = os.path.join(ASSETS, "icon.iconset")
    if os.path.isdir(iconset):
        subprocess.run(["rm", "-rf", iconset], check=False)
    os.makedirs(iconset, exist_ok=True)
    mapping = {
        "icon_16x16.png": 16, "icon_16x16@2x.png": 32,
        "icon_32x32.png": 32, "icon_32x32@2x.png": 64,
        "icon_128x128.png": 128, "icon_128x128@2x.png": 256,
        "icon_256x256.png": 256, "icon_256x256@2x.png": 512,
        "icon_512x512.png": 512, "icon_512x512@2x.png": 1024,
    }
    for name, px in mapping.items():
        master.resize((px, px), Image.LANCZOS).save(os.path.join(iconset, name))
    icns = os.path.join(ASSETS, "icon.icns")
    r = subprocess.run(["iconutil", "-c", "icns", iconset, "-o", icns])
    if r.returncode != 0:
        print("iconutil failed", file=sys.stderr)
    subprocess.run(["rm", "-rf", iconset], check=False)

    for p in (png, ico, icns):
        if os.path.exists(p):
            print(f"{os.path.basename(p):16} {os.path.getsize(p):>8} bytes")


if __name__ == "__main__":
    main()
