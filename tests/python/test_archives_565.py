"""No more deletion at all. A message is hidden, a document or an attachment is archived; the
real deletion only serves a published secret, by the human alone and with a reason. Rules,
service and routes; the database is simulated.

  ~/projects/perso/agora/.venv/bin/python \\
      -m unittest discover -s tests/python -p test_archives_565.py
"""

import asyncio
import inspect
import json
import sys
import unittest
from pathlib import Path
from types import SimpleNamespace
from unittest import mock

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from pydantic import ValidationError  # noqa: E402

from sentinel_agora.v2.db import display as dba  # noqa: E402
from sentinel_agora.v2.db import attachments as pdb  # noqa: E402
from sentinel_agora.v2.db import schema  # noqa: E402
from sentinel_agora.v2.db import decks as dbt  # noqa: E402
from sentinel_agora.v2.db import welcome  # noqa: E402
from sentinel_agora.v2.db.delivery import inbox  # noqa: E402
from sentinel_agora.v2.db.messages import messages as mdb_messages  # noqa: E402
from sentinel_agora.v2.domain import attachments as P  # noqa: E402
from sentinel_agora.v2.domain.message import Message  # noqa: E402
from sentinel_agora.v2.routes import documents as rdocs  # noqa: E402
from sentinel_agora.v2.routes import messages as rmsg  # noqa: E402
from sentinel_agora.v2.routes import attachments as rpieces  # noqa: E402
from sentinel_agora.v2.services import deposits as sdepots  # noqa: E402
from sentinel_agora.v2.services import documents as sdocs  # noqa: E402
from sentinel_agora.v2.services import messages as smsg  # noqa: E402
from sentinel_agora.v2.services import attachments as spieces  # noqa: E402

AGENT = SimpleNamespace(handle="nexus@sentinel", agent_id=5, session_id=4, is_human=False,
                        is_agent=True, signataire="nexus@sentinel")
HUMAIN = SimpleNamespace(handle="clara", agent_id=1, session_id=None, is_human=True,
                         is_agent=False, signataire="Clara")
FIL = SimpleNamespace(id=88, subject="Sujet", is_ferme=False, is_archived=False)
CONFIG = SimpleNamespace(pieces=SimpleNamespace(dossier="/nulle/part"))


def run(coro):
    return asyncio.run(coro)


def refus(coro_ou_fn, *a):
    try:
        r = coro_ou_fn(*a) if callable(coro_ou_fn) else coro_ou_fn
        if inspect.iscoroutine(r):
            run(r)
    except Exception as e:
        if hasattr(e, "status"):
            return e.status, e.body["error"]
        raise
    raise AssertionError("aucun refus")


def _ligne(**k):
    m = {"id": 7741, "thread_id": 88, "kind": "message", "content": "le texte",
         "summary": "resume", "reply_to": None, "reply_to_defaulted": 0,
         "created_at": "2026-10-10T10:00:00Z", "deleted_at": None, "deleted_by": None,
         "deleted_reason": None, "evidence": json.dumps([{"k": "v"}]), "secret_like": None,
         "options": None, "recommandee": None, "archive_le": None, "archive_par": None}
    m.update(k)
    return m


def _piece(**k):
    p = {"id": 13, "thread_id": 88, "message_id": 41, "nom": "rapport.docx",
         "type": "application/zip", "taille": 10, "created_by": 5, "archive_le": None,
         "archive_par": None, "message_deleted_at": None, "created_at": "t"}
    p.update(k)
    return p


