"""Zero Data Retention (ZDR) boundary for repositories and providers.

Safe by default:
- Providers in `NON_ZDR_PROVIDERS` (such as `openrouter` free models) do not
  guarantee ZDR; all other subscriptions are treated as ZDR-compliant.
- Every repository on a machine requires ZDR by default unless the owner
  explicitly marks that `(machine, repository)` pair as not requiring ZDR in
  `inventory_choices` (`kind = "repository_zdr"`, `state = "exclu"`).
- Undeclared repositories, repositories without a declared canonical path, and
  folders outside any declared repository always require ZDR.

Pure: no database, no network, no filesystem access.
"""

from __future__ import annotations

from typing import Any, Iterable, Mapping, Optional

from . import launch as dl
from . import model_selection as arb
from . import tools as do

ZDR_CHOICE_KIND = "repository_zdr"
NON_ZDR_PROVIDERS: frozenset[str] = arb.NON_ZDR_PROVIDERS
_PROVIDER_OF_TOOL: dict[str, str] = do.table("fournisseur")


def provider_guarantees_zdr(provider: Optional[str]) -> bool:
    """Whether `provider` is deemed ZDR-compliant. Pure."""
    return arb.provider_guarantees_zdr(provider)


def tool_provider(tool: Optional[str]) -> Optional[str]:
    """The subscription provider behind `tool`, or None if unmapped. Pure."""
    key = (tool or "").strip().lower()
    if not key:
        return None
    return _PROVIDER_OF_TOOL.get(key)


def tool_guarantees_zdr(tool: Optional[str]) -> bool:
    """Whether `tool` runs on a ZDR-compliant provider. Pure."""
    return provider_guarantees_zdr(tool_provider(tool))


def repository_key(path: Any) -> Optional[str]:
    """Canonical inventory key for a repository or folder path, matching
    `launch.key_repository` while tolerating a trailing separator on a
    non-root path. Returns None for missing, relative, non-canonical or root
    paths. Pure."""
    if not isinstance(path, str):
        return None
    s = path.strip()
    if not s:
        return None
    if dl.RE_READER.match(s):
        stripped = s.rstrip("/\\")
        if len(stripped) <= 2:
            return None
        return dl.key_repository(stripped)
    stripped = s.rstrip("/")
    if not stripped:
        return None
    return dl.key_repository(stripped)


def repository_requires_zdr(repo_key: Optional[str],
                            choice_of_machine: Optional[Mapping[str, Any]] = None) -> bool:
    """Whether repository `repo_key` requires ZDR according to the machine's
    inventory choices.

    Safe by default: returns True unless `repository_zdr` for that repository
    key is explicitly set to `"exclu"`. Pure."""
    key = repository_key(repo_key)
    if key is None:
        return True
    zdr_choices = (choice_of_machine or {}).get(ZDR_CHOICE_KIND) or {}
    return zdr_choices.get(key) != "exclu"


def declared_repository_keys(depots_details: Iterable[Iterable[Mapping[str, Any]]]) -> list[str]:
    """All distinct canonical repository keys declared across a machine's
    installations. Pure."""
    found: list[str] = []
    for detail in depots_details or ():
        for entry in detail or ():
            if not isinstance(entry, Mapping):
                continue
            key = repository_key(entry.get("chemin"))
            if key is not None and key not in found:
                found.append(key)
    return found


def containing_repository_key(folder: Optional[str],
                              depots_details: Iterable[Iterable[Mapping[str, Any]]]
                              ) -> Optional[str]:
    """The canonical key of the deepest declared repository containing
    `folder` (by path components, case-insensitive on Windows), or None if
    `folder` is invalid or lies outside every declared repository. Pure."""
    folder_key = repository_key(folder)
    if folder_key is None:
        return None
    candidates = [
        key for key in declared_repository_keys(depots_details)
        if dl.under_root(folder_key, (key,)) is not None
    ]
    return max(candidates, key=len, default=None)


def declared_repository_path(depots_detail: Iterable[Mapping[str, Any]],
                             depot: Optional[str]) -> Optional[str]:
    """The canonical key declared for repository `depot` in one installation's
    `depots_detail` (matched case-insensitively with `-` and `_` folded), or
    None if undeclared or without a valid path. Pure."""
    target_key = dl._repository_key(depot)
    if not target_key:
        return None
    for entry in depots_detail or ():
        if not isinstance(entry, Mapping):
            continue
        if dl._repository_key(entry.get("nom")) == target_key:
            return repository_key(entry.get("chemin"))
    return None


