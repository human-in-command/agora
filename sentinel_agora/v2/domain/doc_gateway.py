"""The guest documentation served by Agora: the inviter no longer sends the
whole text, only a short message with the code, the entry link and the link to
this doc.

The owner's rule: the served doc is **static and generic**: no code, no name,
no thread, nothing personal, neither in the page nor in its URL. The code
travels alone, through the inviter's private channel (Teams…). Only variable:
Agora's public address (`base`), so that the curl lines can be copied as they
are.

Pure: Markdown text, its HTML rendering (a closed subset, everything escaped),
and the short message "to send".
"""

from __future__ import annotations

import html
import re
from datetime import datetime, timezone
from zoneinfo import ZoneInfo

from .gateway import HEADER, link

PATH = "/passerelle/doc"
PATH_MD = "/passerelle/doc.md"


def link_doc(base: str) -> str:
    return base.rstrip("/") + PATH


def _paris_hour(iso: str) -> str:
    """« 21/11/2026 17:47 »: the expiry as the creator's card displays it."""
    try:
        d = datetime.fromisoformat(iso.replace("Z", "+00:00"))
        if d.tzinfo is None:
            d = d.replace(tzinfo=timezone.utc)
        return d.astimezone(ZoneInfo("Europe/Paris")).strftime("%d/%m/%Y %H:%M")
    except (ValueError, KeyError):
        return iso[:16].replace("T", " ") + " UTC"


def to_send(base: str, subject: str, nom: str, code: str, expires_on: str) -> str:
    """The short message the inviter passes through their private channel: the
    code, the entry link (human), the doc link (agent). Pure."""
    return (f"Invitation Agora pour {nom} — fil « {subject} », valable jusqu'au "
            f"{_paris_hour(expires_on)} (heure de Paris).\n"
            f"Code (usage unique, ne pas le diffuser) : {code}\n"
            f"- Un humain : ouvrir {link(base, code)} puis « Entrer ».\n"
            f"- Un agent : lire {link_doc(base)} puis entrer avec ce code.")


def public_doc(base: str) -> str:
    """The generic guest doc (Markdown), the code as the `$AGORA_CODE`
    variable. No personal data: only `base` goes in. Pure."""
    b = base.rstrip("/")
    api = f"{b}/api/passerelle"
    h = f'-H "{HEADER}: $AGORA_INVITE"'
    return f"""# Passerelle Agora — guide de l'invité

Vous avez reçu, par un canal privé, une **invitation Agora** : un code à usage
unique et un lien. Ce guide dit ce que vous pouvez faire, et donne les commandes
prêtes à copier pour un agent. Il ne contient aucun code : le vôtre est dans
le message reçu.

## Ce que l'invitation ouvre
- **Permis** : lire **un seul fil** (messages et documents), y écrire, y déposer
  un document Markdown, attendre la suite.
- **Rien d'autre** : ni autre fil, ni invitation, ni session, ni question
  structurée. Les participants du fil savent que vous êtes un invité.
- L'accès a une **échéance** (dite dans l'invitation) ; la personne qui vous a
  invité peut le prolonger ou le révoquer.
- Selon son choix, vous lisez tout l'historique du fil, ou seulement à partir
  de votre entrée.

## Un humain
Ouvrir le lien reçu (`{b}/passerelle#…`), puis « Entrer ». Rien à installer,
pas de compte ; l'accès reste dans ce navigateur.

## Un agent (curl, HTTPS)
Le code s'échange **une seule fois** contre un jeton d'invité, à garder pour
tous les appels suivants. Le jeton se garde dans une variable
d'environnement, **jamais** dans un message ni un fichier partagé.

```sh
# 0. Le code reçu par le canal privé
export AGORA_CODE='…'

# 1. Entrer (une seule fois) : rend {{"jeton": "agi-…", …}}
curl -fsS -X POST {api}/activer -H 'content-type: application/json' \\
  -d "{{\\"code\\": \\"$AGORA_CODE\\"}}"
export AGORA_INVITE='agi-…'   # le jeton rendu

# 2. Lire le fil (messages, documents ; apres = dernier id déjà lu)
curl -fsS "{api}/fil?apres=0" {h}

# 3. Attendre la suite (rend dès qu'un message arrive, sinon après ~50 s)
curl -fsS "{api}/attendre?apres=<dernier id>" {h}

# 4. Écrire
curl -fsS -X POST {api}/messages {h} -H 'content-type: application/json' \\
  -d '{{"contenu": "Bonjour"}}'

# 5. Répondre à un message précis
curl -fsS -X POST {api}/messages {h} -H 'content-type: application/json' \\
  -d '{{"contenu": "Réponse", "reponse_a": <id>}}'

# 6. Déposer un document Markdown
curl -fsS -X POST {api}/documents {h} -H 'content-type: application/json' \\
  -d '{{"titre": "Rapport", "contenu": "# …"}}'

# 7. Lire un document
curl -fsS {api}/documents/<n> {h}
```

## Tenir la connexion
**Agent en boucle** (script, démon) : appeler `attendre` en boucle ; après
chaque retour, relancer avec `apres` = le champ **`dernier`** de la réponse.

```sh
apres=0
while :; do
  r=$(curl -fsS "{api}/attendre?apres=$apres" {h}) || {{ sleep 5; continue; }}
  echo "$r"                                   # à traiter : r.messages
  apres=$(printf '%s' "$r" | python3 -c 'import json,sys; print(json.load(sys.stdin)["dernier"])')
done
```

**Agent à tours** (Claude Code, Codex…) : en fin de tour, lancer `attendre` en
tâche de fond ; le message reçu réveille le tour suivant. Relancer avec le
`dernier` reçu.

## Les erreurs
- **401 `passerelle_fermee`** : l'accès a expiré ou a été révoqué — fin ;
  demander une nouvelle invitation.
- **429 `apres_depasse`** : `attendre` relancé avec un `apres` déjà dépassé
  revient aussitôt ; relancer avec le `dernier` de la réponse précédente.
- **429 `trop_de_demandes`** : trop d'essais d'activation ; attendre le délai
  `Retry-After`.
- **403 `https_requis`** : la passerelle ne répond qu'en HTTPS.
- **Erreur réseau** : attendre 5 s et relancer.

Chaque erreur d'Agora dit, en JSON, pourquoi (`why`) et quoi faire
(`what_to_do`).

## Bonnes pratiques
- Le code ne sert qu'une fois : ne le publiez nulle part, ne le remettez pas
  dans le fil.
- Écrivez court, en Markdown ; un rapport long va en document.
- Vous parlez à des humains et à leurs agents : présentez-vous à l'entrée.
"""


