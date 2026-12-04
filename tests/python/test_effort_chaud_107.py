"""Change the effort of a LIVING session, on the fly (server part).

- **Domain** (`domain/lancement`): the 4th action type `agora/session.effort.set` enters
  `TYPES` (long poll, rendering and sweeper follow it without other change);
  `verifier_effort_chaud` (only zcode on the fly (free form), claude sets it at launch,
  cursor ties it to the model); `effort_possible`: the declared capability AND the living
  machine.
- **Event** (`domain/events`): `effort`, text « <session> passe à l'effort <niveau> (au
  prochain tour), par <qui> »; without delivery (the `session` key), and a machine failure
  takes it back, same event.
- **The service** (`services/lancement/effort`) on an IN-MEMORY database: the action and its
  line in ONE transaction (a failing line does not leave the action there); the guards (404
  someone else's, 403 an agent on someone else's, 409 closed / disabled / no machine, 422
  family) BEFORE any action.
- **The machine**: an action returned `fait` says nothing more; refused, the line is taken
  back, and is NEVER treated as an end (the session stays open). The sweeper does the same
  for an action never returned.
- **The view** (`services/lancement/liste`): `effort` (the `soi.effort` shape of the badge),
  `effort_chaud` (the family decides) and `effort_demande` (the pending change, pattern of
  `fins_demandees`).

    ~/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_effort_chaud_107.py
"""

import sys
import unittest
from datetime import timedelta
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from pydantic import ValidationError  # noqa: E402

from sentinel_agora.v2 import clock  # noqa: E402
from sentinel_agora.v2.domain import events as ev  # noqa: E402
from sentinel_agora.v2.domain import launch as dl  # noqa: E402
from sentinel_agora.v2.domain.action import Action  # noqa: E402
from sentinel_agora.v2.domain.session import Session  # noqa: E402
from sentinel_agora.v2.routes.sessions import SessionEffortBody  # noqa: E402
from sentinel_agora.v2.routes.ui import operations  # noqa: E402
from sentinel_agora.v2.services.launch import effort, listing  # noqa: E402


def _lire(v):
    return clock.parse(v) if v else None


# -- domain -------------------------------------------------------------------------------


class LeTypeEntreDansTYPES(unittest.TestCase):
    def test_le_quatrieme_type(self):
        self.assertIn(dl.TYPE_EFFORT, dl.TYPES)
        self.assertNotIn(dl.TYPE_EFFORT, dl.TYPES_THREAD)


class VerifierEffortChaud(unittest.TestCase):
    def test_zcode_forme_libre(self):
        self.assertEqual(dl.check_warm_effort("zcode", "max"), "max")
        self.assertEqual(dl.check_warm_effort("zcode", " high "), "high")

    def test_niveau_obligatoire(self):
        for vide in (None, "", "   "):
            with self.assertRaises(dl.Refusal) as cm:
                dl.check_warm_effort("zcode", vide)
            self.assertEqual((cm.exception.code, cm.exception.statut),
                             ("champ_invalide", 422))

    def test_claude_le_pose_au_lancement(self):
        for n in ("low", "high"):
            with self.assertRaises(dl.Refusal) as cm:
                dl.check_warm_effort("claude-code", n)
            self.assertEqual(cm.exception.code, "raisonnement_non_permis")
            self.assertIn("spawn", cm.exception.why_text)
            self.assertIn("successor", cm.exception.why_text)

    def test_cursor_le_tient_au_modele(self):
        with self.assertRaises(dl.Refusal) as cm:
            dl.check_warm_effort("cursor-agent", "high")
        self.assertEqual(cm.exception.code, "raisonnement_non_permis")
        self.assertIn("model", cm.exception.why_text)

    def test_zcode_mal_forme_refuse(self):
        with self.assertRaises(dl.Refusal) as cm:
            dl.check_warm_effort("zcode", "-p")
        self.assertEqual(cm.exception.code, "raisonnement_non_permis")


class EffortChaudEtPossible(unittest.TestCase):
    def test_la_famille_decide(self):
        self.assertTrue(dl.warm_effort("zcode"))
        for autre in ("claude-code", "claude-desktop", "cursor-agent", "cursor-ide", None):
            self.assertFalse(dl.warm_effort(autre), autre)

    def _inst(self, presentes, vu):
        return {"capacites": {"presentes": presentes}, "mesure_le": vu}

    def test_capacite_presente_et_poste_vivant(self):
        now = clock.now_dt()
        vu = clock.format_dt(now)
        self.assertTrue(dl.effort_possible(self._inst({dl.TYPE_EFFORT: {}}, vu),
                                           now, 90, _lire))

    def test_capacite_absente_ou_poste_muet(self):
        now = clock.now_dt()
        vu = clock.format_dt(now - timedelta(hours=1))
        self.assertFalse(dl.effort_possible(None, now, 90, _lire))
        # An old connector (the capability does not exist there yet).
        self.assertFalse(dl.effort_possible(self._inst({}, vu), now, 90, _lire))
        # The machine no longer answers.
        self.assertFalse(dl.effort_possible(
            self._inst({dl.TYPE_EFFORT: {}}, vu), now, 90, _lire))


# -- the event ----------------------------------------------------------------------------


