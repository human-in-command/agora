"""System texts and errors name someone else's identity by their name, without their machine;
"mine or someone else's" is decided by OWNER, never by handle (verification audit, part V2b:
F3, F4, F5, R7, "For You", Network view).

Pure rules, without server or database:

- **Signatures** (F4, m8, `domain/thread_rules`): the human signs with their displayed name
  (`signataire`), the operator with the name of their user, never with their machine; an
  agent, in a team thread, with its name alone.
- **Team removal** (F3, `services/personnes`): the system line names the leaving agent by its
  name.
- **Refusals** (F5, `services/participants`, `domain/thread_rules`): `agent_ambigu`,
  `session_a_preciser`, `session_close`, `agent_d_autrui`.
- **Ariane** (F4, F5, R7): the operator signs with their name; the human row belongs to its
  user (`a.user_id`), not to the machine's owner.
- **For You**: the author of someone else's question or excerpt by their name.
- **Network view**: real-time balls and Ariane log, by owner; two « claude@laptop » at two
  owners no longer get confused.
- **Non-regression**: the user, the only real one, sees `name@machine` of their own agents,
  to the byte, in their personal threads.

cd ~/projects/perso/agora && .venv/bin/python -m unittest discover -s tests/python -p test_audit_v2b.py
"""

import asyncio
import sys
import unittest
from pathlib import Path
from types import SimpleNamespace

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2 import actor as AC  # noqa: E402
from sentinel_agora.v2.actor import Actor  # noqa: E402
from sentinel_agora.v2.db.delivery import breadcrumbs as DA  # noqa: E402
from sentinel_agora.v2.domain import events as EV  # noqa: E402
from sentinel_agora.v2.domain import thread_rules as FR  # noqa: E402
from sentinel_agora.v2.domain import thread_scope as DP  # noqa: E402
from sentinel_agora.v2.domain.thread_row import Thread  # noqa: E402
from sentinel_agora.v2.domain.identity import Target, Identity  # noqa: E402
from sentinel_agora.v2.domain.refus import RefusDomaine  # noqa: E402
from sentinel_agora.v2.domain.session import Session  # noqa: E402
from sentinel_agora.v2.services import breadcrumbs as AR  # noqa: E402
from sentinel_agora.v2.services import participants as PA  # noqa: E402
from sentinel_agora.v2.services import people as PE  # noqa: E402
from sentinel_agora.v2.services import ui as U  # noqa: E402
from sentinel_agora.v2.services import network_view as VR  # noqa: E402

A, B = 1, 2               # two owners
CHEZ_A, CHEZ_B = 10, 20   # their « claude » agents, each on its « laptop » machine

PERSO = Thread(id=5, type="ferme", state="ouvert", subject="s", scope="personal",
            owner_user_id=A)
TEAM = Thread(id=6, type="ferme", state="ouvert", subject="s", scope="team", team_id=3)

AGENT = Actor("agent", CHEZ_A, 7, "claude@laptop")
HUMAIN = Actor("humain", 15, None, "clara@sentinel", "Clara")
OPERATEUR = Actor("operateur", None, None, "sentinel", "Clara", user_id=A)
OPERATEUR_SANS_NOM = Actor("operateur", None, None, "sentinel", user_id=A)


def cible(agent_id=CHEZ_B, code=None, ended=None):
    return Target(Identity("claude", "laptop", "claude", "depot-secret"),
                 session_id=7 if code else None, session_code=code,
                 agent_id=agent_id, session_ended=ended)


def sans_laptop(test, x):
    test.assertNotIn("laptop", repr(x))
    test.assertNotIn("sentinel", repr(x))


class SansMachine(unittest.TestCase):
    def test_formes(self):
        self.assertEqual(FR.without_machine("claude@laptop"), "claude")
        self.assertEqual(FR.without_machine("claude@laptop#k4f2"), "claude#k4f2")
        self.assertEqual(FR.without_machine("claude@laptop « Liaison »"), "claude « Liaison »")
        self.assertEqual(FR.without_machine("claude"), "claude")
        self.assertIsNone(FR.without_machine(None))

    def test_nom_dans_le_fil(self):
        self.assertEqual(FR.name_within("claude@laptop#k4f2", PERSO), "claude@laptop#k4f2")
        self.assertEqual(FR.name_within("claude@laptop#k4f2", TEAM), "claude#k4f2")
        self.assertEqual(FR.name_within("claude@laptop", None), "claude@laptop")


