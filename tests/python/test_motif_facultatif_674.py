"""Pure tests: leaving or closing a thread from the interface without a reason. The interface's
human is exempt (the reason of the departure and the closing conclusion remain offered, not
required) whereas agents (door `POST /v2/threads/{id}/…`, CLI `agora quitter` /
`agora fermer`) and a machine's operator token keep them mandatory. Empty: nothing invented:
the thread line just says « Clara a quitté / fermé le fil » and event_data carries no reason.

    ~/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_motif_facultatif_674.py   (from the repository root)
"""

import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.actor import Actor  # noqa: E402
from sentinel_agora.v2.domain import events as ev  # noqa: E402
from sentinel_agora.v2.domain import leave as dq  # noqa: E402
from sentinel_agora.v2.domain.thread_row import Thread  # noqa: E402
from sentinel_agora.v2.domain.thread_rules import decide_closing  # noqa: E402
from sentinel_agora.v2.errors import AgoraError  # noqa: E402

AGENT = Actor("agent", 7, 70, "agent-x@sentinel")
HUMAIN = Actor("humain", 3, None, "clara@sentinel", "Clara")
OPERATEUR = Actor("operateur", None, None, "interface", "Clara")
FIL = Thread(id=253, state="ouvert", type="ferme", created_by=7, closed_reason=None,
          closed_at=None)
QUI = {"handle": "clara@sentinel", "nom": "Clara", "role": None, "code": None,
       "repo": None, "color_slot": None}


class RaisonFacultative(unittest.TestCase):
    """The reason of the human's departure: offered, not required."""

    def test_absente_ou_blanche_rend_none(self):
        for raw_value in (None, "", "   "):
            self.assertIsNone(dq.optional_reason(raw_value), raw_value)

    def test_presente_les_memes_regles_que_d_agent(self):
        self.assertEqual(dq.optional_reason("  ma part est faite  "),
                         "ma part est faite")
        self.assertEqual(dq.optional_reason("x" * 200), "x" * 200)
        for raw_value in ("x" * 201, "deux\nlignes"):
            with self.assertRaises(AgoraError) as c:
                dq.optional_reason(raw_value)
            self.assertEqual(c.exception.body["error"], "champ_invalide")

    def test_l_agent_reste_tenu(self):
        for raw_value in (None, "", "   "):
            with self.assertRaises(AgoraError) as c:
                dq.raison(raw_value)
            self.assertEqual((c.exception.status, c.exception.body["error"]),
                             (422, "raison_requise"), raw_value)


class DepartSansRaison(unittest.TestCase):
    """event_data and the thread line: nothing invented without a reason."""

    def test_event_data_ne_porte_pas_la_cle(self):
        d = dq.departure_data(by="humain", qui=QUI, raison=None)
        self.assertNotIn("raison", d)
        self.assertEqual((d["par"], d["auto"]), ("humain", False))

    def test_event_data_avec_raison_inchange(self):
        d = dq.departure_data(by="humain", qui=QUI, raison="ma part est faite")
        self.assertEqual(d["raison"], "ma part est faite")

    def test_ligne_sans_raison(self):
        self.assertEqual(ev.texte("depart", dq.departure_data(by="humain", qui=QUI,
                                                              raison=None)),
                         "Clara left the thread")

    def test_ligne_avec_raison_inchangee(self):
        d = dq.departure_data(by="humain", qui=QUI, raison="ma part est faite")
        self.assertEqual(ev.texte("depart", d),
                         "Clara left the thread — reason: ma part est faite")

    def test_suites_du_depart_dites_dans_les_deux_cas(self):
        without_value = dq.departure_data(by="humain", qui=QUI, raison=None, mandat_leve=True)
        avec = dq.departure_data(by="humain", qui=QUI, raison="r", mandat_leve=True)
        for texte in (ev.texte("depart", without_value), ev.texte("depart", avec)):
            self.assertIn("; held the mandate, which is lifted", texte)


