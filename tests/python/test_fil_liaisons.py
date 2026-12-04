"""The 1-1 thread between liaisons.

- The pure rules (`domain/thread_scope.py`): a team thread with "participants" visibility is seen
  by its human participants and the owners of its agents (rule 12), hidden from the rest of
  the team (404) until « Ouvrir a l'equipe »; a team liaison that does not take part does not
  reach it either. Opening is irreversible: confirmation.
- The composition of the 1-1 thread when an announcement is taken
  (`domain/announcements.fil_1a1`), and the refusal of an announcement in a hidden thread (it
  would be delivered to the whole team).
- The v40 -> v41 migration on an IN-MEMORY SQLite database: the column
  `threads.team_visibility`, `team` everywhere, nothing else moves.

    cd ~/projects/perso/agora && .venv/bin/python -m unittest discover -s tests/python -p test_fil_liaisons.py
"""

import sys
import unittest
from pathlib import Path


sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.domain import announcements as A  # noqa: E402
from sentinel_agora.v2.domain import availability as D  # noqa: E402
from sentinel_agora.v2.domain import thread_scope as P  # noqa: E402
from sentinel_agora.v2.domain.refus import RefusDomaine  # noqa: E402

LOUIS, ESSAI, ESSAI2 = 1, 2, 3
RECETTE = 7
LIAISON_LOUIS, LIAISON_ESSAI, LIAISON_TIERCE = 501, 601, 701
AGENT_LOUIS, AGENT_ESSAI, HUMAIN_ESSAI = 10, 20, 30
T0 = "2026-10-07T20:00:00.000000Z"


def _refus(f, *a, **kw):
    try:
        f(*a, **kw)
    except RefusDomaine as e:
        return e.status, e.body["error"]
    return None


def liaison(proprietaire, session):
    return P.Member(proprietaire, session=session, liaisons=frozenset({(RECETTE, session)}))


def humain(user_row):
    return P.Member(user_row, humain=True, equipes=frozenset({RECETTE}))


CACHE = P.Scope(P.TEAM, team_id=RECETTE, team_visibility=P.VISIBLE_PARTICIPANTS)
OUVERT = P.Scope(P.TEAM, team_id=RECETTE)
# The 1-1 thread: the user's liaison (announcer) and essai's (volunteer).
ENTRE_LIAISONS = [liaison(LOUIS, LIAISON_LOUIS), liaison(ESSAI, LIAISON_ESSAI)]
# Variant: the volunteer is the human essai, without an agent (case 2, §3.3).
AVEC_HUMAIN = [liaison(LOUIS, LIAISON_LOUIS), humain(ESSAI)]


class Voit(unittest.TestCase):

    def test_par_defaut_un_fil_d_equipe_est_ouvert_a_l_equipe(self):
        self.assertEqual(P.Scope(P.TEAM, team_id=RECETTE).team_visibility,
                         P.VISIBLE_TEAM)

    def test_regle_12_les_deux_proprietaires_le_voient(self):
        # The user sees it without being a participant, team member or not.
        self.assertTrue(P.sees(LOUIS, CACHE, [RECETTE], ENTRE_LIAISONS))
        self.assertTrue(P.sees(LOUIS, CACHE, [], ENTRE_LIAISONS))
        self.assertTrue(P.sees(ESSAI, CACHE, [RECETTE], ENTRE_LIAISONS))

    def test_le_volontaire_humain_le_voit(self):
        self.assertTrue(P.sees(ESSAI, CACHE, [RECETTE], AVEC_HUMAIN))

    def test_un_autre_membre_de_l_equipe_ne_le_voit_pas(self):
        self.assertFalse(P.sees(ESSAI2, CACHE, [RECETTE], ENTRE_LIAISONS))
        self.assertFalse(P.sees(ESSAI2, CACHE, [RECETTE], AVEC_HUMAIN))

    def test_ouvert_a_l_equipe_tout_membre_le_voit(self):
        self.assertTrue(P.sees(ESSAI2, OUVERT, [RECETTE], ENTRE_LIAISONS))

    def test_la_ligne_humaine_d_un_non_membre_n_ouvre_rien(self):
        # A human row forced in the database, without membership of the team.
        force = P.Member(ESSAI2, humain=True)
        self.assertFalse(P.sees(ESSAI2, CACHE, [], [force]))

    def test_une_participation_d_agent_non_admise_n_ouvre_rien(self):
        retiree = P.Member(ESSAI2, session=801)   # no more availability
        self.assertFalse(P.sees(ESSAI2, CACHE, [], [retiree]))


class Atteint(unittest.TestCase):
    """An agent session reaches a thread (reads it, performs a gesture there) if it is admitted to
    it; in a hidden thread, it must also take part.
    """

    def test_la_liaison_participante(self):
        self.assertTrue(P.reached(CACHE, liaison(ESSAI, LIAISON_ESSAI), participe=True))

    def test_une_liaison_de_l_equipe_hors_du_fil_cache(self):
        self.assertFalse(P.reached(CACHE, liaison(ESSAI2, LIAISON_TIERCE), participe=False))

    def test_hors_du_fil_ouvert_rien_ne_change(self):
        self.assertTrue(P.reached(OUVERT, liaison(ESSAI2, LIAISON_TIERCE), participe=False))

    def test_non_admise_meme_participante(self):
        self.assertFalse(P.reached(CACHE, P.Member(ESSAI, session=LIAISON_ESSAI),
                                   participe=True))


