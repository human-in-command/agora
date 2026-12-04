"""Hand off a session: the session writes a handoff note, Agora spawns a
successor in the same place with that note, transfers its threads to it, then
ends the previous one. It replaces compaction.

The flow, sequential (`services/relais.py`):

1. `passation`: Agora asks the session for its handoff note (a breadcrumb line in
   its inbox, wake-up included); deadline `relais.delai_passation_min`;
2. `lancement`: the note is deposited, the action `agora/host.session.spawn`
   goes to the session's host (same tool, same directory, same repository, same
   role, same model if the catalogue allows it); deadline
   `relais.delai_releve_min` for the successor to declare itself;
3. `fait`: the successor attached to its spawn inherits everything the previous
   one held (`identities._transmettre`, like a relaunch); the previous one is
   terminated (spawned by Agora), closed in Agora (dead process) or marked
   "handed off" (terminal, application);
4. `abandonne`: no note by the deadline, failed spawn, successor never
   declared: the previous one stays, the human reads it in "For You".

Pure functions: no database, no request, no clock (`now` is passed)."""

from __future__ import annotations

import re
from datetime import datetime, timedelta
from typing import Iterable, Mapping, Optional

from ..clock import PARIS, format_dt, parse
from . import launch as dl
from .declaration import ROLE_MAX
from .refus import RefusDomaine

HANDOFF_NOTE, LAUNCH, DONE, ABANDONED = "passation", "lancement", "fait", "abandonne"
STATES = (HANDOFF_NOTE, LAUNCH, DONE, ABANDONED)
ACTIVE_STATES = (HANDOFF_NOTE, LAUNCH)
# What becomes of the previous session once handed off.
END_TERMINATED, END_CLOSED, END_MARKED = "terminee", "fermee", "marquee"
ENDS = (END_TERMINATED, END_CLOSED, END_MARKED)

# The handoff note goes into the successor's brief, capped by
# `messages.content_max`: it leaves room for the surrounding instructions
# (header, threads, system inventory, closing instructions). The cap grew over
# time (3000, 3400, 6000 for the system inventory of open threads: goals,
# participants, requests, wake-ups, documents; then 8000 for the dedicated boxes
# of pinned documents and configured wake-ups).
INSTRUCTION_RESERVE = 8000
# The database CHECK: a wide ceiling, above any served ceiling (`passation_max`
# of the default configuration), so the table never has to be rebuilt if
# `content_max` rises.
HANDOFF_NOTE_MAX_BASE = 200_000
# The previous session's threads cited in the successor's instructions.
THREADS_MAX = 25
INVENTORY_THREADS_MAX = 15
OUTGOING_REMINDER_LINES_MAX = 3
SUBJECT_MAX = 60
BUT_MAX = 120

# The short template of the handoff note (`agora aide passation` shows it as an
# example): the grammar of the `agora` command reuses these headings. "Durable
# instructions from the human" is copied from one note to the next (rewritten
# from memory, an instruction dropped once never came back). Two dedicated
# headings come first: the session's role/posture and its delegation rule, so that
# they no longer erode over handoffs without creating a field on the session.
ROLE_AND_POSTURE = "## Mon rôle et ma posture"
WHEN_I_DELEGATE = "## Quand et comment je délègue"
DURABLE_INSTRUCTIONS = "## Consignes durables de l'humain"
CONTINUITY_SECTIONS = (ROLE_AND_POSTURE, WHEN_I_DELEGATE, DURABLE_INSTRUCTIONS)
# "What comes next", the leads ruled out, and a free heading: the template guides,
# it does not confine. Agora attaches the full inventory of open threads itself;
# the note no longer copies threads from memory, only expectations or intentions
# not visible in the latest messages.
TEMPLATE_TITLES = (ROLE_AND_POSTURE, WHEN_I_DELEGATE, DURABLE_INSTRUCTIONS,
                  "## En cours", "## La suite", "## Sous-agents",
                  "## Décisions prises et pistes écartées",
                  "## Ce que j'attends dans mes fils", "## Pièges", "## Commandes utiles",
                  "## Libre")
TEMPLATE = "\n".join(TEMPLATE_TITLES)

from .breadcrumbs import ARIANE_LINE_MAX as ARIANE_MAX


def _bound(texte: str, maximum: int = ARIANE_MAX) -> str:
    return texte if len(texte) <= maximum else texte[:maximum - 1] + "…"


def _name(nom: str, maximum: int) -> str:
    nom = (nom or "").strip() or "?"
    return nom if len(nom) <= maximum else nom[:maximum - 1] + "…"


def _minutes(m: float) -> str:
    v = float(m)
    return (f"{int(v)}" if v == int(v) else f"{v:g}".replace(".", ",")) + " min"


# -- the lines addressed to a session (breadcrumb, 200 characters) -------------------------

def line_request(*, qui: str, delay_min: float) -> str:
    """What Agora writes to the session whose handoff is requested. At the top,
    the fate of sub-agents: those started INSIDE the session die with it (wait
    for them, otherwise list them in the note); detached ones survive (note them
    with how to follow them). Copy the human's durable instructions."""
    # Write for yourself after a memory gap, first re-read your latest messages;
    # durable instructions and detached processes are in the template
    # (`agora aide passation`), for lack of room in 200 characters.
    fixed = (": écris pour toi après un trou de mémoire, relis d'abord tes derniers messages ; "
            f"sous-agents de session perdus, attends-les. {_minutes(delay_min)} : agora aide passation.")
    start = "Relais demandé par "
    return _bound(start + _name(qui, ARIANE_MAX - len(start) - len(fixed) - 1) + " " + fixed)


def line_relayed(*, successor: str) -> str:
    """The last message to a previous session Agora cannot stop."""
    fin = (" a repris tes fils et tes demandes. Tu es relayée : arrête-toi, n'écris plus "
           "dans Agora ; ferme la session.")
    start = "Relais fait : "
    return _bound(start + _name(successor, ARIANE_MAX - len(start) - len(fin)) + fin)


def line_abandonment(*, raison: str) -> str:
    """To the previous session: the handoff will not happen."""
    fin = ". Tu restes en place : continue ton travail."
    start = "Relais abandonné : "
    return _bound(start + _name(raison, ARIANE_MAX - len(start) - len(fin)) + fin)