class Schema(unittest.TestCase):

    def test_v65_porte_les_colonnes_d_archive(self):
        self.assertEqual(dbt.SQL_V65_ARCHIVES, (
            "ALTER TABLE pieces ADD COLUMN archive_le TEXT",
            "ALTER TABLE pieces ADD COLUMN archive_par TEXT",
            "ALTER TABLE messages ADD COLUMN archive_le TEXT",
            "ALTER TABLE messages ADD COLUMN archive_par TEXT"))
        # The ALTERs of v66 and v67 follow (v68 then v69 followed: a fresh database ends with other
        # blocks, we no longer look at the end).
        self.assertIn("".join(s + ";\n" for s in (*dbt.SQL_V65_ARCHIVES, *dbt.SQL_V66,
                                                 *dba.SQL_V67, *dbt.SQL_V67)),
                      schema.full_sql())

    def test_la_migration_les_ajoute_et_les_verifie(self):
        src = inspect.getsource(schema._migrate_64_65)
        self.assertIn("SQL_V65_ARCHIVES", src)
        for table in ("pieces", "messages"):
            for col in ("archive_le", "archive_par"):
                self.assertIn(f'("{table}", "{col}")', src)


class Message_(unittest.TestCase):

    def test_un_message_vivant(self):
        v = Message.depuis_row(_ligne()).vue()
        self.assertFalse(v["masque"])
        self.assertIsNone(v["masque_le"])
        self.assertEqual(v["content"], "le texte")

    def test_masque_cache_le_contenu_par_defaut(self):
        m = Message.depuis_row(_ligne(archive_le="t", archive_par="nexus@sentinel"))
        v = m.vue()
        self.assertTrue(v["masque"])
        self.assertEqual((v["masque_le"], v["masque_par"]), ("t", "nexus@sentinel"))
        self.assertEqual((v["content"], v["summary"], v["evidence"]), ("", None, []))
        self.assertFalse(v["deleted"])

    def test_masques_rend_le_contenu(self):
        v = Message.depuis_row(_ligne(archive_le="t", archive_par="x")).vue(masques=True)
        self.assertEqual((v["content"], v["summary"]), ("le texte", "resume"))
        self.assertTrue(v["masque"])

    def test_la_piece_dit_si_elle_est_archivee(self):
        v = Message.depuis_row(_ligne(piece_id=13, piece_nom="a.png",
                                      piece_archive_le="t")).vue()
        self.assertTrue(v["piece"]["archive"])
        v = Message.depuis_row(_ligne(piece_id=13, piece_nom="a.png")).vue()
        self.assertFalse(v["piece"]["archive"])


class Lectures(unittest.TestCase):
    """A hidden message is neither delivered nor counted as unreceived: it does not block writing.
    An archived attachment leaves the thread's list.
    """

    def test_ni_livre_ni_non_recu(self):
        self.assertIn("m.archived_at IS NULL", "".join(inbox._MSG_VISIBLE))
        self.assertIn("m.archived_at IS NULL", mdb_messages._UNRECEIVED)
        self.assertEqual(inspect.getsource(welcome.unreceived_count).count(
            "m.archived_at IS NULL"), 2)

    def test_la_liste_des_pieces_cache_les_archivees(self):
        src = inspect.getsource(pdb.page)
        self.assertIn('"" if archives else " AND p.archived_at IS NULL"', src)

    def test_le_resume_d_une_piece(self):
        r = P.summary(_piece(archive_le="t", archive_par="Clara"))
        self.assertEqual((r["archive_le"], r["archive_par"]), ("t", "Clara"))


