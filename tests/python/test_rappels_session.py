"""Pure tests of the `rafale` (burst) and `journal` (diary) reminders counted per SESSION: the
author is the pair (agent, session), not the agent alone. Sister sessions of the same agent do
not trigger the reminders among themselves. Neither server nor database.

    /home/alice/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_rappels_session.py
"""

import sys
import unittest
from datetime import datetime, timedelta, timezone
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.domain import conduct  # noqa: E402
from sentinel_agora.v2.routes import messages as mroutes  # noqa: E402,F401 breaks the cycle

A1 = (7, 101)   # agent 7, session 101
A2 = (7, 102)   # sister: same agent, other session
B1 = (8, 201)   # another agent
NOW = datetime(2026, 10, 8, 12, 0, 0, tzinfo=timezone.utc)


def ligne(identite, il_y_a_s, content="Message complet d'analyse et de diagnostic." * 8,
          kind="message", options=None, pour_humain=0):
    t = NOW - timedelta(seconds=il_y_a_s)
    return {"author_agent": identite[0], "author_session": identite[1],
            "created_at": t.isoformat(), "content": content, "kind": kind,
            "options": options, "pour_humain": pour_humain}


class Rafale(unittest.TestCase):
    def test_meme_session_recente(self):
        self.assertEqual(conduct.seconds_since_own(ligne(A1, 84), A1, NOW), 84)

    def test_session_soeur_ne_compte_pas(self):
        self.assertIsNone(conduct.seconds_since_own(ligne(A2, 10), A1, NOW))

    def test_autre_agent_ne_compte_pas(self):
        self.assertIsNone(conduct.seconds_since_own(ligne(B1, 10), A1, NOW))

    def test_pas_de_message_precedent(self):
        self.assertIsNone(conduct.seconds_since_own(None, A1, NOW))

    def test_le_rappel_suit_le_delai_de_la_meme_session(self):
        s = conduct.seconds_since_own(ligne(A1, 84), A1, NOW)
        self.assertEqual(conduct.burst_reminder(s, 300)["rule"], "rafale")
        self.assertIn("84 s", conduct.burst_reminder(s, 300)["line"])
        self.assertIsNone(conduct.burst_reminder(
            conduct.seconds_since_own(ligne(A2, 84), A1, NOW), 300))


class AssouplissementsAgora300(unittest.TestCase):
    """the initial short acknowledgement followed by the real answer, and the `agora question` card
    attached to the explanation message, trigger neither `rafale` nor `journal`; real bursts and
    diaries are still reported.
    """

    def test_accuse_court_initial_puis_reponse_pas_de_rafale(self):
        accuse = ligne(A1, 90, content="Bien reçu (msg 100), je regarde le code et je te réponds.")
        avant = ligne(B1, 120, content="Peux-tu vérifier ce point ?")
        self.assertIsNone(conduct.seconds_for_burst([accuse, avant], A1, NOW))
        self.assertEqual(conduct.journal_run_messages([accuse, avant], A1), 1)

    def test_troisieme_message_rapide_apres_accuse_et_reponse_declenche_rafale(self):
        reponse = ligne(A1, 40, content="J'ai vérifié : tout est conforme.")
        accuse = ligne(A1, 90, content="Bien reçu, je regarde.")
        avant = ligne(B1, 120, content="Peux-tu vérifier ?")
        self.assertEqual(conduct.seconds_for_burst([reponse, accuse, avant], A1, NOW), 40)

    def test_premier_message_long_puis_second_declenche_rafale(self):
        premier = ligne(A1, 60, content="x" * 300)
        avant = ligne(B1, 120, content="Bonjour")
        self.assertEqual(conduct.seconds_for_burst([premier, avant], A1, NOW), 60)

    def test_message_puis_question_humain_ni_rafale_ni_journal(self):
        explication = ligne(A1, 5, content="x" * 400)
        accuse = ligne(A1, 100, content="Bien reçu, j'analyse.")
        avant = ligne(B1, 130, content="Que proposes-tu ?")
        self.assertIsNone(conduct.seconds_for_burst([explication, accuse, avant], A1, NOW, is_question=True))
        self.assertEqual(conduct.journal_run_messages([explication, accuse, avant], A1, is_question=True), 1)

    def test_deux_messages_puis_question_reste_sous_le_seuil_journal(self):
        m2 = ligne(A1, 400, content="x" * 300)
        m1 = ligne(A1, 900, content="y" * 300)
        avant = ligne(B1, 1200, content="Go")
        self.assertEqual(conduct.journal_run_messages([m2, m1, avant], A1, is_question=True), 2)

    def test_vrai_journal_apres_accuse_reste_signale(self):
        m2 = ligne(A1, 400, content="x" * 300)
        m1 = ligne(A1, 800, content="y" * 300)
        accuse = ligne(A1, 850, content="Je m'en occupe.")
        avant = ligne(B1, 900, content="Vas-y")
        # ack + m1 + m2 + new = 4 raw, 3 substantive -> journal!
        self.assertEqual(conduct.journal_run_messages([m2, m1, accuse, avant], A1), 3)

    def test_trois_questions_sans_reponse_declenchent_rafale_et_journal(self):
        q2 = ligne(A1, 20, content="Deuxième choix ?", kind="demande", options='["A","B"]', pour_humain=1)
        q1 = ligne(A1, 50, content="Premier choix ?", kind="demande", options='["A","B"]', pour_humain=1)
        avant = ligne(B1, 100, content="Dis-moi")
        self.assertEqual(conduct.seconds_for_burst([q2, q1, avant], A1, NOW, is_question=True), 20)
        self.assertEqual(conduct.journal_run_messages([q2, q1, avant], A1, is_question=True), 3)

    def test_agora_364_accuse_puis_geste_systeme_puis_reponse_ni_rafale_ni_journal(self):
        geste_doc = ligne(A1, 15, content="assemblage #1308 ouvert", kind="systeme")
        accuse = ligne(A1, 70, content="Reçu 5/5 ! J'attaque TK-364 et TK-363 tout de suite en parallèle et je te fais signe dès que c'est en ligne.")
        avant = ligne(B1, 110, content="Vas-y !")
        self.assertIsNone(conduct.seconds_for_burst([geste_doc, accuse, avant], A1, NOW))
        self.assertEqual(conduct.journal_run_messages([geste_doc, accuse, avant], A1), 1)

    def test_agora_364_retours_travail_humain_coupe_la_suite_de_l_agent(self):
        retour_humain = {
            "author_agent": None, "author_session": None,
            "created_at": (NOW - timedelta(seconds=30)).isoformat(),
            "content": "Clara a envoyé ses retours", "kind": "systeme",
            "evenement": "retours_travail", "options": None, "pour_humain": 0,
        }
        precedent = ligne(A1, 120, content="x" * 350)
        self.assertIsNone(conduct.seconds_for_burst([retour_humain, precedent], A1, NOW))
        self.assertEqual(conduct.journal_run_messages([retour_humain, precedent], A1), 1)


