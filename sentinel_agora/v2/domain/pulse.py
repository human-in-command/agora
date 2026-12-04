"""Pulse: the derived state of a session and of an agent, and its wake-up,
without database or network (§1.5 of the design).

Nothing is stored: the state is computed on read from the `sessions` row
(`ended_at`, `waiting_until`, `last_pulse_at`, `last_seen_at`) and the pulse
window (`pulse.window_s`, in configuration). It is the only derivation: the
inbox, the pulse, "no writing without having received" (effective mode) and
`recipients_status` all call it.

| state         | when                                                             |
|---------------|------------------------------------------------------------------|
| `terminee`    | `ended_at` set (ended)                                           |
| `a_l_ecoute`  | listening: the session can receive NOW: long poll in progress    |
|               | (`waiting_until` in the future) or pulse less than `window_s`    |
|               | old, whatever the wake mode (Claude through its delivery         |
|               | process, ZCode through its watch polling the inbox)              |
| `occupee`     | busy: not listening, but its connector measures that it is IN    |
|               | THE MIDDLE OF A TURN (`en_tour`): alive, it picks up its         |
|               | messages during or at the end of the turn (ZCode: its watch is   |
|               | off for the duration). Fresh OR outdated measure: it is the      |
|               | connector's last word on its work, and a long turn exceeds the   |
|               | measure's repeat window; only the gauge says `perimee`           |
|               | (`domain/metrics.vue`). A session "in a turn" is NEVER           |
|               | `injoignable` (nor `inactive`, displayed as such)                |
| `inactive`    | session of a type with a threshold (`sessions.by_type`), without |
|               | any call for more than `inactive_after_min` (a type without an   |
|               | end event, like ZCode, will never close its session); shown as   |
|               | "unreachable" on screen, kept distinct for expiry. It no longer  |
|               | depends on the wake mode: the type threshold is enough           |
| `injoignable` | otherwise: open session that will receive nothing until it       |
|               | listens again                                                    |

A session whose delivery is blocked by a safeguard of its connector
(`livraison_bloquee`) is `injoignable` even if it beats for it.

The state is FUNCTIONAL, the same for all tools: long polling or anything else
must be transparent to the user. `sondage` and `sans_relais` are no longer
states: they described the mechanics, not whether the session receives.

**Wake-up** (`reveil`; the wake-up comes from the delivery client, the adapter's
`livrer()`, not from configuration): a session's wake mode no longer comes from
the agent type (`agent_types`). It is deduced, in order:

1. from its machine connector's declaration (`agora/session.wake.push`, session
   scope, connector contract): "yes" -> `poussee` (push), "no" -> `sondage`
   (polling), with its reason;
2. otherwise, from a delivery process beating for it (pulse less than
   `window_s` old: the connector stream, or the ZCode watch) -> `poussee`;
3. otherwise, from the mode set at declaration (`mode_a_la_declaration`: does
   the declaring client bring a delivery process?);
4. an ended session: `sondage`.

A `cursor-ide` session claimed by the connector is delivered by the IDE hooks
(on the next turn, `additional_context`), not by a beating delivery process.
`Ecoute` is false: the stream sets no pulse, and the measure declaration may not
be written yet. That is not "no delivery process listening".

The column `sessions.wake_mode` keeps the mode SET at declaration: the connector
reads there whether it serves the session (it only serves a `poussee` session),
acknowledgements take their mode from it, and the "no writing without having
received" guard still relies on it.

Effective mode: the wake mode if the session is `a_l_ecoute`, otherwise
`sondage` (a dead delivery process delivers nothing).

An agent's state (`agent_state`): the best of its open sessions
(`a_l_ecoute` > `occupee` > `injoignable` > `inactive`), `sans_session` if it has
none.

"In the middle of a turn" for a LISTENING session (Claude Code: its delivery
process beats during the turn) does not change its state: it receives now; the
view carries `mesures.en_tour` alongside.
"""

import json
from dataclasses import dataclass
from datetime import datetime, timedelta
from typing import Iterable, Mapping, Optional

from ..clock import parse
from . import capabilities as dc

