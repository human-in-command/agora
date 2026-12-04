"""A tool signed out on a host (Claude first). Pure.

The motivating case: overnight, Claude's daemon stopped renewing its token for
3 h 35; Agora showed the sessions as "listening" and nobody saw it.

On every heartbeat (`PUT /v2/poste/connexions`) the connector reports the
sign-in state of each tool of the host: `connecte`, `deconnecte` (since when,
why, how many messages are held on the host), `inconnu`. The contract is the
same for all tools; no token, no address.

The rule:
- **One card per outage**: an `outil_deconnecte` action (table `actions`,
  `cible_installation`: the tool on this host; no migration), opened on the
  first `deconnecte`, shown in "For You" to the owner of the host. It is never
  duplicated: an already open one takes the new values (reason, held messages);
  one closed for the same outage (same `depuis`) is reopened rather than
  creating another.
- **Closes by itself** on the first `connecte`. `inconnu` changes nothing.
- **While it is open**, the sessions of that tool on that host are
  `injoignable` (unreachable) in the pulse and in the write response, with the
  reason (`domain/pulse.session_state`, `recipient_line`): their delivery
  process still beats, but nothing reaches them.
"""

from __future__ import annotations

from datetime import datetime, timedelta
from typing import Any, Mapping, Optional

from ..clock import PARIS, parse
from . import tools as do

TYPE = "outil_deconnecte"
CONNECTED, DISCONNECTED, UNKNOWN = "connecte", "deconnecte", "inconnu"
STATES = (CONNECTED, DISCONNECTED, UNKNOWN)


# The fields of an outage that the card keeps (action parameters).
# `reconnexion`: the connector can sign the tool back in from the card
# (Reconnect button, `domain/reconnect.py`); absent from an older connector:
# the card only keeps its instructions.
FIELDS = ("depuis", "raison", "source", "en_attente", "expire_le", "reconnexion")


def tool_name(outil: Optional[str]) -> str:
    """The tool in a sentence ("Claude Code est deconnecte"): its single name,
    that of its sheet."""
    return do.name_value(outil) or "l'outil"


def decide(etat: str, opened: Optional[Mapping[str, Any]],
            closed_same_cut: Optional[int], item: Mapping[str, Any]) -> tuple[str, Optional[int]]:
    """What a state reported by the host does: `(action, id)`, action among
    `creer` (create), `rouvrir` (reopen; id of the closed card of the same
    outage), `completer` (update; id of the open card with a changed value),
    `fermer` (close; id of the open card), `rien` (nothing). `ouverte`:
    `{id, parametres}` of the installation's open card, or None."""
    if etat == CONNECTED:
        return ("fermer", opened["id"]) if opened else ("rien", None)
    if etat != DISCONNECTED:
        return "rien", None
    if opened is None:
        return ("rouvrir", closed_same_cut) if closed_same_cut else ("creer", None)
    avant = opened.get("parametres") or {}
    if any(item.get(k) is not None and item.get(k) != avant.get(k) for k in FIELDS if k != "depuis"):
        return "completer", opened["id"]
    return "rien", None


def parametres(outil: str, item: Mapping[str, Any], avant: Optional[Mapping] = None) -> dict:
    """The card parameters: the previous ones, completed by the reported state.
    The `depuis` of an outage never moves later (the first observation holds);
    it only moves earlier."""
    p = {**(avant or {}), "outil": outil}
    for k in FIELDS:
        v = item.get(k)
        if v is None:
            continue
        if k == "depuis" and p.get("depuis"):
            try:
                if parse(v) >= parse(p["depuis"]):
                    continue
            except ValueError:
                continue
        p[k] = v
    return p


def hour_text(depuis: Optional[str], now: datetime) -> Optional[str]:
    """« 00h21 » (Paris time), « le 12/11 à 00h21 » beyond 20 h."""
    if not depuis:
        return None
    try:
        t = parse(depuis)
    except ValueError:
        return None
    local = t.astimezone(PARIS)
    hm = f"{local.hour:02d}h{local.minute:02d}"
    if now - t > timedelta(hours=20):
        return f"le {local.day:02d}/{local.month:02d} à {hm}"
    return hm


def text_value(outil: Optional[str], machine: Optional[str], depuis: Optional[str],
          now: datetime) -> str:
    """« Claude déconnecté sur sentinel depuis 00h21 »."""
    t = f"{tool_name(outil)} déconnecté sur {machine or 'son poste'}"
    h = hour_text(depuis, now)
    return f"{t} depuis {h}" if h else t


def card_sentence(outil: Optional[str], machine: Optional[str], depuis: Optional[str],
                 pending: Optional[int], now: datetime) -> str:
    """The sentence of the card: « Claude Code est déconnecté sur sentinel
    depuis 00h21 ; 2 messages attendent »."""
    t = f"{tool_name(outil)} est déconnecté sur {machine or 'son poste'}"
    h = hour_text(depuis, now)
    if h:
        t += f" depuis {h}"
    if isinstance(pending, int) and pending > 0:
        t += " ; 1 message attend" if pending == 1 else f" ; {pending} messages attendent"
    return t


def instruction(outil: Optional[str], machine: Optional[str]) -> str:
    """The manual action on the host (without a Reconnect button: an older
    connector, or a tool not supported yet): `reconnexion.consigne` of its
    sheet."""
    operation = (do.welcome_sheet(outil).get("reconnexion") or {}).get("consigne")
    if operation:
        return f"Sur {machine or 'le poste'} : {operation}"
    return f"Reconnecte {tool_name(outil)} sur {machine or 'le poste'}."
