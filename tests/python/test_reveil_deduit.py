"""The deduced wake-up. A session's wake-up mode no longer comes from the agent type
(`agent_types`) but from what delivers to it (the user's words: "the wake-up comes from the
delivered client, the adapter's livrer(), not from the configuration"): the declaration of its
machine's connector, otherwise a deliverer beating for it, otherwise the mode set at its
declaration. The configuration only serves to disable a type.

PURE tests: neither database, nor server, nor network (only the vocabulary and the
repository's agora.yaml are read).
"""

import asyncio
import dataclasses
import sys
import tempfile
import unittest
from datetime import datetime, timedelta, timezone
from pathlib import Path
from types import SimpleNamespace

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2 import clock, context  # noqa: E402
from sentinel_agora.v2 import config as cfgmod  # noqa: E402
from sentinel_agora.v2.domain import capabilities as dc  # noqa: E402
from sentinel_agora.v2.domain import pulse  # noqa: E402
from sentinel_agora.v2.domain.session import Session  # noqa: E402
from sentinel_agora.v2.errors import AgoraError  # noqa: E402
from sentinel_agora.v2.routes import messages as _mroutes  # noqa: F401,E402
from sentinel_agora.v2.routes import sessions as rsessions  # noqa: E402
from sentinel_agora.v2.presentation import welcome_sheet  # noqa: E402
from sentinel_agora.v2.services import capabilities as svc  # noqa: E402
from sentinel_agora.v2.services import sessions as ssessions  # noqa: E402
from test_welcome import fiche_data  # noqa: E402
from instance_locale import avec_agora_yaml  # noqa: E402

NOW = datetime(2026, 10, 2, 8, 0, tzinfo=timezone.utc)
SVC = Path(__file__).resolve().parents[2]
OUI_RELAIS = {"via": "socket de messagerie de la session (CLAUDE_CODE_MESSAGING_SOCKET)",
              "fiabilite": "observe",
              "precision": "par son relais (PID 4242), mode attesté bypass"}


def _iso(dt: datetime) -> str:
    return clock.format_dt(dt)


def _row(wake="poussee", pulse_s=None, ended=False, livreur="relais", **kw) -> dict:
    """A session row as `db/identities` returns it (columns extracted in SQL: `reveil_contrat`,
    `reveil_oui`, `reveil_non`).
    """
    r = {"wake_mode": wake, "ended_at": _iso(NOW) if ended else None, "livreur": livreur,
         "waiting_until": None, "last_seen_at": _iso(NOW - timedelta(minutes=1)),
         "last_pulse_at": _iso(NOW - timedelta(seconds=pulse_s)) if pulse_s is not None else None,
         "reveil_contrat": None, "reveil_oui": None, "reveil_non": None}
    r.update(kw)
    return r


class ModePoseALaDeclaration(unittest.TestCase):
    """The mode kept in the database at declaration no longer comes from the type: the hook reads
    there whether it entrusts the session to a deliverer (it only does so on `poussee`).
    """

    def test_un_client_qui_amene_un_livreur_est_pousse(self):
        for adaptateur in ("claude-code", "zcode-boite", "zcode", "recette", " Claude-Code "):
            self.assertEqual(pulse.mode_a_la_declaration("machine", adaptateur), "poussee",
                             adaptateur)

    def test_un_client_qui_lit_lui_meme_sonde(self):
        for adaptateur in ("sondage", "api", " SONDAGE "):
            self.assertEqual(pulse.mode_a_la_declaration("machine", adaptateur), "sondage",
                             adaptateur)

    def test_une_application_sonde_quel_que_soit_son_adaptateur(self):
        # Nexus (machine `kind=application`) declares the `application` adapter.
        for adaptateur in ("application", "claude-code", "api"):
            self.assertEqual(pulse.mode_a_la_declaration("application", adaptateur), "sondage")

    def test_le_type_d_agent_n_y_est_pour_rien(self):
        """Proof by the negative: nothing in the signature reads an agent type or the configuration:
        zcode and claude-code, same client, same mode.
        """
        self.assertEqual(pulse.mode_a_la_declaration("machine", "zcode-boite"),
                         pulse.mode_a_la_declaration("machine", "claude-code"))


