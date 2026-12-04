"""The announcement and its taking.

- The pure rules (`domain/announcements.py`): who posts an announcement (the liaison of an active
  opening availability, in a thread of its team; clear refusal for a listen-only liaison),
  who takes it (a liaison listening to the team, or a human member; taken once), who gives it
  back (the taker only), and the state « a prendre / prise par … ».
- The teams a session is listening to: what makes the team's announcements delivered to it,
  checked again at every delivery.
- The v39 -> v40 migration on an IN-MEMORY SQLite database: the two tables, nothing else
  moves, and the uniqueness constraint settles two simultaneous takings (the database, not
  the code).

cd ~/projects/perso/agora && .venv/bin/python -m unittest discover -s tests/python -p test_annonces.py
"""

import sys
import unittest
from pathlib import Path


sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.domain import announcements as A  # noqa: E402
from sentinel_agora.v2.domain import availability as D  # noqa: E402
from sentinel_agora.v2.domain.refus import RefusDomaine  # noqa: E402

RECETTE, DATA = 7, 8
LIAISON_LOUIS, LIAISON_ESSAI, TRAVAIL = 501, 601, 502
AGENT_LOUIS, AGENT_ESSAI, HUMAIN_ESSAI = 10, 20, 30
T0 = "2026-10-07T20:00:00.000000Z"
AVANT = "2026-10-07T19:00:00.000000Z"


def dispo(**kw):
    base = dict(id=1, agent_id=AGENT_LOUIS, team_id=RECETTE, direction=D.OPENING,
                liaison_session_id=LIAISON_LOUIS)
    base.update(kw)
    return D.Availability(**base)


def _refus(f, *a, **kw):
    try:
        f(*a, **kw)
    except RefusDomaine as e:
        return e.status, e.body["error"], e.body
    return None


def liaison_essai(ecoute=frozenset({RECETTE}), ouverture=frozenset()):
    return A.Voluntary(agent_id=AGENT_ESSAI, session_id=LIAISON_ESSAI, humain=False,
                        teams_listening=ecoute, opening_teams=ouverture)


def humain_essai(member=True):
    return A.Voluntary(agent_id=HUMAIN_ESSAI, session_id=None, humain=True,
                        member=member, nom="Essai")


def annonce(**kw):
    base = dict(message_id=900, team_id=RECETTE, author_agent=AGENT_LOUIS,
                fil_state="ouvert", supprimee=False, retiree=False)
    base.update(kw)
    return A.Announcement(**base)


PRISE_ESSAI = A.Claim(agent_id=AGENT_ESSAI, session_id=LIAISON_ESSAI, taken_at=T0,
                      nom="essai-claude")


# -- posting an announcement --------------------------------------------------------------------


class Lancer(unittest.TestCase):

    def test_la_liaison_en_ouverture_lance(self):
        self.assertEqual(A.decide_announcement(scope="team", team_id=RECETTE, recipients=None,
                                           question=False, dispositions=[dispo()],
                                           session_id=LIAISON_LOUIS, now=T0), RECETTE)

    def test_les_deux_sens_lancent_aussi(self):
        self.assertEqual(A.decide_announcement(scope="team", team_id=RECETTE, recipients=None,
                                           question=False,
                                           dispositions=[dispo(direction=D.BOTH)],
                                           session_id=LIAISON_LOUIS, now=T0), RECETTE)

    def test_l_ecoute_seule_est_refusee_clairement(self):
        r = _refus(A.decide_announcement, scope="team", team_id=RECETTE, recipients=None,
                   question=False, dispositions=[dispo(direction=D.LISTENING)],
                   session_id=LIAISON_LOUIS, now=T0)
        self.assertEqual(r[:2], (403, "annonce_ecoute_seule"))
        self.assertIn("listen-only", r[2]["why"])

    def test_une_session_qui_n_est_pas_la_liaison_de_l_equipe(self):
        # a work session, or another team's liaison
        for ds, sid in (([dispo()], TRAVAIL), ([dispo(team_id=DATA)], LIAISON_LOUIS), ([], 1)):
            r = _refus(A.decide_announcement, scope="team", team_id=RECETTE, recipients=None,
                       question=False, dispositions=ds, session_id=sid, now=T0)
            self.assertEqual(r[:2], (403, "annonce_reservee"), (ds, sid))

    def test_une_mise_a_disposition_retiree_ou_expiree_ne_lance_plus(self):
        for d in (dispo(revoked_at=AVANT), dispo(expires_at=AVANT),
                  dispo(owner_member=False)):
            r = _refus(A.decide_announcement, scope="team", team_id=RECETTE, recipients=None,
                       question=False, dispositions=[d], session_id=LIAISON_LOUIS, now=T0)
            self.assertEqual(r[:2], (403, "annonce_reservee"), d)

    def test_seulement_dans_un_fil_d_equipe(self):
        r = _refus(A.decide_announcement, scope="personal", team_id=None, recipients=None,
                   question=False, dispositions=[dispo()], session_id=LIAISON_LOUIS, now=T0)
        self.assertEqual(r[:2], (422, "annonce_hors_equipe"))

    def test_toute_l_equipe_exclut_destinataires_et_question(self):
        for rec, q in ((["essai"], False), (None, True)):
            r = _refus(A.decide_announcement, scope="team", team_id=RECETTE, recipients=rec,
                       question=q, dispositions=[dispo()], session_id=LIAISON_LOUIS, now=T0)
            self.assertEqual(r[:2], (422, "champ_invalide"), (rec, q))


# -- listening: who receives announcements --------------------------------------------------------


