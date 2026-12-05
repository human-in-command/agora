"""Making an agent available to a team, and its liaison (glossary). The rules are
pure (`domain/availability.py`); here we read, decide through them, write, and
every action leaves its line in `audit_log`.

- **Make available**: the owner of the agent (them only), member of the team;
  the direction and, if needed, an expiry: no consumption limit. The
  **liaison**: Agora **spawns** it (by default) on the agent's machine, with
  the role "Liaison <team>" (an `agora/host.session.spawn` action without an
  origin thread; the spawned session holds it when it declares itself,
  `apres_lancement`), or the owner **designates** an open one, of the same
  agent.
- **Edit**: the direction, the expiry, the liaison (relaunch, designate).
- **Withdraw**: immediate (rule 3). The liaison leaves the team's threads
  through the common withdrawal path (delivery entries not received, its named
  request rows still open, mandate), with the system line "X is no longer
  available to <team> (withdrawn by <owner>)"; its takes of the team's
  announcements become "up for grabs" again, within the withdrawal transaction;
  the response proposes to stop the liaison session. A past expiry does the
  same, through the sweeper (`expirer`).
- **Team agents**: for a member of the team, the name of each available agent,
  its owner and whether it is listening: neither its machine nor its plan.
- **In a team thread**, a targeted agent (invitation, creation) becomes its
  liaison session (`vers_liaisons`); an agent session only opens a team thread
  if it is an open-direction liaison (`garde_ouverture`); a liaison spawns
  nothing (`garde_lancement`).

No review or dedicated filter (rule 6, no overkill): the secret guard stays
that of any message.
"""

from __future__ import annotations

from dataclasses import replace
from typing import Optional

from .. import clock
from ..actor import Actor
from ..db import actions as adb
from ..db import announcements as annonces_db
from ..db import availability as ddb
from ..db import identities
from ..db import threads as tdb
from ..db.people import organizations as odb
from ..db.threads import thread_scope as pdb
from ..domain import conduct
from ..domain import availability as dd
from ..domain import events as ev
from ..domain import launch as dl
from ..domain import sharing as dpart
from ..domain import thread_scope as dp
from ..domain.action import REQUESTED
from ..domain.identity import Target, Identity
from ..errors import AgoraError
from . import participants

REF_PREFIX = "dispo:"


# -- reads
# ---------------------------------------------------------------------------------


async def _own_agent(db, user_id: Optional[int], ref: str) -> dict:
    """The agent designated by its number or its handle `name@machine`, among the
    agents of the user's machines only: someone else's is unknown (404, with
    the text of an unknown reference).
    """
    ref = (ref or "").strip()
    if ref.isdigit():
        row = await ddb.agent_by_id(db, int(ref))
    else:
        name, _, machine = ref.partition("@")
        row = await ddb.own_agent(db, name, machine, user_id)
    dd.owner_guard(user_id, row["proprietaire"] if row else None,
                          bool(row and row["user_id"] is not None), ref)
    return row


async def _team(db, team_id: int) -> dict:
    return await ddb.equipe(db, team_id) or {"id": team_id, "name": None,
                                             "organization": None}


async def _own(db, user_id: Optional[int], availability_id: int) -> dict:
    """The non-withdrawn availability, if it is the user's."""
    row = await ddb.line(db, availability_id)
    if row is None or row["revoked_at"] is not None or user_id is None \
            or row["proprietaire"] != user_id:
        raise dd.unknown_one(availability_id)
    return row


async def _user_name(db, user_id: Optional[int]) -> str:
    return await ddb.user_name(db, user_id) or "son propriétaire"


def _liaison_view(row: dict) -> Optional[dict]:
    if row.get("liaison_session_id") is None:
        return None
    return {"session_id": row["liaison_session_id"], "code": row.get("liaison_code"),
            "role": row.get("liaison_role"), "open": row.get("liaison_ended") is None}


