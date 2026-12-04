"""Spawn a session from a thread, and terminate it. PURE tests: the guards and the decision
(`domain/lancement.py`). Neither database, nor server, nor process. The command line of the
Claude Code adapter belongs to the Go client (`connector/internal/outils/claude`).
"""

import asyncio
import unittest
from datetime import datetime, timedelta, timezone
from unittest.mock import AsyncMock, Mock, patch

from sentinel_agora.v2 import clock
from sentinel_agora.v2.domain import launch as dl
from sentinel_agora.v2.domain.thread_row import Thread
from sentinel_agora.v2.services import launch as svc
from sentinel_agora.v2.services.launch import connector_side as poste_mod
from sentinel_agora.v2.services.launch import subject_of

NOW = datetime(2026, 10, 1, 12, 0, tzinfo=timezone.utc)


def _inst(id_=1, seen_value=NOW, presentes=(dl.TYPE_LAUNCH, dl.TYPE_TERMINATE), depots=("depot",)):
    return {"id": id_, "machine": "sentinel", "outil": "claude-code", "mesure_le": seen_value,
            "capacites": {"presentes": {p: {} for p in presentes}, "depots": list(depots),
                          "permission": "bypassPermissions"}}


def _offres(*insts):
    return dl.offers(insts, NOW, 90, lambda v: v)


def _verif(**kw):
    base = dict(actif=True, offer=_offres(_inst())[0],
                machine="sentinel", outil="claude-code", depot="depot", role="relecteur",
                brief="", thread_state="ouvert", brief_max=32000)  # config
    base.update(kw)
    return dl.check_launch(**base)


class Offres(unittest.TestCase):
    def test_poste_vivant_qui_declare(self):
        o = _offres(_inst())
        self.assertEqual([(x.machine, x.outil, x.depots, x.terminer) for x in o],
                         [("sentinel", "claude-code", ("depot",), True)])

    def test_sans_service_de_poste_pas_de_bouton(self):
        # Proof by the negative: nothing declared, machine off, no repository.
        self.assertEqual(_offres({**_inst(), "capacites": None}), [])
        self.assertEqual(_offres(_inst(seen_value=NOW - timedelta(seconds=91))), [])
        self.assertEqual(_offres(_inst(seen_value=None)), [])
        self.assertEqual(_offres(_inst(depots=())), [])
        self.assertEqual(_offres(_inst(presentes=(dl.TYPE_TERMINATE,))), [])

    def test_terminer_seulement_si_declare(self):
        self.assertFalse(_offres(_inst(presentes=(dl.TYPE_LAUNCH,)))[0].terminer)


class GardeFous(unittest.TestCase):
    def test_accepte(self):
        # the rendering gains the model (None = the tool's default); and its source.
        self.assertEqual(_verif(role="  relecteur ", brief=" lire "),
                         ("depot", "relecteur", "lire", None, "outil"))

    def _code(self, **kw):
        with self.assertRaises(dl.Refusal) as cm:
            _verif(**kw)
        return cm.exception.code

    def test_interrupteur_coupe(self):
        self.assertEqual(self._code(actif=False), "actions_coupees")

    def test_profondeur(self):
        # depth no longer bounds anything: it traces the cascade.
        self.assertEqual(dl.profondeur(None), 1)
        self.assertEqual(dl.profondeur({"profondeur": 1}), 2)
        # A cascade of five spawns: the fifth spawns too, without refusal (the former `profondeur`
        # refusal is removed).
        prof = dl.profondeur(None)
        for _ in range(4):
            prof = dl.profondeur({"profondeur": prof})
        self.assertEqual(prof, 5)
        # The switch remains the first guard (it is traced as `refusee`).
        self.assertEqual(self._code(actif=False), "actions_coupees")

    def test_poste_depot_role_brief(self):
        self.assertEqual(self._code(offer=None), "pas_de_poste")
        self.assertEqual(self._code(depot="../etc"), "depot_non_permis")
        self.assertEqual(self._code(role=""), "champ_invalide")
        self.assertEqual(self._code(role="a\nb"), "champ_invalide")
        self.assertEqual(self._code(role="x" * 61), "champ_invalide")
        # the brief ceiling follows that of a message, passed by the service (test_plafond_message.py
        # covers it with the config).
        self.assertEqual(self._code(brief="x" * 32001), "champ_invalide")
        self.assertEqual(self._code(thread_state="archive"), "fil_archive")

    def test_fin(self):
        # `verifier_fin` reads a `ModeFin` (`mode_fin`, three modes: test_terminer_session.py); the
        # former refusals keep their code.
        ok = dict(actif=True, launch={"id": 3, "cible_installation": 1},
                  session_terminated=False, terminate_launch=(), dead_row=False,
                  installation_session=None, terminate_session=None, session_key=None,
                  pid=None)
        self.assertEqual(dl.check_end(dl.mode_end(**ok)).via, "lancement")
        for k, v, code in (("actif", False, "actions_coupees"), ("launch", None, "pas_lancee"),
                           ("session_terminated", True, "session_close"),
                           ("terminate_launch", None, "pas_de_poste")):
            with self.assertRaises(dl.Refusal) as cm:
                dl.check_end(dl.mode_end(**{**ok, k: v}))
            self.assertEqual(cm.exception.code, code)


