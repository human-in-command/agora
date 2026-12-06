"""(parts S1, S2, S3) Terminate a session in three modes (`processus`, `agora_seul`, `non`), in
batches, the « Sessions » view, and the 30-day expiry net. The user's decisions: "terminate"
kills the process everywhere, including a session spawned outside Agora; a session whose
process is dead is closed in Agora only.

Unit tests: the domain is pure; the service is tested with mocks (neither database, nor server,
nor process). Each mode has its proof by the negative.
"""

import asyncio
import unittest
from dataclasses import replace
from datetime import datetime, timedelta, timezone
from pathlib import Path
from unittest.mock import AsyncMock, patch

from sentinel_agora.v2 import clock
from sentinel_agora.v2 import config as cfgmod
from sentinel_agora.v2.actor import Actor
from sentinel_agora.v2.domain import capabilities as dc
from sentinel_agora.v2.domain import launch as dl
from sentinel_agora.v2.domain.action import Action
from sentinel_agora.v2.domain.session import Session
from sentinel_agora.v2.errors import AgoraError
from sentinel_agora.v2.services.launch import session_cycle as cs
from sentinel_agora.v2.services.launch import listing
from instance_locale import avec_agora_yaml  # noqa: E402

SVC = Path(__file__).resolve().parents[2]
NOW = datetime(2026, 10, 6, 12, 0, tzinfo=timezone.utc)
ISO = clock.format_dt


def _lire(v):
    return clock.parse(v) if v else None


def _inst(id_=1, outil="claude-code", seen_value=NOW, terminer=True, modes=None, machine_id=2):
    presentes = {dl.TYPE_LAUNCH: {}}
    if terminer:
        presentes[dl.TYPE_TERMINATE] = {} if modes is None else {"modes": list(modes)}
    return {"id": id_, "machine_id": machine_id, "machine": "sentinel", "outil": outil,
            "mesure_le": ISO(seen_value) if seen_value else None, "capacites": {"presentes": presentes}}


# -- domain ------------------------------------------------------------------------------

def _fin(**kw):
    base = dict(actif=True, session_terminated=False, dead_row=False, launch=None,
                terminate_launch=None, installation_session=1, terminate_session=None,
                session_key="cle-1", pid=4242)
    base.update(kw)
    return dl.mode_end(**base)


class ModeFin(unittest.TestCase):
    def test_lancee_par_agora(self):
        f = _fin(launch={"id": 3, "cible_installation": 7}, terminate_launch=())
        self.assertEqual((f.mode, f.via, f.installation_id), (dl.PROCESSUS, "lancement", 7))

    def test_hors_lancement_par_cle_puis_pid(self):
        f = _fin(terminate_session=("cle", "pid"))
        self.assertEqual((f.mode, f.via, f.installation_id), (dl.PROCESSUS, "cle", 1))
        f = _fin(terminate_session=("cle", "pid"), session_key=None)
        self.assertEqual((f.mode, f.via), (dl.PROCESSUS, "pid"))

    def test_negatif_hors_lancement_sans_sous_capacite(self):
        # The machine declares terminate, but not the key/pid modes: `non`.
        f = _fin(terminate_session=())
        self.assertEqual((f.mode, f.code), (dl.NO, "pas_lancee"))
        self.assertIn("sub-capability", f.raison)

    def test_negatif_mode_declare_sans_donnee(self):
        self.assertEqual(_fin(terminate_session=("cle",), session_key=None).mode, dl.NO)
        self.assertEqual(_fin(terminate_session=("pid",), pid=None).mode, dl.NO)
        # A mode unknown to the server is worth nothing.
        self.assertEqual(_fin(terminate_session=("fenetre",)).mode, dl.NO)

    def test_negatif_aucun_poste(self):
        self.assertEqual(_fin().code, "pas_lancee")
        f = _fin(launch={"id": 3, "cible_installation": 7}, terminate_launch=None)
        self.assertEqual((f.mode, f.code), (dl.NO, "pas_de_poste"))

    def test_lancee_mais_poste_muet_retombe_sur_la_cle(self):
        f = _fin(launch={"id": 3, "cible_installation": 7}, terminate_launch=None,
                 terminate_session=("cle",))
        self.assertEqual((f.mode, f.via), (dl.PROCESSUS, "cle"))

    def test_morte_agora_seul_meme_interrupteur_coupe(self):
        for kw in ({}, {"actif": False},
                   {"launch": {"id": 3, "cible_installation": 7}, "terminate_launch": ()}):
            f = _fin(dead_row=True, **kw)
            self.assertEqual(f.mode, dl.AGORA_ONLY, kw)

    def test_terminee_et_interrupteur(self):
        self.assertEqual(_fin(session_terminated=True, dead_row=True).code, "session_close")
        self.assertEqual(_fin(actif=False, terminate_session=("cle",)).code, "actions_coupees")

    def test_verifier_fin(self):
        with self.assertRaises(dl.Refusal) as cm:
            dl.check_end(_fin())
        self.assertEqual((cm.exception.code, cm.exception.statut), ("pas_lancee", 409))
        self.assertEqual(dl.check_end(_fin(dead_row=True)).mode, dl.AGORA_ONLY)

    def test_vue(self):
        self.assertEqual(_fin(terminate_session=("pid",)).vue(), {"mode": "processus", "via": "pid"})
        self.assertEqual(set(_fin().vue()), {"mode", "code", "raison"})
        self.assertEqual(set(_fin(dead_row=True).vue()), {"mode", "raison"})


