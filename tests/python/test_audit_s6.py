"""The liaison holds over time (part S6 of the v41 audit). Tests without server or database:
the extracted decisions, and the gestures played on a fake database that only commits what
comes out of a transaction without exception (what a real database would keep after a stop).

- M4: takeover and relaunch pass on the liaison (`availabilities.liaison_session_id`) and
  the takings in progress (`announcement_takes.session_id`), in the transaction of
  `_transmettre`.
- M5: the taking and the 1-1 thread in a single transaction
  (`db/announcements.prendre_et_ouvrir`), the thread id kept on the taking; a thread that does not
  open cancels the taking (`domain/announcements.decider_fil_1a1`).
- M6: withdrawing a request still requires the thread's scope (neutral 404).
- M13: withdrawing an availability, leaving an organization and removal from a team make one
  leave the threads (and free the takings) in the withdrawal's transaction.

  ~/projects/perso/agora/.venv/bin/python \\
      -m unittest discover -s tests/python -p test_audit_s6.py
"""

import asyncio
import sqlite3
import sys
import unittest
from contextlib import asynccontextmanager
from pathlib import Path
from types import SimpleNamespace
from unittest import mock

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.actor import Actor  # noqa: E402
from sentinel_agora.v2.db import announcements as adb  # noqa: E402
from sentinel_agora.v2.db.identities import sessions  # noqa: E402
from sentinel_agora.v2.domain import announcements as da  # noqa: E402
from sentinel_agora.v2.domain import people as rules  # noqa: E402
from sentinel_agora.v2.domain.refus import RefusDomaine  # noqa: E402
from sentinel_agora.v2.services import availability  # noqa: E402
from sentinel_agora.v2.services import people  # noqa: E402
from sentinel_agora.v2.services.requests import operations as gestes  # noqa: E402

NOW = "2026-10-08T00:00:00Z"
ANCIENNE, NOUVELLE = 20, 21


def _sql(s: str) -> str:
    return " ".join(s.split())


class _Curseur:
    def __init__(self, lastrowid=None):
        self.rowcount, self.lastrowid = 1, lastrowid

    async def fetchone(self):
        return None

    async def fetchall(self):
        return []

    async def close(self):
        pass


class _Con:
    """A connection that notes each statement; `echoue`: an SQL fragment that raises
    `IntegrityError` (the unique index of the taking).
    """

    def __init__(self, journal: list, echoue: str = None):
        self.journal, self.echoue, self.ouverte = journal, echoue, True

    async def execute(self, sql, params=()):
        if self.echoue and self.echoue in sql:
            raise sqlite3.IntegrityError("UNIQUE constraint failed")
        self.journal.append((_sql(sql), tuple(params)))
        return _Curseur(lastrowid=len(self.journal))


class _Base:
    """A database where only a transaction that exits without exception is committed (`validees`);
    `cons`: the connection of each transaction.
    """

    def __init__(self, echoue: str = None):
        self.validees, self.cons, self.annulees, self.echoue = [], [], 0, echoue

    @asynccontextmanager
    async def transaction(self):
        en_cours: list = []
        con = _Con(en_cours, self.echoue)
        self.cons.append(con)
        try:
            yield con
        except BaseException:
            self.annulees += 1
            raise
        finally:
            con.ouverte = False
        self.validees.extend(en_cours)


def _jouer(coro):
    return asyncio.run(coro)


# -- M4: takeover passes on the liaison and the takings --------------------------------------


