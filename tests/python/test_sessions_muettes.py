"""The rule of silent sessions (`domain/silent_sessions`), a pure function: neither database nor
server. A session is silent when its last message, the user's last message in the thread, its
entry and its start are all more than 30 min old; push paused or open question to the user:
discarded.
"""

import sys
import unittest
from datetime import datetime, timedelta, timezone
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2 import clock  # noqa: E402
from sentinel_agora.v2.domain.silent_sessions import silent_session_list  # noqa: E402

NOW = datetime(2026, 10, 1, 12, 0, tzinfo=timezone.utc)


def il_y_a(minutes):
    return None if minutes is None else clock.format_dt(NOW - timedelta(minutes=minutes))


def ligne(tid, sid, last=None, humain=None, entree=600, demarrage=600,
          pause=False, attend=False):
    return {"thread_id": tid, "subject": f"fil {tid}", "session_id": sid,
            "code": f"cod{sid:02d}", "role": None, "name": "depot-claude",
            "machine": "sentinel", "started_at": il_y_a(demarrage),
            "joined_at": il_y_a(entree), "dernier_message_at": il_y_a(last),
            "dernier_humain_at": il_y_a(humain),
            "push_paused_at": il_y_a(1) if pause else None,
            "attend_humain": 1 if attend else 0, "presence": None, "pulse_state": None}


class SessionsMuettes(unittest.TestCase):

    def test_regle(self):
        rows = [
            ligne(1, 1, last=45),              # silent 45 min
            ligne(1, 2, last=10),              # spoke 10 min ago
            ligne(2, 3, last=None, entree=20), # just entered: not silent
            ligne(3, 4, last=90, humain=5),    # the user has just spoken in the thread
            ligne(4, 5, last=120, pause=True), # push paused: cannot be woken
            ligne(5, 6, last=120, attend=True),# waiting for the user's answer
            ligne(6, 7, last=200),             # the most silent: its thread first
            ligne(6, 8, last=None),            # never wrote, entered 10 h ago
        ]
        out = silent_session_list(rows, NOW, 30)
        self.assertEqual([f.thread_id for f in out], [6, 1])
        self.assertEqual([s.session_id for s in out[0].sessions], [8, 7])
        self.assertEqual(out[1].sessions[0].muette_min, 45)
        self.assertEqual(out[1].sessions[0].adresse, "depot-claude@sentinel#cod01")

    def test_seuil_exact_et_negatif(self):
        self.assertEqual(len(silent_session_list([ligne(1, 1, last=30)], NOW, 30)), 1)
        self.assertEqual(silent_session_list([ligne(1, 1, last=29)], NOW, 30), [])


if __name__ == "__main__":
    unittest.main()