class ProcessusMort(unittest.TestCase):
    def test_regle(self):
        # 61, 62, 64: unreachable, wake-up declared absent (« processus introuvable »).
        self.assertTrue(dl.processus_mort("injoignable", False))
        self.assertTrue(dl.processus_mort("inactive", None))      # nothing declared
        # 114: wake-up declared (claude --resume): never dead.
        self.assertFalse(dl.processus_mort("injoignable", True))
        for etat in ("a_l_ecoute", "occupee", "terminee"):
            self.assertFalse(dl.processus_mort(etat, False), etat)


class Terminaison(unittest.TestCase):
    def test_vivant_et_modes(self):
        self.assertEqual(dl.termination(_inst(), NOW, 90, _lire), ())
        self.assertEqual(dl.termination(_inst(modes=("cle", "pid")), NOW, 90, _lire),
                         ("cle", "pid"))

    def test_negatif(self):
        self.assertIsNone(dl.termination(None, NOW, 90, _lire))
        self.assertIsNone(dl.termination(_inst(terminer=False), NOW, 90, _lire))
        self.assertIsNone(dl.termination(_inst(seen_value=NOW - timedelta(seconds=91)), NOW, 90, _lire))
        self.assertIsNone(dl.termination(_inst(seen_value=None), NOW, 90, _lire))

    def test_outil_de_session(self):
        self.assertEqual(dl.tool_of_session({"poste": {"outil": "zcode"}}, "x"), "zcode")
        self.assertEqual(dl.tool_of_session(None, "claude-code"), "claude-code")
        self.assertEqual(dl.tool_of_session({"poste": {"outil": ""}}, "zcode"), "zcode")


class SousCapacites(unittest.TestCase):
    """The `modes` field of a present capability: kept when the declaration is read, returned, read
    back; refused if malformed.
    """

    def setUp(self):
        from sentinel_agora.v2.services import capabilities as capsvc
        self.voc = capsvc.read_file()

    def _lire_decl(self, entree):
        return dc.read_declaration(self.voc, {"contrat": 1, "presentes": {
            dl.TYPE_TERMINATE: entree}}, ("installation",))

    def test_garde_et_relu(self):
        d = self._lire_decl({"via": "claude stop", "modes": ["cle", "pid", "cle"]})
        cap = d.presentes[dl.TYPE_TERMINATE]
        self.assertEqual(cap.modes, ("cle", "pid"))
        j = d.to_json()
        self.assertEqual(j["presentes"][dl.TYPE_TERMINATE]["modes"], ["cle", "pid"])
        self.assertEqual(dc.Declaration.from_json(j).presentes[dl.TYPE_TERMINATE].modes,
                         ("cle", "pid"))
        # Without modes: the former shape, unchanged.
        self.assertNotIn("modes", self._lire_decl({"via": "x"}).presentes[dl.TYPE_TERMINATE].vue())

    def test_negatif_mal_forme(self):
        for mauvais in ("cle", ["Cle"], ["a" * 21], [1], ["m%d" % i for i in range(9)]):
            with self.assertRaises(dc.InvalidDeclaration, msg=repr(mauvais)) as cm:
                self._lire_decl({"modes": mauvais})
            self.assertEqual(cm.exception.code, "champ_invalide")


