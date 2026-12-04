"""Life events of a thread.

A system message used to carry free French text, composed by the route that
performed the action: three routes (agent, operator, web interface) for one
action, three texts that drifted apart. A typed event says it once:
`messages.event` (the closed list below) and `messages.event_data` (the values,
as JSON). The readable text is DERIVED from it, here and nowhere else:
`texte(event, data)` serves the API (field `content`, filled for
compatibility), the delivery process and the web interface.

Rules:
- HISTORICAL system lines (without `event`) keep their text as is; the
  rendering of a line without an event is its `content`, as before;
- a new event keeps, to the character, the text the route it replaces used to
  write: the refactoring changes nothing in what agents read. Normalizing the
  texts (accents, wording) will be done in an announced batch;
- `data` only carries values to display (handles, labels, conclusion), never an
  internal identifier alone: the line can be re-read without the database.

Pure functions, without database or request: instant unit tests.
"""

from __future__ import annotations

import json
import re
from typing import Optional

# The closed list. The CHECK of `messages.event` copies it, FROZEN
# (db/messages.EVENEMENTS_EN_BASE): an event added here without being copied
# there makes test_coherence_evenements fail; copied, it requires the migration
# that rebuilds the table. Wired: `fermeture` (closing); `reouverture`,
# `renommage`, `but` (reopen, rename, goal); `ouverture`, `invitation`,
# `jointure`, `retrait` (open, invite, join, removal); the steps, `mandat` and
# `document`. Every system line is typed: closing for inactivity, a session's
# spawn and its end, the withdrawal of a request and the closing of a question.
EVENEMENTS = (
    "ouverture", "invitation", "jointure", "retrait",
    "fermeture", "fermeture_froid", "reouverture", "renommage", "but",
    "etape_ajout", "etape_statut", "etape_retrait", "mandat", "document",
    "lancement", "lancement_fait", "lancement_echec",
    "fin_demandee", "fin_faite", "fin_echec",
    # The warning before a session without an open thread is ended.
    "fin_prevenue",
    # The effort change of a live session (the request, or its failure when the host
    # could not).
    "effort",
    "demande_retiree", "question_close",
    # The scheduled wake-ups of a thread (set, occurrence, stop).
    "reveil",
    # Voluntary departure from a thread, with its reason; older departures remain
    # `retrait` (`quitte`).
    "depart",
    # The human's feedback on a review-deck block, in the thread: their decision
    # (`bloc_statut`) or their remark (`bloc_remarque`). Silent lines
    # (LIGNES_SANS_LIVRAISON): the signal remains the breadcrumb of the block's
    # author.
    "bloc_statut", "bloc_remarque",
    # The human's remark on a whole document (no block). Silent like those: the
    # signal remains the breadcrumb of the document's author.
    "document_remarque",
    # A session busy with a long turn has a message waiting on the host: the ⏳ line,
    # silent; ✅ on delivery.
    "attente_tour",
)


# A closed or archived thread receives no system line, neither written nor
# therefore delivered. The only exceptions are the events that make up the
# thread's own cycle: closing (voluntary or for inactivity) says the thread is
# closing, reopening that it reopens (the state has already changed when the line
# is written). Everything else (departure, session end, handoff, invitation,
# rename, goal, document, wake-up...) stays silent: the database keeps the effect
# (the participation is closed), the thread says nothing.
EVENEMENTS_DE_CYCLE = ("fermeture", "fermeture_froid", "reouverture")

