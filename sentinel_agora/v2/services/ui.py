"""Reads (and one thin write, the login refusal) specific to `routes/ui.py`: the
static page and the sign-in gate stay in the route (no db), this module carries
the rest (`requests`, `ariane`, `recents`, `pour-toi`) which composed several
tables by hand in the route.

Names kept from `routes/ui.py` (`_handle`, `EXTRAIT_MAX`…): only moved.
"""

from __future__ import annotations

from datetime import timedelta
from typing import Optional

from .. import clock
from ..db import delivery, pins as edb, identities, machines
from ..db import messages as mdb
from ..db import revision
from ..db import threads as tdb
from ..db.delivery.views import sender_seen
from ..db.threads import thread_scope as pdb
from ..domain import events as evt
from ..domain.thread_rules import without_machine
from ..domain.ownership import owns
from ..views import message_view
from . import requests
from . import last_message
from . import invitations as invitations_svc
from . import deck_reading as reading_svc
from . import metrics as smesures
from . import permission_wait as permission_svc
from . import tool_connection as tool_connection_svc
from . import permission_request as request_svc
from . import repositories as repositories_svc
from . import wakeups as wakeups_svc

EXCERPT_MAX = 200  # characters of a thread extract


# -- login (refusal)
# -----------------------------------------------------------------------


async def record_login_refusal(db, ip: Optional[str], now) -> None:
    await machines.note_refusal(db, "code_interface_faux", "interface", ip, now)


# -- GET /v2/ui/recents
# -------------------------------------------------------------------


RESUME_MAX_S = 60  # the longest resume window a client may ask for


def bounds_resume(now, seconds_count: int):
    """The bounds of a resume over the last `secondes` seconds (bounded to
    1..`REPRISE_MAX_S`): `(since for messages, since for deliveries)`.
    `livraisons_depuis` removes its margin: it is added back so that the
    effective bound is exactly now - seconds. Pure.
    """
    n = max(1, min(int(seconds_count), RESUME_MAX_S))
    return (clock.format_dt(now - timedelta(seconds=n)),
            now - timedelta(seconds=n) + timedelta(seconds=mdb.DELIVERIES_MARGIN_S))


async def recents(db, after: Optional[int], thread_set, depuis: Optional[str] = None):
    """The messages of the threads `fils` only (the Network threads)."""
    return await mdb.recents(db, after, thread_set, depuis=depuis)


async def deliveries(db, depuis):
    """The thread-to-session deliveries since `depuis`."""
    return await mdb.deliveries_since(db, depuis)


# -- GET /v2/ui/pour-toi
# -------------------------------------------------------------------


def question_view(q: dict, proprietaire: Optional[int], reader: Optional[int]) -> dict:
    """A "For You" question whose author is someone else's names them without
    their machine or repository (their session, code and role, stays, like
    someone else's recipient). Pure.
    """
    if owns(reader, proprietaire):
        return q
    return {**q, "author_handle": without_machine(q["author_handle"]), "author_repo": None}


def author_excerpt(e: dict, proprietaire: Optional[int], reader: Optional[int]) -> str:
    """The author of a thread extract, `name@machine` for one's own, the name
    alone for someone else's (`vues.emetteur_vu`). Pure.
    """
    return sender_seen(e["author_name"], e["author_machine"], proprietaire, reader,
                       e.get("author_type"))


def excerpt_view(e: dict, proprietaire: Optional[int], reader: Optional[int],
                session: dict) -> dict:
    """A "For You" thread extract. `event` and `event_data` (a departure appears
    there, named by the departing one: `qui` gives the code and role of their
    session), and `auteur_repo`, the author's repository for one's own only.
    `session`: `sessions_auteures` of the row. Pure.
    """
    data = evt.lire(e.get("event_data"))
    qui = (data or {}).get("qui") if e.get("event") == "depart" else None
    if qui:
        session = {"auteur_session_code": qui.get("code"),
                   "auteur_session_role": qui.get("role"),
                   "auteur_type": e.get("author_type"), **session}
    return {
        "auteur": author_excerpt(e, proprietaire, reader),
        # The author session, for the unique name (role otherwise code); the
        # type, for a human.
        **session,
        "auteur_repo": e.get("author_repo") if owns(reader, proprietaire) else None,
        "extrait": (e["summary"] or e["content"] or "").strip()[:EXCERPT_MAX],
        # The absolute timestamp, the age is computed on the client (`age_min`
        # moved every minute, the poll's 304 was dead).
        "created_at": e["created_at"],
        "event": e.get("event"),
        "event_data": data,
    }


