"""The operator apart, and retiring a machine.

Pure: neither database nor server. The v63 migration is checked by reading the source; it does
not run here (the chain v61 -> v62 -> v63 waits for the single document object).

    ~/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_retrait_526.py
"""

import inspect
import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.db import machines as mdb  # noqa: E402
from sentinel_agora.v2.db import schema  # noqa: E402
from sentinel_agora.v2.domain import removal as R  # noqa: E402
from sentinel_agora.v2.domain.refus import RefusDomaine  # noqa: E402

PHRASE_LAN = "Accepté seulement depuis le réseau local"

OP = {
    "name": "operateur", "kind": "machine", "is_operator": 1,
    "created_at": "2026-09-25T10:23:29Z", "retired_at": None,
    "issued_at": "2026-09-26T14:20:52Z", "issued_via": "amorce",
    "last_used_at": "2026-10-10T01:37:09Z", "uses_count": 13962,
    "last_ip": "127.0.0.1",
}
SENTINEL = {
    "name": "sentinel", "kind": "machine", "is_operator": 0,
    "created_at": "2026-09-25T10:23:54Z", "retired_at": None,
    "issued_at": "2026-09-25T10:23:54Z", "issued_via": "enrolement",
    "last_used_at": "2026-10-10T08:36:42Z", "uses_count": 12,
    "last_ip": "127.0.0.1",
}
NEXUS = {
    "name": "nexus", "kind": "application", "is_operator": 0,
    "created_at": "2026-09-27T10:38:49Z", "retired_at": "2026-10-10T08:40:00Z",
    "issued_at": None, "issued_via": None, "last_used_at": None,
    "uses_count": None, "last_ip": None,
}
SANS_JETON = {
    "name": "loudsi-thinkpad-p52", "kind": "machine", "is_operator": 0,
    "created_at": "2026-10-01T08:30:44Z", "retired_at": None,
    "issued_at": None, "issued_via": None, "last_used_at": None,
    "uses_count": None, "last_ip": None,
}


class Liste(unittest.TestCase):

    def test_le_sql_suit_la_regle(self):
        # nor the interface's machine.
        self.assertEqual(mdb.list_filter(False),
                         "m.is_operator = 0 AND m.interface = 0 AND m.retired_at IS NULL")
        self.assertEqual(mdb.list_filter(True), "m.is_operator = 0 AND m.interface = 0")
        src = inspect.getsource(mdb.list_machines) + inspect.getsource(mdb.count_machines)
        self.assertIn("list_filter(retired)", src)


class Operateur(unittest.TestCase):

    def test_jeton_actif_reel(self):
        vue = R.operator_view(OP)
        self.assertEqual(vue["name"], "operateur")
        self.assertEqual(vue["token_file"], "~/.config/agora/operateur.token")
        self.assertIs(vue["lan_only"], True)
        self.assertEqual(vue["active_token"], {
            "issued_at": "2026-09-26T14:20:52Z",
            "issued_via": "amorce",
            "last_used_at": "2026-10-10T01:37:09Z",
            "uses_count": 13962,
            "last_ip": "127.0.0.1",
        })

    def test_allows_dit_le_reseau_local(self):
        vue = R.operator_view(OP)
        self.assertEqual(vue["allows"], R.ALLOWS)
        self.assertIn(PHRASE_LAN, vue["allows"])

    def test_sans_jeton_actif(self):
        nu = {**OP, "issued_at": None}
        self.assertIsNone(R.operator_view(nu)["active_token"])

    def test_aucun_operateur(self):
        self.assertIsNone(R.operator_view(None))


class Machine(unittest.TestCase):

    def test_vue(self):
        vue = R.machine_view(SANS_JETON, [{"name": "x"}])
        self.assertFalse(vue["is_operator"])
        self.assertIsNone(vue["retired_at"])
        self.assertIsNone(vue["active_token"])
        self.assertEqual(vue["identities"], [{"name": "x"}])
        self.assertEqual(vue["kind"], "machine")

    def test_retiree_garde_sa_date(self):
        self.assertEqual(R.machine_view(NEXUS, [])["retired_at"],
                         "2026-10-10T08:40:00Z")


class Retrait(unittest.TestCase):

    def test_operateur_refuse(self):
        refus = R.removal_refusal("operateur", True, None)
        self.assertIsInstance(refus, RefusDomaine)
        self.assertEqual(refus.status, 409)
        self.assertEqual(refus.body["error"], "operateur_non_retirable")
        self.assertEqual(refus.body["machine"], "operateur")

    def test_deja_retiree(self):
        refus = R.removal_refusal("nexus", False, "2026-10-10T08:40:00Z")
        self.assertEqual(refus.status, 409)
        self.assertEqual(refus.body["error"], "deja_retire")
        self.assertEqual(refus.body["retired_at"], "2026-10-10T08:40:00Z")

    def test_jeton_actif_ou_deja_revoque_passe(self):
        self.assertIsNone(R.removal_refusal("sentinel", False, None))
        self.assertIsNone(R.removal_refusal("loudsi-thinkpad-p52", False, None))

    def test_la_remise_releve_le_retrait(self):
        src = inspect.getsource(mdb.deliver)
        self.assertIn("retired_at = NULL", src)


class Migration(unittest.TestCase):

    def test_v63_ecrite_pas_jouee(self):
        self.assertEqual(schema.VERSION, 100)  # v75 follows v74, v76 follows v75, v77 follows v76, v78 follows v77, v79 follows v78, v80 follows v79; v81 (for whom); v85 (creator_absent, "without me"); v86 (the attached video); v87 (the attached audio); v88 ("said by" a named human); v89 (automatic handoff); v90 (enrollment account); v91 (the ⏳ line); v92 (e-mail address); v93 (passkeys); v94 (the human without a machine); v95 (the code gateway), v96 (its history); v97 (its presence); v98 (pinned documents); v100 (the place of shortcuts)
        src = inspect.getsource(schema._migrate_62_63)
        self.assertIn("BEGIN IMMEDIATE", src)
        self.assertIn("user_version = 63", src)
        self.assertIn("retired_at", src)
        self.assertIn("SQL_V63", src)
        self.assertIn("_migrate_62_63(con)", inspect.getsource(schema.ensure))
        bloc = "".join(s + ";\n" for s in mdb.SQL_V63)
        self.assertIn(bloc, schema.full_sql())
        self.assertEqual(mdb.SQL_V63, ("ALTER TABLE machines ADD COLUMN retired_at TEXT",))


class Route(unittest.TestCase):

    def test_retirer_est_enregistree(self):
        from sentinel_agora.v2.routes import admin
        chemins = {(m, r.path) for r in admin.router.routes for m in r.methods}
        self.assertIn(("POST", "/api/v3/admin/machines/{name}/withdraw"), chemins)
        self.assertIn("retired", inspect.signature(admin.list_machines).parameters)