class SujetDeFil(unittest.TestCase):
    """`_pour_poste` reads the subject of the originating thread on a `Fil` object, by attribute,
    not with `.get` like a dict (regression that crashed the `/v2/poste/attendre` long poll).
    """

    def test_sujet_du_fil(self):
        t = Thread(id=68, type="fil", state="ouvert", subject="Revue")
        self.assertEqual(subject_of(t), "Revue")

    def test_sans_fil(self):
        self.assertEqual(subject_of(None), "")

    def test_fil_sans_sujet(self):
        t = Thread(id=68, type="fil", state="ouvert", subject=None)
        self.assertEqual(subject_of(t), "")


class FilPourLePoste(unittest.TestCase):
    """a spawn goes to the machine with its originating thread (`fil`), where the connector returns
    a cut-off brief; None for a handoff.
    """

    @staticmethod
    def _action(thread_row, relais=None):
        a = Mock()
        a.id, a.type, a.fil_origine, a.signataire = 12, dl.TYPE_LAUNCH, thread_row, "clara@sentinel"
        a.parametres = {"role": "Lot 6", "brief": "b", **({"relais": relais} if relais else {})}
        return a

    def test_le_fil_part(self):
        with patch.object(poste_mod.tdb, "get", AsyncMock(return_value=Thread(
                id=474, type="ferme", state="ouvert", subject="Lot 6"))):
            p = asyncio.run(poste_mod._for_host(None, self._action(474)))["parametres"]
        self.assertEqual(p["fil"], 474)
        self.assertIn("consigne", p)

    def test_releve_sans_fil(self):
        with patch("sentinel_agora.v2.services.handoffs.consigne", AsyncMock(return_value="passation")):
            p = asyncio.run(poste_mod._for_host(None, self._action(None, relais=3)))["parametres"]
        self.assertIsNone(p["fil"])


