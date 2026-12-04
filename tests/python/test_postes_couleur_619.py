"""Each session of `GET /v2/postes` carries `color_slot`, the color slot of its repository, that
of the Network view (`network_view._color_slots`); null without a repository or user. Neither
database nor server: the reads are replaced.

  ~/projects/perso/agora/.venv/bin/python \\
      -m unittest discover -s tests/python -p test_postes_couleur_619.py
"""

import asyncio
import importlib
import unittest
from contextlib import ExitStack
from unittest import mock

from sentinel_agora.v2 import context
from sentinel_agora.v2.domain.session import Session

NOW = "2026-10-10T10:00:00.000000Z"
MACHINES = {11: {"id": 11, "name": "sentinel", "kind": "machine", "is_operator": 0,
                 "systeme": None, "capacites": None, "proprietaire": 1}}


def module(nom):
    return importlib.import_module(f"sentinel_agora.v2.{nom}")


def session(sid, repo, machine_id=11):
    return Session(id=sid, code=f"c{sid}", role=None, agent_id=50 + sid, name="agent",
                   machine="sentinel", agent_type="claude-code", repo=repo,
                   machine_id=machine_id, started_at=NOW, last_seen_at=NOW, proprietaire=1)


class CouleurDesSessions(unittest.TestCase):

    def lire(self, sessions, cases, user_id=1, libres=()):
        mod = module("services.capabilities.hosts")
        cdb, sdb = module("db.capabilities"), module("db.schema")
        with ExitStack() as st:
            def p(m, **f):
                for nom, v in f.items():
                    st.enter_context(mock.patch.object(m, nom, mock.AsyncMock(return_value=v)))
            p(mod, levels=({}, {}, MACHINES))
            p(cdb, quotas=[], alias=[], choice=[], ignored_repository_rows={}, sessions_ouvertes=sessions)
            p(sdb, cases_depots=dict(cases), couleurs_depots=dict(libres))
            attribuer = mock.AsyncMock()
            st.enter_context(mock.patch.object(sdb, "attribuer_cases", attribuer))
            v = asyncio.run(mod.hosts(None, context.Config(), user_id=user_id))
        self.hex = {s["session_id"]: s["color_hex"] for p_ in v["postes"] for s in p_["sessions"]}
        return {s["session_id"]: s["color_slot"] for p_ in v["postes"] for s in p_["sessions"]}, \
            attribuer

    def test_la_case_du_depot(self):
        slots, attribuer = self.lire([session(1, "nexus"), session(2, "sentinel-control"),
                                      session(3, "nexus")],
                                     {"nexus": 2, "sentinel-control": 0})
        self.assertEqual(slots, {1: 2, 2: 0, 3: 2})
        attribuer.assert_not_awaited()

    def test_un_depot_sans_case_en_recoit_une_comme_dans_reseau(self):
        slots, attribuer = self.lire([session(1, "nexus"), session(2, "neuf")], {"nexus": 0})
        self.assertEqual(slots, {1: 0, 2: 1})
        attribuer.assert_awaited_once()
        self.assertEqual(attribuer.await_args.args[1], {"neuf": 1})

    def test_la_couleur_libre_du_depot(self):
        # `color_hex` next to the slot, null without a free color.
        slots, _ = self.lire([session(1, "nexus"), session(2, "lien")],
                             {"nexus": 2, "lien": 0}, libres={"nexus": "#c0ffee"})
        self.assertEqual(slots, {1: 2, 2: 0})
        self.assertEqual(self.hex, {1: "#c0ffee", 2: None})

    def test_sans_depot_null(self):
        slots, _ = self.lire([session(1, None)], {})
        self.assertEqual(slots, {1: None})

    def test_seules_les_sessions_de_mes_postes_demandent_une_case(self):
        slots, attribuer = self.lire([session(1, "nexus"), session(2, "autrui", machine_id=99)],
                                     {"nexus": 0})
        self.assertEqual(slots, {1: 0})
        attribuer.assert_not_awaited()

    def test_meme_fonction_que_reseau(self):
        import inspect
        src = inspect.getsource(module("services.capabilities.hosts").hosts)
        self.assertIn("network_view._color_slots", src)


if __name__ == "__main__":
    unittest.main()
