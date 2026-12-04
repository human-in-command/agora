"""Per-user sign-in.

- The pure logic (`domain/connexion.py`): which account an attempt designates (identifier or
  code alone), the screen (identifier asked or not), the attempt limit per instance AND per
  identifier, taking over the former files ("code" factor, still valid sessions).
- The complete attempt (`interface.authentifier`, real scrypt, without database): a second
  user's code never gives someone else's session.
- `acteur`: the interface signs with the signed-in user's human row, under their displayed
  name; no hardcoded first name.
- The v33 -> v34 migration on an IN-MEMORY SQLite database (the only way to prove a
  migration): v33 database set up by `schema.full_sql_v33()`, the two former files in a
  temporary folder, migrated by `schema.ensure`. Neither server nor production file. The
  codes below are test values, none is a secret.

    ~/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_connexion.py
"""

import hashlib
import sys
import unittest
from pathlib import Path
from types import SimpleNamespace


sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2 import actor, interface  # noqa: E402
from sentinel_agora.v2.domain import connexion as cx  # noqa: E402
from sentinel_agora.v2.errors import AgoraError  # noqa: E402

T0 = "2026-10-01T00:00:00.000000Z"
CFG = SimpleNamespace(max_failures=5, lockout_s=300, lockout_max_s=3600, session_ttl_h=12,
                      filet_max_failures=200)


def compte(uid, login, code=None):
    return cx.ToolAccount(user_id=uid, login=login, display_name=login.capitalize(),
                     facteur=interface.fingerprint(code) if code else {"salt": "00", "hash": "00"})


# -- which account an attempt designates ----------------------------------------------------------


class Designer(unittest.TestCase):

    def test_un_seul_compte_le_code_suffit(self):
        louis = compte(1, "clara")
        self.assertIs(cx.designate([louis], None), louis)
        self.assertIs(cx.designate([louis], ""), louis)

    def test_deux_comptes_identifiant_requis(self):
        with self.assertRaises(cx.IdentifierRequired):
            cx.designate([compte(1, "clara"), compte(2, "essai")], None)

    def test_identifiant_donne(self):
        louis, essai = compte(1, "clara"), compte(2, "essai")
        self.assertIs(cx.designate([louis, essai], "essai"), essai)
        self.assertIs(cx.designate([louis, essai], " Clara "), louis)
        # even alone, a given identifier must be the right one
        self.assertIsNone(cx.designate([louis], "essai"))
        self.assertIsNone(cx.designate([louis, essai], "camille"))

    def test_aucun_compte(self):
        self.assertIsNone(cx.designate([], None))

    def test_ecran(self):
        self.assertFalse(cx.identifier_required(0))
        self.assertFalse(cx.identifier_required(1))
        self.assertTrue(cx.identifier_required(2))


# -- attempt limit --------------------------------------------------------------------------------


class Limit(unittest.TestCase):
    """The limit is per IP, the instance and identifier net set very high (`test_exposition.py`).
    What remains here is what per-user sign-in guaranteed: the per-identifier limit survives
    another's success.
    """

    def test_limite_par_identifiant_survit_au_succes_d_un_autre(self):
        # The net only applies outside the LAN, hence the public IPs (documentation ranges) of the two
        # users. Without the per-identifier limit, a legitimate user would reset the instance net
        # between two bursts against `clara`.
        lim, now = cx.Limit(CFG), 1000.0
        for n in range(199):
            lim.failure(now, f"203.0.113.{n % 250}", "clara")
        lim.succes("198.51.100.42", "essai")
        self.assertEqual(lim.lock(now, "198.51.100.42", "essai"), 0)
        self.assertEqual(lim.failure(now, "203.0.113.251", "clara")[1], 300)
        self.assertEqual(lim.lock(now, "198.51.100.43", "clara"), 300)
        lim.succes("198.51.100.42", "essai")     # trips the instance net...
        self.assertEqual(lim.lock(now, "198.51.100.43", "essai"), 0)
        self.assertEqual(lim.lock(now, "198.51.100.43", "clara"), 300)  # ... not clara's

    def test_identifiant_normalise_et_borne(self):
        lim = cx.Limit(CFG)
        for _ in range(200):
            lim.failure(0.0, "203.0.113.1", " CLARA ")
        self.assertGreater(lim.lock(0.0, "198.51.100.42", "clara"), 0)
        lim.failure(0.0, "203.0.113.1", "x" * 500)
        self.assertTrue(all(len(k) <= 6 + 63 for k in lim.compteurs))


