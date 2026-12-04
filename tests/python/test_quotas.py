"""Account quotas on the Agora side: reliability, set windows, attachment of a session to its
account. PURE tests: neither database, nor server, nor network. Reading the providers belongs
to the Go client (`connector/internal/fournisseurs`).
"""

import unittest

from sentinel_agora.v2 import clock
from sentinel_agora.v2.domain import capabilities as dc
from sentinel_agora.v2.services import capabilities as svc


class Fiabilite(unittest.TestCase):
    def test_le_poste_abaisse_jamais_ne_rehausse(self):
        self.assertEqual(svc.reliability_min("observe", None), "observe")
        self.assertEqual(svc.reliability_min("observe", "suppose"), "suppose")
        self.assertEqual(svc.reliability_min("observe", "officiel"), "observe")
        self.assertEqual(svc.reliability_min(None, "n'importe"), "suppose")

    def test_fenetres_a_poser_source_et_remise(self):
        cap = dc.Capability(id=svc.QUOTA, via="oauth usage", fiabilite="observe")
        q = svc.windows_to_set(cap, "sentinel", [
            {"fenetre": "5h", "utilisation": 12.0, "remise_le": "2026-10-01T18:00:00+02:00"},
            {"fenetre": "semaine", "utilisation": 3.0, "remise_le": "demain"}], None)
        self.assertEqual(q[0]["remise_le"], "2026-10-01T16:00:00.000000Z")
        self.assertIsNone(q[1]["remise_le"])
        self.assertEqual(q[0]["source"], "sentinel : oauth usage")
        self.assertEqual(q[0]["scope"], "")
        self.assertEqual({x["fiabilite"] for x in q}, {"observe"})

    def test_windows_to_set_preserves_normalized_scope(self):
        cap = dc.Capability(id=svc.QUOTA, via="agy", fiabilite="observe")
        q = svc.windows_to_set(cap, "sentinel", [
            {"scope": " Fable ", "fenetre": "semaine", "utilisation": 35.0},
            {"fenetre": "semaine", "utilisation": 74.0}], None)
        self.assertEqual([x["scope"] for x in q], ["fable", ""])


class ScopedQuotasAndPurge(unittest.TestCase):
    def test_normalize_scope_and_merge_quotas_separate_scopes(self):
        self.assertEqual(dc.normalize_scope(None), "")
        self.assertEqual(dc.normalize_scope("  Claude-GPT "), "claude-gpt")
        merged = dc.merge_quotas(
            [{"scope": "gemini", "fenetre": "5h", "utilisation": 1.0, "mesure_le": "2026-11-28T14:00:00Z"}],
            [{"scope": "claude-gpt", "fenetre": "5h", "utilisation": 0.0, "mesure_le": "2026-11-28T14:00:00Z"},
             {"scope": "gemini", "fenetre": "5h", "utilisation": 5.0, "mesure_le": "2026-11-28T14:10:00Z"}])
        self.assertEqual(len(merged), 2)
        by_scope = {q["scope"]: q["utilisation"] for q in merged}
        self.assertEqual(by_scope, {"claude-gpt": 0.0, "gemini": 5.0})

    def test_quotas_to_purge_removes_expired_or_stale_absent_limits_only(self):
        now = clock.parse("2026-11-28T15:00:00Z")
        existing = [
            # Still served: keep.
            {"scope": "", "fenetre": "semaine", "remise_le": "2026-12-03T05:00:00Z", "mesure_le": "2026-11-28T15:00:00Z"},
            # Absent and reset already passed: purge immediately.
            {"scope": "", "fenetre": "5h", "remise_le": "2026-10-31T10:30:00Z", "mesure_le": "2026-11-28T14:50:00Z"},
            # Absent, no reset date, older than 6 h: purge.
            {"scope": "legacy", "fenetre": "semaine", "remise_le": None, "mesure_le": "2026-11-28T08:00:00Z"},
            # Absent, future reset and measured 2 h ago (within 6 h grace): keep.
            {"scope": "fable", "fenetre": "semaine", "remise_le": "2026-12-03T05:00:00Z", "mesure_le": "2026-11-28T13:00:00Z"},
        ]
        received = [{"scope": "", "fenetre": "semaine"}]
        self.assertEqual(dc.quotas_to_purge(existing, received, now), [("", "5h"), ("legacy", "semaine")])
        # Empty read (failed/deferred) never purges anything.
        self.assertEqual(dc.quotas_to_purge(existing, [], now), [])


class RattachementSession(unittest.TestCase):
    COMPTES = {
        1: {"id": 1, "capacites": {"postes": {"sentinel": {"outils": ["claude-code"],
                                                           "vu_le": "2026-10-01T10:00:00Z"}}}},
        2: {"id": 2, "capacites": {"postes": {"sentinel": {"outils": ["zcode"],
                                                           "vu_le": "2026-10-01T10:00:00Z"}}}},
        3: {"id": 3, "capacites": {"postes": {"sentinel": {"outils": ["claude-code"],
                                                           "vu_le": "2026-10-01T11:00:00Z"}}}},
        4: {"id": 4, "capacites": None},
    }

    def test_vue_sans_l_identifiant(self):
        """the view says whether the account has a stable identifier, without showing it (it is the key of
        the global account, part 2).
        """
        c = {"id": 1, "provider": "anthropic", "libelle": "Claude", "type": "abonnement",
             "cree_le": "2026-10-01T20:00:00Z", "cle": "anthropic:o:c",
             "capacites": {"contrat": 1, "identifiant": "anthropic:o:c",
                           "presentes": {svc.QUOTA: {"via": "x"}}, "absentes": {},
                           "postes": {"sentinel": {"outils": ["claude-code"], "cle": "anthropic:o:c",
                                                   "etat": "confirme"}}}}
        v = svc.account_view(c, [])
        self.assertTrue(v["identifiant_stable"])
        self.assertIsNone(v["local_a"])
        self.assertNotIn("anthropic:o:c", str(v))
        self.assertEqual(v["quota_lisible"], {"etat": "oui", "raison": None})

    def test_par_poste_et_outil_le_plus_recent(self):
        self.assertEqual(svc.account_by_host(self.COMPTES, "sentinel", "claude-code")["id"], 3)
        self.assertEqual(svc.account_by_host(self.COMPTES, "sentinel", "zcode")["id"], 2)

    def test_autre_poste_ou_outil_absent(self):
        self.assertIsNone(svc.account_by_host(self.COMPTES, "alien", "claude-code"))
        self.assertIsNone(svc.account_by_host(self.COMPTES, "sentinel", "codex"))
        self.assertIsNone(svc.account_by_host(self.COMPTES, None, "zcode"))


if __name__ == "__main__":
    unittest.main()
