"""(point 3) Open a thread for others without entering it.

`agora ouvrir <subject> --avec a --avec b --sans-moi` (`POST /v2/threads`, `sans_moi: true`):
the creator has no participation row (`threads.creator_absent`, v85), the anti-diary guard
requires at least two members other than them, the mandate cannot be taken (422
`mandat_sans_participation`), the opening line says « Fil ouvert par X pour Y, Z ». The creator
keeps, through `created_by`, the right to close, rename, set access (`_commun.genres_de`: the
kind `createur` without participation only returns to the one who never entered; a creator who
left or was removed no longer has it).

    ~/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_sans_moi_12.py
"""

import asyncio
import sys
import unittest
from pathlib import Path
from types import SimpleNamespace
from unittest import mock
from unittest.mock import AsyncMock, patch

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2 import policy  # noqa: E402
from sentinel_agora.v2.actor import Actor  # noqa: E402
from sentinel_agora.v2.db import threads as tdb  # noqa: E402
from sentinel_agora.v2.domain import events  # noqa: E402
from sentinel_agora.v2.domain.thread_row import Thread  # noqa: E402
from sentinel_agora.v2.domain.identity import Target, Identity  # noqa: E402
from sentinel_agora.v2.domain.thread_rules import (  # noqa: E402
    opening_data, refuse_too_few, reject_mandate_without_me)
from sentinel_agora.v2.errors import AgoraError  # noqa: E402
from sentinel_agora.v2.routes.threads import MandateIn  # noqa: E402
from sentinel_agora.v2.services.thread_actions import composition  # noqa: E402
from sentinel_agora.v2.services.thread_actions._common import kinds_of  # noqa: E402

CREATEUR = Actor("agent", 7, 70, "agora-zcode@sentinel")
FIL = Thread(id=12, state="ouvert", type="ferme", created_by=7, created_session=70,
          closed_reason=None, closed_at=None)


def _cible(nom, aid, sid):
    return Target(Identity(nom, "sentinel", "claude-code", "agora"), sid, "x" * 5,
                 agent_id=aid)


A = _cible("agent-a", 8, 91)
B = _cible("agent-b", 9, 92)


def run(coro):
    return asyncio.run(coro)


class GardeEtMandat(unittest.TestCase):
    """The pure decisions: the anti-diary guard of the thread "without me", the mandate that cannot
    be taken.
    """

    def code(self, f, *a, **k):
        with self.assertRaises(AgoraError) as e:
            f(*a, **k)
        return e.exception.status, e.exception.body["error"]

    def test_deux_membres_autres_que_le_createur(self):
        self.assertIsNone(refuse_too_few((7, 70), [(8, 91), (9, 92)], "quoi", outside_value=True))

    def test_un_seul_membre_refuse(self):
        self.assertEqual(self.code(refuse_too_few, (7, 70), [(8, 91)], "quoi", outside_value=True),
                         (422, "participants_insuffisants"))

    def test_un_membre_double_ne_compte_pas_deux_fois(self):
        # The same identity targeted twice (two sessions remain two members; the same pair, only one).
        self.assertEqual(self.code(refuse_too_few, (7, 70), [(8, 91), (8, 91)], "quoi",
                                   outside_value=True),
                         (422, "participants_insuffisants"))

    def test_la_garde_ordinaire_ne_bouge_pas(self):
        self.assertIsNone(refuse_too_few((7, 70), [(8, 91)], "quoi"))

    def test_le_mandat_ne_se_prend_pas(self):
        self.assertEqual(self.code(reject_mandate_without_me, True, True),
                         (422, "mandat_sans_participation"))
        self.assertIsNone(reject_mandate_without_me(True, False))
        self.assertIsNone(reject_mandate_without_me(False, True))


class LigneOuverture(unittest.TestCase):
    """The `ouverture` line says « pour » when the creator does not enter."""

    def test_donnees_et_texte(self):
        d = opening_data(CREATEUR, "ferme", [A, B], outside_value=True)
        self.assertTrue(d["hors"])
        self.assertEqual(events.texte("ouverture", d),
                         "Thread opened by agora-zcode@sentinel for agent-a@sentinel, "
                         "agent-b@sentinel")

    def test_sans_le_drapeau_comme_avant(self):
        d = opening_data(CREATEUR, "ferme", [A, B])
        self.assertNotIn("hors", d)
        self.assertEqual(events.texte("ouverture", d),
                         "Thread opened by agora-zcode@sentinel with agent-a@sentinel, "
                         "agent-b@sentinel")


