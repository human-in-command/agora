"""Who delivers a session, and the sorting of what the connector asks for.
Pure: no database, no network.

A session is served by its machine's connector once it has claimed it
(`sessions.livreur = connecteur`, design v2 §14: never two delivery processes;
NULL, the column's default, means "not claimed yet"). This module says, for
each session a connector asks to serve or to acknowledge, whether it is taken
or refused, and why:

- `inconnue`: no session of this number, or one of another machine than the
  token's (nothing can be enumerated);
- `terminee`: the session is closed (the successor of a relaunch is named);
- `non_revendiquee` (stream only): the connector has not claimed it;
- `curseur_invalide`: the given cursor is not an inbox cursor.

An acknowledgement does not require the connector to still serve the session:
what it delivered is delivered, and a cursor never goes backwards.
"""

from __future__ import annotations

import re
from dataclasses import dataclass
from typing import Mapping, Optional

CONNECTOR = "connecteur"
PULSE_STATES = ("vivant_inactif", "vivant_occupe")

# `kind` of an inbox item: a message (of the thread, of which a request is a
# special case: `domain.message.est_demande`), or a breadcrumb entry.
# `db/delivery.inbox_page` merges them by date; `routes/inbox.py` and
# `services/connector_delivery.py` read this mark to choose the shape to return.
KIND_MESSAGE, KIND_BREADCRUMB = "message", "ariane"

# The inbox cursor (§2.4 of the design): the pair (message, breadcrumb), each
# ordered by its increasing identifier. Its external form, opaque to the client,
# is "<msg>.<ariane>" (pure, no access to `db` here).
_CURSOR = re.compile(r"^(\d{1,18})\.(\d{1,18})$")


def encode_cursor(msg: int, bc: int) -> str:
    return f"{msg}.{bc}"


def decode_cursor(raw: str) -> Optional[tuple[int, int]]:
    """"<msg>.<ariane>" -> (msg, ariane); None if the shape is unknown."""
    m = _CURSOR.match((raw or "").strip())
    return (int(m.group(1)), int(m.group(2))) if m else None


@dataclass(frozen=True)
class Claim:
    """A session the stream serves: its starting cursor (the connector's,
    otherwise the one acknowledged at Agora), whether it is "listening" (the
    stream then counts as wait and pulse), the state of its pulse."""
    session_id: int
    agent_id: int
    started_at: str
    departure: tuple
    ecoute: bool
    etat: str
    # Its delivery is blocked (as stated on this call, otherwise what Agora keeps):
    # what is served to it is not received.
    blocked_row: bool = False


def blockage_reported(demande: Mapping, ligne: Mapping) -> Optional[str]:
    """What this call changes in the session's blocked state (`demande` from the
    connector, `ligne` in the database): the reason to set, "" to lift, None to
    write nothing (field absent: older connectors; or unchanged: the stream
    repeats it on every call)."""
    said = demande.get("bloque")
    if said is None:
        return None
    raison = str(said).strip()[:200]
    return None if raison == (ligne.get("livraison_bloquee") or "") else raison


def refusal(code: str, raison: str, session_id, **extra) -> dict:
    return {"session_id": session_id, "pris": False, "code": code, "raison": raison, **extra}


def common_refusal(row: Optional[Mapping], machine_id: int, session_id) -> Optional[dict]:
    if row is None:
        return refusal("inconnue", "session inconnue d'Agora", session_id)
    if row["machine_id"] != machine_id:
        # Word for word the same as a session that does not exist.
        return refusal("inconnue", "session inconnue d'Agora", session_id)
    if row.get("ended_at") is not None:
        return refusal("terminee", f"session terminée ({row.get('end_reason') or '?'})",
                     session_id)
    return None


def sort_stream(requested: list, lignes: Mapping[int, Mapping], machine_id: int,
               decode) -> tuple:
    """`demandees`: `[{session_id, apres, ecoute, etat}]` (each session once:
    the last mention wins); `lignes`: the sessions in the database;
    `decoder(curseur)` -> (msg, ariane) or None. Returns (taken, refused)."""
    by_id: dict = {}
    for d in requested:
        by_id[int(d["session_id"])] = d
    claims, refused_ones = [], []
    for sid, d in by_id.items():
        row = lignes.get(sid)
        r = common_refusal(row, machine_id, sid)
        # `livreur` NULL: not claimed yet.
        if r is None and row.get("livreur") != CONNECTOR:
            r = refusal("non_revendiquee",
                      "la session n'est pas revendiquée par le connecteur "
                      "(POST /v2/poste/sessions/{id}/livreur) : il ne la sert pas", sid)
        if r is None and d.get("apres") is not None:
            departure = decode(str(d["apres"]))
            if departure is None:
                r = refusal("curseur_invalide", f"curseur de boîte inconnu ({d['apres']!r})", sid)
        else:
            departure = None
        if r is not None:
            refused_ones.append(r)
            continue
        if departure is None:
            departure = (row["inbox_msg_cursor"], row["inbox_bc_cursor"])
        etat = d.get("etat") if d.get("etat") in PULSE_STATES else "vivant_inactif"
        bloque = d.get("bloque")
        if bloque is None:
            bloque = row.get("livraison_bloquee")
        claims.append(Claim(sid, row["agent_id"], row["started_at"], departure,
                            bool(d.get("ecoute", True)), etat, bool(str(bloque or "").strip())))
    return claims, refused_ones


def sort_acks(acks: list, lignes: Mapping[int, Mapping], machine_id: int,
                  decode, max_ids: tuple) -> tuple:
    """`accuses`: `[{session_id, jusqua}]` (each session once: the largest
    cursor wins, it covers the others). Returns (to_set, refused); `to_set`:
    `[(session_id, agent_id, (msg, ariane), wake_mode)]`."""
    by_id: dict = {}
    for a in acks:
        sid = int(a["session_id"])
        c = decode(str(a.get("jusqua") or ""))
        if c is None:
            by_id[sid] = ("invalide", a.get("jusqua"))
            continue
        before_value = by_id.get(sid)
        if before_value is None or before_value[0] == "invalide" or c > before_value[1]:
            by_id[sid] = ("ok", c)
    to_set, refused_ones = [], []
    for sid, (what_value, c) in by_id.items():
        row = lignes.get(sid)
        r = common_refusal(row, machine_id, sid)
        if r is None and what_value == "invalide":
            r = refusal("curseur_invalide", f"curseur de boîte inconnu ({c!r})", sid)
        if r is None and (c[0] > max_ids[0] or c[1] > max_ids[1]):
            r = refusal("curseur_futur", "le curseur dépasse ce qui existe : on n'accuse pas "
                                       "ce qui n'a pas été livré", sid)
        if r is not None:
            refused_ones.append(r)
            continue
        to_set.append((sid, row["agent_id"], c, row["wake_mode"]))
    return to_set, refused_ones
