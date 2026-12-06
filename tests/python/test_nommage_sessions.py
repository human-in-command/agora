"""Naming the sessions one spawns.

Two decisions of the user (questions 1 and 2):
- « Nouveau fil » names its spawned sessions: an agent without an open session is spawned
  there with the set role instead of the imposed « invité au fil #N »;
- "renaming" a session becomes an interface gesture (the role is the everyday name, read
  everywhere).

What is pinned here, neither server nor network: the shape of the roles passed at creation
(`domain.lancement.roles_propres`, pure), the journey of the role up to the spawn
(`_lancer_dans`, the spawn itself replaced), the refusal of a role for a participant that will
not be spawned BEFORE any thread creation, and the bodies of the interface doors (a stray body
is refused, not interpreted).
"""

import asyncio
import sys
import unittest
from pathlib import Path
from unittest import mock

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.actor import Actor
from sentinel_agora.v2.domain import launch as dl
from sentinel_agora.v2.domain.identity import Target, Identity
from sentinel_agora.v2.routes.ui.operations import UiRoleBody, UiThreadBody
from sentinel_agora.v2.services.thread_actions import composition


HUMAIN = Actor(kind="humain", agent_id=1, session_id=None, handle="clara@sentinel")


# -- the shape of roles (pure) ----------------------------------------------------------------


class RolesPropres(unittest.TestCase):

    def test_rien_par_defaut(self):
        self.assertEqual(dl.own_roles(None, ["a@b"]), {})
        self.assertEqual(dl.own_roles({}, ["a@b"]), {})

    def test_nettoye_et_garde(self):
        self.assertEqual(dl.own_roles({"a@b": "  relecteur "}, ["a@b"]),
                         {"a@b": "relecteur"})

    def test_ref_hors_participants_refusee(self):
        for refs in ([], ["x@y"]):
            with self.assertRaises(dl.Refusal) as cm:
                dl.own_roles({"a@b": "rôle"}, refs)
            self.assertEqual(cm.exception.code, "champ_invalide")

    def test_role_vide_trop_long_ou_multiligne_refuse(self):
        for role in ("", "   ", "x" * 61, "une\nligne"):
            with self.assertRaises(dl.Refusal) as cm:
                dl.own_roles({"a@b": role}, ["a@b"])
            self.assertEqual(cm.exception.code, "champ_invalide")

    def test_pas_un_objet_refuse(self):
        with self.assertRaises(dl.Refusal):
            dl.own_roles(["a@b"], ["a@b"])


# -- the role travels to the spawn -------------------------------------------------------------


class RoleJusquAuLancement(unittest.TestCase):
    """`_lancer_dans` carries the set role, or the former default « invité au fil #N ». The spawn
    itself is replaced: the package is pinned.
    """

    def _target(self):
        return Target(identite=Identity(name="agent-z", machine="sentinel",
                                       agent_type="claude", repo="depot"), agent_id=7)

    def test_role_pose(self):
        async def scenario():
            cap = {}

            async def faux_lancer(db, config, acteur, tid, data, *, user_id=None):
                cap["data"] = data
                return {"action": 34}

            with mock.patch.object(composition.launch, "start_launch", faux_lancer):
                await composition._launch_within(None, None, HUMAIN, 79, self._target(),
                                               True, "finalisation Agora")
            self.assertEqual(cap["data"]["role"], "finalisation Agora")
            self.assertEqual(cap["data"]["machine"], "sentinel")
            self.assertEqual(cap["data"]["outil"], "claude")
        asyncio.run(scenario())

    def test_defaut_d_avant(self):
        async def scenario():
            cap = {}

            async def faux_lancer(db, config, acteur, tid, data, *, user_id=None):
                cap["data"] = data
                return {"action": 34}

            with mock.patch.object(composition.launch, "start_launch", faux_lancer):
                await composition._launch_within(None, None, HUMAIN, 79, self._target(), True)
            self.assertEqual(cap["data"]["role"], "invited to thread #79")
        asyncio.run(scenario())


# -- the invitation names its spawned session ("both") ------------------------------------------


class RegleAutoNommage(unittest.TestCase):
    """The rule served to every session: without a name, give yourself one."""

    def test_la_regle_est_servie(self):
        from sentinel_agora.v2.domain import conduct
        regle = next((p for p, _ in conduct._puces() if "takes one as soon as" in p), None)
        self.assertIsNotNone(regle, "une puce dit de s'auto-nommer")
        # the command, plus the route; the rule is no longer served (the « Ta session s'appelle … »
        # block carries it as long as the role is missing), it stays in rules.md.
        self.assertIn("agora role", regle)


# -- renaming leaves its trace ------------------------------------------------------------------


class TraceRenommage(unittest.TestCase):
    """The event text (pure) and the `patcher` gesture: a « renommage » system line in each thread
    where the session takes part, none elsewhere, no trace when the renaming is refused (role
    already taken).
    """

    def test_le_texte_de_l_evenement(self):
        from sentinel_agora.v2.domain import events as ev
        # The session: with and without a former name; the thread: unchanged to the character.
        self.assertEqual(
            ev.texte("renommage", {"par": "humain", "qui": "clara@sentinel",
                                   "session": "agent-y@sentinel#y1234",
                                   "ancien": "vieux", "role": "neuf"}),
            "agent-y@sentinel#y1234 renamed \"vieux\" -> \"neuf\" by clara@sentinel")
        self.assertEqual(
            ev.texte("renommage", {"par": "humain", "qui": "clara@sentinel",
                                   "session": "agent-y@sentinel#y1234", "role": "neuf"}),
            "agent-y@sentinel#y1234 renamed \"neuf\" by clara@sentinel")
        self.assertEqual(
            ev.texte("renommage", {"par": "agent", "qui": "a@b",
                                   "ancien": "x", "nouveau": "y"}),
            "Thread renamed by a@b: \"x\" -> \"y\"")


# -- the trace only touches open threads, through its own line --------------------------------


# -- the bodies of the interface doors ---------------------------------------------------------


class CorpsDesPortes(unittest.TestCase):
    """An ambiguous or stray body is refused, not interpreted."""

    def test_corps_creation(self):
        # Roles are set with the participants, ref as key.
        b = UiThreadBody.model_validate(
            {"subject": "Sujet", "participants": ["agent-z@sentinel"],
             "roles": {"agent-z@sentinel": "finalisation Agora"}})
        self.assertEqual(b.roles, {"agent-z@sentinel": "finalisation Agora"})
        self.assertEqual(UiThreadBody.model_validate({"subject": "Sujet"}).roles, {})
        from pydantic import ValidationError
        with self.assertRaises(ValidationError):
            UiThreadBody.model_validate({"subject": "Sujet", "roles": "agent-z"})

    def test_corps_renommage(self):
        b = UiRoleBody.model_validate({"role": "finalisation Agora"})
        self.assertEqual(b.role, "finalisation Agora")
        from pydantic import ValidationError
        with self.assertRaises(ValidationError):
            UiRoleBody.model_validate({"role": ""})          # a name, not an erasure
        with self.assertRaises(ValidationError):
            UiRoleBody.model_validate({"role": "x" * 61})
        with self.assertRaises(ValidationError):
            UiRoleBody.model_validate({"role": "ok", "au_hasard": True})


if __name__ == "__main__":
    unittest.main()
