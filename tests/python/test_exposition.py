"""Agora exposed on agora.example.com behind Caddy.

Pure tests, without database or server (the owner's rule):
- 488: the cookie decides according to the request (HTTPS through the local proxy ->
  `__Host-agora_interface`, Secure, Path=/; otherwise the former cookie), both names read,
  4 h for a session opened from outside;
- 489: the code rule (8 characters at least, free text; former codes, 4 to 7 digits, can
  still be tried);
- 490: the per-IP attempt limit (5 failures -> growing lock), the global and per-identifier
  net set very high, LAN or public origin, new IP.

The codes below are test values, none is a secret.

    ~/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_exposition.py
"""

import sys
import unittest
from pathlib import Path
from types import SimpleNamespace

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2 import interface  # noqa: E402
from sentinel_agora.v2.domain import connexion as cx  # noqa: E402

CFG = SimpleNamespace(max_failures=5, lockout_s=300, lockout_max_s=3600,
                      filet_max_failures=200, session_ttl_h=12, session_ttl_public_h=4,
                      cookie_secure=False)


# -- 488: the cookie according to the request ------------------------------------------------------


class Cookie(unittest.TestCase):

    def test_https_par_caddy_cookie_host_secure(self):
        c = interface.cookie_for("https", public=True, cfg=CFG)
        self.assertEqual((c.nom, c.secure, c.path), ("__Host-agora_interface", True, "/"))
        self.assertEqual(c.ttl_s, 4 * 3600)

    def test_https_du_lan_meme_cookie_duree_lan(self):
        # https://sentinel (tls internal, LAN): __Host- too, but 12 h.
        c = interface.cookie_for("https", public=False, cfg=CFG)
        self.assertEqual((c.nom, c.secure, c.path, c.ttl_s),
                         ("__Host-agora_interface", True, "/", 12 * 3600))

    def test_http_du_lan_cookie_d_avant(self):
        c = interface.cookie_for("http", public=False, cfg=CFG)
        self.assertEqual((c.nom, c.secure, c.path, c.ttl_s),
                         ("agora_interface", False, "/", 12 * 3600))
        # the former flag is still honored over http
        c = interface.cookie_for("http", public=False,
                                  cfg=SimpleNamespace(**{**vars(CFG), "cookie_secure": True}))
        self.assertTrue(c.secure)

    def test_http_public_duree_courte_quand_meme(self):
        # A public IP over http (should not happen: 7820 is only open to the LAN) keeps the short
        # lifetime.
        c = interface.cookie_for("http", public=True, cfg=CFG)
        self.assertEqual((c.nom, c.ttl_s), ("agora_interface", 4 * 3600))

    def test_les_deux_noms_lus_host_d_abord_depuis_le_lan(self):
        lan = "192.168.1.42"
        self.assertEqual(interface.read_cookie({"agora_interface": "a"}, lan), "a")
        self.assertEqual(interface.read_cookie({"__Host-agora_interface": "b"}, lan), "b")
        self.assertEqual(interface.read_cookie({"agora_interface": "a",
                                                "__Host-agora_interface": "b"}, lan), "b")
        self.assertEqual(interface.read_cookie({}, lan), "")
        self.assertEqual(interface.read_cookie({"__Host-agora_interface": "",
                                                "agora_interface": "a"}, lan), "a")

    def test_depuis_internet_seul_le_nom_host_compte(self):
        # the LAN cookie (HTTP, without Secure) can be captured there; replayed from a public IP, or
        # unreadable, it no longer opens anything.
        for pub in ("82.64.10.1", "-", None):
            self.assertEqual(interface.read_cookie({"agora_interface": "a"}, pub), "", pub)
            self.assertEqual(interface.read_cookie({"__Host-agora_interface": "b"}, pub), "b",
                             pub)
            self.assertEqual(interface.read_cookie({"agora_interface": "a",
                                                    "__Host-agora_interface": "b"}, pub), "b",
                             pub)


class Mandataire(unittest.TestCase):
    """`X-Forwarded-*` is only believed from the local proxy, even if the environment says otherwise
    (uvicorn would read FORWARDED_ALLOW_IPS).
    """

    def test_seul_127_0_0_1_est_cru(self):
        import os
        from unittest import mock
        from sentinel_agora.v2 import __main__ as point_entree
        with mock.patch.dict(os.environ, {"FORWARDED_ALLOW_IPS": "*"}):
            cfg = point_entree._config_uvicorn(
                object(), SimpleNamespace(api=SimpleNamespace(host="0.0.0.0", port=1)))
        self.assertTrue(cfg.proxy_headers)
        self.assertEqual(cfg.forwarded_allow_ips, "127.0.0.1")

    def test_pas_d_en_tete_server(self):
        # uvicorn no longer says its version in `server` (Caddy already removes it outside; on direct
        # LAN, it remained).
        from sentinel_agora.v2 import __main__ as point_entree
        cfg = point_entree._config_uvicorn(
            object(), SimpleNamespace(api=SimpleNamespace(host="0.0.0.0", port=1)))
        self.assertFalse(cfg.server_header)