# Life lines that are NOT DELIVERED: they stay in the thread history (the web
# interface reads them), the connector's inbox does not return them, so they wake
# nobody. A line is recognized by its event AND a key of its values: renaming a
# SESSION (`session`; renaming the thread subject is still delivered), adding
# files to a review deck (`fichiers`; opening and depositing a document are still
# delivered), archiving or restoring a whole document (`archive_doc`), and its
# new version (`version`). `clause_sans_livraison` builds the SQL clause;
# `db/delivery/inbox._SANS_LIVRAISON` uses it.
LIGNES_SANS_LIVRAISON = (("renommage", "session"),
                         # Neither does the change of a thread's access.
                         ("renommage", "acces"), ("document", "fichiers"),
                         ("document", "archive_doc"),
                         # Pinning or unpinning a document stays silent.
                         ("document", "epingle_doc"),
                         # A new version of a document.
                         ("document", "version"),
                         # The human's feedback on a block wakes nobody beyond its breadcrumb.
                         ("bloc_statut", "bloc"), ("bloc_remarque", "bloc"),
                         # Nor does their remark on a whole document: the author's breadcrumb is enough.
                         ("document_remarque", "document"),
                         # A session's effort change: a life event of the session, like its renaming; the
                         # badge shows the level once the turn is done.
                         ("effort", "session"),
                         # The end warning wakes nobody; the session's breadcrumb carries it.
                         ("fin_prevenue", "session"),
                         # The ⏳ line of a message held back by a turn in progress: for whoever watches
                         # the thread, it wakes nobody.
                         ("attente_tour", "session"),
                         # Handoff ("handed off to") and exhausted-credit thread notices stay in the
                         # thread history without waking dormant participants of the thread.
                         ("invitation", "releve"),
                         ("invitation", "provider_libelle"))

# System lines that quote FREE TEXT chosen by whoever performs the action (text
# of a wake-up, conclusion, reopening reason, new subject or role, goal, reason
# for a departure or a request withdrawal, text of a step, mandate line, title of
# a document). Signed "Agora", they carry the `external` mark of the owner of
# whoever set them (`domain/external_view`): another owner's agent sees their text does
# not come from Agora. The setter: `caused_by_agent`, or, for a wake-up
# occurrence (delivered to all, hence without `caused_by_*`), the agent that set
# the wake-up (`db/messages.poseurs`).
EVENEMENTS_TEXTE_LIBRE = ("reveil", "fermeture", "reouverture", "renommage", "but",
                          "depart", "demande_retiree", "etape_ajout", "etape_statut",
                          "etape_retrait", "mandat", "document")


def clause_texte_libre(alias: str = "m") -> str:
    """The free-text system lines, in SQL (like `clause_sans_livraison`,
    `alias` is a table name of the schema). Pure."""
    if not alias.isidentifier():
        raise ValueError(alias)
    evenements = ", ".join(f"'{e}'" for e in EVENEMENTS_TEXTE_LIBRE)
    return (f"{alias}.kind = 'systeme' AND {alias}.author_agent IS NULL "
            f"AND {alias}.event IN ({evenements})")


def sans_livraison(event: Optional[str], data: Optional[dict]) -> bool:
    """Is the line silent (`LIGNES_SANS_LIVRAISON`)? Pure."""
    return any(event == e and (data or {}).get(cle) is not None
               for e, cle in LIGNES_SANS_LIVRAISON)


def clause_sans_livraison(alias: str = "m") -> str:
    """The same rule as `sans_livraison`, in SQL. `alias` is a table name of
    the schema, never an input: the clause only reuses the coded names of
    `LIGNES_SANS_LIVRAISON`. `kind = 'systeme'`: these events only live on a
    system line. Pure."""
    if not alias.isidentifier():
        raise ValueError(alias)
    preds = " OR ".join(
        f"({alias}.event = '{event}' AND "
        f"json_extract({alias}.event_data, '$.{cle}') IS NOT NULL)"
        for event, cle in LIGNES_SANS_LIVRAISON)
    return f"{alias}.kind = 'systeme' AND ({preds})"


def ligne_permise(event: str, state: Optional[str], archive: bool = False) -> bool:
    """Single rule of system lines. Pure."""
    if event in EVENEMENTS_DE_CYCLE:
        return True
    return state == "ouvert" and not archive


class EvenementInconnu(ValueError):
    pass


def phrase_attente(attente: list[dict]) -> str:
    """`request 6272 (api-core#k3); request 6300 (c, d)` (the list of open
    requests)."""
    return "; ".join(f"request {a['demande']} ({', '.join(a['destinataires'])})"
                     for a in attente)


def conclusion_inscrite(data: dict) -> Optional[str]:
    """The conclusion as it is recorded (thread column, event text): the
    actor's, followed by the missing answers when they closed despite them
    (`sans_reponse`). None when the human closes without a conclusion: only
    the list of missing answers is then recorded, nothing made up."""
    if data.get("sans_reponse"):
        return (f"{data['conclusion']} — unanswered: {phrase_attente(data['sans_reponse'])}"
                if data.get("conclusion")
                else f"unanswered: {phrase_attente(data['sans_reponse'])}")
    return data["conclusion"]


