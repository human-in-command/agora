"""Terminate a spawn whose session never declared itself, by its action number
(`agora terminer --action N`).

The domain is pure (`dl.verifier_fin_lancement`); the service is tested with mocks (neither
database, nor server, nor process). Each refusal has its proof by the negative: no
`agora/session.terminate` action goes out.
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
from sentinel_agora.v2.errors import AgoraError
from sentinel_agora.v2.services.launch import session_cycle as cs

NOW = datetime(2026, 10, 9, 12, 0, tzinfo=timezone.utc)
ISO = clock.format_dt


def _action(id_, **kw):
    base = dict(id=id_, type=dl.TYPE_LAUNCH, etat="faite", demandeur_kind="agent",
                demandeur_handle="incubator-claude@sentinel", demandeur_agent=7,
                demandeur_session=40, profondeur=0, demande_le=ISO(NOW), fini_le=ISO(NOW),
                cible_installation=1, fil_origine=125,
                resultat={"statut": "fait", "job": "abcdef12", "session_key": "uuid-1"})
    base.update(kw)
    return Action(**base)


def _inst(vu=NOW, terminer=True, machine_id=2):
    presentes = {dl.TYPE_LAUNCH: {}}
    if terminer:
        presentes[dl.TYPE_TERMINATE] = {}
    return {"id": 1, "machine_id": machine_id, "machine": "sentinel", "outil": "claude-code",
            "mesure_le": ISO(vu), "capacites": {"presentes": presentes}}


def _config(actif=True):
    c = cfgmod.Config()
    c.actions.actif = actif
    return c


def _verifier(**kw):
    base = dict(actif=True, launch=_action(135), terminate_launch=(), ends=[])
    base.update(kw)
    return dl.check_launch_end(**base)


def _vars(a):
    return vars(a) if a is not None else None


class Domaine(unittest.TestCase):
    def test_rend_le_job(self):
        self.assertEqual(_verifier(launch=_vars(_action(135))), "abcdef12")

    def _refusal(self, **kw):
        if "launch" in kw:
            kw["launch"] = _vars(kw["launch"])
        else:
            kw["launch"] = _vars(_action(135))
        with self.assertRaises(dl.Refusal) as cm:
            _verifier(**kw)
        return cm.exception

    def test_negatif_pas_un_lancement(self):
        for lanc in (None, _action(135, type=dl.TYPE_TERMINATE), _action(135, type=dl.TYPE_BROWSE)):
            r = self._refusal(launch=lanc)
            self.assertEqual((r.statut, r.code), (404, "lancement_inconnu"), lanc)

    def test_negatif_lancement_pas_fait(self):
        for etat in ("demandee", "en_cours", "echouee", "refusee", "annulee"):
            r = self._refusal(launch=_action(135, etat=etat))
            self.assertEqual((r.statut, r.code), (409, "lancement_non_fait"), etat)

    def test_negatif_job_inconnu(self):
        for res in (None, {}, {"job": None}, {"job": ""}, {"job": 12}):
            r = self._refusal(launch=_action(135, resultat=res))
            self.assertEqual((r.statut, r.code), (409, "lancement_sans_job"), res)

    def test_negatif_deja_arrete(self):
        # an end requested, in progress or done: the job is (or will be) stopped
        for etat in ("demandee", "en_cours", "faite"):
            r = self._refusal(ends=[{"etat": etat}])
            self.assertEqual((r.statut, r.code), (409, "deja_arretee"), etat)
        # a failed end does not prevent trying again
        self.assertEqual(_verifier(launch=_vars(_action(135)),
                                   ends=[{"etat": "echouee"}, {"etat": "refusee"}]), "abcdef12")

    def test_negatif_interrupteur_et_poste(self):
        self.assertEqual(self._refusal(actif=False).code, "actions_coupees")
        self.assertEqual(self._refusal(terminate_launch=None).code, "pas_de_poste")


LANCEUR = Actor(kind="agent", agent_id=7, session_id=40, handle="incubator-claude@sentinel")
LOUIS = Actor(kind="operateur", agent_id=None, session_id=None, handle="sentinel")


class Service(unittest.TestCase):
    """`cycle_session.terminer_lancement` with mocks."""

    def _run(self, launch, *, caller_actor=LANCEUR, lineage_chain=frozenset({40}), inst=None,
             config=None, proprietaire=1, machine_proprietaire=1, ends=(), creer=None):
        inst = inst if inst is not None else _inst()
        creer = creer if creer is not None else AsyncMock(return_value=901)
        ligne = AsyncMock()

        async def action(_db, aid):
            if creer.call_args is None:
                return launch
            kw = creer.call_args.kwargs
            return _action(aid, type=dl.TYPE_TERMINATE, etat=kw["etat"],
                           parametres=kw["parametres"], resultat=None)

        with patch.object(cs.clock, "now_dt", return_value=NOW), \
             patch.object(cs.clock, "now", return_value=ISO(NOW)), \
             patch.object(cs.cdb, "installation", AsyncMock(return_value=inst)), \
             patch.object(cs.cdb, "machines", AsyncMock(return_value=[
                 {"id": inst["machine_id"], "name": "sentinel", "proprietaire": machine_proprietaire}])), \
             patch.object(cs.adb, "action", action), \
             patch.object(cs.adb, "launch_ends", AsyncMock(return_value=list(ends))), \
             patch.object(cs.adb, "create_action", creer), \
             patch.object(cs.identities, "lineage", AsyncMock(return_value=set(lineage_chain))), \
             patch.object(cs, "line", ligne), \
             patch.object(cs, "owner_of", AsyncMock(return_value=proprietaire)):
            out = asyncio.run(cs.terminate_launch(None, config or _config(), caller_actor, 135))
        return out, creer, ligne

    def _refusal(self, *a, **kw):
        with self.assertRaises(AgoraError) as cm:
            self._run(*a, **kw)
        return cm.exception

    def test_le_lanceur_arrete_son_lancement(self):
        out, creer, ligne = self._run(_action(135))
        kw = creer.call_args.kwargs
        self.assertEqual(kw["etat"], "demandee")
        self.assertEqual((kw["cible_session"], kw["cible_installation"], kw["parent_action"],
                          kw["fil_origine"]), (None, 1, 135, 125))
        self.assertEqual(kw["parametres"], {"mode": "lancement", "lancement": 135,
                                            "outil": "claude-code", "job": "abcdef12",
                                            "session_key": "uuid-1", "sans_session": True})
        self.assertEqual(out["mode"], "processus")
        self.assertEqual(out["via"], "lancement")
        ligne.assert_awaited_once()
        self.assertEqual(ligne.call_args.args[2], "fin_demandee")

    def test_session_declaree_resolue_et_terminee(self):
        # the session declared itself -> same effect as `agora terminer <session>`, through the
        # session's end; nothing goes through the spawn path
        lanc = _action(135, resultat={"job": "abcdef12", "session_id": 50})
        fin = AsyncMock(return_value={"id": 901, "mode": "processus", "via": "lancement"})
        with patch.object(cs, "terminer", fin):
            out, creer, _ = self._run(lanc)
        fin.assert_awaited_once()
        self.assertEqual(fin.call_args.args[3], 50)
        self.assertEqual((out["session_id"], out["lancement"], out["id"]), (50, 135, 901))
        creer.assert_not_called()

    def test_session_declaree_refus_de_la_session_rendu_tel_quel(self):
        # session already ended (or any refusal of `terminer`): its refusal, no action
        lanc = _action(135, resultat={"job": "abcdef12", "session_id": 50})
        refus = AgoraError(409, "session_close", why="x", what_to_do="y")
        with patch.object(cs, "terminer", AsyncMock(side_effect=refus)):
            e = self._refusal(lanc)
        self.assertEqual((e.status, e.body["error"]), (409, "session_close"))

    def test_session_declaree_droits_verifies_avant(self):
        # a third party learns nothing: 403 before any resolution of the session
        lanc = _action(135, resultat={"job": "abcdef12", "session_id": 50})
        tiers = Actor(kind="agent", agent_id=9, session_id=99, handle="x@sentinel")
        fin = AsyncMock()
        with patch.object(cs, "terminer", fin):
            e = self._refusal(lanc, caller_actor=tiers, lineage_chain={99})
        self.assertEqual((e.status, e.body["error"]), (403, "pas_lanceur"))
        fin.assert_not_called()

    def test_l_humain_aussi(self):
        out, creer, _ = self._run(_action(135), caller_actor=LOUIS, lineage_chain=frozenset())
        self.assertEqual(creer.call_args.kwargs["etat"], "demandee")

    def test_negatif_un_autre_agent(self):
        tiers = Actor(kind="agent", agent_id=9, session_id=99, handle="x@sentinel")
        e = self._refusal(_action(135), caller_actor=tiers, lineage_chain={99})
        self.assertEqual((e.status, e.body["error"]), (403, "pas_lanceur"))

    def test_negatif_lancement_d_un_autre_utilisateur(self):
        # same 404 as an action that does not exist: nothing can be enumerated
        e = self._refusal(_action(135), caller_actor=LOUIS, lineage_chain=frozenset(), proprietaire=2)
        self.assertEqual((e.status, e.body["error"]), (404, "lancement_inconnu"))

    def test_negatif_pas_un_lancement(self):
        e = self._refusal(_action(135, type=dl.TYPE_TERMINATE))
        self.assertEqual((e.status, e.body["error"]), (404, "lancement_inconnu"))

    def test_negatif_refus_du_domaine_sans_action(self):
        cas = [(_action(135, etat="echouee"), {}, "lancement_non_fait"),
               (_action(135, resultat={}), {}, "lancement_sans_job"),
               (_action(135), {"ends": [_action(140, type=dl.TYPE_TERMINATE, etat="faite")]},
                "deja_arretee"),
               (_action(135), {"config": _config(actif=False)}, "actions_coupees"),
               (_action(135), {"inst": _inst(vu=NOW - timedelta(hours=1))}, "pas_de_poste"),
               (_action(135), {"inst": _inst(terminer=False)}, "pas_de_poste")]
        for lanc, kw, code in cas:
            with self.subTest(code=code):
                creer = AsyncMock(return_value=901)
                e = self._refusal(lanc, creer=creer, **kw)
                self.assertEqual((e.status, e.body["error"]), (409, code))
                creer.assert_not_called()


if __name__ == "__main__":
    unittest.main()
