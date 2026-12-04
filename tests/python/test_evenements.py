"""Tests of the refactoring foundation: typed events, rights policy and closing service.

- PURE (without database, near instant): the text of the `fermeture` event, to the character,
  as the former routes wrote it (creator agent, non-creator agent with `confirm`, operator);
  the `decider_fermeture` decision (rights through policy.py, thread constraints, order of
  errors); `insert_system` refuses an event whose text is not the derived text.
- (The tests with a database have been removed. The v15 -> v16 migration lived with its
  production, its verification with it; the CHECK of `messages.event` remains tested below on
  a fresh database. v16 -> v17: test_role_presence.py.)

    ~/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_evenements.py
"""

import sys
import dataclasses
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.actor import Actor  # noqa: E402
from sentinel_agora.v2.domain import events  # noqa: E402
from sentinel_agora.v2.domain.thread_row import Thread  # noqa: E402
from sentinel_agora.v2.domain.identity import Target, Identity  # noqa: E402
from sentinel_agora.v2.domain.message import Message  # noqa: E402
from sentinel_agora.v2.domain.participant import Participant  # noqa: E402
from sentinel_agora.v2.errors import AgoraError  # noqa: E402
from sentinel_agora.v2.services import thread_actions  # noqa: E402

AGENT = Actor("agent", 7, 70, "agent-x@sentinel")
OPERATEUR = Actor("operateur", None, None, "interface", "Clara")  # its name
FIL = Thread(id=12, state="ouvert", type="ferme", created_by=7, closed_reason=None,
          closed_at=None)


def avec(**kw):
    return dataclasses.replace(FIL, **kw)


# -- 1. the text of events (pure) --------------------------------------------------------------


class Texte(unittest.TestCase):

    def test_agent_createur(self):
        d = {"par": "agent", "qui": "agent-x@sentinel", "par_createur": True,
             "createur": "agent-x@sentinel", "conclusion": "fait, rien a suivre"}
        self.assertEqual(events.texte("fermeture", d),
                         "Thread closed by agent-x@sentinel. Conclusion: fait, rien a suivre")

    def test_agent_non_createur(self):
        d = {"par": "agent", "qui": "agent-y@sentinel", "par_createur": False,
             "createur": "agent-x@sentinel", "conclusion": "doublon"}
        self.assertEqual(events.texte("fermeture", d),
                         "Thread closed by agent-y@sentinel, not its creator "
                         "(agent-x@sentinel). Conclusion: doublon")

    def test_operateur(self):
        d = {"par": "operateur", "qui": "interface", "conclusion": "obsolete"}
        self.assertEqual(events.texte("fermeture", d),
                         "Closed by operator interface, not its creator. "
                         "Conclusion: obsolete")

    def test_evenement_hors_liste_ou_pas_branche(self):
        with self.assertRaises(events.EvenementInconnu):
            events.texte("inconnu", {})
        # no more event of the list without a text: the cold closing was the last one.
        self.assertEqual(set(events.EVENEMENTS) - set(events.TEXTES), set())

    def test_lancement_muet(self):
        # the guard line, same event as the completed spawn.
        d = {"machine": "sentinel", "outil": "claude-code", "ou": "dépôt gamedev", "action": 5632}
        self.assertTrue(events.texte("lancement_fait", d).startswith("Session spawned on sentinel"))
        self.assertTrue(events.texte("lancement_fait", {**d, "muette": 90}).startswith(
            "Spawned but not declared: the session for action #5632 (claude-code on "
            "sentinel, dépôt gamedev) did not declare itself 90 s after launch."))


# -- 2. the closing decision (pure) -------------------------------------------------------------


class Decision(unittest.TestCase):

    def decide(self, acteur, genres, thread_row=FIL, conclusion="c", confirm=False):
        return thread_actions.decide_closing(acteur, set(genres), thread_row, "agent-x@sentinel",
                                      conclusion, confirm)

    def code(self, *a, **k):
        with self.assertRaises(AgoraError) as e:
            self.decide(*a, **k)
        return e.exception.status, e.exception.body["error"]

    def test_createur_sans_formalite(self):
        d = self.decide(AGENT, {"participant", "createur"})
        self.assertEqual((d["par"], d["par_createur"], d["conclusion"]), ("agent", True, "c"))

    def test_operateur_sans_formalite(self):
        self.assertEqual(self.decide(OPERATEUR, {"operateur"}),
                         {"par": "operateur", "qui": "Clara", "conclusion": "c"})

    def test_participant_doit_confirmer(self):
        self.assertEqual(self.code(AGENT, {"participant"}), (409, "pas_createur"))
        d = self.decide(AGENT, {"participant"}, confirm=True)
        self.assertFalse(d["par_createur"])

    def test_mandataire_doit_confirmer_aussi(self):
        self.assertEqual(self.code(AGENT, {"participant", "mandataire"}),
                         (409, "pas_createur"))

    def test_non_participant(self):
        self.assertEqual(self.code(AGENT, set(), confirm=True), (403, "non_participant"))

    def test_contraintes_du_fil_apres_les_droits(self):
        archive = avec(state="archive")
        ferme = avec(state="ferme", closed_reason="volontaire", closed_at="x")
        self.assertEqual(self.code(OPERATEUR, {"operateur"}, thread_row=archive), (409, "fil_archive"))
        self.assertEqual(self.code(OPERATEUR, {"operateur"}, thread_row=ferme), (409, "deja_ferme"))
        # Rights come first: a participant without confirm on an archived thread hears `pas_createur`
        # first, as before.
        self.assertEqual(self.code(AGENT, {"participant"}, thread_row=archive), (409, "pas_createur"))

    def test_conclusion(self):
        self.assertEqual(self.code(OPERATEUR, {"operateur"}, conclusion="  "),
                         (422, "conclusion_requise"))
        self.assertEqual(self.code(OPERATEUR, {"operateur"}, conclusion="a\nb"),
                         (422, "champ_invalide"))
        self.assertEqual(self.code(OPERATEUR, {"operateur"}, conclusion="x" * 301),
                         (422, "champ_invalide"))


