"""The capability vocabulary, what the connector declares, and the intersection that gives a
session's effective capabilities. PURE tests: neither database, nor server, nor network (only
the versioned vocabulary file is read).
"""

import unittest

from sentinel_agora.v2.domain import capabilities as dc
from sentinel_agora.v2.services import capabilities as svc

WAKE = "agora/session.wake.push"
PAUSE = "agora/session.pause_on_compact"
SPAWN = "agora/host.session.spawn"
BROWSE = "agora/host.fs.browse"
QUOTA = "agora/account.quota.read"


def _mini() -> dict:
    """A small test vocabulary, one capability per scope."""
    return {
        "version": 2,
        "capacites": {
            WAKE: {"libelle": "reveil", "niveau": "outil", "portee": "session",
                   "methode": "AdaptateurOutil.livrer"},
            SPAWN: {"libelle": "lancer", "niveau": "outil", "portee": "installation",
                    "methode": "AdaptateurOutil.lancer"},
            BROWSE: {"libelle": "parcourir", "niveau": "machine", "portee": "machine",
                     "methode": "AdaptateurMachine.parcourir"},
            QUOTA: {"libelle": "quota", "niveau": "fournisseur", "portee": "compte",
                    "methode": "AdaptateurFournisseur.lire_quotas"},
        },
    }


def _decl(voc, data, *portees, contrat=dc.CONTRACT_KEY) -> dc.Declaration:
    return dc.read_declaration(voc, {**data, "contrat": contrat}, portees or ("session",),
                               "2026-10-01T20:00:00Z")


def _etats(voc, session=None, **niveaux) -> dict:
    s = session or dc.SessionView(agent_type="claude-code")
    return {e.id: e for e in dc.effective_capabilities(voc, s, **niveaux)}


class VocabulaireDuDepot(unittest.TestCase):
    """The real versioned file: the vocabulary only."""

    @classmethod
    def setUpClass(cls):
        cls.voc = svc.read_file()

    def test_seize_capacites_sans_valeur_par_outil(self):
        self.assertEqual(self.voc.version, 2)
        # sixteen, with agora/session.permission.answer.
        self.assertEqual(len(self.voc.definitions), 16)
        vue = self.voc.vue()
        self.assertEqual(set(vue), {"version", "contrat", "capacites", "modeles"})
        self.assertNotIn("outils", vue)
        self.assertEqual(self.voc.definitions[BROWSE].niveau, "machine")
        self.assertEqual(self.voc.definitions[QUOTA].portee, "compte")
        self.assertEqual(set(self.voc.of_scope("session")), {
            WAKE, PAUSE, "agora/session.context.read", "agora/session.model.read",
            "agora/session.busy.read", "agora/session.activity.read",
            "agora/session.tokens.read", "agora/session.compact.trigger",
            "agora/session.permission.answer"})

    def test_sans_declaration_tout_est_non_declare(self):
        """The accepted break: nothing declared -> "not declared"."""
        e = _etats(self.voc)
        self.assertTrue(all(not x.oui for x in e.values()))
        self.assertIn("non déclarée", e[WAKE].raison)
        self.assertEqual(e[WAKE].niveau, "session")
        self.assertEqual(e[QUOTA].raison, "aucun compte rattaché à la session")


class Calcul(unittest.TestCase):
    def setUp(self):
        self.voc = dc.load_vocabulary(_mini())

    def test_chaque_portee_sa_declaration(self):
        s = dc.SessionView(agent_type="claude-code", poste=_decl(
            self.voc, {"presentes": {WAKE: {"via": "socket", "precision": "par son relais"}}}))
        inst = dc.Installation(1, "sentinel", "claude-code", declaration=_decl(
            self.voc, {"absentes": {SPAWN: "outil détecté, pas confirmé"}}, "installation"))
        mach = dc.Machine(2, "sentinel", declaration=_decl(
            self.voc, {"presentes": {BROWSE: {"via": "racines"}}}, "machine"))
        cpt = dc.Account(3, "anthropic", "Claude", "abonnement", declaration=_decl(
            self.voc, {"presentes": {QUOTA: {"via": "oauth", "fiabilite": "observe"}}}, "compte"))
        e = _etats(self.voc, s, installation=inst, machine=mach, account=cpt)
        self.assertEqual(e[WAKE].vue(), {"etat": "oui", "fiabilite": "observe", "via": "socket",
                                         "precision": "par son relais"})
        self.assertEqual((e[SPAWN].etat, e[SPAWN].raison, e[SPAWN].niveau),
                         ("non", "outil détecté, pas confirmé", "installation"))
        self.assertTrue(e[BROWSE].oui)
        self.assertTrue(e[QUOTA].oui)

    def test_declaration_d_avant_le_connecteur(self):
        """A declaration without a contract (agora-poste, older hook) does not count."""
        vieille = dc.Declaration.from_json({"presentes": {WAKE: {"via": "relais"}}})
        e = _etats(self.voc, dc.SessionView(agent_type="claude-code", poste=vieille))
        self.assertFalse(e[WAKE].oui)
        self.assertIn("avant le contrat actuel", e[WAKE].raison)

    def test_declaration_muette(self):
        s = dc.SessionView(agent_type="zcode", poste=_decl(self.voc, {}))
        self.assertEqual(_etats(self.voc, s)[WAKE].raison, "non déclarée par le connecteur")

    def test_session_terminee(self):
        e = _etats(self.voc, dc.SessionView(agent_type="claude-code", terminee=True))
        self.assertTrue(all(x.raison == "la session est terminée" for x in e.values()))

    def test_resume_et_ordre(self):
        s = dc.SessionView(agent_type="claude-code", poste=_decl(
            self.voc, {"presentes": {WAKE: {}}}))
        etats = dc.effective_capabilities(self.voc, s)
        self.assertEqual([e.id for e in etats], list(self.voc.definitions))
        r = dc.summary(etats)
        self.assertEqual(r["oui"], [WAKE])
        self.assertIn(SPAWN, r["non"])

    def test_etats_declares_d_une_portee(self):
        d = _decl(self.voc, {"presentes": {BROWSE: {"via": "racines"}}}, "machine")
        self.assertEqual(dc.declared_states(self.voc, d, "machine"),
                         {BROWSE: {"etat": "oui", "fiabilite": "observe", "via": "racines"}})
        self.assertIn("aucun connecteur", dc.declared_states(self.voc, None, "machine")
                      [BROWSE]["raison"])

    def test_aller_retour_json(self):
        d = _decl(self.voc, {"version": "2.1.286", "outil": "claude-code",
                             "presentes": {WAKE: {"via": "socket", "precision": "PID 4"}}})
        self.assertEqual(dc.Declaration.from_json(d.to_json()), d)
        self.assertIsNone(dc.Declaration.from_json("illisible"))