class Transmission(unittest.TestCase):

    def setUp(self):
        self.journal = []
        _jouer(sessions._forward(_Con(self.journal), ANCIENNE, NOUVELLE))

    def _one_item(self, start_at):
        return [(s, p) for s, p in self.journal if s.startswith(start_at)]

    def test_la_mise_a_disposition_suit_la_session(self):
        lignes = self._one_item("UPDATE availabilities SET liaison_session_id = ?")
        self.assertEqual(len(lignes), 1, self.journal)
        sql, params = lignes[0]
        self.assertEqual(params, (NOUVELLE, ANCIENNE))
        self.assertIn("revoked_at IS NULL", sql)   # the withdrawn history stays as is

    def test_la_prise_en_cours_suit_la_session(self):
        lignes = self._one_item("UPDATE announcement_takes SET session_id = ?")
        self.assertEqual(len(lignes), 1, self.journal)
        sql, params = lignes[0]
        self.assertEqual(params, (NOUVELLE, ANCIENNE))
        self.assertIn("released_at IS NULL", sql)  # a finished taking keeps its taker


# -- M5: taking and 1-1 thread, a single transaction ------------------------------------------


class DeciderFil1a1(unittest.TestCase):

    def test_les_deux_admis_le_fil_s_ouvre(self):
        self.assertIsNone(da.decide_one_to_one(5, admitted_creator=True, admitted_author=True))

    def test_l_annonceur_n_est_plus_a_disposition(self):
        with self.assertRaises(RefusDomaine) as e:
            da.decide_one_to_one(5, admitted_creator=True, admitted_author=False)
        self.assertEqual((e.exception.status, e.exception.body["error"]),
                         (409, "annonceur_indisponible"))

    def test_le_volontaire_n_est_plus_admis_404(self):
        with self.assertRaises(RefusDomaine) as e:
            da.decide_one_to_one(5, admitted_creator=False, admitted_author=True)
        self.assertEqual(e.exception.status, 404)
        self.assertEqual(e.exception.body, da.unknown_one(5).body)


class PrendreEtOuvrir(unittest.TestCase):
    MID, AGENT, SESSION, FIL = 5, 10, 30, 77

    def _prendre(self, base, ouvrir):
        return _jouer(adb.take_and_open(base, self.MID, self.AGENT, self.SESSION, NOW,
                                            ouvrir))

    def _prises(self, base):
        return [x for x in base.validees if x[0].startswith("INSERT INTO announcement_takes")]

    def test_la_prise_et_le_fil_ensemble(self):
        base, seen_set = _Base(), []

        async def ouvrir(con):
            seen_set.append((con, con.ouverte))
            return self.FIL
        self.assertEqual(self._prendre(base, ouvrir), (True, self.FIL))
        self.assertEqual(len(base.cons), 1)
        self.assertEqual(seen_set, [(base.cons[0], True)])  # the thread opens INSIDE the transaction
        self.assertEqual(len(self._prises(base)), 1)
        garde = [x for x in base.validees
                 if x[0].startswith("UPDATE announcement_takes SET liaison_thread_id = ?")]
        self.assertEqual(len(garde), 1)
        self.assertEqual(garde[0][1][0], self.FIL)  # the id of the 1-1 thread is on the taking

    def test_un_fil_refuse_ne_laisse_pas_de_prise(self):
        base = _Base()

        async def ouvrir(con):
            da.decide_one_to_one(self.MID, True, False)
        with self.assertRaises(RefusDomaine):
            self._prendre(base, ouvrir)
        self.assertEqual(self._prises(base), [])
        self.assertEqual(base.annulees, 1)

    def test_un_arret_entre_la_prise_et_le_fil_ne_laisse_rien(self):
        base = _Base()

        async def ouvrir(con):
            raise asyncio.CancelledError()      # the process stops here
        with self.assertRaises(asyncio.CancelledError):
            self._prendre(base, ouvrir)
        self.assertEqual(base.validees, [])

    def test_deja_prise_rien_ne_s_ouvre(self):
        base, seen_set = _Base(echoue="INSERT INTO announcement_takes"), []

        async def ouvrir(con):
            seen_set.append(con)
            return self.FIL
        self.assertEqual(self._prendre(base, ouvrir), (False, None))
        self.assertEqual(seen_set, [])
        self.assertEqual(base.validees, [])


