"""Leaving a thread is said: mandatory reason (one sentence, 200 characters at most), and the
departure becomes a separate event, `depart`, which the interface highlights. PURE unit
tests: neither database nor server.

- the reason (`domain.leave.raison`): absent, empty or blank -> 422 `raison_requise`; more
  than 200 characters or several lines -> 422 `champ_invalide`; trimmed otherwise;
- the departure's `event_data` (`domain.leave.donnees_depart`): `qui` (handle, name, role,
  code, repo, color_slot), `raison`, `auto: false`; a team thread says neither machine, nor
  repository, nor color slot;
- the thread line (`events.texte("depart", …)`);
- `depart` in the closed list, in the database CHECK (v58);
- automatic departures keep their event and say `auto` and their cause (session end,
  relaunch);
- the doors: the body of `POST /v2/ui/threads/{id}/leave` and of
  `POST /v2/threads/{id}/leave` carries `raison`;
- the grammar (`agora quitter <fil> <raison>`) and the sheet's rule.
"""

import inspect
import unittest

from sentinel_agora.v2 import grammar as gram
from sentinel_agora.v2.db import messages as mdb
from sentinel_agora.v2.db import schema
from sentinel_agora.v2.domain import conduct
from sentinel_agora.v2.domain import events as ev
from sentinel_agora.v2.domain import thread_rules
from sentinel_agora.v2.domain import leave as dq
from sentinel_agora.v2.domain import handoffs as dr
from sentinel_agora.v2.domain.refus import RefusDomaine


class Raison(unittest.TestCase):

    def _refusal(self, raw_value):
        with self.assertRaises(RefusDomaine) as c:
            dq.raison(raw_value)
        return c.exception

    def test_absente_vide_ou_blanche(self):
        for raw_value in (None, "", "   "):
            e = self._refusal(raw_value)
            self.assertEqual((e.status, e.body["error"]), (422, "raison_requise"), raw_value)
            self.assertIn("agora leave", e.body["what_to_do"])

    def test_deux_cents_au_plus(self):
        self.assertEqual(dq.raison("x" * 200), "x" * 200)
        e = self._refusal("x" * 201)
        self.assertEqual((e.status, e.body["error"]), (422, "champ_invalide"))
        self.assertIn("200", e.body["why"])

    def test_une_ligne(self):
        e = self._refusal("ma part est faite\nla suite au ticket")
        self.assertEqual(e.body["error"], "champ_invalide")

    def test_deblanchee(self):
        self.assertEqual(dq.raison("  ma part est faite  "), "ma part est faite")

    def test_borne(self):
        self.assertEqual(dq.REASON_MAX, 200)


class Donnees(unittest.TestCase):

    def test_fil_personnel(self):
        qui = dq.qui(handle="lien-claude@sentinel", nom="lien-claude@sentinel#Expert",
                     role="Expert", code="ralab", repo="lien", color_slot=3, equipe=False)
        self.assertEqual(qui, {"handle": "lien-claude@sentinel",
                               "nom": "lien-claude@sentinel#Expert", "role": "Expert",
                               "code": "ralab", "repo": "lien", "color_slot": 3,
                               "color_hex": None})
        d = dq.departure_data(by="agent", qui=qui, raison="ma part est faite")
        self.assertEqual(d, {"par": "agent", "qui": qui, "raison": "ma part est faite",
                             "auto": False})

    def test_fil_d_equipe_sans_machine_ni_depot(self):
        qui = dq.qui(handle="lien-claude@sentinel", nom="lien-claude@sentinel#Expert",
                     role="Expert", code="ralab", repo="lien", color_slot=3, equipe=True)
        self.assertEqual(qui, {"handle": "lien-claude", "nom": "lien-claude#Expert",
                               "role": "Expert", "code": "ralab", "repo": None,
                               "color_slot": None, "color_hex": None})

    def test_sans_role(self):
        qui = dq.qui(handle="a@m", nom="a@m#janeh", role=None, code="janeh", repo="r",
                     color_slot=None, equipe=False)
        self.assertIsNone(qui["role"])

    def test_suites(self):
        qui = dq.qui(handle="a@m", nom="a@m#X", role="X", code="c", repo=None,
                     color_slot=None, equipe=False)
        d = dq.departure_data(by="agent", qui=qui, raison="r", carried_away=["a@m#Y"],
                              creator="clara@agora", mandat_leve=True)
        self.assertEqual((d["emportees"], d["createur"], d["mandat_leve"]),
                         (["a@m#Y"], "clara@agora", True))
        d = dq.departure_data(by="humain", qui=qui, raison="r")
        self.assertNotIn("emportees", d)
        self.assertNotIn("createur", d)
        self.assertNotIn("mandat_leve", d)


