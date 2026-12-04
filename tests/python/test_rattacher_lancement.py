""""Terminate" a spawned session whose spawn action was never returned. The real case: session
117 (forge-demo-zcode), spawned by action 57 that the machine TOOK without ever returning it
(blocked loop): the sweeper failed it, while the conversation declared itself 1.8 s after the
request, with its key. No `faite` spawn with `resultat.session_id`: "terminate" answered
`pas_lancee`.

The after-the-fact attachment (`dl.lancement_orphelin`, pure;
`db.actions.lancements_sans_session`; `_rattacher_orphelin` in the service) makes the session
terminable as spawned. Proofs by the negative: without a candidate, outside the window, or a
candidate already claimed, the session stays `non`; a third-party agent stays `pas_lanceur`
(rights unchanged).
"""

import asyncio
import unittest
from datetime import datetime, timedelta, timezone
from unittest.mock import AsyncMock, patch

from sentinel_agora.v2 import clock
from sentinel_agora.v2 import config as cfgmod
from sentinel_agora.v2.actor import Actor
from sentinel_agora.v2.domain import launch as dl
from sentinel_agora.v2.domain.action import Action
from sentinel_agora.v2.domain.session import Session
from sentinel_agora.v2.errors import AgoraError
from sentinel_agora.v2.services.launch import session_cycle as cs

NOW = datetime(2026, 10, 6, 12, 0, tzinfo=timezone.utc)
ISO = clock.format_dt

# The real case: action 57 requested at 09:11:13, swept at 09:22:09; session 117 declared at
# 09:11:14, on the same installation (sentinel x zcode).
DEMANDE_57 = datetime(2026, 10, 6, 9, 11, 13, tzinfo=timezone.utc)
FINI_57 = datetime(2026, 10, 6, 9, 22, 9, tzinfo=timezone.utc)
DEBUT_117 = datetime(2026, 10, 6, 9, 11, 14, tzinfo=timezone.utc)
CLE_117 = "sess_13bea542-be0e-4f4e-a8f2-6d1930ed4e54"


def _lire(v):
    return clock.parse(v) if v else None


def _orpheline(id_=57, **kw):
    """Action 57 as in the database: failed by the sweeper (taken, never returned), no session claims
    it, key never returned.
    """
    base = dict(id=id_, type=dl.TYPE_LAUNCH, etat="echouee", demandeur_kind="humain",
                demandeur_handle="Clara", profondeur=1,
                demande_le=ISO(DEMANDE_57), fini_le=ISO(FINI_57),
                cible_installation=2, fil_origine=89,
                parametres={"machine": "sentinel", "outil": "zcode",
                            "depot": "forge-demo", "role": "contrôleur"},
                resultat={"statut": "expire", "detail": "prise mais jamais rendue",
                          "expiree": True, "etat_avant": "en_cours"})
    base.update(kw)
    return Action(**base)


# -- domain -------------------------------------------------------------------------------


class LancementOrphelin(unittest.TestCase):
    """`dl.lancement_orphelin`: the key first, otherwise the date window on the same installation."""

    def test_cas_reel_117(self):
        a = dl.orphan_launch(installation_id=2, session_key=CLE_117,
                                  started_at=ISO(DEBUT_117),
                                  candidates=[vars(_orpheline())], parse=_lire)
        self.assertIsNotNone(a)
        self.assertEqual(a["id"], 57)

    def test_fenetre_sans_cle_sur_la_session(self):
        # Session 117 before its declaration... would have no key: the window alone is enough (that is
        # its case: action 57 returned nothing).
        a = dl.orphan_launch(installation_id=2, session_key=None,
                                  started_at=ISO(DEBUT_117),
                                  candidates=[vars(_orpheline())], parse=_lire)
        self.assertEqual(a and a["id"], 57)

    def test_par_la_cle_quelle_que_soit_l_installation(self):
        a = _orpheline(60, cible_installation=9,
                       resultat={"statut": "fait", "session_key": CLE_117})
        r = dl.orphan_launch(installation_id=2, session_key=CLE_117,
                                  started_at=ISO(DEBUT_117),
                                  candidates=[vars(a)], parse=_lire)
        self.assertEqual(r["id"], 60)

    def test_la_plus_proche_gagne(self):
        loin = _orpheline(6, demande_le=ISO(DEMANDE_57 - timedelta(minutes=14)),
                          fini_le=ISO(DEMANDE_57 - timedelta(minutes=13)))
        r = dl.orphan_launch(installation_id=2, session_key=None,
                                  started_at=ISO(DEBUT_117),
                                  candidates=[vars(loin), vars(_orpheline())],
                                  parse=_lire)
        self.assertEqual(r["id"], 57)

    def test_negatif(self):
        # Too early, too late (beyond the declaration margin), other installation, already claimed,
        # without any clue, no candidate.
        pour_tard = _orpheline(58, demande_le=ISO(FINI_57 + timedelta(minutes=6)),
                               fini_le=ISO(FINI_57 + timedelta(minutes=7)))
        pour_tot = _orpheline(59, demande_le=ISO(DEMANDE_57 - timedelta(hours=1)),
                              fini_le=ISO(DEMANDE_57 - timedelta(minutes=50)))
        reclamee = _orpheline(60, resultat={"statut": "fait", "session_id": 999,
                                            "session_key": CLE_117})
        echec_immediat = _orpheline(61, resultat={"statut": "echoue",
                                                  "detail": "claude --bg (code 1)"})
        for kw in ({"started_at": ISO(DEBUT_117), "candidates": [vars(pour_tard)]},
                   {"started_at": ISO(DEBUT_117), "candidates": [vars(pour_tot)]},
                   {"started_at": ISO(DEBUT_117),
                    "candidates": [vars(_orpheline(cible_installation=9))]},
                   {"started_at": ISO(DEBUT_117), "candidates": [vars(reclamee)]},
                   {"started_at": ISO(DEBUT_117), "candidates": [vars(echec_immediat)]},
                   {"started_at": ISO(DEBUT_117), "candidates": []}):
            self.assertIsNone(dl.orphan_launch(
                installation_id=2, session_key=CLE_117, parse=_lire, **kw), kw)


