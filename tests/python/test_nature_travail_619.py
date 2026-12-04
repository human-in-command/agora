"""Open a working document "to read". `POST .../travail` accepts `nature` (`lire` or
`trancher`, `trancher` by default), sets it on the document and in the values of its line;
another value is refused with 422 `champ_invalide`. Text and file blocks are added to a
`lire` as to a `trancher`. Neither database nor server: the database is simulated.

  ~/projects/perso/agora/.venv/bin/python \\
      -m unittest discover -s tests/python -p test_nature_travail_619.py
"""

import asyncio
import sys
import unittest
from contextlib import asynccontextmanager
from pathlib import Path
from types import SimpleNamespace
from unittest import mock

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from pydantic import ValidationError  # noqa: E402

from sentinel_agora.v2.db import decks as dbt  # noqa: E402
from sentinel_agora.v2.domain import events as ev  # noqa: E402
from sentinel_agora.v2.domain import decks as T  # noqa: E402
from sentinel_agora.v2.domain.refus import RefusDomaine  # noqa: E402
from sentinel_agora.v2.routes import decks as rt  # noqa: E402
from sentinel_agora.v2.services import decks as st  # noqa: E402

AGENT = SimpleNamespace(handle="nexus@sentinel", agent_id=5, session_id=4, is_human=False,
                        signataire="nexus@sentinel")
FIL = SimpleNamespace(id=88)


def run(coro):
    return asyncio.run(coro)


def refus(fn, *a, **k) -> RefusDomaine:
    try:
        fn(*a, **k)
    except RefusDomaine as e:
        return e
    raise AssertionError("aucun refus")


class Nature(unittest.TestCase):

    def test_trancher_par_defaut(self):
        self.assertEqual(T.validate_nature(None), "trancher")

    def test_lire_et_trancher(self):
        for n in ("lire", "trancher"):
            self.assertEqual(T.validate_nature(n), n)

    def test_valeur_inconnue_422(self):
        for raw in ("", "Lire", "brouillon"):
            with self.subTest(raw=raw):
                e = refus(T.validate_nature, raw)
                self.assertEqual((e.status, e.body["error"]), (422, "champ_invalide"))
                self.assertEqual(e.body["fields"][0]["name"], "nature")

    def test_le_corps(self):
        self.assertIsNone(rt.OpenBody(title="Plan").nature)
        self.assertEqual(rt.OpenBody(title="Plan", nature="lire").nature, "lire")
        with self.assertRaises(ValidationError):
            rt.OpenBody(title="Plan", genre="lire")


class Ouvrir(unittest.TestCase):

    def _ouvrir(self, nature):
        creer = mock.AsyncMock(return_value=(7, 900))
        # the recipient is read from the database (the thread's human).
        sans_humain = mock.AsyncMock(return_value=None)
        with mock.patch.object(st, "_admit", mock.AsyncMock()), \
                mock.patch.object(st, "_guard", return_value=[]), \
                        mock.patch.object(st.dbt, "feedback_human",
                                          mock.AsyncMock(return_value=None)), \
                mock.patch.object(st.sdocs.tdb, "human_participant", sans_humain), \
                mock.patch.object(st.dbt, "create_document", creer):
            doc, _dest = run(st.open_up(None, None, AGENT, FIL, None, " Plan ", False, nature))
        return doc, creer

    def test_sans_nature_trancher(self):
        doc, creer = self._ouvrir(None)
        self.assertEqual(doc, 7)
        args = creer.await_args.args
        self.assertEqual(args[-1], "trancher")
        self.assertEqual(args[-2]["nature"], "trancher")

    def test_lire_sur_le_document_et_la_ligne(self):
        _doc, creer = self._ouvrir("lire")
        args = creer.await_args.args
        self.assertEqual(args[-1], "lire")
        self.assertEqual(args[-2], {"par": "agent", "qui": "nexus@sentinel", "titre": "Plan",
                                    "travail": True, "nature": "lire"})
        self.assertEqual(args[5], 'Deck "Plan" opened by nexus@sentinel')

    def test_inconnue_refusee_sans_ecrire(self):
        with self.assertRaises(RefusDomaine):
            self._ouvrir("brouillon")

    def test_la_base_ecrit_la_nature(self):
        vus = []

        class Con:
            async def execute(self, sql, params=()):
                vus.append((sql, params))
                return SimpleNamespace(lastrowid=7)

        class Db:
            @asynccontextmanager
            async def transaction(self):
                yield Con()

        with mock.patch.object(dbt.messages, "insert_system", mock.AsyncMock(return_value=900)):
            for nature, attendu in ((None, "trancher"), ("lire", "lire")):
                vus.clear()
                kw = {} if nature is None else {"nature": nature}
                run(dbt.create_document(Db(), 88, "Plan", 5, 4, "ligne", "2026-10-10T10:00:00Z",
                                       {}, **kw))
                self.assertIn("nature", vus[0][0])
                self.assertEqual(vus[0][1][-4], attendu)

    def test_la_reponse_rend_la_nature(self):
        doc = {"id": 7, "thread_id": 88, "title": "Plan", "created_session": 4,
               "created_at": "2026-10-10T10:00:00Z", "blocs_vivants": 0, "bloc_modifie_le": None,
               "archive_le": None, "archive_par": None, "nature": "lire"}
        self.assertEqual(st.document_rendered(doc)["nature"], "lire")

    def test_la_ligne_ne_change_pas_de_texte(self):
        data = {"par": "agent", "qui": "x", "titre": "P", "travail": True}
        self.assertEqual(ev.texte("document", dict(data, nature="lire")),
                         ev.texte("document", data))


