# Mermaid — provenance (SENTINEL-212, lot 2)

Vendangé une fois au développement (30/09/2026) depuis le CDN jsdelivr ;
au rendu, plus aucune requête externe : l'interface sert ce fichier tel
quel (exception interface — la route serveur `/v2/ui/vendor/mermaid/…`,
liste fermée d'une entrée, cache d'une semaine conseillé comme KaTeX).

- Version : **11.17.2** (dernière stable 11.x au 30/09/2026, registre npm)
- Source : https://cdn.jsdelivr.net/npm/mermaid@11.17.2/dist/mermaid.min.js
- Licence : MIT (Mermaid — https://github.com/mermaid-js/mermaid). Le
  bundle embarque ses dépendances (dompurify, dagre…) sous leurs licences
  respectives (MIT / Apache-2.0 / MPL-2.0), comme publié par le projet.
- Contenu : le fichier unique ci-dessous. Rien d'autre — pas de source
  map, pas de polices (le thème demande les IBM Plex de l'interface,
  déjà servies par `/v2/ui/fonts/`).

## Pourquoi le fichier local porte un autre nom que sur le CDN

Le brief convenait d'un `mermaid.min.mjs` ESM monofichier : **ce fichier
n'existe dans aucune version de mermaid**. Vérifié sur le registre au
30/09/2026 : les builds ESM (`mermaid.esm.min.mjs`) sont tous découpés —
un chargeur de ~30 Ko qui importe des chunks relatifs (542 fichiers,
44 Mo en 11.17.2), incompatible avec une vendange à liste fermée et loin
du poids visé (~3 Mo). Le seul bundle officiel autonome est le build UMD
`mermaid.min.js` (3,57 Mo) : c'est lui qui est posé ici, sous son nom
réel (le brief convenait d'un `.mjs` ESM monofichier — inexistant ; à la
recette, l'orchestrateur a rebaptisé le fichier de `mermaid.min.mjs` en
`mermaid.min.js` : un UMD n'est pas un module, le nom ne doit pas le dire).

Conséquence mécanique, vérifiée au navigateur : ce build UMD (esbuild,
espace de noms `__esbuild_esm_mermaid_nm` déclaré par `var` en tête de
fichier) **ne peut pas être chargé par `import()` dynamique** — évalué
comme module, le `var` reste module-local et la dernière ligne
(`globalThis["mermaid"] = globalThis.__esbuild_esm_mermaid_nm["mermaid"].default`)
jette `TypeError`. Il est donc chargé paresseusement par injection d'une
balise `<script>` same-origin — le patron maison du bundle 3D
(`chargerBundle3D`, SENTINEL-180) : accepté par la CSP (`script-src
'self'`), tout aussi paresseux, même dégradation propre en cas d'échec.

## Empreinte sha256 (`sha256sum`)

```
581ed7d74bd9048d0e3a91363927d72ef22942d7722546b27f7cc29e35390eb8  mermaid.min.js
```