def _fermeture(d: dict) -> str:
    """Thread closing line, for agent (creator or non-creator) or operator.
    Without a conclusion (only the human of the web interface may do this),
    the line simply says `<who> closed the thread`: nothing made up."""
    # Closed despite unanswered requests: the conclusion lists them
    # (`conclusion_inscrite`).
    conclusion = conclusion_inscrite(d)
    if not conclusion:
        if d["par"] == "operateur":
            return f"{d['qui']} closed the thread" if d.get("qui") \
                else "The operator closed the thread"
        who = f"Thread closed by {d['qui']}"
        if not d.get("par_createur", True):
            who += f", not its creator ({d['createur']})"
        return who
    if d["par"] == "operateur":
        return (f"Closed by {_operateur(d)}, not its creator. "
                f"Conclusion: {conclusion}")
    who = f"Thread closed by {d['qui']}"
    if not d.get("par_createur", True):
        who += f", not its creator ({d['createur']})"
    return f"{who}. Conclusion: {conclusion}"


def _operateur(d: dict) -> str:
    """`operator <who>`; `who` is the user's name (their machine, in older
    lines), or `the operator` alone if unknown."""
    return f"operator {d['qui']}" if d.get("qui") else "the operator"


def _par(d: dict) -> str:
    """The signer: an agent by its handle, the operator as `operator <name>`."""
    return _operateur(d) if d["par"] == "operateur" else d["qui"]


def _reouverture(d: dict) -> str:
    """`Thread reopened by X: reason` (agent or operator)."""
    return f"Thread reopened by {_par(d)}: {d['motif']}"


def renommage_utile(ancien: Optional[str], role: str) -> bool:
    """A session rename only leaves a line if the role changes: the
    declaration of a spawned session sets again the role it already has
    (`R` -> `R`), which is not a thread event. Pure."""
    return (ancien or "").strip() != (role or "").strip()


def _renommage(d: dict) -> str:
    """`acces` in the data = a change of the thread's access. Renaming a
    session uses the same event, one line per thread it takes part in;
    `session` in the data tells the two apart."""
    if "acces" in d:
        quoi = "open-access" if d["acces"] == "libre" else "invite-only"
        return f"{d['qui']} set the thread to {quoi}"
    if "session" in d:
        ancien = f" \"{d['ancien']}\" ->" if d.get("ancien") else ""
        return f"{d['session']} renamed{ancien} \"{d['role']}\" by {_par(d)}"
    return f"Thread renamed by {_par(d)}: \"{d['ancien']}\" -> \"{d['nouveau']}\""


def _but(d: dict) -> str:
    """Setting, replacing (with the old one), or reconfirming the goal."""
    if d.get("reconfirme"):
        return f"Thread goal reconfirmed by {_par(d)}: \"{d['but']}\""
    ancien = d.get("ancien")
    verbe = "replaced" if ancien else "set"
    suite = f" (previous: \"{ancien}\")" if ancien else ""
    return f"Thread goal {verbe} by {_par(d)}: \"{d['but']}\"{suite}"


def _ouverture(d: dict) -> str:
    """Thread creation line."""
    if d["par"] == "humain":
        return f"Thread opened by {d['qui']} (via UI)"
    if d.get("lancement"):
        return f"Thread opened by {d['qui']} to spawn a session"
    preposition = " for " if d.get("hors") else " with "
    return f"Thread opened by {d['qui']}{preposition}{', '.join(d['avec'])}"


