"""The Network view folds a chain of handoffs into a single node, counts the activity of the last
10 minutes and makes deliveries circulate. PURE tests: neither server nor database (the reads
of `fenetre` are replaced by rows written here, as in `test_propriete`).

- **Handoff chain** (`domain/chains.replier`): each seen session attaches to the most recent
  of its chain among the seen ones (`tete`), which carries the number of handoffs of its whole
  lineage (`relayee`) and the root's code (the node's stable key, `chaine`).
- **Folded window** (`services/vue_reseau.fenetre`): a single node per chain, messages
  cumulated, threads and members attached to the head.
- **Recent activity** (`vue_reseau.activite_recente`): messages since the threshold, per
  session, per thread, per pair.
- **Deliveries** (`vue_reseau.recents_visibles`): those of the Network threads and the user's
  sessions only, without the owner.
- **Lighter response** (`vue_reseau.vue`): `window`, `window_s`, nothing else (no more `now`,
  read from the `Date` headers by the front); these are the only keys the front reads
  (`reseau.js`, `app.js`).

    cd ~/projects/perso/agora && .venv/bin/python -m unittest discover -s tests/python -p test_reseau_540_549.py
"""

import dataclasses
import re
import unittest
from contextlib import ExitStack
from datetime import datetime, timedelta, timezone
from pathlib import Path
from unittest import mock

from sentinel_agora.v2 import context
from sentinel_agora.v2.domain import chains as C
from sentinel_agora.v2.domain.thread_row import Thread
from test_propriete import UN, DEUX, aw, module, patcher, session

ICI = Path(__file__).resolve().parents[2]
JS = ICI / "sentinel_agora" / "v2" / "static" / "js"


class Replier(unittest.TestCase):
    # 1 -> 5 -> 9: two handoffs; 20 alone; 30 -> 31: one handoff.
    PRECEDENT = {5: 1, 9: 5, 31: 30}

    def test_chaine_entiere_vue(self):
        r = C.fold(self.PRECEDENT, [1, 5, 9, 20])
        self.assertEqual(r.tete, {1: 9, 5: 9, 9: 9, 20: 20})
        self.assertEqual(r.relayee, {9: 2, 20: 0})
        self.assertEqual(r.replies, {9: [1, 5], 20: []})
        self.assertEqual(r.racine, {1: 1, 5: 1, 9: 1, 20: 20})

    def test_la_tete_absente_de_la_vue(self):
        """The successor has neither spoken nor given a sign of life: the most recent of the seen ones
        carries the chain, and counts the handoffs of its own lineage.
        """
        r = C.fold(self.PRECEDENT, [1, 5])
        self.assertEqual(r.tete, {1: 5, 5: 5})
        self.assertEqual(r.relayee, {5: 1})

    def test_seule_la_releve_vue(self):
        """The old one wrote nothing over the period: one node, which still says its past handoffs."""
        r = C.fold(self.PRECEDENT, [9, 31])
        self.assertEqual(r.tete, {9: 9, 31: 31})
        self.assertEqual(r.relayee, {9: 2, 31: 1})
        self.assertEqual(r.racine, {9: 1, 31: 30})

    def test_sans_relais_rien_ne_bouge(self):
        r = C.fold({}, [3, 4])
        self.assertEqual(r.tete, {3: 3, 4: 4})
        self.assertEqual(r.relayee, {3: 0, 4: 0})

    def test_branches_vers_la_plus_recente(self):
        """Two successors of the same session (abnormal case): a single node, the most recent."""
        r = C.fold({5: 1, 7: 1}, [1, 5, 7])
        self.assertEqual(r.tete, {1: 7, 5: 7, 7: 7})

    def test_un_cycle_ne_boucle_pas(self):
        r = C.fold({1: 2, 2: 1}, [1, 2])
        self.assertEqual(set(r.tete.values()), {2})

    def test_cumuler(self):
        self.assertEqual(C.accumulate({(88, 1): 2, (88, 9): 3, (90, 1): 1},
                                   lambda k: (k[0], {1: 9}.get(k[1], k[1]))),
                         {(88, 9): 5, (90, 9): 1})

    def test_cumuler_series(self):
        s = {(88, 1): [1, 0, 2], (88, 9): [0, 3, 1], (90, 1): [1, 1, 0]}
        self.assertEqual(C.accumulate_series(s, lambda k: (k[0], {1: 9}.get(k[1], k[1]))),
                         {(88, 9): [1, 3, 3], (90, 9): [1, 1, 0]})
        self.assertEqual(s[(88, 1)], [1, 0, 2])


