"""Delivery through the machine's connector, Agora side: the pure sorting of the stream and
acknowledgements (never two deliverers), and the `sessions.livreur` column.

Pure unit tests: neither server, nor database, nor network. The tests of the Python connector
(ZCode shim, ancestry, deliverer, locks, delivered text) left with it; the Go client has its
own (`connector/internal/livraison`, witnesses produced once by the Python).
"""

import unittest

from sentinel_agora.v2.db import schema
from sentinel_agora.v2.domain import connector_delivery as DL


# -- Agora side: the sorting (pure) -----------------------------------------------------------

def _ligne(sid, machine=1, livreur="connecteur", ended=None, cur=(10, 3), wake="poussee"):
    return {"session_id": sid, "agent_id": 100 + sid, "machine_id": machine,
            "ended_at": ended, "end_reason": "relancee" if ended else None,
            "livreur": livreur, "inbox_msg_cursor": cur[0], "inbox_bc_cursor": cur[1],
            "started_at": "2026-10-01T10:00:00.000000Z", "wake_mode": wake}


class TriDuFlux(unittest.TestCase):
    LIGNES = {1: _ligne(1), 2: _ligne(2, livreur="relais"), 3: _ligne(3, machine=9),
              4: _ligne(4, ended="2026-10-01T11:00:00.000000Z"), 5: _ligne(5)}

    def trier(self, requested):
        return DL.sort_stream(requested, self.LIGNES, 1, DL.decode_cursor)

    def test_seules_les_sessions_du_connecteur_de_cette_machine(self):
        claims, refused_ones = self.trier([{"session_id": i} for i in (1, 2, 3, 4, 7)])
        self.assertEqual([p.session_id for p in claims], [1])
        self.assertEqual({r["session_id"]: r["code"] for r in refused_ones},
                         {2: "non_revendiquee", 3: "inconnue", 4: "terminee",
                          7: "inconnue"})
        self.assertTrue(all(r["pris"] is False and r["raison"] for r in refused_ones))

    def test_curseur_du_connecteur_sinon_celui_accuse(self):
        claims, _ = self.trier([{"session_id": 1, "apres": "12.4"}, {"session_id": 5}])
        by = {p.session_id: p for p in claims}
        self.assertEqual(by[1].departure, (12, 4))
        self.assertEqual(by[5].departure, (10, 3))        # the last one acknowledged on Agora's side

    def test_ecoute_et_etat(self):
        claims, _ = self.trier([{"session_id": 1, "ecoute": False, "etat": "vivant_occupe"},
                                {"session_id": 5, "etat": "n'importe"}])
        by = {p.session_id: p for p in claims}
        self.assertEqual((by[1].ecoute, by[1].etat), (False, "vivant_occupe"))
        self.assertEqual((by[5].ecoute, by[5].etat), (True, "vivant_inactif"))

    def test_preuve_negative_curseur_illisible(self):
        claims, refused_ones = self.trier([{"session_id": 1, "apres": "pas-un-curseur"}])
        self.assertEqual(claims, [])
        self.assertEqual(refused_ones[0]["code"], "curseur_invalide")

    def test_une_session_une_fois(self):
        claims, _ = self.trier([{"session_id": 1, "apres": "11.3"},
                                {"session_id": 1, "apres": "12.3"}])
        self.assertEqual([(p.session_id, p.departure) for p in claims], [(1, (12, 3))])


class TriDesAccuses(unittest.TestCase):
    LIGNES = {1: _ligne(1), 2: _ligne(2, livreur="relais", wake="sondage"),
              3: _ligne(3, machine=9), 4: _ligne(4, ended="x")}

    def trier(self, acks, max_ids=(100, 50)):
        return DL.sort_acks(acks, self.LIGNES, 1, DL.decode_cursor, max_ids)

    def test_le_plus_loin_par_session_dans_son_mode(self):
        to_set, refused_ones = self.trier([{"session_id": 1, "jusqua": "20.3"},
                                        {"session_id": 1, "jusqua": "25.3"},
                                        {"session_id": 1, "jusqua": "22.4"}])
        self.assertEqual(refused_ones, [])
        self.assertEqual(to_set, [(1, 101, (25, 3), "poussee")])

    def test_un_accuse_en_retard_vaut_meme_hors_du_connecteur(self):
        # What the connector delivered is delivered: the acknowledgement moves nothing back.
        to_set, _ = self.trier([{"session_id": 2, "jusqua": "20.3"}])
        self.assertEqual(to_set, [(2, 102, (20, 3), "sondage")])

    def test_preuves_negatives(self):
        _, refused_ones = self.trier([{"session_id": 3, "jusqua": "1.1"},
                                  {"session_id": 4, "jusqua": "1.1"},
                                  {"session_id": 1, "jusqua": "101.1"},
                                  {"session_id": 9, "jusqua": "1.1"}])
        self.assertEqual({r["session_id"]: r["code"] for r in refused_ones},
                         {3: "inconnue", 4: "terminee", 1: "curseur_futur",
                          9: "inconnue"})
        _, refused_ones = self.trier([{"session_id": 1, "jusqua": "x.y"}])
        self.assertEqual(refused_ones[0]["code"], "curseur_invalide")


class SchemaDuLivreur(unittest.TestCase):
    def test_le_schema_porte_le_livreur(self):
        sql = schema.full_sql()
        # (v28 migration) NULL (not 'relais') is now the default: "not claimed yet".
        self.assertIn(
            "ALTER TABLE sessions ADD COLUMN livreur TEXT CHECK (livreur IS NULL OR "
            "livreur = 'connecteur')", sql)
        self.assertIn("ALTER TABLE sessions ADD COLUMN livreur_le TEXT", sql)
        self.assertGreaterEqual(schema.VERSION, 28)   # v26: the deliverer; v28


if __name__ == "__main__":
    unittest.main()
