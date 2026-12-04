"""Shared activity, visible to the owner.

Pure rules (`domain/partage.py`), without database or server:

- Network remains "my machines": a team thread only enters it if one of the user's agents is
  admitted to it (its liaison); being a team member is not enough; a personal thread, always
  (the `voit` guard ran before).
- The active liaisons of one's sessions (the « Organisation › Equipe » ring).
- What goes to the browser shows neither the machine, nor the repository, nor the
  `name@machine` handle of someone else's agent: participants, real-time balls (`recents`),
  Ariane log, latest messages.
- The other authors of a shared thread ("Who spoke"): name and owner, without a machine.
- An availability's « Activite <equipe> » card: the announcements posted or taken by the agent,
  who, when, state, link.

    cd ~/projects/perso/agora && .venv/bin/python -m unittest discover -s tests/python -p test_partage_reseau.py
"""

import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.domain import availability as D  # noqa: E402
from sentinel_agora.v2.domain import sharing as S  # noqa: E402
from sentinel_agora.v2.domain import thread_scope as P  # noqa: E402

LOUIS, ESSAI = 1, 2
TEAM = 7
LIAISON_LOUIS, TRAVAIL_LOUIS, LIAISON_ESSAI = 501, 502, 601
NOW = "2026-10-08T10:00:00.000000Z"

FIL_EQUIPE = P.Scope(P.TEAM, team_id=TEAM)
FIL_1A1 = P.Scope(P.TEAM, team_id=TEAM, team_visibility=P.VISIBLE_PARTICIPANTS)
FIL_PERSO = P.Scope(P.PERSONAL, owner_user_id=LOUIS)


def agent(proprietaire, session, liaison=None):
    return P.Member(proprietaire, session=session,
                    liaisons=frozenset({(TEAM, liaison)}) if liaison else frozenset())


def humain(proprietaire):
    return P.Member(proprietaire, humain=True, equipes=frozenset({TEAM}))


class DansReseau(unittest.TestCase):
    def test_fil_personnel_toujours(self):
        self.assertTrue(S.in_network(LOUIS, FIL_PERSO, []))

    def test_fil_equipe_avec_sa_liaison(self):
        self.assertTrue(S.in_network(LOUIS, FIL_EQUIPE, [
            agent(LOUIS, LIAISON_LOUIS, LIAISON_LOUIS), agent(ESSAI, LIAISON_ESSAI, LIAISON_ESSAI)]))

    def test_fil_1a1_avec_sa_liaison(self):
        self.assertTrue(S.in_network(LOUIS, FIL_1A1, [agent(LOUIS, LIAISON_LOUIS, LIAISON_LOUIS)]))

    def test_fil_equipe_sans_aucun_de_ses_agents(self):
        # A team member (they see the thread in Threads), but no agent of theirs: Network remains "my
        # machines".
        self.assertFalse(S.in_network(LOUIS, FIL_EQUIPE, [
            humain(LOUIS), agent(ESSAI, LIAISON_ESSAI, LIAISON_ESSAI)]))

    def test_participation_non_admise_ne_compte_pas(self):
        # A work session of the same agent (not the liaison), or a withdrawn availability: the
        # participation does not open it.
        self.assertFalse(S.in_network(LOUIS, FIL_EQUIPE, [agent(LOUIS, TRAVAIL_LOUIS, LIAISON_LOUIS)]))
        self.assertFalse(S.in_network(LOUIS, FIL_EQUIPE, [agent(LOUIS, LIAISON_LOUIS, None)]))

    def test_sans_utilisateur(self):
        self.assertFalse(S.in_network(None, FIL_EQUIPE, [agent(None, LIAISON_LOUIS, LIAISON_LOUIS)]))


class Liaisons(unittest.TestCase):
    def dispo(self, i, **kw):
        base = dict(id=i, agent_id=10, team_id=TEAM, direction=D.LISTENING,
                    liaison_session_id=LIAISON_LOUIS)
        base.update(kw)
        return D.Availability(**base)

    def test_seules_les_actives_tenues(self):
        ds = [self.dispo(1),
              self.dispo(2, team_id=8, revoked_at=NOW),
              self.dispo(3, team_id=9, expires_at="2026-10-01T00:00:00.000000Z"),
              self.dispo(4, team_id=11, liaison_session_id=None),
              self.dispo(5, team_id=12, owner_member=False)]
        self.assertEqual(S.session_liaisons(ds, NOW), {LIAISON_LOUIS: [TEAM]})

    def test_aucune(self):
        self.assertEqual(S.session_liaisons([], NOW), {})


class VuePartage(unittest.TestCase):
    NOMS = {TEAM: {"name": "Recette", "organization": "Essai"}}

    def test_personnel(self):
        self.assertIsNone(S.sharing_view(FIL_PERSO, self.NOMS))

    def test_equipe_et_1a1(self):
        self.assertEqual(S.sharing_view(FIL_EQUIPE, self.NOMS), {
            "team": {"id": TEAM, "name": "Recette", "organization": "Essai"},
            "visibility": "team"})
        self.assertEqual(S.sharing_view(FIL_1A1, self.NOMS)["visibility"], "participants")


A_MOI = {"liaison@sentinel", "clara@sentinel"}


class Masquage(unittest.TestCase):
    def test_derniers_messages(self):
        last3 = [{"id": 1, "author_code": "k4f2", "author_name": "essai-claude"},
                 {"id": 2, "author_code": "ab12", "author_name": "liaison"},
                 {"id": 3, "author_code": None, "author_name": "clara"}]
        out = S.last_seen_rows(last3, {"ab12"})
        self.assertEqual([m["author_code"] for m in out], [None, "ab12", None])
        self.assertTrue(out[0]["externe"])
        self.assertNotIn("externe", out[1])


