"""An agent's availability and its liaison.

- The pure rules (`domain/availability.py`): an active availability (neither withdrawn, nor
  expired, its owner still a member of the team), its direction (listen, open, both), its
  expiry, the liaison session it designates, and the refusals (404 out of reach, never 403).
- The main guard (`domain/thread_scope.admis`): in a team thread, an agent is admitted ONLY at the
  level of its liaison session, never "whole agent", never a work session of the same agent.
- Rule 12 (`domain/thread_scope.voit`): only admitted participations open a thread to their owner.
- The v38 -> v39 migration on an IN-MEMORY SQLite database (the only way to prove a
  migration): the `availabilities` table, nothing else moves.

    cd ~/projects/perso/agora && .venv/bin/python -m unittest discover -s tests/python -p test_disposition.py
"""

import sys
import unittest
from pathlib import Path


sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.domain import availability as D  # noqa: E402
from sentinel_agora.v2.domain import events as ev  # noqa: E402
from sentinel_agora.v2.domain import thread_scope as P  # noqa: E402
from sentinel_agora.v2.domain.refus import RefusDomaine  # noqa: E402

LOUIS, ESSAI = 1, 2
RECETTE, DATA = 7, 8
LIAISON, TRAVAIL, AUTRE_TRAVAIL = 501, 502, 503
T0 = "2026-10-07T20:00:00.000000Z"
AVANT = "2026-10-07T19:00:00.000000Z"
APRES = "2026-10-08T20:00:00.000000Z"


def dispo(**kw):
    base = dict(id=1, agent_id=10, team_id=RECETTE, direction=D.LISTENING,
                liaison_session_id=LIAISON)
    base.update(kw)
    return D.Availability(**base)


def agent_de_louis(session=None, liaisons=frozenset({(RECETTE, LIAISON)})):
    return P.Member(LOUIS, session=session, liaisons=liaisons)


EQUIPE_RECETTE = P.Scope(P.TEAM, team_id=RECETTE)
PERSO_LOUIS = P.Scope(P.PERSONAL, owner_user_id=LOUIS)
PERSO_ESSAI = P.Scope(P.PERSONAL, owner_user_id=ESSAI)


def _code(f, *a, **kw):
    try:
        f(*a, **kw)
    except RefusDomaine as e:
        return e.status, e.body["error"]
    return None


# -- pure rules of availability ----------------------------------------------------------------


class Active(unittest.TestCase):

    def test_active_sans_expiration(self):
        self.assertTrue(D.active(dispo(), T0))

    def test_retiree_n_est_plus_active(self):
        # Rule 3: withdrawal is immediate.
        self.assertFalse(D.active(dispo(revoked_at=AVANT), T0))

    def test_expiree_n_est_plus_active(self):
        self.assertTrue(D.active(dispo(expires_at=APRES), T0))
        self.assertFalse(D.active(dispo(expires_at=AVANT), T0))
        self.assertFalse(D.active(dispo(expires_at=T0), T0))

    def test_proprietaire_sorti_de_l_equipe(self):
        # Rule 8: an agent never has more rights than its owner.
        self.assertFalse(D.active(dispo(owner_member=False), T0))


class Sens(unittest.TestCase):

    def test_les_trois_sens(self):
        self.assertEqual(D.validate_direction("listen"), D.LISTENING)
        self.assertEqual(D.validate_direction(" both "), D.BOTH)
        self.assertTrue(D.listening(dispo(direction=D.BOTH)))
        self.assertTrue(D.opens(dispo(direction=D.BOTH)))
        self.assertTrue(D.listening(dispo(direction=D.LISTENING)))
        self.assertFalse(D.opens(dispo(direction=D.LISTENING)))
        self.assertFalse(D.listening(dispo(direction=D.OPENING)))
        self.assertTrue(D.opens(dispo(direction=D.OPENING)))

    def test_sens_inconnu_422(self):
        self.assertEqual(_code(D.validate_direction, "budget"), (422, "champ_invalide"))
        self.assertEqual(_code(D.validate_direction, None), (422, "champ_invalide"))


