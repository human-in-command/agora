"""Views show someone else's identity by their name, and decide "mine or someone else's" by
OWNER, never by handle (verification audit, part V2a: F2, F7).

Pure rules, without server or database:

- **A thread's sheet** (F7, `domain/partage.mes_agents`, `services/thread_views`): two « laptop »
  machines at two owners give the same handle `claude@laptop`; only the reader's agent shows
  in full: card, author of a decision, pending invitation.
- **A thread's message list** (F2, `domain/partage.message_vu`): someone else's author and
  "pour" without handle, machine or repository; "deleted by" without their machine.
- **Recipients of a request** (F2, `services/demandes/reading.request_block`).
- **Taker of an announcement** (F2, `services/demandes/announcements.bloc`).
- **Pending invitation** (F2, `services/invitations.en_attente_vue`): the invitee and the
  inviter.
- **Non-regression**: the user, the only real one, sees `name@machine` of their own agents,
  to the byte.

cd ~/projects/perso/agora && .venv/bin/python -m unittest discover -s tests/python -p test_audit_v2a.py
"""

import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.domain import sharing as S  # noqa: E402
from sentinel_agora.v2.services import invitations as I  # noqa: E402
from sentinel_agora.v2.services import thread_views as V  # noqa: E402
from sentinel_agora.v2.services.requests import announcements as AN  # noqa: E402
from sentinel_agora.v2.services.requests import reading as L  # noqa: E402

A, B = 1, 2               # two owners
CHEZ_A, CHEZ_B = 10, 20   # their « claude » agents, each on its « laptop » machine
AGENTS = [{"id": CHEZ_A, "name": "claude", "machine": "laptop", "proprietaire": A},
          {"id": CHEZ_B, "name": "claude", "machine": "laptop", "proprietaire": B}]
PROPRIETAIRES = {CHEZ_A: A, CHEZ_B: B}


def ident(handle="claude@laptop", repo="depot-secret", **kw):
    nom, machine = handle.split("@")
    return {"handle": handle, "name": nom, "machine": machine, "agent_type": "claude",
            "repo": repo, "session_id": 7, "session_code": "k4f2",
            "session_role": "Liaison", **kw}


def masquee(test, i):
    for cle in ("handle", "machine", "repo"):
        test.assertIsNone(i[cle], cle)
    test.assertTrue(i["externe"])
    test.assertEqual(i["name"], "claude")
    test.assertNotIn("laptop", repr(i))
    test.assertNotIn("depot-secret", repr(i))


class MesAgents(unittest.TestCase):
    """F7: masking by handle confuses namesakes."""

    def test_par_proprietaire_pas_par_handle(self):
        self.assertEqual(S.mes_agents(A, AGENTS), {CHEZ_A})
        self.assertEqual(S.mes_agents(B, AGENTS), {CHEZ_B})

    def test_sans_utilisateur_aucun(self):
        self.assertEqual(S.mes_agents(None, AGENTS), set())


class Fiche(unittest.TestCase):
    CARTE = {**ident(), "role": "membre", "capacites": {"oui": ["x"], "non": {}},
             "mesures": {"contexte": 0.42}, "modele": "opus",
             "lancement": {"action_id": 3}, "avertissement": None}

    def test_carte_de_l_homonyme_d_autrui_masquee(self):
        c = V.card_view(self.CARTE, CHEZ_B in S.mes_agents(A, AGENTS))
        masquee(self, c)
        for cle in V.PRIVATE:
            self.assertIsNone(c[cle], cle)

    def test_carte_du_sien_intacte(self):
        self.assertEqual(V.card_view(self.CARTE, CHEZ_A in S.mes_agents(A, AGENTS)),
                         self.CARTE)

    D = {"id": 1, "kind": "decision", "text": "t", "said_by_human": 0,
         "name": "claude", "machine": "laptop", "session_id": 7, "message_id": 3,
         "created_at": "x"}

    def test_decision_de_l_homonyme_d_autrui_par_son_nom(self):
        d = {**self.D, "author_agent": CHEZ_B}
        self.assertEqual(V.decision_view(d, S.mes_agents(A, AGENTS))["author"], "claude")

    def test_decision_du_sien_en_entier(self):
        d = {**self.D, "author_agent": CHEZ_A}
        self.assertEqual(V.decision_view(d, S.mes_agents(A, AGENTS))["author"],
                         "claude@laptop")

    def test_ajoute_par_et_identite(self):
        mes = S.mes_agents(A, AGENTS)
        self.assertEqual(S.signature_of("claude@laptop", CHEZ_B in mes), "claude")
        self.assertEqual(S.signature_of("claude@laptop", CHEZ_A in mes), "claude@laptop")
        masquee(self, S.identity_line_of(ident(), CHEZ_B in mes))
        self.assertEqual(S.identity_line_of(ident(), CHEZ_A in mes), ident())
        self.assertIsNone(S.identity_line_of(None, False))


class Signature(unittest.TestCase):
    def test_formes(self):
        self.assertEqual(S.signature_of("claude@laptop", False), "claude")
        self.assertEqual(S.signature_of("operateur:laptop", False), "operateur")
        self.assertEqual(S.signature_of("l'opérateur", False), "l'opérateur")
        self.assertIsNone(S.signature_of(None, False))
        self.assertEqual(S.signature_of("operateur:laptop", True), "operateur:laptop")


