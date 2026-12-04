"""An attachment, a document or a review deck sent into a thread shows as one line (`ligne`) or
full size (`grand`), frozen on its message at sending time. At sending: the explicit choice,
otherwise the sender's default, otherwise `ligne`. Pure rules, views, schema, bodies and
grammar: neither database nor server (the migration is proven on a copy of the database).

  ~/projects/perso/agora/.venv/bin/python \\
      -m unittest discover -s tests/python -p test_affichage_636.py
"""

import inspect
import json
import re
import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.db import display as dba  # noqa: E402
from sentinel_agora.v2.db import schema  # noqa: E402
from sentinel_agora.v2.db import decks as dbt  # noqa: E402
from sentinel_agora.v2.domain import display as A  # noqa: E402
from sentinel_agora.v2.domain.message import Message  # noqa: E402
from sentinel_agora.v2.errors import AgoraError  # noqa: E402
from sentinel_agora.v2.routes import display as ra  # noqa: E402
from sentinel_agora.v2.routes import documents as rd  # noqa: E402
from sentinel_agora.v2.routes import decks as rt  # noqa: E402

GRAMMAIRE = Path(__file__).resolve().parents[2] / "connector" / "grammaire.json"


class Resolution(unittest.TestCase):

    def test_le_choix_explicite_passe_d_abord(self):
        self.assertEqual(A.resolve_one("grand", "ligne"), "grand")
        self.assertEqual(A.resolve_one("ligne", "grand"), "ligne")

    def test_puis_le_defaut_de_l_envoyeur(self):
        self.assertEqual(A.resolve_one(None, "grand"), "grand")
        self.assertEqual(A.resolve_one(None, "ligne"), "ligne")

    def test_puis_ligne(self):
        self.assertEqual(A.resolve_one(None, None), "ligne")

    def test_un_defaut_inconnu_vaut_ligne(self):
        self.assertEqual(A.resolve_one(None, "vignette"), "ligne")


class Validation(unittest.TestCase):

    def test_absent(self):
        self.assertIsNone(A.validate(None))

    def test_les_deux_valeurs(self):
        for v in A.DISPLAYS:
            self.assertEqual(A.validate(v), v)

    def test_refus(self):
        for v in ("Grand", "large", "", 1, True):
            with self.assertRaises(AgoraError) as ctx:
                A.validate(v)
            self.assertEqual(ctx.exception.status, 422)
            self.assertEqual(ctx.exception.body["error"], "champ_invalide")
            self.assertEqual(ctx.exception.body["fields"][0]["name"], "affichage")

    def test_defaut_exige_une_valeur(self):
        with self.assertRaises(AgoraError):
            A.validate_default(None)
        self.assertEqual(A.validate_default("grand"), "grand")


def _ligne(**k) -> dict:
    row = {"id": 5, "thread_id": 88, "kind": "message", "content": "c", "summary": None,
           "reply_to": None, "reply_to_defaulted": 0, "created_at": "t", "deleted_at": None,
           "deleted_by": None, "deleted_reason": None, "evidence": None, "secret_like": None,
           "options": None, "recommandee": None, "event": None, "event_data": None,
           "regard_doc": None, "piece_id": None, "secret_id": None, "affichage": None}
    row.update(k)
    return row


class Vue(unittest.TestCase):

    def test_message_ordinaire_sans_affichage(self):
        self.assertNotIn("affichage", Message.depuis_row(_ligne()).vue())

    def test_porteur_d_une_piece(self):
        v = Message.depuis_row(_ligne(piece_id=13, piece_nom="a.png", affichage="grand")).vue()
        self.assertEqual(v["affichage"], "grand")

    def test_ancien_porteur_null(self):
        v = Message.depuis_row(_ligne(piece_id=13, piece_nom="a.png")).vue()
        self.assertIn("affichage", v)
        self.assertIsNone(v["affichage"])

    def test_ligne_d_un_document_ou_d_un_assemblage(self):
        v = Message.depuis_row(_ligne(kind="systeme", event="document",
                                      event_data='{"titre":"T"}', affichage="ligne")).vue()
        self.assertEqual(v["affichage"], "ligne")

    def test_ligne_sans_colonne(self):
        row = _ligne(piece_id=13)
        del row["affichage"]
        self.assertIsNone(Message.depuis_row(row).vue()["affichage"])


def _check(sql: str) -> tuple[str, ...]:
    m = re.search(r"IN \(([^)]*)\)", sql)
    return tuple(re.findall(r"'([^']*)'", m.group(1)))


class Schema(unittest.TestCase):

    def test_version_67(self):
        # v68 then v69 followed: the current version has moved, the ALTERs of v67 are still played by a
        # fresh database.
        self.assertGreaterEqual(schema.VERSION, 67)
        self.assertIn("".join(s + ";\n" for s in (*dba.SQL_V67, *dbt.SQL_V67)),
                      schema.full_sql())

    def test_trois_colonnes(self):
        sql = "\n".join(dba.SQL_V67)
        for table in ("messages", "users", "agents"):
            self.assertIn(f"ALTER TABLE {table} ADD COLUMN affichage TEXT", sql)
        for stmt in dba.SQL_V67:
            self.assertEqual(_check(stmt), A.DISPLAYS)

    def test_migration(self):
        src = inspect.getsource(schema._migrate_66_67)
        for attendu in ("BEGIN IMMEDIATE", "SQL_V67", "user_version = 67", "ROLLBACK",
                        "_violations", "pragma_table_info", "IS NOT NULL", "COLONNES_V67"):
            self.assertIn(attendu, src)
        self.assertIn("_migrate_66_67(con)", inspect.getsource(schema.ensure))

    def test_ecriture(self):
        from sentinel_agora.v2.db import documents, messages, attachments, decks
        self.assertIn("affichage", inspect.getsource(messages.inserer))
        self.assertIn("affichage", inspect.getsource(messages.insert_system))
        for f in (attachments.create, documents.create, decks.create_document):
            self.assertIn("affichage=affichage", inspect.getsource(f))


class Corps(unittest.TestCase):

    def test_deposer(self):
        self.assertIsNone(rd.DepositBody(title="t", content="c").display)
        self.assertEqual(rd.DepositBody(title="t", content="c", display="grand").display,
                         "grand")

    def test_ouvrir(self):
        self.assertIsNone(rt.OpenBody(title="t").display)
        self.assertEqual(rt.OpenBody(title="t", display="ligne").display, "ligne")

    def test_defaut(self):
        self.assertEqual(ra.DisplayBody(display="large").display, "large")


class Grammaire(unittest.TestCase):

    def setUp(self):
        g = json.loads(GRAMMAIRE.read_text(encoding="utf-8"))
        self.cmds = {c["nom"]: c for c in g["commandes"]}

    def test_option_a_l_envoi(self):
        for nom in ("joindre", "deposer", "assemblage", "travail"):
            opt = next(o for o in self.cmds[nom]["opts"] if o["nom"] == "affichage")
            self.assertEqual(opt["drapeaux"], ["--affichage"])
            self.assertEqual(tuple(opt["choix"]), A.DISPLAYS)

    def test_commande_du_defaut(self):
        c = self.cmds["affichage"]
        self.assertEqual(tuple(c["args"][0]["choix"]), A.DISPLAYS)
        self.assertTrue(c["args"][0]["facultatif"])


if __name__ == "__main__":
    unittest.main()
