"""An agent sees all of its owner's threads (without content) and asks the creator to let it in.

Pure decisions only (`domain/annuaire.py`), neither database nor server:

- who sees what: the directory of an agent session is the threads its owner sees
  (`domain/thread_scope.voit`, rule 8: never more than them); a thread out of that scope is not in
  it;
- what it sees of them: metadata (number, subject, goal, state, participants, last
  activity), never the content;
- what it can do with them: be in it, ask to enter (admitted by scope), or nothing (a team
  thread: through an availability only);
- who the request goes to: the thread's creator, their session (Ariane), the whole agent if
  it is closed, the "For You" card if it is a human;
- what "For You" shows: the last request of each session, as long as it has not entered, the
  thread is not archived, and within the delay.

  ~/projects/perso/agora/.venv/bin/python \\
      -m unittest discover -s tests/python -p test_annuaire_fils.py
"""

import sys
import unittest
from datetime import datetime, timedelta, timezone
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.domain import directory as A  # noqa: E402
from sentinel_agora.v2.domain import thread_scope as P  # noqa: E402

LOUIS, AUTRE = 1, 2
DATA, AILLEURS = 7, 8
SESSION, LIAISON = 41, 42

PERSO_LOUIS = P.personal(LOUIS)
PERSO_AUTRE = P.personal(AUTRE)
EQUIPE_DATA = P.equipe(DATA)
EQUIPE_AILLEURS = P.equipe(AILLEURS)
CACHE_DATA = P.Scope(P.TEAM, team_id=DATA, team_visibility=P.VISIBLE_PARTICIPANTS)

# The work session of an agent of the user, without a liaison.
SM = P.Member(LOUIS, session=SESSION)


def agent_de(proprietaire, session=None, liaisons=()):
    return P.Member(proprietaire, session=session, liaisons=frozenset(liaisons))


def humain(utilisateur, equipes=()):
    return P.Member(utilisateur, humain=True, equipes=frozenset(equipes))


class Entree(unittest.TestCase):
    """What the session can do with a thread of the directory."""

    def test_participante(self):
        self.assertEqual(A.IN_THE_THREAD, A.entree(PERSO_LOUIS, SM, True))

    def test_fil_personnel_demander(self):
        self.assertEqual(A.ASK, A.entree(PERSO_LOUIS, SM, False))

    def test_fil_d_equipe_sans_liaison(self):
        # Rule 4: without an availability, no shared thread; the request is not offered (the route
        # would answer 404).
        self.assertEqual(A.AVAILABILITY_SETUP, A.entree(EQUIPE_DATA, SM, False))

    def test_fil_d_equipe_depuis_sa_liaison(self):
        m = agent_de(LOUIS, session=LIAISON, liaisons=[(DATA, LIAISON)])
        self.assertEqual(A.ASK, A.entree(EQUIPE_DATA, m, False))

    def test_participe_au_niveau_session(self):
        lignes = [(5, None), (9, SESSION)]
        self.assertTrue(A.participe(lignes, 5, 123))       # whole-agent row
        self.assertTrue(A.participe(lignes, 9, SESSION))   # its row
        self.assertFalse(A.participe(lignes, 9, 77))       # another session of the same agent
        self.assertFalse(A.participe(lignes, 6, SESSION))
        self.assertFalse(A.participe([], 9, SESSION))


class SansContenu(unittest.TestCase):
    """The directory row only carries metadata."""

    def _line(self):
        return A.line(id=107, subject="Un sujet", goal="Un but", state="ferme",
                       palier="froid", portee={"scope": "personal", "team": None,
                                               "team_visibility": None},
                       participants=[{"handle": "x@sentinel", "role": "createur"}],
                       last_activity_at="2026-10-08 10:00:00",
                       created_by={"handle": "x@sentinel"}, entree=A.ASK)

    def test_champs_exacts(self):
        attendus = {"id", "subject", "goal", "state", "palier", "scope", "team",
                    "team_visibility", "participants", "created_by", "last_activity_at", "entree"}
        self.assertEqual(attendus, set(self._line()))

    def test_aucun_champ_de_contenu(self):
        # Proof by the negative: no text, no excerpt, no read counter, no open request, no last
        # message.
        interdits = {"content", "messages", "extraits", "summary", "messages_count",
                     "open_requests", "last_message_id", "decisions", "documents",
                     "conclusion", "mandate", "muted"}
        self.assertFalse(interdits & set(self._line()))
        for p in self._line()["participants"]:
            self.assertFalse(interdits & set(p))

    def test_participants_sans_volume_de_parole(self):
        p = A.participant_seen({"handle": "x@sentinel", "name": "x", "messages": 12,
                              "presence_note": "texte libre"}, "createur")
        self.assertNotIn("messages", p)
        self.assertNotIn("presence_note", p)
        self.assertEqual("createur", p["role"])


