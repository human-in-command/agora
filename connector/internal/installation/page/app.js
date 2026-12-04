// The local installation page. No data is inserted as HTML: textContent only.
'use strict';
(function () {
  const titres = {
    outil: ['Tools to connect', 'Hooks are only installed for checked tools.'],
    racine: ['Folders and repositories', 'Folders where Agora looks for your session repositories.'],
    racine_confiance: ['Trust new repositories', 'Checked: any repository under this folder, even created later, is approved for Claude Code and cursor-agent, unless unchecked.'],
    depot: ['Approved repositories', 'Claude Code and cursor-agent are only spawned, and granted trust, in a checked repository.'],
    compte: ['Accounts', 'Accounts whose quotas Agora reads.'],
    environnement: ['Environments to exclude', 'Checked: excluded from discovery (Docker…).'],
    ancien: ['Previous Agora installation', 'Leftovers recognized one by one from an earlier installation (Python client, v1): they declare each session a second time. Nothing is checked: check what should be permanently deleted. Any still-valid token is revoked in Agora before removal.']
  };
  const ordre = ['outil', 'racine', 'racine_confiance', 'depot', 'compte', 'environnement', 'ancien'];
  // The naming rule, said at the field (the server's RE_MACHINE).
  const RE_MACHINE = /^(?!agora$)[a-z0-9][a-z0-9-]{0,62}$/;  // "agora" is reserved
  const REGLE_NOM = 'Lowercase letters, digits and hyphens, at most 63 characters, no leading hyphen, other than "agora".';
  let detection = null, fin = 0, envoye = false, dernierSigne = 0;
  let verif = null, verifTimer = null, verifSeq = 0;
  const $ = (id) => document.getElementById(id);
  const el = (tag, cls, texte) => { const e = document.createElement(tag); if (cls) e.className = cls; if (texte !== undefined) e.textContent = texte; return e; };

  function msg(t, err) { const m = $('msg'); m.textContent = t || ''; m.className = 'msg' + (err ? ' err' : ''); }

  function ligne(e) {
    const l = el('label', 'ligne');
    const c = el('input'); c.type = 'checkbox'; c.checked = e.coche; c.dataset.id = e.id;
    c.dataset.defaut = e.coche ? '1' : '0';
    const t = el('span');
    t.appendChild(el('span', 'lib', e.libelle));
    if (e.detail) t.appendChild(el('span', e.genre === 'ancien' ? 'det multi' : 'det', e.detail));
    const maj = () => l.classList.toggle('off', !c.checked && e.genre !== 'environnement' && e.genre !== 'ancien');
    if (e.genre === 'ancien') l.classList.add('ancien');
    c.addEventListener('change', maj);
    maj();
    l.appendChild(c); l.appendChild(t);
    return l;
  }

  function afficher() {
    const d = detection;
    const m = $('machine'); m.textContent = '';
    if (d.enrolee) {
      m.appendChild(el('span', 'mono', d.machine));
      m.appendChild(el('span', 'faint', '  already enrolled on Agora'));
    } else {
      const i = el('input'); i.type = 'text'; i.id = 'nom'; i.value = d.machine; i.autocomplete = 'off';
      i.spellcheck = false; i.maxLength = 63;
      i.setAttribute('aria-label', 'Machine name');
      i.setAttribute('aria-describedby', 'nom-regle nom-etat');
      m.appendChild(i);
      const r = el('p', 'aide regle', 'The name under which this machine will be enrolled. ' + REGLE_NOM); r.id = 'nom-regle';
      m.appendChild(r);
      const st = el('div', 'nom-etat'); st.id = 'nom-etat'; st.setAttribute('role', 'status');
      m.appendChild(st);
      i.addEventListener('input', () => nomChange(false));
      verif = d.verification || null;
      nomChange(true);
    }
    const s = $('sections'); s.textContent = '';
    for (const g of ordre) {
      const items = d.elements.filter((e) => e.genre === g);
      if (!items.length) continue;
      const c = el('section', 'carte'); c.id = 'section-' + g;
      c.appendChild(el('h2', '', titres[g][0]));
      c.appendChild(el('p', 'aide', titres[g][1]));
      for (const e of items) c.appendChild(ligne(e));
      s.appendChild(c);
    }
    const n = $('notes'); n.textContent = '';
    for (const t of d.notes || []) n.appendChild(el('p', 'note', t));
  }

  /** The name checked while typing: the rule first (local), then Agora
   *  (free, already enrolled, reinstalled by this code). Already enrolled:
   *  the choice "Remplacer la machine X", then validated in Agora by the
   *  administrator. */
  function nomChange(initial) {
    const nom = $('nom').value.trim();
    const st = $('nom-etat');
    clearTimeout(verifTimer);
    if (!RE_MACHINE.test(nom)) {
      st.textContent = ''; st.className = 'nom-etat err';
      st.textContent = nom ? 'Invalid name: ' + REGLE_NOM : 'Name required.';
      $('valider').disabled = true;
      return;
    }
    $('valider').disabled = envoye;
    if (verif && verif.machine === nom) { montrerVerif(verif); return; }
    if (initial) { st.textContent = ''; st.className = 'nom-etat'; return; }
    st.textContent = 'Checking name with Agora…'; st.className = 'nom-etat faint';
    const seq = ++verifSeq;
    verifTimer = setTimeout(async () => {
      try {
        const r = await fetch('/api/verifier-nom?machine=' + encodeURIComponent(nom));
        const v = await r.json();
        if (seq !== verifSeq) return;
        verif = v.etat ? v : null;
        if (verif) montrerVerif(verif); else { st.textContent = ''; }
      } catch (e) { /* validation will tell the rest */ }
    }, initial ? 0 : 400);
  }

  function montrerVerif(v) {
    const st = $('nom-etat'); st.textContent = '';
    st.className = 'nom-etat ' + ({ libre: 'ok', existe: 'warn', liee: 'warn' }[v.etat] || 'faint');
    if (v.etat === 'existe') {
      st.appendChild(el('div', '', v.message + '.'));
      const l = el('label', 'ligne remplacer');
      const c = el('input'); c.type = 'checkbox'; c.id = 'remplacer';
      const t = el('span');
      t.appendChild(el('span', 'lib', 'Replace machine ' + v.machine + ' (its token will be revoked)'));
      t.appendChild(el('span', 'det', 'Replacement is confirmed in Agora: a short code will appear here to approve in the Enrollments view. Otherwise, pick another name.'));
      l.appendChild(c); l.appendChild(t);
      st.appendChild(l);
      return;
    }
    if (v.message) st.appendChild(el('div', '', v.message));
  }

  function compte() {
    const r = Math.max(0, Math.round((fin - Date.now()) / 1000));
    $('reste').textContent = envoye ? '' : Math.floor(r / 60) + ' min ' + String(r % 60).padStart(2, '0') + ' left';
  }

  function signe() {
    const t = Date.now();
    if (envoye || t - dernierSigne < 20000) return;
    dernierSigne = t;
    fetch('/api/signe', { method: 'POST' }).then((r) => r.text()).catch(() => {});
  }

  async function suivre() {
    let v;
    try {
      const r = await fetch('/api/avancement');
      if (!r.ok) throw new Error('HTTP ' + r.status);
      v = await r.json();
    } catch (e) {
      msg('The local page stopped; check the terminal for the summary.', false);
      return;
    }
    const o = $('etapes'); o.textContent = '';
    for (const e of v.etapes) {
      const li = el('li');
      const lib = { en_cours: 'in progress', fait: 'done', echec: 'failed', saute: 'skipped' }[e.etat] || e.etat;
      li.appendChild(el('span', 'etat ' + e.etat, lib));
      li.appendChild(el('span', '', e.nom));
      if (e.detail) li.appendChild(el('pre', '', e.detail));
      o.appendChild(li);
    }
    const b = $('bilan'); b.textContent = '';
    for (const l of v.bilan || []) b.appendChild(el('div', '', l));
    if (v.fini) {
      // Installed, but an expected capability is missing.
      const manque = v.code === 0 && v.etapes.some((e) => e.etat === 'echec');
      b.appendChild(el('div', 'fin', v.code !== 0 ? 'Finished with an error (see above and the terminal). You may close this page.'
        : manque ? 'Installed, but not everything works yet: see "Verification" above (reason and what to do).'
          : 'Done. You may close this page.'));
      msg(v.code !== 0 ? 'Installation interrupted.' : manque ? 'Installed, action needed.' : 'Installation complete.', v.code !== 0 || manque);
      return;
    }
    setTimeout(suivre, 700);
  }

  async function valider() {
    const boites = Array.from(document.querySelectorAll('input[type=checkbox][data-id]'));
    const decoches = boites.filter((c) => !c.checked && c.dataset.defaut === '1').map((c) => c.dataset.id);
    const coches = boites.filter((c) => c.checked && c.dataset.defaut === '0').map((c) => c.dataset.id);
    const nom = $('nom') ? $('nom').value.trim() : '';
    const remplacer = !!($('remplacer') && $('remplacer').checked && verif && verif.etat === 'existe' && verif.machine === nom);
    if ($('nom') && !RE_MACHINE.test(nom)) { msg('Invalid name: ' + REGLE_NOM, true); return; }
    $('valider').disabled = true;
    msg('Confirming…');
    let r;
    try {
      r = await fetch('/api/valider', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ machine: nom, decoches, coches, remplacer }) });
    } catch (e) {
      msg('The local page is no longer responding: re-run agora install.', true);
      return;
    }
    if (r.status !== 202) {
      let t = 'refusal ' + r.status;
      try { t = (await r.json()).erreur || t; } catch (e) { /* raw text */ }
      msg(t, true);
      $('valider').disabled = false;
      return;
    }
    clearTimeout(verifTimer); verifSeq++;
    envoye = true; compte();
    document.querySelectorAll('input').forEach((i) => { i.disabled = true; });
    $('avancement').hidden = false;
    msg('Applying choices…');
    suivre();
  }

  async function demarrer() {
    let r;
    try { r = await fetch('/api/detection'); } catch (e) { msg('Local page unreachable.', true); return; }
    if (!r.ok) { msg('Access denied: open the URL printed by agora install.', true); $('valider').disabled = true; return; }
    const j = await r.json();
    detection = j.detection;
    fin = Date.now() + j.reste_s * 1000;
    afficher();
    compte();
    setInterval(compte, 1000);
    $('valider').addEventListener('click', valider);
    for (const ev of ['click', 'keydown', 'scroll', 'pointermove', 'change']) document.addEventListener(ev, signe, { passive: true });
  }
  demarrer();
})();
