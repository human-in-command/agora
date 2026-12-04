"""Tolerant JSON decoding, shared between the modules of this package.

Private: no caller outside `db/capabilities/` touches it directly.
"""

from __future__ import annotations

import json
from typing import Optional


def decode_json(v: Optional[str]) -> Optional[dict]:
    if not v:
        return None
    try:
        d = json.loads(v)
    except ValueError:
        return None
    return d if isinstance(d, dict) else None