class AQuiVaLaDemande(unittest.TestCase):

    def test_createur_agent_session_ouverte(self):
        d = A.recipient_request(creator_agent=5, creator_human=False,
                                   heir_session=51, session_close=False)
        self.assertEqual((A.BREADCRUMBS, 5, 51), (d.canal, d.agent_id, d.session_id))

    def test_createur_agent_session_close(self):
        # Nobody would read the closed session: the whole agent, which its next session will read.
        d = A.recipient_request(creator_agent=5, creator_human=False,
                                   heir_session=51, session_close=True)
        self.assertEqual((A.BREADCRUMBS, 5, None), (d.canal, d.agent_id, d.session_id))

    def test_createur_agent_sans_session(self):
        # A historical thread, or one created at agent level.
        d = A.recipient_request(creator_agent=5, creator_human=False,
                                   heir_session=None, session_close=False)
        self.assertEqual((A.BREADCRUMBS, 5, None), (d.canal, d.agent_id, d.session_id))

    def test_createur_humain_pour_toi(self):
        d = A.recipient_request(creator_agent=3, creator_human=True,
                                   heir_session=None, session_close=False)
        self.assertEqual((A.FOR_YOU, 3, None), (d.canal, d.agent_id, d.session_id))

    def test_sans_createur_personne(self):
        self.assertIsNone(A.recipient_request(creator_agent=None, creator_human=False,
                                                 heir_session=None,
                                                 session_close=False))

    def test_les_autres_participants_ne_sont_plus_prevenus(self):
        # Proof by the negative: the decision returns only ONE recipient, the creator, no longer the
        # former list of reachable participants.
        d = A.recipient_request(creator_agent=5, creator_human=False,
                                   heir_session=51, session_close=False)
        self.assertIsInstance(d, A.Recipient)


NOW = datetime(2026, 10, 8, 12, 0, tzinfo=timezone.utc)


def _dem(id_, tid, sid, il_y_a_h, participe=False, archive=False, close=False):
    return {"id": id_, "thread_id": tid, "session_id": sid,
            "created_at": NOW - timedelta(hours=il_y_a_h), "participe": participe,
            "archive": archive, "close": close}


class PourToi(unittest.TestCase):
    """The entry requests that the human creator sees in "For You"."""

    def test_la_derniere_par_fil_et_session(self):
        rows = [_dem(1, 107, 41, 5), _dem(2, 107, 41, 1), _dem(3, 107, 42, 2)]
        self.assertEqual([3, 2], [r["id"] for r in A.requests_to_show(rows, NOW, 168)])

    def test_entree_depuis_disparait(self):
        rows = [_dem(1, 107, 41, 1, participe=True)]
        self.assertEqual([], A.requests_to_show(rows, NOW, 168))

    def test_fil_archive_disparait(self):
        self.assertEqual([], A.requests_to_show([_dem(1, 107, 41, 1, archive=True)], NOW, 168))

    def test_session_close_disparait(self):
        # Nobody to invite: the invitation of a closed session is refused.
        rows = [_dem(1, 107, 41, 1, close=True), _dem(2, 107, 42, 1)]
        self.assertEqual([2], [r["id"] for r in A.requests_to_show(rows, NOW, 168)])

    def test_trop_ancienne_disparait(self):
        rows = [_dem(1, 107, 41, 200), _dem(2, 108, 41, 100)]
        self.assertEqual([2], [r["id"] for r in A.requests_to_show(rows, NOW, 168)])

    def test_la_plus_ancienne_d_abord(self):
        rows = [_dem(1, 108, 41, 1), _dem(2, 107, 42, 3)]
        self.assertEqual([2, 1], [r["id"] for r in A.requests_to_show(rows, NOW, 168)])


class Fiche(unittest.TestCase):
    """The welcome sheet says how to see all threads and ask to enter."""

    def test_ligne_dans_la_fiche_complete(self):
        import test_fiche_legere as T
        from sentinel_agora.v2.presentation import welcome_sheet
        texte = welcome_sheet.text(T.donnees_typiques(), acces="commande")
        self.assertIn("agora threads --visibles", texte)
        self.assertIn("join <thread> (free) or request-join <thread> <reason>", texte)

    def test_pas_dans_la_fiche_courte(self):
        # The short sheet points to `agora aide`: no command line.
        import test_fiche_legere as T
        from sentinel_agora.v2.presentation import welcome_sheet
        texte = welcome_sheet.text(T.donnees_typiques(), court=True, acces="commande")
        self.assertNotIn(welcome_sheet.DIRECTORY_LINE, texte)


if __name__ == "__main__":
    unittest.main()