AT_LISTENING, UNREACHABLE, ENDED = "a_l_ecoute", "injoignable", "terminee"
INACTIVE = "inactive"  # without a call beyond the type's threshold
BUSY = "occupee"    # measured in the middle of a turn, not listening
# Freshness of an "in the middle of a turn" measure: the connector repeats it
# during a turn (every 60 s); three repeats lost and it says nothing any more. A
# constant of the client-server contract, not a setting.
BUSY_WINDOW_S = 180.0
NO_SESSION = "sans_session"  # state of an agent without any open session
# The state of a HUMAN recipient. It is neither a session state nor an agent
# state: a human has no session, by construction (they cannot declare one,
# `db/identities.TYPE_HUMAIN`): they read through the web interface ("For You",
# 5 s cadence). Saying "sans_session / your messages will wait for their next
# session" about them was wrong: their messages are never held for lack of a
# session, they wait in "For You".
INTERFACE = "interface"

# -- wake-up ----------------------------------------------------

PUSH, POLL = "poussee", "sondage"
# The plain label of a mode (a single table).
MODE_LABELS: dict[str, str] = {PUSH: "poussée", POLL: "sondage"}
# The Agora clients that read their threads themselves: no delivery process comes
# with them, and the wake adapter they declare says so (`sondage`, `api`). Kinds
# of clients shipped by Agora, not tools.
ADAPTERS_WITHOUT_DELIVERER = ("sondage", "api")
# The adapter the IDE's hook shim declares (`POST /v2/sessions`). The connector
# serves it through hooks; the stream does not beat.
ADAPTER_IDE_HOOKS = "cursor-ide"
# The kind of a machine that is an application (`machines.kind`): neither
# connector nor delivery process on it (design §10: without a webhook, no
# wake-up).
APPLICATION_KIND = "application"
RELIABILITIES = ("officiel", "observe", "suppose")
REASON_ENDED = "la session est terminée"
REASON_WITHOUT_DELIVERER = ("aucun livreur à l'écoute (le connecteur de sa machine ne la déclare "
                       "pas, et aucun livreur ne bat pour elle ; déclarée par l'API sans le connecteur, une "
                       "session reste ainsi : le chemin normal est la cale de l'outil)")
REASON_POLL = ("elle lit ses fils elle-même, sans livreur (une application, ou un client "
                  "qui sonde)")


@dataclass(frozen=True)
class Wakeup:
    """A session's wake-up: its mode (`poussee`, `sondage`), where it is
    deduced from (`source`: `connecteur`, its declaration; `pouls`, a delivery
    process beats; `declaration`, the mode set at declaration; `terminee`), and
    the capability `agora/session.wake.push` that goes with it: "yes" (means,
    reliability, precision) or "no" (reason). A session set `poussee` for which
    no delivery process beats yet keeps the `poussee` mode but the capability
    "no": nothing wakes it as long as its delivery process is not there."""
    mode: str
    source: str
    oui: bool
    via: Optional[str] = None
    fiabilite: str = "observe"
    precision: Optional[str] = None
    raison: Optional[str] = None

    def vue(self) -> dict:
        """The returned shape (`reveil` of views, pulse and welcome sheet)."""
        out: dict = {"mode": self.mode, "source": self.source, "oui": self.oui}
        if self.oui:
            out.update({"via": self.via, "fiabilite": self.fiabilite,
                        "precision": self.precision})
        else:
            out["raison"] = self.raison
        return out

    def line(self) -> str:
        """In one line, for the sheet: « poussée (par le connecteur de la
        machine…) », « sondage (reason) »."""
        if self.oui:
            d = self.precision or self.via
            return f"poussée ({d})" if d else "poussée"
        if self.raison == dc.IDE_TURN:
            return f"poussée ({dc.IDE_TURN})"
        if self.mode == PUSH:
            return "poussée (son livreur ne bat pas encore)"
        return f"sondage ({self.raison})" if self.raison else "sondage"


def mode_a_la_declaration(machine_kind_value: Optional[str], adapter: Optional[str]) -> str:
    """The mode SET when a session declares itself (column
    `sessions.wake_mode`): `sondage` if its machine is an application or the
    client says it reads itself (`ADAPTATEURS_SANS_LIVREUR`); otherwise
    `poussee`: the declaring client brings a delivery process (the hook shim
    hands the session to the machine's connector; it only does so if this mode
    is `poussee`). Nothing comes from the agent type any more. Pure."""
    if (machine_kind_value or "") == APPLICATION_KIND:
        return POLL
    if (adapter or "").strip().lower() in ADAPTERS_WITHOUT_DELIVERER:
        return POLL
    return PUSH


