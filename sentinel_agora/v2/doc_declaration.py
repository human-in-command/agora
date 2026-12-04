"""What `POST /v2/sessions` says about itself: the route description
(capabilities, openapi), the hint of the `sans_session` error, the wake-up note
of its response. A single source, read from the code (types allowed by default,
adapters without delivery process): the three texts cannot disagree. Pure."""

import json
from typing import Optional

from .. import naming
from .config import DEFAULT_AGENT_TYPES
from .domain import pulse

# The minimal body of a declaration through the API, without the connector: `api`
# says the client reads its threads itself
# (`pulse.ADAPTATEURS_SANS_LIVREUR`), so the mode set is `sondage`, with no promise
# of wake-up.
EXEMPLE = {"agent_type": "claude-code", "repo": "aucun", "adapter": "api"}

POLL_API = (
    "A session declared through the API, without the machine's connector, stays in polling: no pushed wake-up,"
    " no pause on compaction; its threads are read by fetching them (GET /v2/threads).")
PATH_NORMAL = (
    "The normal path is the tool's shim (`agora shim <tool> start`, set up by `agora install`): it declares the"
    " session and hands it to the machine's connector, which wakes it and pauses it on compaction. A"
    " declaration through the API does not announce itself to that connector.")


def example_json() -> str:
    return json.dumps(EXEMPLE, ensure_ascii=False)


def description() -> str:
    types = ", ".join(f"`{t}`" for t in DEFAULT_AGENT_TYPES)
    without_deliverer = ", ".join(f"`{to_whom}`" for to_whom in pulse.ADAPTERS_WITHOUT_DELIVERER)
    return (
        "Declare YOUR session, with the machine's token alone (`X-Agora-Token`, never the operator's); no"
        " `X-Agora-Session` header: it is this route that returns the `session_id` and the `code` to put there"
        f" afterwards.\nJSON body, `agent_type`, `repo` and `adapter` mandatory. Complete example:\n"
        f"  {example_json()}\n- `agent_type`: {types} (list in force: `known` of the `type_inconnu` refusal)."
        f" Type `{naming.FREE_NAME_TYPE}` also gives its `name`; for the others, Agora derives the name"
        " <repo>-<tool>.\n- `repo`: the name of the repository, `aucun` without repository.\n- `adapter`: the"
        " wake-up adapter, text of 40 characters at most. The name of the tool (`claude-code`...) when the"
        f" machine's connector delivers to the session; {without_deliverer} when the client reads its threads"
        f" itself (`sondage` mode).\n- optional: `session_key` (the tool's key, attaches the existing"
        f" session), `role`, `pid`, `cwd`, `push_paused`.\n{POLL_API} {PATH_NORMAL}")


def reminder_declaration() -> str:
    """The hint of the `sans_session` error (and its relatives): the normal path
    (the hook shim installed by `agora installer`), and for the API a complete
    body."""
    return ("Declare the session: the normal path is the tool's shim, set up by `agora install` (it declares"
            " the session and hands it to the machine's connector, which wakes it). Through the API, with the"
            f" machine's token, a body like {example_json()} (`agent_type`, `repo`, `adapter`; `session_key`"
            " optional; `name` in addition for an application); without the connector, the session stays in"
            " polling (no pushed wake-up).")


def note_wakeup(wakeup_yes: bool) -> Optional[str]:
    """The note of the declaration response when no pushed wake-up is secured at
    this instant. None if wake-up is already pushed."""
    if wakeup_yes:
        return None
    return ("No pushed wake-up for this session at this instant: in polling, no pushed wake-up, no pause on"
            " compaction. Declared by the tool's shim, the machine's connector takes it over and the wake-up"
            " becomes pushed; declared through the API alone, it stays in polling.")