# -- service: terminate -------------------------------------------------------------------

def _config(actif=True):
    c = cfgmod.Config()
    c.actions.actif = actif
    return c


def _session(id_=50, **kw):
    base = dict(id=id_, code="bobaj", role="audit", agent_id=3, name="nexus-claude",
                machine="sentinel", machine_id=2, agent_type="claude-code", proprietaire=1,
                session_key="uuid-50", pid=4242, cwd="/home/alice/nexus",
                started_at=ISO(NOW - timedelta(days=1)), last_seen_at=ISO(NOW),
                last_pulse_at=ISO(NOW), waiting_until=None, en_tour=0,
                capacites={"poste": {"contrat": 1, "outil": "claude-code", "presentes": {
                    "agora/session.wake.push": {"via": "socket"}}, "absentes": {}}})
    base.update(kw)
    return Session(**base)


MORTE = {"poste": {"contrat": 1, "outil": "claude-code", "presentes": {}, "absentes": {
    "agora/session.wake.push": "session absente du registre local (processus introuvable)"}}}


def _action(id_, **kw):
    base = dict(id=id_, type=dl.TYPE_TERMINATE, etat="demandee", demandeur_kind="operateur",
                demandeur_handle="operateur", profondeur=1, demande_le=ISO(NOW), fini_le=None)
    base.update(kw)
    return Action(**base)


LANCEMENT = _action(3, type=dl.TYPE_LAUNCH, etat="faite", cible_installation=1,
                    demandeur_session=40, fil_origine=88,
                    resultat={"session_id": 50, "job": "j-1", "session_key": "uuid-50"})
LOUIS = Actor(kind="operateur", agent_id=None, session_id=None, handle="sentinel")


