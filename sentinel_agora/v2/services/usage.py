"""The consumption seen by the interface: who burned what, during the window,
writing nothing.

The user's request: see in the interface, without asking again, what the audit
computed by hand: the biggest consumers, the open sessions first. The choice
went to a toggle of the Sessions view (the user wants the open sessions that
consume, charts and links to the threads).

- `assembler` is pure: from the rows of `db/consommation.py` to the rendered
  view.
- `consommation_de` reads (read-only) and assembles: the sessions of **the
  signed-in user** (same rule as activity, `propriete.possede`), human
  excluded; tokens counted **during the window** (per-minute measurement, input
  + output + cache: cache reads dominate, this is activity, not an invoice); a
  repository's color is its box in the Network palette (`repo_colors`,
  read-only: the automatic attribution of `vue_reseau` does not write here).
"""

from __future__ import annotations

from datetime import timedelta
from typing import Optional

from .. import clock
from ..db import usage as cdb
from ..db import schema as schema_db
from ..domain import tools as do
from ..domain import ownership
from ..domain.activity import minute
from ..domain.declaration import HUMAN_TYPE

# The windows served (the toggle of the view): 24 h and 7 days.
WINDOWS: dict[str, int] = {"24h": 24, "7j": 168}

# An adapter's engine (the "of which Claude / GLM" share of the totals, and the
# color fallback of an unknown model). codex, OpenAI's GPT models (`model/list`
# of Codex 0.167). `moteur` of the sheet, for the tool and its other adapters.
ENGINES: dict[str, str] = {to: f["moteur"] for t, f in do.TOOLS.items() if "moteur" in f
                           for to in (t, *f.get("adaptateurs", ()))}

# The bounds of the served lists: the session table stays whole (sorting and
# filters are on the interface side), the groupings are capped: beyond that,
# the share of the rest shows in the "others" pie that the view adds itself.
MAX_GROUPS = 12

# The token breakdown, served separately (session and totals): cache reads are
# shown separately from input, output and cache writes, and the equivalent API
# price (computed by the interface, `tarifs-api.js`) needs it.
DETAIL = ("entree", "sortie", "cache_lu", "cache_ecrit")


def assembler(rows: list[dict], launches: dict[int, dict], subjects: dict[int, str],
              slots: dict[str, int]) -> dict:
    """The consumption view, pure: each row of `rows` (output of
    `db/consommation.consommees`, already bounded to the window) keeps its
    tokens of the window; the open sessions come first, then the tokens. The
    aggregates (repository, thread, model, spawner) count the same tokens as
    the table: a thread never weighs more than its sessions.
    """
    sessions = []
    totals = {"sessions": 0, "ouvertes": 0, "jetons": 0, "requetes": 0, "moteurs": {},
              **{k: 0 for k in DETAIL}}
    groups: dict[str, dict] = {g: {} for g in ("depots", "fils", "modeles", "lanceurs")}
    for r in rows:
        engine = ENGINES.get(r["adapter"] or "", r["adapter"] or "?")
        open_flag = r["ended_at"] is None
        launch_info = launches.get(r["id"], {})
        tokens = int(r["jetons"] or 0)
        requetes = int(r["requetes"] or 0)
        detail = {k: int(r.get(k) or 0) for k in DETAIL}
        # The canonical repository is the agent's (`repo`): a session's working
        # directory varies (worktrees), the repository does not.
        depot = r["repo"] or "?"
        thread = launch_info.get("fil")
        line = {"id": r["id"], "role": r["role"], "agent": r["agent"], "machine": r["machine"],
                 "depot": depot, "modele": r["modele"], "moteur": engine,
                 "lanceur": launch_info.get("lanceur"), "fil": thread,
                 "sujet_fil": subjects.get(thread) if thread is not None else None,
                 "jetons": tokens, **detail, "requetes": requetes, "ouverte": open_flag,
                 "debut": r["started_at"], "fin": r["ended_at"]}
        sessions.append(line)
        totals["sessions"] += 1
        totals["ouvertes"] += 1 if open_flag else 0
        totals["jetons"] += tokens
        totals["requetes"] += requetes
        for k in DETAIL:
            totals[k] += detail[k]
        totals["moteurs"][engine] = totals["moteurs"].get(engine, 0) + tokens
        for g, key_value in (("depots", depot), ("fils", f"thread {thread}" if thread is not None else None),
                       ("modeles", r["modele"] or "?"), ("lanceurs", launch_info.get("lanceur"))):
            if key_value is None:
                continue
            e = groups[g].setdefault(key_value, {"n": 0, "jetons": 0, "requetes": 0})
            e["n"] += 1
            e["jetons"] += tokens
            e["requetes"] += requetes
    sessions.sort(key=lambda s: (not s["ouverte"], -s["jetons"]))
    return {"totaux": totals, "sessions": sessions,
            **{g: [{**({"nom": key_value} if g != "fils" else _thread_line(key_value, subjects)),
                    "sessions": v["n"], "jetons": v["jetons"], "requetes": v["requetes"],
                    **({"couleur": slots.get(key_value) if g == "depots" else None})}
                   for key_value, v in sorted(groups[g].items(), key=lambda kv: -kv[1]["jetons"])[:MAX_GROUPS]]
                for g in ("depots", "fils", "modeles", "lanceurs")}}


def _thread_line(key_value: str, subjects: dict[int, str]) -> dict:
    """A thread's row: its id (the view's link) and its subject."""
    fid = int(key_value.split()[1])
    return {"id": fid, "sujet": subjects.get(fid) or key_value}


async def usage_of(db, user_id: Optional[int], fenetre: str) -> dict:
    """The consumption of the window for the interface: read-only, the sessions of
    `user_id` only (human excluded, same rule as `services/activity`).
    `fenetre` arrives validated by the route.
    """
    hour_count = WINDOWS[fenetre]
    now = clock.now_dt()
    started = now - timedelta(hours=hour_count)
    rows = await cdb.consumed(db, minute(started))
    rows = [r for r in rows if ownership.owns(user_id, r.get("proprietaire"))
            and r.get("agent_type") != HUMAN_TYPE]
    launches = await cdb.launches(db)
    subjects = await cdb.thread_subjects(db, _threads_of_rows(rows, launches))
    slots = await schema_db.cases_depots(db, user_id)
    vue = assembler(rows, launches, subjects, slots)
    vue["now"] = clock.format_dt(now)
    vue["fenetre"] = fenetre
    vue["heures"] = hour_count
    vue["debut"] = clock.format_dt(started)
    return vue


def _threads_of_rows(rows: list[dict], launches: dict[int, dict]) -> list[int]:
    """The threads of the consuming sessions (their subject is used by the table)."""
    return [launches[r["id"]]["fil"] for r in rows
            if r["id"] in launches and launches[r["id"]].get("fil") is not None]
