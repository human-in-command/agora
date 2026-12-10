// The words of the local installation page, in French and in English; `go` translates the
// sentences the binary writes in English (the terminal shows them as they are). A sentence
// without a translation is shown in English. Tests: tests/front/install-page.test.mjs.
'use strict';
globalThis.AgoraTexts = (function () {
  const words = {
    en: {
      title: 'Connect this machine',
      intro: 'Uncheck what you do not want to connect, then confirm. Everything else is set later in Agora, on the Machines screen.',
      machine: 'Machine',
      machine_name: 'Machine name',
      enrolled: 'already connected to Agora',
      name_hint: 'The name this machine will have in Agora. {rule}',
      name_rule: 'Lowercase letters, digits and hyphens, at most 63 characters, no leading hyphen, other than "agora".',
      name_invalid: 'Invalid name. {rule}',
      name_required: 'A name is needed.',
      name_checking: 'Checking the name with Agora…',
      name_free: '{machine}: this name is free.',
      name_taken: '{machine} already exists in Agora. If it is this machine, take the line of "Reconnect" on its card, Machines screen; otherwise, choose another name.',
      name_retired: '{machine} was retired from Agora. To bring it back, take the line of "Reconnect" next to it, Machines screen, "Retired"; otherwise, choose another name.',
      name_merged: '{machine} was merged into {into}. Choose another name.',
      name_bound: 'This code reconnects {machine}.',
      tools: 'Tools to connect',
      tools_hint: 'Agora only works with the checked tools.',
      no_tool: 'No tool found on this machine. Install one that Agora knows ({tools}): it shows up in Agora within a minute.',
      roots: 'Folders',
      roots_hint: 'Agora looks for your projects in the checked folders.',
      approved_one: 'One project already approved in Claude Code will be approved in Agora too. You can remove it on the Machines screen.',
      approved_many: '{n} projects already approved in Claude Code will be approved in Agora too. You can remove them on the Machines screen.',
      legacy: 'Previous Agora installation',
      legacy_hint: 'Leftovers of an earlier version: they declare each session twice. Nothing is checked: check what should be deleted for good. A token still valid is revoked in Agora first.',
      confirm: 'Confirm',
      confirming: 'Confirming…',
      refused: 'Refused ({status})',
      applying: 'In progress…',
      progress: 'Progress',
      details: 'Technical details',
      in_progress: 'in progress',
      done: 'done',
      failed: 'failed',
      skipped: 'skipped',
      ended: 'Done. You may close this page.',
      ended_missing: 'Connected, but not everything works yet: see the step that failed, above.',
      ended_error: 'Finished with an error, above. You may close this page.',
      said_ended: 'This machine is connected.',
      said_missing: 'Connected, action needed.',
      said_error: 'Interrupted.',
      time_left: '{min} min {s} left',
      closed: 'This page has closed: {again}.',
      stopped: 'The page stopped; the summary is in the terminal.',
      unreachable: 'This page no longer answers.',
      denied: 'Access refused: open the address printed in the terminal.',
      foot: 'Local page (127.0.0.1), served by this machine; it stops on its own.',
    },
    fr: {
      title: 'Brancher cette machine',
      intro: 'Décoche ce que tu ne veux pas brancher, puis valide. Tout le reste se règle ensuite dans Agora, onglet Machines.',
      machine: 'Machine',
      machine_name: 'Nom de la machine',
      enrolled: 'déjà branchée à Agora',
      name_hint: 'Le nom de cette machine dans Agora. {rule}',
      name_rule: 'Minuscules, chiffres et tirets, 63 caractères au plus, sans tiret au début, autre que « agora ».',
      name_invalid: 'Nom invalide. {rule}',
      name_required: 'Il faut un nom.',
      name_checking: 'Vérification du nom auprès d’Agora…',
      name_free: '{machine} : ce nom est libre.',
      name_taken: '{machine} existe déjà dans Agora. Si c’est cette machine, prends la ligne de « Rebrancher » sur sa carte, onglet Machines ; sinon, choisis un autre nom.',
      name_retired: '{machine} a été retirée d’Agora. Pour la faire revenir, prends la ligne de « Rebrancher » à côté d’elle, onglet Machines, « Retirées » ; sinon, choisis un autre nom.',
      name_merged: '{machine} a été fusionnée dans {into}. Choisis un autre nom.',
      name_bound: 'Ce code rebranche {machine}.',
      tools: 'Outils à brancher',
      tools_hint: 'Agora ne travaille qu’avec les outils cochés.',
      no_tool: 'Aucun outil trouvé sur cette machine. Installe l’un de ceux qu’Agora connaît ({tools}) : il apparaît dans Agora en moins d’une minute.',
      roots: 'Dossiers',
      roots_hint: 'Agora cherche tes projets dans les dossiers cochés.',
      approved_one: 'Un projet déjà approuvé dans Claude Code le sera aussi dans Agora. Tu peux le retirer dans Machines.',
      approved_many: '{n} projets déjà approuvés dans Claude Code le seront aussi dans Agora. Tu peux les retirer dans Machines.',
      legacy: 'Ancienne installation d’Agora',
      legacy_hint: 'Restes d’une version précédente : ils déclarent chaque session deux fois. Rien n’est coché : coche ce qui doit être supprimé pour de bon. Un jeton encore valable est d’abord révoqué dans Agora.',
      confirm: 'Valider',
      confirming: 'Validation…',
      refused: 'Refusé ({status})',
      applying: 'En cours…',
      progress: 'Avancement',
      details: 'Détails techniques',
      in_progress: 'en cours',
      done: 'fait',
      failed: 'échec',
      skipped: 'passé',
      ended: 'C’est fait. Tu peux fermer cette page.',
      ended_missing: 'Branchée, mais tout ne marche pas encore : voir l’étape en échec, ci-dessus.',
      ended_error: 'Terminé avec une erreur, ci-dessus. Tu peux fermer cette page.',
      said_ended: 'Cette machine est branchée.',
      said_missing: 'Branchée, il reste une action.',
      said_error: 'Interrompu.',
      time_left: 'encore {min} min {s}',
      closed: 'Cette page s’est fermée : {again}.',
      stopped: 'La page s’est arrêtée ; le bilan est dans le terminal.',
      unreachable: 'Cette page ne répond plus.',
      denied: 'Accès refusé : ouvre l’adresse affichée dans le terminal.',
      foot: 'Page locale (127.0.0.1), servie par cette machine ; elle s’arrête seule.',
    },
  };

  // The sentences of the binary, as they are in its Go files.
  const sentences = {
    'Folder ~/.agora': 'Dossier ~/.agora',
    'Previous installation': 'Ancienne installation',
    'Enrollment': 'Branchement à Agora',
    'Configuration': 'Configuration',
    'Choices sent to Agora': 'Choix envoyés à Agora',
    'Tool hooks': 'Branchement des outils',
    'cursor-agent permission': 'Autorisation de cursor-agent',
    'PATH link': 'Commande agora',
    'Legacy skill cleanup': 'Ménage des anciens fichiers',
    'Machine service': 'Service de la machine',
    'Verification: spawn and terminate': 'Vérification : lancer et arrêter une session',
    'Project instructions': 'Consignes des projets',
    'no git project found': 'aucun projet trouvé',
    'run the command again': 'relance la commande',
    'take a new line from Agora, Machines screen': 'prends une nouvelle ligne dans Agora, onglet Machines',
    'name cannot be checked with Agora right now (it will be checked on confirmation)': 'le nom ne peut pas être vérifié pour l’instant ; il le sera quand tu valideras',
    'this machine is running inside a Docker container (/.dockerenv)': 'cette machine tourne dans un conteneur Docker (/.dockerenv)',
  };
  const patterns = [
    [/^(\d+) project\(s\): (.*)$/, (m) => `${m[1]} projet${m[1] === '1' ? '' : 's'} : ${m[2]}`],
    [/^already enrolled: (.*)$/, (m) => `déjà branchée : ${m[1]}`],
    [/^the installation code has expired: (.*)$/, (m) => `le code a expiré : ${sentences[m[1]] || m[1]}`],
    [/^(\S+) already exists in Agora: /, (m) => words.fr.name_taken.replace('{machine}', m[1])],
    [/^(\S+) was retired from Agora: /, (m) => words.fr.name_retired.replace('{machine}', m[1])],
    [/^(\S+) was merged into (\S+) in Agora: /, (m) => words.fr.name_merged.replace('{machine}', m[1]).replace('{into}', m[2])],
  ];

  /** 'fr' if the browser's first language is French, otherwise 'en'. */
  function language(nav) {
    const first = (nav.languages && nav.languages[0]) || nav.language || '';
    return /^fr\b/i.test(first) ? 'fr' : 'en';
  }

  /** A text of the page, its `{…}` filled. */
  function text(lang, key, values) {
    return words[lang][key].replace(/\{(\w+)\}/g, (all, k) => (values && k in values ? String(values[k]) : all));
  }

  /** What the binary wrote in English, line by line, in the language of the page. */
  function go(lang, written) {
    if (lang !== 'fr') return written;
    return String(written).split('\n').map((l) => {
      if (sentences[l]) return sentences[l];
      for (const [re, say] of patterns) { const m = re.exec(l); if (m) return say(m); }
      return l;
    }).join('\n');
  }

  return { words, sentences, language, text, go };
})();
