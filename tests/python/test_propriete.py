"""What a user owns is only read by them: machines, tools, sessions, quotas, inventory, Network
view, invitation candidates.

PURE tests: neither server nor database. The rule (`domain/propriete.py`) is tested alone;
each service is tested with its database reads replaced by rows written here (two users: 1 and
2, each with their machine, agent, session, account). What matters: what one sees contains
nothing of the other, and the first sees all of their own.

    .venv/bin/python -m unittest discover -s tests/python -p test_propriete.py
"""

import asyncio
import importlib
import unittest
from contextlib import ExitStack
from datetime import datetime, timezone
from unittest import mock

from sentinel_agora.v2 import context
from sentinel_agora.v2.domain import thread_scope as dp
from sentinel_agora.v2.domain import ownership as pr
from sentinel_agora.v2.domain.thread_row import Thread
from sentinel_agora.v2.domain.session import Session
from sentinel_agora.v2.errors import AgoraError

UN, DEUX = 1, 2
NOW = "2026-10-07T19:00:00.000000Z"


def aw(coro):
    return asyncio.run(coro)


def module(nom):
    """The module (and not the function of the same name that the package re-exports)."""
    return importlib.import_module(f"sentinel_agora.v2.{nom}")


def patcher(stack, mod, **fonctions):
    """Replaces reads of a module with AsyncMocks returning the given value; returns the mocks, by
    name.
    """
    out = {}
    for nom, valeur in fonctions.items():
        m = mock.AsyncMock(return_value=valeur)
        stack.enter_context(mock.patch.object(mod, nom, m))
        out[nom] = m
    return out


def session(sid, prop, machine, agent_id, **kw):
    return Session(id=sid, code=f"c{sid}", role=None, agent_id=agent_id,
                   name=f"agent-{prop}", machine=machine, agent_type="claude-code",
                   repo="depot", machine_id=10 + prop, started_at=NOW, last_seen_at=NOW,
                   proprietaire=prop, **kw)


# -- the rule ------------------------------------------------------------------------------


class Regle(unittest.TestCase):
    def test_possede(self):
        self.assertTrue(pr.owns(UN, UN))
        self.assertFalse(pr.owns(UN, DEUX))

    def test_sans_utilisateur_ni_proprietaire_rien_n_est_a_soi(self):
        """The guard closes: neither a call without a user, nor a row without a known owner sees
        anything.
        """
        self.assertFalse(pr.owns(None, UN))
        self.assertFalse(pr.owns(UN, None))
        self.assertFalse(pr.owns(None, None))

    def test_les_siens_dicts_et_objets_dans_l_ordre(self):
        items = [{"id": 1, "proprietaire": DEUX}, {"id": 2, "proprietaire": UN},
                 {"id": 3, "proprietaire": None}, {"id": 4, "proprietaire": UN}]
        self.assertEqual([x["id"] for x in pr.their_own(UN, items)], [2, 4])
        self.assertEqual(pr.their_own(None, items), [])
        objs = [session(1, UN, "a", 1), session(2, DEUX, "b", 2)]
        self.assertEqual([s.id for s in pr.their_own(DEUX, objs)], [2])

    def test_candidats_fil_personnel_les_agents_du_proprietaire(self):
        sess = [session(1, UN, "a", 1), session(2, DEUX, "b", 2)]
        ags = [{"id": 1, "proprietaire": UN}, {"id": 2, "proprietaire": DEUX}]
        s, a = pr.candidats(dp.personal(UN), sess, ags)
        self.assertEqual(([x.id for x in s], [x["id"] for x in a]), ([1], [1]))
        s, a = pr.candidats(dp.personal(DEUX), sess, ags)
        self.assertEqual(([x.id for x in s], [x["id"] for x in a]), ([2], [2]))

    def test_candidats_fil_d_equipe_aucun_agent(self):
        """An agent only enters a team thread through an availability: nobody to offer."""
        sess = [session(1, UN, "a", 1)]
        ags = [{"id": 1, "proprietaire": UN}]
        self.assertEqual(pr.candidats(dp.Scope(dp.TEAM, team_id=1), sess, ags), ([], []))

    def test_candidats_sans_utilisateur_personne(self):
        sess = [session(1, UN, "a", 1)]
        self.assertEqual(pr.candidats(dp.personal(None), sess, []), ([], []))


# -- the services, reads replaced -----------------------------------------------------------