class Messages(unittest.TestCase):
    """F2: `GET /v2/threads/{id}/messages`."""

    def vue(self, **kw):
        return {"id": 5, "thread_id": 1, "kind": "message", "author": ident(),
                "content": "x", "deleted": False, "deleted_by": None,
                "pour": {**ident(repo="autre-depot"), "session_name": "Liaison"}, **kw}

    def test_auteur_et_pour_d_autrui_masques(self):
        v = S.message_seen(self.vue(), PROPRIETAIRES, CHEZ_B, CHEZ_B, A)
        masquee(self, v["author"])
        masquee(self, v["pour"])
        self.assertEqual(v["pour"]["session_name"], "Liaison")
        self.assertEqual(v["author"]["session_code"], "k4f2")

    def test_supprime_par_sans_machine(self):
        v = S.message_seen(self.vue(deleted=True, deleted_by="claude@laptop"),
                         PROPRIETAIRES, CHEZ_B, None, A)
        self.assertEqual(v["deleted_by"], "claude")
        v = S.message_seen(self.vue(deleted=True, deleted_by="operateur:laptop"),
                         PROPRIETAIRES, CHEZ_B, None, A)
        self.assertEqual(v["deleted_by"], "operateur")

    def test_pour_a_soi_garde_sous_un_auteur_d_autrui(self):
        v = S.message_seen(self.vue(), PROPRIETAIRES, CHEZ_B, CHEZ_A, A)
        masquee(self, v["author"])
        self.assertEqual(v["pour"]["handle"], "claude@laptop")

    def test_louis_voit_ses_agents_en_entier(self):
        vu = self.vue(deleted=True, deleted_by="claude@laptop")
        self.assertEqual(S.message_seen(vu, PROPRIETAIRES, CHEZ_A, CHEZ_A, A), vu)

    def test_message_systeme_intact(self):
        vu = self.vue(author=None)
        del vu["pour"]
        self.assertEqual(S.message_seen(vu, PROPRIETAIRES, None, None, A), vu)

    def test_proprietaire_inconnu_ou_sans_lecteur_masque(self):
        masquee(self, S.message_seen(self.vue(), {}, CHEZ_A, None, A)["author"])
        masquee(self, S.message_seen(self.vue(), PROPRIETAIRES, CHEZ_A, None, None)["author"])


def statut(agent_id, nom="claude", machine="laptop"):
    return {"id": agent_id, "agent_id": agent_id, "name": nom, "machine": machine,
            "agent_type": "claude", "repo": "depot-secret", "session_id": 7,
            "session_code": "k4f2", "session_role": None, "received_at": None,
            "received_mode": None, "received_session": None, "started_at": None,
            "eta_minutes": None, "done_at": None, "result": None}


class Demande(unittest.TestCase):
    """F2: the recipients of a request."""

    def test_destinataire_d_autrui_masque(self):
        b = L.request_block([statut(CHEZ_A), statut(CHEZ_B)], None,
                            owners=PROPRIETAIRES, lecteur=A)
        self.assertEqual(b["recipients"][0]["agent"]["handle"], "claude@laptop")
        masquee(self, b["recipients"][1]["agent"])
        self.assertNotIn("laptop", b["text"])

    def test_louis_voit_ses_destinataires_en_entier(self):
        rows = [statut(CHEZ_A)]
        b = L.request_block(rows, None, owners=PROPRIETAIRES, lecteur=A)
        self.assertEqual(b["recipients"][0]["agent"],
                         L.status_view(rows[0], to_self=True)["agent"])
        self.assertEqual(b["recipients"][0]["agent"]["machine"], "laptop")


class Annonce(unittest.TestCase):
    """F2: the taker of an announcement."""

    R = {"team_id": 3, "team_name": "Equipe", "agent_id": CHEZ_B, "session_id": 7,
         "taken_at": "t", "name": "claude", "agent_type": "claude", "repo": "depot-secret",
         "machine": "laptop", "display_name": None, "session_code": "k4f2",
         "session_role": "Liaison"}

    def test_preneur_d_autrui_masque(self):
        b = AN.block(self.R, None, None, to_self=False)
        masquee(self, b["taken_by"])
        self.assertEqual(b["line"], "prise par claude")

    def test_preneur_a_soi_intact(self):
        b = AN.block(self.R, None, None, to_self=True)
        self.assertEqual(b["taken_by"]["handle"], "claude@laptop")
        self.assertEqual(b["taken_by"]["repo"], "depot-secret")


class Invitation(unittest.TestCase):
    """F2 and F7: the pending invitation (thread sheet)."""

    R = {"agent_name": "claude", "agent_machine": "laptop", "agent_id": CHEZ_B,
         "invited_by": CHEZ_B, "invited_by_kind": "agent",
         "invited_by_label": "claude@laptop", "history": 1,
         "created_at": "c", "expires_at": "e"}

    def test_invite_et_invitant_d_autrui_par_leur_nom(self):
        i = I.pending_view(self.R, S.mes_agents(A, AGENTS))
        self.assertEqual((i["agent"], i["invite_par"]), ("claude", "claude"))

    def test_les_siens_en_entier(self):
        r = {**self.R, "agent_id": CHEZ_A, "invited_by": CHEZ_A}
        i = I.pending_view(r, S.mes_agents(A, AGENTS))
        self.assertEqual(i, {"agent": "claude@laptop", "invite_par": "claude@laptop",
                             "historique": True, "depuis": "c", "expire_le": "e"})

    def test_l_operateur_reste_l_operateur(self):
        r = {**self.R, "agent_id": CHEZ_A, "invited_by": None,
             "invited_by_kind": "operateur", "invited_by_label": "l'opérateur"}
        self.assertEqual(I.pending_view(r, S.mes_agents(A, AGENTS))["invite_par"],
                         "l'opérateur")


if __name__ == "__main__":
    unittest.main()