class Masquer(unittest.TestCase):

    def _masquer(self, before_value, apres, done_value=True, hide=True):
        poser = mock.AsyncMock(return_value=done_value)
        with mock.patch.object(smsg, "_caller_message",
                               mock.AsyncMock(return_value=Message.depuis_row(before_value))), \
                mock.patch.object(smsg.mdb, "set_hidden", poser), \
                mock.patch.object(smsg.mdb, "get",
                                  mock.AsyncMock(return_value=Message.depuis_row(apres))):
            out = run(smsg.hide(object(), FIL, None, False, 7741, 88, "nexus@sentinel", "t",
                                   hide=hide))
        return out, poser

    def test_masquer(self):
        out, poser = self._masquer(_ligne(), _ligne(archive_le="t", archive_par="nexus@sentinel"))
        poser.assert_awaited_once_with(mock.ANY, 7741, "t", "nexus@sentinel")
        self.assertTrue(out["masque"])
        self.assertEqual(out["content"], "le texte")
        self.assertFalse(out["deja"])

    def test_demasquer(self):
        out, poser = self._masquer(_ligne(archive_le="t", archive_par="x"), _ligne(),
                                   hide=False)
        poser.assert_awaited_once_with(mock.ANY, 7741, None, None)
        self.assertFalse(out["masque"])

    def test_deja_masque_ne_reecrit_rien(self):
        out, poser = self._masquer(_ligne(archive_le="t", archive_par="x"),
                                   _ligne(archive_le="t", archive_par="x"))
        poser.assert_not_awaited()
        self.assertTrue(out["deja"])

    def test_un_message_efface_ne_se_masque_pas(self):
        efface = _ligne(deleted_at="t", deleted_by="Clara", deleted_reason="secret",
                        content="")
        out, poser = self._masquer(efface, efface)
        poser.assert_not_awaited()
        self.assertTrue(out["deja"])

    def test_les_droits_sont_ceux_de_l_auteur(self):
        src = inspect.getsource(smsg._caller_message)
        self.assertIn("decide_deletion", src)
        self.assertIn("decide_erasure", src)


class Effacer(unittest.TestCase):

    def test_la_raison_est_obligatoire(self):
        for raison in ("", "   ", None):
            self.assertEqual(refus(sdepots.erase_reason, raison), (422, "motif_requis"))
        self.assertEqual(refus(sdepots.erase_reason, "x" * 501), (422, "champ_invalide"))
        self.assertEqual(sdepots.erase_reason("  secret publié "), "secret publié")

    def test_un_message_sans_raison(self):
        self.assertEqual(refus(smsg.erase_record(object(), HUMAIN, FIL, 7741, " ", "t")),
                         (422, "motif_requis"))

    def test_une_ligne_systeme_ne_s_efface_pas(self):
        with mock.patch.object(smsg, "_obtain",
                               mock.AsyncMock(return_value=SimpleNamespace(author_agent=None))):
            self.assertEqual(refus(smsg.erase_record(object(), HUMAIN, FIL, 7741, "secret", "t")),
                             (409, "ligne_systeme"))

    def test_l_effacement_d_un_message(self):
        efface = Message.depuis_row(_ligne(deleted_at="t", deleted_by="Clara",
                                           deleted_reason="secret", content=""))
        delete = mock.AsyncMock(return_value=True)
        clair = mock.AsyncMock()
        with mock.patch.object(smsg, "_obtain",
                               mock.AsyncMock(return_value=SimpleNamespace(author_agent=9))), \
                mock.patch.object(smsg.mdb, "delete", delete), \
                mock.patch.object(smsg.mdb, "get", mock.AsyncMock(return_value=efface)), \
                mock.patch.object(smsg.ssecrets, "erase_from_message", clair):
            out = run(smsg.erase_record(object(), HUMAIN, FIL, 7741, " secret ", "t"))
        delete.assert_awaited_once_with(mock.ANY, 7741, "Clara", "secret", "t")
        clair.assert_awaited_once()
        self.assertTrue(out["deleted"])
        self.assertFalse(out["already_deleted"])

    def test_un_document_sans_raison(self):
        self.assertEqual(refus(sdocs.remove_item(object(), HUMAIN, FIL, 41, "")),
                         (422, "motif_requis"))

    def test_une_piece_de_document_s_efface(self):
        remove_item = mock.AsyncMock(return_value=True)
        with mock.patch.object(spieces.pdb, "get",
                               mock.AsyncMock(return_value=_piece(message_id=None))), \
                mock.patch.object(spieces.pdb, "remove_item", remove_item):
            out = run(spieces.erase(object(), CONFIG, HUMAIN, FIL, 13, "jeton"))
        self.assertEqual(remove_item.await_args.args[4], "attachment deleted : jeton")
        self.assertEqual(out, {"id": 13, "thread_id": 88, "nom": "rapport.docx",
                               "deleted": True, "fichier_retire": True})

    def test_une_piece_sans_raison(self):
        self.assertEqual(refus(spieces.erase(object(), CONFIG, HUMAIN, FIL, 13, "")),
                         (422, "motif_requis"))


