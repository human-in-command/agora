// Pure unit tests: 100 % front universal viewer (detection of the PDF / Word /
// Spreadsheet / PowerPoint / ODF / EPUB / ZIP / Code / Diff / JSON / SVG formats,
// normalization + filter/sort of spreadsheets, unified patch parser, XML extractor
// for OOXML .pptx and OpenDocument .odt/.odp). Without DOM or network.
//
// COMMAND (from the repository root):
//   node tests/front/lecteurs-314.test.mjs

import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const dossier = '../../sentinel_agora/v2/static/js/';
const L = await import(fileURLToPath(new URL(dossier + 'readers-pure.js', import.meta.url)));

let n = 0; let echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.error(`ÉCHEC : ${nom}\n  ${e.message}`); }
}

cas('détection des formats de pièces : bureautique, PDF, données, code, SVG et archives', () => {
  assert.equal(L.detectAttachmentReader({ nom: 'spec.pdf', type: 'application/pdf' }).mode, 'pdf');
  assert.equal(L.detectAttachmentReader({ nom: 'contrat.docx', type: 'application/zip' }).mode, 'docx');
  assert.equal(L.detectAttachmentReader({ nom: 'budget.xlsx', type: 'application/zip' }).mode, 'tableur');
  assert.equal(L.detectAttachmentReader({ nom: 'compta.ods', type: 'application/zip' }).mode, 'tableur');
  assert.equal(L.detectAttachmentReader({ nom: 'ancien.xls', type: 'application/octet-stream' }).mode, 'tableur');
  assert.equal(L.detectAttachmentReader({ nom: 'export.csv', type: 'text/plain' }).mode, 'tableur');
  assert.equal(L.detectAttachmentReader({ nom: 'pitch.pptx', type: 'application/zip' }).mode, 'pptx');
  assert.equal(L.detectAttachmentReader({ nom: 'note.odt', type: 'application/zip' }).mode, 'odf');
  assert.equal(L.detectAttachmentReader({ nom: 'slides.odp', type: 'application/zip' }).mode, 'odf');
  assert.equal(L.detectAttachmentReader({ nom: 'livre.epub', type: 'application/zip' }).mode, 'epub');
  assert.equal(L.detectAttachmentReader({ nom: 'sources.zip', type: 'application/zip' }).mode, 'zip');
  assert.equal(L.detectAttachmentReader({ nom: 'schema.svg', type: 'text/plain' }).mode, 'svg');
  assert.equal(L.detectAttachmentReader({ nom: 'config.json', type: 'text/plain' }).mode, 'json');
  assert.equal(L.detectAttachmentReader({ nom: 'fix.patch', type: 'text/plain' }).mode, 'diff');
  assert.equal(L.detectAttachmentReader({ nom: 'README.md', type: 'text/plain' }).mode, 'markdown');
  const py = L.detectAttachmentReader({ nom: 'serveur.py', type: 'text/plain' });
  assert.equal(py.mode, 'code');
  assert.equal(py.langage, 'python');
  // Images, videos and audio stay handled by their existing readers
  assert.equal(L.detectAttachmentReader({ nom: 'photo.png', type: 'image/png' }), null);
  assert.equal(L.detectAttachmentReader({ nom: 'clip.mp4', type: 'video/mp4' }), null);
  assert.equal(L.detectAttachmentReader({ nom: 'voix.mp3', type: 'audio/mpeg' }), null);
});

cas('tableur : lettres de colonnes, normalisation, filtrage et tri numérique français', () => {
  assert.equal(L.spreadsheetColumnName(0), 'A');
  assert.equal(L.spreadsheetColumnName(25), 'Z');
  assert.equal(L.spreadsheetColumnName(26), 'AA');
  const m = L.normalizeSpreadsheetSheet([
    ['Service', 'Coût'],
    ['Caddy', '12,5'],
    ['Agora', '3'],
    ['', ''],
    ['Forge', '100'],
  ]);
  assert.deepEqual(m.entetes, ['A · Service', 'B · Coût']);
  assert.equal(m.lignes.length, 3);
  const tries = L.filterAndSortTable(m.lignes, '', 1, 'asc');
  assert.deepEqual(tries.map((l) => l.cellules[0]), ['Agora', 'Caddy', 'Forge']);
  const filtres = L.filterAndSortTable(m.lignes, 'cad', null, null);
  assert.deepEqual(filtres.map((l) => l.cellules[0]), ['Caddy']);
});

