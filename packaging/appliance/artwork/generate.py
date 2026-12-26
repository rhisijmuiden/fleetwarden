#!/usr/bin/env python3
"""Generate the FleetWarden appliance installer artwork (Kudde house style).

Outputs, next to this script:
  splash.png               640x480 RGB  isolinux (BIOS) and GRUB (UEFI) boot menu background
  logo_installer.png       800x75  RGB  d-i GTK banner, light theme
  logo_installer_dark.png  800x75  RGB  d-i GTK banner, dark / high-contrast theme
  hl_c.png                 20x20   RGB  GRUB selected-item highlight (centre slice)

Optional:
  generate.py --preview OUT.png   also render a boot menu mock-up on the splash

Colours come from branding/kudde/tokens.json (dark palette for the boot menu,
light and dark palette for the banners). Geist is not packaged on Debian, so the
script uses Inter (closest neutral grotesk) and Geist Mono / JetBrains Mono /
DejaVu Sans Mono, whichever is found first. The PNGs are committed; this script
does not run in CI. Requires Python 3 and Pillow.
"""
import json
import os
import sys

from PIL import Image, ImageDraw, ImageFilter, ImageFont

HERE = os.path.dirname(os.path.abspath(__file__))
REPO = os.path.abspath(os.path.join(HERE, "..", "..", ".."))
TOKENS = json.load(open(os.path.join(REPO, "branding", "kudde", "tokens.json")))

BRAND = TOKENS["brand"]
LIGHT = TOKENS["color"]["light"]
DARK = TOKENS["color"]["dark"]

SS = 4  # supersampling factor

SANS_SEMIBOLD = [
    "/usr/share/fonts/opentype/inter/Inter-SemiBold.otf",
    "/usr/share/fonts/truetype/dejavu/DejaVuSans-Bold.ttf",
]
MONO = [
    "/usr/share/fonts/truetype/geist/GeistMono-Regular.ttf",
    "/mnt/skills/examples/canvas-design/canvas-fonts/GeistMono-Regular.ttf",
    "/usr/share/fonts/truetype/jetbrains-mono/JetBrainsMono-Regular.ttf",
    "/usr/share/fonts/truetype/dejavu/DejaVuSansMono.ttf",
]
VGA_MONO = ["/usr/share/fonts/truetype/dejavu/DejaVuSansMono.ttf"]


def font(candidates, px):
    for path in candidates:
        if os.path.exists(path):
            return ImageFont.truetype(path, px)
    raise SystemExit("no font found among: %s" % candidates)


def rgb(hexstr):
    h = hexstr.lstrip("#")
    return tuple(int(h[i:i + 2], 16) for i in (0, 2, 4))


def mix(a, b, t):
    return tuple(round(a[i] + (b[i] - a[i]) * t) for i in range(3))


def tracked_text(draw, xy, text, fnt, fill, tracking_em=0.0):
    """Draw text with letter-spacing, keeping the font's own kerning."""
    x0, y0 = xy
    track = tracking_em * fnt.size
    for i, ch in enumerate(text):
        x = x0 + fnt.getlength(text[:i]) + i * track
        draw.text((x, y0), ch, font=fnt, fill=fill)
    return fnt.getlength(text) + (len(text) - 1) * track


def logo(draw, x, y, size, tile=BRAND["violet"]):
    """The Kudde mark (branding/kudde/logo.svg), drawn on a 32-unit grid."""
    u = size / 32.0
    draw.rounded_rectangle([x, y, x + size - 1, y + size - 1], radius=9 * u, fill=rgb(tile))

    def dot(cx, cy, r, col):
        draw.ellipse([x + (cx - r) * u, y + (cy - r) * u, x + (cx + r) * u, y + (cy + r) * u], fill=rgb(col))

    for cx, cy in [(9.5, 9.5), (16, 9.5), (9.5, 16), (16, 16), (9.5, 22.5), (16, 22.5), (22.5, 22.5)]:
        dot(cx, cy, 2.2, "#FFFFFF")
    dot(22.5, 16, 2.2, BRAND["violet-light"])
    dot(23.6, 8.4, 2.6, BRAND["mint-bright"])


def finish(big, w, h):
    return big.resize((w, h), Image.LANCZOS).convert("RGB")


# ---------------------------------------------------------------- boot splash
# Layout, in 640x480 pixels (isolinux text grid 80x30, 8x16 cells):
#   rows 0-7   (y 0-127)    brand lockup, left edge on column 10 (x=80) where the menu starts;
#                           top centre stays free for the GRUB title-text.
#   rows 8-27  (y 128-447)  menu, help, timeout and tab message: flat background only.
#   right top  (x>=470)     the herd: a faint dot grid echoing the logo.
SPLASH_BG = rgb(DARK["background"])  # #101115