class DeclarationDuConnecteur(unittest.TestCase):
    def test_colonnes_sql_oui(self):
        import json
        r = pulse.wakeup_declaration(_row(reveil_contrat=dc.CONTRACT_KEY,
                                          reveil_oui=json.dumps(OUI_RELAIS)))
        self.assertEqual((r.mode, r.source, r.oui), ("poussee", "connecteur", True))
        self.assertEqual(r.precision, OUI_RELAIS["precision"])
        self.assertEqual(r.fiabilite, "observe")

    def test_colonnes_sql_non(self):
        r = pulse.wakeup_declaration(_row(reveil_contrat=1, reveil_non="processus introuvable"))
        self.assertEqual((r.mode, r.oui, r.raison), ("sondage", False, "processus introuvable"))

    def test_declaration_entiere_dict_ou_texte(self):
        import json
        cap = {"poste": {"contrat": 1, "presentes": {dc.WAKEUP: OUI_RELAIS},
                         "absentes": {"agora/session.context.read": "x"}}}
        for forme in (cap, json.dumps(cap)):
            r = pulse.wakeup_declaration({"capacites": forme})
            self.assertTrue(r.oui, forme)
            self.assertEqual(r.via, OUI_RELAIS["via"])

    def test_rien_de_valable(self):
        """No declaration, another contract, nothing on wake-up, damaged JSON, an unknown reliability
        reduced to "observed".
        """
        cas = [_row(), _row(reveil_contrat=0, reveil_oui='{"via": "x"}'),
               _row(reveil_contrat=True, reveil_oui='{"via": "x"}'),
               _row(reveil_contrat=1), _row(reveil_contrat=1, reveil_oui="{abime"),
               {"capacites": None}, {"capacites": {"autre": 1}},
               {"capacites": {"poste": {"contrat": 1, "presentes": {}, "absentes": {}}}}]
        for r in cas:
            self.assertIsNone(pulse.wakeup_declaration(r), r)
        r = pulse.wakeup_declaration(_row(reveil_contrat=1,
                                          reveil_oui='{"via": "v", "fiabilite": "certain"}'))
        self.assertEqual(r.fiabilite, "observe")