class Externes(unittest.TestCase):
    def test_auteurs_d_autrui_par_fil(self):
        rows = [{"thread_id": 5, "author_agent": 20}, {"thread_id": 5, "author_agent": 20},
                {"thread_id": 5, "author_agent": 10}, {"thread_id": 5, "author_agent": 30},
                {"thread_id": 6, "author_agent": 20}, {"thread_id": 5, "author_agent": None}]
        auteurs = {20: {"proprietaire": ESSAI, "nom": "essai-claude", "humain": False,
                        "owner_name": "Essai"},
                   10: {"proprietaire": LOUIS, "nom": "liaison", "humain": False,
                        "owner_name": "Clara"},
                   30: {"proprietaire": ESSAI, "nom": "Essai", "humain": True,
                        "owner_name": "Essai"}}
        out = S.external(rows, {5}, LOUIS, auteurs)
        self.assertEqual(out, {5: [
            {"name": "essai-claude", "owner": "Essai", "humain": False, "messages": 2},
            {"name": "Essai", "owner": "Essai", "humain": True, "messages": 1}]})

    def test_fil_personnel_rien(self):
        self.assertEqual(S.external([{"thread_id": 5, "author_agent": 10}], set(), LOUIS,
                                    {10: {"proprietaire": LOUIS, "nom": "x", "humain": False,
                                          "owner_name": "Clara"}}), {})


class Activite(unittest.TestCase):
    """Agent 10 (the user) posted announcement 100 (taken by Essai, 1-1 opened), took Essai's
    announcement 200 then gave it back, and the team's announcement 300 does not concern it.
    """

    ANNONCES = [
        {"message_id": 100, "thread_id": 40, "subject": "Recette", "author_agent": 10,
         "author_name": "liaison", "author_owner": "Clara", "created_at": "2026-10-08T08:00:00Z",
         "extrait": "Qui connait le schema ?"},
        {"message_id": 200, "thread_id": 40, "subject": "Recette", "author_agent": 20,
         "author_name": "essai-claude", "author_owner": "Essai",
         "created_at": "2026-10-08T08:30:00Z", "extrait": "Qui relit ?"},
        {"message_id": 300, "thread_id": 41, "subject": "Autre", "author_agent": 20,
         "author_name": "essai-claude", "author_owner": "Essai",
         "created_at": "2026-10-08T09:00:00Z", "extrait": "Rien a voir"},
    ]
    PRISES = [
        {"message_id": 100, "agent_id": 20, "taken_at": "2026-10-08T08:05:00Z",
         "released_at": None, "released_reason": None, "name": "essai-claude",
         "owner": "Essai"},
        {"message_id": 200, "agent_id": 10, "taken_at": "2026-10-08T08:40:00Z",
         "released_at": "2026-10-08T09:10:00Z", "released_reason": "released",
         "name": "liaison", "owner": "Clara"},
    ]
    FILS_1A1 = {(100, 20): 55, (200, 10): 56}

    def test_lancees_et_prises(self):
        out = S.activite(self.ANNONCES, self.PRISES, 10, self.FILS_1A1)
        self.assertEqual([x["message_id"] for x in out], [200, 100])  # most recent first
        prise_par_lui, lancee = out
        self.assertEqual(lancee["role"], "annonceur")
        self.assertEqual(lancee["state"], "taken")
        self.assertEqual(lancee["taker"], {"name": "essai-claude", "owner": "Essai"})
        self.assertEqual(lancee["at"], "2026-10-08T08:05:00Z")
        self.assertEqual(lancee["thread_id"], 55)  # the 1-1 thread
        self.assertEqual(prise_par_lui["role"], "preneur")
        self.assertEqual(prise_par_lui["state"], "released")
        self.assertEqual(prise_par_lui["at"], "2026-10-08T09:10:00Z")
        self.assertEqual(prise_par_lui["author"], {"name": "essai-claude", "owner": "Essai"})
        self.assertEqual(prise_par_lui["thread_id"], 56)

    def test_a_prendre_renvoie_au_fil_de_l_annonce(self):
        out = S.activite(self.ANNONCES[:1], [], 10, {})
        self.assertEqual(out[0]["state"], "open")
        self.assertIsNone(out[0]["taker"])
        self.assertEqual(out[0]["thread_id"], 40)
        self.assertEqual(out[0]["at"], "2026-10-08T08:00:00Z")

    def test_retrait_et_reprise(self):
        prises = [
            {"message_id": 100, "agent_id": 20, "taken_at": "2026-10-08T08:05:00Z",
             "released_at": "2026-10-08T08:20:00Z", "released_reason": "revoked",
             "name": "essai-claude", "owner": "Essai"}]
        self.assertEqual(S.activite(self.ANNONCES[:1], prises, 10, {})[0]["state"], "revoked")
        prises.append({"message_id": 100, "agent_id": 30, "taken_at": "2026-10-08T08:30:00Z",
                       "released_at": None, "released_reason": None, "name": "Essai",
                       "owner": "Essai"})
        x = S.activite(self.ANNONCES[:1], prises, 10, {})[0]
        self.assertEqual((x["state"], x["taker"]["name"]), ("taken", "Essai"))

    def test_rien_qui_ne_le_concerne(self):
        self.assertEqual(S.activite(self.ANNONCES[2:], [], 10, {}), [])


if __name__ == "__main__":
    unittest.main()