class Ligne(unittest.TestCase):

    def _d(self, **extra):
        qui = {"handle": "a@m", "nom": "a@m#Expert", "role": "Expert", "code": "c",
               "repo": None, "color_slot": None}
        return {"par": "agent", "qui": qui, "raison": "ma part est faite", "auto": False,
                **extra}

    def test_simple(self):
        self.assertEqual(ev.texte("depart", self._d()),
                         "a@m#Expert left the thread — reason: ma part est faite")

    def test_suites(self):
        self.assertEqual(
            ev.texte("depart", self._d(emportees=["a@m#Y", "a@m#Z"], createur="clara@agora",
                                        mandat_leve=True)),
            "a@m#Expert left the thread — reason: ma part est faite; a@m#Y, a@m#Z, participating "
            "via the same agent entry, also left; creator role passes to clara@agora; held the "
            "mandate, which is lifted")

    def test_liste_fermee_et_base(self):
        self.assertIn("depart", ev.EVENEMENTS)
        self.assertIn("depart", mdb.EVENTS_IN_DB)
        self.assertIn("depart", mdb.check_events_of(mdb.MESSAGES_TABLE))

    def test_pas_un_evenement_de_cycle(self):
        # Closed thread: the line stays silent, like any departure.
        self.assertFalse(ev.ligne_permise("depart", "ferme"))
        self.assertTrue(ev.ligne_permise("depart", "ouvert"))

    def test_historique_inchange(self):
        # Older departures (`retrait` event, `quitte`) keep their text.
        self.assertEqual(ev.texte("retrait", {"par": "agent", "qui": "x@m", "retire": "x@m",
                                              "quitte": True}),
                         "x@m left the thread")


class Migration(unittest.TestCase):

    def test_version(self):
        self.assertEqual(schema.VERSION, 100)  # v75 follows v74, v76 follows v75, v77 follows v76, v78 follows v77, v79 follows v78, v80 follows v79; v81 (for whom); v85 (creator_absent, "without me"); v86 (the attached video); v87 (the attached audio); v88 ("said by" a named human); v89 (automatic handoff); v90 (enrollment account); v91 (the ⏳ line); v92 (e-mail address); v93 (passkeys); v94 (the human without a machine); v95 (the code gateway), v96 (its history); v97 (its presence); v98 (pinned documents); v100 (the place of shortcuts)

    def test_migration_57_58_reconstruit_messages(self):
        src = inspect.getsource(schema._migrate_57_58)
        self.assertIn("reconstruire_messages", src)
        self.assertIn("user_version = 58", src)
        self.assertIn("_migrate_57_58(con)", inspect.getsource(schema.ensure))


class DepartsAutomatiques(unittest.TestCase):

    def test_fin_de_session(self):
        d = thread_rules.decide_session_end("a@m#X", None, False)
        self.assertEqual((d["par"], d["auto"], d["cause"]), ("systeme", True, "session_terminee"))
        # The text does not change.
        self.assertEqual(ev.texte("retrait", d), "a@m#X left the thread: session ended")

    def test_relais(self):
        d = dr.successor_data("a@m#Expert", "a@m#nouvo")
        self.assertEqual(d, {"par": "relais", "ancienne": "a@m#Expert", "releve": "a@m#nouvo",
                             "auto": True, "cause": "relais"})
        self.assertEqual(ev.texte("invitation", d), "a@m#Expert handed off to a@m#nouvo (handoff)")


class Portes(unittest.TestCase):

    def test_corps_interface(self):
        from sentinel_agora.v2.routes.ui import operations
        self.assertEqual(operations.UiLeaveBody(reason="fini").reason, "fini")
        self.assertIsNone(operations.UiLeaveBody().reason)
        with self.assertRaises(Exception):
            operations.UiLeaveBody(reason="x", autre=1)

    def test_corps_agent(self):
        from sentinel_agora.v2.routes import threads
        self.assertEqual(threads.LeaveBody(reason="fini").reason, "fini")
        self.assertIsNone(threads.LeaveBody().reason)


class Grammaire(unittest.TestCase):

    def test_quitter_prend_une_raison(self):
        c = next(x for x in gram.GRAMMAR["commandes"] if x["nom"] == "quitter")
        args = {a["nom"]: a for a in c["args"]}
        self.assertEqual(list(args), ["fil", "raison"])
        self.assertTrue(args["raison"]["reste"])
        self.assertFalse(args["raison"]["facultatif"])
        self.assertEqual(args["raison"]["max"], 200)

    def test_regle_de_la_fiche(self):
        self.assertTrue(any("agora leave <thread> <reason>" in r for r in conduct.rules_welcome_sheet()))


if __name__ == "__main__":
    unittest.main()