class Signatures(unittest.TestCase):
    """F4, m8: who signs a system line."""

    def test_humain_par_son_nom(self):
        for t in (PERSO, TEAM, None):
            self.assertEqual(FR.who_signs(HUMAIN, t), "Clara")
        self.assertEqual(FR.who_invites(HUMAIN), {"par": "humain", "qui": "Clara"})
        self.assertEqual(FR.signalled(HUMAIN, PERSO)["qui"], "Clara")

    def test_operateur_par_le_nom_de_son_utilisateur(self):
        self.assertEqual(FR.who_invites(OPERATEUR), {"par": "operateur", "qui": "Clara"})
        self.assertEqual(FR.who_invites(OPERATEUR_SANS_NOM)["qui"], "l'opérateur")
        self.assertEqual(FR.signalled(OPERATEUR, PERSO), {"par": "operateur", "qui": "Clara"})
        self.assertIsNone(FR.signalled(OPERATEUR_SANS_NOM, PERSO)["qui"])
        self.assertEqual(EV.texte("reouverture", {**FR.signalled(OPERATEUR, PERSO),
                                                  "motif": "m"}),
                         "Thread reopened by operator Clara: m")
        self.assertEqual(EV.texte("reouverture", {**FR.signalled(OPERATEUR_SANS_NOM, PERSO),
                                                  "motif": "m"}),
                         "Thread reopened by the operator: m")
        self.assertEqual(EV.texte("fermeture", {"par": "operateur", "qui": None,
                                                "conclusion": "c"}),
                         "Closed by the operator, not its creator. Conclusion: c")

    def test_l_operateur_porte_le_nom_de_son_utilisateur(self):
        op = SimpleNamespace(machine="sentinel", user_id=A, user_name="Clara")
        self.assertEqual(AC.from_operator(op).nom, "Clara")
        self.assertEqual(AC.from_operator(op).signataire, "sentinel")  # unchanged
        login = SimpleNamespace(machine="sentinel", user_id=A, user_name=None, user_login="clara")
        self.assertEqual(AC.from_operator(login).nom, "clara")
        self.assertIsNone(AC.from_operator(SimpleNamespace(machine="sentinel")).nom)

    def test_agent_entier_dans_son_fil_personnel(self):
        self.assertEqual(FR.signalled(AGENT, PERSO), {"par": "agent", "qui": "claude@laptop"})
        self.assertEqual(FR.signalled(AGENT), {"par": "agent", "qui": "claude@laptop"})
        self.assertEqual(FR.who_invites(AGENT, PERSO)["qui"], "claude@laptop")

    def test_agent_par_son_nom_dans_un_fil_d_equipe(self):
        self.assertEqual(FR.signalled(AGENT, TEAM), {"par": "agent", "qui": "claude"})
        self.assertEqual(FR.who_invites(AGENT, TEAM)["qui"], "claude")

    def test_reouverture_renommage_but(self):
        g = {"participant", "createur"}
        ferme = Thread(id=6, type="ferme", state="ferme", subject="s", scope="team", team_id=3,
                    closed_reason="volontaire")
        self.assertEqual(FR.decide_reopening(AGENT, g, ferme, "m")["qui"], "claude")
        self.assertEqual(FR.decide_rename(AGENT, g, TEAM, "Nouveau sujet du fil")["qui"], "claude")
        self.assertEqual(FR.decide_goal(AGENT, g, TEAM, "x")["qui"], "claude")
        self.assertEqual(FR.decide_goal(AGENT, g, PERSO, "x")["qui"], "claude@laptop")

    def test_fermeture(self):
        g = {"participant"}
        d = FR.decide_closing(AGENT, g, TEAM, "autre@machine-b", "c", True)
        self.assertEqual((d["qui"], d["createur"]), ("claude", "autre"))
        d = FR.decide_closing(AGENT, g, PERSO, "autre@sentinel", "c", True)
        self.assertEqual((d["qui"], d["createur"]), ("claude@laptop", "autre@sentinel"))
        d = FR.decide_closing(OPERATEUR, {"operateur"}, TEAM, "x@y", "c", False)
        self.assertEqual(d["qui"], "Clara")