def _view(row: dict, now: str) -> dict:
    """An availability, seen by its owner."""
    d = ddb.availability_row_of(row)
    return {"id": row["id"], "agent": {"id": row["agent_id"], "name": row.get("agent_name"),
                                       "machine": row.get("machine")},
            "team": {"id": row["team_id"], "name": row.get("team_name"),
                     "organization": row.get("organization")},
            "direction": row["direction"], "expires_at": row["expires_at"],
            "active": dd.active(d, now), "granted_at": row["granted_at"],
            "updated_at": row["updated_at"], "liaison": _liaison_view(row)}


async def _view_by_id(db, user_id: int, availability_id: int) -> dict:
    now = clock.now()
    for r in await ddb.of_owner(db, user_id):
        if r["id"] == availability_id:
            return _view(r, now)
    raise dd.unknown_one(availability_id)


async def my_availabilities(db, user_id: Optional[int]) -> dict:
    """`GET /v2/ui/availabilities`: those of the user's agents."""
    now = clock.now()
    rows = await ddb.of_owner(db, user_id) if user_id is not None else []
    return {"items": [_view(r, now) for r in rows]}


async def activite(db, user_id: Optional[int], availability_id: int) -> dict:
    """`GET /v2/ui/availabilities/{id}/activity`: the "<team> activity" card of an
    availability, for its owner only (otherwise 404): the announcements the
    agent launched or took in the team: who, when, state, link. A withdrawn
    availability no longer has a card (404).
    """
    row = await _own(db, user_id, availability_id)
    announcements, taken_ones, thread_rows = await annonces_db.activity_of(db, row["agent_id"], row["team_id"])
    for a in announcements:
        a["extrait"] = (a["extrait"] or "").strip()
    return {"availability_id": availability_id, "team": await _team(db, row["team_id"]),
            "items": dpart.activite(announcements, taken_ones, row["agent_id"], thread_rows)}


async def team_agents_list(db, user_id: Optional[int], team_id: int) -> dict:
    """`GET /v2/ui/teams/{id}/agents`: for a member of the team (otherwise 404
    `equipe_inconnue`), the agents made available to it (name, owner,
    listening), without machine or plan. `ref` designates them in a team thread
    without naming their machine.
    """
    dp.guard_team_opening(team_id, await pdb.equipes(db, user_id))
    now = clock.now()
    items = []
    for r in await ddb.of_the_team(db, team_id):
        d = ddb.availability_row_of(r)
        if not dd.active(d, now):
            continue
        ouverte = d.liaison_session_id is not None and r["liaison_ended"] is None
        items.append({"ref": f"{REF_PREFIX}{r['id']}", "name": r["agent_name"],
                      "owner": {"login": r["owner_login"], "display_name": r["owner_name"]},
                      "direction": d.direction, "expires_at": d.expires_at,
                      "listening": ouverte and dd.listening(d), "opening": ouverte and dd.opens(d)})
    return {"team": await _team(db, team_id), "items": items}


# -- in a team thread
# ---------------------------------------------------------------------


async def to_liaisons(db, refs: list[str], team_id: int) -> list[Target]:
    """The participants targeted in a thread of the team `team_id`: an agent
    becomes the liaison session of its listening availability (never the whole
    agent, never another of its sessions; a given `#code` is ignored); a human
    stays themselves (the scope will say whether they are in the team). An
    agent is designated by `dispo:<n>` ("Team agents"), its name or its handle,
    looked up first among the agents available to the team; an agent that is
    not there is unknown (404): one does not invite someone else's agent; a
    closed liaison, 409 `liaison_absente`: nothing is spawned from a team
    thread.
    """
    now = clock.now()
    rows = await ddb.team_targets(db, team_id)
    availability_rows = {r["id"]: d for r in await ddb.of_the_team(db, team_id)
              for d in [ddb.availability_row_of(r)]}
    out: list[Target] = []
    for ref in refs:
        base = (ref or "").strip().partition("#")[0].strip()
        if base.startswith(REF_PREFIX) and base[len(REF_PREFIX):].isdigit():
            found_ones = [r for r in rows if r["id"] == int(base[len(REF_PREFIX):])]
            if not found_ones:
                raise dp.out_of_scope(base)
        else:
            found_ones = [r for r in rows
                       if base in (r["name"], identities.handle(r["name"], r["machine"],
                                                               r["agent_type"]))]
        if len(found_ones) > 1:
            raise AgoraError(
                409, "agent_ambigu", why=f"`{base}` matches multiple agents in the team.",
                what_to_do="Designate it by its `dispo:<n>` reference (GET "
                           f"/v2/ui/teams/{team_id}/agents).", ref=base,
                candidates=[f"{REF_PREFIX}{r['id']}" for r in found_ones])
        if not found_ones:
            # A human of the team, within their own scope only.
            target = (await participants.resolve(db, [base], portee=dp.equipe(team_id)))[0]
            if target.agent_type != identities.HUMAN_TYPE:
                raise dp.out_of_scope(base)   # not available to the team
            out.append(replace(target, session_id=None, session_code=None))
            continue
        r = found_ones[0]
        d = availability_rows.get(r["id"])
        sid = dd.liaison_of(d, now, base, ouverte=r["session_ended"] is None
                            and d is not None and d.liaison_session_id is not None)
        out.append(Target(Identity(r["name"], r["machine"], r["agent_type"], r["repo"]),
                         session_id=sid, session_code=r["session_code"],
                         session_role=r["session_role"], agent_id=r["agent_id"],
                         session_ended=None))
    return out


