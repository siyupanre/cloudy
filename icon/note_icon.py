"""This fork's icon: a white pair of eighth notes on a red rounded square.

It replaces the cat of icon/main.go in the icons Windows shows: the app's
(resources/icon.png and icon-dev.png), the about card's
(internal/app/brand/icon.png) and the notification area's
(internal/app/tray/tray.png). The red is NetEase Cloud Music's; the drawing
is our own, not NetEase's logo.

Run it from the repository root, with Pillow: python icon/note_icon.py
"""

import math

from PIL import Image, ImageDraw, ImageFilter

SS = 4  # drawn this many times larger, then scaled down: smooth edges


def lerp(a, b, t):
    return tuple(round(x + (y - x) * t) for x, y in zip(a, b))


def rounded_mask(size, inset, radius):
    m = Image.new("L", (size, size), 0)
    ImageDraw.Draw(m).rounded_rectangle((inset, inset, size - inset, size - inset), radius, fill=255)
    return m


def background(size, inset, radius):
    """The red square, lighter at the top left."""
    top, bottom = (242, 76, 66), (194, 12, 12)
    n = 256  # a smooth gradient: drawn small, scaled up
    grad = Image.new("RGB", (n, n))
    px = grad.load()
    for y in range(n):
        for x in range(n):
            px[x, y] = lerp(top, bottom, min(1, (x * 0.35 + y) / (n * 1.35)))
    grad = grad.resize((size, size), Image.BICUBIC)
    out = Image.new("RGBA", (size, size), (0, 0, 0, 0))
    out.paste(grad, (0, 0), rounded_mask(size, inset, radius))
    return out


def note(size, scale):
    """The white pair of eighth notes, as a mask, centred in size."""
    m = Image.new("L", (size, size), 0)
    d = ImageDraw.Draw(m)
    u = size * scale  # the note's own unit: its height
    cx, cy = size / 2, size / 2 + u * 0.02
    head_w, head_h = u * 0.31, u * 0.22
    stem_w = u * 0.075
    gap = u * 0.42  # between the two heads
    beam_h = u * 0.16
    rise = u * 0.10  # the beam climbs this much, left to right
    reach = u * 0.62  # from a head's centre up to the beam's top
    heads = [(cx - gap / 2 - u * 0.03, cy + u * 0.30), (cx + gap / 2 - u * 0.03, cy + u * 0.30 - rise)]

    def stem_x(hx):
        return hx + head_w * 0.47 - stem_w  # its right side, just inside the head's

    # Stems first, from inside the heads up into the beam; the heads and the
    # beam then cover their ends.
    for hx, hy in heads:
        sx = stem_x(hx)
        d.rectangle((sx, hy - reach + beam_h * 0.5, sx + stem_w, hy), fill=255)
    (lx, ly), (rx, ry) = heads
    left, right = stem_x(lx), stem_x(rx) + stem_w
    top_l, top_r = ly - reach, ry - reach
    d.polygon([(left, top_l), (right, top_r), (right, top_r + beam_h), (left, top_l + beam_h)], fill=255)
    tilt = math.radians(-22)
    for hx, hy in heads:
        pts = []
        for k in range(720):
            a = 2 * math.pi * k / 720
            x, y = head_w / 2 * math.cos(a), head_h / 2 * math.sin(a)
            pts.append((hx + x * math.cos(tilt) - y * math.sin(tilt), hy + x * math.sin(tilt) + y * math.cos(tilt)))
        d.polygon(pts, fill=255)
    return m


def icon(size, inset_frac=40 / 1024, radius_frac=0.225, note_scale=0.56, shadow=True):
    big = size * SS
    inset = round(big * inset_frac)
    img = background(big, inset, round(big * radius_frac))
    mask = note(big, note_scale)
    if shadow:
        sh = Image.new("RGBA", (big, big), (90, 0, 0, 0))
        sh.putalpha(mask.filter(ImageFilter.GaussianBlur(big * 0.012)).point(lambda v: v * 0.45))
        img.alpha_composite(sh, (round(big * 0.006), round(big * 0.014)))
    white = Image.new("RGBA", (big, big), (255, 255, 255, 255))
    white.putalpha(mask)
    img.alpha_composite(white)
    return img.resize((size, size), Image.LANCZOS)


if __name__ == "__main__":
    app = icon(1024)
    for path in ("resources/icon.png", "resources/icon-dev.png"):
        app.save(path)
        print(path)
    icon(512).save("internal/app/brand/icon.png")
    print("internal/app/brand/icon.png")
    # Small in the notification area: less margin, a larger note, no shadow.
    icon(64, inset_frac=2 / 64, radius_frac=0.24, note_scale=0.62, shadow=False).save("internal/app/tray/tray.png")
    print("internal/app/tray/tray.png")
