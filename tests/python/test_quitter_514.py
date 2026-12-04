"""Muting a thread disappears, "leave the thread" replaces it, and existing mutes become
departures (v53 -> v54 migration). PURE unit tests: neither database nor server.

- the mute conversion plan (`domain.mutes.convertir`): archive untouched, departure with a
  line in an open thread, without a line in a closed thread, the last participant stays, the
  creator hands over the creation, the mandate is lifted, a mute without its own
  participation removes nothing;
- the thread line « X a quitté le fil » (`retrait` event, `quitte`);
- the scope of `quitter` (the orchestrator's decision): the session that asks for it, not the
  whole agent; proof by the negative, two sessions of the same agent in a thread, one leaves,
  the other stays;
- muting leaves the rights, the visible grammar, the rules; `agora quitter` enters them.
"""

import unittest
from pathlib import Path

from sentinel_agora.v2 import grammar as gram
from sentinel_agora.v2 import policy
from sentinel_agora.v2.domain import events as ev
from sentinel_agora.v2.domain import leave as dq
from sentinel_agora.v2.domain import mutes as ds
from sentinel_agora.v2.domain.participant import Participant

ICI = Path(__file__).resolve().parents[2]


def _p(agent, session=None, role="membre", joined="2026-10-01T10:00:00Z",
       name=None, code=None, session_role=None, agent_type="agent"):
    return Participant(agent_id=agent, role=role, session_id=session, joined_at=joined,
                       name=name or f"a{agent}", machine="sentinel", agent_type=agent_type,
                       session_code=code, session_role=session_role)


def _fil(id_, state="ouvert", lignes=(), holder=None, msession=None, scope="personal"):
    return ds.ThreadToConvert(id=id_, state=state, scope=scope, mandate_holder=holder,
                            mandate_session=msession, lignes=tuple(lignes))


class PlanDeConversion(unittest.TestCase):

    def test_fil_ouvert_depart_avec_ligne(self):
        thread_row = _fil(108, lignes=[_p(1, role="createur", joined="2026-10-01T09:00:00Z"),
                                _p(2, 146, code="nales", session_role="Contrôle")])
        [d] = ds.convert([ds.Mute(108, 2, 146)], {108: thread_row})
        self.assertEqual(d.issue, "depart")
        self.assertTrue(d.ligne_du_fil)
        self.assertEqual([(p.agent_id, p.session_id) for p in d.lignes], [(2, 146)])
        self.assertIsNone(d.successeur)
        self.assertFalse(d.mandat_leve)
        self.assertEqual(d.retire, "a2@sentinel#Contrôle")

    def test_fil_ferme_depart_sans_ligne(self):
        thread_row = _fil(9, "ferme", [_p(1, role="createur"), _p(2)])
        [d] = ds.convert([ds.Mute(9, 2, None)], {9: thread_row})
        self.assertEqual((d.issue, d.ligne_du_fil), ("depart", False))

    def test_archive_intouche(self):
        thread_row = _fil(3, "archive", [_p(1, role="createur"), _p(2)])
        [d] = ds.convert([ds.Mute(3, 2, None)], {3: thread_row})
        self.assertEqual(d.issue, "archive")
        self.assertEqual(d.lignes, ())

    def test_dernier_participant_reste(self):
        thread_row = _fil(5, "ferme", [_p(1, 7, role="createur")])
        [d] = ds.convert([ds.Mute(5, 1, 7)], {5: thread_row})
        self.assertEqual(d.issue, "dernier")
        self.assertEqual(d.lignes, ())

    def test_createur_cede_la_creation_a_l_humain(self):
        thread_row = _fil(6, "ferme", [_p(1, role="createur", joined="2026-10-01T08:00:00Z"),
                                _p(2, joined="2026-10-01T09:00:00Z"),
                                _p(3, joined="2026-10-01T10:00:00Z", agent_type="humain")])
        [d] = ds.convert([ds.Mute(6, 1, None)], {6: thread_row})
        self.assertEqual(d.issue, "depart")
        self.assertEqual(d.successeur.agent_id, 3)

    def test_sourdines_successives_dans_un_fil(self):
        # Three mutes, three participants: the first two leave, the last one stays (never a thread
        # without a participant).
        thread_row = _fil(115, lignes=[_p(1, 11, role="createur"), _p(2, 12), _p(3, 13)])
        ds_ = [ds.Mute(115, 3, 13), ds.Mute(115, 1, 11), ds.Mute(115, 2, 12)]
        issues = {(d.sourdine.agent_id): d for d in ds.convert(ds_, {115: thread_row})}
        self.assertEqual(issues[1].issue, "depart")
        self.assertEqual(issues[1].successeur.agent_id, 2)
        self.assertEqual(issues[2].issue, "depart")
        self.assertEqual(issues[2].successeur.agent_id, 3)
        self.assertEqual(issues[3].issue, "dernier")

    def test_sourdine_de_session_sans_ligne_propre(self):
        # The session has no row of its own (the agent takes part at agent level, or it is already
        # gone): sisters are not removed.
        thread_row = _fil(4, "ferme", [_p(1, role="createur"), _p(2)])
        [d] = ds.convert([ds.Mute(4, 2, 99)], {4: thread_row})
        self.assertEqual(d.issue, "deja_parti")
        self.assertEqual(d.lignes, ())

    def test_sourdine_d_agent_emporte_toutes_ses_lignes(self):
        thread_row = _fil(8, "ouvert", [_p(1, role="createur"), _p(2), _p(2, 21), _p(2, 22)])
        [d] = ds.convert([ds.Mute(8, 2, None)], {8: thread_row})
        self.assertEqual(sorted(p.session_id or 0 for p in d.lignes), [0, 21, 22])
        self.assertEqual(d.retire, "a2@sentinel")

    def test_mandat_leve_et_ligne_meme_ferme(self):
        thread_row = _fil(10, "ferme", [_p(1, role="createur"), _p(2, 20)], holder=2, msession=20)
        [d] = ds.convert([ds.Mute(10, 2, 20)], {10: thread_row})
        self.assertTrue(d.mandat_leve)
        # The mandate register anchors on the line: it is written.
        self.assertTrue(d.ligne_du_fil)

    def test_fil_d_equipe_nomme_sans_machine(self):
        thread_row = _fil(11, lignes=[_p(1, role="createur"), _p(2)], scope="team")
        [d] = ds.convert([ds.Mute(11, 2, None)], {11: thread_row})
        self.assertEqual(d.retire, "a2")

    def test_fil_inconnu_ignore(self):
        [d] = ds.convert([ds.Mute(404, 2, None)], {})
        self.assertEqual(d.issue, "deja_parti")

    def test_comptes(self):
        threads = {1: _fil(1, lignes=[_p(1, role="createur"), _p(2)]),
                2: _fil(2, "archive", [_p(1, role="createur"), _p(2)])}
        plan = ds.convert([ds.Mute(1, 2, None), ds.Mute(2, 2, None)], threads)
        self.assertEqual(ds.comptes(plan), {"depart": 1, "archive": 1, "dernier": 0,
                                            "deja_parti": 0, "lignes_du_fil": 1})


