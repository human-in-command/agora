"""Approval per repository. One checkbox per repository, kept like the machine's other choices
(kind `depot`, key: the normalized path, case-insensitive under Windows); it goes back down
to the connector in the served configuration; a repository Claude Code already trusted starts
checked (the 58 -> 59 migration takes it from the last declaration). Pure tests: no server,
no database.

    ~/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_depots_576.py
"""

import importlib
import inspect
import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.db import capabilities as cdb  # noqa: E402
from sentinel_agora.v2.db import schema  # noqa: E402
from sentinel_agora.v2.domain import capabilities as dc  # noqa: E402
from sentinel_agora.v2.domain import launch as dl  # noqa: E402
from sentinel_agora.v2.errors import AgoraError  # noqa: E402
from sentinel_agora.v2.routes import machines as rp  # noqa: E402
from sentinel_agora.v2.services.capabilities import inventory as inv  # noqa: E402
# `services.capabilities.postes`: the module (the package re-exports the function of the same
# name).
vp = importlib.import_module("sentinel_agora.v2.services.capabilities.hosts")


def depot(nom, chemin, a_approuver=True, source="racine"):
    return {"nom": nom, "chemin": chemin, "source": source, "a_approuver": a_approuver}


def installation(outil, depots, etat="confirme", machine_id=1):
    return {"machine_id": machine_id, "outil": outil,
            "capacites": {"etat": etat, "depots": [d["nom"] for d in depots],
                          "depots_detail": depots}}


class CleDepot(unittest.TestCase):
    def test_posix_tel_quel(self):
        self.assertEqual(dl.key_repository("/home/alice/sentinel-control"),
                         "/home/alice/sentinel-control")

    def test_windows_sans_casse_et_barres_confondues(self):
        for c in ("C:\\Sources\\Agregio\\Scale Vpp\\dispatch", "c:/sources/agregio/scale vpp/DISPATCH"):
            with self.subTest(c=c):
                self.assertEqual(dl.key_repository(c), "c:\\sources\\agregio\\scale vpp\\dispatch")

    def test_illisible_ou_racine_refuse(self):
        for c in ("relatif", "/a/../b", "/a/", "/", "C:\\", "D:/", "C:\\a\\", "", None, 3,
                  "\\\\serveur\\partage"):
            with self.subTest(c=c):
                self.assertIsNone(dl.key_repository(c))


class Schema(unittest.TestCase):
    def test_genre_depot(self):
        self.assertIn("depot", cdb.KINDS)
        self.assertIn("'depot'", cdb.CHOICE_TABLE)

    def test_version_59_et_reconstruction(self):
        self.assertEqual(schema.VERSION, 100)  # v75 follows v74, v76 follows v75, v77 follows v76, v78 follows v77, v79 follows v78, v80 follows v79; v81 (for whom); v85 (creator_absent, "without me"); v86 (the attached video); v87 (the attached audio); v88 ("said by" a named human); v89 (automatic handoff); v90 (enrollment account); v91 (the ⏳ line); v92 (e-mail address); v93 (passkeys); v94 (the human without a machine); v95 (the code gateway), v96 (its history); v97 (its presence); v98 (pinned documents); v100 (the place of shortcuts)
        sql = " ".join(cdb.SQL_V59)
        self.assertIn("choix_inventaire_v59", sql)
        self.assertIn("'depot'", sql)
        self.assertIn("DROP TABLE choix_inventaire", sql)
        self.assertIn("RENAME TO choix_inventaire", sql)
        src = inspect.getsource(schema._migrate_58_59)
        self.assertIn("depots_deja_approuves", src)
        self.assertIn("user_version = 59", src)
        self.assertIn("_migrate_58_59(con)", inspect.getsource(schema.ensure))


