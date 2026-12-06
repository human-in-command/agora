"""Part 3 (sections, tidying, restoring) and the choices of a document to decide. Pure rules,
service and routes; the database is simulated.

  ~/projects/perso/agora/.venv/bin/python \\
      -m unittest discover -s tests/python -p test_sections_565.py
"""

import asyncio
import inspect
import sys
import unittest
from pathlib import Path
from types import SimpleNamespace
from unittest import mock

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from pydantic import ValidationError  # noqa: E402

from sentinel_agora.v2.db import schema  # noqa: E402
from sentinel_agora.v2.db import decks as dbt  # noqa: E402
from sentinel_agora.v2.domain import decks as T  # noqa: E402
from sentinel_agora.v2.routes import decks as rt  # noqa: E402
from sentinel_agora.v2.services import decks as st  # noqa: E402

AGENT = SimpleNamespace(handle="nexus@sentinel", agent_id=5, session_id=4, is_human=False,
                        signataire="nexus@sentinel")
AUTRE = SimpleNamespace(handle="autre@sentinel", agent_id=9, session_id=8, is_human=False,
                        signataire="autre@sentinel")
HUMAIN = SimpleNamespace(handle="clara", agent_id=1, session_id=None, is_human=True,
                         signataire="Clara")
FIL = SimpleNamespace(id=88, subject="Sujet", is_ferme=False, is_archived=False)


def run(coro):
    return asyncio.run(coro)


def refus(fn, *a, **k):
    try:
        r = fn(*a, **k)
        if inspect.iscoroutine(r):
            run(r)
    except Exception as e:  # RefusDomaine or AgoraError: `status` and `body`
        if hasattr(e, "status"):
            return e
        raise
    raise AssertionError("aucun refus")


def code(e) -> tuple[int, str]:
    return e.status, e.body["error"]


# A document: 1 outside a section, 2 section, 3, 4 (archived), 5 section, 6.
ORDRE = [(1, "texte", False), (2, "section", False), (3, "texte", False),
         (4, "piece", True), (5, "section", False), (6, "texte", False)]


class Section(unittest.TestCase):

    def test_titre_et_description(self):
        self.assertEqual(T.split_section("## Contexte\n\nCe qui suit."),
                         ("Contexte", "Ce qui suit."))
        self.assertEqual(T.split_section("\n\nContexte  general\n"), ("Contexte general", ""))
        self.assertEqual(T.split_section("### Plan ###"), ("Plan", ""))

    def test_les_bornes(self):
        self.assertEqual(T.validate_section("## T\nd"), "## T\nd")
        self.assertEqual(T.validate_section("## Contexte\n\nAvant de trancher."),
                         "## Contexte\n\nAvant de trancher.")
        for raw, probleme in ((None, "missing"), ("  \n", "missing"), ("## \nx", "missing"),
                              ("#" + " x" * 150, "title")):
            with self.subTest(raw=raw):
                e = refus(T.validate_section, raw)
                self.assertEqual(code(e), (422, "champ_invalide"))
                self.assertIn(probleme, e.body["fields"][0]["problem"])
        for raw in (
            "T\n" + "d" * 401,
            "## " + "t" * 200 + "\n\n" + "d" * 400,
            "## Summary\n\n| Col A | Col B |\n| --- | --- |\n| 1 | 2 |",
        ):
            with self.subTest(too_long=raw[:40]):
                e = refus(T.validate_section, raw)
                self.assertEqual(code(e), (422, "section_too_long"))
                self.assertIn("400 characters, no tables", e.body["why"])
        self.assertEqual(T.validate_section("T\n" + "d" * 400), "T\n" + "d" * 400)

    def test_ajout_et_modification(self):
        self.assertIn("section", T.TYPES)
        self.assertEqual(T.validate_addition("section", "## T", None, None),
                         {"type": "section", "contenu": "## T", "piece_id": None,
                          "legende": None})
        # the section carries a file; only a caption without a file remains refused (the detail is in
        # test_section_piece_642.py).
        self.assertEqual(code(refus(T.validate_addition, "section", "T", None, "l")),
                         (422, "champ_invalide"))
        self.assertEqual(T.validate_edit("section", "## U", None), {"contenu": "## U"})
        self.assertEqual(code(refus(T.validate_edit, "section", "T\n" + "x" * 500, None)),
                         (422, "section_too_long"))

    def test_pas_de_statut(self):
        self.assertIsNone(T.status_initial("section"))
        e = T.refusal_without_status(88, 2)
        self.assertEqual(code(e), (422, "sans_statut"))

    def test_appartenance(self):
        self.assertEqual(T.sections_of_blocks(ORDRE),
                         {1: None, 2: None, 3: 2, 4: 2, 5: None, 6: 5})

    def test_une_section_archivee_ne_coupe_rien(self):
        ordre = [(2, "section", False), (3, "texte", False), (5, "section", True),
                 (6, "texte", False)]
        self.assertEqual(T.sections_of_blocks(ordre), {2: None, 3: 2, 5: 2, 6: 2})
        self.assertEqual(T.blocks_of_section(ordre, 2), [2, 3, 5, 6])
        self.assertEqual(code(refus(T.blocks_of_section, ordre, 5)), (422, "champ_invalide"))

    def test_les_blocs_d_une_section(self):
        self.assertEqual(T.blocks_of_section(ORDRE, 2), [2, 3, 4])
        self.assertEqual(T.blocks_of_section(ORDRE, 5), [5, 6])
        for n in (1, 3, 99):
            self.assertEqual(code(refus(T.blocks_of_section, ORDRE, n)), (422, "champ_invalide"))