def late_successor_line(*, old_session: str) -> str:
    """To a successor declared after its handoff was abandoned: it has nothing
    to take over."""
    fin = " reste en place, tu n'as rien à reprendre : arrête-toi."
    start = "Relais abandonné avant ta déclaration : "
    return _bound(start + _name(old_session, ARIANE_MAX - len(start) - len(fin)) + fin)


def line_feedback(*, old_session: str) -> str:
    """What the successor writes in each of its threads on arrival: Agora sees
    it is back (`retour`), and its context gauge restarts from this first
    turn."""
    fin = " prête : passation reçue, je reprends."
    start = "Relève de "
    return _bound(start + _name(old_session, ARIANE_MAX - len(start) - len(fin)) + fin)


# -- the handoff note and the successor's instructions ----------------------------------------------

def handoff_note_max(content_max: int) -> int:
    """The ceiling of a handoff note: that of a brief, minus the
    instructions."""
    return max(1, int(content_max) - INSTRUCTION_RESERVE)


def validate_handoff_note(texte, maximum: int) -> str:
    """The cleaned handoff note (outer spaces), or a refusal: empty (422
    `passation_vide`), too long (422 `champ_invalide`, length and limit named
    like the other length refusals)."""
    t = texte.strip() if isinstance(texte, str) else ""
    if not t:
        raise RefusDomaine(
            422, "passation_vide", why="The handoff note is empty.",
            what_to_do="Write the handoff note on standard input: agora handoff-note <<'EOF' "
                       "... EOF (template: agora help handoff-note).")
    if len(t) > maximum:
        raise RefusDomaine(
            422, "champ_invalide",
            why=f"The handoff note is {len(t)} characters: {maximum} at most.",
            what_to_do="Tighten it around live discussion context: store static project context "
                       "(specifications, documentation, task details) on its durable medium or "
                       "as a note (agora deposit --note) and reference it in the handoff note.",
            fields=[{"name": "texte", "problem": "too long", "limit": maximum,
                     "length": len(t)}])
    return t


def _contains_section(texte: str, section: str) -> bool:
    """Detects a Markdown heading even when numbered (`## 1. My role and
    posture`, `### 2) Durable instructions from the human…`). Pure."""
    libelle = re.escape(section.lstrip("#").strip())
    motif = rf"(?im)^#{{1,3}}\s*(?:\d+\s*[.)—–:-]?\s*)?{libelle}\b"
    return bool(re.search(motif, texte or ""))


def reminder_consignes(handoff_note: str) -> Optional[str]:
    """A handoff note deposited without the continuity headings at the top
    (`Mon rôle et ma posture`, `Quand et comment je délègue`, `Consignes
    durables de l'humain`) is not refused; the deposit response recalls the
    missing ones. Nothing if all are there."""
    missing_rows = [f"« {r[3:]} »" for r in CONTINUITY_SECTIONS
                  if not _contains_section(handoff_note, r)]
    if not missing_rows:
        return None
    n = len(missing_rows)
    what = f"la rubrique {missing_rows[0]}" if n == 1 else f"les rubriques {', '.join(missing_rows)}"
    pronom = "la" if n == 1 else "les"
    return (f"Ta passation n'a pas {what} : la prochaine fois, mets-{pronom} en tête "
            "(agora aide passation).")


# The latest messages of each thread, given to the successor up front (a blind
# trial showed 22/26 versus 16-17/26 correct), over threads sorted from most
# recently active to oldest. In an emergency handoff after a brutal credit cut
# (100 %), the excerpt is widened to `DERNIERS_N_SECOURS` messages per active
# thread.
LAST_N = 3            # messages per thread (normal handoff)
FALLBACK_LAST_N = 15   # messages per thread (emergency successor, secours_credit)
LAST_MAX = 800         # characters per message
LAST_THREADS_MAX = 5     # threads shown (the others: `agora lire`)


def sort_threads(thread_rows: Iterable[Mapping]) -> list[Mapping]:
    """Open threads sorted from most recently active to oldest (`activite` ISO
    descending, then `id` descending). If no thread carries `activite` (light or
    historical calls), the received order is kept as is. Pure."""
    items = list(thread_rows)
    if not any(f.get("activite") for f in items):
        return items
    return sorted(items, key=lambda f: (str(f.get("activite") or ""), int(f.get("id") or 0)),
                  reverse=True)


def _short_thread_summary(f: Mapping) -> str:
    """For the outgoing session's memo: `#42 « Assistant » (1 req., 2 rev.)`."""
    tags = []
    if f.get("seul"):
        tags.append("seule")
    n_ep = len(f.get("documents_epingles") or ())
    if n_ep:
        tags.append(f"{n_ep} épinglé{'s' if n_ep > 1 else ''}")
    n_dem = len(f.get("demandes_pour_moi") or ()) + len(f.get("demandes_de_moi") or ())
    if n_dem:
        tags.append(f"{n_dem} dem.")
    n_rev = len(f.get("reveils") or ())
    if n_rev:
        tags.append(f"{n_rev} rév.")
    info = f" ({', '.join(tags)})" if tags else ""
    return f"#{f['id']} « {_name(f.get('sujet') or '', 28)} »{info}"


def memory_aid_lines(thread_rows: Iterable[Mapping]) -> list[str]:
    """The memo sent to the outgoing session with the handoff request
    (`breadcrumbs`, each <= 200 characters): its open threads sorted by
    activity, saying that Agora passes them on and details them to the
    successor (no need to list them from memory). Empty without threads.
    Pure."""
    items = sort_threads(thread_rows)
    if not items:
        return []
    header = f"Fils repris d'office ({len(items)}, ne les liste pas de mémoire) : "
    lignes: list[str] = []
    current = header
    remaining = 0
    for idx, f in enumerate(items):
        chunk = _short_thread_summary(f)
        sep = "" if current == header else ", "
        reserve_end = 18 if idx < len(items) - 1 else 0
        if len(current) + len(sep) + len(chunk) <= ARIANE_MAX - reserve_end:
            current += sep + chunk
            continue
        if len(lignes) + 1 >= OUTGOING_REMINDER_LINES_MAX:
            remaining = len(items) - idx
            break
        lignes.append(_bound(current))
        current = "Fils (suite) : " + chunk
    if remaining:
        addition = f" (+{remaining} autres)"
        if len(current) + len(addition) <= ARIANE_MAX:
            current += addition
        else:
            current = _bound(current, ARIANE_MAX - len(addition)) + addition
    if current and current != header:
        lignes.append(_bound(current))
    return lignes


