"""The served version told to the connector in its actions long poll: pure decision
(`domain.client.a_dire`): nothing published, declared version identical, or publication first
for other machines: nothing to say; different (in either direction, a rollback to operate is
legitimate) and open to the machine: to be said.

Pure unit test, neither database nor server.
"""

import unittest

from sentinel_agora.v2.domain import client


class ADire(unittest.TestCase):

    def test_differente(self):
        self.assertEqual(client.to_say({"version": "0.1.92"}, "0.1.91", "sentinel"), "0.1.92")

    def test_plus_ancienne_servie(self):
        # `agora-publier courante` goes backwards: the machine must learn it as fast as a new version.
        self.assertEqual(client.to_say({"version": "0.1.90"}, "0.1.92", "sentinel"), "0.1.90")

    def test_identique(self):
        self.assertIsNone(client.to_say({"version": "0.1.92"}, "0.1.92", "sentinel"))

    def test_identique_de_blancs_pres(self):
        self.assertIsNone(client.to_say({"version": "0.1.92"}, " 0.1.92 ", "sentinel"))

    def test_rien_de_publie(self):
        self.assertIsNone(client.to_say(None, "0.1.91", "sentinel"))
        self.assertIsNone(client.to_say({}, "0.1.91", "sentinel"))

    def test_version_illisible(self):
        self.assertIsNone(client.to_say({"version": ""}, "0.1.91", "sentinel"))
        self.assertIsNone(client.to_say({"version": 42}, "0.1.91", "sentinel"))

    def test_machine_hors_staging(self):
        m = {"version": "0.1.92", "machines": ["sentinel"]}
        self.assertEqual(client.to_say(m, "0.1.91", "sentinel"), "0.1.92")
        self.assertIsNone(client.to_say(m, "0.1.91", "alien"))

    def test_version_declaree_absente(self):
        # A machine that declared nothing readable: an advice to check is better than nothing.
        self.assertEqual(client.to_say({"version": "0.1.92"}, None, "sentinel"), "0.1.92")


if __name__ == "__main__":
    unittest.main()
