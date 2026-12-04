"""Do not close a thread where a request still waits for an answer (unless confirmed); status
refused on a closed thread.

PURE (without database or server, near instant):
- `sans_reponse`: the thread's requests where a NAMED recipient has not finished; a request
  without a named recipient (announcement) does not block;
- `decider_fermeture`: refusal `demandes_en_attente` listing requests and recipients, unless
  `confirm`; the conclusion then states the missing answers; the `pas_createur` refusal states
  them too (a single confirmation covers both);
- `decider_statut`: refusal `fil_ferme` (and `fil_archive`) once the thread is closed.

    ~/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_fermeture_attente.py
"""

import dataclasses
import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.actor import Actor  # noqa: E402
from sentinel_agora.v2.domain import events  # noqa: E402
from sentinel_agora.v2.domain import request_rules as DR  # noqa: E402
from sentinel_agora.v2.domain import thread_rules as FR  # noqa: E402
from sentinel_agora.v2.domain.thread_row import Thread  # noqa: E402
from sentinel_agora.v2.domain.message import Message  # noqa: E402
from sentinel_agora.v2.errors import AgoraError  # noqa: E402

AGENT = Actor("agent", 7, 70, "agent-x@sentinel")
OPERATEUR = Actor("operateur", None, None, "interface", "Clara")
FIL = Thread(id=112, state="ouvert", type="ferme", created_by=7, closed_reason=None,
          closed_at=None)
DEMANDE = Message(id=6272, thread_id=112, kind="demande", content="", summary=None,
                  reply_to=None, reply_to_defaulted=False, created_at="",
                  deleted_at=None, deleted_by=None, deleted_reason=None,
                  evidence=[], secret_like=[], options=None, recommandee=None)


def ligne(nom, fini=False, code=None):
    return {"name": nom, "session_code": code, "done_at": "t" if fini else None}


# The real case: acme-incubator had finished, forge-demo had not.
ATTENTE_112 = [{"demande": 6272, "destinataires": ["forge-demo#k3"]}]


class SansReponse(unittest.TestCase):

    def test_cas_du_fil_112(self):
        lignes = {6272: [ligne("acme-incubator", fini=True), ligne("forge-demo", code="k3")]}
        self.assertEqual(DR.unanswered([DEMANDE], lignes), ATTENTE_112)

    def test_tous_finis_ne_bloque_pas(self):
        lignes = {6272: [ligne("a", fini=True), ligne("b", fini=True)]}
        self.assertEqual(DR.unanswered([DEMANDE], lignes), [])

    def test_sans_destinataire_nomme_ne_bloque_pas(self):
        # An announcement to take has no state row.
        self.assertEqual(DR.unanswered([DEMANDE], {6272: []}), [])
        self.assertEqual(DR.unanswered([DEMANDE], {}), [])

    def test_retiree_ou_supprimee_ne_bloque_pas(self):
        lignes = {6272: [ligne("b")]}
        retiree = dataclasses.replace(DEMANDE, retire_a="t", retire_raison="r")
        supprimee = dataclasses.replace(DEMANDE, deleted_at="t", deleted_reason="r")
        self.assertEqual(DR.unanswered([retiree, supprimee], lignes), [])

    def test_plusieurs_demandes_dans_l_ordre(self):
        autre = dataclasses.replace(DEMANDE, id=6300)
        lignes = {6272: [ligne("b")], 6300: [ligne("c"), ligne("d", code="z9")]}
        self.assertEqual(DR.unanswered([DEMANDE, autre], lignes),
                         [{"demande": 6272, "destinataires": ["b"]},
                          {"demande": 6300, "destinataires": ["c", "d#z9"]}])


