"""Session measurements on the Agora side: context, model, mid-turn or at rest; the window per
model; the "busy" state. PURE tests: neither database, nor server, nor network (only the
versioned catalog file is read). What the machine reads and when it sends belongs to the Go
client (`connector/internal/outils`).

    cd ~/projects/perso/agora && .venv/bin/python -m unittest discover -s tests/python -p test_mesures.py
"""

import json
import unittest
from datetime import datetime, timedelta, timezone

from sentinel_agora.v2 import clock
from sentinel_agora.v2.domain import capabilities as dc
from sentinel_agora.v2.domain import metrics as dm
from sentinel_agora.v2.domain import pulse
from sentinel_agora.v2.services import capabilities as svc

NOW = datetime(2026, 10, 1, 12, 0, 0, tzinfo=timezone.utc)


def _t(secondes_avant: float) -> str:
    return clock.format_dt(NOW - timedelta(seconds=secondes_avant))


class LireMesure(unittest.TestCase):
    def test_raisonnement(self):
        """the reasoning level served (ZCode), a short word; malformed, the measurement is refused as for
        the other fields.
        """
        self.assertEqual(dm.read_metric({"modele": "GLM-5.3", "raisonnement": "max"}).raisonnement,
                         "max")
        self.assertIsNone(dm.read_metric({"modele": "GLM-5.3"}).raisonnement)
        for mauvais in ("", "a b", "x" * 41, 3, "--x"):
            with self.assertRaises(dm.InvalidMetric, msg=repr(mauvais)):
                dm.read_metric({"raisonnement": mauvais})

    def test_valide_et_champs_facultatifs(self):
        m = dm.read_metric({"modele": "claude-opus-5-5", "contexte_utilise": 310_000,
                            "en_tour": True})
        self.assertEqual((m.modele, m.contexte_utilise, m.contexte_max, m.en_tour),
                         ("claude-opus-5-5", 310_000, None, True))
        self.assertEqual(dm.read_metric({}), dm.Metric())

    def test_refus(self):
        for data, champ in (({"modele": "x y; rm"}, "modele"),
                            ({"contexte_utilise": -1}, "contexte_utilise"),
                            ({"contexte_utilise": True}, "contexte_utilise"),
                            ({"contexte_max": 0}, "contexte_max"),
                            ({"contexte_utilise": 10 ** 9}, "contexte_utilise"),
                            ({"en_tour": "oui"}, "en_tour")):
            with self.assertRaises(dm.InvalidMetric) as e:
                dm.read_metric(data)
            self.assertEqual(e.exception.problemes[0]["champ"], champ)


class Fenetre(unittest.TestCase):
    """The window is not invented: adapter, [1m], catalog, otherwise unknown."""

    def setUp(self):
        self.modeles = svc.read_file().modeles

    def test_catalogue_du_depot(self):
        f = dm.fenetre("claude-opus-5-5", None, self.modeles)
        self.assertEqual((f.valeur, f.source, f.fiabilite), (1_000_000, "catalogue", "officiel"))
        self.assertEqual(dm.fenetre("claude-haiku-4-5", None, self.modeles).valeur, 200_000)
        g = dm.fenetre("GLM-5.3", None, self.modeles)
        self.assertEqual((g.valeur, g.fiabilite), (1_000_000, "observe"))

    def test_ce_qui_est_lu_prime(self):
        f = dm.fenetre("claude-opus-5-5", 200_000, self.modeles)
        self.assertEqual((f.valeur, f.source), (200_000, "adaptateur"))
        f = dm.fenetre("claude-sonnet-4-6[1m]", None, self.modeles)
        self.assertEqual((f.valeur, f.source), (1_000_000, "modele"))

    def test_variantes(self):
        self.assertEqual(dm.fenetre("claude-haiku-4-5-20251001", None, self.modeles).valeur,
                         200_000)
        self.assertEqual(dm.fenetre("zai/GLM-5.3-Flash", None, self.modeles).valeur, 1_000_000)
        self.assertEqual(dm.fenetre("CLAUDE-OPUS-5", None, self.modeles).valeur, 1_000_000)

    def test_preuve_negative_inconnue(self):
        # An unknown family inherits nothing, but a VARIANT inherits from its family by pattern (source
        # cited): « GLM-5.3-Turbo » and « claude-opus-5-5-preview » have the window of glm-5 /
        # claude-*-5. Models outside any family remain unknown.
        self.assertEqual(dm.fenetre("GLM-5.3-Turbo", None, self.modeles).valeur, 1_000_000)
        self.assertEqual(dm.fenetre("claude-opus-5-5-preview", None, self.modeles).valeur,
                         1_000_000)
        for m in ("gpt-9", "mistral-large", "claude-3-opus"):
            f = dm.fenetre(m, None, self.modeles)
            self.assertIsNone(f.valeur, m)
            self.assertIsNone(f.source, m)
        self.assertIsNone(dm.fenetre(None, None, self.modeles).note)

    def test_catalogue_refuse_une_fenetre_fausse(self):
        problemes = []
        dm.load_models({"m": {"fenetre": "1M", "fiabilite": "officiel"},
                            "n": {"fenetre": 10, "fiabilite": "certain"},
                            "o": {"fenetre": 10, "fiabilite": "observe", "x": 1}},
                           dc.RELIABILITIES, problemes)
        self.assertEqual(len(problemes), 3)