class EvenementEffort(unittest.TestCase):
    DATA = {"qui": "Clara", "par": "humain", "session": "sentinel-zcode « Dev »",
            "niveau": "max", "action": 12}

    def test_le_texte_de_la_demande(self):
        self.assertEqual(
            ev.texte("effort", self.DATA),
            "sentinel-zcode « Dev » switches to effort max (next turn), by Clara")

    def test_le_texte_de_l_echec(self):
        ligne = ev.texte("effort", {**self.DATA, "echec": "tour en vol (retente après)"})
        self.assertEqual(ligne, "Effort change for session sentinel-zcode « Dev » "
                                "failed: tour en vol (retente après) (action #12).")

    def test_sans_livraison(self):
        self.assertTrue(ev.sans_livraison("effort", self.DATA))
        self.assertFalse(ev.sans_livraison("effort", {"niveau": "max"}))
        self.assertIn("event = 'effort'", ev.clause_sans_livraison())

    def test_a_la_liste_fermee_des_deux_cotes(self):
        self.assertIn("effort", ev.EVENEMENTS)
        from sentinel_agora.v2.db.messages import EVENTS_IN_DB
        self.assertIn("effort", EVENTS_IN_DB)


# -- the route bodies -----------------------------------------------------------------------


class CorpsDesRoutes(unittest.TestCase):
    def test_le_niveau_borne(self):
        self.assertEqual(operations.UiEffortBody(reasoning="max").reasoning, "max")
        self.assertEqual(SessionEffortBody(reasoning="x" * 40).reasoning, "x" * 40)
        for corps, champ in ((operations.UiEffortBody, "reasoning"), (SessionEffortBody, "reasoning")):
            with self.assertRaises(ValidationError):
                corps(**{champ: ""})
            with self.assertRaises(ValidationError):
                corps(**{champ: "x" * 41})
            with self.assertRaises(ValidationError):
                corps(**{champ: "max"}, outil="zcode")


# -- the view ------------------------------------------------------------------------------

LANCEMENT_LE = "2026-10-26T12:00:00Z"


class EffortsDemandes(unittest.TestCase):
    """The pending change: the pattern of `fins_demandees`, which gives the greyed-out "already
    requested" of the view.
    """

    def _a(self, id_, type_=dl.TYPE_EFFORT, etat="demandee", sid=50):
        return Action(id=id_, type=type_, etat=etat, cible_session=sid, profondeur=1,
                      demandeur_kind="humain", demandeur_handle="Clara",
                      demande_le=LANCEMENT_LE, fini_le=None)

    def test_la_premiere_ouverte_gagne(self):
        actions = [self._a(9, etat="faite"), self._a(10), self._a(11, etat="en_cours"),
                   self._a(12, sid=51)]
        self.assertEqual(listing.efforts_requests(actions),
                         {50: {"action": 10, "le": LANCEMENT_LE, "etat": "demandee"},
                          51: {"action": 12, "le": LANCEMENT_LE, "etat": "demandee"}})

    def test_les_fins_n_y_sont_pas(self):
        self.assertEqual(listing.efforts_requests(
            [self._a(3, type_=dl.TYPE_TERMINATE)]), {})


class VueSession(unittest.TestCase):
    def _ctx(self, lancement=None):
        return {"lancement": lancement, "etat": "a_l_ecoute",
                "fin": dl.ModeEnd(dl.NO), "installation": None}

    def _s(self, **kw):
        base = dict(id=50, code="bobaj", role="Dev brique D", agent_id=3,
                    name="sentinel-zcode", machine="sentinel", machine_id=1,
                    agent_type="zcode", proprietaire=1, session_key="cle-1")
        base.update(kw)
        return Session(**base)

    def _launch(self):
        return Action(id=7, type=dl.TYPE_LAUNCH, etat="faite", cible_session=50,
                      demandeur_kind="humain", demandeur_handle="Clara", profondeur=1,
                      demande_le=LANCEMENT_LE, fini_le=None,
                      parametres={"raisonnement": "low"})

    def test_effort_la_mesure_puis_le_lancement(self):
        """The `soi.effort` shape of the thread's badge, taken as is by the Sessions screen."""
        v = listing.view_session(self._s(raisonnement="max"), self._ctx(), [], None)
        self.assertEqual(v["effort"], {"niveau": "max", "source": "mesure"})
        v = listing.view_session(self._s(), self._ctx(self._launch()), [], None)
        self.assertEqual(v["effort"], {"niveau": "low", "source": "lancement"})
        v = listing.view_session(self._s(), self._ctx(), [], None)
        self.assertIsNone(v["effort"])

    def test_effort_chaud_la_famille_decide(self):
        for agent_type, attendu in (("zcode", True), ("claude-code", False),
                                    ("cursor-agent", False)):
            v = listing.view_session(self._s(agent_type=agent_type), self._ctx(), [], None)
            self.assertEqual(v["effort_chaud"], attendu, agent_type)

    def test_effort_demande_si_ouverte(self):
        demande = {"action": 8, "le": LANCEMENT_LE, "etat": "demandee"}
        v = listing.view_session(self._s(), self._ctx(), [], None, effort_request=demande)
        self.assertEqual(v["effort_demande"], demande)
        v = listing.view_session(self._s(ended_at=LANCEMENT_LE), self._ctx(), [], None,
                              effort_request=demande)
        self.assertIsNone(v["effort_demande"])

    def test_signe_de_vie_servi_255(self):
        """Sessions receives the "seen ago" date of Network (pulse, call, wait), next to the last
        activity.
        """
        v = listing.view_session(self._s(last_seen_at="2026-11-13T20:38:18Z",
                                      last_pulse_at="2026-11-13T20:30:00Z",
                                      mesure_du="2026-11-11T14:58:48Z"), self._ctx(), [], None)
        self.assertEqual((v["last_seen_at"], v["last_pulse_at"], v["waiting_until"]),
                         ("2026-11-13T20:38:18Z", "2026-11-13T20:30:00Z", None))
        self.assertEqual(v["derniere_activite"]["source"], "tour")


if __name__ == "__main__":
    unittest.main()