def _invitation(d: dict) -> str:
    """Participant invitation, handoff, spawn entry, or pending invitation."""
    if d.get("par") == "passerelle":
        return _passerelle(d)
    if d.get("par") == "credit_epuise":
        from .credit_failover import line_alert_thread
        return line_alert_thread(
            session_name=d["session"], provider_libelle=d["provider_libelle"],
            fenetre=d["fenetre"], utilisation=d["utilisation"],
            paris_reset=d.get("remise_paris"), tool_target=d.get("outil_cible"))
    sans = "" if d.get("historique", True) else " (without history)"
    par = " (via UI)" if d.get("par") in ("humain", "operateur") else ""
    if d.get("par") == "relais":
        from .handoffs import SUCCESSOR_CHOICES, mention_choice
        choix = mention_choice({k: d[k] for k in SUCCESSOR_CHOICES if k in d})
        choix = f"; {choix}" if choix else ""
        arb = f" — arbitration: {d['arbitrage']}" if d.get("arbitrage") else ""
        if d.get("declencheur") == "auto":
            if d.get("motif_credit"):
                return (f"{d['ancienne']} handed off to {d['releve']} "
                        f"({d['motif_credit']}{choix}{arb})")
            from .auto_successor import mention
            return (f"{d['ancienne']} handed off to {d['releve']} "
                    f"({mention(d.get('contexte'), d.get('seuil'))}{choix}{arb})")
        return f"{d['ancienne']} handed off to {d['releve']} (handoff{choix}{arb})"
    if d.get("par") == "lancement":
        return f"{d['invite']} joined: session spawned by {d['qui']}{sans}"
    attente = d.get("attente")
    if attente == "acceptee":
        return (f"{d['invite']} joined: invitation from {d['qui']}{par} pending "
                f"since {d['depuis']}{sans}")
    if attente == "expiree":
        return (f"Invitation of {d['invite']} by {d['qui']}{par} expired on "
                f"{d['expire_le']}: no session since {d['depuis']}")
    if attente == "posee":
        return (f"{d['invite']} invited by {d['qui']}{par}{sans} — pending: no open session, "
                f"its next session will join (expires {d['expire_le']})")
    return f"{d['invite']} invited by {d['qui']}{par}{sans}"


def _jointure(d: dict) -> str:
    """Human or agent joining a thread."""
    if d.get("par") == "passerelle":
        return _passerelle(d)
    return f"{d['qui']} joined the thread"


def _passerelle(d: dict) -> str:
    """The life of a guest by code, in system lines like a session's."""
    qui, etape = d["qui"], d.get("etape")
    tout = d.get("historique", "tout") == "tout"
    hist = "the full thread history" if tout else "the thread from their entry only"
    if etape == "code":
        return (f"Invited by code: {d['par_qui']} created a code for {qui}, valid until "
                f"{d['expire_le']} — they will read {hist}")
    if etape == "entree":
        lit = ("messages and documents from the full thread history" if tout
               else "messages and documents deposited since their entry")
        return (f"{qui} joined as a guest (code by {d['par_qui']}): this thread only — they read "
                f"{lit}, write, and deposit documents; no structured questions, "
                "invitations, or sessions: reply to them in plain text")
    if etape == "revoque":
        return (f"Guest access for {qui} to this thread was closed by {d['par_qui']}. "
                f"Thank you, {qui}, for participating.")
    if etape == "bientot":
        return (f"{qui}, your guest access to this thread ends in {d['dans']} ({d['a']}). "
                "If you need more time, say so here. "
                "Participants: extending requires the human's agreement (card or mandate in this "
                "thread), then Extend in ⋯ → Invite by code, or "
                f"agora gateway <thread> --extend {d.get('passerelle', '<n>')}; otherwise, nothing to do.")
    if etape == "expiree":
        if d.get("jamais_entre"):
            return (f"The guest code for {qui} expired ({d['a']}) unused: "
                    "no one joined.")
        return (f"Guest access for {qui} to this thread has ended ({d['a']}). "
                f"Thank you, {qui}, for participating.")
    if etape == "prolonge":
        return (f"Guest access for {qui} was extended until {d['jusqua']} by {d['par_qui']}. "
                f"Welcome to continue, {qui}.")
    return f"{qui}: gateway"


def _retrait(d: dict) -> str:
    if d.get("par") == "passerelle":
        return _passerelle(d)
    return _retrait_participant(d)


