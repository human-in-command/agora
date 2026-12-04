"""The leftovers of part M8, before the first real second user.

1. `comptes_alias`: its primary key was on the account key alone. Two users who each have a
   machine with the same name have the same local key (`claude:machine:<machine>`): the second
   one's attachment overwrote the first one's alias (`ON CONFLICT(cle)`). v41 -> v42
   migration: the table rebuilt, key (owner_user_id, cle), each alias's owner being that of
   the account it targets.
2. `admin agent` searched the machine by its name alone: a machine with the same name at
   another user could receive the identity.
3. `_lancer_dans` (invitation or new thread that spawns a session) called `lancer` without
   `user_id`: the operator, which is not an identity, acted on behalf of nobody (404).

Neither server, nor network, nor database.

    cd ~/projects/perso/agora && .venv/bin/python -m unittest discover -s tests/python -p test_restes_m8.py
"""

import asyncio
import sys
import unittest
from pathlib import Path
from types import SimpleNamespace


sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2 import actor as acteur_mod
from sentinel_agora.v2.services.thread_actions import composition  # noqa: E402

LOUIS, ESSAI = 1, 2


def _run(coro):
    return asyncio.run(coro)


# -- 1. v41 -> v42 migration --------------------------------------------------------------------


# -- 1. attach: the same local key at two users -------------------------------------------------


# -- 2. admin agent: the machine at its owner ---------------------------------------------------


# -- 3. _lancer_dans on behalf of the operator's user -------------------------------------------


class LancerDansParOperateur(unittest.TestCase):

    def test_l_operateur_porte_son_utilisateur(self):
        op = acteur_mod.from_operator(SimpleNamespace(machine="interface", user_id=ESSAI))
        self.assertEqual((op.kind, op.agent_id, op.user_id), ("operateur", None, ESSAI))
        without_value = acteur_mod.from_operator(SimpleNamespace(machine="operateur"))
        self.assertIsNone(without_value.user_id)

    def test_lancer_recoit_l_utilisateur(self):
        recu = {}

        async def faux_lancer(db, config, acteur, tid, data, *, user_id=None):
            recu.update(tid=tid, machine=data["machine"], user_id=user_id)
            return {"etat": "demandee"}

        orig = composition.launch.start_launch
        composition.launch.start_launch = faux_lancer
        try:
            op = acteur_mod.from_operator(SimpleNamespace(machine="interface", user_id=ESSAI))
            cible = SimpleNamespace(machine="essai-pc", agent_type="claude-code", repo="depot")
            _run(composition._launch_within(None, None, op, 5, cible, True))
        finally:
            composition.launch.start_launch = orig
        self.assertEqual(recu, {"tid": 5, "machine": "essai-pc", "user_id": ESSAI})


if __name__ == "__main__":
    unittest.main()
