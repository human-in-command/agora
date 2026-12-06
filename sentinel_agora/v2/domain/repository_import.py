"""Pure transformation of legacy directory snapshots (`annuaire.json`) into
repository records, versioned sheets, internal references, and presences.

No file I/O, no database access, no hardcoded personal names: every exclusion
list, machine name, forge alias map and known remote map is passed in as data.
"""

from __future__ import annotations

from dataclasses import dataclass
import re
from typing import Any, Iterable, Mapping, Optional, Sequence

from .repositories import (
    PreflightIssue,
    ReferenceEntry,
    ShowableSheet,
    check_sheet_preflight,
    fallback_key,
    normalize_remote,
    normalize_slug,
)

# Matches "subject : some-agent@machine" at the end of an out-of-scope line.
_COLON_HANDLE_RE = re.compile(
    r"^(?P<topic>.+?)\s*:\s*(?P<handle>[a-z][a-z0-9._-]{1,62}@[a-z0-9][a-z0-9._-]{1,62})\s*$"
)
# Matches "subject : some-agent" or "subject : dépôt foo (foo-claude@machine)"
_COLON_TARGET_RE = re.compile(
    r"^(?P<topic>.+?)\s*:\s*(?P<target>.+?)\s*$"
)
_INLINE_HANDLE_RE = re.compile(
    r"([a-z][a-z0-9._-]{1,62}@[a-z0-9][a-z0-9._-]{1,62})"
)
_KNOWN_TOOL_SUFFIXES = ("-claude", "-zcode", "-gemini", "-codex", "-cursor", "-opencode", "-vibe", "-grok")


@dataclass(frozen=True)
class ImportedRepository:
    display_name: str
    canonical_key: str
    status: str
    sheet: ShowableSheet
    references: tuple[ReferenceEntry, ...]
    project_key: Optional[str]
    presence_path: str
    presence_role: str
    modified_at: str
    preflight_ok: bool
    preflight_issues: tuple[PreflightIssue, ...]
    mark: Optional[str]
    mark_reason: Optional[str]


def flatten_mixed_list(items: Any) -> list[str]:
    """Flattens lists mixing strings and single-entry dicts into clean strings."""
    if not items:
        return []
    if isinstance(items, str):
        return [items.strip()] if items.strip() else []
    out: list[str] = []
    for item in items:
        if isinstance(item, str):
            text = item.strip()
            if text:
                out.append(text)
        elif isinstance(item, dict):
            for k, v in item.items():
                ks = str(k).strip()
                vs = str(v).strip() if v is not None else ""
                if ks and vs:
                    out.append(f"{ks} : {vs}")
                elif ks:
                    out.append(ks)
                elif vs:
                    out.append(vs)
        elif item is not None:
            text = str(item).strip()
            if text:
                out.append(text)
    return out


def normalize_display_name(raw_depot: str, root_path: str = "") -> str:
    """Normalizes the legacy `depot` name into a clean display name."""
    name = (raw_depot or "").strip()
    if name.startswith("/"):
        if root_path and name.startswith(root_path.rstrip("/") + "/"):
            name = name[len(root_path.rstrip("/")) + 1:]
        else:
            name = name.rsplit("/", 1)[-1]
    return name.strip("/")


def map_status(raw_status: Optional[str]) -> str:
    s = (raw_status or "").strip().lower()
    if s in ("archive", "archived", "decommissionne", "decommissioned"):
        return "archived"
    return "active"


def propose_title(display_name: str) -> tuple[str, bool]:
    """Proposes a human title from a display name.

    For `pro/*` repositories, returns `("", True)` so the title is written by
    hand by the repository's agent or owner (and never exposed externally first).
    """
    norm = (display_name or "").strip().strip("/")
    if norm.lower().startswith("pro/"):
        return "", True
    base = norm.rsplit("/", 1)[-1] if "/" in norm else norm
    words = re.split(r"[-_]+", base)
    cleaned = [w for w in words if w]
    if not cleaned:
        return "", False
    # Preserve mixed-case proper names like "Nexus", otherwise capitalize first word.
    if len(cleaned) == 1 and any(c.isupper() for c in cleaned[0]):
        return cleaned[0], False
    first = cleaned[0][0].upper() + cleaned[0][1:]
    return " ".join([first, *cleaned[1:]]), False