def _retrait_participant(d: dict) -> str:
    """The routes of removal, to the character: by the creator (« R retiré du
    fil par le créateur C »), by a third party too (« R retiré du fil par T »,
    `tiers`) and by the web interface (« R retiré du fil par H (par
    l'interface) », and the lifting of the mandate if they held it). The
    creator leaving themselves (`sortie`), with who takes over as creator
    (`createur`): same event, no migration. A fourth route, without an actor: a
    session that ends leaves the thread (`par == "systeme"`); `createur` if it
    was the creator there (the successor takes over), `mandat_leve` if it held
    the mandate. A fifth, also without an actor: a participant's owner leaves
    the organization of the team thread (`par == "depart"`, `organisation`). A
    sixth: the owner withdraws the agent's availability
    (`par == "disposition"`, `equipe`, `proprietaire`; `cause` instead of
    `proprietaire` when they leave the team). A seventh: the owner is removed
    from the thread's team (`par == "equipe"`, `equipe`). `quitte`: the one
    leaving did so on their own (`agora quitter`, or their mute converted by a
    migration, `cause: "sourdine"`): « X a quitté le fil », the sibling
    sessions carried away by the agent's row (`emportees`), then who takes over
    as creator and the lifting of the mandate."""
    if d.get("quitte"):
        line = f"{d['retire']} left the thread"
        if d.get("cause") == "sourdine":
            line += " (mute converted to departure)"
        return line + _suites_du_depart(d)
    if d["par"] == "disposition":
        if d.get("cause"):  # their owner leaves the team
            line = (f"{d['retire']} is no longer available to {d['equipe']}: "
                    f"owner {d['cause']}")
        else:
            line = (f"{d['retire']} is no longer available to {d['equipe']} "
                    f"(withdrawn by {d['proprietaire']})")
        if d.get("mandat_leve"):
            line += "; held the mandate, which is lifted"
        return line
    if d["par"] == "equipe":
        line = f"{d['retire']} left the thread: removed from team {d['equipe']}"
        if d.get("mandat_leve"):
            line += "; held the mandate, which is lifted"
        return line
    if d["par"] == "depart":
        line = f"{d['retire']} left the thread: departed organization {d['organisation']}"
        if d.get("mandat_leve"):
            line += "; held the mandate, which is lifted"
        return line
    if d["par"] == "systeme":
        line = f"{d['retire']} left the thread: session ended"
        if d.get("raison"):  # the reason for detaching
            line += f" ({d['raison']})"
        if d.get("createur"):
            line += f"; creator role passes to {d['createur']}"
        if d.get("mandat_leve"):
            line += "; held the mandate, which is lifted"
        return line
    if d.get("sortie"):
        return f"{d['retire']} left the thread; creator role passes to {d['createur']}"
    if d["par"] == "agent":
        createur = "" if d.get("tiers") else "creator "
        return f"{d['retire']} removed from thread by {createur}{d['qui']}"
    line = f"{d['retire']} removed from thread by {d['qui']} (via UI)"
    if d.get("mandat_leve"):
        line += "; held the mandate, which is lifted"
    return line


def _suites_du_depart(d: dict) -> str:
    """What a departure carries away: the sibling sessions that were leaving
    through the agent's row, who takes over as creator, the lifting of the
    mandate."""
    line = ""
    if d.get("emportees"):
        line += (f"; {', '.join(d['emportees'])}, participating via the same agent entry, "
                 "also left")
    if d.get("createur"):
        line += f"; creator role passes to {d['createur']}"
    if d.get("mandat_leve"):
        line += "; held the mandate, which is lifted"
    return line


def _depart(d: dict) -> str:
    """Voluntary departure, with optional reason."""
    base = f"{d['qui']['nom']} left the thread"
    if d.get("raison"):
        base += f" — reason: {d['raison']}"
    return base + _suites_du_depart(d)


# The displayable words of step statuses, for the trace lines of the thread
# (`db/threads.STATUT_MOTS` reuses them).
STATUT_MOTS = {"a_discuter": "to discuss", "en_cours": "in progress", "termine": "done"}


def _etape_ajout(d: dict) -> str:
    """Setting a step (db/threads.add_step)."""
    if d["en_cours"]:
        return f"Step added by {d['qui']}, in progress now: \"{d['texte']}\""
    return f"Step added by {d['qui']}: \"{d['texte']}\""