class AnnonceurRepris(unittest.TestCase):
    """M4 + M5: the announcement keeps the session that wrote it; taken over since, its liaison is
    held by the heir: that one enters the 1-1 thread, not the closed session.
    """

    def test_le_fil_1a1_vise_l_heritiere_de_l_annonceur(self):
        from sentinel_agora.v2.services.requests import announcements as sa
        m = SimpleNamespace(author_agent=1, author_session=ANCIENNE, thread_id=9, content="x",
                            deleted_at=None, retire_a=None)
        t = SimpleNamespace(id=9, state="ouvert", team_id=7)
        v = da.Voluntary(agent_id=2, session_id=30, humain=False,
                          teams_listening=frozenset({7}))
        ouvrir = mock.AsyncMock(return_value=(mock.AsyncMock(), mock.AsyncMock()))
        with mock.patch.object(sa, "_load", mock.AsyncMock(
                return_value=(m, {"team_id": 7}, t))), \
                mock.patch.object(sa, "_voluntary", mock.AsyncMock(return_value=v)), \
                mock.patch.object(sa.adb, "taken_row", return_value=None), \
                mock.patch.object(sa.identities, "heir",
                                  mock.AsyncMock(return_value=NOUVELLE)), \
                mock.patch.object(sa.thread_actions, "open_between_liaisons", ouvrir), \
                mock.patch.object(sa.adb, "take_and_open",
                                  mock.AsyncMock(return_value=(True, 77))), \
                mock.patch.object(sa, "vue", mock.AsyncMock(return_value={})):
            out = _jouer(sa.prendre(object(), Actor("agent", 2, 30, "b@m"), 5, lecteur=1))
        self.assertEqual(ouvrir.await_args.args[4], (1, NOUVELLE))
        self.assertEqual(out["liaison_thread_id"], 77)


# -- M6: withdrawing a request requires the scope --------------------------------------------


class RetraitSousPortee(unittest.TestCase):
    ACTEUR = Actor("agent", 10, 30, "liaison@poste")
    REQUEST = SimpleNamespace(id=5, est_demande=True, thread_id=9, author_session=30)

    def _retirer(self, portee: bool):
        withdraw = mock.AsyncMock(return_value=99)
        in_scope = mock.AsyncMock(return_value=portee)
        with mock.patch.object(gestes.mdb, "get", mock.AsyncMock(return_value=self.REQUEST)), \
                mock.patch.object(gestes.thread_access, "in_scope", in_scope), \
                mock.patch.object(gestes.identities, "lineage",
                                  mock.AsyncMock(return_value=[30])), \
                mock.patch.object(gestes.tdb, "get", mock.AsyncMock(return_value=None)), \
                mock.patch.object(gestes, "decide_removal", return_value="fini"), \
                mock.patch.object(gestes, "request_kinds", return_value={"auteur"}), \
                mock.patch.object(gestes.guard, "guard_text"), \
                mock.patch.object(gestes.mdb, "withdraw_request", withdraw):
            try:
                return _jouer(gestes.withdraw_demand(object(), None, self.ACTEUR, 5,
                                                     "fini")), withdraw, in_scope
            except RefusDomaine as e:
                return e, withdraw, in_scope

    def test_hors_portee_la_demande_est_inconnue(self):
        r, withdraw, _ = self._retirer(False)
        self.assertIsInstance(r, RefusDomaine)
        self.assertEqual((r.status, r.body["error"]), (404, "inconnu"))
        self.assertNotIn("thread_id", r.body)
        withdraw.assert_not_awaited()            # no system line in the thread

    def test_sous_portee_le_retrait_passe(self):
        r, withdraw, in_scope = self._retirer(True)
        self.assertEqual(r[3], 99)
        withdraw.assert_awaited_once()
        db, tid, agent, _user, session = in_scope.await_args.args
        self.assertEqual((tid, agent, session), (9, 10, 30))


# -- M13: withdrawals and departures in one transaction ---------------------------------------