def _has_inventory_detail(f: Mapping) -> bool:
    return any(f.get(k) for k in ("activite_paris", "but", "participants",
                                  "demandes_pour_moi", "demandes_de_moi",
                                  "reveils", "documents_epingles", "documents"))


def _doc_read_command(fid: int, d: Mapping) -> str:
    if d.get("genre") == "assemblage":
        return f"agora assemblage lire {fid} {d['id']}"
    return f"agora document {fid} {d['id']}"


def _format_pinned_doc(fid: int, d: Mapping, *, max_title: int = 48) -> str:
    ver = int(d.get("version") or 1)
    v_txt = f", v{ver}" if ver > 1 else ""
    return f"`{_doc_read_command(fid, d)}` (« {_name(d.get('titre') or '', max_title)} »{v_txt})"


def block_documents_pins(thread_rows: Iterable[Mapping], budget: int = 1200) -> list[str]:
    """A dedicated box at the top of every successor's instructions listing the
    pinned documents to read as soon as they start. Empty if no taken-over
    thread has a pinned document. Pure."""
    items = [f for f in sort_threads(thread_rows) if f.get("documents_epingles")]
    if not items:
        return []
    header = [
        "",
        "## 📌 Documents épinglés à lire avant d'agir",
        "Ces documents de référence sont épinglés sur tes fils — **lis-les dès ta prise de poste** :",
    ]
    size_bytes = sum(len(x) + 1 for x in header)
    lignes = list(header)
    for idx, f in enumerate(items):
        eps = list(f.get("documents_epingles") or ())
        chunks = [_format_pinned_doc(f["id"], d) for d in eps[:5]]
        if len(eps) > 5:
            chunks.append(f"+{len(eps) - 5} (`agora documents {f['id']}`)")
        line = (f"- Fil **#{f['id']} « {_name(f.get('sujet') or '', SUBJECT_MAX)} »** : "
                 + " ; ".join(chunks))
        if len(lignes) > len(header) and size_bytes + len(line) + 1 > budget - 60:
            reste = len(items) - idx
            lignes.append(f"- … et {reste} autre{'s' if reste > 1 else ''} fil{'s' if reste > 1 else ''} "
                          "avec documents épinglés (`agora documents <fil>`).")
            break
        lignes.append(line)
        size_bytes += len(line) + 1
    return lignes


def block_wakeups_consultatifs(thread_rows: Iterable[Mapping], budget: int = 1100) -> list[str]:
    """A dedicated box in every successor's instructions showing the wake-ups
    currently configured on the taken-over threads, stating that it is advisory
    information (some may have been forgotten, not removed or not updated by a
    previous session). Empty if no wake-up runs. Pure."""
    items = [f for f in sort_threads(thread_rows) if f.get("reveils")]
    if not items:
        return []
    header = [
        "",
        "## ⏰ Réveils configurés sur tes fils (information consultative)",
        "Ces réveils sont actuellement programmés sur tes fils. **Prends-les comme une information "
        "consultative** : il se peut que certains aient été oubliés d'être supprimés ou mis à jour "
        "par une session précédente. Tu les vois ici pour savoir ce qui tourne — vérifie à la lumière "
        "du contexte actuel s'ils sont toujours pertinents (`agora reveils <fil>`, retirer un réveil "
        "obsolète avec `agora reveil-retirer <fil> <n>`) :",
    ]
    size_bytes = sum(len(x) + 1 for x in header)
    lignes = list(header)
    for idx, f in enumerate(items):
        revs = list(f.get("reveils") or ())
        chunks = [
            f"`#{r['numero']}` prochain {r.get('prochain') or '?'} "
            f"({_name(r.get('cadence') or 'actif', 36)}) « {_name(r.get('texte') or '', 44)} »"
            for r in revs[:4]
        ]
        if len(revs) > 4:
            chunks.append(f"+{len(revs) - 4} (`agora reveils {f['id']}`)")
        line = (f"- Fil **#{f['id']} « {_name(f.get('sujet') or '', SUBJECT_MAX)} »** : "
                 + " ; ".join(chunks))
        if len(lignes) > len(header) and size_bytes + len(line) + 1 > budget - 70:
            reste = len(items) - idx
            lignes.append(f"- … et {reste} autre{'s' if reste > 1 else ''} fil{'s' if reste > 1 else ''} "
                          "avec réveils programmés (`agora reveils <fil>`).")
            break
        lignes.append(line)
        size_bytes += len(line) + 1
    return lignes


