"""A session's welcome sheet: reads and acknowledgement writes (§2.4 and §3.6 of
the design; kept out of `routes/welcome.py`, which only keeps the
authentication dependency, the reading of query parameters and the rendering).

It holds, in the order they appear on the sheet (names kept from
`routes/welcome.py`: only moved):
- `_naissance`: where the session comes from: spawned, handoff, resumed, or
  opened by hand;
- `vue_threads`: the orientation view of the threads (fresh ones, other open
  ones, unread to catch up on);
- `_requests`: the requests addressed to the agent, marked as received;
- `_ariane`: the delivery entries not yet received;
- `_perimes`: the files of the old Agora that the session reads (skills of its
  tool, guides of its repository), declared by the connector;
- `_ecarts`: what the session's tool tells it differently from Agora, declared
  by the connector (texts of its adapter);
- `construire`: assembles all this (plus identity, invitations, rules,
  commands, access) into the dict that `presentation/fiche.py` renders as text:
  the same dict that `?format=json` exposes.

The state and lateness rules of requests (`state_of`) are in
`services/requests.py`; `routes/welcome.py` imports them from there and passes
them as a parameter to `construire`.

This service does not take `SessionAuth` (authentication base, `auth.py`): the
route translates it into an `Acteur`, plus the session itself (`Session`,
already typed) for the fields the Acteur does not carry (code, role,
adapter...).
"""

from datetime import datetime
from typing import Optional

from .. import clock
from .. import selfdoc
from ..actor import Actor
from ..db import actions as adb
from ..db import capabilities as cdb
from ..db import delivery, identities
from ..db.delivery.views import sender_seen
from ..db import messages as mdb
from ..db import system as sysdb
from ..db import welcome as wdb
from ..db import threads as tdb
from ..db.threads import thread_scope as pdb
from ..domain import conduct, thread_rules, freshness
from ..domain import gaps as of_value
from ..domain import launch as dl
from ..domain import stale as dp
from ..domain import pulse
from ..domain.session import Session
from ..views import session_name_of
from . import session_conduct
from .requests import state_of
from . import invitations as invitations_svc
from . import repositories as repositories_svc

SHOWN = 8          # items shown per section; the rest as a number
# Requests and delivery entries are shown, hence marked as received: the bound
# lives here, never in the rendering (an entry marked and hidden would be
# lost). Three: a delivery line goes up to 200 characters; the rest as a
# number, with its command, and not marked as received.
SHOWN_MARKS = 3
SCAN = 200         # open threads examined to find the fresh ones (sorted by activity)


async def _birth(db, row: Session) -> dict:
    """Where the session comes from, which the sheet says right after the identity
    line (`genre`):
    - `lancee`: a spawn action is attached to it: who spawned it
      (`signataire`), the origin thread (`fil`: number, subject, and whether it
      is already in it), the action number, the message of its brief
      (`brief_msg`), its model and its source (`modele`, `modele_source`; for
      an older action without a source: the one the model lets us deduce);
    - `releve`: the same, with `parametres.relais`, plus the name of the former
      session (`parametres.ancienne`) and the first of its threads
      (`premier_fil`);
    - `reprise`: `relaunch_of` without an action, the same conversation coming
      back (`db/identities.declare`, a key whose session was closed);
    - `main`: the rest.
    """
    to = await adb.attached_launch(db, row.id, dl.TYPE_LAUNCH)
    if to is not None:
        p = to.parametres or {}
        out = {"genre": "lancee", "action": to.id, "signataire": to.signataire, "fil": None}
        if p.get("brief_msg") is not None:
            # The message where its brief is posted (already in its prompt:
            # `vue_threads` does not count it).
            out["brief_msg"] = p["brief_msg"]
        # The model that was started. An older action has no source: without a
        # model, it was the tool's default (`verifier_lancement` only returns
        # None with `MODELE_OUTIL`); with one, the source stays unknown.
        out["modele"] = p.get("modele")
        out["modele_source"] = p.get("modele_source") or (
            None if p.get("modele") else dl.TOOL_MODEL)
        if p.get("relais") is not None:
            out.update(genre="releve", ancienne=p.get("ancienne"))
            # The first thread received from the former session, or the one
            # where the handoff says it has delivered (the "Finish" line of the
            # sheet).
            if p.get("fils"):
                out["premier_fil"] = p["fils"][0]["id"]
        t = await tdb.get(db, to.fil_origine) if to.fil_origine else None
        if t is not None:
            inside = await tdb.participant(db, t.id, row.agent_id, row.id) is not None
            out["fil"] = {"id": t.id, "subject": t.subject, "participant": inside}
        return out
    if row.relaunch_of and row.relaunch_state == "relance":
        old = await identities.session_mark(db, row.relaunch_of)
        return {"genre": "reprise", "relaunch_of": row.relaunch_of,
                "nom": session_name_of(old.code, old.role) if old else None}
    return {"genre": "main"}