MAINTENANT = datetime(2026, 10, 9, 17, 0, tzinfo=timezone.utc)


def a(minutes):
    """A message time, `minutes` before MAINTENANT."""
    return (MAINTENANT - timedelta(minutes=minutes)).strftime("%Y-%m-%dT%H:%M:%S.%fZ")


class Activite(unittest.TestCase):
    def test_compte_depuis_le_seuil(self):
        vr = module("services.network_view")
        rows = [{"thread_id": 88, "author_session": 1, "author_agent": 51, "created_at": a(2)},
                {"thread_id": 88, "author_session": 1, "author_agent": 51, "created_at": a(9)},
                {"thread_id": 88, "author_session": 1, "author_agent": 51, "created_at": a(11)},
                {"thread_id": 90, "author_session": 2, "author_agent": 52, "created_at": a(1)},
                {"thread_id": 90, "author_session": None, "author_agent": 15, "created_at": a(3)},
                {"thread_id": 90, "author_session": None, "author_agent": 99, "created_at": a(3)}]
        r = vr.recent_activity(rows, MAINTENANT - timedelta(minutes=10), {15})
        self.assertEqual(r.par_session, {1: 2, 2: 1})
        self.assertEqual(r.par_fil, {88: 2, 90: 3})
        self.assertEqual(r.par_couple, {(88, 1): 2, (90, 2): 1})
        self.assertEqual(r.par_couple_humain, {(90, 15): 1})


def lignee(*maillons):
    """The rows of `identities.precedents_relance`: (id, previous)."""
    return [{"id": i, "code": f"c{i}", "precedent": p} for i, p in maillons]