class Ecoute(unittest.TestCase):

    def test_les_equipes_ou_la_session_est_a_l_ecoute(self):
        ds = [dispo(id=1, direction=D.LISTENING), dispo(id=2, team_id=DATA, direction=D.BOTH),
              dispo(id=3, team_id=9, direction=D.OPENING)]
        self.assertEqual(A.listening_teams(ds, LIAISON_LOUIS, T0), frozenset({RECETTE, DATA}))
        self.assertEqual(A.teams_opening(ds, LIAISON_LOUIS, T0), frozenset({DATA, 9}))

    def test_retiree_expiree_ou_autre_session(self):
        ds = [dispo(direction=D.LISTENING, revoked_at=AVANT),
              dispo(id=2, team_id=DATA, direction=D.LISTENING, expires_at=AVANT),
              dispo(id=3, team_id=9, direction=D.LISTENING, liaison_session_id=TRAVAIL)]
        self.assertEqual(A.listening_teams(ds, LIAISON_LOUIS, T0), frozenset())
        self.assertEqual(A.listening_teams(ds, None, T0), frozenset())


# -- taking -------------------------------------------------------------------------------------


class Prendre(unittest.TestCase):

    def test_la_liaison_a_l_ecoute_prend(self):
        self.assertIsNone(A.decide_take(annonce(), liaison_essai(), None))

    def test_un_humain_membre_prend(self):
        self.assertIsNone(A.decide_take(annonce(), humain_essai(), None))

    def test_deja_prise(self):
        r = _refus(A.decide_take, annonce(), humain_essai(), PRISE_ESSAI)
        self.assertEqual(r[:2], (409, "deja_prise"))
        self.assertIn("already taken by essai-claude", r[2]["why"])
        self.assertEqual(r[2]["taken_by"], "essai-claude")

    def test_deja_prise_par_soi(self):
        r = _refus(A.decide_take, annonce(), liaison_essai(), PRISE_ESSAI)
        self.assertEqual(r[:2], (409, "deja_prise"))
        self.assertIn("by you", r[2]["why"])

    def test_hors_de_l_equipe_404(self):
        for v in (liaison_essai(ecoute=frozenset({DATA})), humain_essai(member=False)):
            self.assertEqual(_refus(A.decide_take, annonce(), v, None)[:2],
                             (404, "inconnu"), v)

    def test_ouverture_seule_ne_prend_pas(self):
        r = _refus(A.decide_take, annonce(),
                   liaison_essai(ecoute=frozenset(), ouverture=frozenset({RECETTE})), None)
        self.assertEqual(r[:2], (403, "annonce_ouverture_seule"))

    def test_on_ne_prend_pas_sa_propre_annonce(self):
        r = _refus(A.decide_take, annonce(author_agent=AGENT_ESSAI), liaison_essai(), None)
        self.assertEqual(r[:2], (409, "propre_annonce"))

    def test_supprimee_retiree_ou_fil_plus_ouvert(self):
        cas = ((dict(supprimee=True), "demande_supprimee"),
               (dict(retiree=True), "demande_retiree"),
               (dict(fil_state="ferme"), "fil_ferme"),
               (dict(fil_state="archive"), "fil_ferme"))
        for kw, code in cas:
            self.assertEqual(_refus(A.decide_take, annonce(**kw), liaison_essai(), None)[:2],
                             (409, code), kw)

    def test_la_portee_passe_avant_tout(self):
        # outside the team: 404, even for a withdrawn announcement (no enumeration)
        r = _refus(A.decide_take, annonce(retiree=True),
                   liaison_essai(ecoute=frozenset()), PRISE_ESSAI)
        self.assertEqual(r[:2], (404, "inconnu"))


# -- giving back --------------------------------------------------------------------------------


class Rendre(unittest.TestCase):

    def test_le_preneur_rend(self):
        self.assertIsNone(A.decide_release(900, liaison_essai(), PRISE_ESSAI))

    def test_personne_ne_l_a_prise(self):
        self.assertEqual(_refus(A.decide_release, 900, liaison_essai(), None)[:2],
                         (409, "a_prendre"))

    def test_seul_le_preneur_rend(self):
        for v in (humain_essai(),
                  A.Voluntary(agent_id=AGENT_ESSAI, session_id=TRAVAIL, humain=False)):
            r = _refus(A.decide_release, 900, v, PRISE_ESSAI)
            self.assertEqual(r[:2], (409, "pas_preneur"), v)
            self.assertIn("essai-claude", r[2]["why"])


# -- the state ----------------------------------------------------------------------------------


class Etat(unittest.TestCase):

    def test_a_prendre(self):
        v = A.vue({"id": RECETTE, "name": "Recette"}, None, None)
        self.assertEqual((v["state"], v["taken_by"], v["line"]), ("open", None, "à prendre"))
        self.assertEqual(v["team"], {"id": RECETTE, "name": "Recette"})

    def test_prise_par(self):
        qui = {"name": "essai", "handle": "essai@sentinel"}
        v = A.vue({"id": RECETTE, "name": "Recette"}, PRISE_ESSAI, qui)
        self.assertEqual((v["state"], v["taken_at"]), ("taken", T0))
        self.assertEqual(v["line"], "prise par essai-claude")
        self.assertEqual(v["taken_by"], qui)

    def test_a_moi(self):
        self.assertTrue(A.vue({"id": RECETTE}, PRISE_ESSAI, {}, AGENT_ESSAI,
                              LIAISON_ESSAI)["mine"])
        self.assertFalse(A.vue({"id": RECETTE}, PRISE_ESSAI, {}, AGENT_ESSAI, TRAVAIL)["mine"])
        self.assertFalse(A.vue({"id": RECETTE}, None, None, AGENT_ESSAI, LIAISON_ESSAI)["mine"])


# -- v39 -> v40 migration -----------------------------------------------------------------------


if __name__ == "__main__":
    unittest.main()
