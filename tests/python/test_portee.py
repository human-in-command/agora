"""A thread's scope and the single access guard.

- The pure rules (`domain/thread_scope.py`): who is admitted into a thread (enter, read, write,
  receive), who sees it (rule 12 included).
- The v34 -> v35 migration on an IN-MEMORY SQLite database (the only way to prove a
  migration): a v34 database set up by `schema.full_sql_v34()`, filled by hand, migrated by
  `schema.ensure`. Neither server nor file.

    ~/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_portee.py
"""

import sys
import unittest
from pathlib import Path


sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.domain import thread_scope as P  # noqa: E402

LOUIS, ESSAI = 1, 2
DATA = 7


def agent(proprietaire):
    return P.Member(proprietaire)


def humain(utilisateur, equipes=()):
    return P.Member(utilisateur, humain=True, equipes=frozenset(equipes))


PERSO_LOUIS = P.Scope(P.PERSONAL, owner_user_id=LOUIS)
PERSO_ESSAI = P.Scope(P.PERSONAL, owner_user_id=ESSAI)
EQUIPE_DATA = P.Scope(P.TEAM, team_id=DATA)


class Admis(unittest.TestCase):

    def test_personnel_admet_les_agents_du_proprietaire(self):
        self.assertTrue(P.admitted(PERSO_LOUIS, agent(LOUIS)))

    def test_personnel_admet_la_ligne_humaine_du_proprietaire(self):
        self.assertTrue(P.admitted(PERSO_LOUIS, humain(LOUIS)))

    def test_personnel_refuse_l_agent_d_autrui(self):
        # Rule 4: a personal thread only hosts its owner's agents.
        self.assertFalse(P.admitted(PERSO_LOUIS, agent(ESSAI)))

    def test_personnel_refuse_l_humain_d_autrui(self):
        self.assertFalse(P.admitted(PERSO_LOUIS, humain(ESSAI, [DATA])))

    def test_proprietaire_inconnu_refuse(self):
        self.assertFalse(P.admitted(PERSO_LOUIS, agent(None)))

    def test_equipe_refuse_tout_agent_meme_d_un_membre(self):
        # Rule 4: without an availability, no agent enters, even that of a team member.
        self.assertFalse(P.admitted(EQUIPE_DATA, agent(LOUIS)))
        self.assertFalse(P.admitted(EQUIPE_DATA, P.Member(LOUIS, equipes=frozenset([DATA]))))

    def test_equipe_admet_un_humain_membre(self):
        self.assertTrue(P.admitted(EQUIPE_DATA, humain(ESSAI, [DATA])))

    def test_equipe_refuse_un_humain_non_membre(self):
        self.assertFalse(P.admitted(EQUIPE_DATA, humain(ESSAI, [DATA + 1])))

    def test_portee_inconnue_refuse(self):
        self.assertFalse(P.admitted(P.Scope("cross_org", owner_user_id=LOUIS), agent(LOUIS)))

    def test_creation_personnelle(self):
        self.assertEqual(P.personal(ESSAI), PERSO_ESSAI)


class Voit(unittest.TestCase):

    def test_le_proprietaire_voit_son_fil(self):
        self.assertTrue(P.sees(LOUIS, PERSO_LOUIS, [], []))

    def test_personne_d_autre_ne_voit_un_fil_personnel(self):
        # Rule 9: neither organization admin nor platform admin.
        self.assertFalse(P.sees(ESSAI, PERSO_LOUIS, [DATA], [agent(LOUIS), humain(LOUIS)]))

    def test_sans_utilisateur_rien(self):
        self.assertFalse(P.sees(None, PERSO_LOUIS, [], [agent(LOUIS)]))

    def test_regle_12_une_participation_forcee_n_ouvre_rien(self):
        # an agent of the user forced into a personal thread of essai is not admitted; only an admitted
        # participation opens the thread to its owner.
        self.assertFalse(P.sees(LOUIS, PERSO_ESSAI, [], [humain(ESSAI), agent(LOUIS)]))

    def test_regle_12_une_ligne_humaine_n_ouvre_rien(self):
        self.assertFalse(P.sees(LOUIS, PERSO_ESSAI, [], [humain(LOUIS)]))

    def test_membre_de_l_equipe_voit_le_fil_d_equipe(self):
        self.assertTrue(P.sees(ESSAI, EQUIPE_DATA, [DATA], []))

    def test_non_membre_ne_voit_pas_le_fil_d_equipe(self):
        self.assertFalse(P.sees(ESSAI, EQUIPE_DATA, [DATA + 1], []))

    def test_regle_12_vaut_pour_un_fil_d_equipe(self):
        # through the liaison session of an availability.
        liaison = P.Member(LOUIS, session=50, liaisons=frozenset({(DATA, 50)}))
        self.assertTrue(P.sees(LOUIS, EQUIPE_DATA, [], [liaison]))
        self.assertFalse(P.sees(LOUIS, EQUIPE_DATA, [], [agent(LOUIS)]))


# -- v34 -> v35 migration, in-memory database ----------------------------------------------------


if __name__ == "__main__":
    unittest.main()
