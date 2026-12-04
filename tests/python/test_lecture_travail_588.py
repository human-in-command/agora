"""What changed in a working document since the human's last visit: counters, filters and sort
of the Documents view, v64 migration, routes and "For You" wiring. Neither database nor
server.

  ~/projects/perso/agora/.venv/bin/python \\
      -m unittest discover -s tests/python -p test_lecture_travail_588.py
"""

import asyncio
import inspect
import sys
import unittest
from datetime import datetime, timezone
from pathlib import Path
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.db import deck_reading as dbl  # noqa: E402
from sentinel_agora.v2.db import schema  # noqa: E402
from sentinel_agora.v2.domain import deck_reading as L  # noqa: E402
from sentinel_agora.v2.services import deck_reading as slt  # noqa: E402
from sentinel_agora.v2.services import ui  # noqa: E402

LOUIS, AGENT, AUTRE_HUMAIN = 15, 7, 30
SOI = {LOUIS}
REPERE = L.Landmark("2026-10-10T08:00:00.000000Z", block_id_max=10, remark_id_max=5,
                  version_rowid_max=100)


def bloc(i, par):
    return {"id": i, "created_by": par}


def version(rowid, bloc_id, par, geste="modification"):
    return {"rowid": rowid, "bloc_id": bloc_id, "par_agent": par, "geste": geste}


def remarque(i, par, humain=False):
    return {"id": i, "par_agent": par, "humain": humain}


ZERO = {"ajoutes": 0, "modifies": 0, "remarques": 0, "reponses": 0}


class Compter(unittest.TestCase):

    def test_rien_depuis_la_visite(self):
        self.assertEqual(L.count(REPERE, [bloc(9, AGENT)], [version(90, 9, AGENT)],
                                   [remarque(4, AGENT)], SOI), ZERO)

    def test_trois_blocs_ajoutes_deux_reponses(self):
        n = L.count(REPERE, [bloc(11, AGENT), bloc(12, AGENT), bloc(13, AGENT)], [],
                      [remarque(6, AGENT), remarque(7, AGENT)], SOI)
        self.assertEqual(n, {"ajoutes": 3, "modifies": 0, "remarques": 0, "reponses": 2})

    def test_ce_que_l_humain_a_fait_ne_compte_pas(self):
        n = L.count(REPERE, [bloc(11, LOUIS)],
                      [version(101, 3, LOUIS, "statut"), version(102, 4, LOUIS)],
                      [remarque(6, LOUIS, humain=True)], SOI)
        self.assertEqual(n, ZERO)

    def test_un_bloc_modifie_compte_une_fois(self):
        n = L.count(REPERE, [], [version(101, 3, AGENT), version(102, 3, AGENT, "deplacement"),
                                   version(103, 4, AGENT, "archivage")], [], SOI)
        self.assertEqual(n["modifies"], 2)

    def test_la_version_d_ajout_n_est_pas_une_modification(self):
        n = L.count(REPERE, [bloc(11, AGENT)], [version(101, 11, AGENT, "ajout")], [], SOI)
        self.assertEqual((n["ajoutes"], n["modifies"]), (1, 0))

    def test_ajoute_puis_retouche_compte_ajoute_seulement(self):
        n = L.count(REPERE, [bloc(11, AGENT)], [version(101, 11, AGENT)], [], SOI)
        self.assertEqual((n["ajoutes"], n["modifies"]), (1, 0))

    def test_bloc_de_l_humain_retouche_par_un_agent_est_modifie(self):
        n = L.count(REPERE, [bloc(11, LOUIS)], [version(101, 11, AGENT)], [], SOI)
        self.assertEqual((n["ajoutes"], n["modifies"]), (0, 1))

    def test_remarques_d_un_autre_humain_et_reponses_d_agent(self):
        n = L.count(REPERE, [], [], [remarque(6, AUTRE_HUMAIN, humain=True),
                                       remarque(7, AGENT), remarque(8, LOUIS, humain=True)], SOI)
        self.assertEqual((n["remarques"], n["reponses"]), (1, 1))

    def test_le_repere_tranche_par_identifiant(self):
        n = L.count(REPERE, [bloc(10, AGENT), bloc(11, AGENT)],
                      [version(100, 3, AGENT), version(101, 4, AGENT)],
                      [remarque(5, AGENT), remarque(6, AGENT)], SOI)
        self.assertEqual(n, {"ajoutes": 1, "modifies": 1, "remarques": 0, "reponses": 1})

    def test_jamais_visite_tout_est_nouveau_sauf_soi(self):
        n = L.count(None, [bloc(1, AGENT), bloc(2, LOUIS), bloc(3, AGENT)],
                      [version(5, 1, AGENT), version(6, 2, LOUIS)],
                      [remarque(1, AGENT), remarque(2, LOUIS, humain=True),
                       remarque(3, AUTRE_HUMAIN, humain=True)], SOI)
        self.assertEqual(n, {"ajoutes": 2, "modifies": 0, "remarques": 1, "reponses": 1})

    def test_repere_depuis_une_ligne(self):
        self.assertIsNone(L.Landmark.since(None))
        self.assertIsNone(L.Landmark.since({"vu_le": None, "bloc_id_max": None,
                                           "remarque_id_max": None, "version_rowid_max": None}))
        r = L.Landmark.since({"vu_le": "x", "bloc_id_max": 1, "remarque_id_max": 2,
                             "version_rowid_max": 3})
        self.assertEqual((r.block_id_max, r.remark_id_max, r.version_rowid_max), (1, 2, 3))