class Fenetre(unittest.TestCase):
    """The folded period: 41 (ended) -> 43, successor in the same chain; 44 without handoff. Thread
    88: 41 spoke there (2), 43 too (1, recent).
    """

    def lire(self, rows, ws, chains, membres=None, launches=None, reveils=None, guests=None):
        vr = module("services.network_view")
        idb, mdb, tdb = module("db.identities"), module("db.messages"), module("db.threads")
        cdb, sdb = module("db.capabilities"), module("db.schema")
        humans = [{"id": 15, "name": "clara", "agent_type": "humain", "repo": "aucun",
                    "last_seen_at": a(0), "user_id": UN, "machine": "sentinel"}]
        last3 = {88: [{"id": 3, "author_code": "c41", "author_name": "agent-1",
                       "created_at": a(20), "summary": "s", "content": "x"}]}
        with ExitStack() as st:
            patcher(st, vr.pdb, authors_seen={})
            # by default, agent 51 takes part at agent level (all its open sessions keep their line).
            if membres is None:
                pt = module("domain.participant").Participant
                membres = {88: [pt(agent_id=51, role="membre", session_id=None)]}
            patcher(st, tdb, participants_of=membres,
                    by_ids=[Thread(id=88, type="ferme", subject="s", state="ouvert")])
            patcher(st, mdb, window_rows=rows, first_message_at=None, threads_totals={},
                    threads_last3=last3)
            patcher(st, idb, human_agents=humans, sessions_window=ws,
                    previous_relaunches=chains)
            patcher(st, cdb, installations=[], sessions={})
            # the gateway guests (none, except a dedicated case).
            patcher(st, vr.guests_db, seen=guests or [])
            # the next wake-up of each thread (none, except a dedicated case).
            st.enter_context(mock.patch.object(vr.wakeups_svc, "prochains",
                                               mock.AsyncMock(return_value=reveils or {})))
            # the spawns, for the sheet's effort.
            patcher(st, vr.adb, session_launches=launches or {})
            patcher(st, sdb, cases_depots={"depot": 0}, couleurs_depots={}, attribuer_cases=None)
            # Audit: the levels are read once by the view, passed to `des_participants` with the sessions.
            st.enter_context(mock.patch.object(vr.capabilities_svc, "levels",
                                               mock.AsyncMock(return_value=({}, {}, {}))))
            st.enter_context(mock.patch.object(vr.capabilities_svc, "des_participants",
                                               mock.AsyncMock(side_effect=lambda db, p, **k:
                                                              [None] * len(p))))
            return aw(vr.fenetre(None, context.Config(), MAINTENANT, 3, user_id=UN,
                                 visible=[88]))

    def rows(self):
        return [{"thread_id": 88, "author_session": 41, "author_agent": 51, "created_at": a(40)},
                {"thread_id": 88, "author_session": 41, "author_agent": 51, "created_at": a(35)},
                {"thread_id": 88, "author_session": 43, "author_agent": 51, "created_at": a(4)},
                {"thread_id": 88, "author_session": 44, "author_agent": 51, "created_at": a(50)}]

    def sessions(self):
        return [session(41, UN, "sentinel", 51, ended_at=a(30), end_reason="relancee"), session(43, UN, "sentinel", 51),
                session(44, UN, "sentinel", 51)]

    def test_le_prochain_reveil_du_fil(self):
        # the thread carries its next active wake-up ({a, texte}); without a wake-up, null (no
        # pictogram).
        without_value = self.lire(self.rows(), self.sessions(), lignee((43, 41), (41, 40), (40, None)))
        self.assertIsNone(without_value["threads"][0]["prochain_reveil"])
        pr = {"a": "2026-10-09T13:00:00Z", "texte": "point"}
        avec = self.lire(self.rows(), self.sessions(), lignee((43, 41), (41, 40), (40, None)),
                         reveils={88: pr})
        self.assertEqual(avec["threads"][0]["prochain_reveil"], pr)

    def test_un_noeud_par_chaine(self):
        w = self.lire(self.rows(), self.sessions(), lignee((43, 41), (41, 40), (40, None)))
        by_id = {s["session_id"]: s for s in w["sessions"]}
        self.assertEqual(sorted(by_id), [43, 44])
        t = by_id[43]
        self.assertEqual(t["messages"], 3)
        self.assertEqual(t["threads"], [{"thread_id": 88, "messages": 3}])
        # The lineage: 40 -> 41 -> 43, two handoffs; the key remains that of the root.
        self.assertEqual(t["relayee"], 2)
        self.assertEqual(t["chaine"], "c40")
        self.assertEqual(t["relais_codes"], ["c41"])
        self.assertEqual(by_id[44]["relayee"], 0)
        self.assertEqual(by_id[44]["chaine"], "c44")
        thread_row = w["threads"][0]
        self.assertEqual([{k: v for k, v in s.items() if k != "series"} for s in thread_row["sessions"]],
                         [{"code": "c43", "messages": 3, "recents": 1},
                          {"code": "c44", "messages": 1, "recents": 0}])
        # The last message of the old one reads under the head's name.
        self.assertEqual(thread_row["last3"][0]["author_code"], "c43")
        self.assertEqual(w["counts"]["messages"], 4)

    def test_activite_recente_exposee(self):
        w = self.lire(self.rows(), self.sessions(), lignee((43, 41), (41, None)))
        by_id = {s["session_id"]: s for s in w["sessions"]}
        self.assertEqual(by_id[43]["recents"], 1)
        self.assertEqual(by_id[44]["recents"], 0)
        self.assertEqual(w["threads"][0]["recents"], 1)
        self.assertEqual(w["thresholds"]["recents_min"], 10)

    def test_series_par_lien(self):
        """the timeline per link, over the thread's slices (3 h: 36 slices of 5 min); the old one of the
        chain cumulates on the head.
        """
        rows = self.rows() + [{"thread_id": 88, "author_session": None, "author_agent": 15,
                               "created_at": a(4)}]
        w = self.lire(rows, self.sessions(), lignee((43, 41), (41, None)))
        thread_row = w["threads"][0]

        def serie(*tranches):
            s = [0] * 36
            for k in tranches:
                s[k] += 1
            return s

        par_code = {s["code"]: s["series"] for s in thread_row["sessions"]}
        # Slices are aligned on the grid (start = 17:00, rounded to the 5 min bucket, minus 175 min =
        # 14:05; the last slice [17:00, 17:05), partial, contains MAINTENANT); a message from m minutes
        # ago falls in slice floor((175 - m) / 5).
        self.assertEqual(par_code, {"c43": serie(27, 28, 34), "c44": serie(25)})
        self.assertEqual([h["series"] for h in thread_row["humains"]], [serie(34)])
        self.assertEqual(thread_row["series"], [sum(x) for x in zip(*par_code.values(),
                                                             thread_row["humains"][0]["series"])])

    def test_membre_muet_de_l_ancienne_rattache_a_la_tete(self):
        """A participation set on the old one (not transferred yet) does not draw a line to a vanished
        node: it targets the head.
        """
        p = module("domain.participant").Participant
        membres = {88: [p(agent_id=51, role="membre", session_id=41)]}
        rows = [r for r in self.rows() if r["author_session"] != 43]
        w = self.lire(rows, self.sessions(), lignee((43, 41), (41, None)), membres)
        thread_row = w["threads"][0]
        # 44 wrote but no longer takes part: no more line.
        self.assertEqual([x["code"] for x in thread_row["sessions"]], ["c43"])
        self.assertEqual(thread_row["membres"], [])

    def test_session_partie_du_fil_plus_de_trait(self):
        """44 wrote then left the thread (only 43 takes part): no more solid line; the thread's messages
        remain counted.
        """
        p = module("domain.participant").Participant
        membres = {88: [p(agent_id=51, role="membre", session_id=43)]}
        w = self.lire(self.rows(), self.sessions(), lignee((43, 41), (41, None)), membres)
        thread_row = w["threads"][0]
        self.assertEqual([x["code"] for x in thread_row["sessions"]], ["c43"])
        self.assertEqual(thread_row["messages"], 4)
        self.assertEqual(sum(thread_row["series"]), 4)
        by_id = {s["session_id"]: s for s in w["sessions"]}
        self.assertEqual(by_id[44]["messages"], 1)
        self.assertEqual(by_id[44]["threads"], [])
        self.assertEqual(by_id[43]["threads"], [{"thread_id": 88, "messages": 3}])

    def test_session_terminee_participante_sans_trait(self):
        """a participation whose session has ended draws no line."""
        p = module("domain.participant").Participant
        membres = {88: [p(agent_id=51, role="membre", session_id=44)]}
        ss = [session(43, UN, "sentinel", 51),
              session(44, UN, "sentinel", 51, ended_at=a(1), end_reason="x")]
        w = self.lire(self.rows(), ss, lignee((43, 41), (41, None)), membres)
        self.assertEqual(w["threads"][0]["sessions"], [])
        self.assertEqual(w["h"], 3)

    def test_window_h_keeps_requested_hours_with_session_members(self):
        """Session-scoped thread members must not shadow the requested window duration."""
        p = module("domain.participant").Participant
        membres = {88: [p(agent_id=51, role="membre", session_id=43)]}
        w = self.lire(self.rows(), self.sessions(), lignee((43, 41), (41, None)), membres)
        self.assertEqual(w["h"], 3)

    def test_effort_de_la_session(self):
        """the sheet says the effort requested at spawn; without spawn or measurement, null (the tool's
        default).
        """
        launch_row = {43: mock.Mock(parametres={"raisonnement": "medium"})}
        w = self.lire(self.rows(), self.sessions(), lignee((43, 41), (41, None)), launches=launch_row)
        by_id = {s["session_id"]: s for s in w["sessions"]}
        self.assertEqual(by_id[43]["effort"], {"niveau": "medium", "source": "lancement"})
        self.assertTrue(all(s["effort"] is None for s in w["sessions"] if s["session_id"] != 43))

    def test_vie_de_la_session(self):
        """a session carries its life, for the replay: the start of its chain (the oldest of its seen
        sessions) and its end (null: open).
        """
        ws = self.sessions()
        ws[0] = dataclasses.replace(ws[0], started_at=a(90))
        ws[1] = dataclasses.replace(ws[1], started_at=a(30))
        ws.append(session(45, UN, "sentinel", 51, ended_at=a(2)))
        rows = self.rows() + [{"thread_id": 88, "author_session": 45, "author_agent": 51,
                               "created_at": a(3)}]
        w = self.lire(rows, ws, lignee((43, 41), (41, None)))
        by_id = {s["session_id"]: s for s in w["sessions"]}
        self.assertEqual(by_id[43]["started_at"], a(90))
        self.assertIsNone(by_id[43]["ended_at"])
        self.assertEqual(by_id[44]["started_at"], ws[2].started_at)
        self.assertEqual(by_id[45]["ended_at"], a(2))
        self.assertEqual(by_id[45]["state"], "terminee")

    def test_sans_relais_rien_ne_change(self):
        w = self.lire(self.rows(), self.sessions(), [])
        self.assertEqual(sorted(s["session_id"] for s in w["sessions"]), [41, 43, 44])


