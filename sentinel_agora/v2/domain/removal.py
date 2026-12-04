"""The operator apart from the Machines view, and removal.

Pure: no database, no network. The SQL list (`db/machines.filtre_liste`) repeats
the same rule as `visible`.
"""

from typing import Optional

from .refus import RefusDomaine

# Documented token path (bootstrap), not a disk read.
TOKEN_FILE = "~/.config/agora/operateur.token"

# Fixed text, displayed as is. The sentence about the local network is spelled out
# (owner decision).
ALLOWS = (
    "Approuve les enrôlements et lit, sans session, ce que lit son propriétaire. "
    "Aucun agent ne le porte. Accepté seulement depuis le réseau local."
)


def token(issued_at, issued_via, last_used_at, uses_count, last_ip,
          rotated_at=None) -> Optional[dict]:
    """The active token, or None if there is none. Never an empty object.
    `rotated_at`: the last renewal by rotation; the key only exists if there was
    one (the contract for never-renewed machines does not change)."""
    if issued_at is None:
        return None
    j = {
        "issued_at": issued_at,
        "issued_via": issued_via,
        "last_used_at": last_used_at,
        "uses_count": uses_count,
        "last_ip": last_ip,
    }
    if rotated_at is not None:
        j["rotated_at"] = rotated_at
    return j


def operator_view(row: Optional[dict]) -> Optional[dict]:
    """The `operateur` object of `GET /v2/admin/machines`. None if there is no
    operator row for this user. `active_token` is the real active token, not a
    placeholder."""
    if row is None:
        return None
    return {
        "name": row["name"],
        "token_file": TOKEN_FILE,
        "lan_only": True,
        "allows": ALLOWS,
        "active_token": token(
            row["issued_at"], row["issued_via"], row["last_used_at"],
            row["uses_count"], row["last_ip"], row.get("rotated_at")),
    }


def machine_view(row: dict, identities: list) -> dict:
    """A machine of `items`. `is_operator` is always false there: the operator
    row does not go through here."""
    view = {
        "name": row["name"],
        "kind": row["kind"],
        "is_operator": False,
        "created_at": row["created_at"],
        "retired_at": row["retired_at"],
        "active_token": token(
            row["issued_at"], row["issued_via"], row["last_used_at"],
            row["uses_count"], row["last_ip"], row.get("rotated_at")),
        "identities": identities,
    }
    if row.get("merged_into") is not None:
        view["merged_into"] = row["merged_into"]
    return view


def removal_refusal(name: str, is_operator: bool,
                  retired_at: Optional[str]) -> Optional[RefusDomaine]:
    """Is the removal refused before any write?

    The operator: 409 `operateur_non_retirable`. Already removed: 409
    `deja_retire`. Otherwise None (revoke the active token if any, then
    hide)."""
    if is_operator:
        return RefusDomaine(
            409, "operateur_non_retirable",
            why="The operator is not a machine: retiring it would cut off "
                "administration.",
            what_to_do="Do not retire it. Revoking its token, if truly needed, "
                       "is still POST /v2/admin/machines/{name}/revoke.",
            machine=name)
    if retired_at is not None:
        return RefusDomaine(
            409, "deja_retire",
            why=f"`{name}` is already retired (since {retired_at}).",
            what_to_do="Nothing to do. To see it again: GET /v2/admin/machines?retired=true.",
            machine=name, retired_at=retired_at)
    return None


def merge_refusal(
    source: dict,
    target: dict,
) -> Optional[RefusDomaine]:
    """Validates a machine merge ('source is actually target') before any write.

    Merging an already-retired duplicate into an active target is allowed so
    historical presences and ignored repositories can be consolidated cleanly.
    """
    src_name = source["name"]
    tgt_name = target["name"]
    if source["id"] == target["id"]:
        return RefusDomaine(
            422, "champ_invalide",
            why=f"Cannot merge machine `{src_name}` into itself.",
            what_to_do="Choose another active machine of the same kind as target.",
            machine=src_name,
        )
    if source.get("is_operator") or target.get("is_operator"):
        return RefusDomaine(
            409, "operator_not_mergeable",
            why="The operator cannot be merged with a machine.",
            what_to_do="Select two regular machines instead.",
            machine=src_name,
        )
    if source.get("kind") != target.get("kind"):
        return RefusDomaine(
            409, "type_different",
            why=f"`{src_name}` ({source.get('kind')}) and `{tgt_name}` ({target.get('kind')}) do not have the same kind.",
            what_to_do="Merge two entries of the same kind.",
            machine=src_name,
        )
    if target.get("retired_at") is not None:
        return RefusDomaine(
            409, "machine_retired",
            why=f"Target machine `{tgt_name}` is retired and cannot receive a merge.",
            what_to_do="Merge into the active machine entry instead.",
            machine=tgt_name,
        )
    if source.get("merged_into_machine_id") is not None:
        return RefusDomaine(
            409, "already_merged",
            why=f"`{src_name}` has already been merged into another machine.",
            what_to_do="Nothing to do.",
            machine=src_name,
        )
    return None