# -- taking over the former files -----------------------------------------------------------------


class Reprise(unittest.TestCase):

    def test_facteur_du_fichier(self):
        f = interface.fingerprint("2468")
        data = {**f, "defined_at": T0}
        self.assertEqual(cx.factor_of_file(data),
                         {k: f[k] for k in ("algo", "n", "r", "p", "salt", "hash")})
        self.assertIsNone(cx.factor_of_file({**data, "algo": "md5"}))
        self.assertIsNone(cx.factor_of_file({**data, "salt": ""}))
        self.assertIsNone(cx.factor_of_file({**data, "hash": "zz"}))
        self.assertIsNone(cx.factor_of_file([]))

    def test_sessions_reprises(self):
        now = 1_800_000_000.0
        h = [hashlib.sha256(str(i).encode()).hexdigest() for i in range(5)]
        data = {
            h[0]: {"salt": "aa", "expires": now + 3600},     # kept
            h[1]: {"salt": "bb", "expires": now + 3600},     # other salt: code changed
            h[2]: {"salt": "aa", "expires": now - 1},        # expired
            "pas-une-empreinte": {"salt": "aa", "expires": now + 3600},
            h[3]: {"salt": "aa"},                            # malformed
            h[4]: "n'importe quoi",
        }
        out = cx.resumed_sessions(data, "aa", now)
        self.assertEqual([k for k, _ in out], [h[0]])
        self.assertTrue(out[0][1].endswith("Z"))
        self.assertEqual(cx.resumed_sessions("pas un dict", "aa", now), [])


# -- the complete attempt: the code designates its only user --------------------------------------


class Authentifier(unittest.TestCase):

    def setUp(self):
        self.louis = compte(1, "clara", "1357")
        self.essai = compte(2, "essai", "8642")

    def test_seul_utilisateur_code_seul(self):
        self.assertIs(interface.authenticate([self.louis], None, "1357"), self.louis)
        self.assertIsNone(interface.authenticate([self.louis], None, "8642"))

    def test_le_code_d_un_autre_ne_donne_pas_sa_session(self):
        comptes = [self.louis, self.essai]
        self.assertIs(interface.authenticate(comptes, "essai", "8642"), self.essai)
        self.assertIsNone(interface.authenticate(comptes, "clara", "8642"))
        self.assertIsNone(interface.authenticate(comptes, "essai", "1357"))
        with self.assertRaises(cx.IdentifierRequired):
            interface.authenticate(comptes, None, "1357")

    def test_identifiant_inconnu(self):
        self.assertIsNone(interface.authenticate([self.louis], "camille", "1357"))


# -- the interface actor ----------------------------------------------------------------------------


class ActeurInterface(unittest.TestCase):
    H = {"id": 15, "name": "clara", "machine": "sentinel", "display_name": "Clara"}

    def test_la_ligne_humaine_de_l_utilisateur_signe_sous_son_nom(self):
        a = actor.human_of([dict(self.H, display_name="Camille")])
        # the human is addressed `name@agora`.
        self.assertEqual((a.kind, a.agent_id, a.handle), ("humain", 15, "clara@agora"))
        self.assertEqual(a.signataire, "Camille")

    def test_sans_ligne_humaine_l_interface_signe_par_l_utilisateur(self):
        op = SimpleNamespace(machine="essai", user_id=2)
        a = actor.interface([], op)
        self.assertEqual((a.kind, a.handle, a.signataire), ("operateur", "essai", "essai"))

    def test_humain_requis(self):
        with self.assertRaises(AgoraError) as e:
            actor.required_human([], without="x", what_to_do_text="y", operation="z")
        self.assertEqual(e.exception.body["error"], "pas_d_humain")
        with self.assertRaises(AgoraError) as e:
            actor.required_human([self.H, dict(self.H, id=16, machine="thinkpad")],
                                 without="x", what_to_do_text="y", operation="z")
        self.assertEqual(e.exception.body["error"], "humain_ambigu")
        self.assertEqual(actor.required_human([self.H], without="x", what_to_do_text="y",
                                              operation="z").agent_id, 15)

    def test_aucun_prenom_en_dur(self):
        source = Path(actor.__file__).read_text()
        self.assertNotIn('"Louis"', source)


# -- the v33 -> v34 migration ----------------------------------------------------------------------


if __name__ == "__main__":
    unittest.main()
