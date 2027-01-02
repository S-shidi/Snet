#!/usr/bin/env python3
"""Build snet-website.html — a self-contained single-file homepage.

Inlines tokens.css, kit.css, app.js and the Canvas2D hero (hero.js) plus all
images as data URIs. The three.js scenes are intentionally NOT inlined
(ESM + a multi-MB three build do not belong in a file:// page): the WebGL
console is replaced by a static 3D render, and the hero falls back to Canvas2D.
"""
import base64, mimetypes, re, pathlib

ROOT = pathlib.Path(__file__).resolve().parent
read = lambda p: (ROOT / p).read_text(encoding="utf-8")


def data_uri(rel):
    path = ROOT / rel
    mime = mimetypes.guess_type(str(path))[0] or "application/octet-stream"
    b64 = base64.b64encode(path.read_bytes()).decode("ascii")
    return "data:%s;base64,%s" % (mime, b64)


html = read("index.html")
# Analytics is for the online site only; strip it from the offline single file.
html = re.sub(
    r'\s*<script src="/analytics\.js(?:\?[^"]*)?"[^>]*></script>',
    "",
    html,
)
html = html.replace(
    '<link rel="stylesheet" href="tokens.css" />',
    "<style>\n" + read("tokens.css") + "\n</style>",
)
html = re.sub(
    r'<link rel="stylesheet" href="kit\.css(?:\?[^"]*)?" />',
    lambda m: "<style>\n" + read("kit.css") + "\n</style>",
    html,
    count=1,
)

# WebGL hero module -> Canvas2D for the single file
html = re.sub(
    r'<script type="module" src="hero3d\.js(?:\?[^"]*)?"></script>',
    "<script>\n" + read("hero.js") + "\n</script>",
    html,
    count=1,
)
html = re.sub(
    r'<script src="app\.js"[^>]*></script>',
    "<script>\n" + read("app.js") + "\n</script>",
    html,
)

for rel in [
    "assets/favicon.svg",
    "assets/snet-logo.svg",
    "assets/hero-console-blueprint.svg",
    "assets/web-console.png",
    "assets/qr-android-download.png",
]:
    html = html.replace(rel, data_uri(rel))

(ROOT / "snet-website.html").write_text(html, encoding="utf-8")
left = re.findall(r'(?:href|src)="(?!data:|#|https?:)[^"]+"', html)
print("built snet-website.html", (ROOT / "snet-website.html").stat().st_size, "bytes")
print("remaining relative refs:", sorted(set(left)))
