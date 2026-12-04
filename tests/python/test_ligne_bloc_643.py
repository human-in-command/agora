"""The discreet line of the human's feedback on a review deck block, and the signature by session
name (point 1).

Pure rules, without database or server:
- `domain/decks.extrait_bloc`: the excerpt naming a block in a line (caption of a file,
  first line otherwise, truncated);
- `domain/events.texte` of the `bloc_statut` and `bloc_remarque` events, and their place in
  `LIGNES_SANS_LIVRAISON` (they wake nobody beyond the Ariane line of the block's author);
- `domain/thread_rules.qui_signe`: an agent session is named by its role
  (« … « Expert UX » »), otherwise its code (« …#x7 »), no bare handle; the human keeps their
  displayed name, the operator its own.

    ~/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_ligne_bloc_643.py
"""

import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.actor import Actor  # noqa: E402
from sentinel_agora.v2.db import display as dba  # noqa: E402
from sentinel_agora.v2.db import messages as mdb  # noqa: E402
from sentinel_agora.v2.db import decks as dbt  # noqa: E402
from sentinel_agora.v2.domain import events as ev  # noqa: E402
from sentinel_agora.v2.domain import decks as T  # noqa: E402
from sentinel_agora.v2.domain.thread_rules import who_signs  # noqa: E402


class AlterApres(unittest.TestCase):
    """(v69, merge of parts 642 and 643): the ALTERs that the rebuild of `messages` relies on in the
    new table: the columns added by ALTER since the last rebuild (v65: archiving; v67: display),
    with the same text as the migrations, in the same order.
    """

    def test_meme_texte_que_les_migrations(self):
        sources = [s for s in (*dbt.SQL_V65_ARCHIVES, *dba.SQL_V67)
                   if s.startswith("ALTER TABLE messages ")]
        neuves = [s.replace("TABLE messages_neuve ", "TABLE messages ")
                  for s in mdb.ALTER_AFTER_REBUILD]
        self.assertEqual(neuves, sources)

    def test_le_garde_de_reconstruction_passe_avec_elles(self):
        # The final shape (CREATE + ALTER) carries all the columns the migration requires: a rebuilt
        # v68 database loses nothing.
        forme = (mdb.MESSAGES_TABLE.replace("CREATE TABLE messages (",
                                            "CREATE TABLE messages_neuve (", 1)
                 + ";\n" + ";\n".join(mdb.ALTER_AFTER_REBUILD))
        for col in ("archive_le", "archive_par", "affichage"):
            self.assertIn(col, forme)
        self.assertIn("event IN (" + mdb.EVENT_CHECK_LIST, forme)
        self.assertIn("'bloc_statut'", mdb.EVENT_CHECK_LIST)
        self.assertIn("'bloc_remarque'", mdb.EVENT_CHECK_LIST)


class Extrait(unittest.TestCase):

    def test_premiere_ligne_non_vide(self):
        b = {"type": "texte", "contenu": "\n\nV1 · tableau à taille normale\nsuite…",
             "legende": None}
        self.assertEqual(T.block_excerpt(b), "V1 · tableau à taille normale")

    def test_la_legende_d_une_piece(self):
        b = {"type": "piece", "contenu": None, "legende": "pourtoui-e1.png"}
        self.assertEqual(T.block_excerpt(b), "pourtoui-e1.png")

    def test_tronque_avec_ellipse(self):
        b = {"type": "texte", "contenu": "x" * 80, "legende": None}
        e = T.block_excerpt(b)
        self.assertEqual(len(e), T.EXCERPT_MAX)
        self.assertTrue(e.endswith("…"))

    def test_vide_dit_bloc(self):
        self.assertEqual(T.block_excerpt({"type": "texte", "contenu": "  \n ", "legende": None}),
                         "bloc")

    def test_les_blancs_se_rangent(self):
        b = {"type": "texte", "contenu": "  V1 ·   tableau   \n", "legende": None}
        self.assertEqual(T.block_excerpt(b), "V1 · tableau")


class Textes(unittest.TestCase):

    DATA = {"bloc": 254, "document": 146, "extrait": "V1 · tableau à taille normale",
            "libelle": "Retenue", "par": "humain", "qui": "Clara", "statut": "retenu",
            "titre": "Ce qui reste à trancher"}

    def test_la_decision(self):
        self.assertEqual(ev.texte("bloc_statut", self.DATA),
                         'Clara marked "V1 · tableau à taille normale": Retenue '
                         '(block 254 of "Ce qui reste à trancher")')

    def test_la_remarque(self):
        self.assertEqual(
            ev.texte("bloc_remarque", {**self.DATA, "libelle": None, "statut": None}),
            'Clara wrote a remark on "V1 · tableau à taille normale" '
            '(block 254 of "Ce qui reste à trancher")')

    def test_les_deux_sont_sur_la_liste_fermee_et_muettes(self):
        for e in ("bloc_statut", "bloc_remarque"):
            self.assertIn(e, ev.EVENEMENTS)
            self.assertIn((e, "bloc"), ev.LIGNES_SANS_LIVRAISON)
            self.assertTrue(ev.sans_livraison(e, {"bloc": 254}))
        self.assertFalse(ev.sans_livraison("bloc_statut", {"bloc": None}))


class Signature(unittest.TestCase):
    """point 1: the session role instead of the bare handle."""

    HUMAIN = Actor("humain", 3, None, "clara@agora", "Clara")
    AGENT = Actor("agent", 7, 70, "sentinel-control-claude@sentinel")
    AGENT_ROLE = Actor("agent", 7, 71, "sentinel-control-claude@sentinel",
                        session_role="Expert UX")
    AGENT_CODE = Actor("agent", 7, 72, "sentinel-control-claude@sentinel",
                        session_code="x7")
    OPERATEUR = Actor("operateur", None, None, "interface", "Clara")

    def test_le_role_dabord_le_code_sinus_le_handle(self):
        self.assertEqual(who_signs(self.AGENT_ROLE), "sentinel-control-claude@sentinel « Expert UX »")
        self.assertEqual(who_signs(self.AGENT_CODE), "sentinel-control-claude@sentinel#x7")
        self.assertEqual(who_signs(self.AGENT), "sentinel-control-claude@sentinel")

    def test_l_humain_par_son_nom_l_operateur_par_le_sien(self):
        self.assertEqual(who_signs(self.HUMAIN), "Clara")
        self.assertEqual(who_signs(self.OPERATEUR), "Clara")

    def test_le_nom_lisible_de_l_interface_lit_les_trois_formes(self):
        # The front builds its badges from these values: the role must win.
        self.assertEqual(
            ev.texte("bloc_statut", {**Textes.DATA, "qui": who_signs(self.AGENT_ROLE)}),
            'sentinel-control-claude@sentinel « Expert UX » marked "V1 · tableau '
            'à taille normale": Retenue (block 254 of "Ce qui reste à trancher")')


if __name__ == "__main__":
    unittest.main()