# -- 4. reopen, rename, set the goal --------------------------------------------------------
#
# The expected texts are those main wrote (b9856c5), captured on a copy of the production
# database by the acceptance scenario of the ticket.


class TexteL5(unittest.TestCase):

    def test_reouverture(self):
        self.assertEqual(events.texte("reouverture", {"par": "agent", "qui": "b@s",
                                                      "motif": "encore"}),
                         "Thread reopened by b@s: encore")
        self.assertEqual(events.texte("reouverture", {"par": "operateur", "qui": "operateur",
                                                      "motif": "rouvert op"}),
                         "Thread reopened by operator operateur: rouvert op")

    def test_renommage_les_deux_textes_divergents(self):
        self.assertEqual(events.texte("renommage", {"par": "agent", "qui": "a@s",
                                                    "ancien": "Un", "nouveau": "Deux"}),
                         'Thread renamed by a@s: "Un" -> "Deux"')
        self.assertEqual(events.texte("renommage", {"par": "operateur", "qui": "operateur",
                                                    "ancien": "Deux", "nouveau": "Trois"}),
                         'Thread renamed by operator operateur: "Deux" -> "Trois"')

    def test_but_pose_et_remplace(self):
        self.assertEqual(events.texte("but", {"par": "agent", "qui": "b@s", "but": "premier",
                                              "ancien": None}),
                         'Thread goal set by b@s: "premier"')
        self.assertEqual(events.texte("but", {"par": "agent", "qui": "b@s", "but": "second",
                                              "ancien": "premier"}),
                         'Thread goal replaced by b@s: "second" (previous: "premier")')
        self.assertEqual(events.texte("but", {"par": "operateur", "qui": "operateur",
                                              "but": "x", "ancien": "second"}),
                         'Thread goal replaced by operator operateur: "x" '
                         '(previous: "second")')


class DecisionL5(unittest.TestCase):

    def code(self, f, *a):
        with self.assertRaises(AgoraError) as e:
            f(*a)
        return e.exception.status, e.exception.body["error"], e.exception.body.get("what_to_do")

    def test_reouverture(self):
        ferme = avec(state="ferme")
        self.assertEqual(thread_actions.decide_reopening(AGENT, {"participant"}, ferme, " pourquoi "),
                         {"par": "agent", "qui": "agent-x@sentinel", "motif": "pourquoi"})
        self.assertEqual(thread_actions.decide_reopening(OPERATEUR, {"operateur"}, ferme, "p")["par"],
                         "operateur")
        self.assertEqual(self.code(thread_actions.decide_reopening, AGENT, set(), ferme, "p")[:2],
                         (403, "non_participant"))
        self.assertEqual(self.code(thread_actions.decide_reopening, OPERATEUR, {"operateur"},
                                   avec(state="archive"), "p")[:2], (409, "fil_archive"))
        # already open: the same code, the advice of each former door.
        self.assertEqual(self.code(thread_actions.decide_reopening, AGENT, {"participant"}, FIL, "p"),
                         (409, "deja_ouvert", "Write in it directly."))
        self.assertEqual(self.code(thread_actions.decide_reopening, OPERATEUR, {"operateur"}, FIL, "p"),
                         (409, "deja_ouvert",
                          "Nothing to do: its participants write in it directly."))
        self.assertEqual(self.code(thread_actions.decide_reopening, AGENT, {"participant"}, ferme,
                                   "  ")[:2], (422, "motif_requis"))
        # Rights before the archive, as before.
        self.assertEqual(self.code(thread_actions.decide_reopening, AGENT, set(),
                                   avec(state="archive"), "p")[:2], (403, "non_participant"))

    def test_renommage(self):
        t = avec(subject="Ancien")
        for g in ({"createur"}, {"mandataire"}):
            d = thread_actions.decide_rename(AGENT, g | {"participant"}, t, "  Nouveau ")
            self.assertEqual((d["ancien"], d["nouveau"]), ("Ancien", "Nouveau"))
        self.assertEqual(thread_actions.decide_rename(OPERATEUR, {"operateur"}, t, "Ancien")["nouveau"],
                         "Ancien")  # unchanged: the service traces nothing
        self.assertEqual(self.code(thread_actions.decide_rename, AGENT, {"participant"}, t, "abc")[:2],
                         (403, "ni_createur_ni_mandataire"))
        self.assertEqual(self.code(thread_actions.decide_rename, OPERATEUR, {"operateur"},
                                   dataclasses.replace(t, state="archive"), "abc")[:2], (409, "fil_archive"))
        self.assertEqual(self.code(thread_actions.decide_rename, OPERATEUR, {"operateur"}, t, "ab")[:2],
                         (422, "champ_invalide"))

    def test_but(self):
        self.assertEqual(thread_actions.decide_goal(AGENT, {"participant"}, FIL, " un but "),
                         {"par": "agent", "qui": "agent-x@sentinel", "but": "un but"})
        self.assertEqual(self.code(thread_actions.decide_goal, AGENT, set(), FIL, "b")[:2],
                         (403, "non_participant"))
        self.assertEqual(self.code(thread_actions.decide_goal, OPERATEUR, {"operateur"},
                                   avec(state="archive"), "b")[:2], (409, "fil_archive"))
        self.assertEqual(self.code(thread_actions.decide_goal, OPERATEUR, {"operateur"}, FIL, "a\nb")[:2],
                         (422, "champ_invalide"))
        # A closed thread gets its goal set (as it gets renamed).
        self.assertEqual(thread_actions.decide_goal(OPERATEUR, {"operateur"}, avec(state="ferme"),
                                          "b")["but"], "b")


