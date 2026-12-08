/*
 * Agora v2 — the user's interface, network-icons.js:
 * the drawing specific to each tool icon of the Network view sessions (split out of
 * network-scene.js, which keeps canvases, textures and their cache). Each function draws into
 * the 2D context `g` of a square canvas of center `m`, according to the icon (`outil`, the
 * `icone` of the tool sheet, outils.js: claude, cursor, zcode, codex, gemini; anything else:
 * `autre`).
 *
 * DESSINS: per icon, `forme` (the full shape of the Advanced rendering; absent: that of
 * `autre`), `signe` (hollowed out of this shape) and `icosa` (the sign at the center of the
 * icosa of the Plain rendering). One more icon: one entry here, and its name in ICONES of
 * the sheet.
 */

const DRAWINGS = {
  claude: {
    signe(g, m) {
      g.lineWidth = 10;
      for (let i = 0; i < 4; i++) {
        const a = i * Math.PI / 4;
        g.beginPath();
        g.moveTo(m - 34 * Math.cos(a), m - 34 * Math.sin(a));
        g.lineTo(m + 34 * Math.cos(a), m + 34 * Math.sin(a));
        g.stroke();
      }
    },
    icosa(g, m) {
      g.lineWidth = 7;
      for (let i = 0; i < 4; i++) {
        const a = i * Math.PI / 4;
        g.beginPath(); g.moveTo(m - 25 * Math.cos(a), m - 25 * Math.sin(a)); g.lineTo(m + 25 * Math.cos(a), m + 25 * Math.sin(a)); g.stroke();
      }
    },
  },
  cursor: {
    forme(g, m) {
      for (let i = 0; i < 6; i++) {
        const a = -Math.PI / 2 + i * Math.PI / 3;
        g.lineTo(m + 60 * Math.cos(a), m + 60 * Math.sin(a));
      }
    },
    signe(g, m) {
      g.lineWidth = 9;
      g.beginPath();
      for (const i of [0, 2, 4]) {
        const a = -Math.PI / 2 + i * Math.PI / 3;
        g.moveTo(m, m); g.lineTo(m + 46 * Math.cos(a), m + 46 * Math.sin(a));
      }
      g.stroke();
    },
    icosa(g, m) {
      g.lineWidth = 7;
      g.beginPath();
      for (const i of [0, 2, 4]) { const a = -Math.PI / 2 + i * Math.PI / 3; g.moveTo(m, m); g.lineTo(m + 30 * Math.cos(a), m + 30 * Math.sin(a)); }
      g.stroke();
    },
  },
  zcode: {
    forme(g, m) {
      g.moveTo(m, m - 62); g.lineTo(m + 62, m); g.lineTo(m, m + 62); g.lineTo(m - 62, m);
    },
    signe(g, m) {
      g.lineWidth = 11;
      g.beginPath();
      g.moveTo(m - 22, m - 22); g.lineTo(m + 22, m - 22); g.lineTo(m - 22, m + 22); g.lineTo(m + 22, m + 22);
      g.stroke();
    },
    icosa(g, m) {
      g.lineWidth = 8;
      g.beginPath(); g.moveTo(m - 17, m - 17); g.lineTo(m + 17, m - 17); g.lineTo(m - 17, m + 17); g.lineTo(m + 17, m + 17); g.stroke();
    },
  },
  codex: {
    forme(g, m) {
      // a terminal (rounded square), the hollowed ">_" prompt
      g.roundRect(m - 54, m - 54, 108, 108, 22);
    },
    signe(g, m) {
      g.lineWidth = 10;
      g.beginPath();
      g.moveTo(m - 28, m - 22); g.lineTo(m - 6, m); g.lineTo(m - 28, m + 22);
      g.moveTo(m + 4, m + 24); g.lineTo(m + 30, m + 24);
      g.stroke();
    },
    icosa(g, m) {
      g.lineWidth = 7;
      g.beginPath(); g.moveTo(m - 20, m - 16); g.lineTo(m - 4, m); g.lineTo(m - 20, m + 16);
      g.moveTo(m + 3, m + 18); g.lineTo(m + 22, m + 18); g.stroke();
    },
  },
  gemini: {
    forme(g, m) {
      // the four-pointed star with curved sides
      g.moveTo(m, m - 64);
      g.quadraticCurveTo(m + 8, m - 8, m + 64, m);
      g.quadraticCurveTo(m + 8, m + 8, m, m + 64);
      g.quadraticCurveTo(m - 8, m + 8, m - 64, m);
      g.quadraticCurveTo(m - 8, m - 8, m, m - 64);
    },
    signe(g, m) {
      g.beginPath(); g.arc(m, m, 12, 0, Math.PI * 2); g.fill();
    },
    icosa(g, m) {
      g.beginPath();
      g.moveTo(m, m - 28);
      g.quadraticCurveTo(m + 4, m - 4, m + 28, m);
      g.quadraticCurveTo(m + 4, m + 4, m, m + 28);
      g.quadraticCurveTo(m - 4, m + 4, m - 28, m);
      g.quadraticCurveTo(m - 4, m - 4, m, m - 28);
      g.fill();
    },
  },
  autre: {
    forme(g, m) {
      g.arc(m, m, 58, 0, Math.PI * 2);
    },
    signe(g, m) {
      g.beginPath(); g.arc(m, m, 16, 0, Math.PI * 2); g.fill();
    },
    icosa(g, m) {
      g.beginPath(); g.arc(m, m, 14, 0, Math.PI * 2); g.fill();
    },
  },
};

/** The icons that have their drawing (others take that of `autre`). */
export const DRAWN_ICONS = Object.keys(DRAWINGS);

function drawing(tool, what) {
  const d = Object.hasOwn(DRAWINGS, tool) ? DRAWINGS[tool] : DRAWINGS.autre;
  return d[what] || DRAWINGS.autre[what];
}

/**
 * The full shape of the icon of the Advanced rendering (the path, between beginPath and
 * closePath of iconTexture).
 */
export function iconShape(g, tool, m) {
  drawing(tool, 'forme')(g, m);
}

/** The tool sign, hollowed out of the Advanced rendering icon. */
export function iconSign(g, tool, m) {
  drawing(tool, 'signe')(g, m);
}

/** The tool sign at the center of the icosa of the Plain rendering. */
export function icosaSign(g, tool, m) {
  drawing(tool, 'icosa')(g, m);
}