def splash():
    W, H = 640, 480
    big = Image.new("RGB", (W * SS, H * SS), SPLASH_BG)

    # Very soft violet light from the top right; fades out before the text area.
    glow = Image.new("L", (W * SS, H * SS), 0)
    gd = ImageDraw.Draw(glow)
    cx, cy, r = 600 * SS, -40 * SS, 260 * SS
    gd.ellipse([cx - r, cy - r, cx + r, cy + r], fill=255)
    glow = glow.filter(ImageFilter.GaussianBlur(110 * SS))
    tint = Image.new("RGB", big.size, mix(SPLASH_BG, rgb(BRAND["violet"]), 0.22))
    big = Image.composite(tint, big, glow)

    d = ImageDraw.Draw(big)

    # Herd: 6x3 grid of quiet dots, one light-violet and one mint dot stepped out.
    step, r = 18 * SS, 2.4 * SS
    gx0, gy0 = 500 * SS, 40 * SS
    dotcol = mix(SPLASH_BG, rgb(DARK["text"]), 0.16)
    for row in range(3):
        for col in range(6):
            x, y = gx0 + col * step, gy0 + row * step
            c = dotcol
            if (row, col) == (1, 4):
                c = mix(SPLASH_BG, rgb(BRAND["violet-light"]), 0.75)
            if (row, col) == (0, 5):
                continue  # the gap the mint dot left
            d.ellipse([x - r, y - r, x + r, y + r], fill=c)
    mx, my, mr = gx0 + 5 * step + 7 * SS, gy0 - 9 * SS, 3 * SS
    d.ellipse([mx - mr, my - mr, mx + mr, my + mr], fill=rgb(BRAND["mint-bright"]))

    # Brand lockup.
    lx, ly, ls = 80 * SS, 44 * SS, 40 * SS
    logo(d, lx, ly, ls)
    name = font(SANS_SEMIBOLD, 22 * SS)
    sub = font(MONO, 11 * SS)
    tx = lx + ls + 14 * SS
    tracked_text(d, (tx, ly - 3 * SS), "FleetWarden", name, rgb(DARK["text"]), -0.02)
    tracked_text(d, (tx, ly + 26 * SS), "Appliance installer \u00b7 Debian 13", sub,
                 rgb(DARK["text-muted"]), 0.02)

    # Hairline under the header, aligned with the menu (columns 10-70).
    d.rectangle([80 * SS, 104 * SS, 560 * SS - 1, 104 * SS + SS - 1], fill=rgb(DARK["border"]))

    return finish(big, W, H)


# ---------------------------------------------------------------- d-i banner
def banner(pal, tile):
    W, H = 800, 75
    bg = rgb(pal["surface"])
    big = Image.new("RGB", (W * SS, H * SS), bg)
    d = ImageDraw.Draw(big)
    ls = 36 * SS
    lx, ly = 24 * SS, (H * SS - ls) // 2
    logo(d, lx, ly, ls, tile)
    name = font(SANS_SEMIBOLD, 22 * SS)
    sub = font(MONO, 11 * SS)
    tx = lx + ls + 14 * SS
    tracked_text(d, (tx, ly - 4 * SS), "FleetWarden", name, rgb(pal["text"]), -0.02)
    tracked_text(d, (tx, ly + 24 * SS), "Appliance installer \u00b7 Debian 13", sub,
                 rgb(pal["text-muted"]), 0.02)
    # Everything right of x=330 stays flat surface colour, so stretching is invisible.
    return finish(big, W, H)


# ---------------------------------------------------------------- GRUB highlight
def highlight():
    return Image.new("RGB", (20, 20), rgb(DARK["primary"]))  # #A28FFF, ink text on top (7:1)


# ---------------------------------------------------------------- preview
def preview(spl, out):
    """Approximate isolinux vesamenu: 8x16 cells, menu cols 10-70, rows from vshift 8."""
    im = spl.copy()
    d = ImageDraw.Draw(im)
    f = font(VGA_MONO, 13)
    cw, ch = 8, 16

    def row_text(row, text, fg, bg=None, col0=10, col1=70, center=False):
        y = row * ch
        if bg:
            d.rectangle([col0 * cw, y, col1 * cw - 1, y + ch - 1], fill=bg)
        x = (640 - f.getlength(text)) / 2 if center else (col0 + 2) * cw
        d.text((x, y + 1), text, font=f, fill=fg)

    unsel, sel_fg, sel_bg = rgb(DARK["text"]), rgb(LIGHT["ink"]), rgb(DARK["primary"])
    muted = rgb(DARK["text-muted"])
    row_text(9, "FleetWarden appliance installer menu (BIOS mode)", unsel, center=True)
    items = [
        "Install FleetWarden appliance (graphical)",
        "Install FleetWarden appliance (text mode)",
        "Install FleetWarden appliance with a static IP address",
        "Advanced options",
        "Help",
    ]
    for i, t in enumerate(items):
        if i == 0:
            row_text(11 + i, t, sel_fg, sel_bg)
        else:
            row_text(11 + i, t, unsel)
    row_text(24, "Automatic boot in 5 seconds...", muted, center=True)
    row_text(26, "Press ENTER to boot or TAB to edit a menu entry", muted, center=True)
    im.save(out, optimize=True)


def contrast(a, b):
    def lum(c):
        def ch(v):
            v /= 255
            return v / 12.92 if v <= 0.03928 else ((v + 0.055) / 1.055) ** 2.4
        r, g, b_ = (ch(x) for x in c)
        return 0.2126 * r + 0.7152 * g + 0.0722 * b_
    la, lb = sorted((lum(a), lum(b)), reverse=True)
    return (la + 0.05) / (lb + 0.05)


def main():
    spl = splash()
    spl.save(os.path.join(HERE, "splash.png"), optimize=True)
    banner(LIGHT, BRAND["violet"]).save(os.path.join(HERE, "logo_installer.png"), optimize=True)
    banner(DARK, BRAND["violet"]).save(os.path.join(HERE, "logo_installer_dark.png"), optimize=True)
    highlight().save(os.path.join(HERE, "hl_c.png"), optimize=True)

    print("contrast unsel  %.1f:1" % contrast(rgb(DARK["text"]), SPLASH_BG))
    print("contrast muted  %.1f:1" % contrast(rgb(DARK["text-muted"]), SPLASH_BG))
    print("contrast sel    %.1f:1" % contrast(rgb(LIGHT["ink"]), rgb(DARK["primary"])))
    print("contrast hotkey %.1f:1" % contrast(rgb(BRAND["mint-bright"]), SPLASH_BG))

    if "--preview" in sys.argv:
        preview(spl, sys.argv[sys.argv.index("--preview") + 1])


if __name__ == "__main__":
    main()