def _repo_from_handle(
    handle: str,
    slug_to_display: Mapping[str, str],
    agent_to_display: Mapping[str, str],
) -> Optional[str]:
    h = handle.strip().lower()
    if h in agent_to_display:
        return agent_to_display[h]
    local_part = h.split("@", 1)[0]
    for suffix in _KNOWN_TOOL_SUFFIXES:
        if local_part.endswith(suffix):
            slug = normalize_slug(local_part[: -len(suffix)])
            if slug in slug_to_display:
                return slug_to_display[slug]
    slug = normalize_slug(local_part)
    return slug_to_display.get(slug)


def convert_out_of_scope_lines(
    lines: Sequence[str],
    *,
    own_display_name: str,
    slug_to_display: Mapping[str, str],
    agent_to_display: Mapping[str, str],
) -> tuple[tuple[str, ...], tuple[ReferenceEntry, ...]]:
    """Splits `topic : agent@machine` / `topic : repo` out-of-scope entries into
    clean showable text plus structured internal references."""
    clean_lines: list[str] = []
    refs: list[ReferenceEntry] = []
    seen_refs: set[tuple[str, str]] = set()

    def add_ref(topic: str, target_display: str) -> None:
        if target_display.lower() == own_display_name.lower():
            return
        sig = (topic.lower(), target_display.lower())
        if sig in seen_refs:
            return
        seen_refs.add(sig)
        refs.append(ReferenceEntry(topic=topic, target_display_name=target_display))

    for raw in lines:
        line = (raw or "").strip()
        if not line:
            continue
        m_handle = _COLON_HANDLE_RE.match(line)
        if m_handle:
            topic = m_handle.group("topic").strip()
            handle = m_handle.group("handle").strip()
            target = _repo_from_handle(handle, slug_to_display, agent_to_display)
            clean_lines.append(topic)
            if target:
                add_ref(topic, target)
            continue

        m_colon = _COLON_TARGET_RE.match(line)
        if m_colon:
            topic = m_colon.group("topic").strip()
            rhs = m_colon.group("target").strip()
            # Check for an embedded handle inside the RHS (e.g. "assistant (assistant-zcode@host)").
            mh = _INLINE_HANDLE_RE.search(rhs)
            if mh:
                target = _repo_from_handle(mh.group(1), slug_to_display, agent_to_display)
                if target:
                    clean_lines.append(topic)
                    add_ref(topic, target)
                    continue
            # Check for direct target token ("dépôt foo", "foo-claude", or exact repo slug)
            cleaned_rhs = re.sub(r"^(?:dépôt|depot|socle)\s+", "", rhs, flags=re.IGNORECASE).strip()
            target = _repo_from_handle(cleaned_rhs, slug_to_display, agent_to_display)
            if target:
                clean_lines.append(topic)
                add_ref(topic, target)
                continue

        clean_lines.append(line)

    return tuple(clean_lines), tuple(refs)


