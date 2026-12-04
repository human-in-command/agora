"""Enumeration through `terminer` (F1) and the remaining 404s (rest of M2) (part V1 of the
verification audit).

- F1: `resolve_session_ref` bounds the number and the code to the owner; someone else's
  session and a nonexistent reference give the SAME 404 `session_inconnue`.
- M2: `terminer` (someone else's or unknown session), `revendiquer` / the sorting of the
  stream and acknowledgements (another machine's session), `rendre` (another machine's
  action) give the common 404, word for word that of the unknown one.

Pure unit tests: decision functions, mocks for the reads.

cd ~/projects/perso/agora && .venv/bin/python -m unittest discover -s tests/python -p test_audit_v1.py
"""

import asyncio
import contextlib
import unittest
from types import SimpleNamespace
from unittest.mock import AsyncMock, patch

from sentinel_agora.v2.domain import connector_delivery as DL
from sentinel_agora.v2.errors import AgoraError
from sentinel_agora.v2.services import connector_delivery as svc_livraison
from sentinel_agora.v2.services import participants
from sentinel_agora.v2.services.launch import session_cycle as cs
from sentinel_agora.v2.services.launch import connector_side

LOUIS, ESSAI = 1, 2


def _session(sid, code, agent_id, role=None):
    return SimpleNamespace(id=sid, code=code, agent_id=agent_id, role=role)


S_LOUIS = _session(10, "abc123", 100, "archi")
S_ESSAI = _session(20, "zzz999", 200, "pirate")
PAR_ID = {10: S_LOUIS, 20: S_ESSAI}
PAR_CODE = {"abc123": S_LOUIS, "zzz999": S_ESSAI}
PROPRIO_AGENT = {100: LOUIS, 200: ESSAI}


@contextlib.contextmanager
def _base():
    async def get_session(db, sid):
        return PAR_ID.get(sid)

    async def par_code(db, code):
        return PAR_CODE.get(code)

    async def ouvertes(db):
        return [{"id": s.id, "code": s.code, "role": s.role} for s in PAR_ID.values()]

    async def membre(db, agent_id):
        return SimpleNamespace(proprietaire=PROPRIO_AGENT[agent_id])

    with patch.object(participants.identities, "get_session", get_session), \
            patch.object(participants.identities, "get_session_by_code", par_code), \
            patch.object(participants.identities, "open_sessions_with_role", ouvertes), \
            patch.object(participants.pdb, "member", membre):
        yield


def _resoudre(ref, proprietaire):
    with _base():
        return asyncio.run(participants.resolve_session_ref(None, ref, proprietaire))


class DecisionPure(unittest.TestCase):
    def test_borne_au_proprietaire(self):
        self.assertTrue(participants.owner_session(LOUIS, LOUIS))
        self.assertFalse(participants.owner_session(LOUIS, ESSAI))
        self.assertFalse(participants.owner_session(LOUIS, None))

    def test_sans_proprietaire_pas_de_borne(self):
        self.assertTrue(participants.owner_session(None, ESSAI))


class ResoudreUneReference(unittest.TestCase):
    def test_louis_par_numero_code_et_role(self):
        for ref in ("10", "abc123", "archi", " ARCHI "):
            self.assertEqual(_resoudre(ref, LOUIS).id, 10, ref)

    def test_le_numero_d_autrui_ne_se_resout_pas(self):
        self.assertIsNone(_resoudre("20", LOUIS))

    def test_le_code_d_autrui_ne_se_resout_pas(self):
        self.assertIsNone(_resoudre("zzz999", LOUIS))

    def test_le_role_d_autrui_ne_se_resout_pas(self):
        self.assertIsNone(_resoudre("pirate", LOUIS))

    def test_sans_proprietaire_inchange(self):
        self.assertEqual(_resoudre("20", None).id, 20)
        self.assertEqual(_resoudre("zzz999", None).id, 20)


def _corps(e: AgoraError):
    return e.status, e.body