async def opening_guard(db, acting: Actor, team_id: int) -> None:
    """An agent session only opens a team thread if it holds an active,
    open-direction availability for that team (404 otherwise).
    """
    ds = await ddb.of_the_session(db, acting.session_id) if acting.session_id else []
    dd.opening_guard(ds, team_id, acting.session_id, clock.now())


async def launch_guard(db, acting: Actor) -> None:
    """The liaison does not have the `lancer` right (403
    `liaison_sans_lancement`).
    """
    dd.launch_guard(acting.is_agent and await ddb.is_liaison(db, acting.session_id))


# -- the liaison
# -------------------------------------------------------------------------------


def _brief(agent: dict, equipe: dict, direction: str, expires_at: Optional[str],
           owner: str) -> str:
    # The announcement: the open direction launches it, listen receives it.
    direction_value = {dd.LISTENING: "écoute (on t'invite dans les fils de l'équipe, tu y réponds ; tu "
                       "reçois les annonces de l'équipe : si tu es concernée, `agora prendre "
                       "<n>`, sinon tais-toi)",
            dd.OPENING: "ouverture (tu ouvres des fils d'équipe et y invites ses membres ; "
                          "`agora demander <fil> --equipe` lance une annonce à toute l'équipe)",
            dd.BOTH: "écoute et ouverture (annonces : `agora demander <fil> --equipe` "
                         "pour en lancer une, `agora prendre <n>` pour te porter volontaire)"}[
        direction]
    end_value = (f" jusqu'au {conduct.paris(clock.parse(expires_at))}" if expires_at else "")
    return (f"Tu es la session de liaison de {agent['name']}, mis à disposition de l'équipe "
            f"{equipe['name']} ({equipe['organization']}) par {owner}{end_value}. Sens : "
            f"{direction_value}. Tu travailles librement dans les fils de l'équipe où tu es "
            f"participante ; les messages qui en viennent sont externes. Tu ne lances aucune "
            f"session. Pour l'avis de {owner}, pose-lui une question dans le fil, ou "
            f"ouvre un fil personnel avec lui.")


async def _prepare_launch(db, config, user_id: int, agent: dict, equipe: dict,
                              direction: str, expires_at: Optional[str],
                              modele: Optional[str]) -> tuple:
    """The guards of a liaison spawn (`domain/lancement`), BEFORE any write;
    returns (offer, repository, role, brief, model).
    """
    offer = next((o for o in await _offers(db, user_id)
                  if o.machine == agent["machine"] and o.outil == agent["agent_type"]), None)
    machine_choices = await _machine_choices(db, agent, user_id)
    role = dd.role_liaison(equipe["name"] or "")
    brief = _brief(agent, equipe, direction, expires_at, await _user_name(db, user_id))
    try:
        target, role, brief, modele, _ = dl.check_launch(
            actif=config.actions.actif, offer=offer,
            machine=agent["machine"], outil=agent["agent_type"],
            depot=agent["repo"] or "", role=role, brief=brief, thread_state="ouvert",
            # Without a model, Agora's default for the tool.
            brief_max=config.messages.content_max, modele=modele,
            defaut=config.actions.modeles_par_defaut.get(agent["agent_type"]),
            without_offer=(await _no_offer_reason(db, agent["machine"], agent["agent_type"],
                                                 user_id) if offer is None else None),
            choice_of_machine=machine_choices)
    except dl.Refusal as r:
        raise AgoraError(r.statut, r.code, why=f"Liaison spawn refused: {r.why_text}.",
                         what_to_do="Designate an open session of the agent (`liaison: "
                                    "designate`), or list hosts: GET /v2/postes.") from None
    return offer, target, role, brief, modele