class GenreCreateurHorsDuFil(unittest.TestCase):
    """`genres_de`: the creator who never entered keeps `createur` (close, rename, set access),
    without `participant` or `mandataire`; a creator who left or was removed (`creator_absent` at
    0) no longer has it.
    """

    def _genres(self, thread_row, acteur=CREATEUR):
        with patch("sentinel_agora.v2.db.threads.creator_identity",
                   AsyncMock(return_value=(thread_row.created_by, thread_row.created_session))):
            return run(kinds_of(mock.Mock(), thread_row, None, acteur))

    def test_le_createur_jamais_entre(self):
        outside_value = Thread(id=12, state="ouvert", type="ferme", created_by=7, created_session=70,
                   creator_absent=True)
        self.assertEqual(self._genres(outside_value), {"agent", "createur"})
        # The right to close follows; reading does not (they do not take part).
        self.assertTrue(policy.can("fermer", self._genres(outside_value)))
        self.assertFalse(policy.can("lire", self._genres(outside_value)))
        self.assertFalse(policy.can("retirer", self._genres(outside_value)))

    def test_un_createur_parti_ne_le_retrouve_pas(self):
        self.assertEqual(self._genres(FIL), {"agent"})

    def test_un_autre_agent_non_plus(self):
        outside_value = Thread(id=12, state="ouvert", type="ferme", created_by=7, created_session=70,
                   creator_absent=True)
        autre = Actor("agent", 8, 91, "agent-a@sentinel")
        self.assertEqual(self._genres(outside_value, autre), {"agent"})


class ServiceOuvrir(unittest.TestCase):
    """`composition.ouvrir`: the guard before any effect, the mandate refused, `creator_absent` and
    the `hors` event passed to the database.
    """

    def setUp(self):
        crees = []

        async def _create(db, *a, **kw):
            crees.append(kw)
            return 35

        async def _resoudre(db, refs, *a, **kw):
            return [c for c in (A, B) if c.reference in refs]

        p = [
            mock.patch.object(composition.thread_actions, "motifs", lambda config: ()),
            mock.patch.object(composition.guard, "guard_text"),
            mock.patch.object(composition.participants, "resolve_sessions",
                              mock.AsyncMock(side_effect=_resoudre)),
            mock.patch.object(composition.participants, "reject_out_of_scope",
                              mock.AsyncMock()),
            mock.patch.object(composition.capabilities, "refuse_unavailable",
                              mock.AsyncMock()),
            mock.patch.object(composition.tdb, "create", AsyncMock(side_effect=_create)),
            mock.patch.object(composition.tdb, "get", mock.AsyncMock(return_value=None)),
            mock.patch.object(composition.breadcrumbs, "invitation", mock.AsyncMock()),
        ]
        for x in p:
            x.start()
            self.addCleanup(x.stop)
        self.crees = crees

    def _ouvrir(self, refs=(A, B), sans_moi=False, mandate_spec=None):
        return run(composition.ouvrir(
            "db", "config", CREATEUR, type_="ferme", sujet="Sujet",
            refs=[r.reference for r in refs], human_quote=None, refers_to=None,
            but=None, mandate_spec=mandate_spec or MandateIn(), sans_moi=sans_moi))

    def test_le_fil_ordinaire_comme_avant(self):
        self._ouvrir()
        [kw] = self.crees
        self.assertFalse(kw["creator_absent"])
        self.assertNotIn("hors", kw["open_event_data"])

    def test_sans_moi_la_base_sait_le_createur_absent(self):
        self._ouvrir(sans_moi=True)
        [kw] = self.crees
        self.assertTrue(kw["creator_absent"])
        self.assertTrue(kw["open_event_data"]["hors"])
        self.assertIn(" for ", kw["open_line"])

    def test_un_seul_membre_refuse_avant_tout_effet(self):
        with self.assertRaises(AgoraError) as e:
            self._ouvrir(refs=(A,), sans_moi=True)
        self.assertEqual((e.exception.status, e.exception.body["error"]),
                         (422, "participants_insuffisants"))
        self.assertEqual(self.crees, [])

    def test_le_mandat_pris_refuse(self):
        with self.assertRaises(AgoraError) as e:
            self._ouvrir(sans_moi=True, mandate_spec=SimpleNamespace(mode="fixe", take=True))
        self.assertEqual((e.exception.status, e.exception.body["error"]),
                         (422, "mandat_sans_participation"))
        self.assertEqual(self.crees, [])


if __name__ == "__main__":
    unittest.main()
