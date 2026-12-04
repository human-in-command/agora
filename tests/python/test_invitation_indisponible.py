"""An agent neither reachable (no open session) nor spawnable (capability
`agora/host.session.spawn` at « non » for its installation) cannot be invited; the interface
greys it out with the reason, the API refuses (422). PURE unit tests: neither database (a
fake in-memory one returns the installations) nor server.
"""

import asyncio
import json
import unittest

from sentinel_agora.v2.domain import capabilities as dc
from sentinel_agora.v2.domain.identity import Target, Identity
from sentinel_agora.v2.errors import AgoraError
from sentinel_agora.v2.services import capabilities as svc

SPAWN = dc.SPAWN
RAISON_ZCODE = ("zcode -p est une tâche bornée, pas une session persistante qui rejoint "
                "un fil")


def inst(iid, machine, outil, presentes=None, absentes=None, contrat=dc.CONTRACT_KEY):
    return {"id": iid, "machine_id": 1, "machine": machine, "outil": outil, "version": "1",
            "compte_id": None, "mesure_le": None,
            "capacites": {"contrat": contrat, "presentes": presentes or {},
                          "absentes": absentes or {}}}


INSTALLATIONS = [
    inst(1, "sentinel", "claude-code", presentes={SPAWN: {"via": "tmux"}}),
    inst(2, "sentinel", "zcode", absentes={SPAWN: RAISON_ZCODE}),
    inst(3, "vieux", "claude-code", presentes={SPAWN: {}}, contrat=None),
]


def cible(name, outil, machine="sentinel", session_id=None):
    """A resolved target (`domain.identity.Cible`)."""
    return Target(Identity(name, machine, outil), session_id, agent_id=1)


class FausseBase:
    """`fetchall` returns the installations (the only read of the refusal); the JSON is stored as
    text as in the database.
    """

    def __init__(self):
        self.lectures = 0

    async def fetchall(self, sql, *a):
        self.lectures += 1
        return [{**i, "capacites": json.dumps(i["capacites"])} for i in INSTALLATIONS]


def refus(targets):
    db = FausseBase()
    try:
        asyncio.run(svc.refuse_unavailable(db, targets, 35))
    except AgoraError as e:
        return e, db
    return None, db


class Domaine(unittest.TestCase):

    def setUp(self):
        self.voc = svc.vocabulary_value()

    def etat(self, i):
        return dc.installation_state(self.voc, SPAWN, svc.installation_from_row(i))

    def test_etat_selon_la_declaration(self):
        self.assertTrue(self.etat(INSTALLATIONS[0]).oui)
        e = self.etat(INSTALLATIONS[1])
        self.assertFalse(e.oui)
        self.assertEqual(e.raison, RAISON_ZCODE)

    def test_rien_declare_vaut_non(self):
        e = dc.installation_state(self.voc, SPAWN, None)
        self.assertFalse(e.oui)
        self.assertIn("non déclarée", e.raison)

    def test_contrat_ancien_vaut_non(self):
        self.assertFalse(self.etat(INSTALLATIONS[2]).oui)

    def test_capacite_hors_portee_ou_inconnue(self):
        self.assertIsNone(dc.installation_state(self.voc, dc.WAKEUP, None))   # session scope
        self.assertIsNone(dc.installation_state(self.voc, "agora/x.y", None))

    def test_indisponible(self):
        non = self.etat(INSTALLATIONS[1])
        oui = self.etat(INSTALLATIONS[0])
        r = dc.unavailable("zcode", "zcode", "sentinel", sessionless=True, spawn=non)
        self.assertEqual(r, "aucune session ouverte, et zcode ne peut pas être lancé par Agora "
                            "sur sentinel : " + RAISON_ZCODE)
        # An open session, a spawnable tool, a human: can be invited.
        self.assertIsNone(dc.unavailable("zcode", "zcode", "sentinel", sessionless=False,
                                          spawn=non))
        self.assertIsNone(dc.unavailable("claude-code", "claude-code", "sentinel",
                                          sessionless=True, spawn=oui))
        self.assertIsNone(dc.unavailable("humain", "humain", "sentinel", sessionless=True,
                                          spawn=None))
        self.assertIsNone(dc.unavailable("application", "application", "sentinel",
                                          sessionless=True, spawn=None))
        # Capability absent from the vocabulary: « non », never a default yes.
        self.assertIn("absente du vocabulaire",
                      dc.unavailable("zcode", "zcode", "s", sessionless=True, spawn=None))


class Candidat(unittest.TestCase):
    """The `indisponible` field of an agent candidate (without an open session)."""

    INST = {i["id"]: i for i in INSTALLATIONS}

    def test_zcode_grise_avec_la_raison(self):
        r = svc.unavailable("zcode", "sentinel", self.INST, True)
        self.assertIn(RAISON_ZCODE, r)

    def test_claude_reste_selectionnable(self):
        self.assertIsNone(svc.unavailable("claude-code", "sentinel", self.INST, True))

    def test_outil_sans_installation_declaree(self):
        r = svc.unavailable("codex", "sentinel", self.INST, True)
        self.assertIn("aucun connecteur ne déclare cet outil sur ce poste", r)

    def test_meme_outil_autre_machine(self):
        # The declaration of ITS machine counts: claude-code on « vieux » (older contract) cannot be
        # spawned.
        self.assertIsNotNone(svc.unavailable("claude-code", "vieux", self.INST, True))


class Refus(unittest.TestCase):

    def test_refuse_ni_joignable_ni_lancable(self):
        e, _ = refus([cible("sentinel-control-zcode", "zcode")])
        self.assertIsNotNone(e)
        self.assertEqual(e.status, 422)
        self.assertEqual(e.body["error"], "ni_joignable_ni_lancable")
        self.assertIn("sentinel-control-zcode@sentinel is neither reachable nor spawnable",
                      e.body["why"])
        self.assertIn(RAISON_ZCODE, e.body["why"])
        self.assertTrue(e.body["what_to_do"])
        self.assertEqual(e.body["agent"], "sentinel-control-zcode@sentinel")
        self.assertEqual(e.body["thread_id"], 35)

    def test_accepte_claude_lancable(self):
        e, _ = refus([cible("sentinel-control-claude", "claude-code")])
        self.assertIsNone(e)

    def test_accepte_session_ouverte_meme_non_lancable(self):
        e, db = refus([cible("sentinel-control-zcode", "zcode", session_id=12)])
        self.assertIsNone(e)
        self.assertEqual(db.lectures, 0)   # nothing to check: no read

    def test_humain_pas_concerne(self):
        e, db = refus([cible("clara", "humain")])
        self.assertIsNone(e)
        self.assertEqual(db.lectures, 0)

    def test_un_seul_suffit_a_refuser(self):
        e, _ = refus([cible("sentinel-control-claude", "claude-code"),
                      cible("sentinel-control-zcode", "zcode")])
        self.assertEqual(e.body["error"], "ni_joignable_ni_lancable")


if __name__ == "__main__":
    unittest.main()
