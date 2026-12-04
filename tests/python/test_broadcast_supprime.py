"""The broadcast is removed. PURE tests, without server or database:

- creating a broadcast (agent or interface) is refused with `broadcast_supprime`, with an
  advice, before any write;
- the three `broadcast` threads of production stay in the database, archived: the pure rules
  read them without KeyError and no longer give them any privilege (neither reading by all,
  nor entry by writing, nor joining);
- nothing remains in the code: no type registry, no emission of a `broadcast` Ariane entry,
  no broadcast recipients;
- the other kinds of Ariane entries (invitation, signal, sign, relaunch) are still emitted;
- the CHECK of the tables does not move (no migration).

    ~/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_broadcast_supprime.py
"""

import asyncio
import dataclasses
import inspect
import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.actor import Actor  # noqa: E402
from sentinel_agora.v2.db import delivery  # noqa: E402
from sentinel_agora.v2.db import schema as db_schema  # noqa: E402
from sentinel_agora.v2.db import threads as tdb  # noqa: E402
from sentinel_agora.v2.db.threads import threads as tdb_fils  # noqa: E402
from sentinel_agora.v2.domain import thread_rules  # noqa: E402
from sentinel_agora.v2.domain import invitations as di  # noqa: E402
from sentinel_agora.v2.domain.thread_row import Thread  # noqa: E402
from sentinel_agora.v2.errors import AgoraError  # noqa: E402
from sentinel_agora.v2.services import breadcrumbs, documents, messages  # noqa: E402
from sentinel_agora.v2.services.thread_actions import composition  # noqa: E402

AGENT = Actor("agent", 7, 70, "agent-x@sentinel")
HUMAIN = Actor("humain", 9, None, "clara@sentinel")
# One of the three production threads (10, 12, 15): type `broadcast`, archived.
ANCIEN = Thread(id=10, state="archive", type="broadcast", created_by=2, closed_reason=None,
             closed_at=None, human_quote="une citation")
FERME = Thread(id=12, state="ouvert", type="ferme", created_by=7, closed_reason=None,
            closed_at=None)


def refus(f, *a, **k):
    with unittest.TestCase().assertRaises(AgoraError) as e:
        f(*a, **k)
    return e.exception


class CreationRefusee(unittest.TestCase):

    def test_agent_avec_citation(self):
        e = refus(thread_rules.decide_opening, AGENT, "broadcast", "Sujet", "dit par Clara")
        self.assertEqual(e.body["error"], "broadcast_supprime")
        self.assertIn("closed thread", e.body["what_to_do"])
        self.assertIn("participants", e.body["what_to_do"])
        self.assertTrue(e.body["why"])
        self.assertLess(e.status, 500)

    def test_agent_sans_citation(self):
        # Before: `citation_requise`. The refusal no longer depends on the quote.
        e = refus(thread_rules.decide_opening, AGENT, "broadcast", "Sujet", None)
        self.assertEqual(e.body["error"], "broadcast_supprime")

    def test_interface_refuse_avant_toute_base(self):
        # `db` and `config` are None: the refusal falls before touching them.
        e = None
        try:
            asyncio.run(composition.open_by_human(
                None, None, HUMAIN, type_="broadcast", agent=None, refs=[], sujet="Sujet",
                but=None))
        except AgoraError as exc:
            e = exc
        self.assertIsNotNone(e, "l'interface n'a pas refuse le broadcast")
        self.assertEqual(e.body["error"], "broadcast_supprime")

    def test_agent_via_le_service_refuse_avant_toute_base(self):
        e = None
        try:
            asyncio.run(composition.ouvrir(
                None, None, AGENT, type_="broadcast", sujet="Sujet", refs=[],
                human_quote="x", refers_to=None, but=None, mandate_spec=None))
        except (AgoraError, AttributeError) as exc:
            e = exc
        self.assertIsInstance(e, AgoraError, "le refus doit tomber avant la configuration")
        self.assertEqual(e.body["error"], "broadcast_supprime")

    def test_le_fil_ferme_s_ouvre_toujours_sans_citation(self):
        self.assertEqual(thread_rules.decide_opening(AGENT, "ferme", " Sujet ", None),
                         ("Sujet", None))


