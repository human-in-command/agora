"""(welcome trial no. 2) Who may use a command.

The five agents of the trial had doubts about `lancer`, `terminer`, `fermer`, `mandat` and
`decider`, and filled the gap by deduction ("reserved to the orchestrator"). The grammar
carries a `qui` field per guarded command (`connector/grammaire.json`, read by `grammaire.py` and
by the binary, which shows it under the summary of `agora aide <command>`); each text is drawn
from the server guard, quoted here, and this test re-reads it: if the guard changes, it breaks,
and the grammar text is corrected with it.

Sources, per command:
- inviter: `policy.PEUT["inviter"]`, `domain/thread_rules.decider_invitation` (archive),
  `services/fils/composition.inviter` (`refuser_hors_portee`, `_lancer_dans`);
- retirer: `policy.PEUT["retirer"]`, `fil_regles.decider_retrait_droits` (archive, closed
  thread), `decider_retrait` (creator, mandate), `decider_retrait_proprietaire`,
  `services/participants` (`humain_non_retirable`);
- fermer: `policy.PEUT` and `AVEC_CONFIRMATION["fermer"]`, `fil_regles.decider_fermeture`,
  `services/fils/cycle.demandes_en_attente`;
- rouvrir: `policy.PEUT["rouvrir"]`, `fil_regles.decider_reouverture`;
- renommer: `policy.PEUT["renommer"]`, `fil_regles.decider_renommage`;
- acces: `policy.PEUT["regler_acces"]`, `fil_regles.decider_acces`,
  `domain/access.refus_equipe`;
- decider: `policy.PEUT["inscrire_decision"]` and `["dire_par_humain"]`,
  `fil_regles.decider_decision` (closed thread);
- mandat: `policy.PEUT["prendre_mandat"]`, `services/fils/registry.decider_mandat` (archive,
  fixed mandate, `human_spoke_at` never in the future); what the mandate gives:
  `policy.PEUT["renommer"]`, `["dire_par_humain"]`, `fil_regles.decider_retrait`
  (`mandat_encore_tenu`);
- lancer: `services/lancement/lancer._preparer` (`non_participant`, `garde_lancement` of the
  liaison, `verifier_machine`, `refus_depot`), `domain/lancement.verifier_portee_lancement`,
  `verifier_lancement` (machine, repository; no more depth bound);
- terminer: `policy.PEUT["terminer"]`, `domain/lancement.genres_fin` (lineage: takeovers),
  `services/lancement/cycle_session.terminer` (someone else's session: 404),
  `domain/lancement.mode_fin` (`pas_lancee`);
- relais: `policy.PEUT["relayer"]`, `services/relais.demander` (`_session_a_soi`,
  `garde_lancement`).

Pure tests: neither database nor server.

    .venv/bin/python -m unittest discover -s tests/python -p test_qui_77.py
"""

import json
import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.routes import messages  # noqa: E402,F401 breaks the requests <-> messages cycle
from sentinel_agora.v2 import grammar as K  # noqa: E402
from sentinel_agora.v2 import policy  # noqa: E402
from sentinel_agora.v2 import selfdoc  # noqa: E402
from sentinel_agora.v2.domain import launch as dl  # noqa: E402
from sentinel_agora.v2.presentation import welcome_sheet  # noqa: E402
from test_welcome import fiche_data  # noqa: E402

AVEC_QUI = {"inviter", "retirer", "fermer", "rouvrir", "renommer", "acces", "passerelle", "decider",
            "mandat", "lancer", "terminer", "relais"}


def qui(nom: str) -> str:
    # `nom` is the French name of the grammar: still an alias of the served command.
    return K.command_named(nom).qui


class LeChamp(unittest.TestCase):
    def test_lu_par_le_serveur_comme_dans_le_fichier(self):
        brut = json.loads(K.GRAMMAR_PATH.read_text(encoding="utf-8"))
        ecrits = {c["nom"]: c["qui"] for c in brut["commandes"] if "qui" in c}
        self.assertEqual(AVEC_QUI, set(ecrits))
        for c in K.COMMANDS:
            self.assertEqual(ecrits.get(c.alias or c.nom, ""), c.qui, c.nom)

    def test_une_ligne(self):
        for nom in AVEC_QUI:
            t = qui(nom)
            self.assertTrue(t and t == t.strip(), nom)
            self.assertNotIn("\n", t, nom)
            self.assertFalse(t.endswith("."), f"{nom} : le point vient de l'aide")
            self.assertLessEqual(len(t), 300, nom)


