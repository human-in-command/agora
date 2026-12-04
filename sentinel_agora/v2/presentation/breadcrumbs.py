"""The text rendering of a breadcrumb entry (§1.5 and §2.7). The pure
constants and functions live in `domain.ariane` (so `db/` and `domain/` do not
depend on presentation) and are re-exported here identically."""

from ..domain.breadcrumbs import (  # noqa: F401
    ARIANE_LINE_MAX,
    SUBJECT_ELLIPSIS,
    ariane_line,
    thread_link,
)
