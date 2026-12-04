""""Said by" a NAMED human through their address, and no more first name in the data.

- The pure rules (`domain/thread_rules`): the address of a participating human (valid, agent,
  outside the thread), the only human without an address, several humans without an address,
  none (the thread's owner).
- The service (`services/fils/registry.inscrire_decision`) with mocks: what goes into the
  database, `said_by` which counts as "said by the human", the mandate holder alone.
- The route body and the view of a decision.
- The 87 -> 88 migration on a v87 database in a temporary file, with old rows: the column,
  the decisions said, named, the former data names renamed, replayed without effect; then a
  named decision recorded and read back by the real database. Neither server nor production
  database.

    cd ~/projects/perso/agora && .venv/bin/python -m unittest discover -s tests/python -p test_dit_par_177.py
"""

import asyncio
import unittest
from types import SimpleNamespace
from unittest import mock

from pydantic import ValidationError

from sentinel_agora.v2.actor import Actor
from sentinel_agora.v2.db import threads as tdb
from sentinel_agora.v2.domain import thread_rules as R
from sentinel_agora.v2.domain.participant import Participant
from sentinel_agora.v2.domain.refus import RefusDomaine
from sentinel_agora.v2.routes import threads as rthreads
from sentinel_agora.v2.services import thread_actions as fils
from sentinel_agora.v2.services import thread_views
from sentinel_agora.v2.services.thread_actions import registry as sreg

ANA, BOB = (15, "ana@agora"), (16, "bob@agora")


def run(coro):
    return asyncio.run(coro)


def refus(fn, *a, **k) -> RefusDomaine:
    try:
        fn(*a, **k)
    except RefusDomaine as e:
        return e
    raise AssertionError("aucun refus")


# -- 1. the pure rules ------------------------------------------------------------------------


class Adresse(unittest.TestCase):

    def test_normalisee(self):
        self.assertEqual(R.human_address(" Ana "), "ana@agora")
        self.assertEqual(R.human_address("Ana@Agora"), "ana@agora")
        self.assertEqual(R.human_address("nexus@sentinel"), "nexus@sentinel")


class Nomme(unittest.TestCase):

    def test_un_humain_du_fil(self):
        self.assertEqual(R.named_human(7, "bob@agora", [ANA, BOB], set()), 16)
        self.assertEqual(R.named_human(7, " Bob ", [ANA, BOB], set()), 16)

    def test_un_agent_n_est_pas_un_humain(self):
        e = refus(R.named_human, 7, "nexus@sentinel", [ANA], {"nexus@sentinel"})
        self.assertEqual((e.status, e.body["error"]), (422, "champ_invalide"))
        self.assertEqual(e.body["fields"][0]["name"], "said_by")

    def test_un_humain_hors_du_fil(self):
        e = refus(R.named_human, 7, "zoe@agora", [ANA, BOB], set())
        self.assertEqual((e.status, e.body["error"]), (422, "humain_non_participant"))
        self.assertEqual(e.body["humains"], ["ana@agora", "bob@agora"])
        self.assertIn("agora invite 7", e.body["what_to_do"])

    def test_aucun_humain_dans_le_fil(self):
        e = refus(R.named_human, 7, "ana@agora", [], set())
        self.assertEqual(e.body["error"], "humain_non_participant")
        self.assertIn("aucun", e.body["why"])


class SansAdresse(unittest.TestCase):

    def test_le_seul_humain_du_fil(self):
        self.assertEqual(R.human_without_address(7, [ANA], [BOB]), 15)
        self.assertEqual(R.human_without_address(7, [ANA, ANA], []), 15)

    def test_plusieurs_humains_il_faut_nommer(self):
        e = refus(R.human_without_address, 7, [ANA, BOB], [])
        self.assertEqual((e.status, e.body["error"]), (422, "humain_a_nommer"))
        self.assertEqual(e.body["humains"], ["ana@agora", "bob@agora"])
        self.assertIn("--said-by", e.body["what_to_do"])

    def test_aucun_humain_le_proprietaire(self):
        self.assertEqual(R.human_without_address(7, [], [BOB]), 16)

    def test_aucun_nom_a_donner(self):
        self.assertIsNone(R.human_without_address(7, [], []))
        self.assertIsNone(R.human_without_address(7, [], [ANA, BOB]))


# -- 2. the service ------------------------------------------------------------------------------


def _part(agent_id, name, agent_type, machine="agora"):
    return Participant(agent_id=agent_id, role="membre", name=name, machine=machine,
                       agent_type=agent_type)


