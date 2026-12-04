"""The user's confirmation and the global accounts, on the Agora side.

- account keys (stable provider identifier, otherwise account local to the machine) and
  refused identifiers;
- account merging (machines, windows: the freshest wins);
- the user's choices: what they bound on the Agora side (gestures, roots, browser) and the
  configuration served to the connector;
- the view of an account: never its key nor the provider's identifier.

Instant unit tests: neither database, nor server, nor network. What the connector does with
the choices (the confirmation comes back down) and the Z.ai identifier belong to the Go
client.
"""

import json
import unittest

from sentinel_agora.v2.db import capabilities as cdb
from sentinel_agora.v2.domain import capabilities as dc
from sentinel_agora.v2.services import capabilities as svc

SPAWN, TERM, LISTE, BROWSE = ("agora/host.session.spawn", "agora/session.terminate",
                              "agora/host.sessions.list", "agora/host.fs.browse")
CAPS_INST = (SPAWN, TERM, LISTE)
ANTH = "anthropic:6bc3aaaa-bbbb-4ccc-8ddd-eeeeffff0000:14a8aaaa-bbbb-4ccc-8ddd-eeeeffff1111"


def _q(compte_id, fenetre, util, quand, machine=None, source=None):
    return {"compte_id": compte_id, "fenetre": fenetre, "utilisation": util, "remise_le": None,
            "mesure_le": quand, "source": source or f"{machine or 'sentinel'} : lecture",
            "fiabilite": "observe", "machine": machine}


class Cles(unittest.TestCase):
    def test_locale_et_identifiee(self):
        self.assertEqual(cdb.local_key("zai", "thinkpad"), "zai:machine:thinkpad")
        self.assertEqual(cdb.local_machine("zai:machine:thinkpad"), "thinkpad")
        self.assertIsNone(cdb.local_machine(ANTH))
        self.assertIsNone(cdb.local_machine(None))
        self.assertEqual(cdb.account_key("anthropic", ANTH, "sentinel"), ANTH)
        self.assertEqual(cdb.account_key("zai", None, "sentinel"), "zai:machine:sentinel")

    def test_identifiants_refuses(self):
        """A connector never pushes the shape of a local account (Agora sets it) nor another
        provider's identifier.
        """
        self.assertIsNone(cdb.refused_identifier("anthropic", ANTH))
        self.assertIsNone(cdb.refused_identifier("zai", None))
        self.assertIn("reserve", cdb.refused_identifier("zai", "zai:machine:autre-poste"))
        self.assertIn("reserve", cdb.refused_identifier("zai", "zai:ancien:3"))
        self.assertIsNotNone(cdb.refused_identifier("zai", ANTH))
        self.assertIsNotNone(cdb.refused_identifier("zai", "zai"))
        self.assertIsNotNone(cdb.refused_identifier("zai", "zai:a b"))


class Fusion(unittest.TestCase):
    def test_postes_le_plus_recent(self):
        a = {"sentinel": {"vu_le": "2026-10-01T10:00:00Z", "outils": ["zcode"]}}
        b = {"sentinel": {"vu_le": "2026-10-01T09:00:00Z"}, "thinkpad": {"vu_le": "x"}}
        out = cdb.merge_hosts(a, b)
        self.assertEqual(out["sentinel"]["outils"], ["zcode"])
        self.assertIn("thinkpad", out)

    def test_quotas_la_plus_fraiche_avec_sa_machine(self):
        cible = [_q(1, "5h", 30.0, "2026-10-01T10:00:00Z", "sentinel"),
                 _q(1, "semaine", 50.0, "2026-10-01T11:00:00Z", "sentinel")]
        source = [_q(2, "5h", 31.0, "2026-10-01T10:05:00Z", "thinkpad"),
                  _q(2, "semaine", 49.0, "2026-10-01T10:00:00Z", "thinkpad")]
        out = {q["fenetre"]: q for q in cdb.merge_quotas(cible, source)}
        self.assertEqual((out["5h"]["utilisation"], out["5h"]["machine"]), (31.0, "thinkpad"))
        self.assertEqual((out["semaine"]["utilisation"], out["semaine"]["machine"]),
                         (50.0, "sentinel"))


