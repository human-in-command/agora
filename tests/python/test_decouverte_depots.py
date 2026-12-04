"""Repositories discovered by the connector, folder browser bounded to the roots, spawn into a
chosen folder: Agora's pure guards (`domain/lancement.py`). Neither server, nor database, nor
network. Proofs by the negative: `..` and path outside the roots refused, neither listed nor
spawned. Discovery and browser bounds on the machine belong to the Go client
(`connector/internal/machine`).
"""

import unittest
from datetime import datetime, timezone

from sentinel_agora.v2.domain import launch as dl

NOW = datetime(2026, 10, 1, 12, 0, tzinfo=timezone.utc)


def _inst(depots=("depot",), racines=(), presentes=(dl.TYPE_LAUNCH, dl.TYPE_TERMINATE)):
    """An installation and the declaration of ITS machine (the browser and its roots belong to the
    machine).
    """
    inst = {"id": 1, "machine_id": 7, "machine": "sentinel", "outil": "claude-code",
            "mesure_le": NOW,
            "capacites": {"presentes": {p: {} for p in presentes if p != dl.TYPE_BROWSE},
                          "depots": list(depots), "permission": "bypassPermissions"}}
    machine = {"presentes": {p: {} for p in presentes if p == dl.TYPE_BROWSE},
               "racines": list(racines)}
    return inst, {7: machine}


def _offre(**kw):
    inst, machines = _inst(**kw)
    o = dl.offers([inst], NOW, 90, lambda v: v, machines)
    return o[0] if o else None


AVEC_NAV = dict(racines=("/home/u",), presentes=(dl.TYPE_LAUNCH, dl.TYPE_BROWSE))


class GardeFousAgora(unittest.TestCase):
    def _verif(self, offer, **kw):
        base = dict(actif=True, offer=offer, machine="sentinel",
                    outil="claude-code", depot="", role="r", brief="", thread_state="ouvert",
                    brief_max=32000)  # config
        base.update(kw)
        return dl.check_launch(**base)

    def _code(self, offer, **kw):
        with self.assertRaises(dl.Refusal) as cm:
            self._verif(offer, **kw)
        return cm.exception.code

    def test_chemin_propre(self):
        self.assertEqual(dl.clean_path("/home/u/p"), "/home/u/p")
        for mauvais in ("home/u", "/home/u/", "/home/u/../x", "/home/./u", "//x", "/a\nb",
                        "", None, 3, "/" + "x" * 2000):
            self.assertIsNone(dl.clean_path(mauvais), mauvais)

    def test_sous_racine_par_composants(self):
        self.assertEqual(dl.under_root("/home/u/p", ["/home/u"]), "/home/u")
        self.assertEqual(dl.under_root("/home/u", ["/home/u"]), "/home/u")
        self.assertIsNone(dl.under_root("/home/uu/p", ["/home/u"]))

    def test_offre_navigateur_sans_depot(self):
        o = _offre(depots=(), **AVEC_NAV)
        self.assertTrue(o.parcourir)
        self.assertEqual(o.racines, ("/home/u",))
        # Without the capability, or without a root: neither browser nor offer (no repository).
        self.assertIsNone(_offre(depots=(), racines=("/home/u",)))
        self.assertIsNone(_offre(depots=(), presentes=AVEC_NAV["presentes"]))
        # Root `/` or malformed: ignored.
        self.assertIsNone(_offre(depots=(), racines=("/", "rel", "/a/../b"),
                                 presentes=AVEC_NAV["presentes"]))

    def test_lancer_dans_un_dossier(self):
        o = _offre(**AVEC_NAV)
        self.assertEqual(self._verif(o, dossier="/home/u/p"),
                         ("/home/u/p", "r", "", None, "outil"))
        self.assertEqual(self._code(o, dossier="/home/u/../etc"), "dossier_invalide")
        self.assertEqual(self._code(o, dossier="/home/uu"), "hors_racines")
        self.assertEqual(self._code(o, dossier="/etc"), "hors_racines")
        self.assertEqual(self._code(o, dossier="/home/u/p", depot="depot"), "champ_invalide")
        self.assertEqual(self._code(_offre(), dossier="/home/u/p"), "pas_de_navigateur")
        # The repository remains the default path.
        self.assertEqual(self._verif(o, depot="depot"), ("depot", "r", "", None, "outil"))
        self.assertEqual(self._code(o), "depot_non_permis")

    def test_declaration_ancienne_et_nouvelle(self):
        noms, detail = dl.declared_repositories(
            ["a", {"nom": "b", "chemin": "/x/b", "source": "session", "a_approuver": True},
             {"nom": "../c"}, {"nom": "a"}, {"nom": "d", "chemin": "/x/../d", "source": "?"}])
        self.assertEqual(noms, ["a", "b", "d"])
        self.assertEqual(detail[1], {"nom": "b", "chemin": "/x/b", "source": "session",
                                     "a_approuver": True})
        self.assertEqual(detail[2], {"nom": "d", "chemin": None, "source": None,
                                     "a_approuver": False})

    def test_listing_filtre_sur_les_racines(self):
        vue = dl.browse_result({"chemin": "/home/u", "parent": "/home", "entrees": [
            {"nom": "p", "chemin": "/home/u/p", "depot": True},
            {"nom": "fuite", "chemin": "/etc"},
            {"nom": "pp", "chemin": "/home/u/../etc"}]}, ["/home/u"])
        self.assertEqual([e["nom"] for e in vue["entrees"]], ["p"])
        self.assertIsNone(vue["parent"])           # above the root: no going up
        self.assertEqual(vue["racine"], "/home/u")
        self.assertIsNone(dl.browse_result({"chemin": "/etc"}, ["/home/u"])["chemin"])


if __name__ == "__main__":
    unittest.main()