def _line_inventory_thread(f: Mapping) -> list[str]:
    """The compact Markdown lines of one thread in the system inventory of the
    successor's instructions (at most ~220 characters in the common case).
    Pure."""
    meta = []
    if f.get("activite_paris"):
        meta.append(f"activité {f['activite_paris']}")
    if f.get("seul"):
        meta.append("seule")
    elif f.get("participants"):
        ps = [str(p) for p in list(f["participants"])[:4]]
        if len(f["participants"]) > 4:
            ps.append(f"+{len(f['participants']) - 4}")
        meta.append("avec " + ", ".join(ps))
    tete = f"- **#{f['id']} « {_name(f.get('sujet') or '', SUBJECT_MAX)} »**"
    if meta:
        tete += f" ({' · '.join(meta)})"
    out = [tete]
    if f.get("but"):
        if f.get("but_ancien"):
            quand = f", du {f['but_date']}" if f.get("but_date") else ""
            out.append(f"  - But (ancien{quand} — à mettre à jour par `agora but {f['id']} \"…\"`) : "
                       f"{_name(str(f['but']), BUT_MAX)}")
        else:
            out.append(f"  - But : {_name(str(f['but']), BUT_MAX)}")
    for_me = list(f.get("demandes_pour_moi") or ())
    if for_me:
        chunks = [f"#{d['id']} de {d.get('de') or '?'} ({d.get('etat') or 'ouverte'})"
                    for d in for_me[:3]]
        if len(for_me) > 3:
            chunks.append(f"+{len(for_me) - 3}")
        out.append("  - Demandes pour toi : " + ", ".join(chunks))
    from_me = list(f.get("demandes_de_moi") or ())
    if from_me:
        chunks = [f"#{d['id']} → {', '.join(d.get('attente') or ('?',))}"
                    for d in from_me[:3]]
        if len(from_me) > 3:
            chunks.append(f"+{len(from_me) - 3}")
        out.append("  - Demandes que tu attends : " + ", ".join(chunks))
    revs = list(f.get("reveils") or ())
    if revs:
        chunks = [f"#{r['numero']} prochain {r.get('prochain') or '?'} "
                    f"({_name(r.get('cadence') or 'actif', 36)}) « {_name(r.get('texte') or '', 40)} »"
                    for r in revs[:3]]
        if len(revs) > 3:
            chunks.append(f"+{len(revs) - 3}")
        out.append("  - Réveils actifs : " + " ; ".join(chunks))
    eps = list(f.get("documents_epingles") or ())
    if eps:
        chunks = [_format_pinned_doc(f["id"], d, max_title=38) for d in eps[:4]]
        if len(eps) > 4:
            chunks.append(f"+{len(eps) - 4}")
        out.append("  - 📌 Documents épinglés (à lire) : " + " ; ".join(chunks))
    docs = list(f.get("documents") or ())
    if docs:
        chunks = [f"{d.get('genre') or 'doc'} #{d['id']} « {_name(d.get('titre') or '', 36)} »"
                    for d in docs[:4]]
        if len(docs) > 4:
            chunks.append(f"+{len(docs) - 4}")
        out.append("  - Documents actifs : " + ", ".join(chunks))
    return out


def block_inventory_threads(thread_rows: Iterable[Mapping], budget: int = 2400) -> list[str]:
    """The complete system sheet of the taken-over threads, sorted from most
    recently active to oldest, bounded to `budget` characters so that the
    instructions always fit under `content_max`. Empty if no thread carries
    inventory detail. Pure."""
    items = sort_threads(thread_rows)
    if not items or not any(_has_inventory_detail(f) for f in items):
        return []
    header = ["", "## Inventaire système de tes fils repris (du plus récent au plus ancien)"]
    size_bytes = sum(len(x) + 1 for x in header)
    lignes = list(header)
    montres = 0
    for idx, f in enumerate(items[:INVENTORY_THREADS_MAX]):
        block = _line_inventory_thread(f)
        cost = sum(len(x) + 1 for x in block)
        if montres > 0 and size_bytes + cost > budget - 80:
            reste = len(items) - idx
            lignes.append(f"- … et {reste} autre{'s' if reste > 1 else ''} fil{'s' if reste > 1 else ''} "
                          "repris (`agora fils`).")
            return lignes
        lignes.extend(block)
        size_bytes += cost
        montres += 1
    if len(items) > montres:
        reste = len(items) - montres
        lignes.append(f"- … et {reste} autre{'s' if reste > 1 else ''} fil{'s' if reste > 1 else ''} "
                      "repris (`agora fils`).")
    return lignes


def block_derniers(thread_rows: Iterable[Mapping], last_ones: Mapping, *,
                  fallback_credit: bool = False) -> list:
    """The lines of the "latest messages" block: for each thread (at most
    `DERNIERS_FILS_MAX`), its messages `{id, heure, auteur, texte}` from oldest
    to newest, each truncated to `DERNIER_MAX` with the command to read it in
    full. Empty without messages. Pure."""
    blocks = []
    montres = 0
    for f in sort_threads(thread_rows):
        ms = list(last_ones.get(f["id"]) or [])
        if not ms:
            continue
        if montres >= LAST_THREADS_MAX:
            n_cmd = FALLBACK_LAST_N if fallback_credit else LAST_N
            blocks.append(f"(#{f['id']} et les suivants : `agora lire <fil> -n {n_cmd}`.)")
            break
        montres += 1
        blocks += ["", f"### Fil #{f['id']} « {_name(f.get('sujet') or '', SUBJECT_MAX)} »"]
        for m in ms:
            texte = (m.get("texte") or "").strip()
            if len(texte) > LAST_MAX:
                texte = (texte[:LAST_MAX].rstrip() + f" … [coupé : `agora lire {f['id']} "
                         f"--depuis {int(m['id']) - 1} -n 1` pour le lire en entier]")
            blocks += [f"[#{m['id']} {m.get('heure') or ''}] {m.get('auteur') or '?'}", texte]
    if not blocks:
        return []
    if fallback_credit:
        return (["", "## Historique récent de tes fils (extrait élargi d'urgence donné par Agora)",
                 f"Jusqu'aux {FALLBACK_LAST_N} derniers messages de chacun de tes fils actifs "
                 f"(chacun coupé à ~{LAST_MAX} caractères). Comme la session précédente a été "
                 "coupée net sans passation, **remonte plus haut toi-même** dès que le fil a été "
                 "actif plus longtemps (`agora lire <fil> -n 25` ou `agora lire <fil> --depuis <id>`)."]
                + blocks)
    return (["", "Les derniers messages de tes fils les plus récents, donnés par Agora au moment "
             f"où tu démarres (les {LAST_N} derniers de chaque fil, chacun coupé à "
             f"~{LAST_MAX} caractères). "
             "Ce n'est qu'un extrait : si tu as besoin de plus, remonte toi-même dans le fil "
             "(`agora lire <fil> -n 10`, ou `agora lire <fil> --depuis <n°>`). Ne relis pas tout "
             "un fil long : ça remplit ton contexte avant d'avoir travaillé."] + blocks)