# -- 5. open, invite, join, remove ----------------------------------------------------------


class TexteL6(unittest.TestCase):

    def test_ouverture(self):
        # The interface text, kept.
        self.assertEqual(events.texte("ouverture", {"par": "humain", "qui": "clara@sentinel"}),
                         "Thread opened by clara@sentinel (via UI)")
        # A new line: an agent opens a closed thread (no more broadcast).
        self.assertEqual(events.texte("ouverture", {"par": "agent", "qui": "a@s", "type": "ferme",
                                                    "avec": ["b@s", "clara@s"]}),
                         "Thread opened by a@s with b@s, clara@s")
        # a thread opened by a spawn has no « avec » yet.
        self.assertEqual(events.texte("ouverture", {"par": "agent", "qui": "a@s", "type": "ferme",
                                                    "lancement": True}),
                         "Thread opened by a@s to spawn a session")

    def test_invitation_et_jointure(self):
        self.assertEqual(events.texte("invitation", {"par": "agent", "qui": "a@s", "invite": "c@s",
                                                     "historique": False}),
                         "c@s invited by a@s (without history)")
        self.assertEqual(events.texte("invitation", {"par": "agent", "qui": "a@s", "invite": "c@s",
                                                     "historique": True}),
                         "c@s invited by a@s")
        self.assertEqual(events.texte("jointure", {"par": "humain", "qui": "clara@sentinel"}),
                         "clara@sentinel joined the thread")
        self.assertEqual(events.texte("jointure", {"par": "agent", "qui": "b@s"}),
                         "b@s joined the thread")

    def test_retrait_les_deux_portes(self):
        self.assertEqual(events.texte("retrait", {"par": "agent", "qui": "a@s", "retire": "d@s"}),
                         "d@s removed from thread by creator a@s")
        self.assertEqual(events.texte("retrait", {"par": "humain", "qui": "clara@sentinel",
                                                  "retire": "c@s", "mandat_leve": True}),
                         "c@s removed from thread by clara@sentinel (via UI); held "
                         "the mandate, which is lifted")
        self.assertEqual(events.texte("retrait", {"par": "operateur", "qui": "l'opérateur",
                                                  "retire": "c@s#abc", "mandat_leve": False}),
                         "c@s#abc removed from thread by l'opérateur (via UI)")

    def test_retrait_systeme_fin_de_session(self):
        # the fourth door, without an actor: a session that ends leaves the thread. Plain, with a
        # successor, with the mandate lifted, and both at once.
        self.assertEqual(
            events.texte("retrait", {"par": "systeme", "retire": "d@s#x1y"}),
            "d@s#x1y left the thread: session ended")
        self.assertEqual(
            events.texte("retrait", {"par": "systeme", "retire": "d@s#x1y",
                                     "createur": "clara@sentinel"}),
            "d@s#x1y left the thread: session ended; creator role passes to "
            "clara@sentinel")
        self.assertEqual(
            events.texte("retrait", {"par": "systeme", "retire": "d@s#x1y",
                                     "mandat_leve": True}),
            "d@s#x1y left the thread: session ended; held the mandate, which is lifted")
        self.assertEqual(
            events.texte("retrait", {"par": "systeme", "retire": "d@s#x1y",
                                     "createur": "c@s", "mandat_leve": True}),
            "d@s#x1y left the thread: session ended; creator role passes to c@s; "
            "held the mandate, which is lifted")


HUMAIN = Actor("humain", 9, None, "clara@sentinel")