# -- service: terminate -----------------------------------------------------------------------

def _config(actif=True):
    c = cfgmod.Config()
    c.actions.actif = actif
    return c


def _session117(**kw):
    base = dict(id=117, code="fovaq", role="contrôleur incubator", agent_id=22,
                name="forge-demo-zcode", machine="sentinel", machine_id=2, proprietaire=1,
                agent_type="zcode", session_key=CLE_117, pid=None,
                cwd="/home/alice/projects/pro/acme/forge-demo",
                started_at=ISO(DEBUT_117), last_seen_at=ISO(NOW),
                last_pulse_at=ISO(NOW), waiting_until=None, en_tour=0,
                capacites={"poste": {"contrat": 1, "outil": "zcode", "presentes": {
                    "agora/session.wake.push": {"via": "socket"}}, "absentes": {}}})
    base.update(kw)
    return Session(**base)


def _inst(id_=2, outil="zcode", seen_value=NOW, modes=None, machine_id=2):
    presentes = {dl.TYPE_LAUNCH: {},
                 dl.TYPE_TERMINATE: {} if modes is None else {"modes": list(modes)}}
    return {"id": id_, "machine_id": machine_id, "machine": "sentinel", "outil": outil,
            "mesure_le": ISO(seen_value) if seen_value else None,
            "capacites": {"presentes": presentes}}


LOUIS = Actor(kind="operateur", agent_id=None, session_id=None, handle="sentinel")