def _brief_received(birth: dict) -> dict[int, int]:
    """The message of the brief of a spawned session, per thread: it has it in its
    prompt, the sheet does not count it as unread. Pure.
    """
    thread, mid = birth.get("fil"), birth.get("brief_msg")
    return {thread["id"]: mid} if thread and mid is not None else {}


async def thread_view(db, caller_actor: Actor, already_received: Optional[dict[int, int]] = None) -> dict:
    """The orientation view of the open threads: the fresh ones first (full
    detail), then the other threads it participates in, compact; at most SHOWN
    threads displayed in all, the rest as a number (`hidden`), pointing to the
    route that lists everything. `unread` adds, one by one and across all
    tiers, the threads with unread messages: the material of the "To read" line
    of the sheet, counted once for the whole view (SCAN bounds the cost: one
    light query per open thread examined). `deja_recus`: per thread, a message
    the session has already received otherwise, left out of the count (the
    brief of its spawn).
    """
    rows = await wdb.open_threads(db, caller_actor.agent_id, SCAN, caller_actor.session_id)
    # Never a thread the agent is not admitted to (scope), even with a
    # participation in the database.
    refused = await pdb.refused_threads(db, caller_actor.agent_id, [t.id for t, _ in rows],
                                     caller_actor.session_id)
    rows = [(t, x) for t, x in rows if t.id not in refused]
    # `conduite.palier_of` (not `routes.threads.palier_of`, which is only an
    # alias while the sheet imports it from there): the rule already lives in
    # the services, nothing to wait for from `routes/threads.py`.
    tiers = [session_conduct.tier_of(t) for t, _ in rows]
    fresh = [r for r, p in zip(rows, tiers) if p == freshness.FRESH]
    others = [r for r, p in zip(rows, tiers) if p != freshness.FRESH]
    # Unread per session for a session participation; at agent level for a
    # historical participation at agent level.
    already_received = already_received or {}
    unread = {t.id: await wdb.unreceived_count(
                  db, caller_actor.agent_id, t.id, extra["reads_from"], extra["my_session"],
                  excluding=already_received.get(t.id))
              for t, extra in rows}
    items = []
    # Someone else's delegate without their machine.
    reader = await delivery.owner_of(db, caller_actor.agent_id)
    shown_fresh = fresh[:SHOWN]
    now_dt = clock.now_dt()
    eb_map = await tdb.goals_state(db, [t.id for t, _ in shown_fresh if t.goal])
    for t, extra in shown_fresh:
        holder = None
        if t.mandate_holder is not None:
            holder = ("you" if tdb.holds(tdb.mandate_identity(t), caller_actor.agent_id,
                                         caller_actor.session_id) else
                      sender_seen(extra["holder_name"], extra["holder_machine"],
                                  extra["holder_owner"], reader))
        eb = eb_map.get(t.id) or {}
        items.append({
            "id": t.id, "subject": t.subject, "type": t.type,
            "last_activity_at": t.last_activity_at,
            "unreceived": unread[t.id],
            "goal": t.goal,
            "goal_stale": thread_rules.goal_is_old(
                t.goal, eb.get("but_le"), eb.get("messages_depuis", 0), now_dt),
            "goal_date": thread_rules.goal_short_date(eb.get("but_le")) if t.goal else None,
            "mandate": ({"holder": holder, "mode": t.mandate_mode} if holder else None),
        })
    compact = [{"id": t.id, "subject": t.subject, "unreceived": unread[t.id]}
               for t, _ in others[:SHOWN - len(items)]]
    hidden = len(fresh) + len(others) - len(items) - len(compact)
    waiting = [{"id": t.id, "subject": t.subject, "unreceived": unread[t.id]}
               for t, _ in rows if unread[t.id] > 0]
    return {"items": items, "total": len(fresh), "others": compact,
            "others_total": len(others), "hidden": hidden, "more": hidden > 0,
            "unread": waiting, "unread_messages": sum(t["unreceived"] for t in waiting),
            "unread_threads": len(waiting)}