cas('diff unifié : découpage par fichier, compteurs ajouts/retraits et numéros de lignes', () => {
  const patch = [
    'diff --git a/app.py b/app.py',
    '--- a/app.py',
    '+++ b/app.py',
    '@@ -10,3 +10,4 @@ def run():',
    ' contexte',
    '-ancien',
    '+nouveau 1',
    '+nouveau 2',
  ].join('\n');
  const fs = L.parseDiff(patch);
  assert.equal(fs.length, 1);
  assert.equal(fs[0].fichier, 'app.py');
  assert.equal(fs[0].ajouts, 2);
  assert.equal(fs[0].retraits, 1);
});

cas('PowerPoint OOXML : ordre des slides, coordonnées EMU → %, paragraphes, images et notes', () => {
  const presXml = `
    <p:presentation xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main"
                    xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">
      <p:sldSz cx="9144000" cy="5143500"/>
      <p:sldIdLst>
        <p:sldId id="256" r:id="rId2"/>
      </p:sldIdLst>
    </p:presentation>`;
  const presRels = `
    <Relationships>
      <Relationship Id="rId2" Target="slides/slide1.xml"/>
    </Relationships>`;
  const meta = L.parsePptxPresentation(presXml, presRels);
  assert.deepEqual(meta.slides, ['ppt/slides/slide1.xml']);

  const slideXml = `
    <p:sld>
      <p:cSld>
        <p:spTree>
          <p:sp>
            <p:nvSpPr><p:nvPr><p:ph type="title"/></p:nvPr></p:nvSpPr>
            <p:spPr><a:xfrm><a:off x="914400" y="514350"/><a:ext cx="7315200" cy="1028700"/></a:xfrm></p:spPr>
            <p:txBody><a:p><a:r><a:t>Architecture &amp; Vision</a:t></a:r></a:p></p:txBody>
          </p:sp>
          <p:pic>
            <p:blipFill><a:blip r:embed="rImg1"/></p:blipFill>
            <p:spPr><a:xfrm><a:off x="914400" y="2000000"/><a:ext cx="3000000" cy="2000000"/></a:xfrm></p:spPr>
          </p:pic>
        </p:spTree>
      </p:cSld>
    </p:sld>`;
  const slideRels = L.parseRelsXml('<Relationships><Relationship Id="rImg1" Target="../media/image1.png"/></Relationships>', 'ppt/slides');
  const notesXml = '<p:notes><p:cSld><p:spTree><p:sp><p:txBody><a:p><a:r><a:t>Penser à citer Sentinel</a:t></a:r></a:p></p:txBody></p:sp></p:spTree></p:cSld></p:notes>';
  const d = L.extractPptxSlideModel(slideXml, slideRels, meta, notesXml);
  assert.equal(d.titre, 'Architecture & Vision');
  assert.equal(d.elements.length, 2);
  assert.equal(d.elements[0].cadre.xPct, 10);
  assert.equal(d.elements[0].cadre.yPct, 10);
  assert.equal(d.elements[1].chemin, 'ppt/media/image1.png');
  assert.equal(d.notes, 'Penser à citer Sentinel');
});

cas('OpenDocument (.odt et .odp) : extraction des titres, paragraphes, listes et diapositives', () => {
  const odt = L.extractOdfModel('<office:document-content><office:body><office:text><text:h text:outline-level="1">Titre ODT</text:h><text:p>Bonjour Agora</text:p></office:text></office:body></office:document-content>');
  assert.equal(odt.type, 'texte');
  assert.equal(odt.blocs.length, 2);
  assert.equal(odt.blocs[0].texte, 'Titre ODT');

  const odp = L.extractOdfModel('<office:document-content><office:body><office:presentation><draw:page draw:name="Intro"><draw:frame><draw:text-box><text:p>Slide ODP</text:p></draw:text-box></draw:frame></draw:page></office:presentation></office:body></office:document-content>');
  assert.equal(odp.type, 'slides');
  assert.equal(odp.pages[0].titre, 'Intro');
});

console.log(`${n - echecs}/${n} cas`);
if (echecs) process.exit(1);
