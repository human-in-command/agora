/*
 * Agora v2 — the user's interface, theme-boot.js: the theme, dark palette and 3D style set
 * BEFORE the first render. Classic, synchronous script of <head>, after agora.css (the CSP
 * allows no inline script): an ES module only runs once the page is parsed, too late, and
 * the page would have time to show in the wrong theme. Same keys and rules as theme-pure.js
 * (`agora.theme`, `agora.palette`, `agora.style3d`). theme.js takes over (⋯ menu, system
 * preference change, other tabs).
 */
(function () {
  var choice = 'systeme';
  var colorPalette = 'editorial';
  var style3d = 'g';
  var floor = 'radar';
  try {
    var v = window.localStorage.getItem('agora.theme');
    if (v === 'sombre' || v === 'clair') choice = v;
    var p = window.localStorage.getItem('agora.palette');
    if (p === 'sideral' || p === 'emeraude' || p === 'forge' || p === 'obsidienne' || p === 'nocturne' || p === 'editorial') colorPalette = p;
    var s = window.localStorage.getItem('agora.style3d');
    if (s === 'g' || s === 'i' || s === 'j') style3d = s;
    var sl = window.localStorage.getItem('agora.sol');
    if (sl === 'radar' || sl === 'points' || sl === 'grille' || sl === 'aucun') floor = sl;
  } catch (e) { /* storage refused: default values */ }
  var systemLight = !!(window.matchMedia && window.matchMedia('(prefers-color-scheme: light)').matches);
  var light = choice === 'clair' || (choice === 'systeme' && systemLight);
  var root = document.documentElement;
  root.dataset.theme = light ? 'clair' : 'sombre';
  root.dataset.palette = colorPalette;
  root.dataset.style3d = style3d;
  root.dataset.sol = floor;
  // The browser bar (mobile): the header panel of the theme and palette.
  var panel = getComputedStyle(root).getPropertyValue('--panel').trim();
  var metas = document.querySelectorAll('meta[name="theme-color"]');
  if (panel) for (var i = 0; i < metas.length; i++) metas[i].setAttribute('content', panel);
}());