class Retrait(unittest.TestCase):
    """F4 (removal from a thread), F5 (`agent_d_autrui`)."""

    def test_par_l_interface_signe_l_humain_par_son_nom(self):
        d = FR.decide_removal(HUMAIN, PERSO, "claude@laptop#k4f2", False, False)
        self.assertEqual(d["qui"], "Clara")
        self.assertEqual(d["retire"], "claude@laptop#k4f2")
        self.assertEqual(EV.texte("retrait", d),
                         "claude@laptop#k4f2 removed from thread by Clara (via UI)")

    def test_par_l_operateur(self):
        self.assertEqual(FR.decide_removal(OPERATEUR, PERSO, "c@m", False, False)["qui"],
                         "Clara")
        self.assertEqual(FR.decide_removal(OPERATEUR_SANS_NOM, PERSO, "c@m", False,
                                            False)["qui"], "l'opérateur")

    def test_dans_un_fil_d_equipe(self):
        d = FR.decide_removal(HUMAIN, TEAM, "claude@laptop#k4f2", False, True)
        self.assertEqual(d["retire"], "claude#k4f2")
        sans_laptop(self, EV.texte("retrait", d))
        d = FR.decide_removal(AGENT, TEAM, "claude@laptop#k4f2", True, False,
                               oneself=True, successeur="autre@machine-b")
        self.assertEqual((d["qui"], d["retire"], d["createur"]),
                         ("claude", "claude#k4f2", "autre"))

    def test_agent_d_autrui_sans_sa_machine(self):
        with self.assertRaises(RefusDomaine) as e:
            FR.decide_owner_removal(A, B, "claude@laptop#k4f2", 6)
        self.assertEqual(e.exception.body["error"], "agent_d_autrui")
        sans_laptop(self, e.exception.body)
        self.assertIn("claude#k4f2", e.exception.body["why"])


class RetraitEquipe(unittest.TestCase):
    """F3: removal or departure from a team."""

    P = {"thread_id": 6, "agent_id": CHEZ_B, "name": "claude", "machine": "laptop",
         "mandate_holder": CHEZ_B}

    def test_le_nom_seul(self):
        retire, data, lift = PE.leave_data(self.P, {"par": "equipe", "equipe": "Data"},
                                                "a été retiré de l'équipe Data")
        self.assertEqual(retire, "claude")
        self.assertEqual(data["retire"], "claude")
        self.assertTrue(data["mandat_leve"])
        sans_laptop(self, (data, lift, EV.texte("retrait", data)))

    def test_sans_mandat(self):
        _, data, lift = PE.leave_data({**self.P, "mandate_holder": 99},
                                           {"par": "depart", "organisation": "O"}, "x")
        self.assertFalse(data["mandat_leve"])
        self.assertIsNone(lift)


class Refus(unittest.TestCase):
    """F5: resolution refusals name someone else's target by its name."""

    CANDS = [Session(id=1, code="k4f2", role="Liaison"), Session(id=2, code="zuxo")]

    def test_lecteur(self):
        self.assertEqual(PA.reader_of(B, None), B)
        self.assertEqual(PA.reader_of(None, DP.personal(A)), A)
        self.assertIsNone(PA.reader_of(None, DP.Scope(DP.TEAM, team_id=3)))
        self.assertEqual(PA.seen_by("claude@laptop#k4f2", B, A), "claude#k4f2")
        self.assertEqual(PA.seen_by("claude@laptop#k4f2", A, A), "claude@laptop#k4f2")
        self.assertEqual(PA.seen_by("claude@laptop", A, None), "claude")

    def test_session_a_preciser_d_autrui(self):
        e = PA.session_to_specify(cible(), self.CANDS, "le signal", to_self=False)
        sans_laptop(self, e.body)
        self.assertEqual([s["ref"] for s in e.body["sessions"]], ["claude#k4f2", "claude#zuxo"])
        self.assertEqual(e.body["agent"], "claude")

    def test_session_a_preciser_a_soi_inchangee(self):
        e = PA.session_to_specify(cible(CHEZ_A), self.CANDS, "le signal", to_self=True)
        self.assertEqual(e.body, PA.session_to_specify(cible(CHEZ_A), self.CANDS,
                                                       "le signal").body)
        self.assertEqual(e.body["agent"], "claude@laptop")
        self.assertEqual(e.body["sessions"][0]["ref"], "claude@laptop#k4f2")

    def test_session_close(self):
        c = cible(code="k4f2", ended="hier")
        e = PA.session_close(c, to_self=False)
        sans_laptop(self, e.body)
        self.assertEqual(e.body["agent"], "claude")
        self.assertEqual(PA.session_close(c, to_self=True).body, PA.session_close(c).body)
        self.assertEqual(PA.session_close(c).body["agent"], "claude@laptop")

    def test_agent_ambigu(self):
        rows = [cible(CHEZ_A), cible(CHEZ_B)]
        self.assertEqual(PA.candidates_seen(rows, {CHEZ_A: A, CHEZ_B: B}, A),
                         ["claude@laptop", "claude"])
        self.assertEqual(PA.candidates_seen(rows, {CHEZ_A: A, CHEZ_B: B}, None),
                         ["claude", "claude"])


