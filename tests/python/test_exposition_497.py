"""The blockers of the security round on Agora's exposure, code side.

Pure tests, without database or server (the owner's rule); the invitation route is called
with test doubles (request, service, derivation).
- B1: a code from before the rule (4 to 7 digits) is refused from outside, accepted from the
  LAN;
- B3: the invitation is checked BEFORE the scrypt; `GET /v2/health` only does its write once a
  minute (or at each `?deep`);
- net: the instance and the identifier forget after an hour without failure and never apply to
  the LAN; the per-IP counter remains;
- enrollments: ceiling of pending requests per IP, in addition to the global one;
- operator token refused from a public IP.

The codes below are test values, none is a secret.

    ~/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_exposition_497.py
"""

import asyncio
import sys
import unittest
from pathlib import Path
from types import SimpleNamespace
from unittest import mock

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2 import auth  # noqa: E402
from sentinel_agora.v2.domain import connexion as cx  # noqa: E402
from sentinel_agora.v2.domain import enrollment as rules  # noqa: E402
from sentinel_agora.v2.domain.refus import RefusDomaine  # noqa: E402
from sentinel_agora.v2.routes import people as rpersonnes  # noqa: E402
from sentinel_agora.v2.services import health  # noqa: E402

CFG = SimpleNamespace(max_failures=5, lockout_s=300, lockout_max_s=3600,
                      filet_max_failures=200, filet_fenetre_s=3600)
PUBLIC, LAN = "82.64.10.1", "192.168.1.42"


# -- B1: short code refused from outside ------------------------------------------------------------


class CodeCourtPublic(unittest.TestCase):

    def test_code_court_refuse_depuis_l_exterieur(self):
        for code in ("1234", "1234567", " 042917 "):
            self.assertTrue(cx.short_code_refusal(code, "public"), code)

    def test_code_court_accepte_depuis_le_lan(self):
        self.assertFalse(cx.short_code_refusal("1234", "lan"))
        self.assertFalse(cx.short_code_refusal("1234567", cx.origine(LAN)))

    def test_code_conforme_accepte_partout(self):
        for origine in ("lan", "public"):
            self.assertFalse(cx.short_code_refusal("12345678", origine))
            self.assertFalse(cx.short_code_refusal("cheval bleu", origine))
        # a text neither compliant nor short is not "short": it remains wrong without deriving
        self.assertFalse(cx.short_code_refusal("123", "public"))

    def test_le_refus_le_dit(self):
        e = cx.short_code_denial()
        self.assertEqual((e.status, e.body["error"]), (403, "code_trop_court"))
        self.assertIn("code too short for an external sign-in",
                      e.body["why"].lower())
        self.assertIn("server", e.body["why"])


# -- B3: the invitation before the scrypt -------------------------------------------------------------


class _Req:
    def __init__(self):
        self.headers = {"X-Agora-Interface": "1", "user-agent": "essai"}
        self.cookies = {}
        self.client = SimpleNamespace(host=PUBLIC)
        self.app = SimpleNamespace(state=SimpleNamespace(db=object()))
        self.url = SimpleNamespace(scheme="https")


class InvitationAvantScrypt(unittest.TestCase):

    def _accepter(self, verifier):
        body = rpersonnes.AcceptBody(code="INVITATION-ESSAI", login="camille",
                                       personal_code="cheval bleu 42")
        derive = mock.Mock(side_effect=AssertionError("scrypt avant verification"))
        accepter = mock.AsyncMock()
        with mock.patch.object(rpersonnes.svc, "check_invitation", verifier), \
                mock.patch.object(rpersonnes.svc, "accept", accepter), \
                mock.patch.object(rpersonnes.interface, "facteur", derive), \
                mock.patch.object(rpersonnes.context, "current",
                                  return_value=SimpleNamespace(interface=None)):
            with self.assertRaises(RefusDomaine) as ctx:
                asyncio.run(rpersonnes.accept_invitation(body, _Req()))
        return ctx.exception, derive, accepter

    def test_invitation_inconnue_refusee_sans_deriver(self):
        verifier = mock.AsyncMock(side_effect=RefusDomaine(404, "invitation_inconnue",
                                                           why="x", what_to_do="y"))
        e, derive, accepter = self._accepter(verifier)
        self.assertEqual(e.body["error"], "invitation_inconnue")
        verifier.assert_awaited_once()
        derive.assert_not_called()
        accepter.assert_not_awaited()

    def test_invitation_expiree_refusee_sans_deriver(self):
        verifier = mock.AsyncMock(side_effect=RefusDomaine(410, "invitation_expiree",
                                                           why="x", what_to_do="y"))
        e, derive, _ = self._accepter(verifier)
        self.assertEqual(e.status, 410)
        derive.assert_not_called()


