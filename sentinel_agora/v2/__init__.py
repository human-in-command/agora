"""Agora v2. The v1 code has been removed from the package. Entry point:
`python -m sentinel_agora.v2`.
"""

import os

VERSION = (os.environ.get("AGORA_VERSION") or "0.1.2").strip().lstrip("v") or "0.1.2"