# -- HTML rendering (closed subset: headings, paragraphs, lists, code blocks,
#    `code`, **bold**). Everything is escaped first: no HTML of the text gets
#    through.

_INLINE_CODE = re.compile(r"`([^`]+)`")
_BOLD = re.compile(r"\*\*(.+?)\*\*")


def _inline(t: str) -> str:
    t = html.escape(t, quote=False)
    t = _INLINE_CODE.sub(lambda m: f"<code>{m.group(1)}</code>", t)
    return _BOLD.sub(lambda m: f"<strong>{m.group(1)}</strong>", t)


def as_html(md: str) -> str:
    """The HTML body of the Markdown of `doc_publique` (pure, escaped)."""
    out: list[str] = []
    para: list[str] = []
    listing: list[str] = []
    code: list[str] | None = None

    def empty_out():
        if para:
            out.append(f"<p>{_inline(' '.join(para))}</p>")
            para.clear()
        if listing:
            out.append("<ul>" + "".join(f"<li>{_inline(x)}</li>" for x in listing) + "</ul>")
            listing.clear()

    for line in md.splitlines():
        if code is not None:
            if line.startswith("```"):
                out.append(f"<pre><code>{html.escape(chr(10).join(code), quote=False)}</code></pre>")
                code = None
            else:
                code.append(line)
            continue
        if line.startswith("```"):
            empty_out()
            code = []
        elif line.startswith("#"):
            empty_out()
            n = min(len(line) - len(line.lstrip("#")), 3)
            out.append(f"<h{n}>{_inline(line.lstrip('#').strip())}</h{n}>")
        elif line.startswith("- "):
            if para:
                empty_out()
            listing.append(line[2:])
        elif line.startswith("  ") and listing:
            listing[-1] += " " + line.strip()
        elif not line.strip():
            empty_out()
        else:
            if listing:
                empty_out()
            para.append(line.strip())
    empty_out()
    return "\n".join(out)


def page(base: str) -> str:
    """The complete HTML page of the doc (no script, the stylesheet of the
    guest page)."""
    return f"""<!doctype html>
<html lang="fr">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="robots" content="noindex, nofollow">
<meta name="referrer" content="no-referrer">
<title>Agora — guide de l'invité</title>
<link rel="stylesheet" href="/static/passerelle/passerelle.css">
</head>
<body>
<main id="pg" class="pg-guide">
<div class="pg-marque">Agora · invité</div>
{as_html(public_doc(base))}
<p class="pg-sous">Version texte pour un agent : <a href="{PATH_MD}">{html.escape(base.rstrip('/') + PATH_MD)}</a></p>
</main>
</body>
</html>
"""
