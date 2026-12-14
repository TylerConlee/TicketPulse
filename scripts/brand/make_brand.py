"""Builds TicketPulse brand assets: SVG marks, outlined wordmark lockups, PNG and ICO icons."""
import io, os, sys
from fontTools.ttLib import TTFont
from fontTools.pens.svgPathPen import SVGPathPen
from fontTools.pens.transformPen import TransformPen
from fontTools.pens.boundsPen import BoundsPen
import cairosvg
from PIL import Image

OUT = sys.argv[1]
FONT = os.environ.get('SPACE_GROTESK_WOFF2', 'package/files/space-grotesk-latin-700-normal.woff2')
FUCHSIA, INK, PINK = '#A21CAF', '#1A1523', '#F0ABFC'
TICKET = 'M8 10H40a4 4 0 0 1 4 4V19a5 5 0 0 0 0 10V34a4 4 0 0 1-4 4H8a4 4 0 0 1-4-4V29a5 5 0 0 0 0-10V14a4 4 0 0 1 4-4Z'
PULSE = '10,24 17,24 20,17 25,31 29,21 31,24 38,24'

def mark(body, line, sw=3):
    return (f'<path d="{TICKET}" fill="{body}"/>'
            f'<polyline points="{PULSE}" fill="none" stroke="{line}" stroke-width="{sw}" '
            f'stroke-linecap="round" stroke-linejoin="round"/>')

def svg(w, h, inner, label):
    return (f'<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 {w} {h}" width="{w}" height="{h}" '
            f'role="img" aria-label="{label}"><title>{label}</title>{inner}</svg>\n')

def app_icon_inner(size=48):
    # Rounded square, white ticket, fuchsia pulse. Ticket scaled to ~70% and centered.
    s = 0.7
    off = (48 - 48 * s) / 2
    return (f'<rect width="48" height="48" rx="11" fill="{FUCHSIA}"/>'
            f'<g transform="translate({off} {off}) scale({s})">{mark("#FFFFFF", FUCHSIA, 3.4)}</g>')

font = TTFont(FONT)
gs = font.getGlyphSet(); cmap = font.getBestCmap(); upm = font['head'].unitsPerEm
hmtx = font['hmtx']

def text_paths(parts, size, tracking=-0.02):
    """parts: [(text, color)]. Returns (svg groups, width, (ymin, ymax)) in px with baseline at y=0."""
    scale = size / upm; x = 0; out = []; ymin = ymax = 0
    for text, color in parts:
        d_all = []
        for ch in text:
            g = cmap[ord(ch)]
            pen = SVGPathPen(gs)
            tp = TransformPen(pen, (scale, 0, 0, -scale, x, 0))
            gs[g].draw(tp)
            bp = BoundsPen(gs); gs[g].draw(bp)
            if bp.bounds:
                ymin = min(ymin, -bp.bounds[3] * scale); ymax = max(ymax, -bp.bounds[1] * scale)
            d_all.append(pen.getCommands())
            x += hmtx[g][0] * scale + tracking * size
        out.append(f'<path fill="{color}" d="{" ".join(d_all)}"/>')
    return out, x - tracking * size, (ymin, ymax)

def lockup(dark):
    H = 72; gap = 10; size = 38
    parts = [('Ticket', '#FFFFFF' if dark else INK), ('Pulse', PINK if dark else FUCHSIA)]
    paths, tw, (y0, y1) = text_paths(parts, size)
    baseline = H / 2 - (y0 + y1) / 2
    m = mark('#FFFFFF', FUCHSIA) if dark else mark(FUCHSIA, '#FFFFFF')
    inner = (f'<g transform="scale(1.5)">{m}</g>'
             f'<g transform="translate({H + gap} {baseline:.2f})">{"".join(paths)}</g>')
    W = round(H + gap + tw + 2)
    return svg(W, H, inner, 'TicketPulse')

os.makedirs(OUT, exist_ok=True)
files = {
    'mark.svg': svg(48, 48, mark(FUCHSIA, '#FFFFFF'), 'TicketPulse'),
    'mark-reversed.svg': svg(48, 48, mark('#FFFFFF', FUCHSIA), 'TicketPulse'),
    'favicon.svg': svg(48, 48, mark(FUCHSIA, '#FFFFFF', 4.5), 'TicketPulse'),
    'app-icon.svg': svg(48, 48, app_icon_inner(), 'TicketPulse'),
    'logo.svg': lockup(False),
    'logo-dark.svg': lockup(True),
}
for name, body in files.items():
    open(os.path.join(OUT, name), 'w').write(body)

def png(svgtext, px):
    return Image.open(io.BytesIO(cairosvg.svg2png(bytestring=svgtext.encode(), output_width=px, output_height=px))).convert('RGBA')

png(files['app-icon.svg'], 512).save(os.path.join(OUT, 'app-icon-512.png'))
png(files['app-icon.svg'], 180).save(os.path.join(OUT, 'apple-touch-icon.png'))
png(files['app-icon.svg'], 192).save(os.path.join(OUT, 'icon-192.png'))
fav = [png(files['favicon.svg'], s) for s in (16, 32, 48)]
fav[2].save(os.path.join(OUT, 'favicon.ico'), sizes=[(16, 16), (32, 32), (48, 48)])
# Social preview for the GitHub repo (1280x640): lockup centered on blush.
lk = files['logo.svg']
import re
w = int(re.search(r'width="(\d+)"', lk).group(1))
card = (f'<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1280 640" width="1280" height="640">'
        f'<rect width="1280" height="640" fill="#FDF4FF"/>'
        f'<g transform="translate({(1280 - w * 2.4) / 2:.1f} {(640 - 72 * 2.4) / 2:.1f}) scale(2.4)">'
        + re.sub(r'^<svg[^>]*>|</svg>\s*$', '', lk).replace('<title>TicketPulse</title>', '') + '</g></svg>')
Image.open(io.BytesIO(cairosvg.svg2png(bytestring=card.encode()))).save(os.path.join(OUT, 'social-preview.png'))
print(sorted(os.listdir(OUT)))