def _dans_la_transaction(valeur=1):
    """A write that notes whether its connection's transaction is still open at call time (`etats`)."""
    etats: list = []

    def note(con, *a, **k):
        etats.append(con.ouverte)
        return valeur
    m = mock.AsyncMock(side_effect=note)
    m.etats = etats
    return m


class RetraitDisposition(unittest.TestCase):
    ROW = {"id": 3, "agent_id": 10, "team_id": 7, "liaison_session_id": None,
           "granted_by": 1, "expires_at": None}
    FILS = [{"thread_id": 40, "mandate_holder": 10}, {"thread_id": 41, "mandate_holder": None}]

    def _patches(self, base):
        self.w = {"retirer": mock.AsyncMock(return_value=True),
                  "liberer": mock.AsyncMock(return_value=0),
                  "journaliser": mock.AsyncMock(),
                  "quitter": _dans_la_transaction(),
                  "ancien": mock.AsyncMock()}
        return [
            mock.patch.object(availability, "_own", mock.AsyncMock(return_value=self.ROW)),
            mock.patch.object(availability, "_user_name",
                              mock.AsyncMock(return_value="Clara")),
            mock.patch.object(availability, "_team",
                              mock.AsyncMock(return_value={"name": "Data"})),
            mock.patch.object(availability.ddb, "agent_by_id",
                              mock.AsyncMock(return_value={"name": "agent"})),
            mock.patch.object(availability.ddb, "line", mock.AsyncMock(return_value=self.ROW)),
            mock.patch.object(availability.ddb, "expired_ones", mock.AsyncMock(return_value=[3])),
            mock.patch.object(availability.ddb, "team_or_joined_threads",
                              mock.AsyncMock(return_value=self.FILS)),
            mock.patch.object(availability.ddb, "remove", self.w["retirer"]),
            mock.patch.object(availability.annonces_db, "release_after_removal",
                              self.w["liberer"]),
            mock.patch.object(availability.odb, "log", self.w["journaliser"]),
            mock.patch.object(availability.tdb, "remove_participant_in", self.w["quitter"]),
            mock.patch.object(availability.tdb, "remove_participant", self.w["ancien"]),
        ]

    def _jouer_geste(self, operation):
        base = _Base()
        ps = self._patches(base)
        for p in ps:
            p.start()
        try:
            out = _jouer(operation(base))
        finally:
            for p in reversed(ps):
                p.stop()
        return base, out

    def _verifier(self, base):
        self.assertEqual(len(base.cons), 1)
        con = base.cons[0]
        for nom in ("retirer", "liberer", "journaliser"):
            self.assertIs(self.w[nom].await_args.args[0], con, nom)
        quittes = [c.args for c in self.w["quitter"].await_args_list]
        self.assertEqual([a[1] for a in quittes], [40, 41])
        self.assertTrue(all(a[0] is con for a in quittes))
        self.assertEqual(self.w["quitter"].etats, [True, True])   # inside THE transaction
        self.w["ancien"].assert_not_awaited()

    def test_retrait_quitte_les_fils_dans_sa_transaction(self):
        base, out = self._jouer_geste(lambda b: availability.remove(b, 1, 3))
        self._verifier(base)
        self.assertEqual(out["threads_left"], [40, 41])

    def test_expiration_de_meme(self):
        base, out = self._jouer_geste(lambda b: availability.expirer(b))
        self._verifier(base)
        self.assertEqual(out, [3])