MACHINES = {
    11: {"id": 11, "name": "sentinel", "kind": "machine", "is_operator": 0, "systeme": None,
         "capacites": None, "proprietaire": UN},
    12: {"id": 12, "name": "essai-pc", "kind": "machine", "is_operator": 0, "systeme": None,
         "capacites": None, "proprietaire": DEUX},
}
INSTALLATIONS = {
    21: {"id": 21, "machine_id": 11, "machine": "sentinel", "outil": "claude-code",
         "version": "2", "compte_id": None, "capacites": {}, "mesure_le": NOW},
    22: {"id": 22, "machine_id": 12, "machine": "essai-pc", "outil": "claude-code",
         "version": "2", "compte_id": None, "capacites": {}, "mesure_le": NOW},
}


def compte(cid, prop, machine):
    return {"id": cid, "provider": "anthropic", "libelle": f"Claude {prop}",
            "type": "abonnement", "cree_le": NOW, "cle": f"anthropic:o:{prop}",
            "proprietaire": prop,
            "capacites": {"postes": {machine: {"outils": ["claude-code"], "etat": "confirme"}}}}


COMPTES = {31: compte(31, UN, "sentinel"), 32: compte(32, DEUX, "essai-pc")}
QUOTAS = [{"compte_id": c, "fenetre": "5h", "utilisation": 10.0, "remise_le": None,
           "mesure_le": NOW, "source": "x", "fiabilite": "observe", "machine": m}
          for c, m in ((31, "sentinel"), (32, "essai-pc"))]
SESSIONS = [session(41, UN, "sentinel", 51), session(42, DEUX, "essai-pc", 52)]


class Postes(unittest.TestCase):
    def lire(self, user_id):
        mod = module("services.capabilities.hosts")
        cdb = module("db.capabilities")
        with ExitStack() as st:
            patcher(st, mod, levels=(INSTALLATIONS, COMPTES, MACHINES))
            patcher(st, cdb, quotas=QUOTAS, alias=[], choice=[], ignored_repository_rows={}, sessions_ouvertes=SESSIONS)
            patcher(st, module("db.schema"), cases_depots={}, couleurs_depots={},
                    attribuer_cases=None)
            return aw(mod.hosts(None, context.Config(), user_id=user_id))

    def test_chacun_ses_machines_sessions_comptes(self):
        for u, machine, sid, cid in ((UN, "sentinel", 41, 31), (DEUX, "essai-pc", 42, 32)):
            v = self.lire(u)
            self.assertEqual([p["machine"] for p in v["postes"]], [machine])
            self.assertEqual([s["session_id"] for p in v["postes"] for s in p["sessions"]],
                             [sid])
            self.assertEqual([i["id"] for p in v["postes"] for i in p["installations"]],
                             [cid - 10])
            self.assertEqual([c["id"] for c in v["comptes"]], [cid])
            self.assertEqual([p["comptes"] for p in v["postes"]], [[cid]])

    def test_sans_utilisateur_rien(self):
        v = self.lire(None)
        self.assertEqual((v["postes"], v["comptes"]), ([], []))


class CapacitesSession(unittest.TestCase):
    def lire(self, sid, user_id):
        mod = module("services.capabilities.effective")
        cdb = module("db.capabilities")
        by_id = {s.id: s for s in SESSIONS}
        with ExitStack() as st:
            st.enter_context(mock.patch.object(
                cdb, "session", mock.AsyncMock(side_effect=lambda db, i: by_id.get(i))))
            # tokens, quota and effort (`_soi`) have their own tests.
            patcher(st, mod, levels=(INSTALLATIONS, COMPTES, MACHINES), _self_view={})
            return aw(mod.of_the_session(None, sid, user_id=user_id))

    def test_la_sienne_oui_celle_d_autrui_404_comme_inconnue(self):
        self.assertEqual(self.lire(41, UN)["session_id"], 41)
        for sid in (42, 99):
            with self.assertRaises(AgoraError) as e:
                self.lire(sid, UN)
            self.assertEqual((e.exception.status, e.exception.body["error"]),
                             (404, "inconnu"))