class ArchiverPiece(unittest.TestCase):

    def _archiver(self, piece, qui, archiver=True, done_value=True, apres=None):
        poser = mock.AsyncMock(return_value=done_value)
        get = mock.AsyncMock(side_effect=[piece, apres or piece])
        with mock.patch.object(spieces.pdb, "get", get), \
                mock.patch.object(spieces.pdb, "set_archive", poser), \
                mock.patch.object(spieces.clock, "now", return_value="t"):
            out = run(spieces.archiver(object(), qui, FIL, 13, archiver))
        return out, poser

    def test_l_agent_archive_la_sienne(self):
        out, poser = self._archiver(_piece(), AGENT,
                                    apres=_piece(archive_le="t", archive_par="nexus@sentinel"))
        poser.assert_awaited_once_with(mock.ANY, 13, "t", "nexus@sentinel")
        self.assertEqual(out, {"id": 13, "thread_id": 88, "nom": "rapport.docx",
                               "archive_le": "t", "archive_par": "nexus@sentinel",
                               "deja": False})

    def test_restaurer(self):
        out, poser = self._archiver(_piece(archive_le="t", archive_par="x"), AGENT,
                                    archiver=False, apres=_piece())
        poser.assert_awaited_once_with(mock.ANY, 13, None, None)
        self.assertIsNone(out["archive_le"])

    def test_deja(self):
        out, _ = self._archiver(_piece(archive_le="t", archive_par="x"), AGENT, done_value=False)
        self.assertTrue(out["deja"])

    def test_pas_celle_d_un_autre_agent(self):
        with mock.patch.object(spieces.pdb, "get",
                               mock.AsyncMock(return_value=_piece(created_by=9))):
            self.assertEqual(refus(spieces.archiver(object(), AGENT, FIL, 13)),
                             (403, "pas_deposant"))

    def test_l_humain_archive_toute_piece(self):
        _, poser = self._archiver(_piece(created_by=9), HUMAIN)
        poser.assert_awaited_once_with(mock.ANY, 13, "t", "Clara")

    def test_une_piece_de_document_vit_dans_son_bloc(self):
        with mock.patch.object(spieces.pdb, "get",
                               mock.AsyncMock(return_value=_piece(message_id=None))):
            self.assertEqual(refus(spieces.archiver(object(), HUMAIN, FIL, 13)),
                             (409, "piece_de_document"))

    def test_d_un_autre_fil(self):
        with mock.patch.object(spieces.pdb, "get",
                               mock.AsyncMock(return_value=_piece(thread_id=3))):
            self.assertEqual(refus(spieces.archiver(object(), HUMAIN, FIL, 13)),
                             (404, "inconnu"))


def _routes(module):
    return {(m, r.path): r for r in module.router.routes for m in getattr(r, "methods", ())}