class Terminer(unittest.TestCase):
    """`cycle_session.terminer` with mocks: which action goes out (or not)."""

    def _run(self, session, *, launch=None, insts=(), caller_actor=LOUIS, config=None,
             lineage=frozenset(), orphelins=()):
        create_record = AsyncMock(return_value=901)
        detach, fin_sessions, ligne = AsyncMock(), AsyncMock(return_value=[]), AsyncMock()
        insts = list(insts)

        async def installation(_db, iid):
            return next((i for i in insts if i["id"] == iid), None)

        async def action(_db, aid):
            kw = create_record.call_args.kwargs
            return _action(aid, etat=kw["etat"], cible_session=kw["cible_session"],
                           cible_installation=kw["cible_installation"],
                           parametres=kw["parametres"], resultat=kw["resultat"])

        from sentinel_agora.v2.services import thread_actions as fils_svc
        with patch.object(cs.clock, "now_dt", return_value=NOW), \
             patch.object(cs.clock, "now", return_value=ISO(NOW)), \
             patch.object(cs.cdb, "session", AsyncMock(return_value=session)), \
             patch.object(cs.cdb, "installations", AsyncMock(return_value=insts)), \
             patch.object(cs.cdb, "installation", installation), \
             patch.object(cs.adb, "session_launch", AsyncMock(return_value=launch)), \
             patch.object(cs.adb, "session_launches", AsyncMock(
                 return_value={session.id: launch} if (session and launch) else {})), \
             patch.object(cs.adb, "launches_without_session",
                          AsyncMock(return_value=list(orphelins))), \
             patch.object(cs.adb, "create_action", create_record), \
             patch.object(cs.adb, "action", action), \
             patch.object(cs.identities, "lineage", AsyncMock(return_value=set(lineage))), \
             patch.object(cs.identities, "detach", detach), \
             patch.object(cs, "line", ligne), \
             patch.object(cs, "owner_of", AsyncMock(return_value=1)), \
             patch.object(fils_svc, "end_of_sessions", fin_sessions):
            out = asyncio.run(cs.terminer(None, config or _config(), caller_actor, 50))
        return out, create_record, detach, fin_sessions

    def _refusal(self, *a, **kw):
        with self.assertRaises(AgoraError) as cm:
            self._run(*a, **kw)
        return cm.exception

    def test_lancee_par_agora(self):
        out, create_record, detach, _ = self._run(_session(), launch=LANCEMENT, insts=[_inst()])
        kw = create_record.call_args.kwargs
        self.assertEqual((out["mode"], out["via"], kw["etat"]), ("processus", "lancement", "demandee"))
        self.assertEqual(kw["parametres"]["mode"], "lancement")
        self.assertEqual((kw["parametres"]["job"], kw["cible_installation"], kw["fil_origine"]),
                         ("j-1", 1, 88))
        detach.assert_not_called()

    def test_hors_lancement_par_cle(self):
        # installation_id NULL in the database: found again by machine x tool.
        insts = [_inst(1, modes=("cle", "pid")), _inst(2, outil="zcode", modes=("cle",))]
        out, create_record, detach, _ = self._run(_session(), insts=insts)
        kw = create_record.call_args.kwargs
        self.assertEqual((out["mode"], out["via"]), ("processus", "cle"))
        self.assertEqual(kw["cible_installation"], 1)
        self.assertEqual(kw["parametres"], {
            "mode": "hors_lancement", "par": "cle", "outil": "claude-code", "session_id": 50,
            "code": "bobaj", "session_key": "uuid-50", "pid": 4242,
            "cwd": "/home/alice/nexus"})
        self.assertIsNone(kw["parent_action"])
        detach.assert_not_called()

    def test_negatif_hors_lancement_poste_sans_sous_capacite(self):
        # Today's connector: terminate declared, without `modes`.
        e = self._refusal(_session(), insts=[_inst()])
        self.assertEqual((e.status, e.body["error"], e.body["mode"]), (409, "pas_lancee", "non"))

    def test_negatif_poste_muet(self):
        e = self._refusal(_session(), insts=[_inst(modes=("cle",), seen_value=NOW - timedelta(hours=1))])
        self.assertEqual(e.body["error"], "pas_lancee")
        e = self._refusal(_session(), launch=LANCEMENT,
                        insts=[_inst(seen_value=NOW - timedelta(hours=1))])
        self.assertEqual(e.body["error"], "pas_de_poste")

    def test_agora_seul_processus_mort(self):
        dead_row = _session(last_pulse_at=ISO(NOW - timedelta(days=2)), capacites=MORTE)
        # Even spawned by Agora with a living machine: no action goes to the machine.
        out, create_record, detach, fin_sessions = self._run(dead_row, launch=LANCEMENT,
                                                     insts=[_inst(modes=("cle",))])
        kw = create_record.call_args.kwargs
        self.assertEqual(out["mode"], "agora_seul")
        self.assertEqual((kw["etat"], kw["cible_installation"]), ("faite", None))
        self.assertEqual(kw["parametres"]["mode"], "agora_seul")
        detach.assert_awaited_once()
        fin_sessions.assert_awaited_once_with(None, [50])

    def test_negatif_vivante_n_est_pas_agora_seul(self):
        # 114: unreachable but wake-up declared (claude --resume) -> not dead.
        s = _session(last_pulse_at=ISO(NOW - timedelta(days=2)))
        e = self._refusal(s, insts=[_inst()])
        self.assertEqual(e.body["error"], "pas_lancee")

    def test_negatif_droit_agent_tiers(self):
        tiers = Actor(kind="agent", agent_id=9, session_id=99, handle="x@sentinel")
        for launch_row in (None, LANCEMENT):
            e = self._refusal(_session(), launch=launch_row, insts=[_inst(modes=("cle",))],
                            caller_actor=tiers, lineage={99})
            self.assertEqual((e.status, e.body["error"]), (403, "pas_lanceur"))
        # And no more on a dead session (no closing in the database).
        dead_row = _session(last_pulse_at=ISO(NOW - timedelta(days=2)), capacites=MORTE)
        e = self._refusal(dead_row, caller_actor=tiers, lineage={99})
        self.assertEqual(e.status, 403)

    def test_soi_meme_hors_lancement(self):
        soi = Actor(kind="agent", agent_id=3, session_id=50, handle="nexus-claude@sentinel")
        out, *_ = self._run(_session(), insts=[_inst(modes=("pid",))], caller_actor=soi, lineage={50})
        self.assertEqual((out["mode"], out["via"]), ("processus", "pid"))

    def test_negatif_session_close(self):
        e = self._refusal(_session(ended_at=ISO(NOW), end_reason="detachee"))
        self.assertEqual(e.body["error"], "session_close")