class Rangement(unittest.TestCase):

    def test_apres_une_autre_section(self):
        self.assertEqual(T.order_after_section_move(ORDRE, 2, 5), [1, 5, 6, 2, 3, 4])

    def test_en_tete_les_blocs_hors_section_restent_devant(self):
        self.assertEqual(T.order_after_section_move(ORDRE, 5, 0), [1, 5, 6, 2, 3, 4])
        self.assertEqual(T.order_after_section_move(ORDRE, 2, 0), [1, 2, 3, 4, 5, 6])

    def test_refus(self):
        for section, apres in ((2, 3), (2, 2), (2, 1), (2, 99), (3, 5)):
            with self.subTest(section=section, apres=apres):
                self.assertEqual(code(refus(T.order_after_section_move, ORDRE,
                                            section, apres)), (422, "champ_invalide"))

    def test_le_droit(self):
        self.assertTrue(T.can_file_section(5, 5))
        self.assertFalse(T.can_file_section(9, 5))
        self.assertFalse(T.can_file_section(None, 5))
        self.assertEqual(code(T.refusal_file_section({"id": 2, "thread_id": 88})),
                         (403, "pas_proprietaire"))


class Conversion(unittest.TestCase):

    def test_la_regle(self):
        self.assertTrue(T.convertible_to_section("texte", "## Contexte\n\nCourt."))
        self.assertFalse(T.convertible_to_section("texte", "Pas de titre"))
        self.assertFalse(T.convertible_to_section("piece", None))
        self.assertFalse(T.convertible_to_section("texte", "## T\n\n| a |"))
        self.assertFalse(T.convertible_to_section("texte", "# " + "x" * 201))

    def test_dans_la_v65(self):
        src = inspect.getsource(schema._migrate_64_65)
        self.assertIn("decks.headers_to_convert(con)", src)
        self.assertIn("decks.convert_headers(con, entetes)", src)
        self.assertIn("converties != len(entetes)", src)
        self.assertLess(src.index("SQL_V65_CHOICE"), src.index("headers_to_convert"))

    def test_trancher_et_a_voir_seulement(self):
        src = inspect.getsource(dbt.headers_to_convert)
        self.assertIn("dt.NATURE_SETTLE", src)
        self.assertIn("dt.STATUS_NEW", src)
        self.assertIn("dt.convertible_to_section", src)
        self.assertIn("statut = NULL", inspect.getsource(dbt.convert_headers))
        self.assertEqual(run(dbt.convert_headers(None, [])), 0)