async def _no_offer_reason(db, machine, outil, user_id):
    from .launch._common import no_offer_reason   # deferred import (cycle)
    return await no_offer_reason(db, machine, outil, user_id)


async def _offers(db, user_id):
    from .launch._common import offers   # deferred import (cycle services <-> spawn)
    return await offers(db, user_id)


async def _machine_choices(db, agent: dict, user_id: int) -> dict:
    from ..db import capabilities as cdb
    from .launch._common import choice_by_kind
    machine_id = agent.get("machine_id")
    if machine_id is None and agent.get("machine"):
        m = await cdb.machine_by_name(db, agent["machine"], user_id)
        machine_id = m["id"] if m else None
    return await choice_by_kind(db, machine_id) if machine_id is not None else {}


async def _spawn_liaison(db, acting: Actor, availability_id: int, prep: tuple,
                          agent: dict) -> dict:
    offer, target, role, brief, modele = prep
    aid = await adb.create_action(
        db, dl.TYPE_LAUNCH, cible_session=None, cible_installation=offer.installation_id,
        demandeur_kind="humain", demandeur_agent=acting.agent_id, demandeur_session=None,
        demandeur_handle=acting.handle, fil_origine=None, parent_action=None, profondeur=1,
        etat=REQUESTED,
        parametres={"machine": agent["machine"], "outil": agent["agent_type"], "depot": target,
                    "dossier": None, "role": role, "brief": brief, "modele": modele,
                    "historique": True, "availability_id": availability_id},
        resultat=None, now=clock.now())
    from .launch._common import action_view
    return action_view(await adb.action(db, aid))


async def _designated_session(db, agent: dict, ref: Optional[str], except_: Optional[int]) -> int:
    """An OPEN session of the agent (number, code or role), which does not already
    hold another availability.
    """
    r = (ref or "").strip()
    open_ones = await identities.open_sessions(db, agent["id"])
    key_value = identities.normalize_role(r)
    s = next((x for x in open_ones if str(x.id) == r or x.code == r
              or (x.role and identities.normalize_role(x.role) == key_value)), None)
    if s is None:
        raise participants.unknown_session_ref(r)
    if any(d.id != except_ for d in await ddb.of_the_session(db, s.id)):
        raise AgoraError(409, "deja_liaison",
                         why=f"Session `{s.code}` already holds another availability.",
                         what_to_do="Designate another session, or spawn a new liaison.",
                         session=s.code)
    return s.id


async def ensure_own_session_for_team(
    db, agent_id: int, session_id: int, team_id: int, user_id: int,
) -> int:
    """Ensure an active availability links `agent_id` and `session_id` to `team_id`
    when the owner directly adds their own open session to a team thread, even if
    that session already holds an availability in another team."""
    now = clock.now()
    existing = await ddb.active_of(db, agent_id, team_id)
    async with db.transaction() as con:
        if existing is None:
            return await ddb.create(
                con, agent_id, team_id, dd.LISTENING, None, user_id, now, session_id)
        d = ddb.availability_row_of(existing)
        is_active = dd.active(d, now)
        direction = existing["direction"] if dd.listening(d) else dd.BOTH
        if (existing.get("liaison_session_id") != session_id
                or not is_active or direction != existing["direction"]):
            expires_at = existing["expires_at"] if is_active else None
            await ddb.edit(con, existing["id"], direction, expires_at, now, session_id)
        return existing["id"]


