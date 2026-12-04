"""Team threads for humans, the pure logic: creation ("team member" guard, no agent), scope view
(list and sheet), dimmed thread, the user's participation. Neither database nor server.

    ~/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_fils_equipe.py
"""

import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.domain import thread_scope as P  # noqa: E402
from sentinel_agora.v2.domain.thread_row import Thread  # noqa: E402
from sentinel_agora.v2.domain.refus import RefusDomaine  # noqa: E402

LOUIS, ESSAI, TIERS = 1, 2, 3
GENERAL, RECETTE = 10, 11
NOMS = {RECETTE: {"id": RECETTE, "name": "Recette", "organization": "Essai"}}


def agent(proprietaire):
    return P.Member(proprietaire)


def humain(utilisateur, equipes=()):
    return P.Member(utilisateur, humain=True, equipes=frozenset(equipes))


class OuvrirEquipe(unittest.TestCase):

    def test_la_portee_d_un_fil_d_equipe(self):
        self.assertEqual(P.equipe(RECETTE), P.Scope(P.TEAM, team_id=RECETTE))

    def test_un_membre_de_l_equipe_l_ouvre(self):
        P.guard_team_opening(RECETTE, {RECETTE, GENERAL})  # raises nothing

    def test_un_non_membre_recoit_404(self):
        with self.assertRaises(RefusDomaine) as c:
            P.guard_team_opening(RECETTE, {GENERAL})
        self.assertEqual(c.exception.status, 404)

    def test_une_equipe_inexistante_a_le_meme_404_que_celle_d_autrui(self):
        # No enumeration (rule 9): same refusal, same text.
        with self.assertRaises(RefusDomaine) as a:
            P.guard_team_opening(RECETTE, {GENERAL})
        with self.assertRaises(RefusDomaine) as b:
            P.guard_team_opening(999, {GENERAL})
        self.assertEqual(a.exception.status, b.exception.status)
        self.assertEqual(a.exception.body["error"], b.exception.body["error"])
        self.assertNotIn(str(RECETTE), a.exception.body["why"])

    def test_sans_equipe_rien_ne_s_ouvre(self):
        with self.assertRaises(RefusDomaine):
            P.guard_team_opening(RECETTE, set())

    def test_le_createur_humain_membre_est_admis_son_agent_non(self):
        p = P.equipe(RECETTE)
        self.assertTrue(P.admitted(p, humain(ESSAI, [RECETTE])))
        self.assertFalse(P.admitted(p, agent(ESSAI)))


class VueDeLaPortee(unittest.TestCase):

    def test_fil_personnel(self):
        v = P.vue(P.PERSONAL, None, NOMS)
        self.assertEqual(v, {"scope": "personal", "team": None, "team_visibility": None})

    def test_fil_d_equipe_porte_equipe_et_organisation(self):
        v = P.vue(P.TEAM, RECETTE, NOMS)
        self.assertEqual(v["scope"], "team")
        self.assertEqual(v["team"], {"id": RECETTE, "name": "Recette",
                                     "organization": "Essai"})

    def test_equipe_non_nommee_reste_un_fil_d_equipe(self):
        v = P.vue(P.TEAM, 77, NOMS)
        self.assertEqual(v["scope"], "team")
        self.assertEqual(v["team"], {"id": 77, "name": None, "organization": None})

    def test_le_fil_lit_sa_portee_en_base(self):
        t = Thread.depuis_row({"id": 1, "type": "ferme", "state": "ouvert",
                            "scope": "team", "owner_user_id": None, "team_id": RECETTE})
        self.assertEqual((t.scope, t.team_id, t.owner_user_id), ("team", RECETTE, None))

    def test_un_fil_sans_colonne_de_portee_est_personnel(self):
        t = Thread.depuis_row({"id": 1, "type": "ferme", "state": "ouvert"})
        self.assertEqual(t.scope, "personal")


class Attenue(unittest.TestCase):

    def test_fil_d_equipe_sans_agent_a_moi_est_attenue(self):
        self.assertTrue(P.softened(P.TEAM, LOUIS, [humain(ESSAI), humain(LOUIS)]))

    def test_fil_d_equipe_avec_un_de_mes_agents_ne_l_est_pas(self):
        self.assertFalse(P.softened(P.TEAM, LOUIS, [humain(ESSAI), agent(LOUIS)]))

    def test_l_agent_d_un_autre_ne_compte_pas(self):
        self.assertTrue(P.softened(P.TEAM, LOUIS, [agent(ESSAI)]))

    def test_un_fil_personnel_n_est_jamais_attenue(self):
        self.assertFalse(P.softened(P.PERSONAL, LOUIS, []))


class ParticipeEnPersonne(unittest.TestCase):

    def test_ma_ligne_humaine_participe(self):
        self.assertTrue(P.participe(LOUIS, [humain(ESSAI), humain(LOUIS)]))

    def test_la_ligne_humaine_d_un_autre_ne_compte_pas(self):
        self.assertFalse(P.participe(LOUIS, [humain(ESSAI)]))

    def test_mon_agent_n_est_pas_ma_ligne_humaine(self):
        self.assertFalse(P.participe(LOUIS, [agent(LOUIS)]))


class NonReveille(unittest.TestCase):
    """The ticket's guard: a member who reads without taking part is not woken up; only
    participants receive (rule 11). Reading (`voit`) and admission to receive (`admis`) are two
    questions.
    """

    def test_il_voit_le_fil_sans_y_etre_participant(self):
        p = P.equipe(RECETTE)
        membres = [humain(ESSAI, [RECETTE])]
        self.assertTrue(P.sees(LOUIS, p, [RECETTE], membres))
        self.assertFalse(P.participe(LOUIS, membres))

    def test_un_utilisateur_hors_equipe_ne_le_voit_pas(self):
        p = P.equipe(RECETTE)
        self.assertFalse(P.sees(TIERS, p, [GENERAL], [humain(ESSAI, [RECETTE])]))


if __name__ == "__main__":
    unittest.main()