class Reveil(unittest.TestCase):
    def test_la_declaration_du_connecteur_d_abord(self):
        import json
        # Yes, even without a pulse (the state will say listening or not).
        r = pulse.wakeup(NOW, _row(reveil_contrat=1, reveil_oui=json.dumps(OUI_RELAIS)), 45)
        self.assertEqual((r.mode, r.source), ("poussee", "connecteur"))
        # No, even if something beats: the connector knows (ZCode inbox cut).
        r = pulse.wakeup(NOW, _row(pulse_s=5, reveil_contrat=1,
                                   reveil_non="ZCODE_MESSAGE_ENABLED absent"), 45)
        self.assertEqual((r.mode, r.oui, r.raison),
                         ("sondage", False, "ZCODE_MESSAGE_ENABLED absent"))

    def test_sans_declaration_un_livreur_qui_bat_pousse(self):
        """Session 72 of 02/10: thinkpad, no connector, its deliverer beats."""
        r = pulse.wakeup(NOW, _row(wake="poussee", pulse_s=10), 45)
        self.assertEqual((r.mode, r.source, r.oui), ("poussee", "pouls", True))
        self.assertEqual("son livreur bat pour elle", r.via)
        self.assertIn("pouls il y a 10 s", r.precision)
        # A session set to `sondage` (old ZCode) whose watch beats: push.
        self.assertEqual(pulse.wakeup(NOW, _row(wake="sondage", pulse_s=10), 45).mode, "poussee")
        # The connector's stream, named when the deliverer is known.
        r = pulse.wakeup(NOW, _row(pulse_s=3, livreur="connecteur"), 45)
        self.assertIn("connecteur", r.via)

    def test_sans_declaration_ni_pouls_le_mode_pose(self):
        r = pulse.wakeup(NOW, _row(wake="poussee", pulse_s=300), 45)
        self.assertEqual((r.mode, r.source, r.oui), ("poussee", "declaration", False))
        self.assertEqual(r.raison, pulse.REASON_WITHOUT_DELIVERER)
        r = pulse.wakeup(NOW, _row(wake="sondage"), 45)
        self.assertEqual((r.mode, r.oui, r.raison), ("sondage", False, pulse.REASON_POLL))

    def test_bornes_du_pouls(self):
        self.assertEqual(pulse.wakeup(NOW, _row(wake="sondage", pulse_s=44), 45).source, "pouls")
        self.assertEqual(pulse.wakeup(NOW, _row(wake="sondage", pulse_s=45), 45).source,
                         "declaration")
        # A wait in progress without a pulse (a client polling with long poll) is not a deliverer.
        r = _row(wake="sondage", waiting_until=_iso(NOW + timedelta(seconds=20)))
        self.assertEqual(pulse.wakeup(NOW, r, 45).mode, "sondage")

    def test_terminee(self):
        import json
        r = pulse.wakeup(NOW, _row(ended=True, pulse_s=1, reveil_contrat=1,
                                   reveil_oui=json.dumps(OUI_RELAIS)), 45)
        self.assertEqual((r.mode, r.source, r.raison), ("sondage", "terminee",
                                                        pulse.REASON_ENDED))

    def test_mode_effectif(self):
        """Unchanged: the wake-up mode if the session is listening."""
        r = _row(wake="sondage", pulse_s=10)
        rv = pulse.wakeup(NOW, r, 45)
        self.assertEqual(pulse.effective_mode(pulse.session_state(NOW, r, 45), rv.mode),
                         "poussee")
        r = _row(wake="poussee", pulse_s=300)
        rv = pulse.wakeup(NOW, r, 45)
        self.assertEqual(pulse.effective_mode(pulse.session_state(NOW, r, 45), rv.mode),
                         "sondage")

    def test_vue_et_ligne(self):
        import json
        oui = pulse.wakeup(NOW, _row(reveil_contrat=1, reveil_oui=json.dumps(OUI_RELAIS)), 45)
        self.assertEqual(oui.vue(), {"mode": "poussee", "source": "connecteur", "oui": True,
                                     "via": OUI_RELAIS["via"], "fiabilite": "observe",
                                     "precision": OUI_RELAIS["precision"]})
        self.assertEqual(oui.line(), f"poussée ({OUI_RELAIS['precision']})")
        attente = pulse.wakeup(NOW, _row(wake="poussee"), 45)
        self.assertEqual(attente.line(), "poussée (son livreur ne bat pas encore)")
        self.assertNotIn("via", attente.vue())
        sonde = pulse.wakeup(NOW, _row(wake="sondage"), 45)
        self.assertEqual(sonde.line(), f"sondage ({pulse.REASON_POLL})")


class Inactive(unittest.TestCase):
    """`inactive` no longer depends on the mode: the type's threshold is enough (a ZCode session set
    to `poussee` stays "inactive" at 60 min).
    """

    def test_quel_que_soit_le_mode(self):
        for mode in ("poussee", "sondage"):
            r = _row(wake=mode, last_seen_at=_iso(NOW - timedelta(minutes=90)))
            self.assertEqual(pulse.session_state(NOW, r, 45, 60), pulse.INACTIVE, mode)

    def test_sans_seuil_jamais(self):
        r = _row(wake="sondage", last_seen_at=_iso(NOW - timedelta(minutes=900)))
        self.assertEqual(pulse.session_state(NOW, r, 45, None), pulse.UNREACHABLE)

    def test_l_ecoute_et_le_tour_passent_avant(self):
        r = _row(wake="poussee", pulse_s=5, last_seen_at=_iso(NOW - timedelta(minutes=90)))
        self.assertEqual(pulse.session_state(NOW, r, 45, 60), pulse.AT_LISTENING)