def consigne(*, requester: str, old_session: str, handoff_note: str,
             thread_rows: Iterable[Mapping], choix: Optional[Mapping] = None,
             launched_rows: Iterable[Mapping] = (), last_ones: Optional[Mapping] = None,
             fallback_credit: bool = False) -> str:
    """The successor's first message, the same whatever the tool: its header,
    what it takes over, the system inventory of its threads, the handoff note,
    and what is expected of it. When `secours_credit` is true (previous session
    cut off at the 100 % wall without a written note), applies the dedicated
    emergency reconstruction protocol."""
    thread_rows = sort_threads(thread_rows)
    cites = [f"#{f['id']} « {_name(f.get('sujet') or '', SUBJECT_MAX)} »" for f in thread_rows[:THREADS_MAX]]
    if len(thread_rows) > THREADS_MAX:
        cites.append(f"… et {len(thread_rows) - THREADS_MAX} autres")
    if fallback_credit:
        lignes = [f"⚠️ Consigne de relève D'URGENCE (crédit épuisé) de {_name(old_session, 120)}, "
                  f"déclenchée par {_name(requester, 120)} :"]
    else:
        lignes = [f"Consigne de relève de {_name(old_session, 120)}, demandée par "
                  f"{_name(requester, 120)} :"]
    if cites:
        lignes.append("Ses fils au moment du relais : " + ", ".join(cites) + ".")
    # Its spawned sessions still alive, to be terminated.
    line = dl.line_launched(launched_rows)
    if line:
        lignes.append(line)
    # The model and effort chosen at the handoff, when they change.
    mention = mention_choice(choix)
    if mention:
        lignes.append(f"Choisis pour toi au relais : {mention}.")
    # The first thing to do: say in each of its threads that it is back (Agora checks;
    # without that message the human sees a silent successor).
    feedback = line_feedback(old_session=old_session)
    alone = [f for f in thread_rows if f.get("seul")]
    shared_rows = [f for f in thread_rows if not f.get("seul")]
    if not shared_rows:
        shared_rows, alone = thread_rows, []
    exemple = shared_rows[0]["id"] if shared_rows else "<fil>"
    if not thread_rows:
        where_text = "chacun de tes fils (agora fils)"
    elif alone:
        where_text = "chacun de ces fils (" + ", ".join(f"#{f['id']}" for f in shared_rows[:THREADS_MAX]) + ")"
    else:
        where_text = "chacun de ces fils"
    lignes += ["", f"D'abord, avant toute chose : écris dans {where_text}, une fois, "
               f"cette ligne (agora ecrire {exemple} <<'FIN' … FIN) :", "", feedback, "",
               "Agora attend ce message pour te savoir revenue."]
    if alone:
        lignes += ["", "Dans les fils où elle était seule ("
                   + ", ".join(f"#{f['id']}" for f in alone[:THREADS_MAX])
                   + (", …" if len(alone) > THREADS_MAX else "")
                   + "), n'écris pas cette ligne : personne ne l'y lirait. Ferme ceux qui "
                   "n'ont plus d'objet (agora fermer <fil> <conclusion>), garde ceux dont tu "
                   "as encore besoin."]
    pins = block_documents_pins(thread_rows)
    wakeups_info = block_wakeups_consultatifs(thread_rows)
    inventaire = block_inventory_threads(thread_rows)
    excerpt = block_derniers(thread_rows, last_ones or {}, fallback_credit=fallback_credit)
    if fallback_credit:
        lignes += pins
        lignes += wakeups_info
        lignes += [
            "",
            "Ensuite, **ATTENTION — reprise d'urgence après arrêt brutal (pas de vraie passation)** :",
            "- La session précédente s'est arrêtée net faute de crédit sans écrire où elle en était. "
            "Ne fonce pas tête baissée : **récupère toi-même l'historique** en lisant l'inventaire, "
            "l'extrait élargi ci-dessous ET en remontant plus haut dans les fils actifs "
            "(`agora lire <fil> -n 25`), puis en vérifiant l'état git (`git status`, `git diff`, "
            "`git log -n 5`) et tes sous-agents (`agora moi`).",
            "- Réponds aux demandes ouvertes (`agora demandes`), fais un bref état des lieux factuel "
            "dans le fil actif, et **au moindre doute sur une décision ou sur ta direction, pose "
            "explicitement la question** (`agora question` si tu parles à l'humain, sinon message "
            "à ton coordinateur) avant d'agir.",
        ]
        lignes += inventaire
        lignes += ["", "Fiche de secours générée par Agora :", "", handoff_note]
        lignes += excerpt
        lignes += [
            "",
            "Règle d'or de cette reprise d'urgence : ne refais pas ce qui est déjà commité ou "
            "livré sur disque, et **ne devine jamais** une consigne manquante — demande dans le fil.",
        ]
        return "\n".join(lignes)

    lignes += pins
    lignes += wakeups_info
    if excerpt:
        lignes += ["", "Ensuite, avant de reprendre : lis les éventuels documents épinglés, "
                   "l'inventaire de tes fils, la passation puis les derniers messages plus bas. "
                   "Réponds à ce qui t'attend (`agora demandes`), "
                   "puis reprends « La suite » (à défaut « En cours ») de la passation. S'il n'y a "
                   "rien, dis-le en une ligne dans le fil concerné : ce que tu attends, et de qui."]
    else:
        lignes += _relire_without_excerpt()
    lignes += inventaire
    lignes += ["", "Sa passation :", "", handoff_note]
    lignes += excerpt
    lignes += ["", "Reprends le travail là où elle l'a laissé, sans refaire ce qui est fait. "
               "Un point obscur : demande-le dans le fil concerné. "
               # Do not ask again a question already settled.
               "Avant de poser une question à l'humain, vérifie dans la passation et dans les "
               "derniers messages du fil qu'il n'y a pas déjà répondu."]
    return "\n".join(lignes)


def _relire_without_excerpt() -> list:
    """Without an excerpt (empty threads, or a call without `derniers`): the
    older instructions, re-read little yourself."""
    return ["", "Ensuite, avant de reprendre : dans chacun de tes fils, relis SEULEMENT les 2 "
               "derniers messages de l'ancienne et les 3 derniers du fil — `agora lire <fil> -n 3` "
               "donne les 3 derniers ; `lire` ne filtre pas par auteur, donc si les siens sont "
               "plus haut, élargis (`-n 6`, puis `-n 10`) jusqu'à les trouver, pas plus loin. "
               "Ne remonte plus loin que si ce n'est pas clair : tout relire d'un fil très long "
               "remplit ton contexte avant d'avoir travaillé.",
               "Réponds à ce qui t'attend (`agora demandes`), puis reprends tout de suite le "
               "point « En cours » de la passation. S'il n'y a rien, dis-le en une ligne dans le "
               "fil concerné : ce que tu attends, et de qui."]


