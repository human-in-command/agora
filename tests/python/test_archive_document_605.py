"""Archive and restore a whole document (Markdown or working). Nothing is erased. Pure rules:
archivable, restorable, write refused on an archived working document, idempotence
(archiving an archived one, restoring a living one: nothing, no line). The system line wakes
nobody up. Neither database nor server.

  ~/projects/perso/agora/.venv/bin/python \\
      -m unittest discover -s tests/python -p test_archive_document_605.py
"""

import inspect
import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.domain import document_archive as A  # noqa: E402
from sentinel_agora.v2.domain import events as ev  # noqa: E402
from sentinel_agora.v2.domain.refus import RefusDomaine  # noqa: E402


def refus(fn, *a, **k) -> RefusDomaine:
    try:
        fn(*a, **k)
    except RefusDomaine as e:
        return e
    raise AssertionError("aucun refus")


DOC = {"id": 12, "thread_id": 88, "title": "Compte rendu", "archive_le": None,
       "archive_par": None}


class Regles(unittest.TestCase):

    def test_archivable_et_restaurable(self):
        self.assertTrue(A.archivable_flag(None))
        self.assertFalse(A.archivable_flag("2026-10-09T22:00:00Z"))
        self.assertFalse(A.restorable(None))
        self.assertTrue(A.restorable("2026-10-09T22:00:00Z"))

    def test_idempotence(self):
        self.assertEqual(A.issue("archiver", None), "ecrire")
        self.assertEqual(A.issue("archiver", "2026-10-09T22:00:00Z"), "rien")
        self.assertEqual(A.issue("restaurer", "2026-10-09T22:00:00Z"), "ecrire")
        self.assertEqual(A.issue("restaurer", None), "rien")

    def test_ecriture_refusee_sur_un_archive(self):
        vivant = dict(DOC)
        A.reject_write(vivant)
        e = refus(A.reject_write, dict(DOC, archive_le="2026-10-09T22:00:00Z",
                                           archive_par="Clara"))
        self.assertEqual((e.status, e.body["error"]), (409, "document_archive"))
        self.assertEqual(e.body["id"], 12)


class Ligne(unittest.TestCase):

    def test_textes(self):
        arch = A.payload(by="agent", who="nexus@sentinel", title_text="Compte rendu",
                         document_id=12, operation="archiver")
        rest = A.payload(by="humain", who="Clara", title_text="Plan", document_id=7,
                         operation="restaurer", decks=True)
        self.assertEqual(ev.texte("document", arch),
                         'nexus@sentinel archived "Compte rendu"')
        self.assertEqual(ev.texte("document", rest),
                         'Clara restored "Plan"')
        self.assertEqual(arch["archive_doc"], "archiver")
        self.assertNotIn("travail", arch)
        self.assertTrue(rest["travail"])

    def test_les_autres_lignes_de_document_inchangees(self):
        self.assertEqual(ev.texte("document", {"par": "agent", "qui": "x", "titre": "R"}),
                         'Document "R" deposited by x')
        self.assertEqual(
            ev.texte("document", {"par": "agent", "qui": "x", "titre": "P", "travail": True,
                                  "document": 3}),
            'Deck "P" opened by x')
        self.assertEqual(
            ev.texte("document", {"par": "agent", "qui": "x", "titre": "R", "supprime": True}),
            'Document "R" deleted by x')

    def test_ne_reveille_personne(self):
        data = A.payload(by="agent", who="x", title_text="R", document_id=1, operation="archiver")
        self.assertTrue(ev.sans_livraison("document", data))
        self.assertTrue(ev.sans_livraison(
            "document", A.payload(by="humain", who="Clara", title_text="P", document_id=2,
                                  operation="restaurer", decks=True)))
        self.assertFalse(ev.sans_livraison("document", {"par": "agent", "qui": "x", "titre": "R"}))
        self.assertIn(("document", "archive_doc"), ev.LIGNES_SANS_LIVRAISON)
        from sentinel_agora.v2.db.delivery import inbox
        self.assertIn("json_extract(m.event_data, '$.archive_doc') IS NOT NULL",
                      inbox._NO_DELIVERY)


class Schema(unittest.TestCase):

    def test_version_60_additive(self):
        from sentinel_agora.v2.db import documents as ddb
        from sentinel_agora.v2.db import schema
        from sentinel_agora.v2.db import decks as dt
        self.assertGreaterEqual(schema.VERSION, 60)  # v61 follows
        alters = (*ddb.SQL_V60, *dt.SQL_V60)
        self.assertEqual(alters, (
            "ALTER TABLE documents ADD COLUMN archive_le TEXT",
            "ALTER TABLE documents ADD COLUMN archive_par TEXT",
            "ALTER TABLE documents_travail ADD COLUMN archive_le TEXT",
            "ALTER TABLE documents_travail ADD COLUMN archive_par TEXT",
        ))
        bloc = "".join(s + ";\n" for s in alters)
        self.assertIn(bloc, schema.full_sql())
        # The former shape does not carry these columns: the migration adds them.
        self.assertNotIn("archive_le", schema.full_sql_v56())
        src = inspect.getsource(schema._migrate_59_60)
        self.assertIn("user_version = 60", src)
        self.assertIn("SQL_V60", src)
        self.assertIn("_migrate_59_60(con)", inspect.getsource(schema.ensure))


class Routes(unittest.TestCase):

    def test_portes_agent_et_interface(self):
        from sentinel_agora.v2.routes import documents as rd
        from sentinel_agora.v2.routes import decks as rt
        vues = ({(m, r.path) for r in rd.router.routes for m in r.methods}
                | {(m, r.path) for r in rt.router.routes for m in r.methods})
        attendu = {
            ("POST", "/api/v3/threads/{thread_id}/documents/{document_id}/archive"),
            ("POST", "/api/v3/threads/{thread_id}/documents/{document_id}/restore"),
            ("POST", "/api/v3/ui/threads/{thread_id}/documents/{document_id}/archive"),
            ("POST", "/api/v3/ui/threads/{thread_id}/documents/{document_id}/restore"),
            ("POST", "/api/v3/threads/{thread_id}/decks/{document_id}/archive"),
            ("POST", "/api/v3/threads/{thread_id}/decks/{document_id}/restore"),
            ("POST", "/api/v3/ui/threads/{thread_id}/decks/{document_id}/archive"),
            ("POST", "/api/v3/ui/threads/{thread_id}/decks/{document_id}/restore"),
        }
        self.assertLessEqual(attendu, vues)


if __name__ == "__main__":
    unittest.main()