# -- 489: the code rule -----------------------------------------------------------------------------


class RegleCode(unittest.TestCase):

    def test_huit_caracteres_au_moins_texte_libre(self):
        for ok in ("12345678", "abcdefgh", "Mot de passe !", "été 2026", "a.b,c;d:e?",
                   "x" * 128):
            self.assertTrue(cx.code_complies(ok), ok)
        for ko in ("", "1234567", "abc", "  1234567  ", "x" * 129, "abcdefg\n",
                   "abc\tdefgh", None):
            self.assertFalse(cx.code_complies(ko), repr(ko))

    def test_les_codes_d_avant_restent_essayables(self):
        for ancien in ("1234", "12345", "1234567"):
            self.assertFalse(cx.code_complies(ancien))
            self.assertTrue(cx.code_triable(ancien))
            self.assertTrue(cx.short_code(ancien))
        self.assertFalse(cx.code_triable("123"))
        self.assertFalse(cx.code_triable("abc"))
        self.assertFalse(cx.short_code("12345678"))

    def test_normalisation(self):
        # edges removed; composed accents (NFC): the same code typed on two keyboards gives the same
        # fingerprint.
        self.assertEqual(cx.normalize_code("  mot de passe  "), "mot de passe")
        self.assertEqual(cx.normalize_code("e\u0301te\u0301 2026"), "\u00e9t\u00e9 2026")

    def test_facteur_applique_la_regle(self):
        with self.assertRaises(ValueError):
            interface.facteur("1234")
        with self.assertRaises(ValueError):
            interface.facteur("1234567")
        f = interface.facteur("Mot de passe !")
        self.assertTrue(interface.check_code(f, "Mot de passe !"))
        self.assertTrue(interface.check_code(f, " Mot de passe ! "))
        self.assertFalse(interface.check_code(f, "mot de passe !"))
        g = interface.facteur("\u00e9t\u00e9 2026")
        self.assertTrue(interface.check_code(g, "e\u0301te\u0301 2026"))

    def test_un_code_d_avant_reste_valable(self):
        # The factor of a 4-digit code set before the rule (same derivation) is still accepted.
        ancien = interface.fingerprint("2468")
        self.assertTrue(interface.check_code(ancien, "2468"))
        self.assertFalse(interface.check_code(ancien, "2469"))
        self.assertFalse(interface.check_code(ancien, "246"))


# -- 490: origin, new IP --------------------------------------------------------------------------


class Origine(unittest.TestCase):

    def test_lan_et_public(self):
        for lan in ("127.0.0.1", "192.168.1.42", "10.0.0.3", "172.17.0.2", "::1",
                    "fe80::1", "fd00::5"):
            self.assertEqual(cx.origine(lan), "lan", lan)
        # IPv4 in IPv6: the underlying one decides.
        self.assertEqual(cx.origine("::ffff:192.168.1.5"), "lan")
        # Explicit list (RFC 1918, loopback, link-local, ULA): documentation ranges or CGNAT, which
        # `ipaddress` calls "private", are not the LAN (trial on a copy).
        for pub in ("82.64.10.1", "2a01:e0a::1", "8.8.8.8", "203.0.113.7", "198.51.100.2",
                    "100.64.0.1", "::ffff:82.64.10.1"):
            self.assertEqual(cx.origine(pub), "public", pub)
        # unreadable IP: the most cautious, public (short lifetime)
        for bizarre in ("-", "", None, "testclient"):
            self.assertEqual(cx.origine(bizarre), "public", bizarre)

    def test_ip_nouvelle(self):
        self.assertTrue(cx.ip_nouvelle("82.64.10.1", set()))
        self.assertTrue(cx.ip_nouvelle("82.64.10.1", {"192.168.1.42"}))
        self.assertFalse(cx.ip_nouvelle("82.64.10.1", {"82.64.10.1", "192.168.1.42"}))

    def test_navigateur_borne(self):
        self.assertEqual(cx.navigateur(None), "")
        self.assertEqual(len(cx.navigateur("x" * 1000)), cx.BROWSER_MAX)
        self.assertEqual(cx.navigateur("Mozilla\x00/5.0\n"), "Mozilla/5.0")


# -- 490: the per-IP attempt limit, the net --------------------------------------------------------


