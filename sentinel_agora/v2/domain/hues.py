"""A session's tint in a thread: that of its repository in the Network view.
The thread sheet carries `teintes`: the user's repository slots (`repo_colors`),
their free colours (`couleurs`, which win over the slot) and the handoff links
(successor -> session handed off); the front end (`static/js/teintes-pur.js`)
derives the tint and shades. Nothing of someone else's: no slot, link or
repository of another owner. Pure."""

from __future__ import annotations

from typing import Iterable, Mapping, Optional


def vue(slots: Optional[Mapping], links: Optional[Iterable[Mapping]],
        colors: Optional[Mapping] = None) -> dict:
    """`{"cases": {repo: slot}, "couleurs": {repo: "#rrggbb"}, "releves":
    {successor_code: {"de": handed_off_code, "repo": repo_of_the_handed_off}}}`.
    A repository without name or whole slot, a colour that is not a string, a
    link without both codes: discarded."""
    return {
        "cases": {r: c for r, c in (slots or {}).items()
                  if r and isinstance(c, int) and not isinstance(c, bool)},
        "couleurs": {r: c for r, c in (colors or {}).items() if r and isinstance(c, str)},
        "releves": {l["releve_code"]: {"de": l["de_code"], "repo": l.get("de_repo")}
                    for l in (links or ()) if l.get("releve_code") and l.get("de_code")},
    }


def pour(user_id: Optional[int], slots: Optional[Mapping],
         links: Optional[Iterable[Mapping]], colors: Optional[Mapping] = None) -> dict:
    """`vue` for reader `user_id`: without one, nothing; only their links
    (`proprietaire` of the handoff). The slots and colours read are already
    theirs."""
    if user_id is None:
        return vue({}, [])
    return vue(slots, [l for l in (links or ()) if l.get("proprietaire") == user_id], colors)