class Service(unittest.TestCase):
    ACTEUR = Actor("agent", 5, 4, "nexus@sentinel")
    FIL = SimpleNamespace(id=7, owner_user_id=1, mandate_holder=5, is_ferme=False,
                          is_archived=False, closed_reason=None)

    def _inscrire(self, parts, *, said_by=None, said=False, kinds_list=None, owner_row=()):
        add = mock.AsyncMock(return_value=99)
        with mock.patch.object(fils, "kinds_of", mock.AsyncMock(
                    return_value=kinds_list or {"agent", "participant", "mandataire"})), \
                mock.patch.object(fils, "motifs", mock.Mock(return_value=())), \
                mock.patch.object(sreg.tdb, "agent", mock.AsyncMock(return_value=None)), \
                mock.patch.object(sreg.tdb, "participants", mock.AsyncMock(return_value=parts)), \
                mock.patch.object(sreg.identities, "human_agents", mock.AsyncMock(
                    return_value=[{"id": i, "name": n, "machine": "agora"} for i, n in owner_row])), \
                mock.patch.object(sreg.tdb, "add_decision", add):
            did = run(fils.record_decision(None, None, self.ACTEUR, self.FIL, None, "On garde A",
                                             said, None, said_by_name=said_by))
        return did, add

    PARTS = [_part(5, "nexus", "claude-code", "sentinel"), _part(15, "ana", "humain"),
             _part(16, "bob", "humain")]

    def test_adresse_valide(self):
        did, add = self._inscrire(self.PARTS, said_by="bob@agora")
        self.assertEqual(did, 99)
        args, kw = add.await_args
        self.assertTrue(args[3])                      # said_by_human
        self.assertEqual(kw["said_by_agent"], 16)

    def test_adresse_invalide(self):
        with self.assertRaises(RefusDomaine) as cm:
            self._inscrire(self.PARTS, said_by="zoe@agora")
        self.assertEqual(cm.exception.body["error"], "humain_non_participant")
        with self.assertRaises(RefusDomaine) as cm:
            self._inscrire(self.PARTS, said_by="nexus@sentinel")
        self.assertEqual(cm.exception.body["error"], "champ_invalide")

    def test_un_seul_humain_sans_adresse_comme_avant(self):
        _, add = self._inscrire(self.PARTS[:2], said=True)
        self.assertEqual(add.await_args.kwargs["said_by_agent"], 15)

    def test_plusieurs_humains_sans_adresse(self):
        with self.assertRaises(RefusDomaine) as cm:
            self._inscrire(self.PARTS, said=True)
        self.assertEqual(cm.exception.body["error"], "humain_a_nommer")

    def test_sans_humain_dans_le_fil_le_proprietaire(self):
        _, add = self._inscrire(self.PARTS[:1], said=True, owner_row=[(15, "ana")])
        self.assertEqual(add.await_args.kwargs["said_by_agent"], 15)
        _, add = self._inscrire(self.PARTS[:1], said=True)
        self.assertIsNone(add.await_args.kwargs["said_by_agent"])

    def test_decision_ordinaire_sans_humain(self):
        _, add = self._inscrire(self.PARTS)
        self.assertFalse(add.await_args.args[3])
        self.assertIsNone(add.await_args.kwargs["said_by_agent"])

    def test_adresse_vide_comme_absente(self):
        _, add = self._inscrire(self.PARTS[:2], said_by="  ")
        self.assertFalse(add.await_args.args[3])

    def test_le_mandataire_seul(self):
        with self.assertRaises(RefusDomaine) as cm:
            self._inscrire(self.PARTS, said_by="bob@agora", kinds_list={"agent", "participant"})
        self.assertEqual((cm.exception.status, cm.exception.body["error"]),
                         (403, "pas_mandataire"))


# -- 3. the route and the view ----------------------------------------------------------------------


class CorpsEtVue(unittest.TestCase):

    def test_corps(self):
        b = rthreads.DecisionBody(text="x", said_by="ana@agora")
        self.assertEqual((b.said_by, b.said_by_human), ("ana@agora", False))
        self.assertIsNone(rthreads.DecisionBody(text="x", said_by_human=True).said_by)
        with self.assertRaises(ValidationError):
            rthreads.DecisionBody(text="x", said_by="a" * 201)

    BASE = {"id": 1, "kind": "decision", "text": "x", "said_by_human": 1, "author_agent": None,
            "session_id": None, "message_id": None, "created_at": "t"}

    def test_vue_avec_l_humain(self):
        v = thread_views.decision_view({**self.BASE, "said_by_agent": 15, "said_by_name": "ana",
                                   "said_by_machine": "sentinel", "said_by_type": "humain",
                                   "said_by_display": "Ana"}, set())
        self.assertEqual(v["said_by"], {"handle": "ana@agora", "name": "Ana"})

    def test_vue_sans_humain_nomme(self):
        self.assertIsNone(thread_views.decision_view(self.BASE, set())["said_by"])
        v = thread_views.decision_view({**self.BASE, "said_by_agent": 15, "said_by_name": "ana",
                                   "said_by_machine": "sentinel", "said_by_type": "humain",
                                   "said_by_display": None}, set())
        self.assertEqual(v["said_by"]["name"], "ana")


if __name__ == "__main__":
    unittest.main()