def _document(nature):
    return {"id": 7, "thread_id": 88, "title": "Maquettes", "nature": nature, "archive_le": None,
            "owner_agent": 5}


class BlocsSurUnLire(unittest.TestCase):
    """The addition does not read the nature: same paths for `lire` and `trancher`."""

    def test_texte_et_piece(self):
        for nature in T.NATURE_KINDS:
            for type_, contenu, piece in (("texte", "## Vue", None), ("piece", None, 13)):
                with self.subTest(nature=nature, type=type_):
                    add_to = mock.AsyncMock(return_value=412)
                    with mock.patch.object(st, "_admit", mock.AsyncMock()), \
                            mock.patch.object(st, "_guard", return_value=[]), \
                        mock.patch.object(st.dbt, "feedback_human",
                                          mock.AsyncMock(return_value=None)), \
                            mock.patch.object(st.dbt, "document",
                                              mock.AsyncMock(return_value=_document(nature))), \
                            mock.patch.object(st.dpieces, "get", mock.AsyncMock(return_value={
                                "thread_id": 88, "message_deleted_at": None})), \
                            mock.patch.object(st.dbt, "add_to", add_to):
                        bid = run(st.add_to(None, None, AGENT, FIL, None, 7, type_, contenu,
                                             piece, None, None, False))
                    self.assertEqual(bid, 412)
                    self.assertEqual(add_to.await_args.args[3]["type"], type_)

    def test_fichier_depose(self):
        for nature in T.NATURE_KINDS:
            with self.subTest(nature=nature):
                deposer = mock.AsyncMock(return_value={"bloc_id": 412, "ligne_id": 901,
                                                       "regroupee": False})
                config = SimpleNamespace(pieces=SimpleNamespace(taille_max=10, regroupement_s=300))
                with mock.patch.object(st, "_admit", mock.AsyncMock()), \
                        mock.patch.object(st, "_guard", return_value=[]), \
                        mock.patch.object(st.dbt, "feedback_human",
                                          mock.AsyncMock(return_value=None)), \
                        mock.patch.object(st.dbt, "document",
                                          mock.AsyncMock(return_value=_document(nature))), \
                        mock.patch.object(st.spieces, "dossier", return_value=Path("/nulle-part")), \
                        mock.patch.object(st.spieces, "receive",
                                          mock.AsyncMock(return_value=(4, "sha", b"\x89PNG"))), \
                        mock.patch.object(st.dpr, "check_taille"), \
                        mock.patch.object(st.dpr, "check_type", return_value="image/png"), \
                        mock.patch.object(st.dpr, "clean_name", return_value="vue.png"), \
                        mock.patch.object(st.dbt, "deposit_file", deposer), \
                        mock.patch.object(st, "read_block", mock.AsyncMock(return_value={"id": 412})), \
                        mock.patch.object(Path, "unlink"):
                    r = run(st.deposit_file(None, config, AGENT, FIL, None, 7, None, "vue.png",
                                               "image/png", "Écran", None, False))
                self.assertEqual(r["bloc"], {"id": 412})
                deposer.assert_awaited_once()


if __name__ == "__main__":
    unittest.main()
