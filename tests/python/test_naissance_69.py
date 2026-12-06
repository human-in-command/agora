"""Part 2: the birth before the sheet.

The sheet left at the session's declaration, and the server only attached a spawned session
to its spawn afterwards, through the conversation key that the machine only returns with the
action's result: a spawned session's sheet told it « nom provisoire », "are you a
relaunch?", « fils frais : aucun ». From now on:

- the declaration carries `action` (the number of the spawn action, which the connector knows
  before the key); if the action gives birth to the session
  (`domain/lancement.raison_naissance`), it is attached right away: role set, entry into the
  originating thread, takeover of the old one for a handoff. Otherwise `action` is ignored,
  and the key does the rest, as before;
- the machine's result (`rendre`) keeps this attachment: a single entry, a single line, a
  single takeover;
- the sheet says the birth (`services/accueil._naissance`);
- the relaunch question has disappeared (the user's decision): a new session never has one,
  the v77 migration moves the remaining `question` ones to `sans_objet`.

An in-memory database, no server: the services are called directly.

    ~/projects/perso/agora/.venv/bin/python -m unittest discover -s tests/python -p test_naissance_69.py
"""

import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.domain import launch as dl  # noqa: E402
from sentinel_agora.v2.domain.action import Action  # noqa: E402

T0 = "2026-10-20T10:00:00Z"
DEPOT = "/p/agora"
CAPACITES = {"presentes": {dl.TYPE_LAUNCH: {}, dl.TYPE_TERMINATE: {}},
             "depots_detail": [{"nom": "agora", "chemin": DEPOT}]}


def _action(**kw) -> Action:
    base = dict(id=1050, type=dl.TYPE_LAUNCH, etat="en_cours", demandeur_kind="agent",
                demandeur_handle="agora-claude@sentinel", profondeur=1, demande_le=T0,
                fini_le=None, cible_installation=1, fil_origine=473,
                parametres={"machine": "sentinel", "outil": "claude-code", "depot": "agora",
                            "dossier": None, "role": "Accueil lot 2"})
    base.update(kw)
    return Action(**base)


INST = {"id": 1, "machine_id": 1, "outil": "claude-code", "capacites": CAPACITES}


class RaisonNaissance(unittest.TestCase):
    """`dl.raison_naissance`, pure: None when the action gives birth to the session, otherwise the
    reason.
    """

    def raison(self, a=None, inst=INST, **kw):
        args = dict(machine_id=1, agent_type="claude-code", cwd=DEPOT)
        args.update(kw)
        return dl.reason_birth(_action() if a is None else a, inst, **args)

    def test_fait_naitre(self):
        self.assertIsNone(self.raison())
        self.assertIsNone(self.raison(cwd=DEPOT + "/poste/internal"))
        self.assertIsNone(self.raison(_action(etat="faite", resultat={"session_key": "k"})))
        par_dossier = _action(parametres={"outil": "claude-code", "dossier": "/p/x/wt"})
        self.assertIsNone(self.raison(par_dossier, cwd="/p/x/wt"))

    def test_ignoree(self):
        cas = {
            "unknown action": dict(a=None, inst=None),
            "not a spawn": dict(a=_action(type=dl.TYPE_TERMINATE)),
            "another machine": dict(inst={**INST, "machine_id": 2}),
            "spawn of zcode": dict(inst={**INST, "outil": "zcode"}),
            "demandee": dict(a=_action(etat="demandee")),
            "echouee": dict(a=_action(etat="echouee")),
            "already attached": dict(a=_action(resultat={"session_id": 99})),
            "outside the spawn directory": dict(cwd="/p/agora-bis"),
            "unknown spawn directory": dict(a=_action(parametres={"depot": "inconnu"})),
        }
        for attendu, kw in cas.items():
            if attendu == "unknown action":
                r = dl.reason_birth(None, None, machine_id=1, agent_type="claude-code",
                                        cwd=DEPOT)
            else:
                r = self.raison(**kw)
            self.assertIsNotNone(r, attendu)
            self.assertIn(attendu, r, attendu)
        self.assertIsNotNone(self.raison(cwd=None))
        self.assertIsNotNone(self.raison(cwd="relatif"))


if __name__ == "__main__":
    unittest.main()