class Ariane(unittest.TestCase):
    """F4: the operator in Ariane; R7: the owner of a human row."""

    def test_operateur_par_son_nom(self):
        self.assertEqual(AR.label_operator(OPERATEUR), "l'opérateur Clara")
        self.assertEqual(AR.label_operator(OPERATEUR_SANS_NOM), "l'opérateur")

    def _sql(self, f, *args):
        vu = []

        class Db:
            async def fetchone(self, sql, params=()):
                vu.append(sql)
                return {"name": "clara", "machine": "sentinel", "owner": A}

            async def fetchall(self, sql, params=()):
                vu.append(sql)
                return []
        asyncio.run(f(Db(), *args))
        return vu[0]

    def test_ligne_humaine_a_son_utilisateur(self):
        sql = self._sql(DA.agent_seen_by, 15, A)
        self.assertIn("a.user_id IS NOT NULL THEN a.user_id", sql)

    def test_journal_porte_les_proprietaires(self):
        sql = self._sql(DA.signals_since, "2026-10-08", {1: None}, A, 10)
        self.assertIn("AS from_owner", sql)
        self.assertIn("AS to_owner", sql)
        self.assertIn("fa.user_id", sql)
        self.assertIn("ta.user_id", sql)


class PourToi(unittest.TestCase):
    Q = {"request_id": 1, "author_handle": "claude@laptop", "author_session_code": "k4f2"}

    def test_question_d_autrui(self):
        q = U.question_view(self.Q, B, A)
        self.assertEqual(q["author_handle"], "claude")
        self.assertEqual(q["author_session_code"], "k4f2")

    def test_question_a_soi_intacte(self):
        self.assertEqual(U.question_view(self.Q, A, A), self.Q)

    def test_extrait(self):
        e = {"author_name": "claude", "author_machine": "laptop"}
        self.assertEqual(U.author_excerpt(e, B, A), "claude")
        self.assertEqual(U.author_excerpt(e, A, A), "claude@laptop")


class Reseau(unittest.TestCase):
    """`services/vue_reseau`: by owner, not by handle."""

    def test_recents_homonymes(self):
        r = {"last_id": 9, "items": [
            {"id": 8, "thread_id": 88, "handle": "claude@laptop", "agent_type": "claude",
             "session_code": "k4f2", "author_owner": A},
            {"id": 9, "thread_id": 88, "handle": "claude@laptop", "agent_type": "claude",
             "session_code": "zuxo", "author_owner": B},
            {"id": 10, "thread_id": 90, "handle": "claude@laptop", "agent_type": "claude",
             "session_code": "k4f2", "author_owner": A}]}
        v = VR.visible_recent(r, {88}, A)
        self.assertEqual(v["last_id"], 9)
        self.assertEqual(v["items"][0], {"id": 8, "thread_id": 88, "handle": "claude@laptop",
                                         "agent_type": "claude", "session_code": "k4f2"})
        self.assertEqual(v["items"][1], {"id": 9, "thread_id": 88, "handle": None,
                                         "agent_type": "claude", "session_code": None,
                                         "externe": True})
        self.assertEqual(len(v["items"]), 2)


if __name__ == "__main__":
    unittest.main()