class AttendreClientParti(unittest.TestCase):
    """action 13, taken by the long wait of an already dead connector, got lost towards a response
    nobody received. Tested with mocks (no database, no server, instant): `attendre()` must never
    take an action for an already disconnected caller, and must give back one taken meanwhile
    rather than lose it.
    """

    @staticmethod
    def _action(id_):
        a = Mock()
        a.id = id_
        return a

    def test_deja_deconnecte_ne_prend_rien(self):
        deja_parti = AsyncMock(return_value=True)
        with patch.object(svc.cdb, "host_seen", AsyncMock()), \
             patch.object(svc.adb, "actions_for_machine",
                          AsyncMock(return_value=[self._action(13)])), \
             patch.object(svc.adb, "take_action", AsyncMock()) as take_action:
            out = asyncio.run(svc.attendre(None, 1, 5.0, is_disconnected=deja_parti))
        self.assertEqual(out, [])
        take_action.assert_not_called()

    def test_deconnecte_entre_la_prise_et_la_reponse_est_rendue(self):
        # False during the loop (before each take), True just before returning: the connection dies
        # between the take and the sending.
        reponses = iter([False, False, True])

        async def is_disconnected():
            return next(reponses)

        with patch.object(svc.cdb, "host_seen", AsyncMock()), \
             patch.object(svc.adb, "actions_for_machine",
                          AsyncMock(return_value=[self._action(13)])), \
             patch.object(svc.adb, "take_action", AsyncMock(return_value=True)), \
             patch.object(poste_mod, "_for_host", AsyncMock(return_value={"id": 13})), \
             patch.object(svc.adb, "return_to_requested",
                          AsyncMock(return_value=True)) as return_to_requested:
            out = asyncio.run(svc.attendre(None, 1, 5.0, is_disconnected=is_disconnected))
        self.assertEqual(out, [])
        return_to_requested.assert_called_once_with(None, 13)

    def test_sans_rappel_comportement_inchange(self):
        # No regression for the caller that does not pass est_deconnecte (no real call today outside
        # the route).
        with patch.object(svc.cdb, "host_seen", AsyncMock()), \
             patch.object(svc.adb, "actions_for_machine",
                          AsyncMock(return_value=[self._action(13)])), \
             patch.object(svc.adb, "take_action", AsyncMock(return_value=True)), \
             patch.object(poste_mod, "_for_host", AsyncMock(return_value={"id": 13})):
            out = asyncio.run(svc.attendre(None, 1, 5.0))
        self.assertEqual(out, [{"id": 13}])


class Consigne(unittest.TestCase):
    # what the instruction no longer says: the sheet (« Naissance ») says where the session comes
    # from; the brief alone says what is expected of it.
    RETIREES = ("Tu as été lancée", "rôle", "GET /v2/", "commandes de ta fiche",
                "lis-le", "réponds-y")

    def test_avec_brief(self):
        c = dl.consigne(thread_ident=7, sujet="Revue", requester="Clara",
                        brief="Relis le diff.", brief_message=812)
        self.assertEqual(c, "Brief de Clara, fil 7 « Revue » (msg 812) :\n\nRelis le diff.")
        for r in self.RETIREES:
            self.assertNotIn(r, c)

    def test_avec_brief_sans_son_message(self):
        c = dl.consigne(thread_ident=7, sujet="Revue", requester="Clara", brief="Relis le diff.")
        self.assertEqual(c, "Brief de Clara, fil 7 « Revue » :\n\nRelis le diff.")

    def test_sans_brief(self):
        c = dl.consigne(thread_ident=7, sujet="Revue", requester="Clara", brief="")
        self.assertEqual(c, "Lancée par Clara depuis le fil 7 « Revue », sans brief : lis le "
                            "fil (`agora lire 7`) et fais ce qu'il demande.")
        for r in self.RETIREES:
            self.assertNotIn(r, c)

    def test_sans_fil(self):
        self.assertEqual(dl.consigne(thread_ident=None, sujet="", requester="Clara", brief="B"),
                         "Brief de Clara :\n\nB")
        self.assertTrue(dl.consigne(thread_ident=None, sujet="", requester="Clara", brief=""))

    def test_jamais_vide_ni_option(self):
        # `claude --bg` refuses an instruction that is empty or starts with a hyphen.
        for thread_row, brief in ((7, ""), (7, "-x"), (None, ""), (None, "--y")):
            c = dl.consigne(thread_ident=thread_row, sujet="", requester="-clara", brief=brief)
            self.assertTrue(c.strip())
            self.assertFalse(c.startswith("-"))

    def test_nom(self):
        self.assertEqual(dl.nom_session("Relecteur du lot C4 !", 12), "agora-12-relecteur-du-lot-c4")
        self.assertEqual(dl.nom_session("", 12), "agora-12")


