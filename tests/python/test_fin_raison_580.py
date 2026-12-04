"""A session detached by its connector says why in its threads (« X a quitte le fil : session
terminee (premier tour fini sans conversation Cursor a reprendre) »), so that the human sees
it. The reason of `DELETE /v2/sessions/<n>` goes to the removal line; bounded to one line.
Pure: text, decision, and the passing of the reason (simulated database).
"""

import asyncio
import sys
import unittest
from pathlib import Path
from unittest.mock import AsyncMock, patch

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.domain import events as ev  # noqa: E402
from sentinel_agora.v2.domain.thread_rules import decide_session_end  # noqa: E402
from sentinel_agora.v2.services.sessions import cycle  # noqa: E402


class Texte(unittest.TestCase):

    def test_avec_raison(self):
        d = decide_session_end("cursor#lacos", None, False,
                                raison="premier tour fini sans conversation Cursor à reprendre")
        self.assertEqual(d["raison"], "premier tour fini sans conversation Cursor à reprendre")
        self.assertEqual(ev.texte("retrait", d),
                         "cursor#lacos left the thread: session ended (premier tour fini "
                         "sans conversation Cursor à reprendre)")

    def test_sans_raison_inchange(self):
        d = decide_session_end("cursor#lacos", "clara", True)
        self.assertNotIn("raison", d)
        self.assertEqual(ev.texte("retrait", d),
                         "cursor#lacos left the thread: session ended; creator role passes to "
                         "clara; held the mandate, which is lifted")

    def test_raison_une_ligne_bornee(self):
        d = decide_session_end("x", None, False, raison="  a\nb  " + "c" * 300)
        self.assertNotIn("\n", d["raison"])
        self.assertLessEqual(len(d["raison"]), 200)
        self.assertIsNone(decide_session_end("x", None, False, raison="   ").get("raison"))


class Detacher(unittest.TestCase):

    def test_le_motif_va_aux_fils(self):
        fin = AsyncMock(return_value=[])
        with patch.object(cycle.identities, "detach", AsyncMock()), \
                patch.object(cycle.identities, "get_session", AsyncMock(return_value=None)), \
                patch.object(cycle, "wakeup_of", AsyncMock(return_value=None)), \
                patch.object(cycle, "session_view", lambda *a: {}), \
                patch.object(cycle.threads_svc, "end_of_sessions", fin):
            v = asyncio.run(cycle.detach_session(object(), type("C", (), {"pulse": type("P", (), {"window_s": 1})})(),
                                           226, "premier tour fini"))
        fin.assert_awaited_once()
        self.assertEqual(fin.await_args.kwargs.get("raison"), "premier tour fini")
        self.assertEqual(v["reason"], "premier tour fini")


if __name__ == "__main__":
    unittest.main()
