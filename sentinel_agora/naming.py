"""Naming of agent identities.

The rule:

1. **A tool agent is called `<repo>-<tool>`**, and Agora derives it at
   declaration (`POST /v2/sessions`) from the normalized repository and agent
   type: `my-project-claude`, `api-core-claude`, `my-project-zcode`. The tool is
   the agent type, except `claude-code` which gives `claude`. A name announced by
   the client is ignored (the response flags it in `ignored`).
2. **The `application` type** (a systemd unit, a script) keeps a free,
   mandatory name: `server-backup`. It is not a coding tool; its name is the only
   thing that distinguishes it.
3. The machine never goes into the name: it comes from the token, and the handle
   `name@machine` already carries it.
4. Without a repository (`aucun`, none), same rule: `aucun-claude`. (Choice: no
   exception; the handle states the absence of a repository explicitly, and the
   name cannot be confused with an agent type or an application.)

Repositories are compared and stored **normalized** (lower case, `_` -> `-`,
known aliases): without that, a case difference would create two identities.
"""

import re

from .v2.domain import tools

# Configurable repository aliases (e.g. old name -> new name), loaded from
# `naming.repo_aliases` of `agora.yaml`. Empty by default.
ALIAS_REPOSITORIES: dict[str, str] = {}

# The agent type whose name is free (and mandatory): all others are coding tools,
# named by Agora. `nom_libre` of the tool sheet (`v2/domain/tools`).
FREE_NAME_TYPE = next(iter(tools.with_("nom_libre")))

# Agent type -> tool, in the name (`nom_dans_le_nom` of the sheet). Absent: the tool
# is the type itself.
TYPE_TOOL = tools.table("nom_dans_le_nom")

# Maximum length of an agent name (CHECK of the `agents` table).
NAME_MAX = 63


def configure_aliases(aliases: dict[str, str] | None) -> None:
    """Replaces the table of repository aliases (normalized to lower case)."""
    ALIAS_REPOSITORIES.clear()
    for src, dst in (aliases or {}).items():
        s = str(src).strip().lower().replace("_", "-")
        d = str(dst).strip().lower().replace("_", "-")
        if s and d:
            ALIAS_REPOSITORIES[s] = d


def normalize_repository(repo: str) -> str:
    """`App` -> `app`, `my_service` -> `my-service`, plus `ALIAS_DEPOTS`."""
    r = repo.strip().lower().replace("_", "-")
    return ALIAS_REPOSITORIES.get(r, r)


def tool_of(agent_type: str) -> str:
    """`claude-code` -> `claude` ; `zcode` -> `zcode`."""
    return TYPE_TOOL.get(agent_type, agent_type)


def _slug(value: str) -> str:
    return re.sub(r"-{2,}", "-", re.sub(r"[^a-z0-9-]+", "-", value.lower())).strip("-")


def derived_name(agent_type: str, repo: str) -> str:
    """The name of a tool agent: `<repo>-<tool>`, repository already
    normalized.

    The name only allows lower case, digits and dashes, 63 characters at most: a
    `.` of the repository becomes `-`, and a repository that is too long is cut
    (the tool stays whole, at the end of the name).
    """
    outil = _slug(tool_of(agent_type)) or "agent"
    base = _slug(repo)[: max(0, NAME_MAX - len(outil) - 1)].rstrip("-")
    return f"{base}-{outil}" if base else outil