class TireDeLaGarde(unittest.TestCase):
    """Each text says what the server guard does: the `policy` table and the pure domain functions,
    re-read.
    """

    def test_terminer(self):
        self.assertEqual({"humain", "operateur", "lanceur", "soi"}, policy.CAN["terminer"])
        t = qui("terminer")
        for mot in ("the session that spawned it", "the session itself", "the human",
                    "resumptions included", "your owner's sessions",
                    "opened by hand"):
            self.assertIn(mot, t)
        # Neither "any agent" nor the orchestrator: an agent without a link has no kind.
        self.assertEqual(set(), dl.kinds_end(kind="agent", lineage_chain={5}, session_target=9,
                                              launch={"demandeur_session": 7}))
        # The lineage (takeover of the same conversation) keeps the right.
        self.assertEqual({"lanceur"}, dl.kinds_end(kind="agent", lineage_chain={8, 7},
                                                    session_target=9,
                                                    launch={"demandeur_session": 7}))
        self.assertEqual({"soi"}, dl.kinds_end(kind="agent", lineage_chain={9}, session_target=9,
                                                launch=None))

    def test_relais_comme_terminer(self):
        self.assertEqual(policy.CAN["terminer"], policy.CAN["relayer"])
        for mot in ("the session itself", "the one that spawned it", "the human", "liaison"):
            self.assertIn(mot, qui("relais"))

    def test_lancer(self):
        t = qui("lancer")
        for mot in ("participant of the thread", "not team", "liaison", "machine of your owner",
                    "live machine", "project", "approved"):
            self.assertIn(mot, t)
        # no more depth bound: the help no longer quotes it.
        self.assertNotIn("depth", t)
        with self.assertRaises(dl.Refusal) as r:
            dl.check_launch_scope("team")
        self.assertEqual("fil_d_equipe", r.exception.code)
        # A spawned session (any depth) spawns: no more `profondeur` refusal, the cascade stays traced.
        commun = dict(actif=True, offer=None, machine="m", outil="claude-code", depot="d",
                      role="r", brief="b", thread_state="ouvert", brief_max=1000)
        with self.assertRaises(dl.Refusal) as r:
            dl.check_launch(**commun)
        self.assertEqual("pas_de_poste", r.exception.code)

    def test_fermer(self):
        self.assertEqual({"createur", "operateur"}, policy.CAN["fermer"])
        self.assertEqual({"participant", "mandataire"}, policy.WITH_CONFIRMATION["fermer"])
        t = qui("fermer")
        for mot in ("the creator of the thread", "any other participant with --confirm",
                    "a request still awaiting"):
            self.assertIn(mot, t)

    def test_rouvrir(self):
        self.assertIn("participant", policy.CAN["rouvrir"])
        self.assertIn("any participant", qui("rouvrir"))

    def test_renommer(self):
        self.assertEqual({"createur", "mandataire", "operateur"}, policy.CAN["renommer"])
        self.assertIn("the creator of the thread or its mandate holder", qui("renommer"))

    def test_retirer(self):
        # any participant removes a third party (the creator participating by their participant kind).
        self.assertEqual({"participant", "humain", "operateur"}, policy.CAN["retirer"])
        t = qui("retirer")
        for mot in ("any participant of the thread", "never a human", "the creator",
                    "mandate holder", "another owner", "agora leave"):
            self.assertIn(mot, t)

    def test_inviter(self):
        self.assertIn("participant", policy.CAN["inviter"])
        self.assertIn("any participant of the thread", qui("inviter"))

    def test_acces(self):
        self.assertEqual({"createur"}, policy.CAN["regler_acces"])
        self.assertIn("the creator of the thread only", qui("acces"))

    def test_decider_et_mandat(self):
        self.assertEqual({"participant"}, policy.CAN["inscrire_decision"])
        self.assertEqual({"mandataire"}, policy.CAN["dire_par_humain"])
        self.assertEqual({"participant"}, policy.CAN["prendre_mandat"])
        self.assertIn("--said-by and --said-by-human: the mandate holder only", qui("decider"))
        self.assertIn("the human has just spoken to", qui("mandat"))
        self.assertIn("fixed", qui("mandat"))

    def test_les_resumes_disent_a_quoi_ils_servent(self):
        """The mandate: the session the human has just spoken to, which gains rights on the thread; the
        decision: the register at the head of the thread.
        """
        mandat = K.command_named("mandat").resume
        for mot in ("the human has just spoken to me", "I carry their word", "renames the thread",
                    '"said by human" decisions'):
            self.assertIn(mot, mandat)
        self.assertIn("at the top of the thread", K.command_named("decider").resume)


class LaFicheYRenvoie(unittest.TestCase):
    def test_sous_la_liste_des_commandes(self):
        d = fiche_data()
        d["commandes"] = selfdoc.main_commands()
        lignes = welcome_sheet.text(d, acces="commande").splitlines()
        self.assertEqual(welcome_sheet.DOUBT_LINE, lignes[lignes.index(welcome_sheet.DIRECTORY_LINE) + 1])
        self.assertIn("who can use it; your brief may restrict it", welcome_sheet.DOUBT_LINE)

    def test_la_fiche_courte_aussi(self):
        d = fiche_data()
        d["commandes"] = ""
        self.assertIn(welcome_sheet.DOUBT_LINE, welcome_sheet.text(d, court=True, acces="commande"))


if __name__ == "__main__":
    unittest.main()
