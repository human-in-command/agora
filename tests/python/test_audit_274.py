"""Instant unit tests of the audit fixes: the "terminate" rule, the consistency of events
between the domain and the database CHECK, the mandatory event of a system line. (The
decision of the Claude hook when Agora is unreachable, start the relay anyway, F4, left with
the relay: the connector now keeps the declaration pending, see test_cale_claude.) Neither
server, nor network, nor database.

  ~/projects/perso/agora/.venv/bin/python \\
      -m unittest discover -s tests/python -p test_audit_274.py   (from the repository root)
"""

import asyncio
import unittest
from pathlib import Path

from sentinel_agora.v2 import policy
from sentinel_agora.v2.db import messages as mdb
from sentinel_agora.v2.db import schema
from sentinel_agora.v2.domain import events as ev
from sentinel_agora.v2.domain import launch as dl

ICI = Path(__file__).resolve().parents[2]


# -- 1. terminate a session spawned by Agora --------------------------------------------

LANCEMENT = {"id": 7, "demandeur_session": 40}


def peut_terminer(kind, lineage_chain=(), cible=50, launch=LANCEMENT):
    return policy.can("terminer", dl.kinds_end(kind=kind, lineage_chain=set(lineage_chain),
                                                 session_target=cible, launch=launch))


class Terminer(unittest.TestCase):

    def test_humain_et_operateur(self):
        self.assertTrue(peut_terminer("humain"))
        self.assertTrue(peut_terminer("operateur"))

    def test_la_session_elle_meme(self):
        self.assertTrue(peut_terminer("agent", lineage_chain={50}))

    def test_la_session_qui_l_a_lancee_ou_son_heritiere(self):
        self.assertTrue(peut_terminer("agent", lineage_chain={40}))
        self.assertTrue(peut_terminer("agent", lineage_chain={41, 40}))   # relaunched from 40

    def test_preuve_negative_un_autre_agent_refuse(self):
        # Before this fix: no rule, any agent terminated any spawned session.
        self.assertFalse(peut_terminer("agent", lineage_chain={99}))
        self.assertFalse(peut_terminer("agent", lineage_chain=set()))
        self.assertEqual(dl.kinds_end(kind="agent", lineage_chain={99}, session_target=50,
                                       launch=LANCEMENT), set())

    def test_session_pas_lancee_par_agora(self):
        # Not a spawn: only "itself" remains; verifier_fin will then refuse (`pas_lancee`), the right
        # says nothing about the state.
        self.assertEqual(dl.kinds_end(kind="agent", lineage_chain={50}, session_target=50,
                                       launch=None), {"soi"})
        self.assertFalse(peut_terminer("agent", lineage_chain={40}, launch=None))

    def test_genres_connus_de_policy(self):
        self.assertLessEqual(policy.CAN["terminer"], set(policy.KINDS))


# -- 2. events: domain <-> database CHECK ------------------------------------------

# The CHECK of production v22 (ALTER form), copy of sqlite_schema taken on 01/10.
CHECK_V22 = ("deleted_reason TEXT, caused_by_session INTEGER REFERENCES sessions(id), "
             "event TEXT CHECK (event IS NULL OR event IN ('ouverture', 'invitation', "
             "'jointure', 'retrait', 'fermeture', 'fermeture_froid', 'reouverture', "
             "'renommage', 'but', 'etape_ajout', 'etape_statut', 'etape_retrait', 'mandat', "
             "'document')), event_data TEXT, pour_session INTEGER REFERENCES sessions(id),")


def ecart(domaine, base) -> set:
    return set(domaine) ^ set(base)