class DecisionL6(unittest.TestCase):

    def code(self, f, *a):
        with self.assertRaises(AgoraError) as e:
            f(*a)
        return e.exception.status, e.exception.body["error"]

    def test_ouverture(self):
        self.assertEqual(thread_actions.decide_opening(AGENT, "ferme", "  Sujet ", None), ("Sujet", None))
        # the broadcast is removed, with or without a quote.
        self.assertEqual(self.code(thread_actions.decide_opening, AGENT, "broadcast", "Sujet", " "),
                         (422, "broadcast_supprime"))
        self.assertEqual(self.code(thread_actions.decide_opening, AGENT, "broadcast", "Sujet", "ok"),
                         (422, "broadcast_supprime"))
        self.assertEqual(self.code(thread_actions.decide_opening, AGENT, "ferme", "ab", None),
                         (422, "champ_invalide"))
        self.assertEqual(self.code(thread_actions.decide_opening, OPERATEUR, "ferme", "Sujet", None)[0],
                         403)
        self.assertEqual(self.code(thread_actions.decide_initial_mandate, "fixe", False),
                         (422, "mandat_fixe_sans_titulaire"))
        self.assertIsNone(thread_actions.decide_initial_mandate("fixe", True))

    def test_nom_membre_session_soeur(self):
        m = Target(Identity("agent-x", "sentinel", "claude", "r"), 71, "abcde", agent_id=7)
        self.assertEqual(thread_actions.member_name(m, AGENT), "agent-x@sentinel#abcde")
        self.assertEqual(thread_actions.member_name(dataclasses.replace(m, agent_id=8), AGENT),
                         "agent-x@sentinel")

    def test_invitation(self):
        self.assertIsNone(thread_actions.decide_invitation(AGENT, {"agent", "participant", "createur"}, FIL))
        # any participant invites; a non-participant does not.
        self.assertIsNone(thread_actions.decide_invitation(AGENT, {"agent", "participant"}, FIL))
        self.assertEqual(self.code(thread_actions.decide_invitation, AGENT, {"agent"}, FIL),
                         (403, "non_participant"))
        self.assertEqual(self.code(thread_actions.decide_invitation, AGENT,
                                   {"agent", "participant", "createur"},
                                   avec(state="archive")), (409, "fil_archive"))

    def test_jointure(self):
        bc = avec(type="broadcast", state="archive")  # an old broadcast, archived
        # an agent never enters on its own.
        self.assertEqual(self.code(thread_actions.decide_join, AGENT, {"agent"}, bc),
                         (409, "fil_ferme_sur_invitation"))
        self.assertEqual(self.code(thread_actions.decide_join, AGENT, {"agent"}, FIL),
                         (409, "fil_ferme_sur_invitation"))
        # The human: a closed thread, not concluded; already a participant, nothing to do.
        self.assertTrue(thread_actions.decide_join(HUMAIN, {"humain"}, FIL))
        self.assertFalse(thread_actions.decide_join(HUMAIN, {"humain", "participant"}, FIL))
        self.assertEqual(self.code(thread_actions.decide_join, HUMAIN, {"humain"}, bc),
                         (409, "fil_archive"))
        self.assertEqual(self.code(thread_actions.decide_join, HUMAIN, {"humain"},
                                   avec(state="ferme", closed_reason="froid")),
                         (409, "fil_ferme"))
        self.assertEqual(self.code(thread_actions.decide_join, OPERATEUR, {"operateur"}, bc)[0], 403)

    def test_retrait(self):
        # The creator, a participant, removes (by their participant kind: the kind `createur` alone is
        # no longer enough).
        self.assertIsNone(thread_actions.decide_rights_removal(
            AGENT, {"agent", "participant", "createur"}, FIL))
        # any participant removes a third party; a non-participant hears non_participant (no more
        # pas_createur).
        self.assertIsNone(thread_actions.decide_rights_removal(AGENT, {"agent", "participant"}, FIL))
        self.assertEqual(self.code(thread_actions.decide_rights_removal, AGENT, {"agent"}, FIL),
                         (403, "non_participant"))
        clos = avec(state="ferme", closed_reason="volontaire")
        self.assertEqual(self.code(thread_actions.decide_rights_removal,
                                   AGENT, {"agent", "participant"}, clos),
                         (409, "fil_ferme"))
        self.assertIsNone(thread_actions.decide_rights_removal(HUMAIN, {"humain"}, clos))  # the interface
        self.assertEqual(self.code(thread_actions.decide_removal, AGENT, FIL, "x@s", True, False),
                         (409, "createur_non_retirable"))
        self.assertEqual(self.code(thread_actions.decide_removal, AGENT, FIL, "x@s", False, True),
                         (409, "mandat_encore_tenu"))
        self.assertEqual(thread_actions.decide_removal(HUMAIN, FIL, "x@s", True, True),
                         {"par": "humain", "qui": "clara@sentinel", "retire": "x@s",
                          "mandat_leve": True})
        self.assertEqual(thread_actions.decide_removal(OPERATEUR, FIL, "x@s", False, False)["qui"],
                         "Clara")  # the name of its user

    def test_sortie_du_createur(self):
        """The creator leaves if they target themselves and another remains; an identity of the creator
        targeted by another gesture remains refused; the mandate first; nobody remains: they close.
        """
        sortie = thread_actions.decide_removal(AGENT, FIL, "agent-x@sentinel", True, False,
                                      oneself=True, successeur="clara@sentinel")
        self.assertEqual(sortie, {"par": "agent", "qui": "agent-x@sentinel",
                                  "retire": "agent-x@sentinel", "sortie": True,
                                  "createur": "clara@sentinel"})
        self.assertEqual(events.texte("retrait", sortie),
                         "agent-x@sentinel left the thread; creator role passes to "
                         "clara@sentinel")
        self.assertEqual(self.code(thread_actions.decide_removal, AGENT, FIL, "x@s", True, False),
                         (409, "createur_non_retirable"))
        self.assertEqual(self.code(thread_actions.decide_removal, AGENT, FIL, "x@s", True, False,
                                   True), (409, "dernier_participant"))
        self.assertEqual(self.code(thread_actions.decide_removal, AGENT, FIL, "x@s", True, True,
                                   True, "y@s"),
                         (409, "mandat_encore_tenu"))
        # Targeting oneself without being the creator changes nothing: an ordinary removal.
        self.assertNotIn("sortie", thread_actions.decide_removal(AGENT, FIL, "x@s", False, False,
                                                        oneself=True))

    def test_decider_fin_session(self):
        """The PURE decision of a session end in a thread: who leaves, who takes over the creation (or
        nobody), mandate lifted or not. No actor here (`par: "systeme"`): unlike `decider_retrait`,
        this function never refuses; the case without a successor (last participant) is decided
        BEFORE calling it (`_quitter_session_terminee` skips the thread, it is not called). An
        automatic departure says so (`auto`, `cause`).
        """
        AUTO = {"auto": True, "cause": "session_terminee"}
        self.assertEqual(thread_actions.decide_session_end("d@s#x1y", None, False),
                         {"par": "systeme", "retire": "d@s#x1y", **AUTO})
        self.assertEqual(thread_actions.decide_session_end("d@s#x1y", "clara@sentinel", False),
                         {"par": "systeme", "retire": "d@s#x1y", **AUTO,
                          "createur": "clara@sentinel"})
        self.assertEqual(thread_actions.decide_session_end("d@s#x1y", None, True),
                         {"par": "systeme", "retire": "d@s#x1y", **AUTO, "mandat_leve": True})
        self.assertEqual(thread_actions.decide_session_end("d@s#x1y", "c@s", True),
                         {"par": "systeme", "retire": "d@s#x1y", **AUTO, "createur": "c@s",
                          "mandat_leve": True})
        # The derived text reads without surprise (same path as `decider_retrait`).
        self.assertEqual(
            events.texte("retrait", thread_actions.decide_session_end("d@s#x1y", "c@s", True)),
            "d@s#x1y left the thread: session ended; creator role passes to c@s; "
            "held the mandate, which is lifted")

    def test_successeur(self):
        """The human if they take part, even if they entered later; otherwise the oldest."""
        def p(aid, quand, typ="claude", sid=None):
            return Participant(agent_id=aid, role="membre", session_id=sid, agent_type=typ,
                              joined_at=quand)
        self.assertIsNone(thread_actions.choose_successor([]))
        agents = [p(5, "2026-10-01T10:02"), p(3, "2026-10-01T10:01", sid=40),
                  p(2, "2026-10-01T10:01")]
        self.assertEqual(thread_actions.choose_successor(agents).agent_id, 2)
        humain = p(9, "2026-10-01T11:00", typ="humain")
        self.assertIs(thread_actions.choose_successor(agents + [humain]), humain)