class Fermeture(unittest.TestCase):

    def decide(self, acteur, genres, attente, confirm=False, thread_row=FIL, conclusion="c"):
        return FR.decide_closing(acteur, set(genres), thread_row, "agent-x@sentinel",
                                    conclusion, confirm, attente)

    def refus(self, *a, **k):
        with self.assertRaises(AgoraError) as e:
            self.decide(*a, **k)
        return e.exception

    def test_createur_refuse_avec_la_liste(self):
        e = self.refus(AGENT, {"participant", "createur"}, ATTENTE_112)
        self.assertEqual((e.status, e.body["error"]), (409, "demandes_en_attente"))
        self.assertEqual(e.body["pending"], ATTENTE_112)
        self.assertIn("6272", e.body["why"])
        self.assertIn("forge-demo#k3", e.body["why"])
        self.assertIn("--confirm", e.body["what_to_do"])

    def test_operateur_refuse_aussi(self):
        e = self.refus(OPERATEUR, {"operateur"}, ATTENTE_112)
        self.assertEqual((e.status, e.body["error"]), (409, "demandes_en_attente"))

    def test_confirme_la_conclusion_dit_les_manques(self):
        d = self.decide(AGENT, {"participant", "createur"}, ATTENTE_112, confirm=True)
        self.assertEqual(d["sans_reponse"], ATTENTE_112)
        self.assertEqual(d["conclusion"], "c")
        self.assertEqual(FR.conclusion_inscrite(d),
                         "c — unanswered: request 6272 (forge-demo#k3)")
        self.assertEqual(events.texte("fermeture", d),
                         "Thread closed by agent-x@sentinel. Conclusion: c — unanswered: "
                         "request 6272 (forge-demo#k3)")
        o = self.decide(OPERATEUR, {"operateur"}, ATTENTE_112, confirm=True)
        self.assertTrue(events.texte("fermeture", o).endswith(
            "Conclusion: c — unanswered: request 6272 (forge-demo#k3)"))

    def test_sans_attente_rien_ne_change(self):
        d = self.decide(AGENT, {"participant", "createur"}, [])
        self.assertNotIn("sans_reponse", d)
        self.assertEqual(FR.conclusion_inscrite(d), "c")
        self.assertEqual(events.texte("fermeture", d),
                         "Thread closed by agent-x@sentinel. Conclusion: c")

    def test_non_createur_un_seul_refus_qui_dit_tout(self):
        e = self.refus(AGENT, {"participant"}, ATTENTE_112)
        self.assertEqual(e.body["error"], "pas_createur")
        self.assertEqual(e.body["pending"], ATTENTE_112)
        self.assertIn("forge-demo#k3", e.body["why"])
        d = self.decide(AGENT, {"participant"}, ATTENTE_112, confirm=True)
        self.assertFalse(d["par_createur"])
        self.assertEqual(d["sans_reponse"], ATTENTE_112)

    def test_ordre_deja_ferme_et_conclusion_avant_l_attente(self):
        ferme = dataclasses.replace(FIL, state="ferme", closed_reason="volontaire",
                                    closed_at="x")
        self.assertEqual(self.refus(OPERATEUR, {"operateur"}, ATTENTE_112,
                                    thread_row=ferme).body["error"], "deja_ferme")
        self.assertEqual(self.refus(OPERATEUR, {"operateur"}, ATTENTE_112,
                                    conclusion=" ").body["error"], "conclusion_requise")


class StatutSurFilFerme(unittest.TestCase):

    D = {"agent", "destinataire"}

    def code(self, *a):
        with self.assertRaises(AgoraError) as e:
            DR.decide_status(*a)
        return e.exception.status, e.exception.body["error"]

    def test_fil_ferme_refuse(self):
        ferme = dataclasses.replace(FIL, state="ferme", closed_reason="volontaire",
                                    closed_at="x")
        self.assertEqual(self.code(AGENT, self.D, DEMANDE, ferme, "fini", None, "avis posté"),
                         (409, "fil_ferme"))
        self.assertEqual(self.code(AGENT, self.D, DEMANDE, ferme, "en_cours", None, None),
                         (409, "fil_ferme"))

    def test_fil_archive_refuse(self):
        archive = dataclasses.replace(FIL, state="archive")
        self.assertEqual(self.code(AGENT, self.D, DEMANDE, archive, "fini", None, "ok"),
                         (409, "fil_archive"))

    def test_fil_ouvert_accepte(self):
        self.assertEqual(DR.decide_status(AGENT, self.D, DEMANDE, FIL, "fini", None, " ok "),
                         "ok")

    def test_pas_destinataire_d_abord(self):
        ferme = dataclasses.replace(FIL, state="ferme")
        self.assertEqual(self.code(AGENT, {"agent"}, DEMANDE, ferme, "fini", None, "ok"),
                         (403, "pas_destinataire"))


if __name__ == "__main__":
    unittest.main()
