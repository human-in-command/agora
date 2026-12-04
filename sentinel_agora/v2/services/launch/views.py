"""Views: the "Spawn a session" panel of a thread, and what each session
participant carries as a spawn. See `services/lancement/__init__.py` for the
overview of the package.
"""

from typing import Mapping, Optional

from ... import clock, context
from ...db import actions as adb
from ...domain import model_descriptions as dm
from ...domain import integration as di
from ...domain import launch as dl
from ._common import action_view, actif, indisponibles, offers, offers_vivantes


def with_efforts(vue: dict, efforts: Mapping, par_modele: Optional[Mapping] = None) -> dict:
    """The effort field of the New session window, served by the offer.
    `effort_defaut`: Agora's default for the tool
    (`actions.efforts_par_defaut`, validated at startup), None without a
    default. `efforts`: the closed list of levels when the tool's family has
    one (claude: `claude --effort`); None when the tool takes any well-formed
    level (zcode: a free field); [] when it takes none at spawn (cursor: no
    field). Pure.
    """
    fam = di.famille(vue.get("outil"))
    vue["effort_defaut"] = efforts.get(vue.get("outil"))
    # Per-model default (`effort_defaut_modeles`: catalog id -> level) where one applies.
    vue["effort_defaut_modeles"] = {
        m["id"]: lvl for m in (vue.get("modeles") or ())
        if isinstance(m, Mapping) and m.get("id")
        and (lvl := dl.default_effort(vue.get("outil"), m["id"], {}, par_modele)) is not None}
    if fam in dl.LEVELS_REASONING:
        allowed = dl.LEVELS_REASONING[fam]
        vue["efforts"] = list(allowed) if allowed else None
    else:
        vue["efforts"] = []
    vue["descriptions_modeles"] = dm.for_catalog(vue.get("modeles") or ())
    return vue


async def view_nue(db, user_id: Optional[int]) -> dict:
    """What the panel offers WITHOUT a thread ("New thread" form, "+ New
    session…"): the switch and the offers of the live machines, of `user_id`
    only. `vue_fil` is its sequel, plus the actions of the thread.
    """
    # non-deprecated first, then decreasing level.
    the_offers = dl.sort_offers(await offers(db, user_id))
    # The declared tools that do not spawn, and why. Each offer carries Agora's
    # default model for its tool (`modele_agora`), if it is in its machine's
    # catalog.
    actions = context.current().actions
    defauts = actions.modeles_par_defaut
    # And the effort default (`effort_defaut`), the list of levels or the free
    # field (`efforts`).
    return {"actif": actif(),
            "offres": [with_efforts(o.vue(defauts), actions.efforts_par_defaut,
                                    actions.efforts_par_modele)
                       for o in the_offers],
            "indisponibles": await indisponibles(db, user_id, the_offers)}


async def thread_views(db, thread_id: int, user_id: Optional[int]) -> dict:
    """For the "Spawn a session" panel: what the live machines offer, and the
    spawns and ends requested from this thread. Among these actions, only the
    ACTIONABLE ones are shown: open, or refused less than an hour ago
    (`dl.actionnable`). Finished or old traces are folded away: the thread
    already tells them, each spawn and each end writes its typed system line
    there. The filter is on the server: a single rule for the interface and any
    API reader, tested where the rest of the domain is.
    """
    actions = [a for a in await adb.thread_actions(db, thread_id, dl.TYPES_THREAD)
               if dl.actionable(a.etat, a.fini_le, clock.now_dt(), clock.parse)]
    return {**await view_nue(db, user_id), "actions": [action_view(a) for a in actions]}


async def des_participants(db, parts: list, launch_row: Optional[dict] = None
                           ) -> list[Optional[dict]]:
    """For each session participant: whether it was spawned by Agora
    (`action_id`), and whether "terminate" is possible now. `lanc`: their
    spawns already read by the caller.
    """
    if launch_row is None:
        launch_row = await adb.session_launches(db, [p.session_id for p in parts],
                                                dl.TYPE_LAUNCH)
    if not launch_row:
        return [None] * len(parts)
    term = {o.installation_id for o in await offers_vivantes(db) if o.terminer}
    out = []
    for p in parts:
        a = launch_row.get(p.session_id)
        out.append(None if a is None else {
            "action_id": a.id,
            "terminable": (actif() and a.cible_installation in term
                           and p.session_ended_at is None)})
    return out