class ServiceConduitePur(unittest.IsolatedAsyncioTestCase):
    """Checks `conduite.write_reminders` without a database (pure in-memory test double)."""

    async def test_write_reminders_accuse_reponse_question(self):
        from types import SimpleNamespace
        from sentinel_agora.v2 import clock
        from sentinel_agora.v2.services import session_conduct

        now_dt = clock.now_dt()
        t0 = (now_dt - timedelta(seconds=120)).isoformat()
        t1 = (now_dt - timedelta(seconds=90)).isoformat()
        t2 = (now_dt - timedelta(seconds=10)).isoformat()

        lignes = []

        class FausseBase:
            async def fetchall(self, sql, params):
                return list(reversed(lignes))[:params[1]]

        db = FausseBase()
        fil = SimpleNamespace(id=42, palier=lambda *_: "frais")

        # 1. The human writes, then the agent sends a short acknowledgement -> no reminder.
        lignes.append({"author_agent": 8, "author_session": None, "created_at": t0,
                       "kind": "message", "content": "Peux-tu regarder ?", "options": None, "pour_humain": 0})
        self.assertEqual(await session_conduct.write_reminders(db, fil, 7, 101, "Bien reçu, je regarde."), [])
        lignes.append({"author_agent": 7, "author_session": 101, "created_at": t1,
                       "kind": "message", "content": "Bien reçu, je regarde.", "options": None, "pour_humain": 0})

        # 2. The real answer follows at 90 s -> neither rafale nor journal.
        self.assertEqual(await session_conduct.write_reminders(db, fil, 7, 101, "Voici le diagnostic complet."), [])
        lignes.append({"author_agent": 7, "author_session": 101, "created_at": t2,
                       "kind": "message", "content": "Voici le diagnostic complet.", "options": None, "pour_humain": 0})

        # 3. An agora question card follows at 10 s -> neither rafale nor journal.
        self.assertEqual(await session_conduct.write_reminders(db, fil, 7, 101, "On part sur A ?", is_question=True), [])

        # 4. On the other hand, a third ordinary message at 10 s does trigger rafale.
        r = await session_conduct.write_reminders(db, fil, 7, 101, "Encore un ajout oublié.")
        self.assertEqual([x["rule"] for x in r], ["rafale"])


if __name__ == "__main__":
    unittest.main()
