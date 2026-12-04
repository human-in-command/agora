"""What a session's tool tells it differently from Agora.

A tool's general instructions sometimes contradict Agora: Claude Code's
"Background Session" prompt (worktree, commit, push, report), the envelope
that says to act on a message and answer it with SendMessage, cursor-agent's
`AskQuestion` that nobody reads. The tool adapter, in the connector, declares
them with its installation (`ecarts` of `PUT /v2/poste/installations`):
`{consigne, lecture, quand}`. The texts live there, next to the code that knows
the tool, none here. The server keeps them in the `capacites` JSON of the
installation, like `perimes` and `modeles` (no column, no migration). Pure."""

from collections.abc import Mapping
from typing import Iterable, Optional

GAPS_MAX = 10        # per installation
FIELD_MAX = 300        # consigne (instruction), lecture (how to read it)
ALWAYS, LAUNCHED = "toujours", "lancee"
WHEN = (ALWAYS, LAUNCHED)
# The births (`services/accueil._naissance`) where a `lancee` (spawned)
# discrepancy applies: a session spawned by Agora, or a successor (also spawned).
LAUNCHED_BIRTHS = ("lancee", "releve")


def _string(v) -> Optional[str]:
    return v if isinstance(v, str) and v.strip() and len(v) <= FIELD_MAX else None


def declarations(raw: Iterable) -> list[dict]:
    """The host's declaration -> the normalized list `[{consigne, lecture,
    quand}]`, in the connector's order, at most `ECARTS_MAX`. Unreadable
    entries (empty or too long field, unknown `quand`) are discarded. Tolerant
    like `perimes.declares`: an unreadable entry does not refuse the
    declaration."""
    out: list[dict] = []
    if isinstance(raw, str) or not isinstance(raw, (list, tuple)):
        return out
    for e in raw:
        if not isinstance(e, Mapping) or e.get("quand") not in WHEN:
            continue
        consigne, lecture = _string(e.get("consigne")), _string(e.get("lecture"))
        if consigne is None or lecture is None:
            continue
        out.append({"consigne": consigne, "lecture": lecture, "quand": e["quand"]})
        if len(out) >= GAPS_MAX:
            break
    return out


def for_session(ecarts, genre: Optional[str]) -> list[dict]:
    """Those that a session's welcome sheet shows, among those of the session's
    installation (machine, tool): `toujours` (always), and `lancee` for a
    spawned session or a successor (`genre` of its birth)."""
    launched_row = genre in LAUNCHED_BIRTHS
    return [e for e in declarations(ecarts) if e["quand"] == ALWAYS or launched_row]