def transform_snapshot(
    snapshot: Mapping[str, Any],
    *,
    machine_name: str,
    exclude: Iterable[str] = (),
    remotes_by_path: Mapping[str, str] | None = None,
    mtimes_by_path: Mapping[str, str] | None = None,
    forge_aliases: Mapping[str, str] | None = None,
    machine_names: Iterable[str] = (),
    forge_hosts: Iterable[str] = (),
) -> list[ImportedRepository]:
    """Transforms a legacy directory JSON snapshot into `ImportedRepository` objects."""
    raw_depots = snapshot.get("depots") or []
    root_path = str(snapshot.get("racine") or "")
    generated_at = str(snapshot.get("genere") or "")
    remotes_by_path = remotes_by_path or {}
    mtimes_by_path = mtimes_by_path or {}
    forge_aliases = forge_aliases or {}

    excluded_norm = {
        normalize_display_name(x, root_path).lower()
        for x in exclude
        if (x or "").strip()
    }
    excluded_slugs = {normalize_slug(x) for x in exclude if (x or "").strip()}

    # Build lookup tables across ALL entries (even excluded ones) so references can resolve.
    all_display_names: list[str] = []
    slug_to_display: dict[str, str] = {}
    agent_to_display: dict[str, str] = {}
    for entry in raw_depots:
        disp = normalize_display_name(str(entry.get("depot") or ""), root_path)
        if not disp:
            continue
        all_display_names.append(disp)
        slug = normalize_slug(disp)
        if slug:
            slug_to_display[slug] = disp
        agent = str(entry.get("agent") or "").strip().lower()
        if agent:
            agent_to_display[agent] = disp

    all_keys: list[str] = []
    key_by_display: dict[str, str] = {}
    for entry in raw_depots:
        disp = normalize_display_name(str(entry.get("depot") or ""), root_path)
        path = str(entry.get("chemin") or "").strip()
        remote = remotes_by_path.get(path, "")
        key = normalize_remote(remote, forge_aliases) if remote else fallback_key(machine_name, path)
        if disp and key:
            key_by_display[disp] = key
            if not key.startswith("local:"):
                all_keys.append(key)

    imported: list[ImportedRepository] = []
    for entry in raw_depots:
        disp = normalize_display_name(str(entry.get("depot") or ""), root_path)
        if not disp:
            continue
        if disp.lower() in excluded_norm or normalize_slug(disp) in excluded_slugs:
            continue

        path = str(entry.get("chemin") or "").strip()
        key = key_by_display.get(disp) or fallback_key(machine_name, path)
        status = map_status(entry.get("statut"))
        title, needs_manual_title = propose_title(disp)
        mission = " ".join(str(entry.get("mission") or "").split())
        purpose = str(entry.get("a_quoi_il_sert") or "").strip()
        responsibilities = str(entry.get("responsabilites") or "").strip()
        what_to_ask = tuple(flatten_mixed_list(entry.get("quoi_lui_demander")))
        raw_oos = flatten_mixed_list(entry.get("hors_perimetre"))
        out_of_scope, refs = convert_out_of_scope_lines(
            raw_oos,
            own_display_name=disp,
            slug_to_display=slug_to_display,
            agent_to_display=agent_to_display,
        )

        sheet = ShowableSheet(
            title=title,
            mission=mission,
            purpose=purpose,
            what_to_ask=what_to_ask,
            responsibilities=responsibilities,
            out_of_scope=out_of_scope,
            status=status,
        )

        issues = check_sheet_preflight(
            sheet,
            own_display_name=disp,
            other_display_names=all_display_names,
            machine_names=machine_names,
            forge_hosts=forge_hosts,
            other_keys=[k for k in all_keys if k != key],
        )

        warnings = [str(w).strip() for w in (entry.get("problemes") or []) if str(w).strip()]
        reasons: list[str] = []
        if needs_manual_title:
            reasons.append("title must be written manually for a pro repository before external sharing")
        if warnings:
            reasons.extend(warnings)
        if issues:
            reasons.append(f"{len(issues)} pre-flight issue(s) to reformulate")

        preflight_ok = (len(issues) == 0) and (not needs_manual_title)
        mark = "to_review" if (not preflight_ok or bool(warnings)) else None
        mark_reason = "; ".join(reasons)[:950] if reasons else None

        hebergement = flatten_mixed_list(entry.get("hebergement"))
        presence_role = "; ".join(hebergement)[:1000]
        modified_at = (
            str(entry.get("modifie_le") or "").strip()
            or mtimes_by_path.get(path, "")
            or generated_at
        )
        project_key = str(entry.get("project_key") or entry.get("projet_task_board") or "").strip() or None

        imported.append(ImportedRepository(
            display_name=disp,
            canonical_key=key,
            status=status,
            sheet=sheet,
            references=refs,
            project_key=project_key,
            presence_path=path,
            presence_role=presence_role,
            modified_at=modified_at,
            preflight_ok=preflight_ok,
            preflight_issues=tuple(issues),
            mark=mark,
            mark_reason=mark_reason,
        ))

    return imported