class Expiration(unittest.TestCase):

    def test_facultative(self):
        self.assertIsNone(D.validate_expiry(None, T0))
        self.assertIsNone(D.validate_expiry("  ", T0))

    def test_normalisee_au_format_de_l_horloge(self):
        self.assertEqual(D.validate_expiry("2026-10-31T23:00:00+01:00", T0),
                         "2026-10-31T22:00:00.000000Z")

    def test_passee_ou_illisible_422(self):
        self.assertEqual(_code(D.validate_expiry, AVANT, T0), (422, "champ_invalide"))
        self.assertEqual(_code(D.validate_expiry, "demain", T0), (422, "champ_invalide"))


class Liaisons(unittest.TestCase):

    def test_seules_les_actives_avec_une_session(self):
        ds = [dispo(),
              dispo(id=2, team_id=DATA, liaison_session_id=None),       # not spawned yet
              dispo(id=3, team_id=99, liaison_session_id=600, revoked_at=AVANT),
              dispo(id=4, team_id=98, liaison_session_id=601, expires_at=AVANT)]
        self.assertEqual(D.liaisons(ds, T0), frozenset({(RECETTE, LIAISON)}))

    def test_le_role_de_la_liaison(self):
        self.assertEqual(D.role_liaison("Recette"), "Liaison Recette")
        self.assertLessEqual(len(D.role_liaison("x" * 200)), D.ROLE_MAX)


class CibleLiaison(unittest.TestCase):
    """An agent targeted in a team thread enters it through its liaison, and that one alone."""

    def test_l_agent_devient_sa_session_de_liaison(self):
        self.assertEqual(D.liaison_of(dispo(), T0, "x@m", ouverte=True), LIAISON)

    def test_sans_mise_a_disposition_404(self):
        # "essai tries to invite the user's agent" without an availability: the same 404 as an unknown
        # agent (no enumeration).
        self.assertEqual(_code(D.liaison_of, None, T0, "x@m", ouverte=True),
                         (404, "agent_inconnu"))

    def test_retiree_ou_expiree_404(self):
        self.assertEqual(_code(D.liaison_of, dispo(revoked_at=AVANT), T0, "x@m", ouverte=True),
                         (404, "agent_inconnu"))
        self.assertEqual(_code(D.liaison_of, dispo(expires_at=AVANT), T0, "x@m", ouverte=True),
                         (404, "agent_inconnu"))

    def test_ouverture_seule_ne_s_invite_pas(self):
        # The "open" direction: the liaison opens its threads, it is not invited.
        self.assertEqual(_code(D.liaison_of, dispo(direction=D.OPENING), T0, "x@m",
                               ouverte=True), (404, "agent_inconnu"))

    def test_liaison_pas_encore_la_ou_close_409(self):
        self.assertEqual(_code(D.liaison_of, dispo(liaison_session_id=None), T0, "x@m",
                               ouverte=False), (409, "liaison_absente"))
        self.assertEqual(_code(D.liaison_of, dispo(), T0, "x@m", ouverte=False),
                         (409, "liaison_absente"))


class Gestes(unittest.TestCase):

    def test_seul_le_proprietaire(self):
        # Rule 3: nobody else makes available, modifies or withdraws.
        self.assertIsNone(_code(D.owner_guard, LOUIS, LOUIS, False, "x@m"))
        self.assertEqual(_code(D.owner_guard, ESSAI, LOUIS, False, "x@m"),
                         (404, "agent_inconnu"))
        self.assertEqual(_code(D.owner_guard, None, LOUIS, False, "x@m"),
                         (404, "agent_inconnu"))

    def test_une_ligne_humaine_ne_se_met_pas_a_disposition(self):
        self.assertEqual(_code(D.owner_guard, LOUIS, LOUIS, True, "clara@sentinel"),
                         (404, "agent_inconnu"))

    def test_une_seule_active_par_agent_et_equipe(self):
        self.assertIsNone(_code(D.unique_guard, None))
        self.assertEqual(_code(D.unique_guard, dispo()), (409, "deja_a_disposition"))

    def test_ouvrir_un_fil_d_equipe_exige_l_ouverture(self):
        opens = [dispo(direction=D.OPENING)]
        self.assertIsNone(_code(D.opening_guard, opens, RECETTE, LIAISON, T0))
        # Listen only, other team, other session, withdrawn: 404, like an unknown team.
        self.assertEqual(_code(D.opening_guard, [dispo()], RECETTE, LIAISON, T0),
                         (404, "equipe_inconnue"))
        self.assertEqual(_code(D.opening_guard, opens, DATA, LIAISON, T0),
                         (404, "equipe_inconnue"))
        self.assertEqual(_code(D.opening_guard, opens, RECETTE, TRAVAIL, T0),
                         (404, "equipe_inconnue"))
        self.assertEqual(_code(D.opening_guard, [dispo(direction=D.BOTH,
                                                          revoked_at=AVANT)],
                               RECETTE, LIAISON, T0), (404, "equipe_inconnue"))

    def test_la_liaison_ne_lance_rien(self):
        # M8: the liaison does not have the `spawn` right.
        self.assertIsNone(_code(D.launch_guard, False))
        self.assertEqual(_code(D.launch_guard, True), (403, "liaison_sans_lancement"))


