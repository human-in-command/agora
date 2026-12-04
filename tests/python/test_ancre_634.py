"""A block remark keeps the anchor of a passage (quote, before, after, as rendered on screen)
and the block's version at creation; at reading, its state (`intact`, `retrouve`,
`modifie`). A global remark has no anchor. Pure rules, views, schema and routes: neither
database nor server (the migration is proven on a copy of the database).

  ~/projects/perso/agora/.venv/bin/python \\
      -m unittest discover -s tests/python -p test_ancre_634.py
"""

import asyncio
import inspect
import json
import sys
import unittest
from pathlib import Path
from types import SimpleNamespace
from unittest import mock

from fastapi.exceptions import RequestValidationError
from pydantic import ValidationError

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2 import errors  # noqa: E402
from sentinel_agora.v2.db import display as dba  # noqa: E402
from sentinel_agora.v2.db import schema  # noqa: E402
from sentinel_agora.v2.db import decks as dbt  # noqa: E402
from sentinel_agora.v2.domain import anchors as A  # noqa: E402
from sentinel_agora.v2.errors import AgoraError  # noqa: E402
from sentinel_agora.v2.routes import decks as rt  # noqa: E402
from sentinel_agora.v2.services import decks as st  # noqa: E402

GRAMMAIRE = Path(__file__).resolve().parents[2] / "connector" / "grammaire.json"


def _ligne(**extra):
    row = {
        "id": 7, "bloc_id": 412, "texte": "trop long", "le": "2026-10-10T13:00:00Z",
        "par_session": 3, "par_name": "clara", "par_type": "humain", "par_repo": None,
        "par_machine": None, "par_session_code": None, "par_session_role": None,
        "secret_like": None, "ancre": None, "ancre_version": None, "bloc_version": 4,
        "bloc_texte": None,
    }
    row.update(extra)
    return row


def _anchor(citation="le passage vise", avant="avant ", apres=" apres"):
    return json.dumps({"citation": citation, "avant": avant, "apres": apres})


class Etat(unittest.TestCase):

    def test_sans_ancre(self):
        self.assertIsNone(A.etat(None, 4, None, "texte"))

    def test_intact_version_inchangee(self):
        self.assertEqual(A.etat(4, 4, "absent du texte", "autre chose"), A.INTACT_ONE)

    def test_retrouve_mot_pour_mot(self):
        self.assertEqual(A.etat(4, 5, "le passage", "Voici le passage vise."), A.FOUND_AGAIN)

    def test_retrouve_malgre_le_markdown(self):
        source = "Il faut **vraiment** relire\nla [page](https://x.org/a) du `plan`."
        rendu = "Il faut vraiment relire la page du plan."
        self.assertEqual(A.etat(1, 2, rendu, source), A.FOUND_AGAIN)

    def test_retrouve_a_travers_une_liste(self):
        source = "Points :\n\n- premier point\n- second point\n"
        self.assertEqual(A.etat(1, 3, "premier point\nsecond point", source), A.FOUND_AGAIN)

    def test_retrouve_espaces_differents(self):
        self.assertEqual(A.etat(1, 2, "deux   mots", "deux\u00a0mots"), A.FOUND_AGAIN)

    def test_modifie_passage_disparu(self):
        self.assertEqual(A.etat(1, 2, "le passage vise", "Tout a ete reecrit."), A.EDITED)

    def test_modifie_bloc_vide(self):
        self.assertEqual(A.etat(1, 2, "le passage", None), A.EDITED)

    def test_modifie_citation_faite_de_marques(self):
        self.assertEqual(A.etat(1, 2, "***", "du texte *** ici"), A.EDITED)


class Normaliser(unittest.TestCase):

    def test_liens_images_balises_entites(self):
        self.assertEqual(A.canonicalize("![logo](a.png) <b>gras</b> &amp; [ref][1]"),
                         "logogras&ref")

    def test_lien_automatique_garde(self):
        self.assertEqual(A.canonicalize("<https://x.org>"), "https://x.org")

    def test_titres_citations_tableaux(self):
        self.assertEqual(A.canonicalize("## Titre\n> cite\n| a | b |\n|---|---|\n| c | d |"),
                         "Titreciteabcd")

    def test_forme_unicode(self):
        self.assertEqual(A.canonicalize("e\u0301te"), A.canonicalize("\u00e9te"))


