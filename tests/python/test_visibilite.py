"""Tests of the "visibility" work (doctrine: nothing must be invisible). Neither server, nor
network, nor database. Muting is removed: only the suspended push in the sheet remains, and the
proof that the sheet no longer speaks of muting, even fed with the former fields.

    ~/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_visibilite.py
"""

import sys
import unittest
from datetime import datetime, timezone
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2 import clock
from sentinel_agora.v2.config import Config  # noqa: E402
from sentinel_agora.v2.db import threads
from sentinel_agora.v2.presentation import welcome_sheet  # noqa: E402
from sentinel_agora.v2.routes import messages as mroutes  # noqa: F401,E402


def t(minute: int) -> str:
    """A timestamp in the same format as production, growing with `minute`."""
    return clock.format_dt(datetime(2026, 10, 3, 21, minute, tzinfo=timezone.utc))


# -- the welcome sheet -----------------------------------------------------------------------


def _fiche(threads=None, waiting=None, session=None, acces="api"):
    """A minimal sheet, as the route passes it to the text rendering: the pattern of
    test_welcome.fiche_data, with the fields of the visibility work.
    """
    return {
        "identity": {"handle": "glou", "agent_type": "claude", "repo": "mon-repo"},
        "session": {"id": 9, "code": "nouvelle", "role": None,
                    "wake_mode": "sondage", "relaunch_of": None,
                    "relaunch_state": "sans_objet", "relaunch_of_code": None,
                    **(session or {})},
        "threads": {"items": [], "total": 0, "others": [], "others_total": 0,
                    "hidden": 0, "more": False, "unread": [], "unread_messages": 0,
                    "unread_threads": 0, **(threads or {})},
        "waiting": {"requests": 0, "inbox": 0, "unread_messages": 0,
                    "unread_threads": 0, **(waiting or {})},
        "question_humain": {"handle": "clara@sentinel"},
        "inbox_pending": 0,
        "requests": {"items": [], "total": 0, "more": False},
        "ariane": {"items": [], "total": 0, "more": False},
        "rules": ["une regle de conduite"],
        "commandes": "",
        "base_url": "http://127.0.0.1:8095",
        "acces": acces,
    }


class RenduDeLaFiche(unittest.TestCase):
    """The sheet text (pure, without database): the suspended push with its resume command; no more
    muting.
    """

    def test_poussee_suspendue(self):
        d = _fiche(session={"push_paused_at": clock.now()})
        texte = welcome_sheet.text(d)
        ligne = [l for l in texte.splitlines() if "push delivery is suspended" in l]
        self.assertEqual(len(ligne), 1)
        self.assertIn("nothing is dropped off in your session while it holds", ligne[0])
        self.assertIn('{"push_paused": false} lifts it', ligne[0])
        self.assertIn("agora resume lifts it",
                      welcome_sheet.text(_fiche(session={"push_paused_at": clock.now()}),
                                 False, "commande"))

    def test_sans_pause_rien(self):
        self.assertNotIn("suspendue", welcome_sheet.text(_fiche()))

    def test_plus_de_sourdine_meme_nourrie_des_champs_d_avant(self):
        # proof by the negative: the fields the sheet rendered (muted threads, their unread) are no
        # longer displayed.
        d = _fiche(threads={"sourdines": [{"id": 77, "subject": "Le fil fondateur",
                                           "non_lus": 9}]},
                   waiting={"sourdine_unread_messages": 9, "sourdine_unread_threads": 1})
        for acces in ("api", "commande"):
            texte = welcome_sheet.text(d, False, acces)
            self.assertNotIn("sourdine", texte)
            self.assertNotIn("/mute", texte)


if __name__ == "__main__":
    unittest.main()


# -- 6. life lines without a turn are not delivered --------------------------------------------