class Quotas(unittest.TestCase):
    def test_quotas_les_comptes_de_l_utilisateur(self):
        mod = module("services.capabilities.accounts")
        cdb = module("db.capabilities")
        with ExitStack() as st:
            patcher(st, cdb, account_rows=list(COMPTES.values()), quotas=QUOTAS)
            for u, cid in ((UN, 31), (DEUX, 32)):
                v = aw(mod.quotas_of(None, u))
                self.assertEqual([c["id"] for c in v["comptes"]], [cid])
            self.assertEqual(aw(mod.quotas_of(None, None))["comptes"], [])

    def test_historique_borne_aux_comptes_de_l_utilisateur(self):
        mod = module("services.capabilities.accounts")
        cdb = module("db.capabilities")
        with ExitStack() as st:
            m = patcher(st, cdb, account_rows=list(COMPTES.values()), history=[])
            aw(mod.history_of(None, UN, 120))
            self.assertEqual(m["history"].call_args.kwargs["account_rows"], [31])
            aw(mod.history_of(None, None, 120))
            self.assertEqual(m["history"].call_args.kwargs["account_rows"], [])


class Pouls(unittest.TestCase):
    def test_pagine_parmi_les_agents_de_l_utilisateur(self):
        mod = module("services.sessions.pulse")
        idb = module("db.identities")
        cdb = module("db.capabilities")
        agents = [{"id": 51, "proprietaire": UN}, {"id": 52, "proprietaire": DEUX},
                  {"id": 53, "proprietaire": UN}]
        with ExitStack() as st:
            m = patcher(st, idb, owner_agents=agents, count_agents=2, pulse_page=[])
            patcher(st, cdb, installations=[])
            items, total, _ = aw(mod.pulse_list(None, context.Config(), None, None, 50, 0,
                                           user_id=UN))
            self.assertEqual(m["pulse_page"].call_args.kwargs["among"], [51, 53])
            self.assertEqual(m["count_agents"].call_args.kwargs["among"], [51, 53])
            aw(mod.pulse_list(None, context.Config(), None, None, 50, 0, user_id=None))
            self.assertEqual(m["pulse_page"].call_args.kwargs["among"], [])


class Candidats(unittest.TestCase):
    AGENTS = [{"id": 51, "name": "agent-1", "machine": "sentinel", "agent_type": "zcode",
               "repo": "d", "last_seen_at": NOW, "proprietaire": UN},
              {"id": 52, "name": "agent-2", "machine": "essai-pc", "agent_type": "zcode",
               "repo": "d", "last_seen_at": NOW, "proprietaire": DEUX}]
    # The agents of the fallback list: without an open session.
    SESS = [session(41, UN, "sentinel", 61), session(42, DEUX, "essai-pc", 62)]

    def lire(self, thread_row, portee, user_id):
        mod = module("services.thread_actions.composition")
        cdb = module("db.capabilities")
        idb = module("db.identities")
        tdb = module("db.threads")
        pdb = module("db.threads.thread_scope")
        with ExitStack() as st:
            patcher(st, cdb, sessions_ouvertes=self.SESS)
            patcher(st, idb, all_agents=self.AGENTS)
            patcher(st, tdb, participants=[])
            patcher(st, pdb, portee=portee)
            st.enter_context(mock.patch.object(
                mod.capabilities, "levels",
                mock.AsyncMock(return_value=(INSTALLATIONS, COMPTES, MACHINES))))
            return aw(mod.candidats(None, thread_row, user_id=user_id))

    @staticmethod
    def ids(v):
        return ([s["session_id"] for s in v["sessions"]], [a["handle"] for a in v["agents"]])

    def test_fil_personnel_seulement_les_agents_du_proprietaire(self):
        thread_row = Thread(id=88, type="ferme", subject="s", state="ouvert")
        v = self.lire(thread_row, dp.personal(UN), UN)
        self.assertEqual(self.ids(v), ([41], ["agent-1@sentinel"]))
        # Thread of 2, opened by 2: nothing of 1.
        v = self.lire(thread_row, dp.personal(DEUX), DEUX)
        self.assertEqual(self.ids(v), ([42], ["agent-2@essai-pc"]))

    def test_nouveau_fil_les_agents_de_l_appelant(self):
        self.assertEqual(self.ids(self.lire(None, None, DEUX)), ([42], ["agent-2@essai-pc"]))
        self.assertEqual(self.ids(self.lire(None, None, None)), ([], []))

    def test_fil_d_equipe_aucun_agent(self):
        thread_row = Thread(id=90, type="ferme", subject="s", state="ouvert")
        v = self.lire(thread_row, dp.Scope(dp.TEAM, team_id=1), UN)
        self.assertEqual(self.ids(v), ([], []))


