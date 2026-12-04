"""A checked repository that the machine's last discovery no longer declares is "missing": shown
as such in the « Postes » view, never offered at spawn, clearly refused if targeted (by its
name or by a folder inside). Its checkbox stays. Real case: six checked repositories erased
from disk on a machine, shown in lowercase (their key) and « coche ». Pure tests.

    ~/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_depots_manquants_631.py
"""

import importlib
import sys
import unittest
from datetime import datetime, timezone
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.domain import launch as dl  # noqa: E402
from sentinel_agora.v2.services.capabilities import inventory as inv  # noqa: E402

vp = importlib.import_module("sentinel_agora.v2.services.capabilities.hosts")

NOW = datetime(2026, 10, 10, 13, 0, tzinfo=timezone.utc)
DECLARES = ({"nom": "alien-control", "chemin": "C:\\Users\\clara\\alien-control"},
            {"nom": "cursor-ws", "chemin": "C:\\Sources\\agora-essais\\cursor-ws"})
CHOIX = {"c:\\users\\clara\\alien-control": "confirme",
         "c:\\sources\\agregio\\scale vpp\\trading": "confirme",
         "c:\\sources\\acme\\vieux": "exclu"}


def _offre(manquants=()):
    inst = {"id": 1, "machine_id": 6, "machine": "alien", "outil": "claude-code",
            "mesure_le": NOW,
            "capacites": {"presentes": {dl.TYPE_LAUNCH: {}},
                          "depots_detail": [{**d, "source": "racine"} for d in DECLARES]}}
    machines = {6: {"presentes": {dl.TYPE_BROWSE: {}},
                    "racines": ["C:\\Users\\clara", "C:\\Sources"]}}
    o = dl.offers([inst], NOW, 90, lambda v: v, machines)[0]
    return dl.Offer(**{**o.__dict__, "manquants": tuple(manquants)})


def _refus(offer, **kw):
    base = dict(actif=True, offer=offer, machine="alien",
                outil="claude-code", depot="", role="r", brief="", thread_state="ouvert",
                brief_max=32000)
    with unittest.TestCase().assertRaises(dl.Refusal) as cm:
        dl.check_launch(**{**base, **kw})
    return cm.exception


class DepotsManquants(unittest.TestCase):
    def test_coches_non_declares_seulement(self):
        self.assertEqual(dl.missing_repositories(DECLARES, CHOIX),
                         ("c:\\sources\\agregio\\scale vpp\\trading",))
        self.assertEqual(dl.missing_repositories(DECLARES, None), ())

    def test_vue_postes(self):
        inst = [{"machine_id": 6, "outil": "claude-code",
                 "capacites": {"etat": "confirme", "depots_detail": list(DECLARES)}}]
        ds = {d["cle"]: d for d in inv.host_repositories(inst, {"depot": CHOIX})}
        declare = ds["c:\\users\\clara\\alien-control"]
        self.assertEqual((declare["chemin"], declare["manquant"]),
                         ("C:\\Users\\clara\\alien-control", False))
        parti = ds["c:\\sources\\agregio\\scale vpp\\trading"]
        # the checkbox is kept; the path is the key (the real case is no longer known)
        self.assertEqual((parti["etat"], parti["coche"], parti["declare"], parti["manquant"],
                          parti["chemin"]),
                         ("confirme", True, False, True, "c:\\sources\\agregio\\scale vpp\\trading"))
        self.assertFalse(ds["c:\\sources\\acme\\vieux"]["manquant"])  # unchecked: not missing
        self.assertEqual(vp.missing_repositories(list(ds.values())), 1)


class LancementVersUnManquant(unittest.TestCase):
    def test_par_dossier_dedans(self):
        r = _refus(_offre(dl.missing_repositories(DECLARES, CHOIX)),
                   dossier="C:\\Sources\\Agregio\\Scale VPP\\trading\\src")
        self.assertEqual((r.code, r.statut), ("depot_manquant", 409))

    def test_par_son_nom(self):
        r = _refus(_offre(dl.missing_repositories(DECLARES, CHOIX)), depot="Trading")
        self.assertEqual((r.code, r.statut), ("depot_manquant", 409))
        self.assertEqual(_refus(_offre(), depot="trading").code, "depot_non_permis")

    def test_declare_ou_hors_manquant_passe(self):
        o = _offre(dl.missing_repositories(DECLARES, CHOIX))
        base = dict(actif=True, offer=o, machine="alien",
                    outil="claude-code", role="r", brief="", thread_state="ouvert", brief_max=32000)
        self.assertEqual(dl.check_launch(**base, depot="alien-control")[0], "alien-control")
        self.assertEqual(dl.check_launch(**base, depot="", dossier="C:\\Sources\\neuf")[0],
                         "C:\\Sources\\neuf")


if __name__ == "__main__":
    unittest.main()