class Choix(unittest.TestCase):

    def test_la_cle(self):
        self.assertEqual(T.key_choice("Je ne sais pas"), "je_ne_sais_pas")
        self.assertEqual(T.key_choice("À refaire"), "a_refaire")
        self.assertEqual(T.key_choice("  Oui ! "), "oui")

    def test_valider(self):
        self.assertIsNone(T.validate_choice(None, "trancher"))
        self.assertEqual(
            T.validate_choice(["Oui", {"libelle": "Non", "reprise": True}, "Je ne sais pas"],
                            "trancher"),
            [{"cle": "oui", "libelle": "Oui", "reprise": False},
             {"cle": "non", "libelle": "Non", "reprise": True},
             {"cle": "je_ne_sais_pas", "libelle": "Je ne sais pas", "reprise": False}])

    def test_refus(self):
        for raw, nature in ((["Oui", "Non"], "lire"), (["Oui"], "trancher"),
                            (["a", "b", "c", "d", "e", "f", "g"], "trancher"),
                            (["Oui", "oui"], "trancher"), (["À voir", "Non"], "trancher"),
                            (["???", "Non"], "trancher"), (["x" * 41, "Non"], "trancher"),
                            (["", "Non"], "trancher")):
            with self.subTest(raw=raw):
                e = refus(T.validate_choice, raw, nature)
                self.assertEqual(code(e), (422, "champ_invalide"))
                self.assertEqual(e.body["fields"][0]["name"], "choix")

    def test_ceux_du_document(self):
        self.assertEqual([c["cle"] for c in T.choice_of_document("trancher", None)],
                         ["retenu", "a_refaire", "ecarte"])
        self.assertEqual(T.choice_of_document("lire", None), [])
        self.assertEqual(T.choice_of_document("trancher", '[{"cle": "oui", "libelle": "Oui", '
                                                         '"reprise": false}]'),
                         [{"cle": "oui", "libelle": "Oui", "reprise": False}])

    def test_les_statuts_d_avant_restent_valides(self):
        for s in T.STATUSES:
            self.assertEqual(T.validate_status(s), s)
        self.assertEqual(T.resumptions(T.CHOICE_DEFAULT), {"a_refaire"})

    def test_statut_et_reprise_des_choix_poses(self):
        choix = T.validate_choice(["Oui", {"libelle": "Non", "reprise": True}], "trancher")
        self.assertEqual(T.validate_status("non", choix), "non")
        self.assertEqual(T.validate_status("a_voir", choix), "a_voir")
        self.assertEqual(code(refus(T.validate_status, "retenu", choix)), (422, "champ_invalide"))
        self.assertEqual(T.status_after_edit("non", T.resumptions(choix)), "a_voir")
        self.assertEqual(T.status_after_edit("oui", T.resumptions(choix)), "oui")
        self.assertIn("« Non »", T.line_status("Clara", 3, "non", 88, "S", choix))
        self.assertIn("« retenu »", T.line_status("Clara", 3, "retenu", 88, "S"))

    def test_le_corps_et_la_vue(self):
        b = rt.OpenBody(title="P", choices=["Oui", {"label": "Non", "resume": True}])
        self.assertEqual(b.choices[0], "Oui")
        self.assertTrue(b.choices[1].resume)
        with self.assertRaises(ValidationError):
            rt.OpenBody(title="P", choices=[{"label": "Non", "key": "x"}])
        doc = {"id": 7, "thread_id": 88, "title": "Plan", "created_session": 4,
               "created_at": "2026-10-10T10:00:00Z", "blocs_vivants": 0,
               "bloc_modifie_le": None, "nature": "lire"}
        self.assertEqual(st.document_rendered(doc)["choix"], [])

    def test_l_ouverture_les_ecrit(self):
        creer = mock.AsyncMock(return_value=(7, 900))
        with mock.patch.object(st, "_admit", mock.AsyncMock()), \
                mock.patch.object(st, "_guard", return_value=[]) as garde, \
                mock.patch.object(st.sdocs.tdb, "human_participant",
                                  mock.AsyncMock(return_value=None)), \
                mock.patch.object(st.dbt, "create_document", creer):
            run(st.open_up(None, None, AGENT, FIL, None, "Plan", False, None, ["Oui", "Non"]))
        self.assertEqual([c["cle"] for c in creer.await_args.kwargs["choix"]], ["oui", "non"])
        self.assertEqual(garde.call_args.args[3]["choix"], "Oui Non")


