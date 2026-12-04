"""Session measurements and the "ask to compact" action.

The computation is pure (`domain/metrics.py`); this service reads and writes
the database (`db/capabilities.py`) and assembles.

- **The measurement**: the machine service sends `PUT
  /v2/poste/sessions/mesures` for the sessions of ITS machine: per session, the
  measurement capabilities it carries (`presentes`, `absentes`) and the
  measurement (model, consumed context, window if it reads it, in the middle of
  a turn or idle, and `mesure_du`: when the value was taken). A measurement is
  only taken for a capability declared present in the same send; a session of
  another machine, ended or unknown is explicitly refused, element by element.
  The latest measurement replaces the previous one (a state). The capabilities
  `agora/session.context.read`, `.model.read`, `.busy.read` are only "yes"
  through this declaration (`domain/capabilities`, `SessionVue.poste`).
- **Ask to compact**: an operator action (the interface). None of the user's
  tools can compact an interactive session from outside
  (`agora/session.compact.trigger` absent everywhere): the action warns the
  user ("For You": "session X is approaching N %: type /compact") and tells the
  session (a delivery line), triggering nothing. It is traced in the `actions`
  table (everything is traced). If one day the tool can compact, the same
  action will drop the action for the layer that executes it, only if
  `actions.actif`; otherwise, the manual way.
- **Closing**: by the user ("done", or "cancel") from "For You", or on its own
  when the next measurement shows the context has fallen by at least half
  (compaction observed), or by the sweeper (`annulee`) when the session has
  ended.
"""

from __future__ import annotations

from typing import Optional

from .. import clock
from ..actor import Actor, owner_of
from ..db import actions as adb
from ..db import capabilities as cdb
from ..db import identities
from ..domain import capabilities as dc
from ..domain.action import Action
from ..domain import metrics as dm
from ..domain import ownership
from ..domain import pulse as pulse_rules
from ..errors import AgoraError, champ_invalide
from . import capabilities as csvc
from . import permission_wait as permission_svc

COMPACT_TYPE = dm.COMPACT_TYPE
HUMAN_LANE = "humain"        # the tool cannot: the human types /compact
LANE_DAEMON = "couche"        # the tool can: the execution layer will do it


def vue(row: dict, now=None, declares=None) -> Optional[dict]:
    """The served shape of the measurements of a session row (None: never
    measured, no gauge). `declares`: the catalog declared by the machine for
    the session's tool, when the caller has it.
    """
    return dm.vue(row, csvc.vocabulary_value().modeles, now or clock.now_dt(),
                  pulse_rules.BUSY_WINDOW_S, declares)


# -- the measurement
# ---------------------------------------------------------------------------

def _read(data: dict) -> dm.Metric:
    try:
        return dm.read_metric(data)
    except dm.InvalidMetric as e:
        raise champ_invalide(
            why=f"Metric refused: {e}.",
            what_to_do="Send modele (string), contexte_utilise and contexte_max (integers), "
                       "en_tour (boolean); omit unmeasured fields. Nothing was written.",
            fields=[{"name": p["champ"], "problem": p["probleme"]} for p in e.problemes]
        ) from None


async def _observe(db, session_id: int, before_value: Optional[dict], m: dm.Metric,
                     now: str) -> list[int]:
    """Closes the compaction requests the measurement shows as done (context
    fallen by half); returns their ids.
    """
    closed_ones = []
    if before_value and dm.compaction_observed(before_value.get("contexte_utilise"), m.contexte_utilise):
        for a in await adb.open_actions(db, COMPACT_TYPE, session_id):
            if await adb.finish_action(db, a.id, "faite", {
                    "constate": "mesure", "contexte_avant": before_value.get("contexte_utilise"),
                    "contexte_apres": m.contexte_utilise}, now):
                closed_ones.append(a.id)
    return closed_ones


async def host_sessions(db, machine_id: int) -> list[dict]:
    """The open sessions of the machine, for the machine to recognize them."""
    return await cdb.host_sessions(db, machine_id)


