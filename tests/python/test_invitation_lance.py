"""Inviting into a thread an agent without an open session whose tool can be spawned SPAWNS its
session (the path of "Spawn a session"), with the chosen history; a pending invitation is
replaced instead of blocking. PURE unit tests: the database and neighboring services are
replaced by test doubles, nothing is read nor written.
"""

import asyncio
import dataclasses
import unittest
from unittest import mock

from sentinel_agora.v2.actor import Actor
from sentinel_agora.v2.domain.action import Action
from sentinel_agora.v2.domain.thread_row import Thread
from sentinel_agora.v2.domain.identity import Target, Identity
from sentinel_agora.v2.domain.session import Session
from sentinel_agora.v2.errors import AgoraError
from sentinel_agora.v2.db.threads import thread_scope as pdb
from sentinel_agora.v2.services import thread_actions, launch

LOUIS = Actor("humain", 1, None, "clara@sentinel")
FIL = Thread(id=35, type="ferme", state="ouvert", subject="Sujet")


def avec(**kw):
    return dataclasses.replace(FIL, **kw)
ZCODE = Target(Identity("sentinel-control-zcode", "sentinel", "zcode", "sentinel-control"),
             agent_id=7)
ACTION = {"id": 99, "type": "agora/host.session.spawn", "etat": "demandee"}


def run(coro):
    return asyncio.run(coro)


class Inviter(unittest.TestCase):

    def setUp(self):
        p = [
            mock.patch.object(thread_actions, "kinds_of", mock.AsyncMock(return_value={"humain"})),
            mock.patch.object(thread_actions.participants, "resolve_sessions",
                              mock.AsyncMock(return_value=[ZCODE])),
            mock.patch.object(thread_actions.tdb, "participant", mock.AsyncMock(return_value=None)),
            mock.patch.object(thread_actions.capabilities, "refuse_unavailable", mock.AsyncMock()),
            # The scope guard reads the database; here, admitted.
            mock.patch.object(thread_actions.participants, "reject_out_of_scope", mock.AsyncMock()),
            mock.patch.object(thread_actions.launch, "start_launch", mock.AsyncMock(return_value=ACTION)),
            mock.patch.object(thread_actions.invitations, "replace_existing", mock.AsyncMock()),
            mock.patch.object(thread_actions.tdb, "enter", mock.AsyncMock()),
        ]
        for x in p:
            x.start()
            self.addCleanup(x.stop)

    def invite(self, historique=True):
        return run(thread_actions.invite("db", "config", LOUIS, FIL, None,
                                "sentinel-control-zcode@sentinel", historique))

    def test_lance_sur_sa_machine_son_outil_son_depot(self):
        target, reads_from, mid, warning_text, lancement_ = self.invite()
        thread_actions.launch.start_launch.assert_awaited_once_with(
            "db", "config", LOUIS, 35,
            {"machine": "sentinel", "outil": "zcode", "depot": "sentinel-control",
             "role": "invité au fil #35", "historique": True, "modele": None},
            user_id=None)
        self.assertEqual(lancement_, ACTION)
        self.assertEqual((reads_from, mid, warning_text), (None, None, None))
        thread_actions.tdb.enter.assert_not_awaited()

    def test_sans_historique(self):
        self.invite(historique=False)
        self.assertFalse(thread_actions.launch.start_launch.await_args.args[4]["historique"])

    def test_invitation_en_attente_remplacee(self):
        self.invite()
        thread_actions.invitations.replace_existing.assert_awaited_once_with("db", 35, 7)

    def test_ni_joignable_ni_lancable_ne_lance_pas(self):
        thread_actions.capabilities.refuse_unavailable.side_effect = AgoraError(
            422, "ni_joignable_ni_lancable", why="x", what_to_do="y")
        with self.assertRaises(AgoraError):
            self.invite()
        thread_actions.launch.start_launch.assert_not_awaited()
        thread_actions.invitations.replace_existing.assert_not_awaited()

    def test_lancement_refuse_garde_l_invitation(self):
        thread_actions.launch.start_launch.side_effect = AgoraError(409, "pas_de_poste", why="x",
                                                       what_to_do="y")
        with self.assertRaises(AgoraError):
            self.invite()
        thread_actions.invitations.replace_existing.assert_not_awaited()

    def test_session_ouverte_entre_sans_lancement(self):
        thread_actions.participants.resolve_sessions.return_value = [
            dataclasses.replace(ZCODE, session_id=12, session_code="abc")]
        thread_actions.tdb.enter.return_value = (0, 501)
        with mock.patch.object(thread_actions.breadcrumbs, "invitation", mock.AsyncMock()), \
                mock.patch.object(thread_actions.capabilities, "target_warning",
                                  mock.AsyncMock(return_value=None)):
            target, reads_from, mid, _, lancement_ = self.invite()
        thread_actions.launch.start_launch.assert_not_awaited()
        self.assertEqual((reads_from, mid), (0, 501))
        self.assertIsNone(lancement_)


