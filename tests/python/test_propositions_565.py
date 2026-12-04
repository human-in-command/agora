"""Part 4: proposals on someone else's block. Pure rules, service and routes; the database is
simulated.

  ~/projects/perso/agora/.venv/bin/python \\
      -m unittest discover -s tests/python -p test_propositions_565.py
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

from sentinel_agora.v2.db import decks as dbt  # noqa: E402
from sentinel_agora.v2.domain import proposals as P  # noqa: E402
from sentinel_agora.v2.routes import decks as rt  # noqa: E402
from sentinel_agora.v2.services import decks as st  # noqa: E402

PROPRIO = SimpleNamespace(handle="nexus@sentinel", agent_id=5, session_id=4, is_human=False,
                          signataire="nexus@sentinel")
AUTRE = SimpleNamespace(handle="autre@sentinel", agent_id=9, session_id=8, is_human=False,
                        signataire="autre@sentinel")
TIERS = SimpleNamespace(handle="tiers@sentinel", agent_id=11, session_id=10, is_human=False,
                        signataire="tiers@sentinel")
HUMAIN = SimpleNamespace(handle="clara", agent_id=1, session_id=None, is_human=True,
                         signataire="Clara")
FIL = SimpleNamespace(id=88, subject="Sujet", is_ferme=False, is_archived=False)
DOC = {"id": 7, "thread_id": 88, "owner_agent": 5, "nature": "trancher", "choix": None,
       "archive_le": None}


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


def _bloc(**k):
    b = {"id": 3, "document_id": 7, "thread_id": 88, "position": 2, "type": "texte",
         "contenu": "x", "piece_id": None, "legende": None, "version": 2, "statut": "a_voir",
         "created_by": 5, "created_session": 4, "created_at": "t", "owner_agent": 5,
         "updated_by": 5, "updated_session": 4, "updated_at": "t", "archived_at": None,
         "secret_like": None}
    b.update(k)
    return b


def _prop(**k):
    p = {"id": 12, "bloc_id": 3, "document_id": 7, "thread_id": 88, "geste": "modification",
         "contenu": "y", "legende": None, "motif": None, "version_base": 2, "etat": "ouverte",
         "par_agent": 9, "par_session": 8, "le": "t", "decide_par": None,
         "decide_session": None, "decide_le": None, "raison": None, "version_resultat": None,
         "secret_like": None, "bloc_version": 2, "bloc_type": "texte", "bloc_owner": 5}
    p.update(k)
    return p


class Regles(unittest.TestCase):

    def test_une_modification(self):
        self.assertEqual(P.validate_proposal("texte", "neuf", None, False),
                         {"geste": "modification", "contenu": "neuf", "legende": None})
        self.assertEqual(P.validate_proposal("piece", None, "", False),
                         {"geste": "modification", "contenu": None, "legende": None})
        self.assertEqual(P.validate_proposal("section", "## T\nd", None, False)["contenu"],
                         "## T\nd")
        for args in (("texte", None, None), ("texte", "x", "l"), ("piece", "x", None)):
            with self.subTest(args=args):
                self.assertEqual(code(refus(P.validate_proposal, *args, False)),
                                 (422, "champ_invalide"))

    def test_un_archivage_ne_porte_rien(self):
        self.assertEqual(P.validate_proposal("texte", None, None, True),
                         {"geste": "archivage", "contenu": None, "legende": None})
        e = refus(P.validate_proposal, "texte", "x", None, True)
        self.assertEqual(e.body["fields"][0]["name"], "archiver")

    def test_motif_et_raison(self):
        self.assertIsNone(P.clean_reason("  "))
        self.assertEqual(P.clean_reason("  parce que \n"), "parce que")
        e = refus(P.clean_reason, "x" * 501, "raison")
        self.assertEqual(e.body["fields"][0]["name"], "raison")

    def test_le_filtre_etat(self):
        self.assertIsNone(P.validate_state(None))
        self.assertEqual(P.validate_state("ouverte"), "ouverte")
        self.assertEqual(code(refus(P.validate_state, "fermee")), (422, "champ_invalide"))

    def test_qui_decide(self):
        self.assertTrue(P.can_decide(5, False, 5))
        self.assertTrue(P.can_decide(1, True, 5))
        self.assertFalse(P.can_decide(9, False, 5))
        self.assertFalse(P.can_decide(None, False, 5))

    def test_perimee(self):
        self.assertFalse(P.is_stale(_prop(), 2))
        self.assertTrue(P.is_stale(_prop(), 3))
        self.assertFalse(P.is_stale(_prop(etat="acceptee"), 3))

    def test_les_refus(self):
        self.assertEqual(code(P.refusal_own_block(_bloc())), (422, "c_est_ton_bloc"))
        self.assertIsNone(P.reject_si_close(_prop()))
        e = refus(P.reject_si_close, _prop(etat="refusee", decide_le="t"))
        self.assertEqual(code(e), (409, "proposition_close"))
        e = P.refusal_stale(_prop(), 3, {"id": 3})
        self.assertEqual(code(e), (409, "proposition_perimee"))
        self.assertEqual((e.body["bloc"], e.body["version_courante"]), ({"id": 3}, 3))
        self.assertEqual(code(P.refusal_not_decider(_prop())), (403, "pas_proprietaire"))
        self.assertEqual(code(P.refusal_not_author(_prop())), (403, "pas_auteur"))

    def test_le_diff(self):
        d = P.diff("a\nb\n", "a\nc", 3, 2, 12)
        self.assertIn("--- bloc #3 v2\n+++ proposition #12\n", d)
        self.assertIn("-b\n", d)
        self.assertIn("+c\n", d)
        self.assertEqual(P.diff("x", "x", 3, 2, 12), "")

    def test_les_lignes_d_ariane(self):
        l = P.line_proposal("autre", "modification", 3, 12, 88, "Sujet")
        self.assertIn("autre propose une modification de ton bloc #3", l)
        self.assertIn("— agora proposition lire 88 12", l)
        self.assertIn("l'archivage", P.line_proposal("autre", "archivage", 3, 12, 88, "S"))
        self.assertIn("a accepté ta proposition #12 sur le bloc #3",
                      P.line_decision("nexus", "acceptee", 3, 12, 88, "S"))
        self.assertIn("a refusé", P.line_decision("nexus", "refusee", 3, 12, 88, "S"))
        self.assertIn("Clara a corrigé ton bloc #3",
                      P.line_correction("Clara", "modification", 3, 88, "S"))
        long = P.line_proposal("autre", "modification", 3, 12, 88, "S" * 400)
        self.assertLessEqual(len(long), 200)


class Vues(unittest.TestCase):

    def test_la_proposition(self):
        v = st.proposal_view(_prop(bloc_version=3))
        self.assertTrue(v["perimee"])
        self.assertNotIn("diff", v)
        self.assertEqual((v["bloc"], v["version_base"], v["version_bloc"]), (3, 2, 3))

    def test_la_lecture_porte_le_diff(self):
        v = st.proposal_view(_prop(), {"contenu": "x", "legende": None})
        self.assertIn("-x\n+y\n", v["diff"])
        self.assertEqual(v["contenu"], "y")
        v = st.proposal_view(_prop(geste="archivage", contenu=None), {"contenu": "x"})
        self.assertIsNone(v["diff"])
        v = st.proposal_view(_prop(bloc_type="piece", contenu=None, legende="neuve"),
                               {"contenu": None, "legende": "vieille"})
        self.assertIn("+neuve", v["diff"])

    def test_bloc_et_version(self):
        self.assertEqual(st.block_view(_bloc())["propositions_ouvertes"], [])
        self.assertEqual(st.block_view(_bloc(), open_ones=[12])["propositions_ouvertes"], [12])
        v = {"version": 3, "geste": "modification", "contenu": "y", "piece_id": None,
             "legende": None, "position": 2, "archive": 0, "statut": "a_voir", "par_session": None,
             "le": "t", "proposition_id": 12}
        self.assertEqual(st.version_view(v)["proposition"], 12)


class Service(unittest.TestCase):

    def _jouer(self, patches, coro_fn):
        for p in patches:
            p.start()
        try:
            return run(coro_fn())
        finally:
            for p in reversed(patches):
                p.stop()

    def _commun(self, bloc=None, doc=DOC):
        return [mock.patch.object(st, "_admit", mock.AsyncMock()),
                mock.patch.object(st, "get_block", mock.AsyncMock(return_value=bloc or _bloc())),
                mock.patch.object(st, "get_document", mock.AsyncMock(return_value=doc)),
                mock.patch.object(st, "_remarks_of", mock.AsyncMock(return_value=[]))]

    def _proposer(self, qui, bloc_relu, version=2, archiver=False, contenu="neuf"):
        vus = {}

        async def propose(db, tid, bid, verifier, champs, motif, agent, session, motifs, now):
            verifier(bloc_relu)
            vus.update(champs=champs, agent=agent)
            return 12, None
        prevenir = mock.AsyncMock(return_value="nexus@sentinel")
        patches = self._commun(bloc_relu) + [
            mock.patch.object(st.dbt, "propose", propose),
            mock.patch.object(st.dbt, "proposal", mock.AsyncMock(return_value=_prop())),
            mock.patch.object(st, "_warn_author", prevenir)]
        out = self._jouer(patches, lambda: st.propose(
            None, SimpleNamespace(), qui, FIL, None, 3, version,
            None if archiver else contenu, None, archiver, "motif", False))
        return out, vus, prevenir

    def test_proposer_previent_l_auteur(self):
        with mock.patch.object(st, "_guard", return_value=[]):
            (vue, prevenu), vus, prevenir = self._proposer(AUTRE, _bloc())
        self.assertEqual((vue["id"], prevenu), (12, "nexus@sentinel"))
        self.assertEqual((vus["champs"]["geste"], vus["agent"]), ("modification", 9))
        ligne = prevenir.await_args.args[4]("autre")
        self.assertIn("propose une modification de ton bloc #3", ligne)

    def test_proposer_sur_son_bloc_422(self):
        with mock.patch.object(st, "_guard", return_value=[]):
            e = refus(lambda: self._proposer(PROPRIO, _bloc()))
        self.assertEqual(code(e), (422, "c_est_ton_bloc"))

    def test_proposer_sur_une_version_perimee_409(self):
        with mock.patch.object(st, "_guard", return_value=[]):
            e = refus(lambda: self._proposer(AUTRE, _bloc(version=3)))
        self.assertEqual(code(e), (409, "version_perimee"))

    def test_proposer_sur_un_bloc_archive_409(self):
        with mock.patch.object(st, "_guard", return_value=[]):
            e = refus(lambda: self._proposer(AUTRE, _bloc(archived_at="t"), archiver=True))
        self.assertEqual(code(e), (409, "bloc_archive"))

    def _decider(self, fn, qui, prop, bloc_relu, *args):
        vus = {}

        async def decider(db, tid, pid, verifier, etat, agent, session, now, raison=None,
                          a_reprendre=()):
            verifier(prop, bloc_relu)
            vus.update(etat=etat, agent=agent, raison=raison, a_reprendre=a_reprendre)
        prevenir = mock.AsyncMock(return_value="autre@sentinel")
        patches = self._commun(bloc_relu) + [
            mock.patch.object(st, "get_proposal", mock.AsyncMock(return_value=prop)),
            mock.patch.object(st.dbt, "decide", decider),
            mock.patch.object(st, "_warn", prevenir),
            mock.patch.object(st, "read_proposal", mock.AsyncMock(return_value={"id": 12})),
            mock.patch.object(st, "read_block", mock.AsyncMock(return_value={"id": 3}))]
        out = self._jouer(patches, lambda: fn(None, qui, FIL, None, 12, *args))
        return out, vus, prevenir

    def test_accepter_par_le_proprietaire(self):
        out, vus, prevenir = self._decider(st.accept, PROPRIO, _prop(), _bloc())
        self.assertEqual(out, {"proposition": {"id": 12}, "bloc": {"id": 3},
                               "reveille": "autre@sentinel"})
        self.assertEqual((vus["etat"], vus["agent"]), ("acceptee", 5))
        self.assertIn("a_refaire", vus["a_reprendre"])
        self.assertEqual(prevenir.await_args.args[3:5], (9, 8))
        self.assertIn("a accepté ta proposition #12", prevenir.await_args.args[7]("nexus"))

    def test_l_humain_accepte_tout_bloc(self):
        with mock.patch.object(st, "_open"):
            _out, vus, _p = self._decider(st.accept, HUMAIN, _prop(), _bloc())
        self.assertEqual(vus["agent"], 1)

    def test_accepter_le_bloc_d_un_autre_403(self):
        e = refus(lambda: self._decider(st.accept, TIERS, _prop(), _bloc()))
        self.assertEqual(code(e), (403, "pas_proprietaire"))

    def test_accepter_une_perimee_409_avec_le_bloc(self):
        e = refus(lambda: self._decider(st.accept, PROPRIO, _prop(), _bloc(version=3)))
        self.assertEqual(code(e), (409, "proposition_perimee"))
        self.assertEqual(e.body["bloc"]["version"], 3)

    def test_accepter_une_close_409(self):
        e = refus(lambda: self._decider(st.accept, PROPRIO,
                                        _prop(etat="retiree", decide_le="t"), _bloc()))
        self.assertEqual(code(e), (409, "proposition_close"))

    def test_accepter_sur_un_document_archive_409(self):
        patches_doc = dict(DOC, archive_le="t", archive_par="x")

        def jouer():
            async def decider(*a, **k):
                raise AssertionError("ne doit pas ecrire")
            patches = self._commun(_bloc(), patches_doc) + [
                mock.patch.object(st, "get_proposal", mock.AsyncMock(return_value=_prop())),
                mock.patch.object(st.dbt, "decide", decider)]
            return self._jouer(patches, lambda: st.accept(None, PROPRIO, FIL, None, 12))
        self.assertEqual(code(refus(jouer)), (409, "document_archive"))

    def test_refuser_une_perimee_passe(self):
        out, vus, prevenir = self._decider(st.reject, PROPRIO, _prop(), _bloc(version=3),
                                           "  trop long ")
        self.assertEqual((vus["etat"], vus["raison"]), ("refusee", "trop long"))
        self.assertEqual(out["reveille"], "autre@sentinel")
        self.assertIn("a refusé", prevenir.await_args.args[7]("nexus"))

    def test_retirer_par_son_auteur_seul(self):
        out, vus, prevenir = self._decider(st.remove, AUTRE, _prop(), _bloc())
        self.assertEqual((vus["etat"], out), ("retiree", {"proposition": {"id": 12}}))
        prevenir.assert_not_awaited()
        e = refus(lambda: self._decider(st.remove, PROPRIO, _prop(), _bloc()))
        self.assertEqual(code(e), (403, "pas_auteur"))

    def test_la_correction_de_l_humain(self):
        vus = {}

        async def correct(db, tid, bid, verifier, champs, motif, agent, motifs, now, a_reprendre):
            verifier(_bloc())
            vus.update(champs=champs, agent=agent)
            return 12
        prevenir = mock.AsyncMock(return_value="nexus@sentinel")
        patches = self._commun() + [
            mock.patch.object(st, "_open"), mock.patch.object(st, "_guard", return_value=[]),
            mock.patch.object(st.dbt, "correct", correct),
            mock.patch.object(st.dbt, "proposal", mock.AsyncMock(return_value=_prop(
                etat="acceptee", par_agent=1, par_session=None))),
            mock.patch.object(st, "read_block", mock.AsyncMock(return_value={"id": 3})),
            mock.patch.object(st, "_warn_author", prevenir)]
        out = self._jouer(patches, lambda: st.correct(
            None, SimpleNamespace(), HUMAIN, FIL, 3, 2, "corrige", None, False, None, False))
        self.assertEqual((out["proposition"]["etat"], out["reveille"]),
                         ("acceptee", "nexus@sentinel"))
        self.assertEqual((vus["champs"]["contenu"], vus["agent"]), ("corrige", 1))
        self.assertIn("Clara a corrigé ton bloc #3", prevenir.await_args.args[4]("Clara"))

    def test_la_liste_refuse_un_etat_inconnu(self):
        e = refus(lambda: st.page_proposals(None, 88, 7, "fermee", None, 20))
        self.assertEqual(code(e), (422, "champ_invalide"))


class Base(unittest.TestCase):

    def test_la_version_porte_la_proposition(self):
        self.assertIn("proposal_id", dbt._INSERT_VERSION_PROPOSAL)
        self.assertIn("decided_session", dbt._PROPOSAL_FROM)


class Routes(unittest.TestCase):

    def test_les_routes(self):
        chemins = {(r.path, tuple(sorted(r.methods))) for r in rt.router.routes}
        for chemin, methode in (
                ("/api/v3/threads/{thread_id}/blocks/{block_id}/proposals", "POST"),
                ("/api/v3/threads/{thread_id}/proposals/{proposal_id}", "GET"),
                ("/api/v3/threads/{thread_id}/proposals/{proposal_id}/accept", "POST"),
                ("/api/v3/threads/{thread_id}/proposals/{proposal_id}/reject", "POST"),
                ("/api/v3/threads/{thread_id}/proposals/{proposal_id}/withdraw", "POST"),
                ("/api/v3/ui/threads/{thread_id}/blocks/{block_id}/proposals", "POST"),
                ("/api/v3/ui/threads/{thread_id}/proposals/{proposal_id}/accept", "POST"),
                ("/api/v3/ui/threads/{thread_id}/proposals/{proposal_id}/reject", "POST")):
            with self.subTest(chemin=chemin):
                self.assertIn((chemin, (methode,)), chemins)

    def test_les_corps(self):
        b = rt.ProposeBody(version=2, archive=True)
        self.assertEqual((b.content, b.archive, b.reason), (None, True, None))
        for corps in ({}, {"version": 0}, {"version": 2, "status": "kept"}):
            with self.subTest(corps=corps), self.assertRaises(ValidationError):
                rt.ProposeBody(**corps)
        with self.assertRaises(ValidationError):
            rt.RejectBody(motif="x")
        with self.assertRaises(ValidationError):
            rt.EmptyBody(x=1)


if __name__ == "__main__":
    unittest.main()