class Valider(unittest.TestCase):

    def test_tel_que_recu(self):
        self.assertEqual(A.validate("  le passage  ", None, "suite"),
                         {"citation": "  le passage  ", "avant": "", "apres": "suite"})

    def test_citation_vide(self):
        for c in (None, "", "   \n"):
            with self.assertRaises(AgoraError) as ctx:
                A.validate(c)
            self.assertEqual(ctx.exception.status, 422)
            self.assertEqual(ctx.exception.body["error"], "champ_invalide")
            self.assertEqual(ctx.exception.body["fields"][0]["name"], "ancre.citation")

    def test_bornes(self):
        A.validate("x" * A.QUOTE_MAX, "a" * A.CONTEXT_MAX, "b" * A.CONTEXT_MAX)
        with self.assertRaises(AgoraError):
            A.validate("x" * (A.QUOTE_MAX + 1))
        with self.assertRaises(AgoraError) as ctx:
            A.validate("x", "a" * (A.CONTEXT_MAX + 1))
        self.assertEqual(ctx.exception.body["fields"][0]["name"], "ancre.avant")

    def test_refus_globale(self):
        r = A.refusal_globale()
        self.assertEqual((r.status, r.body["error"]), (422, "champ_invalide"))
        self.assertEqual(r.body["fields"][0]["name"], "ancre")


class Vues(unittest.TestCase):

    def test_sans_ancre(self):
        for vue in (st.remark_view(_ligne()), st.remark_thread_view(_ligne())):
            self.assertIsNone(vue["ancre"])
            self.assertIsNone(vue["ancre_version"])
            self.assertIsNone(vue["ancre_etat"])

    def test_intact(self):
        vue = st.remark_view(_ligne(ancre=_anchor(), ancre_version=4))
        self.assertEqual(vue["ancre"], {"citation": "le passage vise", "avant": "avant ",
                                        "apres": " apres"})
        self.assertEqual(vue["ancre_version"], 4)
        self.assertEqual(vue["ancre_etat"], "intact")

    def test_retrouve_et_modifie(self):
        r = _ligne(ancre=_anchor(), ancre_version=2, bloc_texte="… le *passage* vise …")
        self.assertEqual(st.remark_thread_view(r)["ancre_etat"], "retrouve")
        r = _ligne(ancre=_anchor(), ancre_version=2, bloc_texte="reecrit")
        self.assertEqual(st.remark_thread_view(r)["ancre_etat"], "modifie")
        self.assertEqual(st.remark_thread_view(r)["ancre_version"], 2)

    def test_lignes_sans_colonnes_d_ancre(self):
        row = _ligne()
        for cle in ("ancre", "ancre_version", "bloc_version", "bloc_texte"):
            del row[cle]
        self.assertIsNone(st.remark_view(row)["ancre_etat"])


class Schema(unittest.TestCase):

    def test_version_66(self):
        self.assertEqual(schema.VERSION, 100)  # v75 follows v74, v76 follows v75, v77 follows v76, v78 follows v77, v79 follows v78, v80 follows v79; v81 (for whom); v85 (creator_absent, "without me"); v86 (the attached video); v87 (the attached audio); v88 ("said by" a named human); v89 (automatic handoff); v90 (enrollment account); v91 (the ⏳ line); v92 (e-mail address); v93 (passkeys); v94 (the human without a machine); v95 (the code gateway), v96 (its history); v97 (its presence); v98 (pinned documents); v100 (the place of shortcuts)
        sql = "\n".join(dbt.SQL_V66)
        self.assertIn("ALTER TABLE blocs_remarques ADD COLUMN ancre TEXT", sql)
        self.assertIn("json_valid(ancre)", sql)
        self.assertIn("ALTER TABLE blocs_remarques ADD COLUMN ancre_version INTEGER", sql)
        # The ALTERs of v67 follow those of v66 (v68 then v69 followed: a fresh database ends with
        # other blocks, we no longer look at the end).
        self.assertIn("".join(s + ";\n" for s in (*dbt.SQL_V66, *dba.SQL_V67, *dbt.SQL_V67)),
                      schema.full_sql())

    def test_migration(self):
        src = inspect.getsource(schema._migrate_65_66)
        for attendu in ("BEGIN IMMEDIATE", "SQL_V66", "user_version = 66", "ROLLBACK",
                        "_violations", "pragma_table_info('blocs_remarques')",
                        "sum(id)", "colonnes != 2"):
            self.assertIn(attendu, src)
        self.assertIn("_migrate_65_66(con)", inspect.getsource(schema.ensure))

    def test_lecture_et_ecriture(self):
        self.assertIn("rb.version AS bloc_version", dbt._REMARK_COLS)
        self.assertIn("bloc_texte", dbt._REMARK_COLS)
        self.assertIn("LEFT JOIN blocks rb ON rb.id = r.block_id", dbt._REMARK_FROM)
        src = inspect.getsource(dbt.add_remark)
        self.assertIn("anchor_version", src)
        self.assertIn("SELECT version FROM blocks WHERE id = ?", src)


