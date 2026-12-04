"""Explicit pagination (§2.1 of the design).

Parameters: `limit` (default and ceiling in configuration, 50 and 200) and
`after` (opaque cursor). The response carries the body
`{"items", "total", "has_more", "next_cursor"}` AND the headers
`X-Total-Count`, `X-Has-More`, `X-Next-Cursor` (exposed in CORS): an agent doing
`curl` without `-i` still sees that pages remain.

The cursor is opaque to the client. Chronological lists (messages, breadcrumbs)
use an identifier; a list without a natural order (aggregated refusals) uses an
offset, through `offset_page`.
"""

from dataclasses import dataclass
from typing import Optional

from fastapi import Query, Request, Response

from . import context
from .errors import AgoraError, champ_invalide, field

HEADERS = ["X-Total-Count", "X-Has-More", "X-Next-Cursor"]


@dataclass
class PageParams:
    limit: int
    after: Optional[str]
    before: Optional[str]


def page_params(request: Request,
                limit: Optional[int] = Query(
                    None, description="Taille de page ; défaut et plafond en "
                    "configuration (50 et 200)"),
                after: Optional[str] = Query(
                    None, description="Curseur opaque de la page précédente "
                    "(`next_cursor`)"),
                before: Optional[str] = Query(None)) -> PageParams:
    """FastAPI dependency. A `limit` out of bounds is refused (422), not
    trimmed: silently lowering it is already truncating without saying so."""
    cfg = context.current().pagination
    if limit is None:
        limit = cfg.default_limit
    elif not (1 <= limit <= cfg.max_limit):
        problem = f"must be between 1 and {cfg.max_limit} (received: {limit})"
        raise champ_invalide(why=f"limit: {problem}",
                             what_to_do="Fix the parameter and retry the request.",
                             fields=field("limit", problem))
    return PageParams(limit=limit, after=after, before=before)


def decode_id_cursor(raw: Optional[str], error: AgoraError) -> Optional[int]:
    """An opaque numeric cursor (increasing id), for chronological lists: None
    if `raw` is absent, the integer otherwise. `error` (already built by the
    caller, its text varies from route to route) is raised if `raw` is not an
    id."""
    if raw is None:
        return None
    if not raw.isdigit():
        raise error
    return int(raw)


def page(response: Response, items: list, total: int, has_more: bool,
         next_cursor: Optional[str]) -> dict:
    """Sets the headers and returns the paginated body."""
    response.headers["X-Total-Count"] = str(total)
    response.headers["X-Has-More"] = "true" if has_more else "false"
    response.headers["X-Next-Cursor"] = next_cursor or ""
    return {"items": items, "total": total, "has_more": has_more, "next_cursor": next_cursor}


def decode_offset(after: Optional[str]) -> int:
    """Offset cursor: `o<n>`. Opaque to the client, which returns it as is."""
    if after is None:
        return 0
    if not (after.startswith("o") and after[1:].isdigit()):
        problem = "unknown cursor: return the received `next_cursor` as-is"
        raise champ_invalide(why=f"after: {problem}",
                             what_to_do="Fix the parameter and retry the request.",
                             fields=field("after", problem))
    return int(after[1:])


def offset_page(response: Response, items: list, total: int, offset: int) -> dict:
    end = offset + len(items)
    has_more = end < total
    return page(response, items, total, has_more, f"o{end}" if has_more else None)
