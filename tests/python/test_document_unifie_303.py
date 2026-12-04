"""The unified Document (v1 -> vN): Page + Diff mode, side-by-side Board mode, silent pass
(`silencieux=True`, `auto_reprise=True`), single exit `finaliser_passe` (« Envoyer mes
retours au fil » / « Valider & Ranger »), `en_reprise` / `version_max` indicator and
anti-duplicate rule for `agora question`.

100 % unit and instant tests (neither database, nor server, nor process).

  ~/projects/perso/agora/.venv/bin/python \\
      -m unittest discover -s tests/python -p test_document_unifie_303.py
"""

import asyncio
import inspect
import sys
import unittest
from contextlib import asynccontextmanager
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import AsyncMock, patch

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.actor import Actor  # noqa: E402
from sentinel_agora.v2.db import deck_reading as dbl  # noqa: E402
from sentinel_agora.v2.domain import decks as T  # noqa: E402
from sentinel_agora.v2.routes import decks as rt  # noqa: E402
from sentinel_agora.v2.services import deck_reading as slt  # noqa: E402
from sentinel_agora.v2.services import decks as st  # noqa: E402


class _FakeDB:
    @asynccontextmanager
    async def transaction(self):
        yield SimpleNamespace()


class DomainePasseUnifiee(unittest.TestCase):

    def test_premier_choix_reprise(self):
        self.assertEqual(T.first_choice_resume(T.CHOICE_DEFAULT), "a_refaire")
        self.assertIsNone(T.first_choice_resume([{"cle": "oui", "libelle": "Oui"}]))

    def test_resumer_passe_retours_assemblage_et_document(self):
        blocs = [
            {"id": 11, "type": "piece", "contenu": None, "legende": "Option claire", "statut": "retenu", "version": 2},
            {"id": 12, "type": "piece", "contenu": None, "legende": "Option sombre", "statut": "a_refaire", "version": 1},
            {"id": 13, "type": "texte", "contenu": "Ancienne variante", "legende": None, "statut": "ecarte", "version": 1},
        ]
        remarques = [
            {"id": 91, "bloc_id": 12, "texte": "Augmenter le contraste du titre", "citation": None},
            {"id": 92, "bloc_id": None, "texte": "Garder la grille en 3 colonnes", "citation": None},
        ]
        msg = T.summarize_feedback_pass(
            "Maquettes Document unifie", 1065, 2517, 2, "trancher", T.CHOICE_DEFAULT, blocs, remarques
        )
        self.assertIn("📋 **Retours sur « Maquettes Document unifie » (v2)** — `/fils/2517/doc/t1065`", msg)
        self.assertIn("**Décisions** : 1 retenu, 1 à refaire, 1 écarté", msg)
        self.assertIn("`#11` (Option claire)", msg)
        self.assertIn("Sur `#12` · Option sombre (`agora bloc lire 2517 12`) : Augmenter le contraste du titre", msg)
        self.assertIn("Global : Garder la grille en 3 colonnes", msg)
        self.assertEqual(
            T.short_feedback_summary("trancher", T.CHOICE_DEFAULT, blocs, remarques),
            "1 retenu, 1 à refaire, 1 écarté · 2 remarques",
        )

        msg_lire = T.summarize_feedback_pass(
            "Chapitre 4", 800, 2517, 3, "lire", [],
            [{"id": 21, "type": "texte", "contenu": "Le texte du chapitre", "statut": "a_voir", "version": 3}],
            [{"id": 95, "bloc_id": 21, "texte": "Reformuler cette phrase",
              "ancre": '{"citation": "Le texte du chapitre"}'}],
        )
        self.assertIn("(v3)", msg_lire)
        self.assertIn("« *Le texte du chapitre* »", msg_lire)
        self.assertIn("Reformuler cette phrase", msg_lire)

    def test_regle_anti_doublon_question_assemblage(self):
        rules = (Path(__file__).resolve().parents[2] / "sentinel_agora/v2/rules.md").read_text("utf-8")
        self.assertIn("ni d'`agora question` en doublon par-dessus un assemblage à trancher", rules)
        self.assertIn("(rappel :", rules)

    def test_requete_sql_expose_version_max_et_attente_agent(self):
        src = inspect.getsource(dbl.documents)
        self.assertIn("AS version_max", src)
        self.assertIn("AS attente_agent", src)