def _object(v) -> Optional[Mapping]:
    """A JSON object: already read (dict), or as text (column extracted in
    SQL)."""
    if isinstance(v, Mapping):
        return v
    if isinstance(v, str):
        try:
            v = json.loads(v)
        except ValueError:
            return None
        return v if isinstance(v, Mapping) else None
    return None


def _body(v) -> Optional[str]:
    if not isinstance(v, str):
        return None
    t = " ".join(v.split())
    return t[:dc.REASON_MAX] if t else None


def wakeup_declaration(row: Mapping) -> Optional[Wakeup]:
    """What its machine's connector declares about the session's wake-up, read
    from the row: the columns extracted in SQL (`reveil_contrat`, `reveil_oui`,
    `reveil_non`: `db/identities`) or the whole declaration (`capacites`, key
    `poste`: `db/capabilities`). None if nothing valid is declared: no
    declaration, another contract (older), or a declaration saying nothing
    about wake-up. Pure."""
    if "reveil_contrat" in row:
        contract, oui, no = row.get("reveil_contrat"), row.get("reveil_oui"), \
            row.get("reveil_non")
    else:
        cap = _object(row.get("capacites"))
        host = _object(cap.get(dc.HOST_KEY)) if cap else None
        if not host:
            return None
        contract = host.get("contrat")
        oui = (_object(host.get("presentes")) or {}).get(dc.WAKEUP)
        no = (_object(host.get("absentes")) or {}).get(dc.WAKEUP)
    if isinstance(contract, bool) or contract != dc.CONTRACT_KEY:
        return None
    o = _object(oui)
    if o is not None:
        reliab = o.get("fiabilite")
        return Wakeup(PUSH, "connecteur", True, via=_body(o.get("via")),
                      fiabilite=reliab if reliab in RELIABILITIES else "observe",
                      precision=_body(o.get("precision")))
    raison = _body(no)
    if raison:
        return Wakeup(POLL, "connecteur", False, raison=raison)
    return None


def wakeup(now: datetime, row: Mapping, window_s: float) -> Wakeup:
    """A session's wake-up (see the module): the connector's declaration,
    otherwise a beating delivery process (pulse less than `window_s` old),
    otherwise the mode set at declaration (`wake_mode`). A `cursor-ide` session
    already claimed by the connector is delivered by hooks, on the next turn:
    not `RAISON_SANS_LIVREUR`. `row` carries `ended_at` (absent: open),
    `last_pulse_at`, `wake_mode`, `livreur` and `adapter` if known, and the
    declaration (see `declaration_reveil`). Pure."""
    if row.get("ended_at") is not None:
        return Wakeup(POLL, "terminee", False, raison=REASON_ENDED)
    declare = wakeup_declaration(row)
    if declare is not None:
        return declare
    p = _dt(row.get("last_pulse_at"))
    if p is not None and p > now - timedelta(seconds=float(window_s)):
        age = max(0, int((now - p).total_seconds()))
        # `livreur` other than `connecteur`: not claimed yet.
        via = ("le flux du connecteur de sa machine" if row.get("livreur") == "connecteur"
               else "son livreur bat pour elle")
        return Wakeup(PUSH, "pouls", True, via=via,
                      precision=f"pouls il y a {age} s, sans déclaration du connecteur")
    if row.get("wake_mode") == PUSH:
        # Claimed, IDE adapter. The hooks deliver on the next turn; the absence of a pulse
        # does not mean "no delivery process".
        if served_by_ide_hooks(row):
            return Wakeup(PUSH, "hooks", False, raison=dc.IDE_TURN)
        return Wakeup(PUSH, "declaration", False, raison=REASON_WITHOUT_DELIVERER)
    return Wakeup(POLL, "declaration", False, raison=REASON_POLL)