class AgentTypes(unittest.TestCase):
    """The configuration only says the admitted types; `false` disables."""

    def _charger(self, texte: str):
        d = tempfile.TemporaryDirectory()
        self.addCleanup(d.cleanup)
        p = Path(d.name) / "agora.yaml"
        p.write_text("database:\n  path: agora.db\n" + texte)
        return cfgmod.load_config(str(p))

    @avec_agora_yaml

    def test_le_fichier_du_depot(self):
        c = cfgmod.load_config(str(SVC / "agora.yaml"))
        self.assertTrue(c.agent_types)
        self.assertTrue(all(v is True for v in c.agent_types.values()), c.agent_types)
        self.assertIn("zcode", c.agent_types)

    def test_vrai_faux(self):
        c = self._charger("agent_types:\n  claude-code: true\n  zcode: false\n")
        self.assertEqual(c.agent_types, {"claude-code": True, "zcode": False})

    def test_valeur_inconnue_refusee(self):
        for v in ("peut-etre", "poussee"):
            with self.assertRaises(cfgmod.ConfigError, msg=v):
                self._charger(f"agent_types:\n  claude-code: {v}\n")

    def test_un_type_coupe_garde_son_reglage_par_type(self):
        c = self._charger("agent_types:\n  zcode: false\nsessions:\n  by_type:\n    zcode:\n"
                          "      inactive_after_min: 60\n      expire_after_h: 4\n")
        self.assertEqual(c.sessions.inactive_after_min("zcode"), 60)


def _requete(types: dict):
    # Real config (all the sections deep code may read), only `agent_types` and `pulse.window_s`
    # overwritten: the route reads `contexte.courant()`, which must remain a complete Config.
    base = cfgmod.Config()
    cfg = dataclasses.replace(
        base, agent_types=types,
        pulse=dataclasses.replace(base.pulse, window_s=45))
    context.define(cfg)  # the route reads contexte.courant()
    return SimpleNamespace(app=SimpleNamespace(state=SimpleNamespace(db=None, config=cfg)),
                           headers={})


MACHINE = SimpleNamespace(is_operator=False, user_id=1, machine="sentinel", machine_id=1, kind="machine",
                          token_id=1)


class DeclarationTypeCoupe(unittest.TestCase):
    """Refused before any write (the fake database is None: it is never touched)."""

    def setUp(self):
        # the route reads a global (contexte.courant()), set by `_requete`; restore the default config
        # after this test.
        self.addCleanup(context.define, context.Config())

    def _declarer(self, types: dict, agent_type: str) -> AgoraError:
        body = rsessions.DeclareBody(agent_type=agent_type, repo="depot", adapter="zcode-boite")
        with self.assertRaises(AgoraError) as e:
            asyncio.run(rsessions.declare_session(_requete(types), body, MACHINE))
        return e.exception

    def test_type_coupe(self):
        e = self._declarer({"claude-code": True, "zcode": False}, "zcode")
        self.assertEqual((e.status, e.body["error"]), (422, "type_coupe"))
        self.assertEqual(e.body["known"], ["claude-code"])

    def test_type_inconnu_ne_liste_pas_les_coupes(self):
        e = self._declarer({"claude-code": True, "zcode": False}, "codex")
        self.assertEqual(e.body["error"], "type_inconnu")
        self.assertEqual(e.body["known"], ["claude-code"])

    def test_un_ancien_mode_passe_tel_quel_vaut_admis(self):
        req = _requete({"claude-code": "poussee", "zcode": "sondage"})
        self.assertEqual(ssessions.admitted_types(req.app.state.config),
                         ["claude-code", "zcode"])


