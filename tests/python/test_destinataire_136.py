"""For whom a document or review deck is: `humain` (the user will read it) or `agents` (a work
note). The default rule (human in the thread, `trancher` always `humain`), the refusal of a
note on a `trancher`, the reclassification by the human and its Ariane signal, bodies and
views, the v81 migration on an in-memory database. Neither server nor production database.

  cd ~/projects/perso/agora && .venv/bin/python -m unittest discover -s tests/python -p test_destinataire_136.py
"""

import asyncio
import unittest
from types import SimpleNamespace
from unittest import mock

from pydantic import ValidationError

from sentinel_agora.v2.domain import deck_reading as L
from sentinel_agora.v2.domain import decks as T
from sentinel_agora.v2.domain.refus import RefusDomaine
from sentinel_agora.v2.routes import documents as rd
from sentinel_agora.v2.routes import decks as rt
from sentinel_agora.v2.services import documents as sdocs
from sentinel_agora.v2.services import decks as st

AGENT = SimpleNamespace(handle="nexus@sentinel", agent_id=5, session_id=4, is_human=False,
                        signataire="nexus@sentinel")
LOUIS = SimpleNamespace(handle="clara", agent_id=1, session_id=None, is_human=True,
                        signataire="Clara")
FIL = SimpleNamespace(id=88, subject="Etude Documents")
HUMAIN = {"name": "clara", "display_name": "Clara"}


def run(coro):
    return asyncio.run(coro)


def refus(fn, *a, **k) -> RefusDomaine:
    try:
        fn(*a, **k)
    except RefusDomaine as e:
        return e
    raise AssertionError("aucun refus")


class Regle(unittest.TestCase):

    def test_defaut_humain_dans_le_fil(self):
        self.assertEqual(T.resolve_recipient(None, "lire", True),
                         ("humain", T.REASON_HUMAN_IN_THREAD))

    def test_defaut_sans_humain(self):
        self.assertEqual(T.resolve_recipient(None, "lire", False),
                         ("agents", T.REASON_WITHOUT_HUMAN))

    def test_l_appelant_dit(self):
        self.assertEqual(T.resolve_recipient("agents", "lire", True), ("agents", "demande"))
        self.assertEqual(T.resolve_recipient("humain", "lire", False), ("humain", "demande"))

    def test_trancher_toujours_humain(self):
        for humain in (True, False):
            for demande in (None, "humain"):
                self.assertEqual(T.resolve_recipient(demande, "trancher", humain),
                                 ("humain", T.REASON_TO_SETTLE))

    def test_note_sur_un_trancher_refusee(self):
        e = refus(T.resolve_recipient, "agents", "trancher", False)
        self.assertEqual((e.status, e.body["error"]), (422, "champ_invalide"))
        self.assertEqual(e.body["fields"][0]["name"], "destinataire")

    def test_valeur_inconnue_422(self):
        for raw in ("", "Humain", "clara", "note"):
            with self.subTest(raw=raw):
                e = refus(T.resolve_recipient, raw, "lire", True)
                self.assertEqual((e.status, e.body["error"]), (422, "champ_invalide"))
                self.assertEqual(e.body["fields"][0]["name"], "destinataire")