class ServicesPasseEtSortie(unittest.TestCase):

    LOUIS = Actor("humain", 15, None, "clara@agora", "Clara")
    FIL = SimpleNamespace(id=2517, state="ouvert", is_archived=False, is_ferme=False, subject="Fil 2517")

    def test_poser_statut_silencieux_ne_reveille_ni_ne_journalise_dans_le_fil(self):
        bloc = {
            "id": 12, "document_id": 1065, "thread_id": 2517, "type": "piece",
            "contenu": None, "statut": "a_voir", "version": 1, "archived_at": None,
            "created_by": 7, "created_session": 70,
        }
        doc = {"id": 1065, "thread_id": 2517, "title": "Maquettes", "nature": "trancher",
               "choix": None, "archive_le": None}
        with patch.object(st, "get_block", new=AsyncMock(return_value=bloc)), \
             patch.object(st, "get_document", new=AsyncMock(return_value=doc)), \
             patch.object(st, "_remarks_of", new=AsyncMock(return_value=[])), \
             patch.object(st.dbt, "set_status", new=AsyncMock(return_value=True)) as m_db, \
             patch.object(st, "_warn_author", new=AsyncMock()) as m_prev:
            res = asyncio.run(st.set_status(_FakeDB(), self.LOUIS, self.FIL, 12, 1, "retenu", silencieux=True))
            self.assertIsNone(res)
            self.assertIsNone(m_db.await_args.kwargs["line"])
            m_prev.assert_not_awaited()

    def test_remarquer_silencieux_avec_auto_reprise_passe_a_refaire(self):
        bloc = {
            "id": 12, "document_id": 1065, "thread_id": 2517, "type": "piece",
            "contenu": "Option B", "statut": "a_voir", "version": 1, "archived_at": None,
            "created_by": 7, "created_session": 70,
        }
        doc = {"id": 1065, "thread_id": 2517, "title": "Maquettes", "nature": "trancher",
               "choix": None, "archive_le": None}
        bloc_maj = {**bloc, "statut": "a_refaire", "version": 2}
        rem_row = {"id": 99, "bloc_id": 12, "texte": "À revoir", "created_at": "2026-11-22T01:00:00Z",
                   "par_agent": 15, "par_name": "clara@agora", "par_type": "human",
                   "par_repo": None, "par_machine": None, "par_session_code": None,
                   "par_session_role": None, "par_display_name": "Clara",
                   "ancre": None, "ancre_version": None, "resolue_le": None, "resolue_par": None}
        cfg = SimpleNamespace(secrets=SimpleNamespace(patterns=[]))
        with patch.object(st, "get_block", new=AsyncMock(return_value=bloc)), \
             patch.object(st, "get_document", new=AsyncMock(return_value=doc)), \
             patch.object(st, "_guard", return_value=[]), \
             patch.object(st.dbt, "add_remark", new=AsyncMock(return_value=99)) as m_ins, \
             patch.object(st, "set_status", new=AsyncMock(return_value=None)) as m_st, \
             patch.object(st, "read_block", new=AsyncMock(return_value=bloc_maj)), \
             patch.object(st.dbt, "remark", new=AsyncMock(return_value=rem_row)), \
             patch.object(st, "remark_view", return_value={"id": 99, "texte": "À revoir"}), \
             patch.object(st, "_warn_author", new=AsyncMock()) as m_prev:
            rem, prevenu, suite = asyncio.run(st.remark_on(
                _FakeDB(), cfg, self.LOUIS, self.FIL, None, 12, "À revoir",
                False, silencieux=True, auto_resume=True
            ))
            self.assertEqual(rem["id"], 99)
            self.assertIsNone(prevenu)
            self.assertEqual(suite["bloc"]["statut"], "a_refaire")
            self.assertIsNone(m_ins.await_args.kwargs["line"])
            m_st.assert_awaited_once()
            m_prev.assert_not_awaited()

    def test_finaliser_passe_envoyer_pose_une_ligne_systeme_discrete_et_range_signe(self):
        doc = {"id": 1065, "thread_id": 2517, "title": "Maquettes", "nature": "trancher", "choix": None}
        blocs = [{"id": 12, "type": "piece", "contenu": None, "legende": "Opt B", "statut": "a_refaire", "version": 2}]
        rems = [{"id": 99, "par_agent": 15, "bloc_id": 12, "texte": "Trop serré", "resolue_le": None, "citation": None}]
        with patch.object(slt.st, "get_document", new=AsyncMock(return_value=doc)), \
             patch("sentinel_agora.v2.db.decks.blocks", new=AsyncMock(return_value=blocs)), \
             patch("sentinel_agora.v2.db.decks.page_remarks", new=AsyncMock(return_value=(rems, False, None))), \
             patch.object(slt.mdb, "insert_system", new=AsyncMock(return_value=101200)) as m_sys, \
             patch.object(slt.dbl, "file", new=AsyncMock()) as m_ranger:
            res = asyncio.run(slt.finalize_pass(
                _FakeDB(), SimpleNamespace(), self.LOUIS, 1, {15}, self.FIL, 1065, "envoyer", depuis_remarque_id=90
            ))
            self.assertEqual(res["action"], "envoyer")
            self.assertEqual(res["message_id"], 101200)
            self.assertTrue(res["en_reprise"])
            m_sys.assert_awaited_once()
            corps_sys = m_sys.await_args.args[2]
            data_sys = m_sys.await_args.kwargs["event_data"]
            self.assertEqual(m_sys.await_args.kwargs["event"], "document")
            self.assertTrue(data_sys["retours"])
            self.assertTrue(data_sys["travail"])
            self.assertFalse(slt.ev.sans_livraison("document", data_sys))
            self.assertIn('Clara sent feedback on "Maquettes"', corps_sys)
            self.assertIn("agora deck read 2517 1065", corps_sys)
            self.assertIn("agora bloc lire 2517 12", corps_sys)
            self.assertIn("Trop serré", corps_sys)
            self.assertTrue(m_ranger.await_args.kwargs["signal"])

    def test_finaliser_passe_valider_resout_les_remarques_et_range(self):
        doc = {"id": 1065, "thread_id": 2517, "title": "Maquettes", "nature": "trancher", "choix": None}
        rems = [{"id": 99, "par_agent": 15, "bloc_id": 12, "texte": "Trop serré", "resolue_le": None}]
        with patch.object(slt.st, "get_document", new=AsyncMock(return_value=doc)), \
             patch("sentinel_agora.v2.db.decks.blocks", new=AsyncMock(return_value=[])), \
             patch("sentinel_agora.v2.db.decks.page_remarks", new=AsyncMock(return_value=(rems, False, None))), \
             patch("sentinel_agora.v2.db.decks.set_resolution", new=AsyncMock()) as m_res, \
             patch.object(slt.dbl, "file", new=AsyncMock()) as m_ranger, \
             patch.object(slt.mdb, "insert_system", new=AsyncMock()), \
             patch.object(slt.st, "warn_end", new=AsyncMock(return_value=["agora-gemini@sentinel"])):
            res = asyncio.run(slt.finalize_pass(
                _FakeDB(), SimpleNamespace(), self.LOUIS, 1, {15}, self.FIL, 1065, "valider"
            ))
            self.assertEqual(res["action"], "valider")
            self.assertFalse(res["en_reprise"])
            m_res.assert_awaited_once()
            self.assertTrue(m_ranger.await_args.kwargs["signal"])

    def test_routes_et_modeles_propres(self):
        self.assertEqual(set(rt.RemarkBody.model_fields), {"body", "anchor", "reply_ref"})
        self.assertEqual(set(rt.RemarkUiBody.model_fields),
                         {"body", "anchor", "reply_ref", "silent", "auto_resume"})
        chemins = {r.path for r in rt.router.routes}
        self.assertIn("/api/v3/ui/threads/{thread_id}/decks/{document_id}/feedback", chemins)


if __name__ == "__main__":
    unittest.main()