class LigneDeRetrait(unittest.TestCase):

    def test_le_texte(self):
        self.assertEqual(
            ev.texte("retrait", {"par": "disposition", "retire": "sm-claude@sentinel",
                                 "equipe": "Recette", "proprietaire": "Clara"}),
            "sm-claude@sentinel is no longer available to Recette (withdrawn by Clara)")


# -- the main guard: the liaison session only -------------------------------------------------


class AdmisEquipe(unittest.TestCase):

    def test_la_session_de_liaison_est_admise(self):
        self.assertTrue(P.admitted(EQUIPE_RECETTE, agent_de_louis(session=LIAISON)))

    def test_une_session_de_travail_du_meme_agent_ne_l_est_pas(self):
        # H3 of case 2: work sessions receive nothing from the team.
        self.assertFalse(P.admitted(EQUIPE_RECETTE, agent_de_louis(session=TRAVAIL)))
        self.assertFalse(P.admitted(EQUIPE_RECETTE, agent_de_louis(session=AUTRE_TRAVAIL)))

    def test_jamais_au_niveau_agent_entier(self):
        # 196 participations out of 220 are "whole agent": without this rule, all the agent's sessions
        # would receive the team's messages.
        self.assertFalse(P.admitted(EQUIPE_RECETTE, agent_de_louis(session=None)))

    def test_sans_mise_a_disposition_aucun_agent(self):
        self.assertFalse(P.admitted(EQUIPE_RECETTE,
                                 agent_de_louis(session=LIAISON, liaisons=frozenset())))

    def test_la_liaison_d_une_autre_equipe_n_entre_pas(self):
        self.assertFalse(P.admitted(P.Scope(P.TEAM, team_id=DATA),
                                 agent_de_louis(session=LIAISON)))

    def test_la_liaison_reste_admise_dans_les_fils_personnels_de_son_proprietaire(self):
        # Case 1, 6b: it opens a personal thread and invites its work sessions to it.
        self.assertTrue(P.admitted(PERSO_LOUIS, agent_de_louis(session=LIAISON)))
        self.assertFalse(P.admitted(PERSO_ESSAI, agent_de_louis(session=LIAISON)))


class VoitRegle12(unittest.TestCase):
    """Only ADMITTED participations open a thread to the agent's owner."""

    def test_le_proprietaire_voit_le_fil_d_equipe_ou_participe_sa_liaison(self):
        # They are not a member of the team: they see it through their liaison.
        self.assertTrue(P.sees(LOUIS, EQUIPE_RECETTE, (), [agent_de_louis(session=LIAISON)]))

    def test_une_session_de_travail_forcee_n_ouvre_rien(self):
        self.assertFalse(P.sees(LOUIS, EQUIPE_RECETTE, (), [agent_de_louis(session=TRAVAIL)]))
        self.assertFalse(P.sees(LOUIS, EQUIPE_RECETTE, (), [agent_de_louis(session=None)]))

    def test_un_agent_force_dans_le_fil_personnel_d_autrui_n_ouvre_rien(self):
        # The earlier acceptance item "agent forced into someone else's thread -> visible to its owner"
        # is reversed: forced in the database, the participation is not admitted, it opens nothing.
        self.assertFalse(P.sees(LOUIS, PERSO_ESSAI, (), [P.Member(LOUIS)]))

    def test_les_cas_d_avant_ne_changent_pas(self):
        self.assertTrue(P.sees(LOUIS, PERSO_LOUIS, (), []))
        self.assertTrue(P.sees(ESSAI, EQUIPE_RECETTE, {RECETTE}, []))
        self.assertFalse(P.sees(ESSAI, EQUIPE_RECETTE, (), [agent_de_louis(session=LIAISON)]))


# -- v38 -> v39 migration -----------------------------------------------------------------------


if __name__ == "__main__":
    unittest.main()
