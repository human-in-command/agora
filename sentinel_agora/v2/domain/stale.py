"""The files of the old Agora that the connector finds on its machine (skills
the tool reads, guides of its repositories), and those a session's welcome
sheet shows.

The connector declares them with each installation (`perimes` of
`PUT /v2/poste/installations`): `{genre, chemin, depot, lignes, motifs}`, never
the content. The server keeps them in the installation's `capacites` JSON, like
`modeles` (no column, no migration). Pure."""

from collections.abc import Mapping
from typing import Iterable, Optional

STALE_MAX = 50       # per installation (perimes.Max on the connector side)
LINES_MAX = 10        # perimes.LignesMax
REASONS_MAX = 20
PATH_MAX = 1000
REASON_MAX = 60
KINDS = ("skill", "guide")


def _string(v, bound: int) -> Optional[str]:
    return v if isinstance(v, str) and v and len(v) <= bound else None


def declarations(raw: Iterable) -> list[dict]:
    """The host's declaration -> the normalized list `[{genre, chemin, depot,
    lignes, motifs}]`, in the connector's order, at most `PERIMES_MAX`.
    Unreadable entries (unknown kind, empty or too long path) and duplicate
    paths are discarded; positive integer lines and bounded reasons. Tolerant
    like `lancement.modeles_declares`: an unreadable entry does not refuse the
    declaration."""
    out: list[dict] = []
    seen_ids: set[str] = set()
    if isinstance(raw, str) or not isinstance(raw, (list, tuple)):
        return out
    for p in raw:
        if not isinstance(p, Mapping) or p.get("genre") not in KINDS:
            continue
        chemin = _string(p.get("chemin"), PATH_MAX)
        if chemin is None or chemin in seen_ids:
            continue
        lignes = [n for n in (p.get("lignes") or [])
                  if isinstance(n, int) and not isinstance(n, bool) and n > 0][:LINES_MAX]
        motifs = [m for m in (p.get("motifs") or [])
                  if _string(m, REASON_MAX) is not None][:REASONS_MAX]
        out.append({"genre": p["genre"], "chemin": chemin,
                    "depot": _string(p.get("depot"), PATH_MAX),
                    "lignes": lignes, "motifs": motifs})
        seen_ids.add(chemin)
        if len(out) >= STALE_MAX:
            break
    return out


def _norme(chemin: str) -> str:
    return chemin.replace("\\", "/").rstrip("/")


def under(chemin: Optional[str], dossier: Optional[str]) -> bool:
    """Is `chemin` equal to `dossier` or below it? Separators `/` and `\\`
    treated alike (a Windows host)."""
    if not chemin or not dossier:
        return False
    c, d = _norme(chemin), _norme(dossier)
    return bool(d) and (c == d or c.startswith(d + "/"))


def repository_path(depots_detail, nom: Optional[str]) -> Optional[str]:
    """The path of repository `nom` declared by the installation, or None."""
    for d in depots_detail or []:
        if isinstance(d, Mapping) and nom and d.get("nom") == nom:
            return d.get("chemin") if isinstance(d.get("chemin"), str) else None
    return None


def for_session(perimes, dossier: Optional[str]) -> list[dict]:
    """Those that a session's sheet shows, among those of the session's
    installation (machine, tool): all its skills, and the guides of its
    repository or its parents: the session's directory (`dossier`) is under
    the repository through which the guide was found, or under the guide's own
    directory (`~/projects/AGENTS.md` applies to all repositories below). Not
    those of other repositories; without a known directory, no guide."""
    out = []
    for p in declarations(perimes):
        if p["genre"] == "skill":
            out.append(p)
            continue
        parent = _norme(p["chemin"]).rsplit("/", 1)[0]
        if under(dossier, p["depot"]) or under(dossier, parent):
            out.append(p)
    return out