# -- 6. mandate, decisions, documents --------------------------------------------------------
# The steps lived there: their gestures are removed. The `etape_*` events stay in
# `domain/events.py`: the closed list describes the database CHECK (EVENEMENTS_EN_BASE, frozen)
# and the historical rows.


class TexteL7(unittest.TestCase):

    def test_etapes(self):
        """The `etape_*` events are no longer written, but the register still knows their text: the
        historical lines of threads (the database CHECK still accepts them) remain renderable.
        """
        sig = {"par": "agent", "qui": "b@s"}
        self.assertEqual(events.texte("etape_ajout", {**sig, "texte": "un", "en_cours": False}),
                         'Step added by b@s: "un"')
        self.assertEqual(events.texte("etape_ajout", {**sig, "texte": "deux", "en_cours": True}),
                         'Step added by b@s, in progress now: "deux"')
        self.assertEqual(events.texte("etape_statut", {**sig, "texte": "deux", "relais": True,
                                                       "avant": "en_cours", "apres": "termine"}),
                         'Step completed by b@s, next step now in progress: "deux"')
        self.assertEqual(events.texte("etape_statut", {**sig, "texte": "un",
                                                       "avant": "a_discuter",
                                                       "apres": "en_cours"}),
                         'Step "un": to discuss -> in progress, by b@s')
        self.assertEqual(events.texte("etape_statut", {**sig, "texte": "deux",
                                                       "avant": "termine",
                                                       "apres": "a_discuter"}),
                         'Step "deux": done -> to discuss, by b@s')
        self.assertEqual(events.texte("etape_retrait", {**sig, "texte": "deux"}),
                         'Step removed by b@s: "deux"')

    def test_mandat_et_document(self):
        d = {"par": "agent", "qui": "c@s", "avant": "a@s",
             "human_a_parle": "01/10 09:45 (heure de Paris)", "ligne": "moi"}
        self.assertEqual(events.texte("mandat", d),
                         "Mandate: c@s now speaks for the human in this thread (previously: "
                         "a@s). The human spoke to them at 01/10 09:45 (heure de Paris): moi")
        self.assertEqual(events.texte("mandat", dict(d, avant=None)),
                         "Mandate: c@s now speaks for the human in this thread. "
                         "The human spoke to them at 01/10 09:45 (heure de Paris): moi")
        self.assertEqual(events.texte("document", {"par": "agent", "qui": "a@s",
                                                   "titre": "Rapport"}),
                         'Document "Rapport" deposited by a@s')