def _refus_de_format(data) -> dict:
    try:
        rt.RemarkBody.model_validate(data)
    except ValidationError as e:
        return errors.refus_de_format(RequestValidationError(e.errors(), body=data))
    raise AssertionError(f"{data!r} accepte")


class Corps(unittest.TestCase):

    def test_ancre_facultative(self):
        self.assertIsNone(rt.RemarkBody(body="x").anchor)
        b = rt.RemarkBody.model_validate({"body": "x", "anchor": {"quote": "c"}})
        self.assertEqual(rt.v3.stored_body("POST", "/api/v3/threads/{thread_id}/blocks/{block_id}/remarks",
                                           b).ancre, {"citation": "c", "avant": "", "apres": ""})

    def test_bornes_du_corps(self):
        corps = _refus_de_format({"body": "x", "anchor": {"quote": "c" * 1001}})
        self.assertEqual(corps["error"], "champ_invalide")
        self.assertEqual(corps["fields"][0]["limit"], 1000)
        corps = _refus_de_format({"body": "x", "anchor": {"quote": "c", "after": "a" * 121}})
        self.assertEqual(corps["fields"][0]["limit"], 120)
        _refus_de_format({"body": "x", "anchor": {"quote": ""}})
        _refus_de_format({"body": "x", "anchor": {"before": "a"}})
        _refus_de_format({"body": "x", "anchor": {"quote": "c", "position": 3}})


def _humain():
    return SimpleNamespace(is_human=True, agent_id=1, session_id=None, signataire="Clara")


class Service(unittest.TestCase):

    def test_globale_refuse_l_ancre(self):
        ajouter = mock.AsyncMock()
        with mock.patch.object(st, "_open"), \
                mock.patch.object(st, "get_document", mock.AsyncMock(return_value={"id": 7})), \
                mock.patch.object(st, "_freeze"), \
                mock.patch.object(st.dbt, "add_remark", ajouter):
            with self.assertRaises(AgoraError) as ctx:
                asyncio.run(st.remark_on_document(None, None, _humain(), SimpleNamespace(id=88),
                                                  None, 7, "x", False,
                                                  {"citation": "c", "avant": "", "apres": ""}))
        self.assertEqual(ctx.exception.status, 422)
        self.assertEqual(ctx.exception.body["fields"][0]["name"], "ancre")
        ajouter.assert_not_called()

    def _remarquer(self, ancre):
        bloc = {"id": 412, "document_id": 7, "version": 4, "archived_at": None}
        ajouter = mock.AsyncMock(return_value=9)
        with mock.patch.object(st, "_open"), \
                mock.patch.object(st, "get_block", mock.AsyncMock(return_value=bloc)), \
                mock.patch.object(st, "get_document",
                                  mock.AsyncMock(return_value={"id": 7, "title": "s"})), \
                mock.patch.object(st, "_freeze"), \
                mock.patch.object(st, "_guard", return_value=[]), \
                mock.patch.object(st, "_warn_author", mock.AsyncMock(return_value=None)), \
                mock.patch.object(st.dbt, "add_remark", ajouter), \
                mock.patch.object(st.dbt, "remark", mock.AsyncMock(return_value=_ligne(id=9))):
            asyncio.run(st.remark_on(None, None, _humain(), SimpleNamespace(id=88, subject="s"),
                                     None, 412, "trop long", False, ancre))
        return ajouter

    def test_bloc_garde_l_ancre(self):
        ajouter = self._remarquer({"citation": "le passage", "avant": None, "apres": "x"})
        self.assertEqual(ajouter.call_args.kwargs["ancre"],
                         {"citation": "le passage", "avant": "", "apres": "x"})
        self.assertEqual(ajouter.call_args.kwargs["bloc_id"], 412)

    def test_bloc_sans_ancre(self):
        self.assertIsNone(self._remarquer(None).call_args.kwargs["ancre"])

    def test_citation_blanche_refusee(self):
        with self.assertRaises(AgoraError) as ctx:
            self._remarquer({"citation": "   ", "avant": "", "apres": ""})
        self.assertEqual(ctx.exception.body["fields"][0]["name"], "ancre.citation")


class Grammaire(unittest.TestCase):

    def test_citation_sur_bloc(self):
        g = json.loads(GRAMMAIRE.read_text(encoding="utf-8"))
        bloc = next(c for c in g["commandes"] if c["nom"] == "bloc")
        opt = next(o for o in bloc["opts"] if o["nom"] == "citation")
        self.assertEqual(opt["drapeaux"], ["--citation"])
        self.assertEqual(opt["max"], A.QUOTE_MAX)


if __name__ == "__main__":
    unittest.main()
