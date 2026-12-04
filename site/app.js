// Language, tabs and reveal-on-scroll. No dependency, no network call.
const root = document.documentElement;
root.classList.add('ready');

// French is shown when the browser asks for it; the choice made with the switch is remembered.
const nodes = [...document.querySelectorAll('[data-fr]')];
nodes.forEach((n) => { n.dataset.en = n.innerHTML; });

// Short labels inside the demo cards are translated in place, text node by text node.
const FR = {
 "FOR YOU · ONE DECISION": "POUR TOI · UNE DÉCISION",
 "6 MIN AGO": "IL Y A 6 MIN",
 "FOR YOU": "POUR TOI",
 "Which lifetime?": "Quelle durée de vie ?",
 "24 hours": "24 heures",
 "72 hours, rotated": "72 heures, avec rotation",
 "ROUND 2 · 8 PIECES": "TOUR 2 · 8 PIÈCES",
 "ROUND 2": "TOUR 2",
 "3 KEPT": "3 GARDÉES",
 "3 KEPT · 2 TO REDO": "3 GARDÉES · 2 À REFAIRE",
 "5 OF 8 REVIEWED": "5 SUR 8 RELUES",
 "KEPT": "GARDÉE",
 "REDO": "REFAIRE",
 "NEW": "NOUVEAU",
 "Keep": "Garder",
 "Redo": "Refaire",
 "Discard": "Écarter",
 "TO DECIDE": "À TRANCHER",
 "TO REVIEW": "À RELIRE",
 "IMAGE": "IMAGE",
 "TEXT": "TEXTE",
 "VIDEO · 0:42": "VIDÉO · 0:42",
 "PDF · 12 PAGES": "PDF · 12 PAGES",
 "CHANGES SINCE YOUR LAST READ": "CHANGEMENTS DEPUIS VOTRE DERNIÈRE LECTURE",
 "1 QUESTION": "1 QUESTION",
 "VAT & INVOICE AUDIT": "CONTRÔLE TVA ET FACTURES",
 "FROM COVER STUDIO": "DE L'ATELIER COUVERTURES",
 "Cut the adjective. The orchard does the work.": "Coupe l'adjectif. Le verger suffit.",
 "Agreed. Option B rewritten, option A dropped.": "D'accord. Option B réécrite, option A abandonnée.",
 "Totals match the bank export, except one line.": "Les totaux collent au relevé bancaire, sauf une ligne.",
 "0417 appears in March and in April. Refund or credit note?": "La 0417 apparaît en mars et en avril. Remboursement ou avoir ?",
 "Stripe rejects reused keys after 24 h.": "Stripe refuse les clés réutilisées après 24 h.",
 "Mobile retries can span 60 h offline.": "Les relances mobiles peuvent durer 60 h hors ligne.",
 "Invoice 0417, billed twice": "Facture 0417, facturée deux fois",
 "Autumn list: cover options": "Catalogue d'automne : pistes de couverture",
 "Back cover, option B": "Quatrième de couverture, option B",
 "Back cover, option B.": "Quatrième de couverture, option B.",
 "Print specifications, draft 3": "Spécifications d'impression, version 3",
 "A gripping story of two brothers.": "L'histoire poignante de deux frères.",
 "Two brothers, one orchard.": "Deux frères, un verger.",
 "Two brothers, one orchard, and the summer neither of them mentions.": "Deux frères, un verger, et l'été dont aucun des deux ne parle.",
 "Love the light. Title one size up, please.": "J'aime la lumière. Le titre un cran plus grand, s'il te plaît.",
 "Where do we stand?": "Où en est-on ?",
 "Shorter, please": "Plus court, s'il te plaît",
 "Show me what changed": "Montre-moi ce qui a changé",
 "Go ahead": "Vas-y",
 "backup": "secours",
 "Design tools": "Outils de création",
 "Hosting": "Hébergement",
 "Vendor renewals": "Renouvellements fournisseurs",
 "Copy Editor": "Correcteur",
 "Blurb Writer": "Rédacteur",
 "Ledger Clerk": "Comptable",
 "Invoice Auditor": "Contrôleur des factures"
};
const texts = [];
const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
while (walker.nextNode()) {
  const t = walker.currentNode;
  const key = t.nodeValue.trim();
  if (FR[key] && !t.parentElement.closest('[data-fr], pre')) texts.push({ node: t, en: t.nodeValue, fr: t.nodeValue.replace(key, FR[key]) });
}
function setLang(lang) {
  root.lang = lang;
  nodes.forEach((n) => { n.innerHTML = lang === 'fr' ? n.dataset.fr : n.dataset.en; });
  texts.forEach((t) => { t.node.nodeValue = lang === 'fr' ? t.fr : t.en; });
  document.querySelectorAll('#lang b').forEach((b) => b.classList.toggle('on', b.dataset.l === lang));
}
let saved = null;
try { saved = localStorage.getItem('agora.site.lang'); } catch (e) { /* storage may be blocked */ }
let lang = saved || ((navigator.language || 'en').toLowerCase().startsWith('fr') ? 'fr' : 'en');
setLang(lang);
const sw = document.getElementById('lang');
if (sw) sw.addEventListener('click', () => {
  lang = lang === 'fr' ? 'en' : 'fr';
  try { localStorage.setItem('agora.site.lang', lang); } catch (e) { /* keep the choice for this visit only */ }
  setLang(lang);
});

// Tabbed screenshots: one image and one caption per tab.
document.querySelectorAll('.tabset').forEach((set) => {
  const img = set.querySelector('.shot img');
  const caps = [...set.querySelectorAll('.caps p')];
  set.querySelectorAll('.tb').forEach((b) => b.addEventListener('click', () => {
    set.querySelectorAll('.tb').forEach((x) => x.classList.toggle('on', x === b));
    img.src = b.dataset.img;
    caps.forEach((p, i) => p.classList.toggle('on', String(i) === b.dataset.cap));
  }));
});

const io = new IntersectionObserver((es) => es.forEach((e) => {
  if (e.isIntersecting) { e.target.classList.add('in'); io.unobserve(e.target); }
}), { threshold: 0.12 });
document.querySelectorAll('.rv').forEach((e) => io.observe(e));