class FenetreDeclaree(unittest.TestCase):
    """the single chain: what the ADAPTER read (`contexte_max`) first, otherwise the window declared
    by the MACHINE (catalog of the installation of the session's tool), otherwise the [1m]
    suffix, the hardcoded catalog, the family by pattern; unknown last.
    """

    def setUp(self):
        self.modeles = svc.read_file().modeles

    def test_ladaptateur_passe_dabord(self):
        # the window READ at the source takes precedence (order of the design); the machine's declared
        # one stays ahead of catalog and families.
        declares = [{"id": "claude-opus-5-5", "libelle": None, "defaut": False,
                     "fenetre": 2_000_000}]
        f = dm.fenetre("claude-opus-5-5", 200_000, self.modeles, declares)
        self.assertEqual((f.valeur, f.source), (200_000, "adaptateur"))
        f = dm.fenetre("claude-opus-5-5", None, self.modeles, declares)
        self.assertEqual((f.valeur, f.source, f.fiabilite), (2_000_000, "poste", None))

    def test_correspondance_les_deux_sens(self):
        # The served model may be only the LAST SEGMENT of the declared identifier (ZCode: « GLM-5.3 »
        # served, « account:…/GLM-5.3 » declared), or carry its prefix; case, date suffix and [1m]
        # ignored as in the hardcoded catalog.
        declares = [{"id": "account:zai-individual-coding-plan/GLM-5.3",
                     "libelle": None, "defaut": False, "fenetre": 1_000_000},
                    {"id": "account:zai-individual-coding-plan/GLM-5.3-Flash",
                     "libelle": None, "defaut": False, "fenetre": 500_000}]
        for modele, attendu in (("GLM-5.3", 1_000_000),
                                ("account:zai-individual-coding-plan/GLM-5.3", 1_000_000),
                                ("GLM-5.3-Flash", 500_000),
                                ("glm-5.3-flash", 500_000)):
            self.assertEqual(dm.declared_window(modele, declares), attendu, modele)
        claude = [{"id": "claude-sonnet-4-5-20250929", "libelle": None, "defaut": False,
                   "fenetre": 1_000_000}]
        self.assertEqual(dm.declared_window("claude-sonnet-4-5", claude), 1_000_000)
        self.assertEqual(dm.declared_window("claude-sonnet-4-5[1m]", claude), 1_000_000)

    def test_sans_correspondance_ou_declaree(self):
        declares = [{"id": "claude-opus-5-5", "libelle": None, "defaut": False,
                     "fenetre": 1_000_000}]
        # An unknown variant does not inherit the neighboring window.
        self.assertIsNone(dm.declared_window("claude-opus-5-5-preview", declares))
        self.assertIsNone(dm.declared_window(None, declares))
        # Entries without a window, unreadable shapes: nothing, never invented.
        self.assertIsNone(dm.declared_window(
            "claude-opus-5-5", [{"id": "claude-opus-5-5", "fenetre": None}]))
        self.assertIsNone(dm.declared_window(
            "claude-opus-5-5", [{"id": "claude-opus-5-5", "fenetre": True}]))
        self.assertIsNone(dm.declared_window("claude-opus-5-5", []))
        self.assertIsNone(dm.declared_window("claude-opus-5-5", None))

    def test_preuve_negative_sans_declaration(self):
        # Without a declared window, the earlier order serves as is: adapter, [1m], hardcoded catalog.
        self.assertEqual(dm.fenetre("claude-opus-5-5", None, self.modeles, []),
                         dm.fenetre("claude-opus-5-5", None, self.modeles))
        self.assertEqual(dm.fenetre("claude-opus-5-5", None, self.modeles, None).source,
                         "catalogue")

    def test_la_vue_porte_la_source_poste(self):
        row = {"modele": "GLM-5.3", "contexte_utilise": 870_000, "contexte_max": None,
               "en_tour": None, "mesure_le": _t(30)}
        declares = [{"id": "account:zai-individual-coding-plan/GLM-5.3",
                     "libelle": None, "defaut": False, "fenetre": 1_000_000}]
        v = dm.vue(row, self.modeles, NOW, 180, declares)
        self.assertEqual((v["contexte_max"], v["contexte_max_source"]), (1_000_000, "poste"))
        self.assertEqual(v["pourcentage"], 87)


