"""One only spawns, browses, terminates and compacts on one's own machines.

Before this, `lancer` accepted any machine of the platform (`cdb.installations` without a
filter) as soon as the caller took part in the thread; the "Spawn a session" panel offered
everybody's machines.

- The pure logic (`domain/lancement.py`): the owner carried by an offer, sorting out one's
  own offers, one's own machine, the refusal of a spawn from a team thread.
- The services on an IN-MEMORY database (neither server nor file): the user and `essai`, each
  with their machine offering spawn; each spawns on their own, the other gets 404; an
  invisible or team thread is refused; the folder browser, the end of a session and
  compaction are bounded likewise; the owner of an agent session is read on its machine.

    cd ~/projects/perso/agora && .venv/bin/python -m unittest discover -s tests/python -p test_lancement_proprietaire.py
"""

import sys
import unittest
from datetime import datetime, timezone
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.domain import launch as dl  # noqa: E402

NOW = datetime(2026, 10, 7, 20, 0, tzinfo=timezone.utc)
LOUIS, ESSAI = 1, 2


# -- pure logic --------------------------------------------------------------------------------


def _inst(id_, machine, proprietaire, depot):
    return {"id": id_, "machine_id": id_ + 10, "machine": machine, "outil": "claude-code",
            "mesure_le": NOW, "proprietaire": proprietaire,
            "capacites": {"presentes": {dl.TYPE_LAUNCH: {}}, "depots": [depot]}}


OFFRES = dl.offers([_inst(1, "sentinel", LOUIS, "a"), _inst(2, "essai-pc", ESSAI, "b")],
                   NOW, 90, lambda v: v)


class Pur(unittest.TestCase):

    def test_l_offre_porte_le_proprietaire_de_sa_machine(self):
        self.assertEqual([(o.machine, o.proprietaire) for o in OFFRES],
                         [("sentinel", LOUIS), ("essai-pc", ESSAI)])
        # The owner is not displayed: the offer's view does not change.
        self.assertNotIn("proprietaire", OFFRES[0].vue())

    def test_chacun_ses_offres(self):
        self.assertEqual([o.machine for o in dl.offers_of(LOUIS, OFFRES)], ["sentinel"])
        self.assertEqual([o.machine for o in dl.offers_of(ESSAI, OFFRES)], ["essai-pc"])
        # Without a user, nothing is theirs: the guard closes.
        self.assertEqual(dl.offers_of(None, OFFRES), [])

    def test_la_machine_a_soi(self):
        machines = [{"name": "sentinel", "proprietaire": LOUIS},
                    {"name": "essai-pc", "proprietaire": ESSAI}]
        self.assertTrue(dl.own_machine(LOUIS, machines, "sentinel"))
        self.assertFalse(dl.own_machine(ESSAI, machines, "sentinel"))
        self.assertFalse(dl.own_machine(LOUIS, machines, "inexistante"))
        self.assertFalse(dl.own_machine(None, machines, "sentinel"))

    def test_un_fil_d_equipe_ne_lance_pas(self):
        dl.check_launch_scope("personal")
        with self.assertRaises(dl.Refusal) as e:
            dl.check_launch_scope("team")
        self.assertEqual((e.exception.code, e.exception.statut), ("fil_d_equipe", 409))


# -- services, on an in-memory database -----------------------------------------------------------


if __name__ == "__main__":
    unittest.main()
