"""The JSON of large polled reads, without `jsonable_encoder`.

A route returning a dict has FastAPI walk it entirely before serializing it: for
the thread list (290 KiB, 125,000 values), a third of the request time, on the
event loop. `directe` serializes in one go, like `JSONResponse` (same bytes); a
value `json` does not know goes back through `jsonable_encoder`.
"""

import json
from typing import Optional

from fastapi import Response
from fastapi.encoders import jsonable_encoder


def direct(body_text, response: Optional[Response] = None) -> Response:
    """`response`: the one the route received, for its headers (pagination)."""
    return Response(
        json.dumps(body_text, ensure_ascii=False, allow_nan=False, separators=(",", ":"),
                   default=jsonable_encoder).encode("utf-8"),
        media_type="application/json",
        headers=dict(response.headers) if response is not None else None)