def declared_repository_paths(depots_details: Iterable[Iterable[Mapping[str, Any]]],
                              depot: Optional[str]) -> list[str]:
    """All distinct canonical keys declared for repository `depot` across a
    machine's installations. Pure."""
    target_key = dl._repository_key(depot)
    if not target_key:
        return []
    found: list[str] = []
    for detail in depots_details or ():
        key = declared_repository_path(detail, depot)
        if key is not None and key not in found:
            found.append(key)
    return found


def launch_requires_zdr(*, depot: Optional[str] = None,
                        dossier: Optional[str] = None,
                        depots_details: Iterable[Iterable[Mapping[str, Any]]] = (),
                        choice_of_machine: Optional[Mapping[str, Any]] = None) -> bool:
    """Whether a spawn targeting `depot` or `dossier` requires ZDR.

    Safe by default: returns True when neither target is known, when a folder
    lies outside every declared repository, when a repository has no declared
    path, or when any resolved repository requires ZDR on this machine. Pure."""
    folder = (dossier or "").strip()
    if folder:
        repo_key = containing_repository_key(folder, depots_details)
        if repo_key is None:
            return True
        return repository_requires_zdr(repo_key, choice_of_machine)
    repo = (depot or "").strip()
    if not repo:
        return True
    keys = declared_repository_paths(depots_details, repo)
    if not keys:
        return True
    return any(repository_requires_zdr(k, choice_of_machine) for k in keys)


def session_requires_zdr(*, cwd: Optional[str] = None,
                         repo: Optional[str] = None,
                         depots_details: Iterable[Iterable[Mapping[str, Any]]] = (),
                         choice_of_machine: Optional[Mapping[str, Any]] = None) -> bool:
    """Whether an existing session requires ZDR (for handoffs and credit
    failover).

    Requires ZDR if:
    - `cwd` is set and lies outside every declared repository or inside one
      that requires ZDR;
    - `repo` is set and any declared path for it requires ZDR;
    - neither `cwd` nor a declared path for `repo` is known.
    Pure."""
    has_cwd = bool(cwd and cwd.strip())
    if has_cwd:
        cwd_key = containing_repository_key(cwd, depots_details)
        if cwd_key is None or repository_requires_zdr(cwd_key, choice_of_machine):
            return True
    clean_repo = (repo or "").strip()
    if clean_repo and clean_repo != "aucun":
        keys = declared_repository_paths(depots_details, clean_repo)
        if keys:
            return any(repository_requires_zdr(k, choice_of_machine) for k in keys)
        if not has_cwd:
            return True
    elif not has_cwd:
        return True
    return False


def check_tool_allowed(tool: Optional[str], *,
                       depot: Optional[str] = None,
                       dossier: Optional[str] = None,
                       depots_details: Iterable[Iterable[Mapping[str, Any]]] = (),
                       choice_of_machine: Optional[Mapping[str, Any]] = None,
                       target_label: str = "") -> None:
    """Refuses with 422 `zdr_required` when `tool` uses a non-ZDR provider on a
    target that requires ZDR. Pure."""
    if tool_guarantees_zdr(tool):
        return
    if not launch_requires_zdr(depot=depot, dossier=dossier, depots_details=depots_details,
                               choice_of_machine=choice_of_machine):
        return
    provider = tool_provider(tool) or "unknown"
    folder = (dossier or "").strip()
    if folder:
        repo_key = containing_repository_key(folder, depots_details)
        label = target_label or folder
        if repo_key is None:
            reason = (
                f"tool \"{tool}\" (provider {provider}) does not guarantee zero data "
                f"retention (ZDR) and cannot run on folder \"{label}\": folders outside "
                "a declared repository always require ZDR"
            )
        else:
            reason = (
                f"tool \"{tool}\" (provider {provider}) does not guarantee zero data "
                f"retention (ZDR) and cannot run on \"{label}\" ({repo_key}): ZDR is "
                "required for this repository on this machine"
            )
    else:
        keys = declared_repository_paths(depots_details, depot)
        label = target_label or (depot or "target")
        if keys:
            blocking = next(
                (k for k in keys if repository_requires_zdr(k, choice_of_machine)),
                keys[0],
            )
            reason = (
                f"tool \"{tool}\" (provider {provider}) does not guarantee zero data "
                f"retention (ZDR) and cannot run on \"{label}\" ({blocking}): ZDR is "
                "required for this repository on this machine"
            )
        else:
            reason = (
                f"tool \"{tool}\" (provider {provider}) does not guarantee zero data "
                f"retention (ZDR) and cannot run on \"{label}\": repository path is "
                "unknown (ZDR required by default)"
            )
    raise dl.Refusal("zdr_required", reason, 422)