def successor_data(old_session: str, successor: str, *, declencheur: Optional[str] = None,
                   contexte: Optional[int] = None, seuil: Optional[int] = None,
                   choix: Optional[Mapping] = None,
                   arbitration: Optional[str] = None,
                   reason_credit: Optional[str] = None) -> dict:
    """The `event_data` of the line « X relayée par Y » (event `invitation`,
    `par: "relais"`). An automatic departure says so (`auto`, `cause`); the
    text does not change. An automatic handoff says so (`declencheur: "auto"`,
    the context and threshold that triggered it): « X relayée par Y (relève
    automatique, 312 k > 300 k) ». `arbitrage` carries the trace of the choice
    (model, pressure, discarded ones). `motif_credit` carries the reason of an
    automatic credit switch. Pure."""
    d = {"par": "relais", "ancienne": old_session, "releve": successor,
         "auto": True, "cause": "relais"}
    if declencheur == "auto":
        d.update({"declencheur": "auto", "contexte": contexte, "seuil": seuil})
    # The model and effort chosen at the handoff, when they change.
    for k in SUCCESSOR_CHOICES:
        if k in (choix or {}):
            d[k] = choix[k]
    if arbitration:
        d["arbitrage"] = arbitration
    if reason_credit:
        d["motif_credit"] = reason_credit
    return d


# "Hand off" for several sessions at once. Each handoff ends up spawning a
# successor (a new session): the machine only has 4 cores, so the batch is bounded
# and its requests go one after another.
HANDOFF_BATCH_MAX = 10


def check_batch(session_ids: Iterable[int]) -> list:
    """The sessions of a batch handoff, duplicates removed in order: empty ->
    422 `champ_invalide`; more than `LOT_RELAIS_MAX` -> 422
    `trop_de_sessions`. Pure."""
    ids = list(dict.fromkeys(session_ids))
    if not ids:
        raise RefusDomaine(422, "champ_invalide",
                           why="sessions: at least one session is required.",
                           what_to_do="Select sessions in the Sessions view.",
                           fields=[{"name": "sessions", "problem": "at least one session"}])
    if len(ids) > HANDOFF_BATCH_MAX:
        raise RefusDomaine(422, "trop_de_sessions",
                           why=f"{len(ids)} sessions requested: at most "
                               f"{HANDOFF_BATCH_MAX} sessions can be handed off per batch (each "
                               "handoff spawns a fresh session, the machine only has 4 cores).",
                           what_to_do=f"Select {HANDOFF_BATCH_MAX} at most, then hand off "
                                      "the rest once the first batch is relayed.",
                           demandees=len(ids), max=HANDOFF_BATCH_MAX)
    return ids


def to_announce(thread_rows: Iterable[Mapping]) -> list:
    """Among the previous session's threads, those where the line « X relayee
    par Y » is written: the open ones, neither closed nor archived. Pure."""
    return [f for f in thread_rows if f.get("state") == "ouvert" and not f.get("archive")]


def lieu(cible: Mapping) -> str:
    """« dossier /path » or « dépôt X » (like `services/lancement.ou`)."""
    return (f"dossier {cible['dossier']}" if cible.get("dossier")
            else f"dépôt {cible.get('depot')}")


# -- the place, model and role of the successor --------------------------------------------

def target_successor(*, cwd: Optional[str], repo: Optional[str], parcourir: bool) -> dict:
    """Where to spawn the successor: the previous session's directory if its
    host can spawn in a directory (`agora/host.fs.browse`), with its repository
    (the Claude Code connector records it in its spawn table: the successor is
    declared under the same agent); otherwise its repository. Neither: 409
    `relais_sans_lieu`."""
    depot = repo if repo and repo != "aucun" else None
    dossier = dl.clean_path(cwd) if cwd else None
    if dossier and parcourir:
        return {"dossier": dossier, "depot": depot}
    if depot:
        return {"dossier": None, "depot": depot}
    raise RefusDomaine(
        409, "relais_sans_lieu",
        why="Agora does not know where to spawn the successor: the session has no project, and its "
            "folder is unknown or its host cannot spawn in a folder "
            "(agora/host.fs.browse).",
        what_to_do="Start a session manually in the same place, or compact it in "
                   "the tool.")


def model_successor(served: Optional[str], catalogue: Iterable[Mapping]) -> Optional[str]:
    """The successor's model: the one the previous session serves (measured by
    its connector), if in the host's catalogue: exact, otherwise a single
    identifier ending with it after a "/" (ZCode measures "GLM-5.3" and
    declares "zai/GLM-5.3"). Otherwise None: the tool's default."""
    catalogue = list(catalogue or ())
    exact = dl.model_allowed(served, catalogue)
    if exact or not isinstance(served, str) or not served.strip():
        return exact
    s = served.strip()
    ids = [e.get("id") for e in catalogue if isinstance(e, Mapping) and isinstance(e.get("id"), str)]
    close_ones = [i for i in ids if i.endswith("/" + s)]
    return close_ones[0] if len(close_ones) == 1 else None


def launched_successor_model(parametres: Optional[Mapping], served: Optional[str],
                       catalogue: Iterable[Mapping]) -> Optional[str]:
    """The model requested for the successor: the one the previous session
    REALLY serves (the model measured by its connector, in the host's
    catalogue), Claude Code and ZCode alike; the reasoning level goes with it
    (`raisonnement_releve`) and the ZCode connector sets it with the model,
    which its engine no longer refuses. No usable measure: the model of the
    original spawn (`parametres` of its action, None if the session is held
    outside Agora); otherwise None, the tool's default. Pure."""
    metric = model_successor(served, catalogue)
    if metric:
        return metric
    demande = (parametres or {}).get("modele")
    return model_successor(demande, catalogue) if demande else None