class Bornes(unittest.TestCase):
    """What a choice of the user bounds on the Agora side, even before the connector redeclares."""

    DECL = {"contrat": 1, "outil": "claude-code", "etat": "confirme",
            "presentes": {SPAWN: {"via": "claude --bg"}, TERM: {"via": "claude stop"},
                          LISTE: {"via": "registre"}},
            "absentes": {}, "depots": ["alpha"], "depots_detail": [{"nom": "alpha"}]}

    def test_confirme_detecte_exclu(self):
        self.assertEqual(svc.bound_installation(self.DECL, "confirme", CAPS_INST)["presentes"],
                         self.DECL["presentes"])
        d = svc.bound_installation(self.DECL, "detecte", CAPS_INST)
        self.assertEqual(set(d["presentes"]), {LISTE}, "lire n'est pas un geste")
        self.assertEqual(d["absentes"][SPAWN], svc.REASON_TO_CONFIRM)
        self.assertEqual(d["etat"], "detecte")
        x = svc.bound_installation(self.DECL, "exclu", CAPS_INST)
        self.assertEqual(x["presentes"], {})
        self.assertEqual(set(x["absentes"]), set(CAPS_INST))
        self.assertEqual((x["depots"], x["depots_detail"]), ([], []))
        a = svc.bound_installation(self.DECL, "absent", CAPS_INST)
        self.assertEqual(a["absentes"][SPAWN], svc.REASON_ABSENT)
        self.assertEqual(self.DECL["presentes"][SPAWN], {"via": "claude --bg"}, "pas modifie en place")

    def test_machine_seules_les_racines_confirmees(self):
        decl = {"presentes": {BROWSE: {"via": "x"}}, "absentes": {},
                "racines": ["/home/alice", "/srv"],
                "inventaire": {"outils": [{"outil": "zcode", "etat": "confirme"}],
                               "racines": [{"chemin": "/home/alice", "etat": "confirme"}],
                               "comptes": []}}
        choix = {"racine": {"/srv": "confirme", "/home/alice": "exclu"}}
        m = svc.bound_machine(decl, choix)
        self.assertEqual(m["racines"], ["/srv"])
        self.assertIn(BROWSE, m["presentes"])
        self.assertEqual(m["inventaire"]["racines"][0]["etat"], "exclu")
        self.assertEqual(m["inventaire"]["outils"][0]["etat"], "detecte", "le choix, pas le poste")
        rien = svc.bound_machine(decl, {})
        self.assertEqual(rien["racines"], [])
        self.assertEqual(rien["absentes"][BROWSE], dc.REASON_ROOTS)

    def test_un_connecteur_en_retard_ne_peut_rien_offrir_de_plus(self):
        """The connector believes Claude Code confirmed (choice not re-read yet): Agora writes the
        user's state, and the gesture is not offered.
        """
        corps = {"installations": [dict(self.DECL)], "racines": ["/home/alice"],
                 "machine": {"presentes": {BROWSE: {"via": "x"}}, "absentes": {}},
                 "inventaire": {"outils": [{"outil": "claude-code", "etat": "confirme"}],
                                "racines": [{"chemin": "/home/alice", "etat": "confirme"}]}}
        out = svc.bound_host_body(corps, {}, CAPS_INST)
        self.assertEqual(out["installations"][0]["etat"], "detecte")
        self.assertNotIn(SPAWN, out["installations"][0]["presentes"])
        self.assertEqual(out["racines"], [])
        self.assertNotIn(BROWSE, out["machine"]["presentes"])
        self.assertEqual(out["inventaire"]["outils"][0]["etat"], "detecte")
        ok = svc.bound_host_body(corps, {"outil": {"claude-code": "confirme"},
                                            "racine": {"/home/alice": "confirme"}}, CAPS_INST)
        self.assertIn(SPAWN, ok["installations"][0]["presentes"])
        self.assertEqual(ok["racines"], ["/home/alice"])
        sans_machine = svc.bound_host_body({**corps, "machine": None}, {}, CAPS_INST)
        self.assertIsNone(sans_machine["machine"], "un ancien connecteur sans « machine »")

    def test_depots_sous_une_racine_non_confirmee(self):
        """An older connector declares the repositories found under all its roots: only those of a
        confirmed root remain (and those of past sessions or of the configuration).
        """
        depots = [{"nom": "a", "chemin": "/home/alice/a", "source": "racine"},
                  {"nom": "b", "chemin": "/srv/b", "source": "racine"},
                  {"nom": "c", "chemin": "/opt/c", "source": "session"}, "ancien-nom"]
        corps = {"installations": [{**self.DECL, "depots": depots}], "racines": [],
                 "machine": None, "inventaire": None}
        out = svc.bound_host_body(corps, {"outil": {"claude-code": "confirme"},
                                             "racine": {"/srv": "confirme"}}, CAPS_INST)
        self.assertEqual([d if isinstance(d, str) else d["nom"]
                          for d in out["installations"][0]["depots"]], ["b", "c", "ancien-nom"])
        self.assertTrue(svc.under_a_root("/srv", ["/srv"]))
        self.assertFalse(svc.under_a_root("/srvx/a", ["/srv"]))

    def test_compte_exclu_ne_rattache_plus_de_session(self):
        comptes = {1: {"id": 1, "cle": ANTH, "capacites": {"postes": {
            "sentinel": {"outils": ["claude-code"], "vu_le": "2026-10-01T10:00:00Z",
                         "cle": ANTH}}}}}
        noms = {"sentinel": 2}
        vus = {i: svc.account_by_choice(c, {}, noms) for i, c in comptes.items()}
        self.assertEqual(svc.account_by_host(vus, "sentinel", "claude-code")["id"], 1)
        exclus = {i: svc.account_by_choice(c, {2: {"compte": {ANTH: "exclu"}}}, noms)
                  for i, c in comptes.items()}
        self.assertIsNone(svc.account_by_host(exclus, "sentinel", "claude-code"))
        self.assertEqual(comptes[1]["capacites"]["postes"]["sentinel"].get("etat"), None,
                         "pas modifie en place")

    def test_a_confirmer(self):
        inv = {"outils": [{"outil": "claude-code", "etat": "confirme", "installe": True},
                          {"outil": "zcode", "etat": "detecte", "installe": True},
                          {"outil": "codex", "etat": "detecte", "installe": False}],
               "racines": [{"chemin": "/home/alice", "etat": "detecte"}]}
        comptes = [{"capacites": {"postes": {"sentinel": {"etat": "detecte"}}}},
                   {"capacites": {"postes": {"sentinel": {"etat": "exclu"}}}}]
        self.assertEqual(svc.to_confirm(inv, comptes, "sentinel"), 3)
        self.assertEqual(svc.to_confirm(inv, comptes, "sentinel", ["zcode"]), 2,
                         "un outil plus declare n'attend rien")


