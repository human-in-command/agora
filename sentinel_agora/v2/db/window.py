"""The window of an id-cursor list (documents, attachments)."""

from typing import Optional


def window_id(after: Optional[int], recent: bool) -> tuple[str, str, int]:
    """(comparator, direction, bound) of a page. Increasing by default (ids
    greater than the cursor); `recent`: most recent first (ids smaller than the
    cursor, which is the id of the last returned), without a cursor from the
    largest.
    """
    if recent:
        return "<", "DESC", after if after is not None else 2 ** 62
    return ">", "ASC", after if after is not None else 0