class Vue(unittest.TestCase):
    def setUp(self):
        self.modeles = svc.read_file().modeles

    def test_sans_mesure_pas_de_jauge(self):
        self.assertIsNone(dm.vue({"modele": None, "mesure_le": None}, self.modeles, NOW, 180))

    def test_jauge_et_tour(self):
        row = {"modele": "claude-opus-5-5", "contexte_utilise": 870_000, "contexte_max": None,
               "en_tour": 1, "mesure_le": _t(30)}
        v = dm.vue(row, self.modeles, NOW, 180)
        self.assertEqual((v["pourcentage"], v["contexte_max"], v["en_tour"]), (87, 1_000_000, True))
        # Stale: the raw measurement stays, the turn state says nothing any more.
        v = dm.vue({**row, "mesure_le": _t(600)}, self.modeles, NOW, 180)
        self.assertEqual((v["en_tour_mesure"], v["en_tour"]), (True, False))

    def test_fenetre_inconnue_valeur_absolue(self):
        v = dm.vue({"modele": "gpt-9", "contexte_utilise": 50_000, "en_tour": None,
                    "mesure_le": _t(5)}, self.modeles, NOW, 180)
        self.assertIsNone(v["pourcentage"])
        self.assertIsNone(v["en_tour"])
        self.assertIn("fenêtre inconnue", dm.size_value(50_000, None))

    def test_compactage_constate(self):
        self.assertTrue(dm.compaction_observed(800_000, 60_000))
        self.assertFalse(dm.compaction_observed(800_000, 500_000))
        self.assertFalse(dm.compaction_observed(None, 10))
        self.assertFalse(dm.compaction_observed(800_000, None))

    def test_lignes(self):
        ligne = dm.session_line("Clara", 870_000, 1_000_000)
        self.assertIn("87 %", ligne)
        self.assertIn("/compact", ligne)
        self.assertLessEqual(len(ligne), 200)
        self.assertIn("approche de 87 %", dm.human_line("x@m « orch »", 870_000, 1_000_000))
        self.assertIn("fenêtre inconnue", dm.human_line("x", 5, None))