class LigneDuDepart(unittest.TestCase):

    def test_quitter(self):
        self.assertEqual(ev.texte("retrait", {"par": "agent", "qui": "x@m", "retire": "x@m",
                                              "quitte": True}),
                         "x@m left the thread")

    def test_quitter_createur_et_mandat(self):
        self.assertEqual(
            ev.texte("retrait", {"par": "agent", "qui": "x@m", "retire": "x@m",
                                 "quitte": True, "createur": "y@m", "mandat_leve": True}),
            "x@m left the thread; creator role passes to y@m; held the mandate, "
            "which is lifted")

    def test_sourdine_convertie(self):
        self.assertEqual(ev.texte("retrait", ds.event_data("x@m#r", None, False)),
                         "x@m#r left the thread (mute converted to departure)")


class PorteeDeQuitter(unittest.TestCase):
    """The same agent carries several sessions (the Agora Expert, the Operator…): `quitter` only
    takes out the session that asks for it.
    """

    def test_negative_deux_sessions_l_une_quitte_l_autre_reste(self):
        # The Operator (31) and the Expert (32), two sessions of agent 2, each with its row in the
        # thread: the Operator leaves.
        lignes = [_p(1, role="createur"), _p(2, 31), _p(2, 32)]
        d = dq.portee(lignes, 2, 31, [dq.Sibling(32, "Expert")])
        self.assertEqual(d.mode, "session")
        self.assertEqual([(p.agent_id, p.session_id) for p in d.lignes], [(2, 31)])
        self.assertEqual(d.carried_away, ())
        # The Expert remains a participant: its row stays, it still receives.
        restent = [(p.agent_id, p.session_id) for p in d.remaining_ones(lignes)]
        self.assertIn((2, 32), restent)
        self.assertFalse(d.does_cover((2, 32)))
        self.assertTrue(d.does_cover((2, 31)))

    def test_ligne_de_session_quitte_meme_si_l_agent_a_aussi_la_sienne(self):
        lignes = [_p(1, role="createur"), _p(2), _p(2, 31)]
        d = dq.portee(lignes, 2, 31, [dq.Sibling(32, "Expert")])
        self.assertEqual(d.mode, "session")
        self.assertEqual([p.session_id for p in d.lignes], [31])
        # The agent's row remains: neither it nor the agent identity leaves.
        self.assertFalse(d.does_cover((2, None)))

    def test_ligne_d_agent_les_soeurs_sans_ligne_sortent_aussi(self):
        # Pre-v15 case: the agent takes part at agent level. The leaving session removes that row; the
        # open sisters that took part through it leave too; the one with its own row stays.
        lignes = [_p(1, role="createur"), _p(2), _p(2, 33)]
        d = dq.portee(lignes, 2, 31, [dq.Sibling(32, "Expert"), dq.Sibling(33, "Compta")])
        self.assertEqual(d.mode, "ligne_agent")
        self.assertEqual([p.session_id for p in d.lignes], [None])
        self.assertEqual([s.nom for s in d.carried_away], ["Expert"])
        self.assertEqual(sorted(d.leaving_sessions), [31, 32])
        self.assertEqual([p.session_id for p in d.remaining_ones(lignes) if p.agent_id == 2], [33])
        self.assertTrue(d.does_cover((2, None)))
        self.assertTrue(d.does_cover((2, 32)))
        self.assertFalse(d.does_cover((2, 33)))

    def test_sans_session_l_agent_entier(self):
        # The human (interface) and a call without a session: all rows.
        lignes = [_p(1, role="createur"), _p(2), _p(2, 31)]
        d = dq.portee(lignes, 2, None, [])
        self.assertEqual(d.mode, "agent")
        self.assertEqual(len(d.lignes), 2)
        self.assertTrue(d.does_cover((2, 99)))

    def test_pas_participant(self):
        self.assertIsNone(dq.portee([_p(1, role="createur"), _p(2, 32)], 2, 31, []))
        self.assertIsNone(dq.portee([_p(1, role="createur")], 2, None, []))

    def test_mandat_d_agent_leve_quand_la_derniere_ligne_part(self):
        d = dq.portee([_p(1, role="createur"), _p(2, 31)], 2, 31, [])
        self.assertTrue(d.does_cover((2, None)))

    def test_createur(self):
        lignes = [_p(1), _p(2, 31, role="createur"), _p(2, 32)]
        self.assertTrue(dq.portee(lignes, 2, 31, []).created)
        self.assertFalse(dq.portee(lignes, 2, 32, []).created)

    def test_ligne_du_fil_nomme_les_soeurs_emportees(self):
        self.assertEqual(
            ev.texte("retrait", {"par": "agent", "qui": "x@m", "retire": "x@m#Operateur",
                                 "quitte": True, "emportees": ["x@m#Expert"]}),
            "x@m#Operateur left the thread; x@m#Expert, participating via the same "
            "agent entry, also left")
        self.assertEqual(
            ev.texte("retrait", {"par": "agent", "qui": "x@m", "retire": "x@m#a",
                                 "quitte": True, "emportees": ["x@m#b", "x@m#c"]}),
            "x@m#a left the thread; x@m#b, x@m#c, participating via the same "
            "agent entry, also left")