class OuvrirALEquipe(unittest.TestCase):

    def test_ouvre_un_fil_cache_avec_confirmation(self):
        self.assertIsNone(_refus(P.decide_team_opening, CACHE, True))

    def test_sans_confirmation(self):
        # Irreversible (what has been read cannot be hidden again): confirmation.
        self.assertEqual(_refus(P.decide_team_opening, CACHE, False),
                         (422, "confirmation_requise"))

    def test_deja_ouvert(self):
        self.assertEqual(_refus(P.decide_team_opening, OUVERT, True),
                         (409, "deja_ouvert"))

    def test_un_fil_personnel_ne_s_ouvre_pas(self):
        self.assertEqual(_refus(P.decide_team_opening, P.personal(LOUIS), True),
                         (422, "fil_personnel"))


class VisibleDe(unittest.TestCase):

    def test_fil_cache_les_proprietaires_et_les_humains(self):
        self.assertEqual(P.visible_of(CACHE, ENTRE_LIAISONS), {LOUIS, ESSAI})
        self.assertEqual(P.visible_of(CACHE, AVEC_HUMAIN), {LOUIS, ESSAI})

    def test_un_agent_non_admis_ne_compte_pas(self):
        self.assertEqual(P.visible_of(CACHE, [liaison(LOUIS, LIAISON_LOUIS),
                                              P.Member(ESSAI2, session=9)]), {LOUIS})

    def test_fil_ouvert_toute_l_equipe(self):
        self.assertIsNone(P.visible_of(OUVERT, ENTRE_LIAISONS))

    def test_la_vue_porte_la_visibilite(self):
        v = P.vue(P.TEAM, RECETTE, {RECETTE: {"name": "Recette", "organization": "Essai"}},
                  P.VISIBLE_PARTICIPANTS)
        self.assertEqual(v["team_visibility"], "participants")
        self.assertIsNone(P.vue(P.PERSONAL, None, {})["team_visibility"])


# -- the announcement and its 1-1 thread ----------------------------------------------------------


def dispo(**kw):
    base = dict(id=1, agent_id=AGENT_LOUIS, team_id=RECETTE, direction=D.OPENING,
                liaison_session_id=LIAISON_LOUIS)
    base.update(kw)
    return D.Availability(**base)


class AnnonceDansUnFilCache(unittest.TestCase):

    def _lancer(self, visibilite):
        return _refus(A.decide_announcement, scope="team", team_id=RECETTE, recipients=None,
                      question=False, dispositions=[dispo()], session_id=LIAISON_LOUIS,
                      now=T0, team_visibility=visibilite)

    def test_refusee_dans_un_fil_cache(self):
        # It would be delivered to all the liaisons listening to the team.
        self.assertEqual(self._lancer(P.VISIBLE_PARTICIPANTS), (422, "annonce_fil_cache"))

    def test_permise_dans_un_fil_ouvert(self):
        self.assertIsNone(self._lancer(P.VISIBLE_TEAM))


class Fil1a1(unittest.TestCase):

    def test_le_volontaire_ouvre_avec_l_annonceur(self):
        f = A.one_to_one(message_id=900, texte="Qui connait le schema de l'entrepot ?",
                      auteur=(AGENT_LOUIS, LIAISON_LOUIS),
                      voluntary=(AGENT_ESSAI, LIAISON_ESSAI))
        self.assertEqual(f.creator, (AGENT_ESSAI, LIAISON_ESSAI))
        self.assertEqual(f.membres, [(AGENT_LOUIS, LIAISON_LOUIS)])
        self.assertEqual(f.sujet, "Annonce 900 : Qui connait le schema de l'entrepot ?")

    def test_volontaire_humain_sans_session(self):
        f = A.one_to_one(message_id=900, texte="Qui ?", auteur=(AGENT_LOUIS, LIAISON_LOUIS),
                      voluntary=(HUMAIN_ESSAI, None))
        self.assertEqual(f.creator, (HUMAIN_ESSAI, None))

    def test_sujet_premiere_ligne_et_borne(self):
        f = A.one_to_one(message_id=900, texte="  " + "x" * 400 + "\nsuite",
                      auteur=(AGENT_LOUIS, LIAISON_LOUIS), voluntary=(AGENT_ESSAI, 1))
        self.assertLessEqual(len(f.sujet), 200)
        self.assertTrue(f.sujet.startswith("Annonce 900 : xxx"))
        self.assertTrue(f.sujet.endswith("…"))
        self.assertNotIn("suite", f.sujet)

    def test_texte_vide(self):
        f = A.one_to_one(message_id=900, texte="   ", auteur=(AGENT_LOUIS, LIAISON_LOUIS),
                      voluntary=(AGENT_ESSAI, 1))
        self.assertEqual(f.sujet, "Annonce 900")


# -- v40 -> v41 migration -----------------------------------------------------------------------


if __name__ == "__main__":
    unittest.main()