class CoherenceEvenements(unittest.TestCase):

    def test_domaine_egal_liste_figee_de_la_base(self):
        """Fails if an event is added to domain/events.py without being copied into
        db/messages.EVENEMENTS_EN_BASE (and hence without a migration).
        """
        self.assertEqual(ecart(ev.EVENEMENTS, mdb.EVENTS_IN_DB), set())
        self.assertEqual(len(mdb.EVENTS_IN_DB), len(set(mdb.EVENTS_IN_DB)))

    def test_preuve_negative_un_evenement_ajoute_se_voit(self):
        self.assertEqual(ecart(ev.EVENEMENTS + ("nouveau",), mdb.EVENTS_IN_DB),
                         {"nouveau"})

    def test_base_neuve_porte_la_liste_figee(self):
        """The CHECK of a fresh database (full_sql) is the frozen list, not a derivation from the
        domain.
        """
        self.assertEqual(mdb.check_events_of(mdb.MESSAGES_TABLE), mdb.EVENTS_IN_DB)
        self.assertIn(mdb.MESSAGES_TABLE, schema.full_sql())

    def test_la_v22_demande_la_reconstruction(self):
        lu = mdb.check_events_of(CHECK_V22)
        self.assertEqual(len(lu), 14)
        self.assertNotEqual(lu, mdb.EVENTS_IN_DB)
        self.assertIsNone(mdb.check_events_of("event TEXT, event_data TEXT"))

    def test_chaque_evenement_a_son_texte(self):
        self.assertEqual(set(ev.EVENEMENTS) - set(ev.TEXTES), set())


class TextesNeufs(unittest.TestCase):
    """The derived texts keep, to the character, those the services wrote before (the former
    f-strings, copied).
    """

    def test_lancement(self):
        qui, outil, machine = "Clara", "claude-code", "sentinel"
        ou, role, aid = "dépôt Nexus", "dev", 3
        self.assertEqual(
            ev.texte("lancement", {"qui": qui, "outil": outil, "machine": machine, "ou": ou,
                                   "role": role, "action": aid}),
            f'Spawn requested by {qui}: a {outil} session on {machine}, '
            f'{ou}, role "{role}" (action #{aid}).')
        self.assertEqual(
            ev.texte("lancement_fait", {"machine": machine, "outil": outil, "ou": ou,
                                        "action": aid}),
            f"Session spawned on {machine} ({outil}, {ou}) — it joins the thread upon "
            f"declaration (action #{aid}).")
        self.assertEqual(
            ev.texte("lancement_echec", {"action": aid, "machine": machine, "raison": "x"}),
            f"Spawn #{aid} failed on {machine}: x.")
        self.assertEqual(ev.texte("lancement_echec", {"action": aid, "raison": "muet"}),
                         f"Spawn #{aid} failed: muet.")

    def test_fins(self):
        nom = "nexus-claude@sentinel « dev »"
        self.assertEqual(ev.texte("fin_demandee", {"qui": "Clara", "session": nom, "action": 4}),
                         f"Termination requested by Clara for session {nom} (action #4).")
        self.assertEqual(ev.texte("fin_faite", {"session": nom, "action": 4}),
                         f"Session {nom} terminated from Agora (action #4).")
        self.assertEqual(ev.texte("fin_echec", {"session": nom, "raison": "r", "action": 4}),
                         f"Termination of session {nom} failed: r (action #4).")

    def test_demandes(self):
        self.assertEqual(ev.texte("demande_retiree", {"demande": 12, "qui": "a@s", "raison": "r"}),
                         "Request #12 withdrawn by a@s: r")
        self.assertEqual(ev.texte("question_close", {"demande": 12, "qui": "clara@sentinel"}),
                         "Question #12 closed by clara@sentinel: the request is withdrawn, "
                         "it is no longer waiting for an answer.")

    def test_fermeture_froid(self):
        self.assertEqual(ev.texte("fermeture_froid", {"fil": 9, "jours": "3.2"}),
                         "Thread closed automatically: no message for 3.2 d (cold "
                         "threshold). To reopen: POST /v2/threads/9/reopen "
                         "{\"reason\": ...}.")


class EvenementObligatoire(unittest.TestCase):

    def test_ligne_sans_evenement_refusee(self):
        # Refusal before any database access (con = None).
        with self.assertRaises(ValueError):
            asyncio.run(mdb.insert_system(None, 1, "texte libre", "2026-10-01T00:00:00Z"))
        # `insert_system` no longer checks that `content` is the text derived from the event (that
        # check imported `domain/events` from `db`, which has no place there any more: the text is
        # composed before writing, at the caller); see test_evenements.MigrationEtPortes for the
        # behavior kept: an event AND its values remain mandatory).


# -- 3. the Claude hook, Agora unreachable -----------------------------------------------

if __name__ == "__main__":
    unittest.main()