class DepartsTransactionnels(unittest.TestCase):
    PARTS = [{"thread_id": 40, "team_id": 7, "agent_id": 10, "name": "a", "machine": "m",
              "mandate_holder": 10},
             {"thread_id": 50, "team_id": 8, "agent_id": 11, "name": "b", "machine": "m",
              "mandate_holder": None}]

    def _patches(self, retire=True):
        self.w = {"quitter": _dans_la_transaction(),
                  "ancien": mock.AsyncMock(),
                  "liberer": _dans_la_transaction(0),
                  "journaliser": mock.AsyncMock(),
                  "retirer_membre": mock.AsyncMock(),
                  "retirer_d_equipe": mock.AsyncMock(return_value=retire)}
        o = people.odb
        return [
            mock.patch.object(people, "_rights", mock.AsyncMock(
                return_value=rules.Rights(platform_admin=False, role="admin"))),
            mock.patch.object(people, "_member_by_login",
                              mock.AsyncMock(return_value=(22, "membre"))),
            mock.patch.object(people.rules, "can_remove"),
            mock.patch.object(people.rules, "can_manage"),
            mock.patch.object(o, "organization", mock.AsyncMock(return_value={"name": "Acme"})),
            mock.patch.object(o, "team_row", mock.AsyncMock(
                return_value={"organization_id": 3, "name": "Data"})),
            mock.patch.object(o, "owner_count", mock.AsyncMock(return_value=2)),
            mock.patch.object(o, "team_participations",
                              mock.AsyncMock(return_value=self.PARTS)),
            mock.patch.object(o, "user", mock.AsyncMock(return_value={"login": "b"})),
            mock.patch.object(o, "drop_member", self.w["retirer_membre"]),
            mock.patch.object(o, "remove_from_team", self.w["retirer_d_equipe"]),
            mock.patch.object(o, "log", self.w["journaliser"]),
            mock.patch.object(people.annonces_db, "release_from_owner",
                              self.w["liberer"]),
            mock.patch.object(people.tdb, "remove_participant_in", self.w["quitter"]),
            mock.patch.object(people.tdb, "remove_participant", self.w["ancien"]),
        ]

    def _jouer_geste(self, operation, retire=True):
        base = _Base()
        ps = self._patches(retire)
        for p in ps:
            p.start()
        try:
            out = _jouer(operation(base))
        finally:
            for p in reversed(ps):
                p.stop()
        return base, out

    def test_depart_quitte_les_fils_et_libere_dans_sa_transaction(self):
        base, out = self._jouer_geste(lambda b: people.drop_member(b, 1, 3, "b", NOW))
        self.assertEqual(len(base.cons), 1)
        con = base.cons[0]
        self.assertIs(self.w["retirer_membre"].await_args.args[0], con)
        quittes = [c.args for c in self.w["quitter"].await_args_list]
        self.assertEqual([a[1] for a in quittes], [40, 50])
        self.assertTrue(all(a[0] is con for a in quittes))
        self.assertEqual(self.w["quitter"].etats + self.w["liberer"].etats, [True] * 3)
        self.w["ancien"].assert_not_awaited()
        lib = self.w["liberer"].await_args
        self.assertIs(lib.args[0], con)
        self.assertEqual((lib.args[1], lib.kwargs.get("org_id")), (22, 3))
        self.assertEqual(out["threads_left"], [40, 50])

    def test_retrait_d_equipe_quitte_les_fils_de_cette_equipe(self):
        base, out = self._jouer_geste(
            lambda b: people.drop_team_member(b, 1, 7, "b", NOW))
        self.assertEqual(len(base.cons), 1)
        con = base.cons[0]
        quittes = [c.args for c in self.w["quitter"].await_args_list]
        self.assertEqual([a[1] for a in quittes], [40])   # not the thread of team 8
        self.assertTrue(all(a[0] is con for a in quittes))
        self.assertEqual(self.w["quitter"].etats + self.w["liberer"].etats, [True] * 2)
        lib = self.w["liberer"].await_args
        self.assertIs(lib.args[0], con)
        self.assertEqual((lib.args[1], lib.kwargs.get("team_id")), (22, 7))
        self.assertEqual(out["threads_left"], [40])

    def test_retrait_d_equipe_sans_effet_ne_touche_a_rien(self):
        base, _ = self._jouer_geste(
            lambda b: people.drop_team_member(b, 1, 7, "b", NOW), retire=False)
        self.w["quitter"].assert_not_awaited()
        self.w["liberer"].assert_not_awaited()


if __name__ == "__main__":
    unittest.main()
