"""The Constellation icon (favicon, PWA icons, header logotype, theme-color). Pure tests: files
read from disk, no database, no server, no browser.
"""

import json
import math
import re
import struct
import unittest
from pathlib import Path

from sentinel_agora.v2.routes.ui import static_files

STATIC = Path(__file__).resolve().parents[2] / "sentinel_agora" / "v2" / "static"
ICONES = STATIC / "pwa" / "icons"
SVG = ICONES / "constellation.svg"


def taille_png(chemin):
    d = chemin.read_bytes()
    assert d[:8] == b"\x89PNG\r\n\x1a\n", chemin
    return struct.unpack(">II", d[16:24])


def jeton(theme, prop="panel"):
    css = (STATIC / "agora.css").read_text(encoding="utf-8")
    sel = f':root[data-theme="{theme}"][data-palette="editorial"]'
    bloc = css.split(sel, 1)[1]
    return re.search(rf"--{prop}:\s*(#[0-9a-fA-F]{{6}})", bloc).group(1).lower()


class IconeConstellation(unittest.TestCase):
    def test_png_aux_tailles_requises(self):
        for nom, cote in (("icon-180.png", 180), ("icon-192.png", 192), ("icon-512.png", 512),
                          ("icon-512-maskable.png", 512), ("favicon-32.png", 32)):
            self.assertEqual(taille_png(ICONES / nom), (cote, cote), nom)

    def test_servies_par_la_liste_fermee(self):
        for nom in ("icon-180.png", "icon-192.png", "icon-512.png", "icon-512-maskable.png",
                    "favicon-32.png", "constellation.svg"):
            self.assertIn(nom, static_files.PWA_ICONS)
            self.assertTrue((ICONES / nom).is_file(), nom)
        self.assertEqual(static_files.icon_type("constellation.svg"), "image/svg+xml")
        self.assertEqual(static_files.icon_type("icon-192.png"), "image/png")

    def test_zone_sure_du_maskable(self):
        # The drawing (points, radii) fits in the circle of 80 % of the side.
        svg = SVG.read_text(encoding="utf-8")
        svg = re.sub(r"<!--.*?-->", "", svg, flags=re.S)
        pires = []
        for cx, cy, r in re.findall(r'<circle cx="(\d+)" cy="(\d+)" r="(\d+)"', svg):
            if 'fill-opacity=".22"' in svg.split(f'r="{r}"')[1].split("/>")[0]:
                continue  # the translucent halo is not content
            pires.append(math.hypot(int(cx) - 256, int(cy) - 256) + int(r))
        for x, y in re.findall(r"[ML]\s*(\d+)\s+(\d+)", svg):
            pires.append(math.hypot(int(x) - 256, int(y) - 256) + 11)  # half-thickness of the stroke
        self.assertTrue(pires)
        self.assertLessEqual(max(pires), 0.4 * 512)

    def test_script_de_generation_versionne(self):
        s = (STATIC / "pwa" / "generate-icons.js").read_text(encoding="utf-8")
        self.assertIn("playwright", s)
        self.assertFalse((STATIC / "pwa" / "generer-icones.py").exists())

    def test_manifeste(self):
        m = json.loads((STATIC / "pwa" / "manifest.webmanifest").read_text(encoding="utf-8"))
        self.assertEqual(m["theme_color"], jeton("sombre", "panel"))
        self.assertEqual(m["background_color"], jeton("sombre", "bg"))
        par_but = {(i["sizes"], i["purpose"]): i["src"] for i in m["icons"]}
        self.assertIn(("192x192", "any"), par_but)
        self.assertIn(("512x512", "any"), par_but)
        self.assertIn(("512x512", "maskable"), par_but)
        for src in par_but.values():
            # Icon URLs carry a version query so a new drawing is not hidden by the week-long cache.
            self.assertIn(src.rsplit("/", 1)[1].split("?")[0], static_files.PWA_ICONS)

    def test_page(self):
        html = (STATIC / "index.html").read_text(encoding="utf-8")
        self.assertRegex(html, r'rel="icon"[^>]*href="/static/icons/favicon\.ico(\?v=\d+)?"')
        self.assertRegex(html, r'rel="icon"[^>]*href="/static/icons/favicon-32\.png(\?v=\d+)?"')
        self.assertRegex(html, r'rel="apple-touch-icon" href="/static/icons/icon-180\.png(\?v=\d+)?"')
        # theme-color: one per theme, at the values of the header panel.
        metas = dict((m[1], m[0].lower()) for m in re.findall(
            r'<meta name="theme-color" content="(#[0-9a-fA-F]{6})" media="\(prefers-color-scheme: (\w+)\)"', html))
        self.assertEqual(metas, {"dark": jeton("sombre"), "light": jeton("clair")})
        # The logotype: no more « AGORA▮ » in mono, the constellation and the word.
        self.assertNotIn("▮", html)
        self.assertEqual(html.count('class="mark"'), 3)  # lock screen, first startup and header

    def test_logotype_des_trois_endroits(self):
        p = (STATIC / "js" / "people.js").read_text(encoding="utf-8")
        self.assertNotIn("▮", p)
        self.assertIn("'mark'", p)

    def test_scripts_de_theme_reglent_toutes_les_meta(self):
        for f in ("theme.js", "theme-boot.js"):
            self.assertIn('querySelectorAll(\'meta[name="theme-color"]\')',
                          (STATIC / "js" / f).read_text(encoding="utf-8"), f)

    def test_service_worker_garde_le_logotype(self):
        sw = (STATIC / "pwa" / "sw.js").read_text(encoding="utf-8")
        self.assertIn("/static/icons/icon-64.png", sw)


if __name__ == "__main__":
    unittest.main()