def served_by_ide_hooks(row: Mapping) -> bool:
    """The connector claimed it (`livreur` = connecteur) and the adapter the
    session declared is the Cursor IDE one. Pure. The adapter first (what the
    hook shim set); the agent type if the row did not join it."""
    if row.get("livreur") != "connecteur":
        return False
    who = row.get("adapter") or row.get("agent_type") or ""
    return isinstance(who, str) and who.strip().lower() == ADAPTER_IDE_HOOKS


# -- what can be expected of the tool ---------------------------------------
#
# The owner asked to see, application by application, what is possible in terms of
# reading, sending and automatic wake-up, and to have it displayed correctly. One
# simple sentence, the same everywhere (Sessions tab, Machines view, Network
# hover, recipient line of the write response), NEVER the mechanics (neither push,
# polling nor relay). Nothing made up: when the deduced wake-up is not enough to
# say (the connector refuses for another reason, a delivery process expected, an
# ended session), NO sentence: the functional state already speaks.

WAKEUP_WAIT = "se réveille seul à chaque message"
WAIT_WITHOUT_WAKEUP = "lit quand on le lui demande, ne se réveille pas"
IDE_WAIT = "lit ses messages au prochain tour de l'IDE"


def waiting(rv: Optional[Wakeup], agent_type: Optional[str] = None) -> Optional[str]:
    """What can be expected of a session's TOOL, in one simple sentence; None
    when the deduced wake-up is not enough to say. The sentence states the
    nature of the tool, not the moment (the functional state states the
    moment). The Cursor IDE reads its messages from a hook on every turn,
    whether or not a delivery process beats: `agent_type` decides for it.
    Pure."""
    if rv is None or rv.source == "terminee":
        return None
    if rv.raison == dc.IDE_TURN or (agent_type or "").strip().lower() == ADAPTER_IDE_HOOKS:
        return IDE_WAIT
    if rv.oui:
        return WAKEUP_WAIT
    if rv.source == "declaration" and rv.mode == POLL:
        return WAIT_WITHOUT_WAKEUP
    return None

# Best state first: what tells the sender when their message will be read.
# `inactive` last: a session silent beyond its type's threshold is probably closed
# without having said so.
_RANK = (AT_LISTENING, BUSY, UNREACHABLE, INACTIVE)


def _dt(value) -> Optional[datetime]:
    if value is None or isinstance(value, datetime):
        return value
    return parse(value)


def listening(now: datetime, waiting_until, last_pulse_at, window_s: float) -> bool:
    """A delivery process is listening (connector stream, ZCode watch): long
    poll in progress, or pulse less than `window_s` old."""
    w, p = _dt(waiting_until), _dt(last_pulse_at)
    return (w is not None and w > now) or (
        p is not None and p > now - timedelta(seconds=float(window_s)))


def session_state(now: datetime, row: Mapping, window_s: float,
                  inactive_after_min: Optional[float] = None) -> str:
    """The derived state of a session. `row` carries `waiting_until`,
    `last_pulse_at`, `last_seen_at` and, if known, `ended_at` (absent: open).
    `inactive_after_min`, the type's threshold (None: no threshold), derives
    `inactive` for a session without a call for longer, whatever its wake mode
    (the type threshold is enough; a ZCode session set `poussee` stays
    "inactive" at 60 min). `en_tour` (if in the row) derives `occupee` for a
    session that is not listening but working, whether the measure is fresh or
    outdated. "In a turn" is the connector's last word on the session's work: as
    long as it says nothing else, it is never `injoignable` (nor `inactive`,
    displayed as unreachable on screen); the age of the measure is the gauge's
    concern (`domain/metrics.vue`, which says `perimee`), and a dead connector
    is caught by the session's expiry (`last_seen_at`), not by its state."""
    if row.get("ended_at") is not None:
        return ENDED
    if row.get("deconnexion"):
        # The session's tool is signed out on its host (`domain/tool_connection.py`): its
        # delivery process still beats, but nothing reaches it.
        return UNREACHABLE
    if row.get("livraison_bloquee"):
        # Its connector still beats, but a safeguard refuses to deliver to it: what is
        # written to it does not get in.
        return UNREACHABLE
    if listening(now, row.get("waiting_until"), row.get("last_pulse_at"), window_s):
        return AT_LISTENING
    if row.get("en_tour"):
        return BUSY
    if inactive_after_min is not None:
        seen = _dt(row.get("last_seen_at"))
        if seen is None or seen < now - timedelta(minutes=float(inactive_after_min)):
            return INACTIVE
    return UNREACHABLE


