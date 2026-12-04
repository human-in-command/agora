"""The shape of an inbox item (§2.4 of the design): a message or an Ariane entry, as the
machine stream serves them (`routes/stream.py`, `POST /v2/poste/attendre`) and as the Ariane
inbox returns them (`routes/ariane.py`).

Delivery goes only through the stream of the machine's connector: the inbox page
(`db/delivery.inbox_page`), the acknowledgements (`db/delivery.acknowledge`) and the pulse
(`db/delivery.pulse`).
"""

from typing import Optional

from ..domain.connector_delivery import KIND_MESSAGE
from ..domain.sharing import identity_view
from ..db.delivery.views import for_seen
from ..views import identity_prefixed, for_me


def _author(r: dict, prefix: str, session_id: Optional[int]) -> Optional[dict]:
    """Extraction from prefixed columns is the single factory `vues.identity_prefixed` (a
    message's author, the "from" of an Ariane entry). Someone else's author
    (`<prefix>_externe`, set by `db/delivery/views.auteur_vu`) reads by their name, without
    handle, machine or repository.
    """
    a = identity_prefixed(r, prefix, session_id)
    return identity_view(a, set()) if r.get(f"{prefix}_externe") else a


def item_view(item: dict, viewed: Optional[dict[int, dict]] = None,
               for_whoms: Optional[dict[int, dict]] = None,
               me: Optional[tuple[int, Optional[int]]] = None,
               reader: Optional[int] = None) -> dict:
    """`regards`: the link to the looked-at document of each message of the page that carries one
    (`mdb.regards_of`); `pours`: the identity of the designated agent ("pour") of each message
    that carries one (`mdb.pour_of`). The inbox query selects its own columns, both meet here.
    `me`: `(agent_id, session_id)` of the session reading its inbox; `pour.for_me` says whether
    the message is addressed to it (its session, or its whole agent), so the deliverer can say
    "for you" or "for X". `lecteur`: the owner of that session. No more mute shells (`muted`):
    muting is removed, here as in the connector.
    """
    r = item["row"]
    if item["kind"] == KIND_MESSAGE:
        message = {
            "id": r["id"],
            "thread": {"id": r["thread_id"], "subject": r["thread_subject"],
                       "type": r["thread_type"]},
            "author": _author(r, "author", r["author_session"]),
            "kind": r["kind"], "content": r["content"], "summary": r["summary"],
            "reply_to": r["reply_to"], "created_at": r["created_at"],
            "request": r["request"], "evidence_count": r["evidence_count"],
        }
        if r.get("external") is not None:  # additive, absent otherwise
            message["external"] = r["external"]
        rg = (viewed or {}).get(r["id"])
        if rg is not None:  # the technical link, not a guess
            message["regarde_doc"] = rg["regard_doc"]
            message["regarde_doc_titre"] = rg["regard_doc_titre"]
        pr = (for_whoms or {}).get(r["id"])
        if pr is not None:  # for whom the message is, when that is set
            # Someone else's designated agent, without their machine or repository (`lecteur`: the owner
            # of the session).
            message["pour"] = for_seen(pr, reader)
            if me is not None:  # for the reading session, or not
                message["pour"]["for_me"] = for_me(pr["pour_agent"], pr.get("pour_session"),
                                                     me[0], me[1])
        return {"cursor": item["cursor"], "kind": "message", "message": message}
    ariane = {
        "id": r["id"], "thread": {"id": r["thread_id"], "subject": r["thread_subject"]},
        "kind": r["kind"], "line": r["line"], "from": _author(r, "from", None),
        "created_at": r["created_at"],
    }
    if r.get("external") is not None:  # additive, like a message
        ariane["external"] = r["external"]
    return {"cursor": item["cursor"], "kind": "ariane", "ariane": ariane}