def _etape_statut(d: dict) -> str:
    """A step status change: requested or automatic handoff to next step."""
    if d.get("relais"):
        return f"Step completed by {d['qui']}, next step now in progress: \"{d['texte']}\""
    return (f"Step \"{d['texte']}\": {STATUT_MOTS[d['avant']]} -> "
            f"{STATUT_MOTS[d['apres']]}, by {d['qui']}")


def _etape_retrait(d: dict) -> str:
    return f"Step removed by {d['qui']}: \"{d['texte']}\""


def _mandat(d: dict) -> str:
    """Taking the mandate; `human_a_parle` is already readable Paris time."""
    avant = f" (previously: {d['avant']})" if d.get("avant") else ""
    heure = d["human_a_parle"]
    return (f"Mandate: {d['qui']} now speaks for the human in this thread{avant}. "
            f"The human spoke to them at {heure}: {d['ligne']}")


def _document(d: dict) -> str:
    """Depositing, updating, archiving, pinning, or deleting a document or deck."""
    if d.get("fichiers"):
        return ajout_fichiers(d)
    if d.get("version") is not None:
        return f"{d['qui']} updated \"{d['titre']}\" (v{d['version']})"
    if d.get("archive_doc") == "archiver" and d.get("fini"):
        return f"{d['qui']} finished with \"{d['titre']}\""
    if d.get("archive_doc") == "archiver":
        return f"{d['qui']} archived \"{d['titre']}\""
    if d.get("archive_doc") == "restaurer":
        return f"{d['qui']} restored \"{d['titre']}\""
    if d.get("epingle_doc") == "epingler":
        return f"{d['qui']} pinned \"{d['titre']}\""
    if d.get("epingle_doc") == "desepingler":
        return f"{d['qui']} unpinned \"{d['titre']}\""
    if d.get("retours"):
        res = f" ({d['resume']})" if d.get("resume") else ""
        cmd = (f" — agora deck read {d['fil']} {d['document']}"
               if d.get("fil") and d.get("document") else "")
        tete = f"{d['qui']} sent feedback on \"{d['titre']}\"{res}{cmd}"
        return f"{tete}\n{d['detail']}" if d.get("detail") else tete
    if d.get("travail"):
        return f"Deck \"{d['titre']}\" opened by {d['qui']}"
    if d.get("supprime"):
        return f"Document \"{d['titre']}\" deleted by {d['qui']}"
    return f"Document \"{d['titre']}\" deposited by {d['qui']}"


def ajout_fichiers(d: dict) -> str:
    """Files dropped directly into a review deck, one grouped line."""
    n = d["fichiers"]
    return f"{d['qui']} added {n} file{'s' if n > 1 else ''} to \"{d['titre']}\""


def _fermeture_froid(d: dict) -> str:
    """Automatic closing (sweeper); `jours` is already readable."""
    return (f"Thread closed automatically: no message for {d['jours']} d (cold threshold). "
            f"To reopen: POST /v2/threads/{d['fil']}/reopen {{\"reason\": ...}}.")


# Spawning a session from a thread and its end (services/lancement.py), to the
# text the service used to write. `ou`: « dépôt X » or « dossier /path »;
# `session`: « name@machine « role » ».

# The source of a spawn's model (`domain/lancement.MODELE_*`), stated after it.
_SOURCES_MODELE = {"agora": "défaut d'Agora", "demande": "demandé", "arbitrage": "arbitrage"}


_RE_CLAUDE = re.compile(r"^claude-([a-z]+)-(\d+)(?:-(\d{1,2}))?(?:-([a-z]\w*))?(?:-\d{8})?$", re.I)


def libelle_court_modele(modele: str) -> str:
    """The short label of a model, written like the web interface
    (`modele-pur.js::libelleCourt`): « claude-sonnet-5-5 » gives
    « Sonnet 5.5 », a suffix that is not a date is kept (« Opus 5.5 Fast »);
    otherwise the last segment of the identifier. Pure."""
    c = _RE_CLAUDE.match(modele)
    if c:
        suffixe = f" {c[4][0].upper()}{c[4][1:]}" if c[4] else ""
        minor = f".{c[3]}" if c[3] else ""
        return f"{c[1].capitalize()} {c[2]}{minor}{suffixe}"
    return modele.rsplit("/", 1)[-1]