def item(i, activite, nature="trancher", a_voir=1, **n):
    return {"id": i, "nature": nature, "a_voir": a_voir, "activite_le": activite,
            "nouveautes": {**ZERO, **n}}


# Saturday 10/10/2026, 10:49 in Paris (08:49 UTC).
NOW = datetime(2026, 10, 10, 8, 49, tzinfo=timezone.utc)


class Vue(unittest.TestCase):

    def test_activite_la_plus_recente(self):
        self.assertEqual(L.activity_at("2026-10-01T00:00:00Z", None, None), "2026-10-01T00:00:00Z")
        self.assertEqual(L.activity_at("2026-10-01T00:00:00Z", "2026-10-03T00:00:00Z",
                                       "2026-10-02T00:00:00Z"), "2026-10-03T00:00:00Z")

    def test_hier_en_jour_de_paris(self):
        self.assertTrue(L.from_yesterday("2026-10-08T22:00:00.000000Z", NOW))   # 9/10 00:00 in Paris
        self.assertTrue(L.from_yesterday("2026-10-09T21:59:59.000000Z", NOW))   # 9/10 23 h 59
        self.assertFalse(L.from_yesterday("2026-10-09T22:00:00.000000Z", NOW))  # 10/10 0 h
        self.assertFalse(L.from_yesterday("2026-10-08T21:59:59.000000Z", NOW))  # 8/10

    def test_filtres_cumules(self):
        a = item(1, "2026-10-09T10:00:00Z", "trancher", ajoutes=1)
        b = item(2, "2026-10-09T10:00:00Z", "lire", reponses=2)
        c = item(3, "2026-10-10T08:00:00Z", "trancher")
        tous = [a, b, c]
        garde = lambda **f: [x["id"] for x in tous if L.keep(x, NOW, **f)]  # noqa: E731
        self.assertEqual(garde(), [1, 2, 3])
        self.assertEqual(garde(a_trancher=True), [1, 3])
        self.assertEqual(garde(modifies=True), [1, 2])
        self.assertEqual(garde(hier=True), [1, 2])
        self.assertEqual(garde(a_trancher=True, modifies=True, hier=True), [1])

    def test_a_trancher_garde_ce_qui_reste_a_voir(self):
        # a `trancher` entirely decided leaves, a `lire` too.
        tous = [item(1, "2026-10-09T10:00:00Z", "trancher", a_voir=2),
                item(2, "2026-10-09T10:00:00Z", "trancher", a_voir=0),
                item(3, "2026-10-09T10:00:00Z", "trancher", a_voir=None),
                item(4, "2026-10-09T10:00:00Z", "lire", a_voir=1)]
        garde = lambda **f: [x["id"] for x in tous if L.keep(x, NOW, **f)]  # noqa: E731
        self.assertEqual(garde(a_trancher=True), [1])
        self.assertEqual(garde(), [1, 2, 3, 4])

    def test_tri_par_activite_puis_id(self):
        xs = [item(1, "2026-10-09T10:00:00Z"), item(2, "2026-10-10T08:00:00Z"),
              item(3, "2026-10-09T10:00:00Z")]
        self.assertEqual([x["id"] for x in L.sort(xs)], [2, 3, 1])

    def test_forme_d_un_item(self):
        d = {"id": 12, "thread_id": 140, "thread_subject": "Etude", "title": "Plan",
             "nature": "trancher", "created_at": "2026-10-01T00:00:00Z",
             "bloc_modifie_le": "2026-10-09T10:00:00Z", "remarque_le": None, "vu_le": None}
        v = L.item_view(d, ZERO)
        self.assertEqual(set(v), {"id", "thread_id", "thread_subject", "title", "nature",
                                  "destinataire", "a_voir", "blocs", "activite_le", "vu_le",
                                  "nouveautes", "etat", "comment", "ouvert_le", "range_le",
                                  "archive_le", "epingle", "epingle_le", "epingle_par",
                                  "auteur", "auteur_role", "thread_state",
                                  "created_at"})  # 619: a_voir; 635: blocs; and 136, 137, 139, 341
        self.assertEqual(v["activite_le"], "2026-10-09T10:00:00Z")
        self.assertFalse(L.edited(v["nouveautes"]))
        self.assertTrue(L.edited({**ZERO, "remarques": 1}))