class EtatInitial(unittest.TestCase):
    """What the migration checks: the repositories Claude Code approved (`a_approuver` false in the
    last claude-code declaration).
    """

    def test_seuls_les_depots_approuves_de_claude_code(self):
        rows = [
            installation("claude-code", [depot("a", "/h/a", False), depot("b", "/h/b", True),
                                         depot("c", None, False)]),
            # cursor-agent: its trust came from the root, not from Claude Code
            installation("cursor-agent", [depot("d", "/h/d", False)]),
            installation("zcode", [depot("e", "/h/e", False)]),
            installation("claude-code", [depot("w", "C:\\Users\\clara\\alien-control", False),
                                         depot("w2", "c:/users/clara/ALIEN-control", False)],
                         machine_id=6),
            # tool absent or excluded: its declaration says nothing any more
            installation("claude-code", [depot("x", "/h/x", False)], etat="absent", machine_id=7),
            installation("claude-code", [depot("y", "/h/y", False)], etat="exclu", machine_id=8),
            {"machine_id": 9, "outil": "claude-code", "capacites": None},
        ]
        self.assertEqual(dc.already_approved_repositories(rows),
                         [(1, "/h/a"), (6, "c:\\users\\clara\\alien-control")])


class Configuration(unittest.TestCase):
    def test_depots_servis_et_version(self):
        a = inv.host_configuration("sentinel", {"outil": {"claude-code": "confirme"}})
        self.assertEqual(a["depots"], {})
        b = inv.host_configuration("sentinel", {"outil": {"claude-code": "confirme"},
                                                    "depot": {"/h/b": "confirme", "/h/a": "exclu"}})
        self.assertEqual(list(b["depots"].items()), [("/h/a", "exclu"), ("/h/b", "confirme")])
        self.assertNotEqual(a["version"], b["version"])


class ChoixDuPoste(unittest.TestCase):
    def test_depots_normalises(self):
        out = inv.read_host_choice({}, {}, {}, {"C:/Sources/X": "confirme", "/h/a": "exclu"})
        self.assertEqual(out, [("depot", "c:\\sources\\x", "confirme"), ("depot", "/h/a", "exclu")])

    def test_depot_illisible_refuse(self):
        for d in ({"relatif": "confirme"}, {"/": "confirme"}, {"/h/a": "detecte"}):
            with self.subTest(d=d):
                with self.assertRaises(AgoraError):
                    inv.read_host_choice({}, {}, {}, d)

    def test_sans_depots_inchange(self):
        self.assertEqual(inv.read_host_choice({"claude-code": "confirme"}, {}, {}),
                         [("outil", "claude-code", "confirme")])

    def test_modeles(self):
        self.assertEqual(rp.ChoiceIn(machine="m", kind="repository", state="confirmed", key="/h/a").kind,
                         "repository")
        self.assertEqual(rp.MachineChoiceIn(repositories={"/h/a": "confirmed"}).repositories,
                         {"/h/a": "confirmed"})


class DepotsDuPoste(unittest.TestCase):
    """The list served to the « Postes » view: one repository per key, the tools that declare it, its
    state (checked, to check).
    """

    def test_union_des_outils_qui_posent_la_confiance(self):
        inst = [installation("claude-code", [depot("a", "/h/a"), depot("w", "C:\\Src\\W")]),
                installation("cursor-agent", [depot("a", "/h/a"), depot("w", "c:/src/w")]),
                installation("zcode", [depot("z", "/h/z")])]
        out = inv.host_repositories(inst, {"depot": {"/h/a": "confirme", "c:\\src\\w": "exclu",
                                                   "/h/vieux": "confirme"}})
        self.assertEqual(out, [
            {"cle": "/h/a", "chemin": "/h/a", "nom": "a", "outils": ["claude-code", "cursor-agent"],
             "etat": "confirme", "coche": True, "par_racine": None, "declare": True,
             "ignore": False, "manquant": False, "zdr_required": True},
            # a choice without a declared repository stays shown: it can be unchecked
            {"cle": "/h/vieux", "chemin": "/h/vieux", "nom": "vieux", "outils": [],
             "etat": "confirme", "coche": True, "par_racine": None, "declare": False,
             "ignore": False, "manquant": True, "zdr_required": True},
            {"cle": "c:\\src\\w", "chemin": "C:\\Src\\W", "nom": "w",
             "outils": ["claude-code", "cursor-agent"], "etat": "exclu", "coche": False,
             "par_racine": None, "declare": True, "ignore": False, "manquant": False,
             "zdr_required": True},
        ])

    def test_outil_absent_ou_exclu_et_chemin_inconnu_ignores(self):
        inst = [installation("claude-code", [depot("a", "/h/a")], etat="exclu"),
                installation("cursor-agent", [depot("b", "/h/b")], etat="absent"),
                installation("claude-code", [depot("c", None)])]
        self.assertEqual(inv.host_repositories(inst, {}), [])

    def test_a_cocher(self):
        inst = [installation("claude-code", [depot("a", "/h/a"), depot("b", "/h/b"),
                                             depot("c", "/h/c")])]
        out = inv.host_repositories(inst, {"depot": {"/h/a": "confirme", "/h/b": "exclu"}})
        self.assertEqual([d["etat"] for d in out], ["confirme", "exclu", "detecte"])
        self.assertEqual(vp.repositories_to_tick(out), 2)


