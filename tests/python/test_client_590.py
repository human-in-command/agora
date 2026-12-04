"""A departure without a reason coming from a connector older than 0.1.45, or of unknown
version, is accepted with the reason « (client à mettre à jour) ». A recent connector without
a reason remains refused.

Pure unit test: version comparison (`domain.client.anterieur`) and accept/refuse decision
(`domain.leave.raison_du_client`). Neither database nor server.
"""

import inspect
import unittest

from sentinel_agora.v2.domain import client
from sentinel_agora.v2.domain import leave as dq
from sentinel_agora.v2.domain.refus import RefusDomaine
from sentinel_agora.v2.services.thread_actions import composition


class Anterieur(unittest.TestCase):

    def test_strictement_plus_ancien(self):
        self.assertTrue(client.earlier("0.1.44", "0.1.45"))
        self.assertTrue(client.earlier("0.1.9", "0.1.10"))  # numeric, not lexical
        self.assertFalse(client.earlier("0.1.45", "0.1.45"))
        self.assertFalse(client.earlier("0.1.48", "0.1.45"))
        self.assertFalse(client.earlier("0.2.0", "0.1.99"))
        self.assertFalse(client.earlier("1.0.0", "0.9.9"))

    def test_preversion_precede_sa_version(self):
        self.assertTrue(client.earlier("0.1.45-essai.1", "0.1.45"))
        self.assertFalse(client.earlier("0.1.45", "0.1.45-essai.1"))
        self.assertTrue(client.earlier("0.1.39-a", "0.1.39-b"))

    def test_inconnue(self):
        for v in (None, "", "   ", "dev", "0.1", "v0.1.44"):
            self.assertIsNone(client.earlier(v, "0.1.45"), v)

    def test_seuil_illisible(self):
        with self.assertRaises(ValueError):
            client.earlier("0.1.44", "dev")


class VersionDeclaree(unittest.TestCase):

    def test_lue(self):
        self.assertEqual(
            client.declared_version({"connecteur": {"version": " 0.1.44 "}}), "0.1.44")

    def test_absente(self):
        for decl in (None, {}, {"connecteur": {}}, {"connecteur": {"version": None}},
                     {"connecteur": {"version": "  "}}, {"connecteur": "0.1.44"}):
            self.assertIsNone(client.declared_version(decl), decl)


class Decision(unittest.TestCase):

    def _refus(self, version):
        with self.assertRaises(RefusDomaine) as c:
            dq.client_reason(None, version)
        return c.exception

    def test_ancien_ou_inconnu_sans_raison(self):
        for v in ("0.1.44", "0.1.45-essai.1", None, "", "dev"):
            self.assertEqual(dq.client_reason(None, v), dq.OLD_CLIENT_REASON, v)
            self.assertEqual(dq.client_reason("   ", v), dq.OLD_CLIENT_REASON, v)

    def test_recent_sans_raison_refuse(self):
        for v in ("0.1.45", "0.1.48", "1.0.0"):
            e = self._refus(v)
            self.assertEqual((e.status, e.body["error"]), (422, "raison_requise"), v)

    def test_une_raison_donnee_passe(self):
        for v in ("0.1.44", "0.1.48", None):
            self.assertEqual(dq.client_reason("  ma part est faite  ", v),
                             "ma part est faite", v)

    def test_une_raison_invalide_reste_refusee(self):
        with self.assertRaises(RefusDomaine) as c:
            dq.client_reason("x" * 201, "0.1.44")
        self.assertEqual(c.exception.body["error"], "champ_invalide")

    def test_le_service_s_en_sert_pour_un_agent(self):
        src = inspect.getsource(composition.leave)
        self.assertIn("client_reason", src)
        self.assertIn("declared_version", src)


if __name__ == "__main__":
    unittest.main()