class Migration(unittest.TestCase):

    def test_v64_dans_la_chaine(self):
        self.assertGreaterEqual(schema.VERSION, 64)  # v65 follows v64
        src = inspect.getsource(schema._migrate_63_64)
        for attendu in ("BEGIN IMMEDIATE", "user_version = 64", "SQL_V64", "prime"):
            self.assertIn(attendu, src)
        self.assertIn("_migrate_63_64(con)", inspect.getsource(schema.ensure))
        self.assertIn("".join(s + ";\n" for s in dbl.SQL_V64), schema.full_sql())
        self.assertIn("lectures_travail", schema.TABLES)

    def test_la_table(self):
        sql = dbl.SQL_V64[0]
        self.assertIn("PRIMARY KEY (user_id, document_id)", sql)
        self.assertIn("REFERENCES users(id)", sql)
        self.assertIn("version_rowid_max", sql)
        self.assertNotIn("agent", sql)

    def test_l_amorcage_vise_les_utilisateurs_humains(self):
        self.assertIn("CROSS JOIN documents_travail", dbl.PRIME)
        self.assertIn("a.agent_type = ?", dbl.PRIME)
        self.assertIn("max(rowid)", dbl.PRIME)


class FiltreFil(unittest.TestCase):
    """`thread_id` bounds the computation to that thread. Out of view or nonexistent: empty list,
    without reading the other threads.
    """

    def _appel(self, *, thread_id=None, voit=True, items=None, user_id=LOUIS, **filtres):
        vus, calculs, tous = [], [], []

        async def faux_voit(db, tid, uid):
            vus.append((tid, uid))
            return voit

        async def faux_tous(db, uid):
            tous.append(uid)
            return [88, 90, 91]

        async def faux_items(x, uid, soi, thread_ids, *a, **k):
            calculs.append(list(thread_ids))
            if items is not None:
                return list(items)
            return [item(1, "2026-10-10T08:00:00Z", ajoutes=1)]

        async def go():
            with patch.object(slt.pdb, "sees", faux_voit), \
                    patch.object(slt.pdb, "visible_threads", faux_tous), \
                    patch.object(slt, "_items", faux_items):
                return await slt.documents(object(), user_id, SOI, NOW,
                                           thread_id=thread_id, **filtres)

        return asyncio.run(go()), vus, calculs, tous

    def test_sans_filtre_tous_les_fils_vus(self):
        out, vus, calculs, tous = self._appel()
        self.assertEqual(tous, [LOUIS])
        self.assertEqual(vus, [])
        self.assertEqual(calculs, [[88, 90, 91]])
        self.assertEqual([x["id"] for x in out], [1])

    def test_un_fil_vu_ne_calcule_que_lui(self):
        out, vus, calculs, tous = self._appel(thread_id=88)
        self.assertEqual(vus, [(88, LOUIS)])
        self.assertEqual(tous, [])
        self.assertEqual(calculs, [[88]])
        self.assertEqual([x["id"] for x in out], [1])

    def test_hors_vue_ou_inexistant_page_vide(self):
        for tid in (88, 99999):
            out, vus, calculs, tous = self._appel(thread_id=tid, voit=False)
            self.assertEqual(out, [])
            self.assertEqual(vus, [(tid, LOUIS)])
            self.assertEqual(calculs, [])
            self.assertEqual(tous, [])

    def test_le_filtre_se_cumule(self):
        items = [item(1, "2026-10-09T10:00:00Z", "trancher", ajoutes=1),
                 item(2, "2026-10-09T10:00:00Z", "lire"),
                 item(3, "2026-10-10T08:00:00Z", "trancher"),
                 item(4, "2026-10-09T10:00:00Z", "trancher", a_voir=0, ajoutes=1)]
        out, _, calculs, tous = self._appel(
            thread_id=88, items=items, a_trancher=True, modifies=True, hier=True)
        self.assertEqual(tous, [])
        self.assertEqual(calculs, [[88]])
        self.assertEqual([x["id"] for x in out], [1])

    def test_sans_utilisateur_rien(self):
        out, vus, calculs, tous = self._appel(thread_id=88, user_id=None)
        self.assertEqual(out, [])
        self.assertEqual((vus, calculs, tous), ([], [], []))