class CapaciteReveil(unittest.TestCase):
    """The wake-up capability of views and warnings follows the deduced wake-up
    (`services/capabilities.effectives`).
    """

    def _line(self, **kw) -> Session:
        now = clock.now_dt()
        r = {"id": 72, "code": "dalor", "role": None, "agent_id": 3,
             "wake_mode": "poussee", "adapter": "claude-code", "ended_at": None,
             "started_at": _iso(now - timedelta(hours=1)),
             "last_seen_at": _iso(now - timedelta(seconds=5)), "last_pulse_at": None,
             "waiting_until": None, "push_paused_at": None, "capacites": None,
             "installation_id": None, "compte_id": None, "mesure_le": None,
             "agent_type": "claude-code", "name": "lien-claude", "repo": "lien",
             "machine": "loudsi-thinkpad-p52", "machine_id": 4}
        if kw.pop("pouls_s", None) is not None:
            r["last_pulse_at"] = _iso(now - timedelta(seconds=10))
        r.update(kw)
        return Session.depuis_row(r)

    def _reveil(self, row) -> dc.State:
        return {e.id: e for e in svc.effectives(row)}[dc.WAKEUP]

    def test_machine_sans_connecteur_relais_qui_bat(self):
        """The regression of the first version: "not declared" and "will not be woken" while its relay
        delivers.
        """
        row = self._line(pouls_s=10)
        e = self._reveil(row)
        self.assertTrue(e.oui)
        self.assertIn("sans déclaration du connecteur", e.capacite.precision)
        self.assertIsNone(dc.wakeup_warning("lien-claude « dalor »", "claude-code",
                                                  dc.summary(svc.effectives(row))))
        v = svc.session_view_of(row)
        self.assertEqual((v["wake_mode"], v["reveil"]["source"]), ("poussee", "pouls"))
        # The other session-scope capabilities remain "not declared".
        ctx = {e.id: e for e in svc.effectives(row)}["agora/session.context.read"]
        self.assertFalse(ctx.oui)

    def test_relais_muet_avertit_avec_la_raison(self):
        row = self._line()
        e = self._reveil(row)
        self.assertEqual((e.oui, e.raison), (False, pulse.REASON_WITHOUT_DELIVERER))
        a = dc.wakeup_warning("lien-claude « dalor »", "claude-code",
                                    dc.summary(svc.effectives(row)))
        self.assertIn("ne sera pas réveillée par Agora : aucun livreur", a)

    def test_la_declaration_du_connecteur_reste_la_source(self):
        decl = {"poste": {"contrat": 1, "presentes": {dc.WAKEUP: OUI_RELAIS}, "absentes": {}}}
        e = self._reveil(self._line(capacites=decl))
        self.assertTrue(e.oui)
        self.assertEqual(e.capacite.precision, OUI_RELAIS["precision"])
        non = {"poste": {"contrat": 1, "presentes": {},
                         "absentes": {dc.WAKEUP: "processus introuvable"}}}
        e = self._reveil(self._line(capacites=non, pouls_s=10))
        self.assertEqual((e.oui, e.raison), (False, "processus introuvable"))

    def test_une_application_lit_elle_meme(self):
        row = self._line(wake_mode="sondage", agent_type="application", machine="nexus")
        e = self._reveil(row)
        self.assertEqual((e.oui, e.raison), (False, pulse.REASON_POLL))
        self.assertEqual(svc.session_view_of(row)["wake_mode"], "sondage")


class FicheReveil(unittest.TestCase):
    """the identity line no longer says the wake-up: the connector, which knows whether it delivers
    to the session, adds the « Réveil » line (hook, `agora fiche`); the sheet dict keeps
    `wake_mode`.
    """

    def _ligne_identite(self, sess: dict) -> str:
        d = fiche_data()
        d["session"].update(sess)
        return next(l for l in welcome_sheet.text(d).splitlines() if l.startswith("Agora — you are"))

    def test_identite_sans_reveil(self):
        for sess in ({"wake_mode": "poussee", "reveil": {"mode": "poussee", "oui": True}},
                     {"wake_mode": "sondage", "reveil": {"mode": "sondage", "oui": False,
                                                         "raison": "boîte ZCode coupée"}},
                     {"wake_mode": "sondage"}):
            line = self._ligne_identite(sess)
            self.assertNotIn("wake-up", line.lower(), line)
            self.assertTrue(line.endswith("(#9)."), line)


if __name__ == "__main__":
    unittest.main()