class DecisionL7(unittest.TestCase):

    def code(self, f, *a):
        with self.assertRaises(AgoraError) as e:
            f(*a)
        return e.exception.status, e.exception.body["error"]

    def test_mandat(self):
        P = {"agent", "participant"}
        flottant = avec(mandate_mode="flottant")
        spoke, line = thread_actions.decide_mandate(AGENT, P, flottant, None,
                                          "2026-10-01T09:30:00+02:00", " go ")
        self.assertEqual((spoke, line), ("2026-10-01T07:30:00.000000Z", "go"))
        self.assertEqual(self.code(thread_actions.decide_mandate, AGENT, P | {"mandataire"}, flottant, None,
                                   None, "go"), (409, "deja_titulaire"))
        self.assertEqual(self.code(thread_actions.decide_mandate, AGENT, P, avec(mandate_mode="fixe"),
                                   {"handle": "a@s"}, None, "go"), (409, "mandat_fixe"))
        self.assertEqual(self.code(thread_actions.decide_mandate, AGENT, P, flottant, None,
                                   "2026-10-01T09:30:00", "go"), (422, "champ_invalide"))
        self.assertEqual(self.code(thread_actions.decide_mandate, AGENT, {"agent"}, flottant, None, None,
                                   "go"), (403, "non_participant"))

    def test_decision(self):
        P = {"agent", "participant"}
        self.assertEqual(thread_actions.decide_decision(AGENT, P, FIL, None, " A ", False), "A")
        self.assertEqual(self.code(thread_actions.decide_decision, AGENT, P, FIL, {"handle": "b@s"},
                                   "A", True), (403, "pas_mandataire"))
        self.assertEqual(thread_actions.decide_decision(AGENT, P | {"mandataire"}, FIL, None, "A", True),
                         "A")
        self.assertEqual(self.code(thread_actions.decide_decision, AGENT, P,
                                   avec(state="ferme"), None, "A", False),
                         (409, "fil_ferme"))
        self.assertEqual(self.code(thread_actions.decide_decision, AGENT, P, FIL, None, "x" * 501, False),
                         (422, "champ_invalide"))

    def test_depot(self):
        from sentinel_agora.v2.services import documents as sdocs
        self.assertIsNone(sdocs.decide_repository(AGENT, {"agent", "participant"}, FIL))
        self.assertEqual(self.code(sdocs.decide_repository, AGENT, {"agent"},
                                   avec(type="broadcast")), (403, "non_participant"))
        self.assertEqual(self.code(sdocs.decide_repository, AGENT, {"agent"}, FIL),
                         (403, "non_participant"))
        self.assertEqual(self.code(sdocs.decide_repository, AGENT, {"agent", "participant"},
                                   avec(state="ferme")), (409, "fil_ferme"))


# -- 7. post, requests, statuses --------------------------------------------------------------


V2 = Path(__file__).resolve().parents[2] / "sentinel_agora" / "v2"

# the tree of each v2 file is read once for the whole test module (read, parse, walk), then
# filtered by node type.
_NOEUDS: dict = {}


def _noeuds(path: Path, *types) -> list:
    """The nodes of `path`, in `ast.walk` order, of these types."""
    import ast
    cle = (path, types)
    if cle not in _NOEUDS:
        if (path, ()) not in _NOEUDS:
            _NOEUDS[(path, ())] = list(ast.walk(ast.parse(path.read_text(), filename=str(path))))
        _NOEUDS[cle] = [n for n in _NOEUDS[(path, ())] if isinstance(n, types)]
    return _NOEUDS[cle]


class Dependances(unittest.TestCase):
    """Services do not depend on routes (no more deferred import), and the import cycle
    routes/messages <-> routes/requests is broken.
    """

    def _imports(self, path: Path) -> set[str]:
        import ast
        out = set()
        for n in _noeuds(path, ast.ImportFrom):
            if isinstance(n, ast.ImportFrom):
                out.add("." * n.level + (n.module or ""))
                out.update("." * n.level + (n.module + "." if n.module else "") + a.name
                           for a in n.names)
        return out

    def test_services_sans_routes(self):
        for f in sorted((V2 / "services").glob("*.py")):
            with self.subTest(f.name):
                self.assertFalse([i for i in self._imports(f) if "routes" in i])

    def test_requests_n_importe_plus_messages(self):
        self.assertNotIn(".messages", self._imports(V2 / "routes" / "requests.py"))

    def test_sql_hors_des_routes_admin_et_health(self):
        for name in ("admin.py", "health.py"):
            src = (V2 / "routes" / name).read_text()
            for sql in ("SELECT ", "INSERT ", "UPDATE ", "DELETE "):
                self.assertNotIn(f'"{sql}', src, f"{name} : {sql}")


# -- 8. attributes that exist and no private imports across modules ---------------------------
#
# A refactoring renamed `capacites._niveaux` to `niveaux` without its two callers
# (`services/metrics.py`, `services/fils/composition.py`): 500 in production for hours, seen by
# no test or identity proof. The test below is written for this bug found in use: it imports
# every module of `sentinel_agora.v2` (pure, instant, no database, no server) and checks, with
# the AST, that every access `alias.attribute` where `alias` designates an imported module
# really points to an attribute that EXISTS on that module; and that no `from x import _y`
# crosses a module boundary (`_` prefix, dunders aside), measured with the AST, not with grep.


