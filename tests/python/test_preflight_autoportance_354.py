"""Pure unit tests of the systematic self-containedness pre-flight (`--confirmer` /
`request.confirmer`) on `agora question`. Without database or server.
"""

import asyncio
import sys
import unittest
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import AsyncMock, patch

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.actor import Actor  # noqa: E402
from sentinel_agora.v2.errors import AgoraError  # noqa: E402
from sentinel_agora.v2.routes.requests import RequestSpec as RequestModel  # noqa: E402
from types import SimpleNamespace  # noqa: E402
from sentinel_agora.v2.compat import routes as v3  # noqa: E402
from sentinel_agora.v2.services.requests import question as qsvc  # noqa: E402


def RequestSpec(**fields):
    """The `request` block as the services read it: the body of the contract, stored names."""
    stored = v3.stored_request("POST", "/api/v3/threads/{thread_id}/messages",
                               {"request": RequestModel(**fields).model_dump()})
    return SimpleNamespace(**stored["request"])


ROOT = Path(__file__).resolve().parents[2]


def _fil(tid=42):
    return SimpleNamespace(
        id=tid, is_ferme=False, is_archived=False,
        state="ouvert", team_id=None, scope="private",
    )


class TestPreflightAutoportance354(unittest.TestCase):
    def setUp(self):
        self.t = _fil(42)
        self.act = Actor(
            kind="session", agent_id=2, session_id=20,
            handle="agent-a@sentinel", user_id=1,
        )

    def test_question_humain_sans_confirmer_leve_409(self):
        async def run():
            with patch.object(qsvc.mdb, "human_ids_among", AsyncMock(return_value=[99])):
                with self.assertRaises(AgoraError) as ctx:
                    await qsvc.check_question_self_contained(
                        None, self.t, [(99, None)], RequestSpec(question=True)
                    )
                self.assertEqual(ctx.exception.status, 409)
                self.assertEqual(
                    ctx.exception.body["error"],
                    "confirmation_autoportante_requise",
                )
                self.assertEqual(ctx.exception.body["thread_id"], 42)
                self.assertIn("--confirm", ctx.exception.body["what_to_do"])
                self.assertIn("self-contained", ctx.exception.body["what_to_do"])
                self.assertIn("For You", ctx.exception.body["why"])

        asyncio.run(run())

    def test_question_humain_avec_confirmer_passe(self):
        async def run():
            with patch.object(qsvc.mdb, "human_ids_among", AsyncMock(return_value=[99])):
                await qsvc.check_question_self_contained(
                    None, self.t, [(99, None)],
                    RequestSpec(question=True, confirm=True),
                )

        asyncio.run(run())

    def test_demande_agent_sans_question_ni_confirmer_non_bloquee(self):
        async def run():
            with patch.object(qsvc.mdb, "human_ids_among", AsyncMock(return_value=[99])):
                await qsvc.check_question_self_contained(
                    None, self.t, [(99, None)], RequestSpec(question=False)
                )

        asyncio.run(run())

    def test_question_deja_ouverte_rappelle_aussi_confirmer_en_un_seul_aller_retour(self):
        q1 = SimpleNamespace(
            id=701, thread_id=42, est_demande=True, kind="demande",
            author_agent=2, author_session=20,
            author_handle="agent-a@sentinel",
            summary="Ancienne question", content="Contenu ancien",
            retire_a=None, deleted_at=None, est_supprime=False,
            est_retire=False, created_at="2026-11-27T01:00:00Z",
        )

        async def run():
            with patch.object(qsvc.mdb, "human_ids_among", AsyncMock(return_value=[99])), \
                 patch.object(qsvc.mdb, "open_human_questions", AsyncMock(return_value=[q1])):
                with self.assertRaises(AgoraError) as ctx:
                    await qsvc.check_open_questions(
                        None, self.t, self.act, [(99, None)], RequestSpec(question=True)
                    )
                self.assertEqual(ctx.exception.body["error"], "question_deja_ouverte")
                self.assertIn("--replaces 701", ctx.exception.body["what_to_do"])
                self.assertIn("--also", ctx.exception.body["what_to_do"])
                self.assertIn("--confirm", ctx.exception.body["what_to_do"])

        asyncio.run(run())

    def test_fiche_accueil_ne_pre_remplit_pas_confirmer(self):
        """The ready-to-copy example in the welcome sheet must NOT include `--confirmer`, so that the
        first call really triggers the self-containedness reflection.
        """
        fiche_src = (ROOT / "sentinel_agora" / "v2" / "presentation" / "welcome_sheet.py").read_text(
            encoding="utf-8"
        )
        self.assertIn("agora ask <id>", fiche_src)
        self.assertNotIn("--confirm", fiche_src)
        self.assertTrue((ROOT / "docs" / "agora-engineering.md").is_file())


if __name__ == "__main__":
    unittest.main()
