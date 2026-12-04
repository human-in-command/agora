"""Full system inventory of open threads at handoff (sorted by decreasing activity, goals,
participants, requests received/asked, active wake-ups, active documents/review decks), a
memo for the outgoing session and display in the handoff view. Pure functions
(`domain/relais.py`), SQL of the sort (`db/threads/participants.py`) and grammar. Neither
database nor server.

    ~/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_relais_inventaire_311.py
"""

import inspect
import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.db import threads as tdb  # noqa: E402
from sentinel_agora.v2.domain import handoffs as R  # noqa: E402
from sentinel_agora.v2.presentation.breadcrumbs import ARIANE_LINE_MAX  # noqa: E402


class TriEtInventaire(unittest.TestCase):

    def test_session_level_threads_trie_par_activite_decroissante(self):
        src = inspect.getsource(tdb.session_level_threads)
        self.assertIn("ORDER BY t.last_activity_at DESC, t.id DESC", src)

    def test_trier_fils_par_activite_decroissante(self):
        thread_rows = [
            {"id": 12, "sujet": "Vieux fil", "activite": "2026-10-01T10:00:00Z"},
            {"id": 259, "sujet": "Fil actif", "activite": "2026-11-23T00:50:00Z"},
            {"id": 88, "sujet": "Fil moyen", "activite": "2026-11-20T18:00:00Z"},
        ]
        tries = R.sort_threads(thread_rows)
        self.assertEqual([f["id"] for f in tries], [259, 88, 12])

    def test_trier_fils_sans_activite_garde_l_ordre(self):
        thread_rows = [{"id": 1, "sujet": "A"}, {"id": 2, "sujet": "B"}]
        self.assertEqual([f["id"] for f in R.sort_threads(thread_rows)], [1, 2])

    def test_derniers_messages_priorisent_les_fils_recents(self):
        """Beyond DERNIERS_FILS_MAX, the most recent ones get their messages, never the oldest."""
        thread_rows = [
            {"id": i, "sujet": f"Fil {i}", "activite": f"2026-11-{10 + i:02d}T12:00:00Z"}
            for i in range(1, 10)
        ]
        last_ones = {i: [{"id": i * 10, "heure": "22/11 12:00", "auteur": "clara",
                         "texte": f"msg recent du fil {i}"}] for i in range(1, 10)}
        c = R.consigne(requester="Clara", old_session="a#x", handoff_note="## En cours\nRAS",
                       thread_rows=thread_rows, last_ones=last_ones)
        # The 5 most recent (9, 8, 7, 6, 5) are there; the oldest (1, 2, 3, 4) are not.
        for recent in (9, 8, 7, 6, 5):
            self.assertIn(f"msg recent du fil {recent}", c)
        for vieux in (1, 2, 3, 4):
            self.assertNotIn(f"msg recent du fil {vieux}", c)

    def test_inventaire_complet_dans_la_consigne(self):
        thread_rows = [
            {
                "id": 259,
                "sujet": "Assistant personnel",
                "activite": "2026-11-23T00:50:00Z",
                "activite_paris": "23/11 01:50",
                "but": "Coordonner les sujets quotidiens de Clara",
                "seul": False,
                "participants": ["clara@agora", "compta-claude#suivi"],
                "demandes_pour_moi": [{"id": 102801, "de": "clara@agora", "etat": "en_cours"}],
                "demandes_de_moi": [{"id": 102790, "attente": ["compta-claude@sentinel"]}],
                "reveils": [{"numero": 3, "prochain": "23/11 08:30",
                             "cadence": "chaque lun–ven à 08:30", "texte": "Point matinal"}],
                "documents": [{"id": 412, "genre": "note", "titre": "Suivi hebdo"},
                              {"id": 398, "genre": "assemblage", "titre": "Arbitrage budget"}],
            },
            {
                "id": 2129,
                "sujet": "Veille livres",
                "activite": "2026-11-21T09:00:00Z",
                "activite_paris": "21/11 10:00",
                "but": None,
                "seul": True,
                "participants": [],
                "demandes_pour_moi": [],
                "demandes_de_moi": [],
                "reveils": [],
                "documents": [],
            },
        ]
        c = R.consigne(requester="Clara", old_session="assistant-claude#Assistant personnel",
                       handoff_note="## La suite\nTraiter le point matinal.", thread_rows=thread_rows)
        self.assertIn("## Inventaire système de tes fils repris", c)
        self.assertIn("**#259 « Assistant personnel »** (activité 23/11 01:50 · avec clara@agora, compta-claude#suivi)", c)
        self.assertIn("But : Coordonner les sujets quotidiens de Clara", c)
        self.assertIn("Demandes pour toi : #102801 de clara@agora (en_cours)", c)
        self.assertIn("Demandes que tu attends : #102790 → compta-claude@sentinel", c)
        self.assertIn("Réveils actifs : #3 prochain 23/11 08:30", c)
        self.assertIn("Point matinal", c)
        self.assertIn("note #412 « Suivi hebdo »", c)
        self.assertIn("assemblage #398 « Arbitrage budget »", c)
        self.assertIn("**#2129 « Veille livres »** (activité 21/11 10:00 · seule)", c)
        self.assertLess(c.index("## Inventaire système"), c.index("Sa passation :"))

    def test_consigne_riche_au_plafond_tient_dans_content_max(self):
        """Even with 30 threads all filled (goal, participants, requests, wake-ups, documents) and a
        handoff at the ceiling, the instruction fits in `content_max`.
        """
        cm = 32000
        thread_rows = [{
            "id": 1000 + i,
            "sujet": "S" * 180,
            "activite": f"2026-11-{(i % 28) + 1:02d}T12:00:00Z",
            "activite_paris": "22/11 13:00",
            "but": "B" * 250,
            "seul": False,
            "participants": [f"agent-{j}@sentinel#role-{j}" for j in range(6)],
            "demandes_pour_moi": [{"id": 5000 + j, "de": "clara@agora", "etat": "en_cours"} for j in range(5)],
            "demandes_de_moi": [{"id": 6000 + j, "attente": ["x@sentinel", "y@sentinel"]} for j in range(5)],
            "reveils": [{"numero": j + 1, "prochain": "23/11 09:00", "cadence": "chaque jour à 09:00",
                         "texte": "T" * 120} for j in range(5)],
            "documents": [{"id": 700 + j, "genre": "doc", "titre": "D" * 100} for j in range(6)],
        } for i in range(30)]
        launched_rows = [{"action_id": 100000 + i, "role": "r" * 60} for i in range(20)]
        c = R.consigne(requester="L" * 80, old_session="A" * 80, handoff_note="p" * R.handoff_note_max(cm),
                       thread_rows=thread_rows, choix={"modele": "claude-opus-5-5", "raisonnement": "high"},
                       launched_rows=launched_rows)
        self.assertLessEqual(len(c), cm)

    def test_aide_memoire_sortant_borne_a_ariane_max(self):
        self.assertEqual(R.memory_aid_lines([]), [])
        thread_rows = [{
            "id": 200 + i,
            "sujet": f"Sujet assez long du fil numéro {i}",
            "activite": f"2026-11-{(i % 25) + 1:02d}T10:00:00Z",
            "demandes_pour_moi": [{"id": 1}] if i % 2 == 0 else [],
            "reveils": [{"numero": 1}, {"numero": 2}] if i % 3 == 0 else [],
        } for i in range(20)]
        lignes = R.memory_aid_lines(thread_rows)
        self.assertGreaterEqual(len(lignes), 1)
        self.assertLessEqual(len(lignes), R.OUTGOING_REMINDER_LINES_MAX)
        for l in lignes:
            self.assertLessEqual(len(l), ARIANE_LINE_MAX)
        self.assertIn("ne les liste pas de mémoire", lignes[0])
        self.assertIn("(+", lignes[-1])


if __name__ == "__main__":
    unittest.main()
