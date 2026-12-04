"""Pure unit tests of the `question_deja_ouverte` pre-flight, of the atomic replacement
(`remplace`) and of the explicit accumulation (`en_plus`). Without database or server.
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


def _msg(mid, tid=10, author_id=2, author_session=20, handle="agent-a@sentinel",
         summary="Question v1", content="Contenu v1", retire_a=None):
    return SimpleNamespace(
        id=mid, thread_id=tid, est_demande=True, kind="demande",
        author_agent=author_id, author_session=author_session,
        author_handle=handle, summary=summary, content=content,
        retire_a=retire_a, deleted_at=None, est_supprime=False,
        est_retire=retire_a is not None, created_at="2026-11-24T20:15:00Z",
    )


def _fil(tid=10):
    return SimpleNamespace(id=tid, is_ferme=False, is_archived=False, state="ouvert", team_id=None, scope="private")


class TestPreflightQuestion326(unittest.TestCase):
    def setUp(self):
        self.t = _fil(10)
        self.act_a = Actor(kind="session", agent_id=2, session_id=20, handle="agent-a@sentinel", user_id=1)
        self.act_b = Actor(kind="session", agent_id=3, session_id=30, handle="agent-b@sentinel", user_id=1)

    def test_aucune_question_ouverte_passe(self):
        async def run():
            with patch.object(qsvc.mdb, "human_ids_among", AsyncMock(return_value=[99])), \
                 patch.object(qsvc.mdb, "open_human_questions", AsyncMock(return_value=[])):
                res = await qsvc.check_open_questions(
                    None, self.t, self.act_a, [(99, None)], RequestSpec(question=True)
                )
                self.assertEqual(res, [])
        asyncio.run(run())

    def test_preflight_409_quand_question_deja_ouverte(self):
        q1 = _msg(501)

        async def run():
            with patch.object(qsvc.mdb, "human_ids_among", AsyncMock(return_value=[99])), \
                 patch.object(qsvc.mdb, "open_human_questions", AsyncMock(return_value=[q1])):
                with self.assertRaises(AgoraError) as ctx:
                    await qsvc.check_open_questions(
                        None, self.t, self.act_a, [(99, None)], RequestSpec(question=True)
                    )
                self.assertEqual(ctx.exception.status, 409)
                self.assertEqual(ctx.exception.body["error"], "question_deja_ouverte")
                self.assertEqual(ctx.exception.body["open_questions"][0]["id"], 501)
                self.assertIn("--replaces 501", ctx.exception.body["what_to_do"])
                self.assertIn("--also", ctx.exception.body["what_to_do"])
        asyncio.run(run())

    def test_preflight_409_avec_objet_message_reel_auteur_imbrique(self):
        """a real `Message` of `db/messages.py` carries `q.auteur.handle` and not `q.author_handle`."""
        q_reel = SimpleNamespace(
            id=509, thread_id=10, est_demande=True, kind="demande",
            author_agent=2, author_session=20,
            auteur=SimpleNamespace(handle="agora-gemini@sentinel"),
            summary="Question réelle", content="Contenu réel",
            retire_a=None, deleted_at=None, est_supprime=False,
            est_retire=False, created_at="2026-11-24T23:57:00Z",
        )

        async def run():
            with patch.object(qsvc.mdb, "human_ids_among", AsyncMock(return_value=[99])), \
                 patch.object(qsvc.mdb, "open_human_questions", AsyncMock(return_value=[q_reel])):
                with self.assertRaises(AgoraError) as ctx:
                    await qsvc.check_open_questions(
                        None, self.t, self.act_a, [(99, None)], RequestSpec(question=True)
                    )
                self.assertEqual(ctx.exception.status, 409)
                self.assertEqual(ctx.exception.body["open_questions"][0]["author"],
                                 "agora-gemini@sentinel")
        asyncio.run(run())

    def test_en_plus_autorise_le_cumul(self):
        q1 = _msg(501)

        async def run():
            with patch.object(qsvc.mdb, "human_ids_among", AsyncMock(return_value=[99])), \
                 patch.object(qsvc.mdb, "open_human_questions", AsyncMock(return_value=[q1])):
                res = await qsvc.check_open_questions(
                    None, self.t, self.act_a, [(99, None)],
                    RequestSpec(question=True, additional=True),
                )
                self.assertEqual(res, [])
        asyncio.run(run())

    def test_remplace_par_auteur_valide_et_retire_avec_motif(self):
        q1 = _msg(501, author_id=2, author_session=20)

        async def run():
            w = AsyncMock(return_value=999)
            with patch.object(qsvc.mdb, "human_ids_among", AsyncMock(return_value=[99])), \
                 patch.object(qsvc.mdb, "open_human_questions", AsyncMock(return_value=[q1])), \
                 patch.object(qsvc.mdb, "get", AsyncMock(return_value=q1)), \
                 patch.object(qsvc.identities, "lineage", AsyncMock(return_value=[20])), \
                 patch.object(qsvc.mdb, "withdraw_request", w):
                a_retirer = await qsvc.check_open_questions(
                    None, self.t, self.act_a, [(99, None)],
                    RequestSpec(question=True, replaces=[501]),
                )
                self.assertEqual([x.id for x in a_retirer], [501])
                retires = await qsvc.withdraw_replaced(None, self.t, self.act_a, a_retirer, 502, "2026-11-24T20:20:00Z")
                self.assertEqual(retires, [501])
                self.assertIn("#502", w.call_args.args[3])
        asyncio.run(run())

    def test_remplace_par_autre_agent_refuse_403(self):
        q1 = _msg(501, author_id=2, author_session=20)

        async def run():
            with patch.object(qsvc.mdb, "human_ids_among", AsyncMock(return_value=[99])), \
                 patch.object(qsvc.mdb, "open_human_questions", AsyncMock(return_value=[q1])), \
                 patch.object(qsvc.mdb, "get", AsyncMock(return_value=q1)), \
                 patch.object(qsvc.identities, "lineage", AsyncMock(return_value=[30])):
                with self.assertRaises(AgoraError) as ctx:
                    await qsvc.check_open_questions(
                        None, self.t, self.act_b, [(99, None)],
                        RequestSpec(question=True, replaces=[501]),
                    )
                self.assertEqual(ctx.exception.status, 403)
        asyncio.run(run())

    def test_demande_entre_agents_non_bloquee(self):
        async def run():
            with patch.object(qsvc.mdb, "human_ids_among", AsyncMock(return_value=[])):
                res = await qsvc.check_open_questions(
                    None, self.t, self.act_a, [(3, 30)], RequestSpec()
                )
                self.assertEqual(res, [])
        asyncio.run(run())

    def test_agora_336_preflight_pur_sans_heuristique_cite_retirer_demande_et_1_sujet(self):
        """(the user's decision) zero heuristics on the server side: any open question systematically
        triggers the 409 pre-flight until the agent has chosen between `--remplace <id>` and
        `--en-plus`; the message quotes the real `agora retirer-demande` command and the rule
        `1 question = 1 subject` without ever encouraging grouping several subjects.
        """
        q_ouverte = _msg(
            111332,
            summary="Arbitrage TK-63 : signaux proactifs",
            content="Cadrage fonctionnel de TK-63.",
        )

        async def run():
            with patch.object(qsvc.mdb, "human_ids_among", AsyncMock(return_value=[99])), \
                 patch.object(qsvc.mdb, "open_human_questions", AsyncMock(return_value=[q_ouverte])):
                with self.assertRaises(AgoraError) as ctx:
                    await qsvc.check_open_questions(
                        None, self.t, self.act_a, [(99, None)], RequestSpec(question=True),
                    )
                self.assertEqual(ctx.exception.status, 409)
                self.assertEqual(ctx.exception.body["error"], "question_deja_ouverte")
                wtd = ctx.exception.body["what_to_do"]
                self.assertIn("agora withdraw-request 111332", wtd)
                self.assertIn("--replaces 111332", wtd)
                self.assertIn("--also", wtd)
                self.assertIn("1 question = 1 topic", wtd)
                self.assertNotIn("regroupe", wtd)
        asyncio.run(run())


if __name__ == "__main__":
    unittest.main()