class TerminerLot(unittest.TestCase):
    def test_un_refus_n_arrete_pas_le_lot(self):
        async def faux(db, config, caller_actor, sid, thread_id=None, *, user_id=None, commentaire=None):
            if sid == 2:
                raise AgoraError(409, "pas_lancee", why="Fin refusée : x.", what_to_do="y")
            return {"id": 100 + sid, "mode": "agora_seul" if sid == 3 else "processus",
                    "via": None if sid == 3 else "cle"}

        with patch.object(cs, "terminer", faux):
            out = asyncio.run(cs.terminate_batch(None, None, LOUIS, [1, 2, 3, 1]))
        self.assertEqual((out["faites"], out["refusees"]), (2, 1))
        self.assertEqual([r["session_id"] for r in out["resultats"]], [1, 2, 3])
        self.assertEqual(out["resultats"][1], {"session_id": 2, "ok": False, "statut": 409,
                                               "code": "pas_lancee", "raison": "Fin refusée : x."})
        self.assertEqual(out["resultats"][2]["mode"], "agora_seul")


# -- service: the « Sessions » view ---------------------------------------------------------

class VueSessions(unittest.TestCase):
    def test_derniere_activite(self):
        m, t = ISO(NOW - timedelta(hours=2)), ISO(NOW - timedelta(hours=1))
        self.assertEqual(listing.derniere_activite(m, t, "d"), {"le": t, "source": "tour"})
        self.assertEqual(listing.derniere_activite(t, m, "d"), {"le": t, "source": "message"})
        self.assertEqual(listing.derniere_activite(None, None, "d"), {"le": "d", "source": "debut"})

    def test_vue(self):
        ouverte = _session(50)
        without_thread = _session(51, code="dines", role=None, mesure_du=ISO(NOW - timedelta(hours=3)))
        dead_row = _session(52, code="ralab", last_pulse_at=ISO(NOW - timedelta(days=2)),
                         capacites=MORTE)
        finie = _session(53, code="zebog", ended_at=ISO(NOW - timedelta(days=1)),
                         end_reason="detachee")
        thread_actions = [{"session_id": 50, "thread_id": 88, "subject": "Sessions", "state": "ouvert",
                 "participe": 1},
                {"session_id": 51, "thread_id": 70, "subject": "Vieux", "state": "ferme",
                 "participe": 1},
                {"session_id": 51, "thread_id": 81, "subject": "Lu", "state": "ouvert",
                 "participe": 0}]
        with patch.object(listing.clock, "now_dt", return_value=NOW), \
             patch.object(cs.clock, "now_dt", return_value=NOW), \
             patch.object(listing.cdb, "recent_sessions",
                          AsyncMock(return_value=[ouverte, without_thread, dead_row, finie])) as rec, \
             patch.object(listing.cdb, "session_threads", AsyncMock(return_value=thread_actions)), \
             patch.object(listing.pdb, "visible_threads",
                          AsyncMock(return_value=[88, 70, 81])), \
             patch.object(listing.cdb, "latest_messages",
                          AsyncMock(return_value={50: ISO(NOW - timedelta(minutes=5))})), \
             patch.object(cs.cdb, "installations",
                          AsyncMock(return_value=[_inst(modes=("cle",))])), \
             patch.object(cs.adb, "session_launches",
                          AsyncMock(return_value={50: LANCEMENT})), \
             patch.object(cs.adb, "launches_without_session", AsyncMock(return_value=[])), \
             patch.object(listing.adb, "open_actions", AsyncMock(return_value=[])), \
             patch.object(listing.adb, "open_with_machine", AsyncMock(return_value=[])), \
             patch("sentinel_agora.v2.db.handoffs.of_sessions",
                   AsyncMock(return_value=({}, {}))), \
             patch("sentinel_agora.v2.db.auto_successor.excluded_rows",
                   AsyncMock(return_value={51})), \
             patch("sentinel_agora.v2.db.auto_successor.setting",
                   AsyncMock(return_value={"actif": True, "seuil": 300000})), \
             patch("sentinel_agora.v2.db.auto_successor.of_day", AsyncMock(return_value=2)):
            out = asyncio.run(listing.vue(None, _config(), user_id=1))
        # the per-session exception, the setting and the day's counter.
        self.assertEqual(out["releve_auto"]["aujourdhui"], 2)
        self.assertTrue(out["releve_auto"]["actif"])
        self.assertEqual({v["id"]: v["releve_auto_exclue"] for v in out["sessions"]}[51], True)
        self.assertEqual({v["id"]: v["releve_auto_exclue"] for v in out["sessions"]}[50], False)
        self.assertEqual(rec.call_args.args[1], ISO(NOW - timedelta(days=7)))
        by = {v["id"]: v for v in out["sessions"]}
        self.assertEqual((out["ouvertes"], out["terminees"]), (3, 1))
        self.assertEqual([v["id"] for v in out["sessions"]][-1], 53)   # ended at the end
        v = by[50]
        self.assertEqual(v["origine"], {"agora": True, "action_id": 3,
                                        "demandeur": "operateur", "fil": 88})
        self.assertEqual(v["fin"], {"mode": "processus", "via": "lancement"})
        self.assertFalse(v["sans_fil_ouvert"])
        self.assertEqual(v["derniere_activite"]["source"], "message")
        self.assertEqual(v["etat"], "a_l_ecoute")
        self.assertIsNone(v["reprise"])
        v = by[51]
        self.assertTrue(v["sans_fil_ouvert"])          # wrote there, is no longer there
        self.assertEqual(v["fils"]["fermes"][0]["etat"], "ferme")
        self.assertEqual(v["fin"], {"mode": "processus", "via": "cle"})
        self.assertEqual(v["derniere_activite"]["source"], "tour")
        self.assertEqual(v["origine"], {"agora": False})
        self.assertEqual(by[52]["fin"]["mode"], "agora_seul")
        self.assertEqual(by[52]["etat"], "injoignable")
        self.assertEqual(by[53]["fin"]["code"], "session_close")
        self.assertEqual(by[53]["reprise"], {"cle": "uuid-50", "outil": "claude-code"})


# -- S3: the expiry net --------------------------------------------------------------------

class FiletExpiration(unittest.TestCase):
    @avec_agora_yaml
    def test_trente_jours(self):
        c = cfgmod.load_config(str(SVC / "agora.yaml"))
        self.assertEqual(c.sessions.expire_after_h, 720)
        self.assertEqual(c.sessions.by_type["zcode"]["expire_after_h"], 720)
        self.assertEqual(c.sessions.inactive_after_min("zcode"), 60)   # unchanged
        self.assertEqual(cfgmod.SessionsConfig().expire_after_h, 720)


if __name__ == "__main__":
    unittest.main()