class TerminerUneReference(unittest.TestCase):
    """Someone else's session, a nonexistent reference: same error."""

    def _terminer_ref(self, ref):
        async def go():
            with _base(), patch.object(cs, "owner_of", AsyncMock(return_value=LOUIS)):
                await cs.terminate_ref(None, None, SimpleNamespace(), ref, user_id=LOUIS)
        with self.assertRaises(AgoraError) as e:
            asyncio.run(go())
        return e.exception

    def test_autrui_comme_inexistante(self):
        for autrui, absent in (("20", "9999"), ("zzz999", "nope42")):
            a, b = self._terminer_ref(autrui), self._terminer_ref(absent)
            self.assertEqual((a.status, a.body["error"]), (404, "session_inconnue"))
            self.assertEqual(sorted(a.body), sorted(b.body))
            self.assertEqual(a.body["error"], b.body["error"])
            self.assertEqual(a.body["what_to_do"], b.body["what_to_do"])


class TerminerParNumero(unittest.TestCase):
    def _terminer(self, ligne):
        row = None if ligne is None else SimpleNamespace(id=ligne, proprietaire=ligne)
        with patch.object(cs, "owner_of", AsyncMock(return_value=LOUIS)), \
                patch.object(cs.cdb, "session", AsyncMock(return_value=row)):
            with self.assertRaises(AgoraError) as e:
                asyncio.run(cs.terminer(None, None, SimpleNamespace(), 5))
        return e.exception

    def test_session_d_autrui_comme_inconnue(self):
        autrui, inconnue = self._terminer(ESSAI), self._terminer(None)
        self.assertEqual((autrui.status, autrui.body["error"]), (404, "session_inconnue"))
        self.assertEqual(_corps(autrui), _corps(inconnue))


def _ligne(machine=1, ended=None):
    return {"session_id": 7, "machine_id": machine, "ended_at": ended, "end_reason": None}


class LivraisonUneSeule404(unittest.TestCase):
    def test_autre_machine_est_inconnue(self):
        autre = DL.common_refusal(_ligne(machine=9), 1, 7)
        inconnue = DL.common_refusal(None, 1, 7)
        self.assertEqual(autre, inconnue)
        self.assertEqual(autre["code"], "inconnue")

    def test_la_sienne_passe_et_la_terminee_se_dit(self):
        self.assertIsNone(DL.common_refusal(_ligne(), 1, 7))
        self.assertEqual(DL.common_refusal(_ligne(ended="x"), 1, 7)["code"], "terminee")

    def _revendiquer(self, ligne):
        with patch.object(svc_livraison.ldb, "session", AsyncMock(return_value=ligne)):
            with self.assertRaises(AgoraError) as e:
                asyncio.run(svc_livraison.claim(None, 1, 7, "connecteur"))
        return e.exception

    def test_revendiquer_autre_machine_404_commune(self):
        autre, inconnue = self._revendiquer(_ligne(machine=9)), self._revendiquer(None)
        self.assertEqual((autre.status, autre.body["error"]), (404, "inconnu"))
        self.assertEqual(_corps(autre), _corps(inconnue))


class RendreUneSeule404(unittest.TestCase):
    def _rendre(self, action, inst):
        with patch.object(connector_side.adb, "action", AsyncMock(return_value=action)), \
                patch.object(connector_side.cdb, "installation", AsyncMock(return_value=inst)):
            with self.assertRaises(AgoraError) as e:
                asyncio.run(connector_side.release(None, 1, 5, {}))
        return e.exception

    def test_action_d_un_autre_poste_comme_inconnue(self):
        from sentinel_agora.v2.domain import launch as dl
        a = SimpleNamespace(type=dl.TYPE_LAUNCH, cible_installation=3)
        autre = self._rendre(a, {"machine_id": 9})
        inconnue = self._rendre(None, None)
        self.assertEqual((autre.status, autre.body["error"]), (404, "inconnu"))
        self.assertEqual(_corps(autre), _corps(inconnue))

    def test_action_sans_installation_comme_inconnue(self):
        from sentinel_agora.v2.domain import launch as dl
        a = SimpleNamespace(type=dl.TYPE_LAUNCH, cible_installation=None)
        self.assertEqual(_corps(self._rendre(a, None)), _corps(self._rendre(None, None)))


if __name__ == "__main__":
    unittest.main()