class Livraisons(unittest.TestCase):
    def test_fils_de_reseau_et_sessions_a_soi(self):
        vr = module("services.network_view")
        r = {"last_id": 9, "items": [], "livre_le": "t",
             "livraisons": [
                 {"session_code": "c41", "thread_id": 88, "upto": 9, "at": "t", "owner": UN},
                 {"session_code": "c42", "thread_id": 88, "upto": 9, "at": "t", "owner": DEUX},
                 {"session_code": "c43", "thread_id": 90, "upto": 9, "at": "t", "owner": UN}]}
        v = vr.visible_recent(r, {88}, UN)
        self.assertEqual(v["livraisons"], [{"session_code": "c41", "thread_id": 88,
                                            "upto": 9, "at": "t"}])
        self.assertEqual(v["livre_le"], "t")

    def test_sans_livraisons_la_reponse_d_avant(self):
        vr = module("services.network_view")
        r = {"last_id": 9, "items": []}
        self.assertEqual(vr.visible_recent(r, {88}, UN), {"last_id": 9, "items": []})


class ReponseAllegee(unittest.TestCase):
    """The response of `/v2/ui/overview`: only what the front reads."""

    def test_cles_de_la_reponse(self):
        vr = module("services.network_view")
        with ExitStack() as st:
            patcher(st, vr.pdb, network_threads={})
            patcher(st, vr.ddb, of_owner=[])
            st.enter_context(mock.patch.object(vr, "fenetre", mock.AsyncMock(return_value={})))
            v = aw(vr.vue(None, context.Config(), 3, user_id=UN))
        # No more `now` (it changed at each read, the 304 was dead); the interface reads the server time
        # from the `Date` headers of its responses.
        self.assertEqual(set(v), {"window", "liaisons", "sharing", "organizations", "teams", "window_s"})

    def test_le_front_ne_lit_rien_d_autre(self):
        """The only top-level fields the front reads on the response (`ov.<field>` in the view modules,
        and `notePulseClock(ov)`).
        """
        lus = set()
        for f in ("network.js", "network-scene.js", "app.js"):
            lus |= set(re.findall(r"\bov\.([a-z_]+)", (JS / f).read_text()))
        self.assertEqual(lus, {"window", "teams"})
        pouls = (JS / "state.js").read_text()
        corps = pouls[pouls.index("export function notePulseClock"):]
        corps = corps[:corps.index("\n}\n")]
        self.assertEqual(set(re.findall(r"page\.([a-z_]+)", corps)) & {"now", "window_s"},
                         {"window_s"})