class Routes(unittest.TestCase):

    def test_les_delete_archivent_ou_masquent(self):
        self.assertIn("sdocs.archiver", inspect.getsource(rdocs.ui_delete_document))
        self.assertIn("_human_archive", inspect.getsource(rpieces.ui_delete_attachment))
        self.assertIn("_hide", inspect.getsource(rmsg.delete_message))
        for module in (rdocs, rpieces, rmsg):
            src = inspect.getsource(module)
            for ancien in ("sdocs.supprimer(db, qui, t, document_id)",
                           "spieces.supprimer(", "smsg.supprimer("):
                self.assertNotIn(ancien, src)

    def test_les_restaurations(self):
        vues = {**_routes(rdocs), **_routes(rpieces), **_routes(rmsg)}
        for chemin in ("/api/v3/threads/{thread_id}/attachments/{attachment_id}/archive",
                       "/api/v3/threads/{thread_id}/attachments/{attachment_id}/restore",
                       "/api/v3/ui/threads/{thread_id}/attachments/{attachment_id}/archive",
                       "/api/v3/ui/threads/{thread_id}/attachments/{attachment_id}/restore",
                       "/api/v3/threads/{thread_id}/messages/{message_id}/hide",
                       "/api/v3/threads/{thread_id}/messages/{message_id}/unhide"):
            self.assertIn(("POST", chemin), vues)

    def test_la_vraie_suppression_est_a_l_interface_seule(self):
        vues = {**_routes(rdocs), **_routes(rpieces), **_routes(rmsg)}
        erase_record = sorted(p for _, p in vues if p.endswith(("/effacer", "/erase")))
        self.assertEqual(erase_record, sorted([
            "/api/v3/ui/threads/{thread_id}/documents/{document_id}/erase",
            "/api/v3/ui/threads/{thread_id}/messages/{message_id}/erase",
            "/api/v3/ui/threads/{thread_id}/attachments/{attachment_id}/erase"]))
        for fn in (rdocs.ui_erase_document, rpieces.ui_erase_attachment,
                   rmsg.ui_erase_message):
            src = inspect.getsource(fn)
            self.assertIn("require_operator", src)
            self.assertIn("deleting_human", src)

    def test_la_raison_est_dans_le_corps(self):
        for body, name in ((rdocs.EraseBody, "reason"), (rpieces.EraseBody, "reason"),
                           (rmsg.MessageEraseBody, "reason")):
            self.assertEqual(getattr(body(**{name: "secret"}), name), "secret")
            with self.assertRaises(ValidationError):
                body()
            with self.assertRaises(ValidationError):
                body(**{name: "x", "autre": 1})

    def test_les_listes_rendent_les_archives_sur_demande(self):
        q = {p.alias for p in _routes(rpieces)[("GET", "/api/v3/threads/{thread_id}/attachments")]
             .dependant.query_params}
        self.assertIn("archived", q)
        q = {p.alias for p in _routes(rmsg)[("GET", "/api/v3/threads/{thread_id}/messages")]
             .dependant.query_params}
        self.assertIn("hidden", q)


class Connecteur(unittest.TestCase):

    def setUp(self):
        chemin = Path(__file__).resolve().parents[2] / "connector" / "grammaire.json"
        self.cmds = {c["nom"]: c for c in json.loads(chemin.read_text())["commandes"]}

    def test_les_noms_disent_le_geste(self):
        for nom in ("fichier", "masquer", "demasquer"):
            self.assertFalse(self.cmds[nom]["cachee"], nom)
            self.assertTrue(self.cmds[nom]["ecrit"], nom)
        # Legacy archive commands stay as hidden aliases behind `agora file`.
        for nom in ("archiver-depot", "restaurer-depot"):
            self.assertTrue(self.cmds[nom]["cachee"], nom)
            self.assertTrue(self.cmds[nom]["ecrit"], nom)

    def test_les_anciens_noms_restent_en_alias(self):
        for nom in ("supprimer-depot", "supprimer"):
            self.assertTrue(self.cmds[nom]["cachee"], nom)
            self.assertNotIn("pour de bon", self.cmds[nom]["resume"] + self.cmds[nom]["exemple"])
        raison = [o for o in self.cmds["supprimer"]["opts"] if o["nom"] == "raison"][0]
        self.assertFalse(raison["requis"])

    def test_aucune_commande_n_efface(self):
        for c in self.cmds.values():
            self.assertNotIn("effacé pour de bon", c["resume"], c["nom"])


if __name__ == "__main__":
    unittest.main()