RE_REASONING = re.compile(r"[A-Za-z0-9_][A-Za-z0-9_-]{0,39}")


def reasoning_valid(v) -> Optional[str]:
    """A reasoning level ("max", "high"…): a short word, otherwise None."""
    return v if isinstance(v, str) and RE_REASONING.fullmatch(v) else None


def reasoning_successor(metric: Optional[str], parametres: Optional[Mapping]) -> Optional[str]:
    """The successor's reasoning level: the one the previous session serves
    (measured by its connector: ZCode), otherwise that of its spawn, otherwise
    None (the connector takes the tool's default for the model; a tool without
    levels ignores it). Pure."""
    return (reasoning_valid(metric)
            or reasoning_valid((parametres or {}).get("raisonnement")))


# `agora relais --modele / --effort`: the successor's model and effort, chosen at
# the handoff. `--outil` for a manual handoff (never in an automatic one). Absent:
# those of the previous session (above).
SUCCESSOR_CHOICES = ("outil", "modele", "raisonnement")


def check_handoff_tool(tool_request, *, declencheur: str = "manuel",
                          allow_auto: bool = False) -> str:
    """Validates the tool chosen at handoff. Forbidden in an automatic context
    handoff, but allowed for an automatic switch on exhausted credit
    (`autoriser_auto=True`). Refused if empty. Pure."""
    if declencheur == "auto" and not allow_auto:
        raise RefusDomaine(
            422, "champ_invalide",
            why="An automatic handoff never changes the tool.",
            what_to_do="Hand off manually to change the tool (agora handoff --tool).",
            fields=[{"name": "outil", "problem": "forbidden in automatic handoff"}])
    o = tool_request.strip() if isinstance(tool_request, str) else ""
    if not o:
        raise RefusDomaine(
            422, "champ_invalide",
            why="outil: expected a tool name (or omit to keep the session's tool).",
            what_to_do="Choose a tool on the machine (agora machines), or hand off without --tool.",
            fields=[{"name": "outil", "problem": "non-empty"}])
    return o


def choice_successor(*, outil: str, modele=None, raisonnement=None,
                 tool_request=None, declencheur: str = "manuel",
                 allow_tool_auto: bool = False) -> dict:
    """What the handoff chooses for the successor: only the fields GIVEN
    (`None` = absent, inheritance from the previous session applies).
    `outil_demande` is forbidden in `auto` except with `autoriser_outil_auto`.
    Effort goes through the spawn guard (`dl.verifier_raisonnement`: refusal
    `raisonnement_non_permis`, `""` = the tool's default); the cleaned model
    will be checked against the host's catalogue by `dl.verifier_lancement`
    (refusal `modele_hors_catalogue`, `""` = the tool's default). Pure."""
    choix: dict = {}
    if tool_request is not None:
        choix["outil"] = check_handoff_tool(
            tool_request, declencheur=declencheur, allow_auto=allow_tool_auto)
    if modele is not None:
        choix["modele"] = modele.strip() if isinstance(modele, str) else ""
    if raisonnement is not None:
        choix["raisonnement"] = dl.check_reasoning(outil, raisonnement)
    return choix


def successor_model_effort(choix: Optional[Mapping], *, model_herite: Optional[str],
                         reasoning_herite: Optional[str], tool_change: bool = False,
                         tool_target: str = "",
                         default_reasoning: Optional[str] = None) -> tuple:
    """(model, reasoning) requested for the successor: the handoff's choice
    (`choix_releve`) when given; otherwise inheritance from the previous session
    with an unchanged tool, or the new tool's defaults when the tool changes
    (never send tool A's model or effort to tool B). Pure."""
    choix = choix or {}
    if tool_change:
        mod = choix["modele"] if "modele" in choix else None
        if "raisonnement" in choix:
            eff = choix["raisonnement"]
        else:
            try:
                eff = dl.check_reasoning(tool_target, default_reasoning)
            except dl.Refusal:
                eff = None
        return mod, eff
    return (choix["modele"] if "modele" in choix else model_herite,
            choix["raisonnement"] if "raisonnement" in choix else reasoning_herite)


def isolation_for_successor(parametres: Optional[Mapping], tool_target: str, *,
                          tool_change: bool = False) -> Optional[str]:
    """The isolation inherited from the previous session's spawn; unchanged
    tool, as is (`dl.isolation_releve`); if the tool changes, only if the new
    one supports it (otherwise None: the `cwd` is still kept by
    `cible_releve`). Pure."""
    iso = dl.isolation_successor(parametres)
    if not iso or not tool_change:
        return iso
    try:
        return dl.check_isolation(tool_target, iso)
    except dl.Refusal:
        return None


def mention_choice(choix: Optional[Mapping]) -> Optional[str]:
    """« outil Z, modèle X, effort Y »: what the handoff chose for the
    successor, for the response, instructions and thread line; None without a
    choice. An empty value: the tool's default. Pure."""
    choix = choix or {}
    parts = []
    if "outil" in choix and choix["outil"]:
        parts.append(f"outil {choix['outil']}")
    if "modele" in choix:
        parts.append(f"modèle {choix['modele'] or 'par défaut de l’outil'}")
    if "raisonnement" in choix:
        parts.append(f"effort {choix['raisonnement'] or 'par défaut de l’outil'}")
    return ", ".join(parts) or None


def role_successor(role: Optional[str], code: str) -> str:
    """The role requested at spawn: that of the previous session (it will be
    taken from it at transfer), otherwise « relève <code> »."""
    r = (role or "").strip()
    return (r or f"relève {code}")[:ROLE_MAX]


# -- echeances --------------------------------------------------------------------------------

def due_at(depuis: datetime, minutes: float) -> datetime:
    return depuis + timedelta(minutes=float(minutes))


def hour_of_day(dt: datetime) -> str:
    """HH:MM a Paris."""
    return dt.astimezone(PARIS).strftime("%H:%M")


def overdue(etat: str, ech: Optional[datetime], now: datetime,
         minutes: Optional[float] = None) -> Optional[str]:
    """The reason for abandoning if step `etat` has passed its deadline,
    otherwise None. `minutes`: the delay, to state it."""
    if etat not in ACTIVE_STATES or ech is None or now <= ech:
        return None
    d = f" au bout de {_minutes(minutes)}" if minutes is not None else ""
    if etat == HANDOFF_NOTE:
        return f"pas de passation{d}"
    return f"la relève ne s'est pas déclarée{d}"