class CreerUnFil(unittest.TestCase):
    """Creating a thread with an agent without an open session that can be spawned spawns it,
    through the same path as the invitation (`_lancer_dans`).
    """

    def setUp(self):
        p = [
            mock.patch.object(thread_actions, "motifs", mock.Mock(return_value=[])),
            mock.patch.object(thread_actions.guard, "guard_text", mock.Mock()),
            mock.patch.object(thread_actions.participants, "resolve", mock.AsyncMock(
                return_value=[ZCODE])),
            mock.patch.object(thread_actions.participants, "resolve_sessions",
                              mock.AsyncMock(return_value=[ZCODE])),
            mock.patch.object(thread_actions.capabilities, "refuse_unavailable", mock.AsyncMock()),
            # The scope guard reads the database; here, admitted.
            mock.patch.object(thread_actions.participants, "reject_out_of_scope", mock.AsyncMock()),
            mock.patch.object(thread_actions.tdb, "create", mock.AsyncMock(return_value=35)),
            mock.patch.object(thread_actions.tdb, "get", mock.AsyncMock(return_value=FIL)),
            mock.patch.object(thread_actions.breadcrumbs, "invitation", mock.AsyncMock()),
            mock.patch.object(thread_actions.launch, "start_launch", mock.AsyncMock(return_value=ACTION)),
        ]
        for x in p:
            x.start()
            self.addCleanup(x.stop)

    def verifier_lance(self):
        thread_actions.launch.start_launch.assert_awaited_once_with(
            "db", "config", LOUIS, 35,
            {"machine": "sentinel", "outil": "zcode", "depot": "sentinel-control",
             "role": "invité au fil #35", "historique": True, "modele": None},
            user_id=None)

    def test_nouveau_fil_lance_sans_entree_au_niveau_agent(self):
        run(thread_actions.open_by_human("db", "config", LOUIS, agent=None,
                                   refs=["sentinel-control-zcode@sentinel"],
                                   sujet="Sujet", but=None))
        self.verifier_lance()
        self.assertEqual(thread_actions.tdb.create.await_args.kwargs["members"], [])

    def test_fil_1a1_lance(self):
        run(thread_actions.open_by_human("db", "config", LOUIS,
                                   agent="sentinel-control-zcode@sentinel", refs=[],
                                   sujet="Sujet", but=None))
        self.verifier_lance()

    def test_session_ouverte_entre_sans_lancement(self):
        thread_actions.participants.resolve_sessions.return_value = [
            dataclasses.replace(ZCODE, session_id=12, session_code="abc")]
        run(thread_actions.open_by_human("db", "config", LOUIS, agent=None,
                                   refs=["sentinel-control-zcode@sentinel"],
                                   sujet="Sujet", but=None))
        thread_actions.launch.start_launch.assert_not_awaited()
        self.assertEqual(thread_actions.tdb.create.await_args.kwargs["members"], [(7, 12)])


class Rattacher(unittest.TestCase):
    """The spawned session enters the thread with the invitation's history."""

    def entrer(self, parametres):
        a = Action(id=99, type="agora/host.session.spawn", etat="demandee",
                  demandeur_kind="humain", demandeur_handle="clara@sentinel",
                  profondeur=1, demande_le="2026-10-02T10:00:00.000000Z", fini_le=None,
                  resultat={}, fil_origine=35, demandeur_agent=1, parametres=parametres)
        row = Session(id=12, agent_id=7, name="sentinel-control-zcode", machine="sentinel",
                     role="invité au fil #35", code="abc")
        enter = mock.AsyncMock()
        with mock.patch.object(launch.adb, "complete_result", mock.AsyncMock()), \
                mock.patch.object(launch.cdb, "session", mock.AsyncMock(return_value=row)), \
                mock.patch.object(launch.tdb, "get", mock.AsyncMock(return_value=FIL)), \
                mock.patch.object(launch.tdb, "enter", enter), \
                mock.patch.object(pdb, "admitted", mock.AsyncMock(return_value=True)):
            run(launch.attach_action("db", a, 12))
        return enter.await_args

    def test_sans_historique(self):
        args = self.entrer({"historique": False})
        self.assertFalse(args.args[4])
        self.assertFalse(args.kwargs["event_data"]["historique"])

    def test_lancer_une_session_garde_tout_l_historique(self):
        args = self.entrer({"role": "x"})
        self.assertTrue(args.args[4])


if __name__ == "__main__":
    unittest.main()