# -- B3: /v2/health no longer writes at each call ----------------------------------------------------


class SondeEcriture(unittest.TestCase):

    def setUp(self):
        self.calls = 0

        async def sonde(db):
            self.calls += 1
            return True, None
        self.p = mock.patch.object(health, "_probe_write", sonde)
        self.p.start()
        health.CACHE_WRITE.clear()

    def tearDown(self):
        self.p.stop()
        health.CACHE_WRITE.clear()

    def test_a_refaire(self):
        self.assertTrue(health.probe_to_redo(None, 100.0, 60))
        self.assertFalse(health.probe_to_redo(100.0, 159.9, 60))
        self.assertTrue(health.probe_to_redo(100.0, 160.0, 60))
        self.assertTrue(health.probe_to_redo(100.0, 50.0, 60))   # clock set back

    def test_une_ecriture_par_minute(self):
        db = object()
        for t in (0.0, 1.0, 30.0, 59.0):
            r = asyncio.run(health.writing(db, deep=False, now=1000.0 + t))
            self.assertEqual(r[:2], (True, None))
        self.assertEqual(self.calls, 1)
        asyncio.run(health.writing(db, deep=False, now=1060.0))
        self.assertEqual(self.calls, 2)

    def test_deep_sonde_toujours(self):
        db = object()
        asyncio.run(health.writing(db, deep=False, now=1000.0))
        asyncio.run(health.writing(db, deep=True, now=1001.0))
        asyncio.run(health.writing(db, deep=True, now=1002.0))
        self.assertEqual(self.calls, 3)

    def test_un_echec_n_est_pas_garde(self):
        # A failed write is probed again at the next call: neither the failure nor the recovery stays
        # hidden.
        async def ko(db):
            self.calls += 1
            return False, "OperationalError: database is locked"
        db = object()
        with mock.patch.object(health, "_probe_write", ko):
            self.assertFalse(asyncio.run(health.writing(db, deep=False, now=1000.0))[0])
        self.assertTrue(asyncio.run(health.writing(db, deep=False, now=1001.0))[0])
        self.assertEqual(self.calls, 2)


# -- net: time window, never the LAN -----------------------------------------------------------------