REVENUE, EXPECTED, MUETTE = "revenue", "attendu", "muette"


def feedback(row: Mapping, now: datetime, delay_min: float) -> Optional[dict]:
    """Has the successor said it is back? For a completed handoff: `revenue`
    (back: its first message in a thread after the transfer, `retour_le`),
    `attendu` (not yet, before the deadline: `fait_le` + the successor's
    declaration delay) or `muette` (nothing by the deadline: the human sees it).
    None outside a completed handoff. Pure."""
    if row.get("etat") != DONE or not row.get("fait_le"):
        return None
    if row.get("retour_le"):
        return {"etat": REVENUE, "le": row["retour_le"], "echeance": None}
    ech = due_at(parse(row["fait_le"]), delay_min)
    return {"etat": MUETTE if now > ech else EXPECTED, "le": None, "echeance": format_dt(ech)}


# -- the steps --------------------------------------------------------------------------------

def check_declenchement(*, session_terminated: bool, handoff_active: Optional[Mapping]) -> None:
    """A handoff is requested on an open session, only one at a time."""
    if session_terminated:
        raise RefusDomaine(409, "session_close", why="The session is ended: nothing to hand off.",
                           what_to_do="Choose an open session (Sessions view).")
    if handoff_active is not None:
        raise RefusDomaine(
            409, "relais_en_cours",
            why=f"A handoff is already in progress for this session (handoff #{handoff_active['id']}, "
                f"{handoff_active['etat']}).",
            what_to_do="Wait for it to finish: the successor takes over, or the handoff is "
                       "abandoned at its deadline.", relais=handoff_active["id"])


def check_repository(relais: Optional[Mapping]) -> None:
    """A handoff note is deposited for a handoff that is waiting for it."""
    if relais is None:
        raise RefusDomaine(404, "pas_de_relais",
                           why="No handoff is waiting for this session's handoff note.",
                           what_to_do="Nothing to do: continue your work.")
    if relais["etat"] != HANDOFF_NOTE:
        etat = {LAUNCH: "passation_deposee", DONE: "relais_fait",
                ABANDONED: "relais_abandonne"}.get(relais["etat"], "relais_ferme")
        raise RefusDomaine(409, etat,
                           why=f"Handoff #{relais['id']} is no longer waiting for a handoff note "
                               f"({relais['etat']}).",
                           what_to_do="Nothing to do.", relais=relais["id"])


def check_rattachement(*, agent_old: int, agent_successor: int,
                          machine_old: Optional[int] = None,
                          machine_successor: Optional[int] = None,
                          repo_old: Optional[str] = None,
                          repo_successor: Optional[str] = None,
                          tool_expected: Optional[str] = None) -> Optional[str]:
    """None if the successor can take over; otherwise the reason for abandoning.
    Without a tool change, the successor has the same agent; with a manual tool
    change, it has another agent (`<repo>-<tool>`) but must declare itself on
    the same machine and repository."""
    if agent_old == agent_successor:
        return None
    if tool_expected:
        if (machine_old is not None and machine_old == machine_successor
                and (repo_old or "") == (repo_successor or "")):
            return None
        return ("la relève inter-outils s'est déclarée sur une autre machine ou un autre "
                "projet : ses fils ne lui passent pas")
    return ("la relève s'est déclarée sous un autre agent (projet différent) : ses fils "
            "ne lui passent pas")


def decision_end(fin: dl.ModeEnd) -> str:
    """What to do with the previous session, from its end mode
    (`domain/lancement.mode_fin`): `terminer` a session spawned by Agora (its
    host stops it); `fermer` (close) in Agora a dead process; otherwise
    `marquer` (mark): a session held by a terminal or an application is not
    stopped, even if its host can find it (key, pid)."""
    if fin.mode == dl.PROCESSUS and fin.via == "lancement":
        return "terminer"
    if fin.mode == dl.AGORA_ONLY:
        return "fermer"
    return "marquer"


def launch_for_depth(parent: Optional[Mapping]) -> Optional[Mapping]:
    """The spawn that counts for the depth of a spawning session
    (`domain/lancement.profondeur`): a successor counts like the previous one
    (`profondeur_heritee`: that of the previous session's spawn, None if it was
    not spawned by Agora): a handoff does not remove the right to spawn from a
    terminal session."""
    if parent is None:
        return None
    p = parent.get("parametres") or {}
    if p.get("relais") is None:
        return parent
    h = p.get("profondeur_heritee")
    return None if h is None else {"profondeur": h}


# -- vues --------------------------------------------------------------------------------------

def vue(row: Mapping, names: Mapping[int, str], *, now: Optional[datetime] = None,
        delai_retour_min: Optional[float] = None) -> dict:
    """The handoff as the web interface and the command read it: without the
    note (read separately), with the names of both sessions; with `now` and the
    delay, the successor's `retour`."""
    def s(i):
        return {"id": i, "nom": names.get(i)} if i is not None else None
    return {"id": row["id"], "etat": row["etat"], "raison": row.get("raison"),
            "passation": bool(row.get("passation_longueur")),
            "ancienne": s(row.get("session_id")), "releve": s(row.get("releve_session")),
            "action": row.get("action_id"), "fin_mode": row.get("fin_mode"),
            "demandeur": row.get("demandeur_handle"), "demande_le": row.get("demande_le"),
            "echeance": row.get("echeance"), "depose_le": row.get("depose_le"),
            "fait_le": row.get("fait_le"), "abandonne_le": row.get("abandonne_le"),
            "vu_le": row.get("vu_le"),
            # The automatic handoff, its measure and threshold.
            "declencheur": row.get("declencheur") or "manuel",
            "contexte_declenche": row.get("contexte_declenche"),
            "seuil_declenche": row.get("seuil_declenche"),
            "fin_attente_le": row.get("fin_attente_le"),
            "retour": (feedback(row, now, delai_retour_min)
                       if now is not None and delai_retour_min is not None else None)}
