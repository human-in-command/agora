"""The change counter of the database.

It serves to answer 304 to a probed read WITHOUT replaying it
(`revalidation.py`): as long as nothing of what it shows has changed, the body
is the same as on the previous turn.

TEMP triggers, set on the write connection (nothing is written in the schema),
call `agora_touche(domain)` on each row inserted, erased or REALLY modified,
wherever it comes from: route, sweeper, wake-up, connector. Two domains:

- `CONTENU`: messages, threads, documents, wake-ups, requests…;
- `VIVANT`: what sessions are doing right now ("working", context, tokens,
  capabilities, quotas), which moves much more often and which messages or
  documents of a thread do not show.

Only the beat timestamps (`BATTEMENTS`) are ignored: their visible effect (the
age of a measurement, "listening") waits at most the freshness delay of
`revalidation.py`. A new column counts automatically: it is only ignored by
naming it here.

The counter only advances AFTER the write is committed (`publier`, called by
`Database`); between the trigger and it, `lire` returns None: nothing is
memorized or served from memory during that time.
"""

from __future__ import annotations

import asyncio
from typing import Awaitable, Callable, Optional

from .. import clock

CONTENU, VIVANT = 0, 1
# The age beyond which what was memorized is replayed, change or not: what the
# counter does not see (time passing) waits at most this delay.
FRAICHEUR_S = 15.0

# The columns that only say "still there": rewritten on every beat.
BATTEMENTS = {
    "sessions": {"last_seen_at", "last_pulse_at", "waiting_until", "mesure_le",
                 "tokens_le", "activite_le"},
    "agents": {"last_seen_at"},
    "machine_tokens": {"last_used_at", "uses_count", "last_ip"},
    "installations": {"measured_at"},
    "passerelles": {"vu_le", "appel_prec"},
}
# The tables no probed read shows, filled continuously.
TABLES_IGNOREES = {"activity_minutes", "quota_history"}
# What belongs to the VIVANT domain: columns of a table, or the whole table
# (None). The rest is CONTENU.
COLONNES_VIVANTES = {
    "sessions": {"en_tour", "activite_etat", "activite_detail", "activite_depuis",
                 "contexte_utilise", "contexte_max", "mesure_du", "tokens_entree",
                 "tokens_sortie", "tokens_cache_lu", "tokens_cache_ecrit",
                 "tokens_requetes", "pulse_state", "capacites"},
    "installations": None,
    "tool_accounts": None,
    "tool_account_choices": None,
    "quotas": None,
}
# The connector re-dates its declaration on every push, with equal content.
JSON_BATTEMENTS = {("sessions", "capacites"): "$.poste.declare_le"}


def _nom(s: str) -> str:
    return '"' + s.replace('"', '""') + '"'


def _compare(table: str, col: str) -> str:
    ancien, neuf = f"OLD.{_nom(col)}", f"NEW.{_nom(col)}"
    chemin = JSON_BATTEMENTS.get((table, col))
    if chemin:
        ancien, neuf = (f"json_remove({ancien}, '{chemin}')",
                        f"json_remove({neuf}, '{chemin}')")
    return f"{ancien} IS NOT {neuf}"


def declencheurs(table: str, colonnes: list[str]) -> list[str]:
    """The triggers of a table. Pure."""
    if table in TABLES_IGNOREES:
        return []
    vivantes = COLONNES_VIVANTES.get(table, set())
    comptees = [c for c in colonnes if c not in BATTEMENTS.get(table, ())]
    par_domaine = {
        CONTENU: [c for c in comptees if vivantes is not None and c not in vivantes],
        VIVANT: [c for c in comptees if vivantes is None or c in vivantes],
    }
    entier = VIVANT if vivantes is None else CONTENU
    sorties = [
        f"CREATE TEMP TRIGGER {_nom(f'rev_{op[0]}_{table}')} AFTER {op} ON main.{_nom(table)} "
        f"BEGIN SELECT agora_touche({entier}); END"
        for op in ("INSERT", "DELETE")]
    for domaine, cols in par_domaine.items():
        if cols:
            sorties.append(
                f"CREATE TEMP TRIGGER {_nom(f'rev_U{domaine}_{table}')} AFTER UPDATE OF "
                f"{', '.join(map(_nom, cols))} ON main.{_nom(table)} "
                f"WHEN {' OR '.join(_compare(table, c) for c in cols)} "
                f"BEGIN SELECT agora_touche({domaine}); END")
    return sorties


class Revision:
    def __init__(self):
        self.pose = False  # without triggers, `lire` promises nothing
        self._touches = [0, 0]  # written by the writer's execution thread
        self._publiees = [0, 0]
        self._valeurs = [0, 0]

    def toucher(self, domaine: int) -> None:
        self._touches[domaine] += 1

    def publier(self) -> None:
        """After a commit: the touched rows make the counter advance."""
        for d in (CONTENU, VIVANT):
            touches = self._touches[d]
            if touches != self._publiees[d]:
                self._publiees[d] = touches
                self._valeurs[d] += 1

    def lire(self, vivant: bool) -> Optional[tuple]:
        """The current state; `vivant`: the read also shows what sessions are
        doing. None: a write is in progress, or nothing is set.
        """
        domaines = (CONTENU, VIVANT) if vivant else (CONTENU,)
        if not self.pose or any(self._touches[d] != self._publiees[d] for d in domaines):
            return None
        return tuple(self._valeurs[d] for d in domaines)

    async def poser(self, con) -> None:
        await con.create_function("agora_touche", 1, self.toucher)
        cur = await con.execute(
            "SELECT name FROM pragma_table_list WHERE schema = 'main' AND type = 'table' "
            "AND name NOT LIKE 'sqlite_%'")
        tables = [r[0] for r in await cur.fetchall()]
        await cur.close()
        for table in tables:
            cur = await con.execute("SELECT name FROM pragma_table_info(?)", (table,))
            colonnes = [r[0] for r in await cur.fetchall()]
            await cur.close()
            for stmt in declencheurs(table, colonnes):
                await con.execute(stmt)
        self.pose = True


async def garder(db, cle: tuple, calculer: Callable[[], Awaitable]):
    """The result of a costly read that only shows CONTENU, replayed only if the
    counter moved or after `FRAICHEUR_S`. The state is read BEFORE the
    computation: a write passing during it leaves the memory automatically
    outdated. Callers asking for the same key in the same state while it is
    being computed wait for that one computation. The returned value is shared
    between calls: the caller does not modify it. `db` without a counter (a
    test): computed each time.
    """
    revision = getattr(db, "revision", None)
    etat = revision.lire(False) if revision is not None else None
    if etat is None:
        return await calculer()
    maintenant = clock.now_dt()
    connu = db.memoire.get(cle)
    if connu and connu[0] == etat and 0 <= (maintenant - connu[1]).total_seconds() < FRAICHEUR_S:
        return connu[2]
    vol = db.in_flight.get((cle, etat))
    if vol is None:
        vol = db.in_flight[(cle, etat)] = asyncio.ensure_future(calculer())
        vol.add_done_callback(lambda _: db.in_flight.pop((cle, etat), None))
    # Shielded: a caller who gives up does not cancel what the others await.
    valeur = await asyncio.shield(vol)
    # Keys carry lists of threads: what can no longer be served is dropped, or
    # every list ever seen would stay in memory.
    for vieille, (_, le, _valeur) in list(db.memoire.items()):
        if (maintenant - le).total_seconds() >= FRAICHEUR_S:
            del db.memoire[vieille]
    db.memoire[cle] = (etat, maintenant, valeur)
    return valeur
