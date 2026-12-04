"""The discreet line of the human's remark on a whole document (not a review deck block, pattern
of test_ligne_bloc_643).

Pure rules, without database or server:
- `domain/events.texte` of the `document_remarque` event, its place in
  `LIGNES_SANS_LIVRAISON` (it wakes nobody beyond the Ariane line of the document's author),
  and its copy into the CHECK of `messages` in the database (EVENEMENTS_EN_BASE, 69 -> 70
  migration);
- `services.decks._ligne_document`: the values of the line set in the same transaction as
  the remark: the human alone;
- the `_migrate_69_70` migration rebuilds `messages` and is wired into `ensure`.

    ~/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_remarque_document_ligne_658.py
"""

import inspect
import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.actor import Actor  # noqa: E402
from sentinel_agora.v2.db import messages as mdb  # noqa: E402
from sentinel_agora.v2.db import schema  # noqa: E402
from sentinel_agora.v2.domain import events as ev  # noqa: E402
from sentinel_agora.v2.services import decks as st  # noqa: E402


class Textes(unittest.TestCase):

    DATA = {"document": 12, "par": "humain", "qui": "Clara", "titre": "Notes de recette"}

    def test_la_remarque_sur_le_document(self):
        self.assertEqual(ev.texte("document_remarque", self.DATA),
                         'Clara wrote a remark on "Notes de recette"')

    def test_la_signature_lit_le_role_de_session(self):
        # The front builds its badge from these values: the role must win.
        self.assertEqual(
            ev.texte("document_remarque", {**self.DATA,
                                           "qui": "sentinel-control-claude@sentinel « Scribe »"}),
            'sentinel-control-claude@sentinel « Scribe » wrote a remark '
            'on "Notes de recette"')

    def test_sur_la_liste_fermee_en_base_et_muette(self):
        self.assertIn("document_remarque", ev.EVENEMENTS)
        self.assertIn("document_remarque", mdb.EVENTS_IN_DB)
        self.assertIn("document_remarque", mdb.EVENT_CHECK_LIST)
        self.assertIn("document_remarque", mdb.check_events_of(mdb.MESSAGES_TABLE))
        self.assertIn(("document_remarque", "document"), ev.LIGNES_SANS_LIVRAISON)
        self.assertTrue(ev.sans_livraison("document_remarque", {"document": 12}))
        # Without the key: the rule does not apply (the database CHECK carries the event, the mute one
        # requires the key, as `bloc_remarque` requires `bloc`).
        self.assertFalse(ev.sans_livraison("document_remarque", {"document": None}))
        self.assertFalse(ev.sans_livraison("document_remarque", {}))

    def test_pas_un_evenement_de_cycle(self):
        # Closed thread: the line stays silent, like any remark.
        self.assertFalse(ev.ligne_permise("document_remarque", "ferme"))
        self.assertTrue(ev.ligne_permise("document_remarque", "ouvert"))


class LaLigne(unittest.TestCase):
    """The values that `remarquer_document` passes to the write, set in the same transaction as the
    remark.
    """

    HUMAIN = Actor("humain", 3, None, "clara@agora", "Clara")
    AGENT = Actor("agent", 7, 70, "sentinel-control-claude@sentinel")

    def test_l_humain_dit_la_ligne(self):
        d = {"id": 12, "title": "Notes de recette"}
        ligne = st._line_document(self.HUMAIN, d, "document_remarque")
        self.assertEqual(ligne["event"], "document_remarque")
        self.assertEqual(ligne["data"], {"par": "humain", "qui": "Clara",
                                         "titre": "Notes de recette", "document": 12})
        self.assertEqual(ligne["texte"],
                         'Clara wrote a remark on "Notes de recette"')

    def test_pas_d_agent(self):
        self.assertIsNone(st._line_document(
            self.AGENT, {"id": 12, "title": "Notes de recette"}, "document_remarque"))

    def test_le_geste_la_pose(self):
        src = inspect.getsource(st.remark_on_document)
        self.assertIn("_line_document", src)
        self.assertIn('"document_remarque"', src)
        self.assertIn("line=line", src)


class Migration(unittest.TestCase):
    """69 -> 70: `messages` rebuilt for the new event, on the pattern of 68 -> 69 (the two events of
    643 remain there).
    """

    def test_version(self):
        self.assertEqual(schema.VERSION, 100)  # v75 follows v74, v76 follows v75, v77 follows v76, v78 follows v77, v79 follows v78, v80 follows v79; v81 (for whom); v85 (creator_absent, "without me"); v86 (the attached video); v87 (the attached audio); v88 ("said by" a named human); v89 (automatic handoff); v90 (enrollment account); v91 (the ⏳ line); v92 (e-mail address); v93 (passkeys); v94 (the human without a machine); v95 (the code gateway), v96 (its history); v97 (its presence); v98 (pinned documents); v100 (the place of shortcuts)

    def test_migration_69_70_reconstruit_messages(self):
        src = inspect.getsource(schema._migrate_69_70)
        self.assertIn("reconstruire_messages", src)
        self.assertIn("document_remarque", src)
        self.assertIn("user_version = 70", src)
        self.assertIn("_migrate_69_70(con)", inspect.getsource(schema.ensure))
        # 68 -> 69 keeps its two events (the chain migrates in chain).
        src69 = inspect.getsource(schema._migrate_68_69)
        self.assertIn("bloc_statut", src69)
        self.assertIn("user_version = 69", src69)

    def test_la_base_neuve_le_porte_sans_instruction_de_plus(self):
        # The table is already created with the current CHECK (v69 pattern): the complete shape gains no
        # statement for 70.
        self.assertIn(mdb.MESSAGES_TABLE, schema.full_sql())
        self.assertIn("'document_remarque'", mdb.MESSAGES_TABLE)


if __name__ == "__main__":
    unittest.main()