async def du_poste(db, machine_id: int, items: list[dict], *,
                   proprietaire: Optional[int], machine: Optional[str] = None) -> dict:
    """What the machine service of `machine_id` measures about its sessions. Each
    element is accepted or refused (`code`, `raison`), writing nothing for a
    refused one; an unreadable measurement refuses its element. The machine is
    recognized by its identifier, never by its name; `proprietaire`: the user
    of the token's machine; `machine`: its name, returned as is.
    """
    rows = await cdb.sessions(db, [it["session_id"] for it in items])
    now = clock.now()
    voc = csvc.vocabulary_value()
    allowed_ones = voc.of_scope("session")
    out = []
    sends, taken = [], []   # written together, after sorting
    for it in items:
        sid = it["session_id"]
        session = rows.get(sid)
        # `dm.trier_envoi` stays generic (Mapping): bridge through `vars()`.
        refusal = dm.sort_upload(it, vars(session) if session else None, machine_id, allowed_ones,
                               proprietaire=proprietaire)
        m = decl = None
        if refusal is None:
            try:
                m = _read(it.get("mesures") or {})
                decl = dc.read_declaration(voc, it, ("session",), now)
            except AgoraError as e:
                refusal = {"code": e.body["error"], "raison": e.body["why"]}
            except dc.InvalidDeclaration as e:
                refusal = {"code": e.code, "raison": str(e)[:300]}
        if refusal is not None:
            out.append({"session_id": sid, "pris": False, **refusal})
            continue
        # The whole session scope, declared by the connector; with the
        # measurement, in the same transaction.
        if not any(v is not None for v in (it.get("mesures") or {}).values()):
            m = None
        sends.append((sid, m, decl.to_json()))
        element = {"session_id": sid, "pris": True, "compactages_constates": []}
        taken.append((element, m, session.proprietaire))
        out.append(element)
    earlier_values = await cdb.set_mesures(db, sends, now)
    measured_ones = []
    for (element, m, owner_row), before_value in zip(taken, earlier_values):
        if m is not None:
            element["compactages_constates"] = await _observe(
                db, element["session_id"], before_value, m, now)
            measured_ones.append((element["session_id"], m, owner_row))
    # The automatic handoff above the threshold, and the soft end of a former
    # session that was waiting for the end of its turn.
    from . import auto_successor
    await auto_successor.after_metrics(db, measured_ones)
    return {"machine": machine, "recu_le": now, "sessions": out}


END_STATES = ("faite", "annulee")


async def close_out(db, action_id: int, etat: str, who: Actor, *,
                   user_id: Optional[int] = None) -> dict:
    """The user closes a compaction request: `faite` (they typed /compact) or
    `annulee`. 404 unknown, 409 already closed (the first wins). Only that of a
    session of theirs (`user_id`: the interface user); someone else's returns
    the same 404.
    """
    a = await adb.action(db, action_id)
    session = await cdb.session(db, a.cible_session) if a is not None else None
    owner_row = await owner_of(db, who, user_id)
    own = session is not None and ownership.owns(owner_row, session.proprietaire)
    # The card of a pending permission goes through the same door ("Seen"); it
    # does not come back for that blockage. "Seen" removes it from "For You"
    # without closing it: as long as the blockage lasts, the session's thread
    # displays it; it closes on resumption (or session ended).
    if a is not None and a.type == permission_svc.TYPE and own:
        if etat not in END_STATES:
            raise champ_invalide(why=f"Unknown state {etat!r}.",
                                 what_to_do="`faite` or `annulee`.")
        if not await permission_svc.marquer_vue(db, action_id, who.handle):
            raise AgoraError(409, "deja_fermee",
                             why=f"Card {action_id} is already seen or closed ({a.etat}).",
                             what_to_do="Nothing to do.", id=action_id, etat=a.etat)
        a = await adb.action(db, action_id)
        return {"id": a.id, "type": a.type, "etat": a.etat, "session_id": a.cible_session,
                "fini_le": a.fini_le, "resultat": a.resultat, "vue": True}
    if not dm.own_request(a.type if a is not None else None, owner_row,
                            session.proprietaire if session is not None else None):
        raise AgoraError(404, "inconnu", why=f"No compaction request {action_id}.",
                         what_to_do="Re-read For you: GET /v2/ui/pour-toi.",
                         resource="action", id=action_id)
    if etat not in END_STATES:
        raise champ_invalide(why=f"Unknown state {etat!r}.", what_to_do="`faite` or `annulee`.")
    ok = await adb.finish_action(db, action_id, etat, {"par": who.handle}, clock.now())
    if not ok:
        raise AgoraError(409, "deja_fermee",
                         why=f"Request {action_id} is already closed ({a.etat}).",
                         what_to_do="Nothing to do.", id=action_id, etat=a.etat)
    return action_view(await adb.action(db, action_id))