class ArchitecturePure(unittest.TestCase):
    """Pure and instant: no database, no server, only the AST and the (in-memory) import of the
    modules of sentinel_agora.v2.
    """

    @staticmethod
    def _prive(nom: str) -> bool:
        return nom.startswith("_") and not (nom.startswith("__") and nom.endswith("__"))

    @staticmethod
    def _modpath(f: Path) -> str:
        import sentinel_agora
        racine_pkg = Path(sentinel_agora.__file__).resolve().parent
        rel = f.resolve().relative_to(racine_pkg)
        parts = list(rel.parts)
        parts = parts[:-1] if parts[-1] == "__init__.py" else parts[:-1] + [parts[-1][:-3]]
        return ".".join(["sentinel_agora"] + parts)

    def _resout_relatif(self, f: Path, level: int, module: str) -> str:
        base = self._modpath(f).split(".")
        pkg = base if f.name == "__init__.py" else base[:-1]
        remonte = level - 1
        if remonte:
            pkg = pkg[: len(pkg) - remonte]
        return ".".join(pkg + (module.split(".") if module else []))

    def _fichiers(self):
        return sorted(V2.rglob("*.py"))

    def test_zero_import_prive_entre_modules(self):
        import ast
        for f in self._fichiers():
            mod_courant = self._modpath(f)
            for n in _noeuds(f, ast.ImportFrom):
                if not isinstance(n, ast.ImportFrom):
                    continue
                module_src = n.module if n.level == 0 else self._resout_relatif(
                    f, n.level, n.module or "")
                if not module_src or module_src == mod_courant:
                    continue
                for alias in n.names:
                    if alias.name != "*" and self._prive(alias.name):
                        with self.subTest(f"{f.relative_to(V2)}:{n.lineno}"):
                            self.fail(f"from {module_src} import {alias.name} "
                                     "(nom prive importe hors de son module)")

    def test_aucun_attribut_de_module_absent(self):
        import ast
        import importlib
        for f in self._fichiers():
            rel = f.relative_to(V2)
            alias_vers_module: dict[str, str] = {}
            for n in _noeuds(f, ast.Import, ast.ImportFrom):
                if isinstance(n, ast.Import):
                    for alias in n.names:
                        alias_vers_module[alias.asname or alias.name.split(".")[0]] = alias.name
                elif isinstance(n, ast.ImportFrom):
                    module_src = n.module if n.level == 0 else self._resout_relatif(
                        f, n.level, n.module or "")
                    if not module_src:
                        continue
                    for alias in n.names:
                        if alias.name == "*":
                            continue
                        cible = f"{module_src}.{alias.name}"
                        try:
                            importlib.import_module(cible)
                        except ImportError:
                            continue
                        alias_vers_module[alias.asname or alias.name] = cible
            for n in _noeuds(f, ast.Attribute):
                if not isinstance(n, ast.Attribute) or not isinstance(n.value, ast.Name):
                    continue
                module_cible = alias_vers_module.get(n.value.id)
                if not module_cible:
                    continue
                with self.subTest(f"{rel}:{n.lineno} {n.value.id}.{n.attr}"):
                    mod = importlib.import_module(module_cible)
                    self.assertTrue(
                        hasattr(mod, n.attr),
                        f"{rel}:{n.lineno} : {module_cible} n'a pas "
                        f"d'attribut {n.attr!r}")

    def test_aucune_route_n_importe_sqlite3(self):
        """retries on collision (enrollment code, installation code) are the responsibility of the
        db/service layer, never of routes: `sqlite3.IntegrityError` is no longer caught in
        `routes/`.
        """
        import ast
        for f in sorted((V2 / "routes").rglob("*.py")):
            for n in _noeuds(f, ast.Import):
                if isinstance(n, ast.Import):
                    for alias in n.names:
                        with self.subTest(f"{f.relative_to(V2)}:{n.lineno}"):
                            self.assertNotEqual(
                                alias.name, "sqlite3",
                                f"{f.relative_to(V2)}:{n.lineno} : import sqlite3 "
                                "dans une route (doit vivre en db/ ou services/)")

    def test_pas_de_sql_dans_services(self):
        """a service calls `db/` (fetchall, fetchone, execute), it does not write SQL itself: the 2 raw
        queries of `services/participants.py` went back into `db/identities` (reuse of
        `get_session_by_code`).
        """
        import ast
        appels = {"fetchall", "fetchone", "execute"}
        for f in sorted((V2 / "services").rglob("*.py")):
            for n in _noeuds(f, ast.Call):
                if (isinstance(n, ast.Call) and isinstance(n.func, ast.Attribute)
                        and n.func.attr in appels):
                    with self.subTest(f"{f.relative_to(V2)}:{n.lineno}"):
                        self.fail(f"{f.relative_to(V2)}:{n.lineno} : "
                                 f"db.{n.func.attr}(...) appele depuis services/ "
                                 "(le SQL vit en db/, pas ici)")