def _bloc(**k):
    b = {"id": 3, "document_id": 7, "thread_id": 88, "position": 2, "type": "texte",
         "contenu": "x", "piece_id": None, "legende": None, "version": 2, "statut": "a_voir",
         "created_by": 5, "created_session": 4, "created_at": "t", "owner_agent": 5,
         "updated_by": 5, "updated_session": 4, "updated_at": "t", "archived_at": None,
         "secret_like": None}
    b.update(k)
    return b


DOC = {"id": 7, "thread_id": 88, "owner_agent": 5, "nature": "trancher", "choix": None,
       "archive_le": None}


class Service(unittest.TestCase):

    def _avec(self, bloc, **ecritures):
        patches = [mock.patch.object(st, "_admit", mock.AsyncMock()),
                   mock.patch.object(st, "get_block", mock.AsyncMock(return_value=bloc)),
                   mock.patch.object(st, "get_document", mock.AsyncMock(return_value=DOC)),
                   mock.patch.object(st, "_remarks_of", mock.AsyncMock(return_value=[]))]
        patches += [mock.patch.object(st.dbt, k, v) for k, v in ecritures.items()]
        return patches

    def _jouer(self, patches, coro_fn):
        for p in patches:
            p.start()
        try:
            return run(coro_fn())
        finally:
            for p in reversed(patches):
                p.stop()

    def test_statut_d_une_section_422(self):
        poser = mock.AsyncMock()
        patches = self._avec(_bloc(type="section", statut=None), set_status=poser)
        e = refus(lambda: self._jouer(
            patches, lambda: st.set_status(None, HUMAIN, FIL, 3, 2, "retenu")))
        self.assertEqual(code(e), (422, "sans_statut"))
        poser.assert_not_awaited()

    def test_statut_hors_des_choix_422(self):
        doc = dict(DOC, choix='[{"cle": "oui", "libelle": "Oui", "reprise": false}, '
                              '{"cle": "non", "libelle": "Non", "reprise": false}]')
        patches = self._avec(_bloc())
        patches[2] = mock.patch.object(st, "get_document", mock.AsyncMock(return_value=doc))
        e = refus(lambda: self._jouer(
            patches, lambda: st.set_status(None, HUMAIN, FIL, 3, 2, "retenu")))
        self.assertEqual(code(e), (422, "champ_invalide"))

    def test_restaurer_un_bloc_vivant_ne_change_rien(self):
        restore = mock.AsyncMock()
        self._jouer(self._avec(_bloc(), restore=restore),
                    lambda: st.restore(None, AGENT, FIL, None, 3, 2))
        restore.assert_not_awaited()

    def test_restaurer_le_bloc_d_un_autre_403(self):
        async def restore(db, tid, bid, verifier, *a):
            verifier(_bloc(archived_at="t"))
        for bloc in (_bloc(archived_at="t"), _bloc()):
            e = refus(lambda: self._jouer(self._avec(bloc, restore=restore),
                                          lambda: st.restore(None, AUTRE, FIL, None, 3, 2)))
            self.assertEqual(code(e), (403, "pas_proprietaire"))

    def test_restaurer_verifie_la_version(self):
        async def restore(db, tid, bid, verifier, *a):
            verifier(_bloc(archived_at="t", version=3))
        e = refus(lambda: self._jouer(self._avec(_bloc(archived_at="t"), restore=restore),
                                      lambda: st.restore(None, AGENT, FIL, None, 3, 2)))
        self.assertEqual(code(e), (409, "version_perimee"))

    def test_avec_blocs_sur_un_bloc_qui_n_est_pas_une_section_422(self):
        e = refus(lambda: self._jouer(self._avec(_bloc()),
                                      lambda: st.move(None, AGENT, FIL, None, 3, 2, 0, True)))
        self.assertEqual(code(e), (422, "champ_invalide"))

    def test_avec_blocs_par_le_proprietaire_du_document_seul(self):
        vus = []

        async def move(db, tid, bid, verifier, apres, agent, session, now, avec_blocs):
            vus.append(avec_blocs)
            verifier(_bloc(type="section", statut=None, owner_agent=9))
        section = _bloc(type="section", statut=None, owner_agent=9)
        e = refus(lambda: self._jouer(self._avec(section, move=move),
                                      lambda: st.move(None, AUTRE, FIL, None, 3, 2, 0, True)))
        self.assertEqual(code(e), (403, "pas_proprietaire"))
        self._jouer(self._avec(section, move=move),
                    lambda: st.move(None, AGENT, FIL, None, 3, 2, 0, True))
        self.assertEqual(vus, [True, True])

    def test_l_humain_range_tout(self):
        async def move(db, tid, bid, verifier, *a):
            verifier(_bloc(type="section", statut=None, owner_agent=9))
        patches = self._avec(_bloc(type="section", statut=None, owner_agent=9),
                             move=move)
        patches.append(mock.patch.object(st, "_open", lambda t: None))
        self._jouer(patches, lambda: st.move(None, HUMAIN, FIL, None, 3, 2, 0, True))

    def test_modifier_passe_les_reprises_du_document(self):
        edit = mock.AsyncMock()
        patches = self._avec(_bloc(), edit=edit)
        patches.append(mock.patch.object(st, "_guard", return_value=[]))
        self._jouer(patches, lambda: st.edit(None, None, AGENT, FIL, None, 3, 2, "y", None,
                                                 False))
        self.assertEqual(edit.await_args.args[-1], {"a_refaire"})

    def test_la_vue_d_une_section(self):
        v = st.block_view(_bloc(type="section", contenu="## Plan\n\nCourt.", statut=None))
        self.assertEqual((v["titre"], v["description"], v["section"]), ("Plan", "Court.", None))
        v = st.block_view(_bloc(), section=2)
        self.assertEqual((v["titre"], v["section"]), (None, 2))

    def test_lire_une_section(self):
        rows = [_bloc(id=i, type=t) for i, t, _a in ORDRE if not _a]
        with mock.patch.object(st, "get_document", mock.AsyncMock(return_value=dict(
                    DOC, title="P", created_session=4, created_at="t", blocs_vivants=5,
                    bloc_modifie_le=None))), \
                mock.patch.object(st, "with_to_see", mock.AsyncMock(
                    side_effect=lambda db, docs: [dict(d, a_voir=0) for d in docs])), \
                mock.patch.object(st.dbt, "order_types", mock.AsyncMock(return_value=ORDRE)), \
                mock.patch.object(st.dbt, "blocks", mock.AsyncMock(return_value=rows)), \
                mock.patch.object(st.dbt, "remarks", mock.AsyncMock(return_value={})), \
                mock.patch.object(st.dbt, "remarks_globales", mock.AsyncMock(return_value=[])), \
                mock.patch.object(st.dbt, "open_ones", mock.AsyncMock(return_value={})):
            out = run(st.read_one(None, 88, 7, False, 2))
            self.assertEqual([(b["id"], b["section"]) for b in out["blocs"]], [(2, None), (3, 2)])
            e = refus(lambda: st.read_one(None, 88, 7, False, 3))
            self.assertEqual(code(e), (422, "champ_invalide"))


class Routes(unittest.TestCase):

    def test_les_routes(self):
        chemins = {(r.path, tuple(sorted(r.methods))) for r in rt.router.routes}
        for chemin in ("/api/v3/threads/{thread_id}/blocks/{block_id}/restore",
                       "/api/v3/ui/threads/{thread_id}/blocks/{block_id}/move",
                       "/api/v3/ui/threads/{thread_id}/decks/{document_id}/sections"):
            self.assertIn((chemin, ("POST",)), chemins)

    def test_les_corps(self):
        self.assertFalse(rt.MoveBody(version=1, after=0).with_blocks)
        self.assertTrue(rt.MoveBody(version=1, after=0, with_blocks=True).with_blocks)
        self.assertIsNone(rt.SectionBody(content="## T").after)
        with self.assertRaises(ValidationError):
            rt.SectionBody(content="")


if __name__ == "__main__":
    unittest.main()
