"""Manual option to change tool at handoff (`--outil` and UI), outside the automatic handoff. Pure
rules (`domain/relais.py`, `domain/document_version.py`, `domain/events.py`) and SQL of the
inter-agent transfer (`db/identities/sessions.py`). Neither database nor server.

    ~/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_relais_outil_312.py
"""

import inspect
import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.db.identities import sessions as S  # noqa: E402
from sentinel_agora.v2.domain import events as ev  # noqa: E402
from sentinel_agora.v2.domain import handoffs as R  # noqa: E402
from sentinel_agora.v2.domain import document_version as vd  # noqa: E402
from sentinel_agora.v2.domain.refus import RefusDomaine  # noqa: E402


class RelaisInterOutils(unittest.TestCase):

    def test_interdit_en_releve_automatique(self):
        """The user: the automatic handoff must never switch from one tool to another."""
        with self.assertRaises(RefusDomaine) as ctx:
            R.choice_successor(outil="gemini", tool_request="gemini", declencheur="auto")
        self.assertEqual(ctx.exception.status, 422)
        self.assertIn("automatic", ctx.exception.body["why"])

    def test_outil_vide_refuse(self):
        for mauvais in ("", "   "):
            with self.assertRaises(RefusDomaine) as ctx:
                R.choice_successor(outil="gemini", tool_request=mauvais, declencheur="manuel")
            self.assertEqual(ctx.exception.status, 422)

    def test_changement_outil_n_herite_pas_le_modele_de_l_ancien(self):
        """Switching from Claude to Gemini without --modele or --effort takes the new tool's defaults,
        never claude-opus nor Claude's effort.
        """
        choix = R.choice_successor(outil="gemini", tool_request="gemini")
        self.assertEqual(choix, {"outil": "gemini"})
        m, eff = R.successor_model_effort(
            choix, model_herite="claude-opus-5-5", reasoning_herite="max",
            tool_change=True, tool_target="gemini", default_reasoning=None)
        self.assertEqual((m, eff), (None, None))
        self.assertEqual(R.mention_choice(choix), "outil gemini")

    def test_changement_outil_avec_modele_choisi(self):
        choix = R.choice_successor(outil="gemini", tool_request="gemini",
                               modele="gemini-4-carbon-high")
        m, eff = R.successor_model_effort(
            choix, model_herite="claude-opus-5-5", reasoning_herite="max",
            tool_change=True, tool_target="gemini")
        self.assertEqual((m, eff), ("gemini-4-carbon-high", None))
        self.assertEqual(R.mention_choice(choix), "outil gemini, modèle gemini-4-carbon-high")
        d = R.successor_data("assistant-claude#Assistant", "assistant-gemini#saqux", choix=choix)
        self.assertEqual(
            ev.texte("invitation", d),
            "assistant-claude#Assistant handed off to assistant-gemini#saqux "
            "(handoff; outil gemini, modèle gemini-4-carbon-high)",
        )

    def test_isolation_worktree_retiree_si_outil_cible_ne_la_prend_pas(self):
        self.assertEqual(R.isolation_for_successor({"isolation": "worktree"}, "claude-code",
                                                 tool_change=True), "worktree")
        self.assertIsNone(R.isolation_for_successor({"isolation": "worktree"}, "gemini",
                                                  tool_change=True))
        self.assertEqual(R.isolation_for_successor({"isolation": "worktree"}, "cursor-agent",
                                                 tool_change=False), "worktree")
        self.assertIsNone(R.isolation_for_successor({}, "claude-code", tool_change=True))

    def test_rattachement_inter_outils_meme_machine_et_depot(self):
        # Without outil_attendu: another agent remains refused
        self.assertIsNotNone(R.check_rattachement(agent_old=10, agent_successor=20,
                                                     machine_old=1, machine_successor=1,
                                                     repo_old="assistant", repo_successor="assistant"))
        # With outil_attendu on the same machine and same repository: accepted
        self.assertIsNone(R.check_rattachement(
            agent_old=10, agent_successor=20,
            machine_old=1, machine_successor=1,
            repo_old="assistant", repo_successor="assistant",
            tool_expected="gemini"))
        # Other repository or other machine: refused even with outil_attendu
        self.assertIsNotNone(R.check_rattachement(
            agent_old=10, agent_successor=20,
            machine_old=1, machine_successor=1,
            repo_old="assistant", repo_successor="agora",
            tool_expected="gemini"))
        self.assertIsNotNone(R.check_rattachement(
            agent_old=10, agent_successor=20,
            machine_old=1, machine_successor=2,
            repo_old="assistant", repo_successor="assistant",
            tool_expected="gemini"))

    def test_sql_transfert_inter_agent(self):
        src = inspect.getsource(S._forward)
        self.assertIn("inter_agent", src)
        self.assertIn("SET agent_id = ?, session_id = ?", src)
        self.assertIn("SET to_agent = ?, to_session = ?", src)
        self.assertIn("SET created_by = ?, created_session = ?", src)
        self.assertIn("SET mandate_holder = ?, mandate_session = ?", src)

    def test_remplacement_document_par_lignee_inter_outils(self):
        self.assertTrue(vd.can_replace(10, 10))
        self.assertFalse(vd.can_replace(20, 10, author_session=50, ancestry={60}))
        self.assertTrue(vd.can_replace(20, 10, author_session=50, ancestry={50, 60}))


if __name__ == "__main__":
    unittest.main()