class VueDuCompte(unittest.TestCase):
    def test_local_rattache_sans_cle_ni_identifiant(self):
        c = {"id": 3, "provider": "zai", "libelle": "GLM Coding Plan", "type": "abonnement",
             "cree_le": "x", "cle": "zai:machine:sentinel",
             "capacites": {"identifiant": None, "presentes": {svc.QUOTA: {"via": "v"}},
                           "absentes": {}, "plan": "max",
                           "postes": {"sentinel": {"outils": ["zcode"], "cle": "zai:machine:sentinel",
                                                   "etat": "confirme", "vu_le": "t"},
                                      "thinkpad": {"outils": ["zcode"],
                                                   "cle": "zai:machine:thinkpad", "vu_le": "t"}}}}
        alias = [{"cle": "zai:machine:thinkpad", "compte_id": 3, "machine": "thinkpad",
                  "pose_le": "t", "pose_par": "Clara"},
                 {"cle": "zai:machine:autre", "compte_id": 9, "machine": "autre",
                  "pose_le": "t", "pose_par": "Clara"}]
        v = svc.account_view(c, [_q(3, "5h", 1.0, "t", "thinkpad")], alias)
        self.assertEqual(v["local_a"], "sentinel")
        self.assertFalse(v["identifiant_stable"])
        self.assertEqual(v["rattaches"], [{"machine": "thinkpad", "pose_le": "t",
                                           "pose_par": "Clara"}])
        self.assertEqual({p["machine"]: (p["etat"], p["rattache"]) for p in v["postes"]},
                         {"sentinel": ("confirme", False), "thinkpad": ("detecte", True)})
        self.assertEqual(v["quotas"][0]["machine"], "thinkpad")
        self.assertNotIn("compte_id", v["quotas"][0])
        tout = json.dumps(v)
        self.assertNotIn("zai:machine", tout, "la cle ne sort pas de la vue")

    def test_identifie_l_identifiant_ne_sort_pas(self):
        c = {"id": 1, "provider": "anthropic", "libelle": "Claude", "type": "abonnement",
             "cree_le": "x", "cle": ANTH,
             "capacites": {"identifiant": ANTH, "postes": {"sentinel": {"cle": ANTH}}}}
        v = svc.account_view(c, [], [])
        self.assertTrue(v["identifiant_stable"])
        self.assertNotIn("6bc3aaaa", json.dumps(v))


if __name__ == "__main__":
    unittest.main()