async def pour_toi(db, config, now, *, user_id: Optional[int],
                   human_ids: list[int]) -> dict:
    """What awaits the signed-in user, in three light pieces: `questions`, `fils`,
    `badge`, plus `compactages` and `sessions_contexte`. The questions to their
    human rows (`humains`) and the threads where they participate, among the
    threads they see (`user_id`, `domain/thread_scope.voit`). `compactages` and
    `sessions_contexte`, those of their sessions.
    """
    # The two costly parts (the visible threads: 3,000 threads and their
    # participants; the documents: their blocks) only show content: replayed
    # when it changes, not on every moving gauge.
    visible = set(await pdb.visible_threads(db, user_id))
    rows = [r for r in await mdb.open_for_humans(db, human_ids) if r["thread_id"] in visible]
    thread_rows = [t for t in await tdb.threads_of_humans(db, human_ids) if t.id in visible]
    extracts = await mdb.threads_extracts(db, [t.id for t in thread_rows])
    session_x = await mdb.author_sessions(
        db, [e["id"] for es in extracts.values() for e in es])
    # Someone else's authors without their machine: by owner, one grouped read.
    membres = await pdb.membres(db, {r["author_agent"] for r in rows} | {
        e["author_agent"] for es in extracts.values() for e in es})
    owner_row = {to: m.proprietaire for to, m in membres.items()}
    author_of = {r["id"]: r["author_agent"] for r in rows}
    questions = [question_view(q, owner_row.get(author_of[q["request_id"]]), user_id)
                 for q in requests.questions_items(rows, now,
                                                   config.interface.late_after_min)]
    marked = await edb.de(db, user_id)
    # Same contract as the thread list.
    latest = await last_message.of_threads(db, thread_rows)
    # The next active wake-up of each thread, as a read: the "For You" card
    # only shows its badge.
    prochains = await wakeups_svc.prochains(db, [t.id for t in thread_rows])
    thread_items = [{
        "thread_id": t.id, "subject": t.subject, "state": t.state,
        # The mark (`{kind, note, depuis}` or null); `epingle` stays for
        # earlier readers.
        "marque": marked.get(t.id),
        "epingle": (marked.get(t.id) or {}).get("kind") == "epingle",
        "last_activity_at": t.last_activity_at,
        # The goal on each thread (no more current step, the `thread_steps`
        # table is no longer read).
        "goal": t.goal,
        # The active wake-up with the next deadline ({a, texte}) or None: the
        # card badge.
        "prochain_reveil": prochains.get(t.id),
        "last_message_id": t.last_message_id,
        **latest[t.id],
        "extraits": [excerpt_view(e, owner_row.get(e["author_agent"]), user_id,
                                 session_x.get(e["id"], {}))
                     for e in extracts.get(t.id, [])],
    } for t in thread_rows]
    # The compaction requests that await them, and the context gauge of the
    # sessions that measure it.
    sessions = await smesures.pour_toi(db, user_id=user_id)
    # The sessions blocked on a permission since the threshold.
    permissions = await permission_svc.pour_toi(db, user_id=user_id)
    # A request to answer from here (Allow / Refuse) comes first, and replaces
    # the alert card of the same session.
    to_answer = await request_svc.pour_toi(db, user_id=user_id,
                                            enabled=config.actions.reponse_permission)
    with_request = {d["session_id"] for d in to_answer}
    permissions = to_answer + [p for p in permissions if p["session_id"] not in with_request]
    inputs = [join_request_view(r, user_id, now)
               for r in await invitations_svc.requests_for_human(db, human_ids, now)
               if r["thread_id"] in visible]
    # The aborted handoffs of their sessions, not yet read.
    from . import handoffs as handoff_svc
    relais = await handoff_svc.pour_toi(db, user_id, config)
    # The documents modified since their visit, outside `badge`. The review
    # decks not yet decided, counted in `badge`: a decision that waits, even
    # without a question next to it. Audit: both from a single read of the
    # documents.
    seen = sorted(visible)
    docs, assemblages = await revision.garder(
        db, ("pt-documents", user_id, tuple(human_ids), tuple(seen)),
        lambda: reading_svc.for_you_and_to_settle(db, user_id, set(human_ids), now, seen))
    # A tool disconnected on one of their machines: one card per outage,
    # removed on its own upon return.
    disconnections = await tool_connection_svc.pour_toi(db, user_id=user_id)
    # Project sheet review alerts (human version edited by an agent, conflicting
    # edits within 48h, or disputes unanswered for 7+ days).
    project_alerts = await repositories_svc.pour_toi(db, user_id=user_id, now_dt=now)
    return {"questions": questions, "fils": thread_items,
            "documents": docs, "assemblages": assemblages,
            "compactages": sessions["compactages"],
            "sessions_contexte": sessions["sessions_contexte"],
            # The entry requests into their threads (they are the creator); to
            # invite: POST /v2/ui/threads/<id>/participants with `ref`.
            "demandes_entree": inputs,
            # "Seen": POST /v2/ui/relais/<id>/vu.
            "relais_abandonnes": relais,
            # "Seen": POST /v2/ui/actions/<id>/cloture `annulee`. `type:
            # permission_demande`: Allow / Refuse: POST
            # /v2/ui/permissions/<id>/reponse.
            "permissions": permissions,
            # Without an action here (the Reconnect button will come); the card
            # leaves on its own when the tool is reconnected.
            "deconnexions": disconnections,
            "project_alerts": project_alerts,
            "badge": len(questions) + len(sessions["compactages"]) + len(inputs) + len(relais)
            + len(assemblages) + len(permissions) + len(disconnections) + len(project_alerts)}


def join_request_view(r: dict, reader: Optional[int], now) -> dict:
    """An entry request in "For You". `qui`: `name@machine` for their own agents,
    the name alone for someone else's; `ref`: the session by its address,
    `qui#code` (a bare `#code` does not resolve), what the invitation replays.
    Pure.
    """
    own_one = owns(reader, r["proprietaire"])
    qui = f"{r['name']}@{r['machine']}" if own_one else r["name"]
    return {"id": r["id"], "thread_id": r["thread_id"], "thread_subject": r["thread_subject"],
            "qui": qui, "agent": r["name"], "session_code": r["session_code"], "session_role": r["session_role"],
            # The session's repository, for one's own only.
            "depot": r.get("repo") if own_one else None,
            "ref": f"{qui}#{r['session_code']}", "motif": r["motif"],
            # The absolute timestamp is enough: `age_min` moved every minute,
            # the poll's 304 was dead.
            "demande_le": clock.format_dt(r["created_at"])}