class AgeDeLaMesure(unittest.TestCase):
    """the machine says WHEN the value was taken (`mesure_du`): after a compaction, the figure is the
    compaction's footprint, and it may be old; the displayed age is its own, `perimee` remains the
    reception (a mute machine).
    """

    def setUp(self):
        self.modeles = svc.read_file().modeles
        self.row = {"modele": "claude-opus-5-5", "contexte_utilise": 550_000,
                    "contexte_max": None, "en_tour": 0, "ended_at": None,
                    "mesure_le": _t(30)}

    def test_lue_et_rejetee(self):
        du = _t(3 * 3600)
        m = dm.read_metric({"modele": "claude-opus-5-5", "contexte_utilise": 550_000,
                            "mesure_du": du})
        self.assertEqual(m.mesure_du, du)
        self.assertIsNone(dm.read_metric({"contexte_utilise": 5}).mesure_du)
        for mauvais in ("pas une date", 3, {"h": 1}):
            with self.assertRaises(dm.InvalidMetric) as e:
                dm.read_metric({"contexte_utilise": 5, "mesure_du": mauvais})
            self.assertEqual(e.exception.problemes[0]["champ"], "mesure_du")

    def test_lage_est_celui_de_la_valeur(self):
        # The experience: a figure 3 h old, received freshly: the age says the value, `perimee` says
        # nothing (the machine is still measuring).
        v = dm.vue({**self.row, "mesure_du": _t(3 * 3600)}, self.modeles, NOW, 180)
        self.assertEqual(v["mesure_du"], _t(3 * 3600))
        self.assertEqual(v["age_s"], 3 * 3600)
        self.assertFalse(v["perimee"])
        # Without a date given by the machine (old connector): the age falls back to reception, as
        # before.
        v = dm.vue(dict(self.row), self.modeles, NOW, 180)
        self.assertIsNone(v["mesure_du"])
        self.assertEqual(v["age_s"], 30)
        # A mute reception stays stale, even if the value were recent.
        v = dm.vue({**self.row, "mesure_le": _t(dm.STALE_RECEPTION_S + 60),
                    "mesure_du": _t(3 * 3600)}, self.modeles, NOW, 180)
        self.assertTrue(v["perimee"])
        self.assertEqual(v["age_s"], 3 * 3600)

    def test_couverte_par_la_meme_capacite_que_le_contexte(self):
        sess = {"machine_id": 2, "proprietaire": 1, "ended_at": None}
        item = {"session_id": 61, "presentes": {dm.CAP_CONTEXT: {}},
                "mesures": {"contexte_utilise": 5, "mesure_du": _t(60)}}
        self.assertIsNone(dm.sort_upload(item, sess, 2, proprietaire=1))
        r = dm.sort_upload({**item, "presentes": {dm.CAP_MODEL: {}}}, sess, 2,
                           proprietaire=1)
        self.assertEqual(r["code"], "capacite_non_declaree")


class CapacitesMesurees(unittest.TestCase):
    """the capability is only « oui » if the machine's connector declares it for the session:
    neither a stored measurement, nor an older declaration (without a contract), nor the session
    itself.
    """

    def setUp(self):
        self.voc = svc.read_file()

    def _etat(self, agent_type, poste=None):
        s = dc.SessionView(agent_type=agent_type, poste=dc.Declaration.from_json(poste))
        return {e.id: e for e in dc.effective_capabilities(self.voc, s)}

    def test_sans_connecteur_non(self):
        e = self._etat("claude-code")
        self.assertFalse(e[dm.CAP_CONTEXT].oui)
        self.assertIn("connecteur", e[dm.CAP_CONTEXT].raison)

    def test_declaration_d_avant_ne_compte_pas(self):
        # Proof by the negative: what the former machine service (or a hook) had stored, without a
        # contract, no longer counts as « oui ».
        e = self._etat("claude-code", {"presentes": {dm.CAP_CONTEXT: {}, dm.CAP_MODEL: {}}})
        self.assertFalse(e[dm.CAP_CONTEXT].oui)
        self.assertIn("avant le contrat actuel", e[dm.CAP_CONTEXT].raison)

    def test_declaree_par_le_connecteur_oui(self):
        poste = {"contrat": 1, "presentes": {dm.CAP_CONTEXT: {"via": "transcript"},
                                             dm.CAP_TURN: {}},
                 "absentes": {dm.CAP_MODEL: "transcript introuvable"}}
        e = self._etat("claude-code", poste)
        self.assertTrue(e[dm.CAP_CONTEXT].oui)
        self.assertEqual(e[dm.CAP_CONTEXT].capacite.via, "transcript")
        self.assertTrue(e[dm.CAP_TURN].oui)
        self.assertFalse(e[dm.CAP_MODEL].oui)
        self.assertEqual(e[dm.CAP_MODEL].raison, "transcript introuvable")

    def test_poste_de(self):
        self.assertIsNone(dc.host_of(None))
        self.assertEqual(dc.host_of({"outil": "claude-code", "presentes": {},
                                      "poste": {"presentes": {dm.CAP_TURN: {}}}}),
                         {"presentes": {dm.CAP_TURN: {}}})
        self.assertIsNone(dc.host_of({"outil": "claude-code", "presentes": {}}))