async def _requests(db, caller_actor: Actor, mode: str, now: datetime, now_s: str) -> dict:
    agent_id = caller_actor.agent_id
    rows, total = await mdb.my_requests(db, agent_id, True, 0, SHOWN_MARKS,
                                        caller_actor.session_id)
    # Shown here, hence received: the first receipt wins.
    await delivery.mark_requests_received(db, caller_actor.session_id, agent_id,
                                          [m.id for m, _ in rows], mode, now_s)
    stats = await mdb.statuses(db, [m.id for m, _ in rows])
    items = []
    for m, extra in rows:
        mine = next((x for x in stats[m.id] if x["agent_id"] == agent_id
                     and x["session_id"] in (None, caller_actor.session_id)), None)
        state = state_of(mine) if mine else "en_attente"
        items.append({
            "id": m.id, "thread": {"id": m.thread_id, "subject": extra["thread_subject"]},
            "from": m.auteur.handle if m.auteur else "Agora",
            "created_at": m.created_at, "ago": _ago(m.created_at, now),
            "state": state, "eta_minutes": mine["eta_minutes"] if mine else None,
            "received_at": mine["received_at"] if mine else None,
            "received_mode": mine["received_mode"] if mine else None,
        })
    return {"items": items, "total": total, "more": total > len(items)}


def _ago(value: str, now: datetime) -> str:
    s = max(0, int((now - clock.parse(value)).total_seconds()))
    if s < 90:
        return "less than 2 min ago"
    if s < 3600:
        return f"{s // 60} min ago"
    if s < 48 * 3600:
        return f"{s // 3600} h ago"
    return f"{s // 86400} d ago"


async def _breadcrumbs(db, caller_actor: Actor, mode: str, now: str) -> dict:
    rows, total = await wdb.unreceived_breadcrumbs(db, caller_actor.agent_id, SHOWN_MARKS,
                                              caller_actor.session_id)
    if rows:
        ids = [r["id"] for r in rows]
        await delivery.mark_ariane_received(db, caller_actor.agent_id, ids, mode, now,
                                            caller_actor.session_id)
        live = await identities.get_session(db, caller_actor.session_id)
        # Only the delivery cursor advances: the message cursor stays its own.
        await delivery.acknowledge(db, caller_actor.session_id, caller_actor.agent_id,
                                   live.inbox_msg_cursor, max(ids), mode, now)
    items = [{"id": r["id"], "kind": r["kind"], "thread_id": r["thread_id"],
              "line": r["line"], "created_at": r["created_at"]} for r in rows]
    return {"items": items, "total": total, "more": total > len(items)}


async def _installation(db, row: Session) -> tuple[Optional[str], dict]:
    """The session's tool and what its machine's connector has declared for it
    (`installations.capacites`, `{}` without anything).
    """
    outil = dl.tool_of_session(row.capacites, row.agent_type)
    if row.machine_id is None:
        return outil, {}
    return outil, await cdb.installation_capabilities(db, row.machine_id, outil) or {}


def _stale(caps: dict, row: Session) -> list[dict]:
    """The files of the old Agora that the session reads: those the connector
    declared for the installation (machine, tool) of the session (`caps`),
    filtered on its repository (`domain/perimes.pour_session`): its working
    directory, otherwise the declared path of its repository.
    """
    if not caps.get("perimes"):
        return []
    dossier = row.cwd or dp.repository_path(caps.get("depots_detail"), row.repo)
    return dp.for_session(caps["perimes"], dossier)


def _gaps(outil: Optional[str], caps: dict, birth: dict) -> dict:
    """What the session's tool tells it differently from Agora: the gaps the
    connector declared for the installation (machine, tool) of the session,
    `lancee` only for a spawned or handoff session
    (`domain/ecarts.pour_session`). `{outil, items}`.
    """
    return {"outil": outil,
            "items": of_value.for_session(caps.get("ecarts") or [], birth.get("genre"))}


def system_os(systeme) -> Optional[str]:
    """The system (`windows`, `linux`, `darwin`) the session's machine declared,
    None if it did not say.
    """
    os_ = systeme.get("os") if isinstance(systeme, dict) else None
    return os_.strip().lower() if isinstance(os_, str) and os_.strip() else None


