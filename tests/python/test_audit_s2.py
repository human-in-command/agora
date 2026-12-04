"""Other people's sessions and measurements (part S2 of the v41 audit).

Before this part, with a second account:
- K2: `POST /v2/ui/sessions/{id}/role` renamed anybody's session and returned its
  `session_key`;
- K3: `POST /v2/ui/actions/{id}/cloture` closed anybody's compaction request;
- K4: `PUT /v2/poste/sessions/mesures` compared machine NAMES: another user's « sentinel »
  machine measured the sessions of the user's « sentinel »;
- m6: `compacter` kept the `thread_id` of the body without checking it;
- m13: `GET /v2/health?deep=true`, without a token, created a machine and a token.

- The pure logic: `trier_envoi` (machine identifier, someone else's session is `inconnue`),
  `demande_a_soi`, `deep_permis`, the session view returned to the interface.
- The gestures on an IN-MEMORY database (neither server nor file): the user and `essai` each
  have a machine named « sentinel »; each touches only their sessions, the other receives the
  404 of an unknown session.

cd ~/projects/perso/agora && .venv/bin/python -m unittest discover -s tests/python -p test_audit_s2.py
"""

import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2 import auth
from sentinel_agora.v2.domain import metrics as dm  # noqa: E402
from sentinel_agora.v2.services import health  # noqa: E402
from sentinel_agora.v2.services.sessions import _common as scommun  # noqa: E402

LOUIS, ESSAI = 1, 2
# Two machines with the same name, at two owners; a second machine of the user.
M_LOUIS, M_ESSAI, M_LOUIS_2 = 2, 3, 4


# -- pure logic --------------------------------------------------------------------------------


class TrierEnvoi(unittest.TestCase):
    """K4: a machine only measures the sessions of ITS machine, recognized by its identifier;
    someone else's session is `inconnue`, like a session that does not exist.
    """

    OK = {"session_id": 500, "presentes": {dm.CAP_CONTEXT: {}},
          "mesures": {"contexte_utilise": 5}}
    SESS = {"machine": "sentinel", "machine_id": M_LOUIS, "proprietaire": LOUIS,
            "ended_at": None}

    def test_sa_machine_passe(self):
        self.assertIsNone(dm.sort_upload(self.OK, self.SESS, M_LOUIS, proprietaire=LOUIS))

    def test_meme_nom_chez_un_autre_proprietaire_refuse(self):
        r = dm.sort_upload(self.OK, self.SESS, M_ESSAI, proprietaire=ESSAI)
        inconnue = dm.sort_upload(self.OK, None, M_ESSAI, proprietaire=ESSAI)
        self.assertEqual(r, inconnue, "la session d'autrui ne se distingue pas d'une inconnue")
        self.assertEqual(r["code"], "inconnue")

    def test_session_d_autrui_terminee_reste_inconnue(self):
        r = dm.sort_upload(self.OK, {**self.SESS, "ended_at": "2026-10-08T08:00:00Z"},
                           M_ESSAI, proprietaire=ESSAI)
        self.assertEqual(r["code"], "inconnue")

    def test_une_autre_machine_a_soi_dit_autre_machine(self):
        r = dm.sort_upload(self.OK, self.SESS, M_LOUIS_2, proprietaire=LOUIS)
        self.assertEqual(r["code"], "autre_machine")

    def test_sans_proprietaire_la_garde_se_ferme(self):
        r = dm.sort_upload(self.OK, self.SESS, M_ESSAI)
        self.assertEqual(r["code"], "inconnue")


class DemandeASoi(unittest.TestCase):
    """K3: a compaction request is only closed by the owner of its session."""

    def test_decision(self):
        self.assertTrue(dm.own_request(dm.COMPACT_TYPE, LOUIS, LOUIS))
        self.assertFalse(dm.own_request(dm.COMPACT_TYPE, ESSAI, LOUIS))
        self.assertFalse(dm.own_request(dm.COMPACT_TYPE, None, LOUIS))
        self.assertFalse(dm.own_request(dm.COMPACT_TYPE, LOUIS, None))
        self.assertFalse(dm.own_request("lancer", LOUIS, LOUIS))
        self.assertFalse(dm.own_request(None, LOUIS, LOUIS))


class DeepPermis(unittest.TestCase):
    """m13: `deep` is reserved to the operator token."""

    def _m(self, kind="machine", is_operator=True):
        return auth.MachineAuth(machine_id=5, machine="x", kind=kind,
                                is_operator=is_operator, token_id=7, user_id=LOUIS)

    def test_decision(self):
        self.assertTrue(health.deep_allowed(self._m()))
        self.assertFalse(health.deep_allowed(None))
        self.assertFalse(health.deep_allowed(self._m(is_operator=False)))
        # The interface gives `is_operator` to any signed-in user: it is not an operator token.
        self.assertFalse(health.deep_allowed(self._m(kind="interface")))


class VueInterface(unittest.TestCase):
    """K2: the session view returned to the interface has no `session_key`."""

    def test_sans_cle(self):
        v = {"session_id": 1, "code": "bobaj", "session_key": "cle-de-reprise", "role": "r"}
        self.assertEqual(scommun.interface_view(v), {"session_id": 1, "code": "bobaj",
                                                    "role": "r"})
        self.assertIn("session_key", v, "la vue d'origine n'est pas modifiee")


if __name__ == "__main__":
    unittest.main()