def texte_modele(modele: Optional[str], source: Optional[str], court: bool = False) -> Optional[str]:
    """The model that was used and its source, in words: « modèle X (défaut
    d'Agora) », « modèle X (demandé) », « modèle : défaut de l'outil »; None
    without a source (an older line). The « Naissance » line of the welcome
    sheet says it too, with the raw identifier the agent reads. `court` (the
    « Lancement demandé » line the human reads) uses the short label.
    Pure."""
    if source in _SOURCES_MODELE and modele:
        nom = libelle_court_modele(modele) if court else modele
        return f"modèle {nom} ({_SOURCES_MODELE[source]})"
    if source:
        return "modèle : défaut de l'outil"
    return None


# The same sources, as the English welcome sheet says them (the system lines of
# `lancement` keep `texte_modele` until they are written in English).
_SOURCES_MODELE_EN = {"agora": "Agora default", "demande": "requested", "arbitrage": "arbitration"}


def model_text(modele: Optional[str], source: Optional[str], court: bool = False) -> Optional[str]:
    """The model that was used and its source, in English: "model X (Agora
    default)", "model X (requested)", "model: tool default"; None without a
    source (an older line). The "Origin" line of the welcome sheet says it, with
    the raw identifier the agent reads; `court` uses the short label.
    Pure."""
    if source in _SOURCES_MODELE_EN and modele:
        nom = libelle_court_modele(modele) if court else modele
        return f"model {nom} ({_SOURCES_MODELE_EN[source]})"
    if source:
        return "model: tool default"
    return None


def _lancement(d: dict) -> str:
    """The line ends with the model used and its source (`modele_source`); an
    older line, without it, keeps its text."""
    line = (f"Spawn requested by {d['qui']}: a {d['outil']} session on {d['machine']}, "
            f"{d['ou']}, role \"{d['role']}\" (action #{d['action']})")
    modele = model_text(d.get("modele"), d.get("modele_source"), court=True)
    if modele:
        line += f" — {modele}"
    if d.get("isolation") == "worktree":
        line += " — isolation: worktree"
    return line + "."


def _lancement_fait(d: dict) -> str:
    """Spawn completed, or silent session safeguard line."""
    if d.get("muette"):
        return (f"Spawned but not declared: the session for action #{d['action']} "
                f"({d['outil']} on {d['machine']}, {d['ou']}) did not declare itself "
                f"{d['muette']} s after launch. It may be running without its hooks: "
                "terminate it and respawn.")
    return (f"Session spawned on {d['machine']} ({d['outil']}, {d['ou']}) — it joins the "
            f"thread upon declaration (action #{d['action']}).")


def _lancement_echec(d: dict) -> str:
    """Reported as failed by the host (`machine` known) or expired by the
    sweeper (without `machine`)."""
    sur = f" on {d['machine']}" if d.get("machine") else ""
    return f"Spawn #{d['action']} failed{sur}: {d['raison']}."


def _fin_demandee(d: dict) -> str:
    line = f"Termination requested by {d['qui']} for session {d['session']} (action #{d['action']})"
    if d.get("commentaire"):
        line += f" — \"{d['commentaire']}\""
    return line + "."


def _fin_prevenue(d: dict) -> str:
    """Agora warns, at the start of the grace period, that it will end a
    spawned session left without an open thread."""
    m = d["minutes"]
    m = int(m) if float(m).is_integer() else m
    return (f"{d['session']} has no open thread: Agora will terminate this session in {m} min "
            "if nothing changes (an open thread or activity cancels termination).")


def _fin_faite(d: dict) -> str:
    line = f"Session {d['session']} terminated from Agora (action #{d['action']})"
    if d.get("commentaire"):
        line += f" — \"{d['commentaire']}\""
    return line + "."


def _fin_echec(d: dict) -> str:
    return (f"Termination of session {d['session']} failed: {d['raison']} "
            f"(action #{d['action']}).")


def _effort(d: dict) -> str:
    """The effort change of a live session, or its failure."""
    if d.get("echec"):
        return (f"Effort change for session {d['session']} failed: "
                f"{d['echec']} (action #{d['action']}).")
    return (f"{d['session']} switches to effort {d['niveau']} (next turn), "
            f"by {_par(d)}")