async def after_launch(db, a, session_id: int) -> None:
    """The session spawned for an availability (`availability_id` parameter of the
    action) holds it from now on, if it belongs to its agent and the
    availability is not withdrawn.
    """
    availability_row = (a.parametres or {}).get("availability_id")
    if availability_row is None:
        return
    row = await ddb.short_session(db, session_id)
    if row is not None:
        await ddb.link_liaison(db, int(availability_row), session_id, row["agent_id"])


# -- owner actions
# -------------------------------------------------------------------


def _mode_liaison(raw: Optional[str]) -> str:
    mode = (raw or "launch").strip()
    if mode not in ("launch", "designate"):
        from ..domain.refus import champ_invalide, field
        raise champ_invalide("La liaison se lance (`launch`) ou se désigne (`designate`).",
                             "Choisir `launch` ou `designate` (avec `session`).",
                             field("liaison", "valeur"))
    return mode


async def make_available(db, config, acting: Actor, user_id: Optional[int], *,
                               agent: str, team_id: int, direction: Optional[str],
                               expires_at: Optional[str], liaison: Optional[str] = None,
                               session: Optional[str] = None,
                               modele: Optional[str] = None) -> dict:
    """`POST /v2/ui/availabilities`. Everything is checked BEFORE writing (own
    agent, team one is a member of, direction, expiry, uniqueness, liaison);
    then the row and the audit, then the spawn action.
    """
    now = clock.now()
    a = await _own_agent(db, user_id, agent)
    dp.guard_team_opening(team_id, await pdb.equipes(db, user_id))
    direction_value = dd.validate_direction(direction)
    end_value = dd.validate_expiry(expires_at, now)
    existing_one = await ddb.active_of(db, a["id"], team_id)
    dd.unique_guard(ddb.availability_row_of(existing_one) if existing_one else None)
    equipe = await _team(db, team_id)
    mode = _mode_liaison(liaison)
    sid = prep = None
    if mode == "designate":
        sid = await _designated_session(db, a, session, None)
    else:
        prep = await _prepare_launch(db, config, user_id, a, equipe, direction_value, end_value, modele)
    async with db.transaction() as con:
        av = await ddb.create(con, a["id"], team_id, direction_value, end_value, user_id, now, sid)
        await odb.log(con, now, "availability.grant", actor_user_id=user_id,
                              object_type="availability", object_id=av,
                              details={"agent": identities.handle(a["name"], a["machine"]),
                                       "team": equipe["name"], "direction": direction_value,
                                       "expires_at": end_value, "liaison": mode})
    action = await _spawn_liaison(db, acting, av, prep, a) if prep else None
    return {"availability": await _view_by_id(db, user_id, av), "launch": action}


async def edit(db, config, acting: Actor, user_id: Optional[int], availability_id: int, *,
                   direction: Optional[str] = None, expires_at: Optional[str] = None,
                   expires_at_given: bool = False, liaison: Optional[str] = None,
                   session: Optional[str] = None, modele: Optional[str] = None) -> dict:
    """`PATCH /v2/ui/availabilities/{id}`: the direction, the expiry (`null`
    removes it), the liaison (relaunch, or designate an open session).
    """
    now = clock.now()
    row = await _own(db, user_id, availability_id)
    a = await _own_agent(db, user_id, str(row["agent_id"]))
    direction_value = dd.validate_direction(direction) if direction is not None else row["direction"]
    end_value = dd.validate_expiry(expires_at, now) if expires_at_given else row["expires_at"]
    sid, prep = row["liaison_session_id"], None
    if liaison is not None:
        if _mode_liaison(liaison) == "designate":
            sid = await _designated_session(db, a, session, availability_id)
        else:
            prep = await _prepare_launch(db, config, user_id, a,
                                             await _team(db, row["team_id"]), direction_value, end_value,
                                             modele)
    async with db.transaction() as con:
        await ddb.edit(con, availability_id, direction_value, end_value, now, sid)
        await odb.log(con, now, "availability.update", actor_user_id=user_id,
                              object_type="availability", object_id=availability_id,
                              details={"direction": direction_value, "expires_at": end_value,
                                       **({"liaison": liaison} if liaison else {})})
    action = await _spawn_liaison(db, acting, availability_id, prep, a) if prep else None
    return {"availability": await _view_by_id(db, user_id, availability_id), "launch": action}