if __name__ == "__main__":
    unittest.main()


class Invites(unittest.TestCase):
    """the gateway guest (agent 70, without session) is a node at the level of humans, marked
    `invite`, with its thread.
    """

    lire, rows, sessions = Fenetre.lire, Fenetre.rows, Fenetre.sessions

    INVITE = {"id": 70, "name": "Jean (invité)", "agent_type": "invite", "repo": "aucun",
              "last_seen_at": None, "machine": "interface", "thread_id": 88, "nom": "Jean",
              "active": 1, "active_le": None, "revoque_le": None, "expire_le": None}

    def test_l_invite_qui_parle(self):
        rows = self.rows() + [{"thread_id": 88, "author_session": None, "author_agent": 70,
                               "created_at": a(3)}]
        w = self.lire(rows, self.sessions(), [], guests=[self.INVITE])
        self.assertEqual([x["handle"] for x in w["humains"]], ["clara@sentinel"])
        (inv,) = w["invites"]
        self.assertEqual((inv["invite"], inv["nom"], inv["thread_id"], inv["active"],
                          inv["messages"], inv["recents"]), (True, "Jean", 88, True, 1, 1))
        self.assertEqual(inv["threads"], [{"thread_id": 88, "messages": 1}])
        (h,) = w["threads"][0]["humains"]
        self.assertTrue(h["invite"])
        self.assertEqual((w["threads"][0]["invites"], w["counts"]["invites"]), (1, 1))

    def test_sans_invite(self):
        w = self.lire(self.rows(), self.sessions(), [])
        self.assertEqual((w["invites"], w["counts"]["invites"], w["threads"][0]["invites"]),
                         ([], 0, 0))
