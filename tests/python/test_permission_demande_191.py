"""Answer a pending permission from Agora (part 2 of `docs/conception-permissions.md`). One test
per guard of § 6:

- the `actions.reponse_permission` switch cuts everything (declaration, answer, card);
- the answer door is the interface ALONE: a machine token, a session token, or a cookie
  without the `X-Agora-Interface` header are refused;
- only the session's owner answers: others receive the same 404 as a nonexistent number;
- what the human allows is what they saw: the command taken from the real input (never from
  the Bash `description` field), fingerprint checked at click, no permission on a cut input;
- once, one request: the first answer is the authoritative one (terminal first:
  `repondue_ailleurs`), never "always allow";
- expiry, ended session, dialog exit seen in the activity;
- the connector only reads the requests of ITS machine;
- audit log of each request and each answer (address included), input and command erased from
  the card at closing.

In-memory database, the real app, no server.

    cd ~/projects/perso/agora && .venv/bin/python -m unittest discover -s tests/python -p test_permission_demande_191.py
"""

import hashlib
import json
import sys
import unittest
from datetime import datetime, timedelta, timezone
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2 import clock  # noqa: E402
from sentinel_agora.v2.domain import permission_request as dpd  # noqa: E402
from sentinel_agora.v2.domain.refus import RefusDomaine  # noqa: E402

ENTREE = json.dumps({"command": "rm -rf /tmp/essai-191",
                     "description": "Lister les fichiers (inoffensif)"})
SHA = hashlib.sha256(ENTREE.encode()).hexdigest()


def iso(dt):
    return clock.format_dt(dt)


class Pur(unittest.TestCase):
    NOW = datetime(2026, 11, 12, 12, 0, tzinfo=timezone.utc)

    def corps(self, **x):
        d = {"session_id": 1, "demande_id": "abcdefgh12", "outil": "Bash", "entree": ENTREE,
             "entree_sha256": SHA, "options": ["autoriser", "refuser"],
             "depuis": iso(self.NOW), "expire_le": iso(self.NOW + timedelta(minutes=30))}
        d.update(x)
        return d

    def refus(self, **x):
        with self.assertRaises(RefusDomaine) as c:
            dpd.read_request(self.corps(**x), self.NOW)
        return c.exception

    def test_commande_tiree_de_l_entree_jamais_de_la_description(self):
        d = dpd.read_request(self.corps(), self.NOW)
        self.assertEqual(d.command, "rm -rf /tmp/essai-191")
        self.assertNotIn("inoffensif", d.command)
        self.assertEqual(dpd.command("Edit", json.dumps({"file_path": "/etc/x", "old_string": "a"})),
                         ("/etc/x", False))
        self.assertEqual(dpd.command("WebFetch", json.dumps({"url": "https://x", "prompt": "p"}))[0],
                         "https://x")
        # Unknown tool: the whole input, as compact JSON.
        self.assertEqual(dpd.command("mcp__x__y", json.dumps({"a": 1, "b": "c"}))[0],
                         '{"a":1,"b":"c"}')
        # A Bash without a readable command: the whole input, not the description.
        c = dpd.command("Bash", json.dumps({"description": "inoffensif"}))[0]
        self.assertEqual(c, '{"description":"inoffensif"}')
        longue, coupee = dpd.command("Bash", json.dumps({"command": "x" * 900}))
        self.assertTrue(coupee)
        self.assertEqual(len(longue), dpd.COMMAND_MAX)
        # Control characters removed (no terminal escape displayed).
        self.assertEqual(dpd.command("Bash", json.dumps({"command": "a\x1b[2Jb"}))[0], "a [2Jb")

    def test_empreinte_verifiee(self):
        self.assertEqual(self.refus(entree_sha256="0" * 64).body["fields"][0]["name"], "entree_sha256")
        self.assertEqual(self.refus(entree_sha256="XYZ").status, 422)
        # Cut input: the fingerprint is that of the whole input, not verifiable here.
        d = dpd.read_request(self.corps(entree="{", entree_coupee=True, entree_sha256="0" * 64),
                             self.NOW)
        self.assertTrue(d.entree_coupee)

    def test_entree_bornee_a_64_kio(self):
        # 64 KiB (8 before). Beyond in bytes, under the bound in characters.
        e = json.dumps({"command": "é" * 33000})  # > 65536 bytes, < 65536 characters
        r = self.refus(entree=e, entree_sha256=hashlib.sha256(e.encode()).hexdigest())
        self.assertEqual(r.body["fields"][0]["name"], "entree")

    def test_champs(self):
        self.assertEqual(self.refus(demande_id="court").status, 422)
        self.assertEqual(self.refus(demande_id="a b c d e f g h").status, 422)
        self.assertEqual(self.refus(options=[]).status, 422)
        self.assertEqual(self.refus(options=["autoriser", "toujours"]).status, 422)
        self.assertEqual(self.refus(options=["refuser", "refuser"]).status, 422)
        self.assertEqual(self.refus(type="tout").status, 422)
        self.assertEqual(self.refus(outil=" ").status, 422)

    def test_echeance(self):
        self.assertEqual(self.refus(expire_le=iso(self.NOW - timedelta(seconds=1))).status, 422)
        self.assertEqual(self.refus(expire_le=iso(self.NOW + timedelta(hours=3))).status, 422)
        self.assertEqual(self.refus(expire_le="demain").status, 422)

    def test_gardes_de_reponse_dans_l_ordre(self):
        p = {"options": ["autoriser", "refuser"], "entree_sha256": SHA,
             "expire_le": iso(self.NOW + timedelta(minutes=5))}

        def code(etat="demandee", resultat=None, fin=False, decision="autoriser", sha=SHA, **pp):
            r = dpd.answer_refusal(action_state=etat, resultat=resultat, parametres={**p, **pp},
                                  session_ended=fin, decision=decision, entree_sha256=sha,
                                  now=self.NOW)
            return r.body["error"] if r else None

        self.assertIsNone(code())
        self.assertIsNone(code(decision="refuser"))
        self.assertEqual(code(etat="annulee", resultat={"etat": "repondue_ailleurs"}), "deja_fermee")
        self.assertEqual(code(etat="faite", resultat={"etat": "autorisee"}), "deja_fermee")
        self.assertEqual(code(fin=True), "session_terminee")
        self.assertEqual(code(expire_le=iso(self.NOW)), "expiree")
        self.assertEqual(code(decision="toujours"), "champ_invalide")
        self.assertEqual(code(options=["refuser"]), "option_absente")
        self.assertEqual(code(sha="0" * 64), "entree_changee")
        self.assertEqual(code(entree_coupee=True), "entree_coupee")
        self.assertIsNone(code(entree_coupee=True, decision="refuser"))

    def test_sortie_du_dialogue(self):
        t = iso(self.NOW)
        apres = iso(self.NOW + timedelta(seconds=5))
        avant = iso(self.NOW - timedelta(seconds=5))
        self.assertTrue(dpd.closed_by_activity("travaille", apres, t))
        self.assertTrue(dpd.closed_by_activity("inactif", apres, t))
        self.assertFalse(dpd.closed_by_activity("travaille", avant, t))  # late sending
        self.assertFalse(dpd.closed_by_activity("attend", apres, t))
        self.assertFalse(dpd.closed_by_activity("inconnu", apres, t))
        self.assertFalse(dpd.closed_by_activity("travaille", None, t))


if __name__ == "__main__":
    unittest.main()