class SourdineRetiree(unittest.TestCase):

    def test_droits(self):
        self.assertNotIn("sourdine", policy.CAN)
        self.assertEqual(set(policy.CAN["quitter"]), {"participant"})

    def test_grammaire(self):
        visibles = {gram.synopsis_court(c) for c in gram.COMMANDS if not c.cachee}
        self.assertTrue(any(s.startswith("agora leave <thread>") for s in visibles), visibles)
        self.assertFalse(any(s.startswith("agora sourdine") for s in visibles))
        quitter = gram.command_named("quitter")
        self.assertEqual(quitter.nom, "leave")
        self.assertEqual(quitter.famille, "Threads")

    def test_regles(self):
        texte = (ICI / "sentinel_agora" / "v2" / "rules.md").read_text(encoding="utf-8")
        self.assertNotIn("sourdine", texte.lower())
        fiche = [l for l in texte.splitlines() if l.startswith("- [fiche]")]
        self.assertTrue(any("agora quitter" in l for l in fiche))

    def test_plus_de_table_ni_de_fonctions(self):
        from sentinel_agora.v2.db import delivery, schema
        self.assertNotIn("thread_mutes", schema.TABLES)
        # A fresh database: the v53 shape, then the table dropped (the v54 block).
        self.assertEqual(delivery.SQL_V54, ("DROP TABLE thread_mutes",))
        self.assertEqual(schema.full_sql_v54(),
                         schema.full_sql_v53() + "DROP TABLE thread_mutes;\n")
        self.assertTrue(schema.full_sql().startswith(schema.full_sql_v54()))
        for nom in ("mute_thread", "unmute_thread", "muted_threads", "mutes_du_fil",
                    "mutes_de", "mutes_of"):
            self.assertFalse(hasattr(delivery, nom), nom)
        self.assertEqual(schema.VERSION, 100)  # v75 follows v74, v76 follows v75, v77 follows v76, v78 follows v77, v79 follows v78, v80 follows v79; v81 (for whom); v85 (creator_absent, "without me"); v86 (the attached video); v87 (the attached audio); v88 ("said by" a named human); v89 (automatic handoff); v90 (enrollment account); v91 (the ⏳ line); v92 (e-mail address); v93 (passkeys); v94 (the human without a machine); v95 (the code gateway), v96 (its history); v97 (its presence); v98 (pinned documents); v100 (the place of shortcuts)


if __name__ == "__main__":
    unittest.main()