class Filet(unittest.TestCase):

    def test_le_lan_ne_touche_pas_le_filet(self):
        self.assertEqual(cx.Limit.keys(LAN, "clara"), ["ip:" + LAN])
        self.assertEqual(cx.Limit.keys("127.0.0.1", None), ["ip:127.0.0.1"])
        self.assertEqual(cx.Limit.keys(PUBLIC, "clara"),
                         ["ip:" + PUBLIC, "instance", "login:clara"])

    def test_filet_pose_louis_entre_depuis_le_lan(self):
        lim, now = cx.Limit(CFG), 0.0
        for n in range(200):
            lim.failure(now, f"203.0.113.{n // 5}", "clara")
        self.assertGreater(lim.lock(now, "203.0.113.250", "clara"), 0)
        # from home: only its IP's counter counts, and it is new
        self.assertEqual(lim.lock(now, LAN, "clara"), 0)
        self.assertEqual(lim.lock(now, LAN, None), 0)

    def test_le_compteur_par_ip_reste_pour_le_lan(self):
        lim, now = cx.Limit(CFG), 0.0
        for _ in range(4):
            lim.failure(now, LAN, "clara")
        self.assertEqual(lim.failure(now, LAN, "clara"), (0, 300))
        self.assertEqual(lim.lock(now, LAN, "clara"), 300)
        self.assertEqual(set(lim.a_ecrire()), {"ip:" + LAN})

    def test_le_filet_oublie_apres_une_heure_sans_echec(self):
        lim = cx.Limit(CFG)
        for n in range(150):
            lim.failure(0.0, f"203.0.113.{n // 5}", "clara")
        # 1 h without failure: instance and identifier start again from zero
        lim.failure(3600.0, "198.51.100.1", "clara")
        self.assertEqual(lim.compteurs["instance"].failures, 1)
        self.assertEqual(lim.compteurs["login:clara"].failures, 1)

    def test_le_filet_n_oublie_pas_avant_la_fenetre(self):
        lim = cx.Limit(CFG)
        for n in range(150):
            lim.failure(0.0, f"203.0.113.{n // 5}", "clara")
        lim.failure(3599.0, "198.51.100.1", "clara")
        self.assertEqual(lim.compteurs["instance"].failures, 151)

    def test_un_verrou_du_filet_tombe_puis_s_oublie(self):
        lim = cx.Limit(CFG)
        for n in range(200):
            lim.failure(0.0, f"203.0.113.{n // 5}", "clara")
        self.assertEqual(lim.compteurs["instance"].locks, 1)
        self.assertEqual(lim.lock(299.0, "198.51.100.1", None), 1)
        # one hour after the last failure: no more lock, nor level
        self.assertEqual(lim.lock(3600.0, "198.51.100.1", None), 0)
        lim.failure(3600.0, "198.51.100.1", "clara")
        self.assertEqual(lim.compteurs["instance"].locks, 0)

    def test_le_compteur_par_ip_n_oublie_pas(self):
        # Out of the ticket: the per-IP counter keeps its behavior.
        lim = cx.Limit(CFG)
        for _ in range(4):
            lim.failure(0.0, PUBLIC, None)
        self.assertEqual(lim.failure(10 * 3600.0, PUBLIC, None), (0, 300))

    def test_le_dernier_echec_relu_de_la_base(self):
        c = cx.Counter(150, 0, 0.0, last_one=0.0)
        lim = cx.Limit(CFG, {"instance": c})
        self.assertEqual(lim.failure(3600.0, PUBLIC, None)[0], 4)   # the IP, new
        self.assertEqual(lim.compteurs["instance"].failures, 1)
        self.assertEqual(lim.compteurs["instance"].last_one, 3600.0)


# -- enrollments: ceiling per IP ---------------------------------------------------------------------


class EnrolementParIP(unittest.TestCase):

    def test_plafond_par_ip(self):
        self.assertIsNone(rules.pending_refusal(0, 0, 5, 2))
        self.assertIsNone(rules.pending_refusal(3, 1, 5, 2))
        self.assertEqual(rules.pending_refusal(3, 2, 5, 2), "ip")
        self.assertEqual(rules.pending_refusal(5, 0, 5, 2), "instance")
        # both: the global one first (it does not depend on the caller)
        self.assertEqual(rules.pending_refusal(5, 2, 5, 2), "instance")


# -- operator token: never from outside --------------------------------------------------------------


class OperateurLocal(unittest.TestCase):

    def test_refuse_depuis_une_ip_publique(self):
        e = auth.refus_operateur_public(True, PUBLIC)
        self.assertEqual((e.status, e.body["error"]), (403, "operateur_hors_lan"))
        self.assertIn("server itself", e.body["why"])
        # unreadable IP: public, refused (the most cautious)
        self.assertIsNotNone(auth.refus_operateur_public(True, "-"))

    def test_accepte_en_local_et_sur_le_lan(self):
        for ip in ("127.0.0.1", LAN, "172.17.0.5", "::1"):
            self.assertIsNone(auth.refus_operateur_public(True, ip), ip)

    def test_jeton_ordinaire_non_concerne(self):
        self.assertIsNone(auth.refus_operateur_public(False, PUBLIC))


if __name__ == "__main__":
    unittest.main()