class VueSessions(unittest.TestCase):
    def test_seulement_les_sessions_de_l_utilisateur(self):
        mod = module("services.launch.listing")
        cdb = module("db.capabilities")
        fin = mock.Mock(vue=lambda: {"mode": "non"})
        with ExitStack() as st:
            m = patcher(st, cdb, recent_sessions=SESSIONS, session_threads=[],
                        latest_messages={}, installations=[])
            patcher(st, module("db.actions"), open_actions=[], open_with_machine=[])
            # visible threads (finding 8).
            patcher(st, module("db.threads.thread_scope"), visible_threads=[])
            # the sessions' handoffs (none here).
            patcher(st, module("db.handoffs"), of_sessions=({}, {}))
            # exceptions and setting of the automatic handoff.
            patcher(st, module("db.auto_successor"), excluded_rows=set(),
                    setting={"actif": False, "seuil": 300000}, of_day=0)
            st.enter_context(mock.patch.object(mod, "contexts_end", mock.AsyncMock(
                side_effect=lambda db, c, ss: {s.id: {"lancement": None, "etat": "x",
                                                      "fin": fin} for s in ss})))
            v = aw(mod.vue(None, context.Config(), user_id=DEUX))
            self.assertEqual([s["id"] for s in v["sessions"]], [42])
            self.assertEqual(m["session_threads"].call_args.args[1], [42])
            v = aw(mod.vue(None, context.Config(), user_id=None))
            self.assertEqual(v["sessions"], [])


class SessionsMuettes(unittest.TestCase):
    def test_les_sessions_de_l_utilisateur_dans_les_fils_qu_il_voit(self):
        """A thread that 1 sees through rule 12 may carry a session of 2: it is not to be nudged by 1."""
        mod = module("services.silent_sessions")
        lignes = [{"thread_id": 88, "subject": "s", "session_id": sid, "code": f"c{sid}",
                   "role": None, "started_at": "2026-10-07T10:00:00.000000Z",
                   "push_paused_at": None, "presence": None, "pulse_state": None,
                   "name": f"agent-{p}", "machine": m, "joined_at": None,
                   "dernier_message_at": None, "dernier_humain_at": None,
                   "attend_humain": 0, "proprietaire": p}
                  for sid, p, m in ((41, UN, "sentinel"), (42, DEUX, "essai-pc"))]
        with ExitStack() as st:
            patcher(st, mod.pdb, visible_threads=[88])
            patcher(st, mod.smdb, lines=lignes)
            v = aw(mod.read(None, datetime(2026, 10, 7, 19, tzinfo=timezone.utc), 5,
                            user_id=UN))
        self.assertEqual([s["session_id"] for f in v["fils"] for s in f["sessions"]], [41])


class PourToiSessions(unittest.TestCase):
    """The context gauges and compaction requests of "For You": those of the user's sessions (the
    wiring of `user_id` in `services/ui.py` belongs to a later part).
    """

    def lire(self, **kw):
        mod = module("services.metrics")
        adb, cdb = module("db.actions"), module("db.capabilities")
        mesurees = [session(41, UN, "sentinel", 51, mesure_le=NOW, contexte_utilise=10),
                    session(42, DEUX, "essai-pc", 52, mesure_le=NOW, contexte_utilise=20)]
        actions = [mock.Mock(session_ended_at=None, cible_session=s.id, proprietaire=s.proprietaire)
                   for s in mesurees]
        with ExitStack() as st:
            patcher(st, cdb, installations=[], measured_sessions=mesurees)
            patcher(st, adb, open_actions=actions)
            st.enter_context(mock.patch.object(mod, "action_view",
                                               lambda a: {"session_id": a.cible_session}))
            st.enter_context(mock.patch.object(mod, "vue", lambda *a, **k: {
                "pourcentage": None, "contexte_utilise": 0}))
            v = aw(mod.pour_toi(None, **kw))
        return ([c["session_id"] for c in v["compactages"]],
                [s["session_id"] for s in v["sessions_contexte"]])

    def test_les_sessions_de_l_utilisateur(self):
        self.assertEqual(self.lire(user_id=DEUX), ([42], [42]))
        self.assertEqual(self.lire(user_id=None), ([], []))