class Reclassement(unittest.TestCase):

    def test_verifier(self):
        self.assertEqual(T.check_reclassification("lire", "agents"), "agents")
        self.assertEqual(T.check_reclassification("trancher", "humain"), "humain")
        for nature, dest in (("trancher", "agents"), ("lire", None), ("lire", "autre")):
            with self.subTest(nature=nature, dest=dest):
                e = refus(T.check_reclassification, nature, dest)
                self.assertEqual((e.status, e.body["error"]), (422, "champ_invalide"))

    def test_la_ligne_d_ariane(self):
        en_note = T.line_reclasse("Clara", "Plan de passation", "agents", 12, 88, "Etude")
        self.assertIn('Clara classified "Plan de passation" as note', en_note)
        self.assertIn("agora assemblage lire 88 12", en_note)
        self.assertIn("for human", T.line_reclasse("Clara", "Plan", "humain", 12, 88, "Etude"))
        longue = T.line_reclasse("Clara", "T" * 200, "agents", 12, 88, "S" * 200)
        self.assertLessEqual(len(longue), 200)

    def _reclasser(self, doc, cible, change=True):
        pose = mock.AsyncMock(return_value=change)
        prevenir = mock.AsyncMock(return_value="nexus@sentinel")
        with mock.patch.object(st, "get_document", mock.AsyncMock(return_value=doc)), \
                mock.patch.object(st.dbt, "set_recipient", pose), \
                mock.patch.object(st, "_warn", prevenir):
            return run(st.reclassify(None, LOUIS, FIL, doc["id"], cible)), pose, prevenir

    DOC = {"id": 12, "title": "Plan", "nature": "lire", "owner_agent": 5, "created_session": 4}

    def test_l_auteur_recoit_un_signe(self):
        prevenu, pose, prevenir = self._reclasser(self.DOC, "agents")
        self.assertEqual(prevenu, "nexus@sentinel")
        self.assertEqual(pose.await_args.args[1:], (88, 12, "agents"))
        args = prevenir.await_args.args
        self.assertEqual((args[3], args[4], args[6]), (5, 4, "owner"))
        self.assertEqual(args[7]("Clara").split(" — ")[0][:40], 'Clara classified "Plan" as note, thread ')

    def test_meme_classement_ne_previent_personne(self):
        prevenu, _pose, prevenir = self._reclasser(self.DOC, "humain", change=False)
        self.assertIsNone(prevenu)
        prevenir.assert_not_awaited()

    def test_un_trancher_ne_devient_pas_une_note(self):
        with self.assertRaises(RefusDomaine):
            self._reclasser({**self.DOC, "nature": "trancher"}, "agents")


class Depot(unittest.TestCase):
    """`choisir_destinataire` reads the thread's human; the deposit writes it."""

    def _choisir(self, humain, nature, demande):
        with mock.patch.object(sdocs.tdb, "human_participant",
                               mock.AsyncMock(return_value=humain)):
            return run(sdocs.choose_recipient(None, FIL, nature, demande))

    def test_avec_humain(self):
        self.assertEqual(self._choisir(HUMAIN, "lire", None),
                         {"destinataire": "humain", "raison": "humain_dans_le_fil",
                          "humain": "Clara"})

    def test_sans_humain(self):
        self.assertEqual(self._choisir(None, "lire", None),
                         {"destinataire": "agents", "raison": "sans_humain", "humain": None})

    def test_note_dans_un_fil_avec_humain(self):
        self.assertEqual(self._choisir(HUMAIN, "lire", "agents")["destinataire"], "agents")

    def test_trancher_sans_humain_reste_humain(self):
        self.assertEqual(self._choisir(None, "trancher", None)["destinataire"], "humain")

    def test_note_sur_un_trancher_refusee(self):
        with self.assertRaises(RefusDomaine):
            self._choisir(HUMAIN, "trancher", "agents")

    def test_le_depot_ecrit_le_destinataire(self):
        create_record = mock.AsyncMock(return_value=(7, 900))
        with mock.patch.object(sdocs, "decide_repository"), \
                mock.patch.object(sdocs.thread_actions, "kinds_of", mock.AsyncMock(return_value=set())), \
                mock.patch.object(sdocs.tdb, "human_participant",
                                  mock.AsyncMock(return_value=None)), \
                mock.patch.object(sdocs.ddb, "create", create_record):
            doc_id, choix = run(sdocs.deposit(None, None, AGENT, FIL, None, "Brief", "texte",
                                              False))
        self.assertEqual(doc_id, 7)
        self.assertEqual(choix["destinataire"], "agents")
        self.assertEqual(create_record.await_args.kwargs["destinataire"], "agents")

    def test_l_ouverture_ecrit_le_destinataire(self):
        create_record = mock.AsyncMock(return_value=(7, 900))
        with mock.patch.object(st, "_admit", mock.AsyncMock()), \
                mock.patch.object(st.sdocs.tdb, "human_participant",
                                  mock.AsyncMock(return_value=None)), \
                mock.patch.object(st.dbt, "create_document", create_record):
            _id, dest = run(st.open_up(None, None, AGENT, FIL, None, "Plan", False, "lire"))
            self.assertEqual((dest["destinataire"], create_record.await_args.kwargs["destinataire"]),
                             ("agents", "agents"))
            _id, dest = run(st.open_up(None, None, AGENT, FIL, None, "Choix", False))
            self.assertEqual(create_record.await_args.kwargs["destinataire"], "humain")  # trancher