class DeclarationRefusee(unittest.TestCase):
    """The proof by the negative: outside the vocabulary, or from another scope."""

    def setUp(self):
        self.voc = dc.load_vocabulary(_mini())

    def _refus(self, data, *portees) -> dc.InvalidDeclaration:
        with self.assertRaises(dc.InvalidDeclaration) as e:
            dc.read_declaration(self.voc, data, portees or ("session",))
        return e.exception

    def test_capacite_inconnue(self):
        self.assertEqual(self._refus({"presentes": {"agora/teleport.now": {}}}).code,
                         "capacite_inconnue")
        # A capability from before vocabulary v2 (agent gesture): unknown.
        self.assertEqual(self._refus({"absentes": {"agora/message.read": "x"}}).code,
                         "capacite_inconnue")

    def test_autre_portee(self):
        e = self._refus({"presentes": {BROWSE: {}}}, "installation")
        self.assertEqual(e.code, "capacite_hors_portee")
        self.assertIn("portee machine", str(e))

    def test_champs_invalides(self):
        self.assertEqual(self._refus({"version": "2.1 beta !"}).code, "champ_invalide")
        self.assertEqual(self._refus({"presentes": {WAKE: {"fiabilite": "certain"}}}).code,
                         "champ_invalide")
        self.assertEqual(self._refus({"presentes": {WAKE: {}},
                                      "absentes": {WAKE: "les deux"}}).code, "champ_invalide")
        self.assertEqual(self._refus({"absentes": {WAKE: "  "}}).code, "champ_invalide")
        self.assertEqual(self._refus({"contrat": "1"}).code, "champ_invalide")

    def test_raison_ramenee_a_une_ligne(self):
        d = dc.read_declaration(self.voc, {"absentes": {WAKE: "a\n  b" + "x" * 300}},
                                ("session",))
        self.assertTrue(d.absentes[WAKE].startswith("a b"))
        self.assertEqual(len(d.absentes[WAKE]), dc.REASON_MAX)


class VocabulaireRefuse(unittest.TestCase):
    def _refus(self, data) -> str:
        with self.assertRaises(dc.InvalidVocabulary) as e:
            dc.load_vocabulary(data)
        return str(e.exception)

    def test_valeurs_par_outil_refusees(self):
        """The vocabulary no longer carries per-tool values (the user's decision)."""
        self.assertIn("outils : section inconnue", self._refus({**_mini(), "outils": {}}))
        self.assertIn("fournisseurs : section inconnue",
                      self._refus({**_mini(), "fournisseurs": {}}))

    def test_portee_niveau_methode(self):
        data = _mini()
        data["capacites"][WAKE] = {"libelle": "r", "niveau": "machine", "portee": "session",
                                   "methode": "AdaptateurOutil.livrer"}
        self.assertIn("de niveau outil, pas machine", self._refus(data))
        data = _mini()
        data["capacites"][WAKE]["methode"] = "livrer"
        self.assertIn("methode", self._refus(data))
        data = _mini()
        data["capacites"]["Agora/Mauvais"] = {"libelle": "x"}
        self.assertIn("identifiant invalide", self._refus(data))

    def test_racine_et_version(self):
        self._refus([])
        self.assertIn("version", self._refus({**_mini(), "version": 1}))


if __name__ == "__main__":
    unittest.main()