class ReseauRegles(unittest.TestCase):
    """The pure pieces of the Network view: the balls of recent messages."""

    def test_recents_des_fils_visibles(self):
        vr = module("services.network_view")
        # "one's own" by owner (`author_owner`, withdrawn).
        r = {"last_id": 9, "items": [{"id": 8, "thread_id": 88, "handle": "b@sentinel",
                                      "author_owner": UN},
                                     {"id": 9, "thread_id": 90, "handle": "b@sentinel",
                                      "author_owner": UN}]}
        self.assertEqual(vr.visible_recent(r, {88}, UN),
                         {"last_id": 9, "items": [{"id": 8, "thread_id": 88,
                                                   "handle": "b@sentinel"}]})


class Reseau(unittest.TestCase):
    """The whole Network view, reads replaced: 1 sees their agents, sessions and the threads they
    see; nothing of 2.
    """

    def lire(self, user_id, visibles):
        vr = module("services.network_view")
        idb, mdb, tdb = module("db.identities"), module("db.messages"), module("db.threads")
        cdb, sdb, ddb = module("db.capabilities"), module("db.schema"), module("db.delivery")
        humans = [{"id": 15, "name": "clara", "agent_type": "humain", "repo": "aucun",
                    "last_seen_at": NOW, "user_id": UN, "machine": "sentinel"},
                   {"id": 16, "name": "essai", "agent_type": "humain", "repo": "aucun",
                    "last_seen_at": NOW, "user_id": DEUX, "machine": "essai-pc"}]
        ws = [session(41, UN, "sentinel", 51), session(42, DEUX, "essai-pc", 52)]
        rows = [{"thread_id": 88, "author_session": 41, "author_agent": 51,
                 "created_at": "2026-10-07T18:00:00.000000Z"},
                {"thread_id": 90, "author_session": 42, "author_agent": 52,
                 "created_at": "2026-10-07T18:00:00.000000Z"},
                {"thread_id": 90, "author_session": None, "author_agent": 16,
                 "created_at": "2026-10-07T18:00:00.000000Z"}]
        with ExitStack() as st:
            m = {}
            # Network reads its threads through `fils_du_reseau` (scope included); here, the user's
            # personal threads.
            dp = module("domain.thread_scope")
            m.update(patcher(st, vr.pdb, network_threads={t: dp.personal(user_id)
                                                         for t in visibles},
                             team_names={}, authors_seen={}))
            patcher(st, vr.ddb, of_owner=[])
            m.update(patcher(st, tdb, participants_of={},
                             by_ids=[Thread(id=88, type="ferme", subject="s", state="ouvert")]))
            m.update(patcher(st, mdb, window_rows=rows,
                             first_message_at=None, threads_totals={}, threads_last3={}))
            m.update(patcher(st, idb, human_agents=humans, sessions_window=ws,
                             previous_relaunches=[]))
            patcher(st, cdb, installations=[], sessions={})
            patcher(st, vr.guests_db, seen=[])   # no guest
            # the next wake-up of each thread (none, except a dedicated case).
            st.enter_context(mock.patch.object(vr.wakeups_svc, "prochains",
                                               mock.AsyncMock(return_value={})))
            # the spawns, for the sheet's effort.
            patcher(st, vr.adb, session_launches={})
            patcher(st, sdb, cases_depots={"d": 0}, couleurs_depots={}, attribuer_cases=None)
            # Audit: the levels are read once by the view, passed to `des_participants` with the sessions.
            st.enter_context(mock.patch.object(vr.capabilities_svc, "levels",
                                               mock.AsyncMock(return_value=({}, {}, {}))))
            st.enter_context(mock.patch.object(vr.capabilities_svc, "des_participants",
                                               mock.AsyncMock(side_effect=lambda db, p, **k:
                                                              [None] * len(p))))
            v = aw(vr.vue(None, context.Config(), 3, user_id=user_id))
        return v, m

    def test_mes_agents_mes_sessions_mes_fils(self):
        v, m = self.lire(UN, [88])
        self.assertEqual([s["session_id"] for s in v["window"]["sessions"]], [41])
        self.assertEqual([h["agent_id"] for h in v["window"]["humains"]], [15])
        self.assertEqual([t["id"] for t in v["window"]["threads"]], [88])
        self.assertEqual(v["window"]["counts"]["messages"], 1)
        self.assertEqual(m["by_ids"].call_args.args[1], [88])

    def test_sans_utilisateur_rien(self):
        v, m = self.lire(None, [])
        self.assertEqual((v["window"]["sessions"], v["window"]["humains"],
                          v["window"]["threads"]), ([], [], []))
        self.assertEqual(m["by_ids"].call_args.args[1], [])


if __name__ == "__main__":
    unittest.main()