class Routes(unittest.TestCase):

    def test_enregistrees(self):
        from sentinel_agora.v2.routes import decks
        chemins = {(m, r.path) for r in decks.router.routes for m in r.methods}
        self.assertIn(("POST", "/api/v3/ui/threads/{thread_id}/decks/{document_id}/visit"), chemins)
        self.assertIn(("GET", "/api/v3/ui/documents"), chemins)

    def test_filtre_thread_id_sur_la_route_et_l_alias(self):
        from sentinel_agora.v2 import chemins
        from sentinel_agora.v2.routes import decks
        src = inspect.getsource(decks.ui_documents)
        self.assertIn("thread_id", inspect.signature(decks.ui_documents).parameters)
        self.assertIn("thread_id=thread_id", src)
        self.assertNotIn("load_thread", src)
        self.assertEqual(chemins.aiguiller("/api/ui/documents"),
                         ("reecrire", "/v2/ui/documents"))

    def test_aucun_get_ne_marque(self):
        from sentinel_agora.v2.routes import decks
        for nom in ("read_one", "list_all", "ui_documents", "list_remarks"):
            self.assertNotIn("visiter", inspect.getsource(getattr(decks, nom)))
        self.assertNotIn("visiter", inspect.getsource(ui.pour_toi))

    def test_la_visite_compte_avant_de_poser(self):
        src = inspect.getsource(slt.visit)
        self.assertLess(src.index("dl.count"), src.index("dbl.open_up"))
        self.assertIn("db.transaction()", src)


class PourToi(unittest.TestCase):

    def test_documents_branches_hors_badge(self):
        src = inspect.getsource(ui.pour_toi)
        self.assertIn('"documents": docs', src)
        self.assertIn("reading_svc.for_you_and_to_settle", src)
        badge = src[src.index('"badge"'):]
        self.assertNotIn("docs", badge)

    def test_pour_toi_ne_garde_que_les_modifies(self):
        self.assertIn("modifies=True", inspect.getsource(slt.for_you_and_to_settle))


if __name__ == "__main__":
    unittest.main()