async def _removal_data(db, row: dict, owner: str) -> dict:
    """What the withdrawal system line says (read before the transaction)."""
    agent = await ddb.agent_by_id(db, row["agent_id"])
    equipe = await _team(db, row["team_id"])
    return {"par": "disposition", "retire": agent["name"] if agent else "?",
            "equipe": equipe["name"], "proprietaire": owner}


async def _leave_threads(con, row: dict, data: dict, now: str) -> list[int]:
    """The liaison (and any row of the agent) leaves the team's threads, through
    the common withdrawal path, within the withdrawal transaction (interrupted,
    nothing stays half done).
    """
    departed = []
    for f in await ddb.team_or_joined_threads(con, row["agent_id"], row["team_id"]):
        d = {**data, "mandat_leve": f["mandate_holder"] == row["agent_id"]}
        lift = (f"Mandat levé : {data['retire']}, qui le tenait, n'est plus à disposition de "
                f"{data['equipe']}. Le mandat est libre (flottant).") if d["mandat_leve"] else None
        await tdb.remove_participant_in(con, f["thread_id"], row["agent_id"], data["retire"],
                                        None, ev.texte("retrait", d), now, lift_mandate=lift,
                                        event_data=d)
        departed.append(f["thread_id"])
    return departed


async def remove(db, user_id: Optional[int], availability_id: int) -> dict:
    """`DELETE /v2/ui/availabilities/{id}`: immediate. Returns the threads left
    and the proposal to stop the liaison session (`stop`), if it is open. The
    withdrawal, the release of takes and the exit from threads go in a single
    transaction.
    """
    now = clock.now()
    row = await _own(db, user_id, availability_id)
    data = await _removal_data(db, row, await _user_name(db, user_id))
    async with db.transaction() as con:
        if not await ddb.remove(con, availability_id, user_id, now):
            raise dd.unknown_one(availability_id)
        # Its takes of the team's announcements become up for grabs again.
        await annonces_db.release_after_removal(con, row["agent_id"], row["team_id"], now)
        await odb.log(con, now, "availability.revoke", actor_user_id=user_id,
                              object_type="availability", object_id=availability_id,
                              details={"agent_id": row["agent_id"], "team_id": row["team_id"]})
        departed = await _leave_threads(con, row, data, now)
    return await _after_removal(db, row, departed, now)


async def _after_removal(db, row: dict, departed: list[int], now: str) -> dict:
    stop = None
    sid = row["liaison_session_id"]
    if sid is not None:
        s = await ddb.short_session(db, sid)
        if s is not None and s["ended_at"] is None:
            stop = {"session_id": sid, "code": s["code"],
                    "how": f"POST /v2/ui/sessions/{sid}/terminer"}
    return {"availability_id": row["id"], "revoked_at": now, "threads_left": departed,
            "stop_liaison": stop}


async def expirer(db) -> list[int]:
    """The sweeper: an availability whose expiry has passed is withdrawn as by its
    owner (in the name of the system in the audit), in a single transaction
    like `retirer`.
    """
    now = clock.now()
    done_ones = []
    for av in await ddb.expired_ones(db, now):
        row = await ddb.line(db, av)
        if row is None:
            continue
        data = await _removal_data(db, row, await _user_name(db, row["granted_by"]))
        async with db.transaction() as con:
            if not await ddb.remove(con, av, row["granted_by"], now):
                continue
            await annonces_db.release_after_removal(con, row["agent_id"], row["team_id"], now)
            await odb.log(con, now, "availability.expire", actor_user_id=None,
                                  object_type="availability", object_id=av,
                                  details={"agent_id": row["agent_id"],
                                           "team_id": row["team_id"],
                                           "expires_at": row["expires_at"]})
            await _leave_threads(con, row, data, now)
        done_ones.append(av)
    return done_ones


__all__ = ["agents_de_l_equipe", "apres_lancement", "expirer", "garde_lancement",
           "garde_ouverture", "mes_dispositions", "mettre_a_disposition", "modifier",
           "retirer", "vers_liaisons"]