class DecisionL8(unittest.TestCase):

    def code(self, f, *a):
        with self.assertRaises(AgoraError) as e:
            f(*a)
        return e.exception.status, e.exception.body["error"]

    def test_ecriture(self):
        from sentinel_agora.v2.services import messages as smsg
        bc = avec(type="broadcast")
        self.assertIsNone(smsg.decide_write(AGENT, {"agent", "participant"}, FIL))
        # writing there no longer lets one enter, even in an old broadcast.
        self.assertEqual(self.code(smsg.decide_write, AGENT, {"agent"}, bc),
                         (403, "non_participant"))
        self.assertEqual(self.code(smsg.decide_write, AGENT, {"agent"}, FIL),
                         (403, "non_participant"))
        self.assertEqual(self.code(smsg.decide_write, AGENT, {"agent", "participant"},
                                   avec(state="ferme")), (409, "fil_ferme"))

    def test_statut(self):
        import dataclasses
        from sentinel_agora.v2.services import requests
        m = Message(id=5, thread_id=0, kind="demande", content="", summary=None,
                   reply_to=None, reply_to_defaulted=False, created_at="",
                   deleted_at=None, deleted_by=None, deleted_reason=None,
                   evidence=[], secret_like=[], options=None, recommandee=None)
        D = {"agent", "destinataire"}
        self.assertIsNone(requests.decide_status(AGENT, D, m, FIL, "en_cours", 5, None))
        self.assertEqual(requests.decide_status(AGENT, D, m, FIL, "fini", None, " ok "), "ok")
        self.assertEqual(self.code(requests.decide_status, AGENT, {"agent"}, m, FIL, "fini",
                                   None, "ok"), (403, "pas_destinataire"))
        self.assertEqual(self.code(requests.decide_status, AGENT, D, m, FIL, "fini", None, " "),
                         (422, "resultat_requis"))
        self.assertEqual(self.code(requests.decide_status, AGENT, D, m, FIL, "en_cours", None,
                                   "x"),
                         (422, "champ_invalide"))
        self.assertEqual(self.code(requests.decide_status, AGENT, D,
                                   dataclasses.replace(m, retire_a="t", retire_raison="r"),
                                   FIL, "fini", None, "ok"), (409, "demande_retiree"))

    def test_retrait(self):
        from sentinel_agora.v2.services import requests
        m = Message(id=5, thread_id=0, kind="demande", content="", summary=None,
                   reply_to=None, reply_to_defaulted=False, created_at="",
                   deleted_at=None, deleted_by=None, deleted_reason=None,
                   evidence=[], secret_like=[], options=None, recommandee=None)
        A = {"agent", "auteur"}
        self.assertEqual(requests.decide_removal(AGENT, A, m, True, FIL, " caduque "),
                         "caduque")
        self.assertEqual(self.code(requests.decide_removal, AGENT, {"agent"}, m, True, FIL,
                                   "x"), (403, "pas_auteur"))
        # A sister session of the author (outside its lineage) does not withdraw.
        self.assertEqual(self.code(requests.decide_removal, AGENT, A, m, False, FIL, "x"),
                         (403, "pas_auteur"))
        self.assertEqual(self.code(requests.decide_removal, AGENT, A, m, True, FIL, " "),
                         (422, "motif_requis"))
        self.assertEqual(self.code(requests.decide_removal, AGENT, A, m, True,
                                   avec(state="archive"), "x"), (409, "fil_archive"))

    def test_reponse(self):
        from sentinel_agora.v2.services import requests
        self.assertEqual(requests.decide_reply(5, ["A", "B", "C"], [2, 0, 2], None), [2, 0])
        self.assertEqual(self.code(requests.decide_reply, 5, None, [0], None),
                         (422, "champ_invalide"))
        self.assertEqual(self.code(requests.decide_reply, 5, ["A"], [3], None),
                         (422, "champ_invalide"))
        self.assertEqual(self.code(requests.decide_reply, 5, ["A"], None, None),
                         (422, "reponse_vide"))
        pr = requests.reply_sentence
        # The option's text, never a letter or a [k/n] counter.
        self.assertEqual(pr(["hash de 12 caracteres", "hash complet"], [1], "plutot celui-la",
                            "Quel hash ?"),
                         "Choisi : « hash complet » "
                         "— Sur « Quel hash ? » — plutot celui-la")
        self.assertEqual(pr(["C", "B", "A"], [2], "", ""),
                         "Choisi : « A »")
        # Several chosen, in the order of the options; those not retained are never quoted.
        self.assertEqual(pr(["x", "y", "z"], [2, 0], "", ""), "Choisi : « x », « z »")
        self.assertEqual(pr(["x", "y"], [0, 1], "", ""), "Choisi : « x », « y »")
        # No choice, free text kept.
        self.assertEqual(pr(["x", "y"], [], "voir plus tard", "Q ?"),
                         "Aucun choix — Sur « Q ? » — voir plus tard")
        # Without options: no choice segment.
        self.assertEqual(pr(None, [], "ok", "Q ?"), "Sur « Q ? » — ok")
        # Chosen in full, whitespace collapsed; no mention of the others.
        long = "l" * 120
        self.assertEqual(pr([long, "z" * 60], [0], "", ""), f"Choisi : « {long} »")
        self.assertEqual(pr(["a  b\nc", "z"], [0], "", ""), "Choisi : « a b c »")


class AttenteTour270(unittest.TestCase):
    """the ⏳ line of a message held back by a turn in progress."""

    def test_texte(self):
        d = {"session": "agora-claude@sentinel « Dev »", "depuis": "21:30", "messages": [79393]}
        self.assertEqual(events.texte("attente_tour", d),
                         "⏳ agora-claude@sentinel « Dev » is busy with a turn in progress "
                         "(since 21:30): msg 79393 will be delivered to it at the end of the turn")
        d["messages"] = [5, 7]
        self.assertIn("msgs 5, 7 will be delivered to it", events.texte("attente_tour", d))

    def test_muette(self):
        self.assertTrue(events.sans_livraison("attente_tour", {"session": "x", "messages": [1]}))


if __name__ == "__main__":
    unittest.main()
