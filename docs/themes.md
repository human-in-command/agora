# Create an Odea theme

*Version française : [themes.fr.md](themes.fr.md).*

Every colour of the Odea interface lives in CSS variables declared in `web/odea.css`; no hardcoded colour is allowed outside the token blocks. The attributes `data-theme` (`sombre` = dark, or `clair` = light), `data-palette` (palette: `editorial` (the default), `sideral`, `emeraude`, `forge`, `obsidienne`, `nocturne`), `data-style3d` (style of the 3D Network view: `g` Sidereal, `i` Hologram, `j` Prism) and `data-sol` (floor marker: `aucun`, the default, or `radar`, `points`, `grille`) are set on `<html>` before first render by `web/js/theme-boot.js`, then updated live by `web/js/theme.js` (`odea:theme` event).

Seven themes are built in, switched in one click: **Editorial** (the default), **Sidereal**, **Emerald**, **Forge**, **Obsidian**, **Nocturne** (dark) and **Halo Light** (light). Your own palette needs only the CSS variables listed below.

## Structure of the CSS blocks

- `:root` — base dark tokens (**Sidéral**: `#05070f` / `#8f9bff`).
- `[data-theme="clair"]` — **Halo Clair** light theme (pearl background, white cards).
- `:root[data-theme="sombre"][data-palette="<id>"]` — overrides of a dark palette (`editorial`, `emeraude`, `forge`, `obsidienne`, `nocturne`). They never apply in light mode.

The 3D scene tokens (`--scene-*`) follow exactly the same structure in the overview section of `odea.css`.

## The essential variables of a dark palette

A `:root[data-theme="sombre"][data-palette="<id>"]` block inherits the `:root` tokens (`--live`, `--warn`, `--bad`, fonts, repository colours…) and needs only the variables below:

```css
:root[data-theme="sombre"][data-palette="my-theme"] {
  /* 1. Opaque surfaces and their RGB triplets (for rgba(var(--*-rgb), …)) */
  --bg: #05070f;
  --panel: #0a1024;
  --panel-2: #111a38;
  --bg-rgb: 5,7,15;
  --panel-rgb: 10,16,36;
  --panel-2-rgb: 17,26,56;

  /* 2. Lines, text and contrast on accent */
  --line: #222e58;
  --ligne-forte: #313c6c;
  --text: #eef1ff;
  --muted: #aab6de;
  --faint: #96a3d2;
  --tool: #c3ccff;
  --on-accent: #05070f;       /* text on an --accent / --grad-* / --warn button */

  /* 3. Accents and gradients */
  --accent: #8f9bff;
  --accent-rgb: 143,155,255;
  --accent-fond: #2a2f5e;      /* Mermaid: activations, active tasks */
  --accent-2: #3fd9ff;
  --accent-2-rgb: 63,217,255;
  --grad-1: #8f8dff;
  --grad-2: #5c9dff;
  --grad-3: #3fd9ff;
  --title-2: #b1b8ff;
  --title-3: #8fe6ff;

  /* 4. Halo veils (always laid on an opaque surface, never backdrop-filter) */
  --aurore-1: rgba(96,110,255,.20);
  --aurore-2: rgba(40,190,255,.13);
  --aurore-3: rgba(60,70,220,.10);
  --bubble-1: rgba(143,155,255,.14);
  --bubble-2: rgba(63,217,255,.05);
  --glass-reflection: rgba(170,200,255,.055);
  --veil-nav: rgba(150,180,255,.045);
  --edging: rgba(150,175,255,.11);
}
```

Recommended additions:
- **Scrollbars and 3D scene**: `--barre`, `--bar-hover`, `--neighbor-rgb`, and a second `:root[data-theme="sombre"][data-palette="my-theme"]` block for `--scene-fond`, `--scene-aurore-1..3`, `--scene-chaleur-0..4`, `--scene-fil-*`, `--scene-humain-*`, `--scene-electron-*`, `--scene-gris`, `--scene-session-eteinte`, `--scene-hors`, `--scene-voisin`, `--scene-equipe`, `--scene-wave*`.
- **Optional HUD styling** (end of `odea.css`): every colour must go through `var(--...)` or `rgba(var(--*-rgb), …)`. Avoid `backdrop-filter` (text legibility) and `clip-path` on cards (it clips shadows, halos and dropdown menus).

The waves at the foot of a session in the Network view (its level) are drawn by five scene tokens, so a theme changes their look without touching the code:

| Token | Value | Example |
|---|---|---|
| `--scene-wave` | colour: never gold, which is the human's, and `>= 4.5:1` on `--scene-fond` | `#cfe0ff` |
| `--scene-wave-sides` | shape: `0` for a circle, else the number of sides (3 to 12) | `6` |
| `--scene-wave-stroke` | thickness of the line, in scene units (0.4 to 2.4; two waves are 4.6 apart) | `1.2` |
| `--scene-wave-dashes` | texture: number of dashes around, then the share drawn (`0 1`: continuous) | `6 0.84` |
| `--scene-wave-fill` | fill under each line, fading towards the column (0 to 0.6) | `0.38` |

### The series of the charts

Every palette, dark and light, also sets `--chart-1` … `--chart-6` and `--chart-other` (what adds up as "others"), in hues close to its own accents. `theme.test.mjs` holds them to 3:1 on `--bg` and `--panel`, to being told apart two by two, by color-blind readers included, and to leaving gold to the human.

## Wire the palette into the `⋯` menu

1. **`js/theme-pure.js`**: add the identifier to `PALETTES` and its label to `LIBELLES_PALETTE`.
2. **`js/theme-boot.js`**: add the identifier to the guard on `localStorage.getItem('odea.palette')` (avoids any flash on load).
3. **`odea.css`**: add the `--pal-<id>` token in `:root` and the rule `.pal-puce.pal-<id> { background: var(--pal-<id>); }`.
4. **`tests/front/theme.test.mjs`**: add the palette to `TOUTES_PALETTES` to lock its WCAG AA contrast.

## Validate your theme

```bash
# WCAG contrast >= 4.5:1 on all text, composite backgrounds (aurora, bubble,
# bar), gradient buttons, headings, Mermaid, no hardcoded colour:
node tests/front/theme.test.mjs

# Detailed table of contrast ratios per palette:
node tests/front/theme.test.mjs --rapport

# Consistency of the --scene-* tokens with the Network view fallback:
node tests/front/reseau-palette.test.mjs
```
