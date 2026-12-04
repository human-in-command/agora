"""A tool's integration level, its family, and whether it is deprecated.

The owner's requirement: the first tool chosen must be the mode that allows the
most capability. Three data items, all from the server:

- **the level** is derived from the installation-scope capabilities the
  connector already declares (`presentes`): spawn is worth 4, terminate 2. No
  extra field to declare;
- **the family** groups the tools of one vendor (`cursor`: cursor-agent and
  cursor-ide); a family name can be given as `outil` (tool) at spawn, the
  server resolves it (`resoudre`);
- **deprecated**: never chosen by default, still usable if named (cursor-ide
  serves to declare a session when the user works in the IDE). A constant here:
  changing it does not require republishing a connector.

Order of everything that lists or chooses tools (`cle`): non-deprecated first,
then decreasing level, then name. Pure: no database, no network.
"""

from __future__ import annotations

from typing import Callable, Iterable, Mapping, Optional, TypeVar

from . import tools as do

# The identifiers of `domain/lancement` (TYPE_LANCER, TYPE_TERMINER), which this
# module does not import: `lancement` imports it.
WEIGHTS: tuple[tuple[str, int], ...] = (("agora/host.session.spawn", 4),
                                      ("agora/session.terminate", 2))
# Family and deprecation are read from the tool's sheet.
FAMILIES: Mapping[str, str] = do.table("famille")
DEPRECATED: frozenset[str] = frozenset(do.with_("deprecie"))

T = TypeVar("T")


def niveau(declaration: Optional[Mapping]) -> int:
    """The level of a tool on a host: the sum of the POIDS (weights) of the
    capabilities present in its installation declaration; 0 without a
    declaration."""
    presentes = (declaration or {}).get("presentes") if isinstance(declaration, Mapping) else None
    if not isinstance(presentes, Mapping):
        return 0
    return sum(p for cid, p in WEIGHTS if cid in presentes)


def famille(outil: Optional[str]) -> Optional[str]:
    """A tool's family; an unknown tool is its own family."""
    return FAMILIES.get(outil, outil) if outil else outil


def deprecated(outil: Optional[str]) -> bool:
    return outil in DEPRECATED


def fields(outil: Optional[str], level_: int) -> dict:
    """The three fields tool lists carry."""
    return {"famille": famille(outil), "niveau": level_, "deprecie": deprecated(outil)}


def key_value(outil: Optional[str], level_: int) -> tuple:
    """The sort key: non-deprecated first, decreasing level, name."""
    return (deprecated(outil), -level_, outil or "")


def sort_rows(items: Iterable[T], outil: Callable[[T], Optional[str]],
          level_: Callable[[T], int]) -> list[T]:
    return sorted(items, key=lambda x: key_value(outil(x), level_(x)))


def is_family(nom: Optional[str]) -> bool:
    return bool(nom) and nom in set(FAMILIES.values())


def resolve_one(asked: str, machine: str, offers: Iterable) -> Optional[str]:
    """The tool that `demande` designates on `machine`, among `offres` (objects
    with `machine`, `outil`, `niveau`: the tools that can spawn). An exact tool
    name (from FAMILLES, or offered on this host) is kept as is: `zcode` is the
    tool first. A family name: its best-ranked tool (`cle`) that can spawn on
    this host, deprecated included if it is the only one; None if none. Any
    other name is kept (the refusal will come from the spawn)."""
    on_machine = [o for o in offers if o.machine == machine]
    if asked in FAMILIES or any(o.outil == asked for o in on_machine) \
            or not is_family(asked):
        return asked
    candidats = sort_rows((o for o in on_machine if famille(o.outil) == asked),
                      lambda o: o.outil, lambda o: o.niveau)
    return candidats[0].outil if candidats else None


def family_reason(asked: str, machine: str, reasons: Mapping[str, str]) -> str:
    """Why no tool of the family `demande` spawns on `machine`: `raisons`
    (`{tool: reason}`, the declared tools of the family on this host). One
    sentence."""
    if not reasons:
        return (f"aucun outil de la famille {asked} n'est déclaré sur {machine} "
                f"({', '.join(sorted(o for o, f in FAMILIES.items() if f == asked))})")
    return (f"aucun outil de la famille {asked} ne lance sur {machine} : "
            + " ; ".join(f"{o} : {reasons[o]}" for o in sorted(reasons)))