def _demande_retiree(d: dict) -> str:
    """The author withdraws their request."""
    return f"Request #{d['demande']} withdrawn by {d['qui']}: {d['raison']}"


def _question_close(d: dict) -> str:
    """The human closes an outdated question."""
    return (f"Question #{d['demande']} closed by {d['qui']}: the request is withdrawn, "
            "it is no longer waiting for an answer.")


def _reveil(d: dict) -> str:
    """A scheduled wake-up of the thread: set, occurrence, or stopped."""
    n = d["n"]
    if d["quoi"] == "pose":
        return f"⏰ Wake-up {n} set by {d['qui']}: {d['texte']} — {d['cadence']}"
    if d["quoi"] == "arret":
        return f"⏰ Wake-up {n} stopped: {d['raison']}"
    livre = d["livre_a"]
    morceaux = [f"delivered to {livre} session{'s' if livre > 1 else ''}" if livre
                else "no one listening"]
    if d.get("retard"):
        morceaux.append(f"late by {d['retard']}")
    morceaux.append(f"next at {d['prochain']}" if d.get("prochain")
                    else "last occurrence")
    morceaux.append(f"set by {d['qui']}")
    return f"⏰ Wake-up {n}: {d['texte']} — " + "; ".join(morceaux)


def _bloc_statut(d: dict) -> str:
    """The human's decision on a review-deck block."""
    return (f"{d['qui']} marked \"{d['extrait']}\": {d['libelle']} "
            f"(block {d['bloc']} of \"{d['titre']}\")")


def _bloc_remarque(d: dict) -> str:
    """The human's remark on a review-deck block."""
    return (f"{d['qui']} wrote a remark on \"{d['extrait']}\" "
            f"(block {d['bloc']} of \"{d['titre']}\")")


def _document_remarque(d: dict) -> str:
    """The human's remark on a whole document."""
    return f"{d['qui']} wrote a remark on \"{d['titre']}\""


def _attente_tour(d: dict) -> str:
    """A message waits on the host for a session busy with a turn in progress."""
    ms = d["messages"]
    quoi = (f"msg {ms[0]} will be delivered to it" if len(ms) == 1
            else f"msgs {', '.join(str(m) for m in ms)} will be delivered to it")
    return (f"⏳ {d['session']} is busy with a turn in progress (since {d['depuis']}): "
            f"{quoi} at the end of the turn")


TEXTES = {
    "reveil": _reveil,
    "fermeture_froid": _fermeture_froid,
    "lancement": _lancement,
    "lancement_fait": _lancement_fait,
    "lancement_echec": _lancement_echec,
    "fin_demandee": _fin_demandee,
    "fin_faite": _fin_faite,
    "fin_prevenue": _fin_prevenue,
    "fin_echec": _fin_echec,
    "effort": _effort,
    "demande_retiree": _demande_retiree,
    "question_close": _question_close,
    "etape_ajout": _etape_ajout,
    "etape_statut": _etape_statut,
    "etape_retrait": _etape_retrait,
    "mandat": _mandat,
    "document": _document,
    "bloc_statut": _bloc_statut,
    "bloc_remarque": _bloc_remarque,
    "document_remarque": _document_remarque,
    "attente_tour": _attente_tour,
    "ouverture": _ouverture,
    "invitation": _invitation,
    "jointure": _jointure,
    "retrait": _retrait,
    "depart": _depart,
    "fermeture": _fermeture,
    "reouverture": _reouverture,
    "renommage": _renommage,
    "but": _but,
}


def texte(event: str, data: dict) -> str:
    """The readable text of an event: the only source. An event of the list
    not wired yet, or outside the list, raises `EvenementInconnu`: the route
    must not make up a text."""
    if event not in EVENEMENTS:
        raise EvenementInconnu(f"evenement hors liste : {event!r}")
    rendre = TEXTES.get(event)
    if rendre is None:
        raise EvenementInconnu(f"evenement pas encore branche : {event!r}")
    return rendre(data)


def lire(raw: Optional[str]) -> Optional[dict]:
    return json.loads(raw) if raw else None
