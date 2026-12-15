# Créer un thème Odea

*English version: [themes.md](themes.md).*

Toute couleur de l'interface Odea vit dans des variables CSS déclarées dans `web/odea.css` — aucune couleur en dur n'est autorisée hors des blocs de jetons. L'attribut `data-theme` (`sombre` ou `clair`), `data-palette` (palette : `editorial` (par défaut), `sideral`, `emeraude`, `forge`, `obsidienne`, `nocturne`), `data-style3d` (style de la vue Réseau 3D : `g` Sidéral, `i` Hologramme, `j` Prisme) et `data-sol` (repère au sol : `aucun`, par défaut, ou `radar`, `points`, `grille`) sont posés sur `<html>` avant le premier rendu par `web/js/theme-boot.js`, puis mis à jour à chaud par `web/js/theme.js` (événement `odea:theme`).

Sept thèmes inclus, changés en un clic : **Éditorial** (le défaut), **Sidéral**, **Émeraude**, **Forge**, **Obsidienne**, **Nocturne** (sombres) et **Halo Clair** (clair). Votre propre palette n’a besoin que des variables CSS listées ci-dessous.

## Architecture des blocs CSS

- `:root` — jetons sombres de base (**Sidéral** : `#05070f` / `#8f9bff`).
- `[data-theme="clair"]` — thème **Halo Clair** (fond perle, cartes blanches).
- `:root[data-theme="sombre"][data-palette="<id>"]` — surcharges d'une palette sombre (`editorial`, `emeraude`, `forge`, `obsidienne`, `nocturne`). Ne s'appliquent jamais en mode clair.

Les jetons de la scène 3D (`--scene-*`) suivent exactement la même structure dans la section « Vue d'ensemble » d'`odea.css`.

## Les variables essentielles d'une palette sombre

Un bloc `:root[data-theme="sombre"][data-palette="<id>"]` hérite des jetons de `:root` (`--live`, `--warn`, `--bad`, polices, palet des dépôts…) et n'a besoin que des variables ci-dessous :

```css
:root[data-theme="sombre"][data-palette="mon-theme"] {
  /* 1. Surfaces opaques et leurs triplets RGB (pour rgba(var(--*-rgb), …)) */
  --bg: #05070f;
  --panel: #0a1024;
  --panel-2: #111a38;
  --bg-rgb: 5,7,15;
  --panel-rgb: 10,16,36;
  --panel-2-rgb: 17,26,56;

  /* 2. Traits, textes et contraste sur accent */
  --line: #222e58;
  --ligne-forte: #313c6c;
  --text: #eef1ff;
  --muted: #aab6de;
  --faint: #96a3d2;
  --tool: #c3ccff;
  --on-accent: #05070f;       /* texte sur bouton --accent / --grad-* / --warn */

  /* 3. Accents et dégradés */
  --accent: #8f9bff;
  --accent-rgb: 143,155,255;
  --accent-fond: #2a2f5e;      /* Mermaid : activations, tâches actives */
  --accent-2: #3fd9ff;
  --accent-2-rgb: 63,217,255;
  --grad-1: #8f8dff;
  --grad-2: #5c9dff;
  --grad-3: #3fd9ff;
  --title-2: #b1b8ff;
  --title-3: #8fe6ff;

  /* 4. Voiles Halo (toujours posés sur une surface opaque, jamais backdrop-filter) */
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

Compléments recommandés :
- **Ascenseurs & scène 3D** : `--barre`, `--bar-hover`, `--neighbor-rgb`, et un second bloc `:root[data-theme="sombre"][data-palette="mon-theme"]` pour `--scene-fond`, `--scene-aurore-1..3`, `--scene-chaleur-0..4`, `--scene-fil-*`, `--scene-humain-*`, `--scene-electron-*`, `--scene-gris`, `--scene-session-eteinte`, `--scene-hors`, `--scene-voisin`, `--scene-equipe`, `--scene-wave*`.
- **Habillage HUD optionnel** (fin d'`odea.css`) : toutes les couleurs doivent passer par `var(--...)` ou `rgba(var(--*-rgb), …)`. Éviter `backdrop-filter` (lisibilité du texte) et `clip-path` sur les cartes (rogne les ombres, halos et menus déroulants).

Les ondes au pied d'une session, dans la vue Réseau (son niveau), sont dessinées par cinq jetons de la scène : un thème change leur aspect sans toucher au code.

| Jeton | Valeur | Exemple |
|---|---|---|
| `--scene-wave` | couleur : jamais d'or, réservé à l'humain, et `>= 4,5:1` sur `--scene-fond` | `#cfe0ff` |
| `--scene-wave-sides` | forme : `0` pour un cercle, sinon le nombre de côtés (3 à 12) | `6` |
| `--scene-wave-stroke` | épaisseur du trait, en unités de la scène (0,4 à 2,4 ; deux ondes sont à 4,6 l'une de l'autre) | `1.2` |
| `--scene-wave-dashes` | texture : nombre de tirets sur le tour, puis la part tracée (`0 1` : continu) | `6 0.84` |
| `--scene-wave-fill` | plein sous chaque trait, qui s'efface vers la colonne (0 à 0,6) | `0.38` |

### Les séries des graphiques

Chaque palette, sombre comme claire, définit aussi `--chart-1` … `--chart-6` et `--chart-other` (ce qui se cumule en « autres »), dans des teintes proches de ses accents. `theme.test.mjs` exige 3:1 sur `--bg` et `--panel`, des couleurs distinctes deux à deux, y compris pour un daltonien, et l'or laissé à l'humain.

## Brancher la palette dans le menu `⋯`

1. **`js/theme-pure.js`** : ajouter l'identifiant dans `PALETTES` et son libellé dans `LIBELLES_PALETTE`.
2. **`js/theme-boot.js`** : ajouter l'identifiant à la garde de `localStorage.getItem('odea.palette')` (évite tout flash au chargement).
3. **`odea.css`** : ajouter le jeton `--pal-<id>` dans `:root` et la règle `.pal-puce.pal-<id> { background: var(--pal-<id>); }`.
4. **`tests/front/theme.test.mjs`** : ajouter la palette à `TOUTES_PALETTES` pour verrouiller son contraste WCAG AA.

## Valider son thème

```bash
# Contraste WCAG >= 4,5:1 sur tous les textes, fonds composés (aurore, bulle,
# barre), boutons dégradés, titres, Mermaid, absence de couleurs en dur :
node tests/front/theme.test.mjs

# Tableau détaillé des ratios de contraste pour chaque palette :
node tests/front/theme.test.mjs --rapport

# Cohérence des jetons --scene-* avec le repli de la vue Réseau :
node tests/front/reseau-palette.test.mjs
```
