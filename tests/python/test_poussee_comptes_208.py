"""The accounts push refused with 422. The connector 0.1.125 pushes `demande`; `CompteIn`
(extra=forbid) did not know it: « comptes[n].demande : Extra inputs are not permitted ». The
tests of that feature called the service without going through the route model.

Here: the real payload of connector 0.1.125 (probe then read) passes the model, `demande`
reaches the service and takes the slot there; and each key `connector/` puts into a pushed account
is known to the model.

    ~/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_poussee_comptes_208.py
"""

import importlib
import re
import sys
import unittest
from pathlib import Path

RACINE = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(RACINE))

from pydantic import ValidationError  # noqa: E402

from sentinel_agora.v2.routes import machines  # noqa: E402
from sentinel_agora.v2.compat import routes as v3

comptes = importlib.import_module("sentinel_agora.v2.services.capabilities.accounts")

IDENT = "anthropic:6bc346c3-2dbe-40e4-9f5d-0685c7016cb2:14a8fe04-d4d2-47b0-bd9e-a20396879fe5"
PRESENTES = {"agora/account.quota.read": {"via": "api.anthropic.com/api/oauth/usage",
                                           "fiabilite": "officiel", "precision": "5h, semaine"}}


def compte_0_1_125(**champs):
    """An account as `itemsAndKeys` (connector/internal/connector/accounts.go) pushes it: the base of all
    items, then what the branch adds.
    """
    it = {"provider": "anthropic", "provider_libelle": "Anthropic", "libelle": "clara",
          "type": "abonnement", "outils": ["claude-code"], "identifiant": IDENT,
          "etat": "confirme", "contrat": 1, "presentes": PRESENTES,
          "absentes": {"agora/account.models.list": "non exposé"},
          "quotas": [], "plan": None, "erreur": None}
    it.update(champs)
    return it


SONDE = compte_0_1_125(differe=True, demande=True)
LECTURE = compte_0_1_125(quotas=[{"fenetre": "5h", "utilisation": 42.0,
                                  "remise_le": "2026-11-12T16:00:00Z"},
                                 {"fenetre": "semaine", "utilisation": 12.5, "remise_le": None}],
                         plan="max", fiabilite="officiel")


ACCOUNTS_RULE = v3.rule("PUT", machines.ACCOUNTS)
ACCOUNT_SHAPE = ACCOUNTS_RULE.request.fields["comptes"][1].item


def accounts(items):
    """An old-contract push as the adapter hands it to the route."""
    return machines.AccountsIn.model_validate(ACCOUNTS_RULE.request.to_new({"comptes": items}))


def new_names(shape, keys):
    return {shape.fields[k][0] if k in shape.fields else k for k in keys}


class ChargeDuConnecteur(unittest.TestCase):
    def test_sonde_et_lecture_acceptees(self):
        for it in (SONDE, LECTURE, compte_0_1_125(differe=True),
                   compte_0_1_125(erreur="fournisseur : trop de requêtes (429)")):
            accounts([it])

    def test_demande_arrive_au_service(self):
        """Taken into account, not merely tolerated: the service reads `demande`."""
        body = accounts([SONDE, compte_0_1_125(differe=True)])
        self.assertEqual([it["demande"] for it in machines.items_accounts(body)], [True, False])

    def test_champ_inconnu_toujours_refuse(self):
        with self.assertRaises(ValidationError):
            accounts([compte_0_1_125(inconnu=1)])

    def test_toutes_les_cles_du_poste_sont_connues(self):
        """The keys `connector/` puts in a pushed account, a window and a present capability: none must be
        refused (extra=forbid).
        """
        go = (RACINE / "connector/internal/connector/accounts.go").read_text()
        corps = go[go.index("func (c *Connector) itemsAndKeys"):go.index("func readQuotas")]
        item = corps[corps.index("item := pyjson.O("):]
        item = item[:item.index("\n\t\tq := ")]
        cles = set(re.findall(r'pyjson\.O\("([a-z_]+)"', item))
        cles |= set(re.findall(r',\s*"([a-z_]+)",', item))
        cles |= set(re.findall(r'item\.Set\("([a-z_]+)"', corps))
        self.assertIn("request", cles)
        self.assertGreaterEqual(len(cles), 16, cles)
        self.assertLessEqual(new_names(ACCOUNT_SHAPE, cles), set(machines.AccountIn.model_fields))
        fen = corps[corps.index("fen = append(fen, pyjson.O("):]
        fen = set(re.findall(r'"([a-z_]+)", (?:f\.|words\.|textOrNone)', fen[:fen.index("))")]))
        self.assertLessEqual(new_names(ACCOUNT_SHAPE.fields["quotas"][1].item, fen),
                             set(machines.WindowIn.model_fields))
        decl = (RACINE / "connector/internal/connector/declaration.go").read_text()
        fn = decl[decl.index("func ToOrderedDeclaration"):]
        fn = fn[:fn.index("\n}\n")]
        pres = set(re.findall(r'o := pyjson\.O\("([a-z_]+)"', fn))
        pres |= set(re.findall(r', "([a-z_]+)", v\[', fn))
        pres |= set(re.findall(r'o\.Set\("([a-z_]+)"', fn))
        self.assertGreaterEqual(len(pres), 3, pres)
        self.assertLessEqual(new_names(ACCOUNT_SHAPE.fields["presentes"][1].item, pres),
                             set(machines.CapabilityConnectorIn.model_fields))


if __name__ == "__main__":
    unittest.main()