class EnvoiDuPoste(unittest.TestCase):
    """the machine route only accepts the sessions of ITS machine, and a measurement only if its
    capability is declared in the same sending.
    """
    SESS = {"machine_id": 2, "proprietaire": 1, "ended_at": None}
    OK = {"session_id": 61, "presentes": {dm.CAP_CONTEXT: {}, dm.CAP_MODEL: {}},
          "mesures": {"modele": "claude-opus-5-5", "contexte_utilise": 300_000}}

    def test_accepte(self):
        self.assertIsNone(dm.sort_upload(self.OK, self.SESS, 2, proprietaire=1))
        # Declaration alone (no measurement read): accepted.
        self.assertIsNone(dm.sort_upload({"session_id": 61, "absentes": {
            dm.CAP_TURN: "registre introuvable"}}, self.SESS, 2, proprietaire=1))

    def test_refus(self):
        cas = (
            (self.OK, None, "inconnue"),
            (self.OK, {"machine_id": 4, "proprietaire": 1, "ended_at": None}, "autre_machine"),
            (self.OK, {"machine_id": 2, "proprietaire": 1, "ended_at": _t(5)},
             "session_terminee"),
            ({**self.OK, "presentes": {"agora/session.wake.push": {}}}, self.SESS,
             "capacite_hors_poste"),
            ({**self.OK, "mesures": {"en_tour": True}}, self.SESS, "capacite_non_declaree"),
            ({"session_id": 61, "mesures": {"contexte_utilise": 5}}, self.SESS,
             "capacite_non_declaree"),
        )
        for item, sess, code in cas:
            r = dm.sort_upload(item, sess, 2, proprietaire=1)
            self.assertIsNotNone(r, code)
            self.assertEqual(r["code"], code)
            self.assertTrue(r["raison"])

    def test_toute_la_portee_session_par_le_connecteur(self):
        """the connector declares the whole session scope (wake-up included); a capability of another
        scope remains refused.
        """
        permises = svc.read_file().of_scope("session")
        ok = {**self.OK, "presentes": {**self.OK["presentes"], "agora/session.wake.push": {}}}
        self.assertIsNone(dm.sort_upload(ok, self.SESS, 2, permises, proprietaire=1))
        r = dm.sort_upload({**ok, "presentes": {"agora/host.session.spawn": {}}}, self.SESS,
                           2, permises, proprietaire=1)
        self.assertEqual(r["code"], "capacite_hors_poste")


class Perimee(unittest.TestCase):
    """a measurement too old for a living session is said stale, with its age, never served as
    fresh.
    """

    def setUp(self):
        self.modeles = svc.read_file().modeles
        self.row = {"modele": "claude-opus-5-5", "contexte_utilise": 320_000,
                    "contexte_max": None, "en_tour": 0, "ended_at": None}

    def test_perimee_avec_son_age(self):
        v = dm.vue({**self.row, "mesure_le": _t(dm.STALE_RECEPTION_S + 1)}, self.modeles, NOW, 180)
        self.assertTrue(v["perimee"])
        self.assertEqual(v["age_s"], dm.STALE_RECEPTION_S + 1)
        self.assertEqual(v["pourcentage"], 32)       # the figure stays, said stale

    def test_preuves_negatives(self):
        v = dm.vue({**self.row, "mesure_le": _t(30)}, self.modeles, NOW, 180)
        self.assertFalse(v["perimee"])
        self.assertEqual(v["age_s"], 30)
        # An ended session keeps its last measurement, not "stale".
        v = dm.vue({**self.row, "mesure_le": _t(36_000), "ended_at": _t(10)},
                   self.modeles, NOW, 180)
        self.assertFalse(v["perimee"])