async def fermer_sessions_finies(db) -> list[int]:
    """The sweeper closes (`annulee`) the compaction requests whose session has
    ended: they are waiting for nothing. Idempotent (closing is conditional:
    the first wins).
    """
    now = clock.now()
    closed_ones = []
    for a in await adb.open_actions(db, COMPACT_TYPE):
        if a.session_ended_at is None:
            continue
        if await adb.finish_action(db, a.id, "annulee", {
                "constate": "session_terminee", "par": "balayeur",
                "session_terminee_le": a.session_ended_at}, now):
            closed_ones.append(a.id)
    return closed_ones


def action_view(a: Action) -> dict:
    """`Action` types the columns common to both generations of actions; the
    returned shape (compaction) does not change: see `domain/action.py` for the
    merge deferred to later. `a` is already an `Action`, returned by
    `db/actions.py` (no longer a dict to rebuild here).
    """
    act = a
    p = act.parametres or {}
    return {"id": act.id, "type": act.type, "etat": act.etat,
            "session_id": act.cible_session, "demandeur": act.demandeur_handle,
            "demandeur_kind": act.demandeur_kind, "profondeur": act.profondeur,
            "voie": p.get("voie"), "pourquoi": p.get("pourquoi"),
            "ligne_humain": p.get("ligne_humain"), "pourcentage": p.get("pourcentage"),
            "demande_le": act.demande_le, "fini_le": act.fini_le,
            "resultat": act.resultat}


# -- "For You"
# --------------------------------------------------------------------------


async def pour_toi(db, *, user_id: Optional[int] = None) -> dict:
    """What "For You" shows about sessions: the open compaction requests (one line
    for the human each) and the context gauge of each open session that
    measures it, fullest first. Those of the sessions of the user `user_id`
    (`domain/propriete`).
    """
    def own_set(items):
        return ownership.their_own(user_id, items)
    now = clock.now_dt()
    # The declared installations, for the window declared by the machine: the
    # action rows carry the machine and the tool of their session, session rows
    # the ids.
    insts = {r["id"]: r for r in await cdb.installations(db)}
    requests = []
    open_ones = {}
    for a in own_set(await adb.open_actions(db, COMPACT_TYPE)):
        if a.session_ended_at is not None:
            continue                    # session ended: the request waits for nothing
        open_ones[a.cible_session] = a.id
        requests.append({**action_view(a),
                         "handle": identities.handle(a.name, a.machine),
                         "session_code": a.session_code, "session_role": a.session_role,
                         # `vue()` reads a generic Mapping: bridge through
                         # `vars()`, as for a Session. Without `age_s`, which
                         # moved every second.
                         "mesures": dm.ageless(
                             vue(vars(a), now, declares=csvc.declared_catalog_name(
                                 insts, a.machine, a.agent_type, a.proprietaire)))})
    sessions = []
    for r in own_set(await cdb.measured_sessions(db)):
        # Without `age_s` (`dm.sans_age`), which moved every second.
        v = dm.ageless(vue(vars(r), now, declares=csvc.declared_catalog(vars(r), insts)))
        sessions.append({"session_id": r.id, "code": r.code, "role": r.role,
                         "handle": identities.handle(r.name, r.machine),
                         "agent_type": r.agent_type, "repo": r.repo,
                         "mesures": v, "compactage_demande": open_ones.get(r.id)})
    sessions.sort(key=lambda s: (-(s["mesures"]["pourcentage"] or -1),
                                 -(s["mesures"]["contexte_utilise"] or 0)))
    return {"compactages": requests, "sessions_contexte": sessions}
