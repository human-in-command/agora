"""The presence of a guest of the gateway.

What the human sees of a guest, instead of a session's info (no tokens: a guest
declares none): whether it is listening, when it last called, at what pace, and
how far it has read. Pure.

- `ecoute`: a long poll is open right now;
- `actif`: a call less than `ACTIF_S` ago;
- `vu`: a call less than `MUET_S` ago;
- `muet`: nothing since: computer off, agent stopped, or a "turn-based" agent
  waiting to be relaunched;
- `jamais`: the code has not been used yet.
"""

from __future__ import annotations

from typing import Optional

from .. import clock

ACTIVE_S = 120
SILENT_S = 15 * 60


def presence(seen_at: Optional[str], appel_prec: Optional[str], is_listening: bool,
             read_up_to: Optional[int], now_value: str) -> dict:
    """{etat, depuis_s (since the last call), rythme_s (between the last two
    calls, None if only one), lu_jusqu}."""
    if not seen_at:
        return {"etat": "jamais", "depuis_s": None, "rythme_s": None, "lu_jusqu": read_up_to}
    now = clock.parse(now_value)
    depuis = max(0.0, (now - clock.parse(seen_at)).total_seconds())
    pace = None
    if appel_prec:
        pace = max(0.0, (clock.parse(seen_at) - clock.parse(appel_prec)).total_seconds())
    if is_listening:
        etat = "ecoute"
    elif depuis < ACTIVE_S:
        etat = "actif"
    elif depuis < SILENT_S:
        etat = "vu"
    else:
        etat = "muet"
    return {"etat": etat, "depuis_s": round(depuis), "rythme_s": None if pace is None else round(pace),
            "lu_jusqu": read_up_to}