class ApprobationSelonChoix(unittest.TestCase):
    """`a_approuver` of the claude-code and cursor-agent repositories follows the checkbox, whatever
    the connector computed (an older connector derived it from Claude Code's file).
    """

    def test_borner_corps_poste(self):
        corps = {"installations": [
            {"outil": "claude-code", "depots": ["a", "b"],
             "depots_detail": [depot("a", "/h/a", False, "session"),
                               depot("b", "/h/b", False, "session")]},
            {"outil": "zcode", "depots": ["a"], "depots_detail": [depot("a", "/h/a", False, "session")]},
        ]}
        cm = {"outil": {"claude-code": "confirme", "zcode": "confirme"},
              "depot": {"/h/a": "confirme"}}
        out = inv.bound_host_body(corps, cm, ())
        cc, zc = out["installations"]
        self.assertEqual([d["a_approuver"] for d in cc["depots_detail"]], [False, True])
        self.assertEqual([d["a_approuver"] for d in zc["depots_detail"]], [False])

    def test_approbation_selon_choix(self):
        decl = {"etat": "confirme", "depots_detail": [depot("w", "C:/Src/W", True),
                                                      depot("x", None, False)]}
        out = inv.approval_by_choice(decl, "cursor-agent", {"depot": {"c:\\src\\w": "confirme"}})
        self.assertEqual([d["a_approuver"] for d in out["depots_detail"]], [False, True])
        self.assertIs(inv.approval_by_choice(decl, "zcode", {}), decl)


if __name__ == "__main__":
    unittest.main()


# -- B: "trust new repositories", per root (kind `racine_confiance`) ----------------------------

CM_B = {"racine": {"/h": "confirme", "/x": "confirme", "/z": "exclu", "C:\\Sources": "confirme"},
        "racine_confiance": {"/h": "confirme", "/x": "exclu", "/z": "confirme",
                             "C:\\Sources": "confirme"},
        "depot": {"/h/non": "exclu", "/x/oui": "confirme"}}


class ConfianceParRacine(unittest.TestCase):
    def test_approbation_effective(self):
        for cle, attendu in (
                ("/h/a", (True, "/h")),            # without a gesture, under a trusted root
                ("/h/a/b", (True, "/h")),
                ("/h/non", (False, None)),         # explicitly unchecked: refused
                ("/x/oui", (True, None)),          # explicitly checked
                ("/x/autre", (False, None)),       # root without the option
                ("/z/a", (False, None)),           # option, but root excluded
                ("/hh/a", (False, None)),          # by components
                ("c:\\sources\\agregio\\dispatch", (True, "C:\\Sources")),  # case-insensitive
                ("/ailleurs", (False, None))):
            with self.subTest(cle=cle):
                self.assertEqual(dc.repository_approval(cle, CM_B), attendu)

    def test_genre_et_configuration(self):
        self.assertIn("racine_confiance", cdb.KINDS)
        self.assertIn("'racine_confiance'", cdb.CHOICE_TABLE)
        conf = inv.host_configuration("m", CM_B)
        self.assertEqual(conf["racines_confiance"],
                         {"/h": "confirme", "/x": "exclu", "/z": "confirme",
                          "C:\\Sources": "confirme"})

    def test_choix_du_poste_et_modeles(self):
        out = inv.read_host_choice({}, {}, {}, {}, {"/h": "confirme"})
        self.assertEqual(out, [("racine_confiance", "/h", "confirme")])
        with self.assertRaises(AgoraError):
            inv.read_host_choice({}, {}, {}, {}, {"relatif": "confirme"})
        self.assertEqual(rp.ChoiceIn(machine="m", kind="trusted_root", state="confirmed",
                                    key="/h").kind, "trusted_root")
        self.assertEqual(rp.MachineChoiceIn(trusted_roots={"/h": "excluded"}).trusted_roots,
                         {"/h": "excluded"})

    def test_vue_racines_et_depots(self):
        inv_ = {"outils": [], "comptes": [], "racines": [{"chemin": "/h", "etat": "detecte"},
                                                         {"chemin": "/x", "etat": "detecte"}]}
        out = inv.inventory_by_choice(inv_, CM_B)
        self.assertEqual([(r["chemin"], r["etat"], r["confiance_nouveaux"]) for r in out["racines"]],
                         [("/h", "confirme", True), ("/x", "confirme", False)])
        inst = [installation("claude-code", [depot("a", "/h/a"), depot("non", "/h/non"),
                                             depot("autre", "/x/autre")])]
        ds = {d["cle"]: d for d in inv.host_repositories(inst, CM_B)}
        self.assertEqual((ds["/h/a"]["etat"], ds["/h/a"]["coche"], ds["/h/a"]["par_racine"]),
                         ("detecte", True, "/h"))
        self.assertEqual((ds["/h/non"]["coche"], ds["/h/non"]["par_racine"]), (False, None))
        self.assertEqual((ds["/x/autre"]["coche"], ds["/x/autre"]["par_racine"]), (False, None))
        self.assertEqual(ds["/x/oui"]["coche"], True)
        self.assertEqual(vp.repositories_to_tick(list(ds.values())), 2)

    def test_a_approuver_suit_la_racine(self):
        decl = {"etat": "confirme", "depots_detail": [depot("a", "/h/a", True),
                                                      depot("non", "/h/non", False)]}
        out = inv.approval_by_choice(decl, "claude-code", CM_B)
        self.assertEqual([d["a_approuver"] for d in out["depots_detail"]], [False, True])