class Vues(unittest.TestCase):

    def test_les_corps(self):
        self.assertIsNone(rd.DepositBody(title="t", content="c").audience)
        self.assertEqual(rd.DepositBody(title="t", content="c", audience="agents")
                         .audience, "agents")
        self.assertIsNone(rt.OpenBody(title="Plan").audience)
        self.assertEqual(rt.OpenBody(title="Plan", audience="human").audience,
                         "human")
        self.assertIsNone(rt.RecipientBody().audience)
        with self.assertRaises(ValidationError):
            rt.RecipientBody(note=True)

    def test_la_vue_d_un_document_markdown(self):
        d = {"id": 3, "thread_id": 88, "title": "Brief", "content": "x", "author_name": "nexus",
             "author_machine": "sentinel", "author_type": "claude-code", "author_repo": "agora",
             "created_session": None, "secret_like": None, "created_at": "t",
             "destinataire": "agents"}
        self.assertEqual(rd.document_view(d)["destinataire"], "agents")
        self.assertEqual(rd.document_summary(d)["destinataire"], "agents")

    def test_la_liste_dit_le_nom_de_l_humain(self):
        rows = [{"id": 3, "destinataire": "humain"}]
        with mock.patch.object(sdocs.ddb, "page", mock.AsyncMock(return_value=(rows, 1, False))), \
                mock.patch.object(sdocs.mdb, "count_viewings", mock.AsyncMock(return_value={})), \
                mock.patch.object(sdocs.tdb, "human_participant",
                                  mock.AsyncMock(return_value=HUMAIN)):
            lignes, _total, _more, _nxt = run(sdocs.page(None, 88, None, 50))
        self.assertEqual(lignes[0]["destinataire_humain"], "Clara")
        self.assertEqual(rd.document_summary({
            "id": 3, "thread_id": 88, "title": "t", "content": "x", "author_name": "n",
            "author_machine": "m", "author_type": "claude-code", "author_repo": "r",
            "created_session": None, "secret_like": None, "created_at": "t", **lignes[0]})
            ["destinataire_humain"], "Clara")

    def test_la_vue_d_un_assemblage(self):
        d = {"id": 12, "thread_id": 88, "title": "Plan", "owner_name": "nexus",
             "owner_machine": "sentinel", "owner_agent_type": "claude-code",
             "owner_repo": "agora", "created_session": None, "created_at": "t",
             "blocs_vivants": 0, "bloc_modifie_le": None, "nature": "lire", "choix": None,
             "destinataire": "agents"}
        with mock.patch.object(st, "identity_prefixed", return_value=None):
            self.assertEqual(st.document_rendered(d)["destinataire"], "agents")

    def test_la_vue_documents_de_l_humain(self):
        d = {"id": 12, "thread_id": 140, "thread_subject": "Etude", "title": "Plan",
             "nature": "lire", "destinataire": "agents", "created_at": "2026-10-01T00:00:00Z"}
        v = L.item_view(d, {})
        self.assertEqual(v["destinataire"], "agents")


if __name__ == "__main__":
    unittest.main()