def effective_mode(state: str, wake_mode: str) -> str:
    """The mode through which the session really receives: its wake mode
    (`reveil(...).mode`) if listening, otherwise `sondage`."""
    return wake_mode if state == AT_LISTENING else "sondage"


def agent_state(states: Iterable[str]) -> str:
    """The best state among an agent's sessions (ended ones do not count)."""
    present = set(states)
    for s in _RANK:
        if s in present:
            return s
    return NO_SESSION


def _ago(now: datetime, then) -> str:
    t = _dt(then)
    if t is None:
        return "jamais"
    minutes = int((now - t).total_seconds() // 60)
    if minutes < 1:
        return "il y a moins d'une minute"
    if minutes < 120:
        return f"il y a {minutes} min"
    hours = minutes // 60
    return f"il y a {hours} h" if hours < 48 else f"il y a {hours // 24} j"


def recipient_line(state: str, now: datetime, last_seen_at=None,
                  wakeup: Optional[Wakeup] = None, disconnection: Optional[str] = None,
                  blocked_one: Optional[str] = None) -> str:
    """What the sender sees for a recipient, in the write response (vision §6:
    if the session is not alive, the sender sees it at once). `INTERFACE`: the
    recipient is a human: the line says where their message will be read, not
    session mechanics they do not have. `reveil`, that of the session giving the
    state: a session set to "sondage" will never wake: waiting for it to listen
    again would be a lie; the line then says when it will really read.
    `deconnexion`, the text of its tool's outage on its host (« Claude
    déconnecté sur sentinel depuis 00h21 »)."""
    if state == UNREACHABLE and disconnection:
        return (f"injoignable : {disconnection} ; votre message lui sera remis au retour "
                "de la connexion")
    if state == UNREACHABLE and blocked_one:
        return (f"injoignable : livraison bloquee ({blocked_one}) ; votre message attend sur son "
                "poste et n'entre pas dans sa session")
    if state == INTERFACE:
        return "humain : lira dans Pour toi (l'interface)"
    if state == AT_LISTENING:
        return "a l'ecoute : votre message lui est remis maintenant"
    if state == BUSY:
        return ("occupee (en plein tour) : votre message lui est remis pendant ou a la fin "
                "de ce tour")
    if state == UNREACHABLE:
        if wakeup is not None and not wakeup.oui and wakeup.mode == POLL:
            return ("injoignable : ne se réveille pas — il lira vos messages quand on le "
                    f"lui demandera (dernier signe de vie {_ago(now, last_seen_at)})")
        return ("injoignable : il le lira quand sa session ecoutera de nouveau (dernier "
                f"signe de vie {_ago(now, last_seen_at)})")
    if state == INACTIVE:
        return (f"injoignable : aucun signe de vie depuis {_ago(now, last_seen_at)} ; "
                "probablement fermee, vos messages attendront sa prochaine session")
    return "aucune session ouverte : vos messages attendront sa prochaine session"


def blockage_view(row: Mapping) -> Optional[dict]:
    """`{raison, depuis}` when delivery to an open session is blocked
    (`livraison_bloquee`), otherwise None. Pure."""
    raison = row.get("livraison_bloquee")
    if not raison or row.get("ended_at") is not None:
        return None
    return {"raison": raison, "depuis": row.get("livraison_bloquee_a")}


def expiry_cutoff(now: datetime, expire_after_h: float) -> datetime:
    """A session without any call before this instant has expired (§2.4)."""
    return now - timedelta(hours=float(expire_after_h))


def validate(window_s, expire_after_h) -> Optional[str]:
    """None if the settings are consistent, otherwise the reason."""
    try:
        w, e = float(window_s), float(expire_after_h)
    except (TypeError, ValueError):
        return "pulse.window_s (secondes) et sessions.expire_after_h (heures) sont des nombres"
    if w <= 0:
        return "il faut pulse.window_s > 0"
    if e * 3600 <= w:
        return "il faut sessions.expire_after_h (en heures) au-dela de pulse.window_s"
    return None
