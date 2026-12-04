"""The brief is the first message of the thread.

The user's decision. The brief only lived in the spawned session's instruction: the thread
did not keep what had been asked of it. From now on `lancer._ecrire` deposits it in the
originating thread, right after the `lancement` line, in the same transaction as the action:

- signed by the requester (the spawning session, or the interface's human), with a one-line
  summary; no conduct reminder;
- its number goes into the action's parameters (`brief_msg`): the instruction quotes it, the
  connector uses it to resend a cut-off brief;
- the spawned session does not receive it a second time: neither pushed (its inbox cursor
  starts from the last message at its declaration), nor counted as unread by its sheet
  (`services/accueil.vue_threads`).

The « Finir » line of the sheet (part C), read from the database: the thread and the
requester come from the birth (`services/accueil._naissance`).

An in-memory database, no server (the harness of `test_naissance_69.py`).

    ~/projects/perso/agora/.venv/bin/python -m unittest discover -s tests/python -p test_brief_fil_71.py
"""

import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.domain import launch as dl  # noqa: E402


class Resume(unittest.TestCase):

    def test_borne(self):
        self.assertEqual("Brief de lancement : « r » (zcode, sentinel)",
                         dl.summary_brief("r", "zcode", "sentinel"))
        long_ = dl.summary_brief("r" * 300, "zcode", "sentinel")
        self.assertEqual(dl.SUMMARY_BRIEF_MAX, len(long_))
        self.assertTrue(long_.endswith("…"))


if __name__ == "__main__":
    unittest.main()
