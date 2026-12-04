"""A machine's tool accounts are those of the machine's OWNER (part S3, K5 and m9). Two users
each have a « laptop » machine; the choice, the state computation and a session's account of
one never touch the other's account.

Pure unit tests: neither database nor server.
"""

import unittest

from sentinel_agora.v2.db.capabilities.choices import host_accounts
from sentinel_agora.v2.services.capabilities.effective import (
    account_by_host, machines_by_name_and_owner)
from sentinel_agora.v2.services.capabilities.inventory import account_by_choice

A, B = 1, 2
CLE = "anthropic:machine:laptop"


def _decl(vu="2026-10-01T10:00:00Z"):
    return {"postes": {"laptop": {"outils": ["claude-code"], "vu_le": vu, "cle": CLE}}}


class ComptesDuPoste(unittest.TestCase):
    LIGNES = [(10, A, _decl()), (20, B, _decl()), (30, B, {"postes": {"autre": {}}}),
              (40, None, _decl()), (50, B, None)]

    def test_seuls_les_comptes_du_proprietaire_qui_consomment_le_poste(self):
        self.assertEqual(set(host_accounts(self.LIGNES, B, "laptop")), {20})
        self.assertEqual(set(host_accounts(self.LIGNES, A, "laptop")), {10})

    def test_proprietaire_inconnu_ou_nom_absent_ne_rend_rien(self):
        self.assertEqual(host_accounts(self.LIGNES, None, "laptop"), {})
        self.assertEqual(host_accounts(self.LIGNES, 99, "laptop"), {})
        self.assertEqual(host_accounts(self.LIGNES, B, None), {})


class EtatParProprietaire(unittest.TestCase):
    MACHINES = [{"id": 1, "name": "laptop", "proprietaire": A},
                {"id": 2, "name": "laptop", "proprietaire": B}]

    def test_noms_par_proprietaire(self):
        noms = machines_by_name_and_owner(self.MACHINES)
        self.assertEqual(noms[A], {"laptop": 1})
        self.assertEqual(noms[B], {"laptop": 2})

    def test_exclu_de_b_laisse_le_compte_de_a(self):
        noms = machines_by_name_and_owner(self.MACHINES)
        choix = {2: {"compte": {CLE: "exclu"}}}
        compte_a = {"id": 10, "cle": CLE, "proprietaire": A, "capacites": _decl()}
        compte_b = {"id": 20, "cle": CLE, "proprietaire": B, "capacites": _decl()}
        va = account_by_choice(compte_a, choix, noms[A])
        vb = account_by_choice(compte_b, choix, noms[B])
        self.assertNotEqual(va["capacites"]["postes"]["laptop"]["etat"], "exclu")
        self.assertEqual(vb["capacites"]["postes"]["laptop"]["etat"], "exclu")


class CompteDeLaSession(unittest.TestCase):
    COMPTES = {10: {"id": 10, "proprietaire": A, "capacites": _decl("2026-10-01T10:00:00Z")},
               20: {"id": 20, "proprietaire": B, "capacites": _decl("2026-10-02T10:00:00Z")}}

    def test_la_session_de_a_ne_prend_pas_le_compte_de_b(self):
        # B has the most recently seen account: without a filter, A would get it.
        self.assertEqual(account_by_host(self.COMPTES, "laptop", "claude-code",
                                          proprietaire=A)["id"], 10)
        self.assertEqual(account_by_host(self.COMPTES, "laptop", "claude-code",
                                          proprietaire=B)["id"], 20)

    def test_proprietaire_inconnu_ne_prend_rien(self):
        self.assertIsNone(account_by_host(self.COMPTES, "laptop", "claude-code",
                                           proprietaire=None))


if __name__ == "__main__":
    unittest.main()