async def build(db, config, caller_actor: Actor, row: Session, court: bool, acces: str,
                 base_url: str) -> dict:
    """Assembles the data of the welcome sheet of ITS session: identity, wake-up,
    origin, who is in charge, tool gaps, pending invitations, threads,
    requests, delivery, outdated files, rules, commands, access. `row`: the
    session itself (the route translates its `SessionAuth` into `acteur` plus
    `row`, this service no longer takes the authentication). The texts are
    English, whatever the language of the web interface.
    """
    now_s = clock.now()
    now = clock.parse(now_s)
    window_s = config.pulse.window_s
    # The deduced wake-up (connector declaration, delivering process that
    # beats, otherwise the set mode), read again right now; the effective mode
    # follows (its own if a delivering process listens to it, otherwise
    # `sondage`, polling).
    live = await identities.wakeup_of(db, caller_actor.session_id) or {}
    rv = pulse.wakeup(now, live, window_s)
    mode = pulse.effective_mode(pulse.session_state(now, live, window_s), rv.mode)
    origin = await identities.session_mark(db, row.relaunch_of)
    birth = await _birth(db, row)
    outil, caps = await _installation(db, row)
    data = {
        # The sheet is written in English only (the rules served are those of
        # `rules.en.md`).
        "lang": "en",
        "identity": {**identities.identity_of(row), "session_id": caller_actor.session_id},
        "session": {"id": caller_actor.session_id, "code": row.code, "role": row.role,
                    "wake_mode": rv.mode, "effective_mode": mode, "reveil": rv.vue(),
                    "adapter": row.adapter, "os": system_os(await sysdb.system_of(db, row.machine_id)),
                    "shell": row.shell,
                    "started_at": row.started_at, "relaunch_of": row.relaunch_of,
                    "relaunch_of_code": origin.code if origin else None,
                    "relaunch_state": row.relaunch_state,
                    # The declared availability (None: not stated).
                    "presence": row.presence,
                    "presence_note": row.presence_note,
                    "presence_at": row.presence_at,
                    # The suspended push (None: listening): the sheet says so,
                    # with its command to resume.
                    "push_paused_at": row.push_paused_at},
        # Where the session comes from (spawned, handoff, resumed, by hand).
        "naissance": birth,
        # The invitations taken by this session.
        "invitations": await invitations_svc.accepted_by(db, caller_actor.session_id),
        # The brief of the spawn is in the prompt, not something to read.
        "threads": await thread_view(db, caller_actor, _brief_received(birth)),
        "requests": await _requests(db, caller_actor, mode, now, now_s),
        "ariane": await _breadcrumbs(db, caller_actor, mode, now_s),
        # What must not be believed here: skills and guides of the old Agora
        # that the session reads ([]: nothing, no block).
        "perimes": _stale(caps, row),
        # What the tool says differently from Agora (items []: no block).
        "ecarts": _gaps(outil, caps, birth),
        # Compact "Your repository" summary (None for liaisons, ignored repos, or
        # working folders without a directory entry).
        "repository": await repositories_svc.welcome_repository_for_session(
            db, row, command_access=(acces == "commande")
        ),
        # Open threads this session participates in that are shared with a third
        # party (code gateway, team scope, or another user's participant).
        "shared_external_threads": await repositories_svc.shared_external_threads_for_session(
            db, row
        ),
        # Only the rules marked `[fiche]`, short one included (a few lines: a
        # session resumed after `/clear` or compaction no longer has those from
        # startup).
        "rules": list(conduct.rules_welcome_sheet()),
        # Who is in charge, in order (the `[socle]` bullets), one line after
        # the origin, short one included.
        "socle": list(conduct.base_rules()),
        # For a session that has the `agora` command, the list of the main
        # commands. The `api` sheet no longer embeds the spec, it points to it
        # (`GET /v2/capabilities.md`).
        "commandes": ("" if court or acces != "commande"
                      else selfdoc.main_commands()),
        "court": court,
        "acces": acces,
        # The address as the caller reached it (the hook passes the URL it was
        # given): the "write" command of the sheet can be run as is on its
        # machine.
        "base_url": base_url,
    }
    # The inbox count is taken after the sheet's effects: the delivery listed
    # above has just been acknowledged, the inbox will not deliver it again. So
    # the cursors are read again, with the inbox semantics: this session, not
    # the agent (the first receipt wins, as in `db/delivery.py`).
    live_session = await identities.get_session(db, caller_actor.session_id)
    data["inbox_pending"] = await delivery.pending_count(
        db, caller_actor.agent_id, caller_actor.session_id, row.started_at,
        live_session.inbox_msg_cursor, live_session.inbox_bc_cursor)
    # The count that tells the truth: requests, inbox, unread.
    data["waiting"] = {
        "requests": data["requests"]["total"],
        "inbox": data["inbox_pending"],
        "unread_messages": data["threads"]["unread_messages"],
        "unread_threads": data["threads"]["unread_threads"],
    }
    # The human designated by the "ask a question" example: a human of the
    # owner of the session's machine (the first of their rows), never a
    # hardcoded name; without an owner or a human row, none (`handle` None: the
    # sheet puts a placeholder).
    humans = await identities.owner_humans(db, caller_actor.agent_id)
    h = humans[0] if humans else None
    data["question_humain"] = {
        "handle": identities.handle(h["name"], h["machine"], identities.HUMAN_TYPE)
        if h else None,
        "nom": (h.get("display_name") or h["name"]) if h else None}
    return data