class FermetureFacultative(unittest.TestCase):
    """The conclusion of the interface's human: offered, not required; agents and a machine's
    operator token keep it.
    """

    def decide(self, conclusion, *, caller_actor=OPERATEUR, facultative=False):
        return decide_closing(caller_actor, {"operateur"}, FIL, "agent-x@sentinel",
                                 conclusion, False, [], optional_conclusion=facultative)

    def refus(self, conclusion, *, caller_actor=OPERATEUR):
        with self.assertRaises(AgoraError) as c:
            self.decide(conclusion, caller_actor=caller_actor)
        return c.exception

    def test_humain_sans_conclusion_passee(self):
        d = self.decide(None, facultative=True)
        self.assertIsNone(d["conclusion"])
        d = self.decide("   ", facultative=True)
        self.assertIsNone(d["conclusion"])

    def test_humain_avec_conclusion_inchange(self):
        self.assertEqual(self.decide("  c'est fait  ", facultative=True)["conclusion"],
                         "c'est fait")

    def test_sans_drapeau_la_conclusion_reste_obligatoire(self):
        # A machine's operator token (the interface does not pass the flag): the door answered 422
        # `conclusion_requise` before.
        for caller_actor in (OPERATEUR, AGENT):
            e = self.refus(None, caller_actor=caller_actor)
            self.assertEqual((e.status, e.body["error"]), (422, "conclusion_requise"),
                             caller_actor.kind)


class FermetureSansConclusion(unittest.TestCase):
    """The line and the column: nothing invented without a conclusion."""

    def test_ligne_operateur_sans_conclusion(self):
        d = {"par": "operateur", "qui": "Clara", "conclusion": None}
        self.assertEqual(ev.texte("fermeture", d), "Clara closed the thread")

    def test_ligne_operateur_sans_nom(self):
        d = {"par": "operateur", "qui": None, "conclusion": None}
        self.assertEqual(ev.texte("fermeture", d), "The operator closed the thread")

    def test_lignes_avec_conclusion_inchangees(self):
        self.assertEqual(
            ev.texte("fermeture", {"par": "operateur", "qui": "Clara",
                                   "conclusion": "travail terminé"}),
            "Closed by operator Clara, not its creator. "
            "Conclusion: travail terminé")
        self.assertEqual(
            ev.texte("fermeture", {"par": "agent", "qui": "agent-x@sentinel",
                                   "par_createur": True, "createur": "agent-x@sentinel",
                                   "conclusion": "c"}),
            "Thread closed by agent-x@sentinel. Conclusion: c")

    def test_agent_sans_conclusion_forme_robuste(self):
        # Does not happen (the obligation remains for it): the line does not say None.
        d = {"par": "agent", "qui": "agent-x@sentinel", "par_createur": True,
             "createur": "agent-x@sentinel", "conclusion": None}
        self.assertEqual(ev.texte("fermeture", d), "Thread closed by agent-x@sentinel")

    def test_colonne_none_meme_avec_attente(self):
        # Closed despite unanswered requests: the recorded conclusion only says the missing answers,
        # never « None ».
        d = {"par": "operateur", "qui": "Clara", "conclusion": None,
             "sans_reponse": [{"demande": 6272, "destinataires": ["forge-demo#k3"]}]}
        self.assertEqual(ev.conclusion_inscrite(d),
                         "unanswered: request 6272 (forge-demo#k3)")
        self.assertIsNone(ev.conclusion_inscrite({"par": "operateur", "qui": "Clara",
                                                  "conclusion": None}))


class Portes(unittest.TestCase):
    """The bodies of the four routes: reason optional in the model, the closing flag False by
    default (the agents' door does not pass it).
    """

    def test_les_corps_portent_un_champ_facultatif(self):
        import inspect

        from sentinel_agora.v2.routes.admin import CloseThreadBody
        from sentinel_agora.v2.routes.threads import CloseBody, LeaveBody
        from sentinel_agora.v2.routes.ui.operations import UiLeaveBody
        from sentinel_agora.v2.services.thread_actions import cycle

        for corps, champ in ((UiLeaveBody, "reason"), (LeaveBody, "reason"),
                             (CloseThreadBody, "conclusion"), (CloseBody, "conclusion")):
            self.assertIsNone(corps.model_fields[champ].default, corps.__name__)
        self.assertEqual(inspect.signature(cycle.close_record).parameters[
            "optional_conclusion"].default, False)


if __name__ == "__main__":
    unittest.main()
