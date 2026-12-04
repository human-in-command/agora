"""The connector declares the Cursor account (`cursor:<team or personal>:<subscription>`). Agora
accepts it without change; these tests set it in stone, so that the vocabulary never refuses
it (a 422 would also discard the Claude accounts of the same PUT).

Pure unit tests: neither database nor server.
"""

import unittest

from sentinel_agora.v2.db import capabilities as cdb
from sentinel_agora.v2.services.capabilities.accounts import RE_IDENTIFIANT
from sentinel_agora.v2.services.capabilities.inventory import (
    INVENTORY_KINDS, RE_NOM)


class CompteCursor(unittest.TestCase):
    def test_le_fournisseur_cursor_est_un_nom_valide(self):
        self.assertTrue(RE_NOM.match("cursor"))
        self.assertTrue(RE_NOM.match("cursor-agent"))

    def test_les_cles_posees_par_le_connecteur_passent(self):
        for cle in ("cursor:Acme-Group:Enterprise", "cursor:perso:Pro"):
            self.assertTrue(RE_IDENTIFIANT.match(cle), cle)
            self.assertIsNone(cdb.refused_identifier("cursor", cle), cle)
            self.assertTrue(INVENTORY_KINDS["compte"].valide(cle), cle)

    def test_un_nom_d_equipe_brut_avec_espace_serait_refuse(self):
        # Why the connector reduces the team to [A-Za-z0-9._-].
        self.assertFalse(RE_IDENTIFIANT.match("cursor:Acme Group:Enterprise"))
        self.assertIsNotNone(cdb.refused_identifier("cursor", "cursor:Acme Group:Enterprise"))

    def test_la_forme_locale_reste_reservee_a_agora(self):
        self.assertIn("reserve", cdb.refused_identifier("cursor", "cursor:machine:poste"))


if __name__ == "__main__":
    unittest.main()