class AnciensFilsLisiblesSansPrivilege(unittest.TestCase):
    """The pure rules on an archived `broadcast` thread: neither KeyError, nor right."""

    def test_pas_de_registre_des_types(self):
        self.assertFalse(hasattr(thread_rules, "TYPES_DE_FIL"))
        self.assertFalse(hasattr(thread_rules, "TypeDeFil"))
        self.assertFalse(hasattr(Thread, "is_broadcast"))

    def test_ecrire_n_y_fait_plus_entrer(self):
        self.assertEqual(refus(messages.decide_write, AGENT, {"agent"}, ANCIEN)
                         .body["error"], "non_participant")

    def test_deposer_n_y_fait_plus_entrer(self):
        self.assertEqual(refus(documents.decide_repository, AGENT, {"agent"}, ANCIEN)
                         .body["error"], "non_participant")

    def test_un_participant_garde_son_droit_mais_l_archive_refuse(self):
        e = refus(messages.decide_write, AGENT, {"agent", "participant"}, ANCIEN)
        self.assertEqual(e.body["error"], "fil_archive")

    def test_jointure_d_un_agent_refusee(self):
        e = refus(thread_rules.decide_join, AGENT, {"agent"}, ANCIEN)
        self.assertEqual(e.body["error"], "fil_ferme_sur_invitation")
        e = refus(thread_rules.decide_join, AGENT, {"agent"}, FERME)
        self.assertEqual(e.body["error"], "fil_ferme_sur_invitation")

    def test_jointure_de_l_humain_n_est_plus_un_cas_broadcast(self):
        e = refus(thread_rules.decide_join, HUMAIN, {"humain"}, ANCIEN)
        self.assertEqual(e.body["error"], "fil_archive")   # and no longer `broadcast`
        self.assertTrue(thread_rules.decide_join(HUMAIN, {"humain"}, FERME))

    def test_invitation_et_retrait_ne_disent_plus_broadcast(self):
        ouvert = dataclasses.replace(ANCIEN, state="ouvert")
        for f in (thread_rules.decide_invitation, thread_rules.decide_rights_removal):
            try:
                f(AGENT, {"agent", "participant", "createur"}, ouvert)
            except AgoraError as exc:
                self.assertNotEqual(exc.body["error"], "broadcast")
        # the creator removed by their participant kind.
        self.assertIsNone(thread_rules.decide_rights_removal(
            AGENT, {"agent", "participant", "createur"}, FERME))
        self.assertEqual(refus(thread_rules.decide_rights_removal, AGENT,
                               {"agent", "participant", "createur"}, ANCIEN).body["error"],
                         "fil_archive")

    def test_demande_d_entree_ne_dit_plus_broadcast(self):
        from datetime import datetime
        ouvert = dataclasses.replace(ANCIEN, state="ouvert")
        # Neither KeyError nor `broadcast`: the request follows the rule of a closed thread.
        self.assertIsNone(di.decide_join_request({"agent"}, ouvert, None,
                                                    datetime(2026, 1, 1), 5))
        self.assertIsNone(di.decide_join_request({"agent"}, FERME, None,
                                                    datetime(2026, 1, 1), 5))
        e = refus(di.decide_join_request, {"agent"}, ANCIEN, None, datetime(2026, 1, 1), 5)
        self.assertEqual(e.body["error"], "fil_archive")

    def test_lecture_par_tous_disparue_de_la_visibilite_sql(self):
        self.assertNotIn("broadcast", tdb_fils.VISIBLE)
        self.assertIn("thread_participants", tdb_fils.VISIBLE)
        self.assertFalse(hasattr(tdb_fils, "_TYPES_LISIBLES_PAR_TOUS"))

    def test_acces_fil_ne_connait_plus_de_lecture_par_tous(self):
        from sentinel_agora.v2.services import thread_access
        self.assertNotIn("lisible_par_tous", inspect.getsource(thread_access))


class PlusDEmissionAriane(unittest.TestCase):

    def test_plus_de_fonction_broadcast(self):
        self.assertFalse(hasattr(breadcrumbs, "broadcast"))
        self.assertFalse(hasattr(delivery, "broadcast_recipients"))
        self.assertNotIn("broadcast_recipients", getattr(delivery, "__all__", ()))

    def test_les_autres_sortes_restent_emises(self):
        for nom in ("invitation", "report_signal", "lifecycle"):
            self.assertTrue(callable(getattr(breadcrumbs, nom)), nom)
        self.assertTrue(callable(delivery.emit))

    def test_aucune_creation_n_emet_un_broadcast(self):
        src = inspect.getsource(composition)
        self.assertNotIn("ariane.broadcast", src)
        self.assertNotIn('"broadcast", line', inspect.getsource(breadcrumbs))

    def test_ecrire_ne_porte_plus_de_parametre_d_entree(self):
        from sentinel_agora.v2.db import documents as ddb
        from sentinel_agora.v2.db.messages import messages as mdb
        self.assertNotIn("join_broadcast", inspect.signature(mdb.create).parameters)
        self.assertNotIn("join_broadcast", inspect.signature(ddb.create).parameters)


class RestesDeSchema(unittest.TestCase):
    """The v44 CHECK of Ariane entries no longer knows `broadcast`; the original shape (v43) stays
    frozen in the migration block, which does not carry over those entries.
    """

    def test_check_des_entrees_d_ariane_sans_broadcast(self):
        from sentinel_agora.v2.db import delivery
        table, insertion = delivery.SQL_V44[0], delivery.SQL_V44[1]
        self.assertIn("kind IN ('invitation','signal','signe','relance')", table)
        self.assertNotIn("broadcast", table)
        self.assertIn("WHERE kind <> 'broadcast'", insertion)

    def test_la_base_neuve_passe_par_le_bloc_v44(self):
        # v45 is added after; the v44 shape ends with this block.
        self.assertGreaterEqual(db_schema.VERSION, 44)
        self.assertTrue(db_schema.full_sql_v44().endswith(
            "".join(s + ";\n" for s in db_schema.delivery.SQL_V44)))


if __name__ == "__main__":
    unittest.main()