class LimiteParIP(unittest.TestCase):

    def test_cinq_echecs_verrouillent_l_ip_pas_les_autres(self):
        lim, now = cx.Limit(CFG), 1000.0
        for i in range(4):
            self.assertEqual(lim.failure(now, "82.64.10.1", "clara"), (4 - i, 0))
        self.assertEqual(lim.failure(now, "82.64.10.1", "clara"), (0, 300))
        self.assertEqual(lim.lock(now, "82.64.10.1", "clara"), 300)
        # The user, from another IP, is not locked out.
        self.assertEqual(lim.lock(now, "192.168.1.42", "clara"), 0)
        self.assertEqual(lim.lock(now, "192.168.1.42", None), 0)
        self.assertEqual(lim.lock(now + 300, "82.64.10.1", "clara"), 0)

    def test_le_verrou_de_l_ip_double_jusqu_au_plafond(self):
        lim, now = cx.Limit(CFG), 0.0
        spans = []
        for _ in range(6):
            for _ in range(5):
                r = lim.failure(now, "82.64.10.1", None)
            spans.append(r[1])
            now += r[1]
        self.assertEqual(spans, [300, 600, 1200, 2400, 3600, 3600])

    def test_le_filet_global_et_par_identifiant_tres_haut(self):
        # A burst spread over 39 IPs (5 attempts each = 195) locks neither the instance nor the
        # identifier; the 200th attempt sets the net. (The net only applies outside the LAN,
        # `test_exposition_497`.)
        lim, now = cx.Limit(CFG), 0.0
        for n in range(199):
            restants, lock = lim.failure(now, f"203.0.113.{n // 5}", "clara")
        self.assertEqual(lim.lock(now, "198.51.100.42", "clara"), 0)
        restants, lock = lim.failure(now, "203.0.113.250", "clara")
        self.assertEqual(lock, 300)
        self.assertEqual(lim.lock(now, "198.51.100.42", "clara"), 300)
        self.assertEqual(lim.lock(now, "198.51.100.42", "camille"), 300)   # instance

    def test_un_bon_code_remet_son_ip_et_son_identifiant_a_zero(self):
        lim, now = cx.Limit(CFG), 0.0
        for _ in range(3):
            lim.failure(now, "192.168.1.42", "clara")
        for _ in range(4):
            lim.failure(now, "82.64.10.1", "clara")
        lim.succes("192.168.1.42", "clara")
        self.assertEqual(lim.failure(now, "192.168.1.42", "clara"), (4, 0))
        # the attacker's IP keeps its count
        self.assertEqual(lim.failure(now, "82.64.10.1", "clara"), (0, 300))

    def test_etat_charge_et_rendu(self):
        # The limit starts from counters read from the database and returns those to write (None: the
        # row is erased): a restart no longer lifts anything.
        lim = cx.Limit(CFG)
        for _ in range(5):
            lim.failure(0.0, "82.64.10.1", "clara")
        ecrire = lim.a_ecrire()
        self.assertEqual(set(ecrire), {"ip:82.64.10.1", "instance", "login:clara"})
        relu = cx.Limit(CFG, {k: cx.Counter(**vars(c)) for k, c in ecrire.items()})
        self.assertEqual(relu.lock(10.0, "82.64.10.1", None), 290)
        self.assertEqual(relu.a_ecrire(), {})
        relu.succes("82.64.10.1", "clara")
        self.assertEqual(relu.a_ecrire(), {"ip:82.64.10.1": None, "instance": None,
                                           "login:clara": None})

    def test_cles(self):
        self.assertEqual(cx.Limit.keys("82.64.10.1", " CLARA "),
                         ["ip:82.64.10.1", "instance", "login:clara"])
        self.assertEqual(cx.Limit.keys("82.64.10.1", None), ["ip:82.64.10.1", "instance"])
        self.assertTrue(all(len(k) <= 70 for k in cx.Limit.keys("x" * 500, "y" * 500)))


# -- v48: the schema (text only, no database opened) ----------------------------------------------


class Schema(unittest.TestCase):

    def test_la_base_neuve_passe_par_le_bloc_v48(self):
        from sentinel_agora.v2.db import people, schema
        # v49 is added after; the v48 shape keeps the block.
        self.assertGreaterEqual(schema.VERSION, 48)
        v48 = "".join(s + ";\n" for s in people.SQL_V48)
        self.assertTrue(schema.full_sql_v48().endswith(v48))
        self.assertTrue(schema.full_sql_v48().startswith(schema.full_sql_v47()))
        self.assertTrue(schema.full_sql().startswith(schema.full_sql_v48()))
        for t in ("ui_logins", "ui_login_limits"):
            self.assertIn(t, schema.TABLES)

    def test_le_journal_ne_porte_ni_code_ni_cookie(self):
        from sentinel_agora.v2.db import people
        texte = " ".join(" ".join(people.SQL_V48).split())
        self.assertNotIn("code TEXT", texte)
        self.assertNotIn("token", texte)
        self.assertIn(f"CHECK (length(navigateur) <= {cx.BROWSER_MAX})", texte)
        self.assertIn(f"CHECK (length(ip) BETWEEN 1 AND {cx.IP_MAX})", texte)


if __name__ == "__main__":
    unittest.main()