# -- A: elsewhere, a spawn into a non-approved repository --------------------------------

DETAIL = (depot("a", "/h/a"), depot("autre", "/x/autre"), depot("w", "C:\\Src\\W"))


class DepotAApprouver(unittest.TestCase):
    def test_depot_non_approuve(self):
        self.assertEqual(dc.repository_to_approve("claude-code", DETAIL, "autre", "", CM_B),
                         {"depot": "autre", "cle": "/x/autre", "chemin": "/x/autre"})
        self.assertEqual(dc.repository_to_approve("cursor-agent", DETAIL, "w", "", CM_B),
                         {"depot": "w", "cle": "c:\\src\\w", "chemin": "C:\\Src\\W"})

    def test_approuve_ou_hors_perimetre(self):
        self.assertIsNone(dc.repository_to_approve("claude-code", DETAIL, "a", "", CM_B))
        self.assertIsNone(dc.repository_to_approve("zcode", DETAIL, "autre", "", CM_B))
        # repository unknown to the declaration, or without a path: the machine decides
        self.assertIsNone(dc.repository_to_approve("claude-code", DETAIL, "inconnu", "", CM_B))
        self.assertIsNone(dc.repository_to_approve(
            "claude-code", (depot("s", None),), "s", "", CM_B))

    def test_dossier_dans_un_depot_declare(self):
        self.assertEqual(dc.repository_to_approve("claude-code", DETAIL, "", "/x/autre/src", CM_B)["cle"],
                         "/x/autre")
        self.assertIsNone(dc.repository_to_approve("claude-code", DETAIL, "", "/h/a/src", CM_B))
        # outside any declared repository: the machine decides (git root)
        self.assertIsNone(dc.repository_to_approve("claude-code", DETAIL, "", "/x/neuf", CM_B))

    def test_refus_selon_l_acteur(self):
        a = {"depot": "autre", "cle": "/x/autre", "chemin": "/x/autre"}
        h = dc_refus(a, agent=False)
        self.assertEqual((h.status, h.body["error"]), (409, "depot_a_approuver"))
        self.assertEqual((h.body["machine"], h.body["outil"], h.body["depot"], h.body["cle"],
                          h.body["chemin"]), ("alien", "claude-code", "autre", "/x/autre", "/x/autre"))
        g = dc_refus(a, agent=True)
        self.assertEqual((g.status, g.body["error"]), (403, "depot_non_approuve"))


def dc_refus(a, agent):
    ll = importlib.import_module("sentinel_agora.v2.services.launch.launching")
    return ll.refusal_repository("alien", "claude-code", a, agent=agent)