class TerminerOrpheline(unittest.TestCase):
    """`cycle_session.terminer` with mocks: session 117 terminates as spawned, the action goes to the
    machine that had spawned it.
    """

    def _run(self, session, orphelins=(), insts=(), caller_actor=LOUIS, lineage=frozenset()):
        create_record = AsyncMock(return_value=901)
        detach, fin_sessions, ligne = AsyncMock(), AsyncMock(return_value=[]), AsyncMock()

        async def installation(_db, iid):
            return next((i for i in insts if i["id"] == iid), None)

        async def action(_db, aid):
            kw = create_record.call_args.kwargs
            return Action(id=aid, type=dl.TYPE_TERMINATE, etat=kw["etat"],
                          demandeur_kind="operateur", demandeur_handle="operateur",
                          profondeur=1, demande_le=ISO(NOW), fini_le=None,
                          cible_session=kw["cible_session"],
                          cible_installation=kw["cible_installation"],
                          parametres=kw["parametres"], resultat=kw["resultat"])

        from sentinel_agora.v2.services import thread_actions as fils_svc
        with patch.object(cs.clock, "now_dt", return_value=NOW), \
             patch.object(cs.clock, "now", return_value=ISO(NOW)), \
             patch.object(cs.cdb, "session", AsyncMock(return_value=session)), \
             patch.object(cs.cdb, "installations", AsyncMock(return_value=list(insts))), \
             patch.object(cs.cdb, "installation", installation), \
             patch.object(cs.adb, "session_launch", AsyncMock(return_value=None)), \
             patch.object(cs.adb, "session_launches", AsyncMock(return_value={})), \
             patch.object(cs.adb, "launches_without_session",
                          AsyncMock(return_value=list(orphelins))), \
             patch.object(cs.adb, "create_action", create_record), \
             patch.object(cs.adb, "action", action), \
             patch.object(cs.identities, "lineage", AsyncMock(return_value=set(lineage))), \
             patch.object(cs.identities, "detach", detach), \
             patch.object(cs, "line", ligne), \
             patch.object(cs, "owner_of", AsyncMock(return_value=1)), \
             patch.object(fils_svc, "end_of_sessions", fin_sessions):
            out = asyncio.run(cs.terminer(None, _config(), caller_actor, session.id))
        return out, create_record

    def _refusal(self, *a, **kw):
        with self.assertRaises(AgoraError) as cm:
            self._run(*a, **kw)
        return cm.exception

    def test_le_cas_du_ticket(self):
        # Session 117 + action 57: terminable as spawned, action to the zcode machine of sentinel, traced
        # in the originating thread of the spawn.
        out, create_record = self._run(_session117(), orphelins=[_orpheline()], insts=[_inst()])
        kw = create_record.call_args.kwargs
        self.assertEqual((out["mode"], out["via"]), (dl.PROCESSUS, "lancement"))
        self.assertEqual((kw["etat"], kw["cible_installation"], kw["fil_origine"]),
                         ("demandee", 2, 89))
        self.assertEqual(kw["parametres"], {
            "mode": "lancement", "lancement": 57, "outil": "zcode", "job": None,
            # The action returned nothing: the key declared by the session says the same conversation.
            "session_key": CLE_117})
        self.assertEqual(kw["parent_action"], 57)

    def test_negatif_aucun_lancement_reste_non(self):
        # Proof by the negative: without any candidate, the session stays `non`.
        e = self._refusal(_session117(), insts=[_inst()])
        self.assertEqual((e.status, e.body["error"], e.body["mode"]), (409, "pas_lancee", "non"))

    def test_negatif_hors_fenetre_et_deja_reclamee(self):
        tard = _orpheline(58, demande_le=ISO(FINI_57 + timedelta(minutes=6)),
                          fini_le=ISO(FINI_57 + timedelta(minutes=7)))
        reclamee = _orpheline(59, resultat={"statut": "fait", "session_id": 999})
        for orph in ([tard], [reclamee]):
            e = self._refusal(_session117(), orphelins=orph, insts=[_inst()])
            self.assertEqual(e.body["error"], "pas_lancee", orph)

    def test_par_la_cle_rendue_tardivement(self):
        # The reverse: the action returned `fait` with the key AFTER the session's declaration: attached
        # by the key, whatever the targeted installation (here 9, alive: it is the one that will receive
        # the end).
        rendue = _orpheline(60, cible_installation=9, etat="faite",
                            resultat={"statut": "fait", "session_key": CLE_117})
        out, create_record = self._run(_session117(), orphelins=[rendue], insts=[_inst(9)])
        kw = create_record.call_args.kwargs
        self.assertEqual((out["mode"], out["via"], kw["cible_installation"]),
                         (dl.PROCESSUS, "lancement", 9))

    def test_negatif_droits_inchangees(self):
        # A third-party agent stays `pas_lanceur`, even when the attachment is possible: only the usual
        # rule (the user, operator, spawner, itself) applies.
        tiers = Actor(kind="agent", agent_id=9, session_id=99, handle="x@sentinel")
        e = self._refusal(_session117(), orphelins=[_orpheline()], insts=[_inst()],
                        caller_actor=tiers, lineage={99})
        self.assertEqual((e.status, e.body["error"]), (403, "pas_lanceur"))


# -- service: the same computation for the « Sessions » view ----------------------------------


class VueFin(unittest.TestCase):
    """`contextes_fin` (read by GET /v2/ui/sessions) attaches the same way: the view and the gesture
    say the same thing.
    """

    def _ctx(self, session, orphelins=(), modes=None):
        with patch.object(cs.clock, "now_dt", return_value=NOW), \
             patch.object(cs.cdb, "installations",
                          AsyncMock(return_value=[_inst(modes=modes)])), \
             patch.object(cs.adb, "session_launches", AsyncMock(return_value={})), \
             patch.object(cs.adb, "launches_without_session",
                          AsyncMock(return_value=list(orphelins))):
            return asyncio.run(cs.contexts_end(None, _config(), [session]))[session.id]

    def test_attachee(self):
        ctx = self._ctx(_session117(), orphelins=[_orpheline()], modes=("cle",))
        self.assertEqual((ctx["fin"].mode, ctx["fin"].via), (dl.PROCESSUS, "lancement"))
        self.assertEqual(ctx["lancement"].id, 57)

    def test_negatif_non_attachee(self):
        # A machine that declares terminate without sub-capability, no candidate: the session stays
        # `non`.
        ctx = self._ctx(_session117())
        self.assertEqual((ctx["fin"].mode, ctx["fin"].code), (dl.NO, "pas_lancee"))


if __name__ == "__main__":
    unittest.main()