class Occupee(unittest.TestCase):
    """"busy" (measured mid-turn) is not "unreachable"."""

    def _row(self, **kw):
        base = {"wake_mode": "sondage", "waiting_until": None, "last_pulse_at": None,
                "last_seen_at": _t(30), "en_tour": None, "mesure_le": None}
        base.update(kw)
        return base

    def test_occupee(self):
        self.assertEqual(pulse.session_state(NOW, self._row(en_tour=1, mesure_le=_t(30)), 45, 60),
                         pulse.BUSY)

    def test_preuves_negatives(self):
        # At rest or nothing measured: unreachable as before. Mid-turn, the stale measurement no longer
        # overrides: "mid-turn" is the connector's last word on its work: busy, never unreachable (the
        # measurement's age concerns the gauge, not the state).
        for kw in ({"en_tour": 0, "mesure_le": _t(30)}, {}):
            self.assertEqual(pulse.session_state(NOW, self._row(**kw), 45, 60),
                             pulse.UNREACHABLE, kw)
        self.assertEqual(pulse.session_state(NOW, self._row(en_tour=1, mesure_le=_t(600)),
                                             45, 60), pulse.BUSY)
        # Listening wins: it receives now.
        r = self._row(en_tour=1, mesure_le=_t(5), last_pulse_at=_t(5))
        self.assertEqual(pulse.session_state(NOW, r, 45, 60), pulse.AT_LISTENING)
        # Ended stays ended.
        r = self._row(en_tour=1, mesure_le=_t(5), ended_at=_t(1))
        self.assertEqual(pulse.session_state(NOW, r, 45, 60), pulse.ENDED)

    def test_avant_inactive(self):
        # A polling session without a call for a long time but measuring a turn in progress is working:
        # busy, not "probably closed".
        r = self._row(last_seen_at=_t(7200), en_tour=1, mesure_le=_t(20))
        self.assertEqual(pulse.session_state(NOW, r, 45, 60), pulse.BUSY)

    def test_rang_et_ligne(self):
        self.assertEqual(pulse.agent_state([pulse.UNREACHABLE, pulse.BUSY]), pulse.BUSY)
        self.assertEqual(pulse.agent_state([pulse.BUSY, pulse.AT_LISTENING]), pulse.AT_LISTENING)
        self.assertIn("en plein tour", pulse.recipient_line(pulse.BUSY, NOW))
        self.assertEqual(pulse.effective_mode(pulse.BUSY, "poussee"), "sondage")


def _ligne(model="claude-opus-5-5", usage=None, **kw):
    d = {"type": "assistant", "isSidechain": False,
         "message": {"model": model, "usage": usage if usage is not None else {
             "input_tokens": 4, "cache_creation_input_tokens": 992,
             "cache_read_input_tokens": 309_250, "output_tokens": 106}}}
    d.update(kw)
    return json.dumps(d)


if __name__ == "__main__":
    unittest.main()


class RouteMesureInAccepteMesureDu(unittest.TestCase):
    """(feedback) the connector sends `mesure_du`; the ROUTE model (extra=forbid) must accept it:
    once forgotten, the 422 rejected the machine's whole batch of measurements and froze every
    display. The domain already accepted it: what is tested here is the API validation layer,
    not the domain.
    """

    def test_le_champ_passe_la_route(self):
        from sentinel_agora.v2.routes.machines import MetricIn
        m = MetricIn(model="GLM-5.3", context_used=389892,
                     context_max=1000000, in_turn=False,
                     measured_for="2026-10-04T08:43:00Z")
        self.assertEqual(m.measured_for, "2026-10-04T08:43:00Z")

    def test_sans_le_champ_comme_avant(self):
        from sentinel_agora.v2.routes.machines import MetricIn
        self.assertIsNone(MetricIn().measured_for)