class ExpirationTest(unittest.TestCase):
    """Leftovers: the decision to expire an orphan action."""

    def _exp(self, etat="en_cours", age_s=60, silence_s=10, **kw):
        return dl.expiry(etat=etat, demande_le=NOW - timedelta(seconds=age_s),
                             poste_vu_le=None if silence_s is None
                             else NOW - timedelta(seconds=silence_s),
                             now=NOW, poste_vivant_s=90, machine="sentinel", **kw)

    def test_poste_vivant_action_recente_reste_ouverte(self):
        self.assertIsNone(self._exp("en_cours"))
        self.assertIsNone(self._exp("demandee"))

    def test_poste_occupe_a_executer_n_est_pas_mort(self):
        # Silent longer than poste_vivant_s, but within the execution margin.
        self.assertIsNone(self._exp(silence_s=90 + dl.EXECUTION_S - 1, age_s=200))

    def test_poste_mort_en_cours_echoue(self):
        r = self._exp(silence_s=90 + dl.EXECUTION_S + 1, age_s=400)
        self.assertIn("ne donne plus signe de vie", r)
        self.assertIn("jamais rendue", r)
        self.assertIn("sentinel", r)

    def test_poste_mort_demandee_echoue(self):
        r = self._exp("demandee", silence_s=90 + dl.EXECUTION_S + 1, age_s=30)
        self.assertIn("personne ne l'a prise", r)

    def test_poste_jamais_vu(self):
        self.assertIn("ne donne plus signe de vie", self._exp(silence_s=None))

    def test_delai_maximal_poste_vivant(self):
        r = self._exp("en_cours", age_s=dl.DELAY_MAX_S + 1)
        self.assertIn("aucun résultat", r)
        r = self._exp("demandee", age_s=dl.DELAY_MAX_S + 1)
        self.assertIn("aucun service de poste ne l'a prise", r)
        self.assertIsNone(self._exp("en_cours", age_s=dl.DELAY_MAX_S - 1))

    def test_etats_fermes_jamais_expires(self):
        for etat in ("faite", "echouee", "refusee", "annulee"):
            self.assertIsNone(self._exp(etat, age_s=10 ** 6, silence_s=10 ** 6))


class ActionMontrable(unittest.TestCase):
    """a thread's participants card only shows "Spawn a session" actions that are ACTIONABLE: open
    (requested, in progress on the machine), or recently refused (a simple one-hour window).
    Finished or old traces fold away: the thread already tells them, each spawn and each end
    write their typed system line there. Pure, like the rest of the domain.
    """

    def _montrable(self, etat, fini_depuis_s=None):
        done_flag = None if fini_depuis_s is None else clock.format_dt(NOW - timedelta(
            seconds=fini_depuis_s))
        return dl.actionable(etat, done_flag, NOW, clock.parse)

    def test_ouvertes_toujours(self):
        for etat in ("demandee", "en_cours"):
            self.assertTrue(self._montrable(etat), etat)

    def test_refusee_recente(self):
        self.assertTrue(self._montrable("refusee", fini_depuis_s=30 * 60))
        self.assertTrue(self._montrable("refusee",
                                        fini_depuis_s=dl.WINDOW_REFUSAL_S - 1))
        self.assertFalse(self._montrable("refusee",
                                         fini_depuis_s=dl.WINDOW_REFUSAL_S + 1))
        self.assertFalse(self._montrable("refusee", fini_depuis_s=2 * 3600),
                         "refusee il y a deux heures : repliee")

    def test_fermes_jamais(self):
        for etat in ("faite", "echouee", "annulee"):
            self.assertFalse(self._montrable(etat, fini_depuis_s=60), etat)

    def test_refusee_sans_fin(self):
        # A closed action always carries `fini_le`; the guard stays silent on an incomplete row rather
        # than showing everything.
        self.assertFalse(self._montrable("refusee"))


if __name__ == "__main__":
    unittest.main()
