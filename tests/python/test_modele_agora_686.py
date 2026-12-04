"""A default model per tool, set in Agora (`actions.modeles_par_defaut` of agora.yaml),
presented at the « Lancer » door and applied by the server to any spawn that comes without a
model (spawning agent, handoff, liaison, member spawned at thread creation). Absent from the
target machine's catalog: nothing is imposed, the tool serves its own, without error. An
explicit `modele: ""` keeps the TOOL's default (the "tool default" choice of the interface).
`GET /v2/postes` names this default per installation (`modele_agora`), and the thread's
`lancement` line says which model started and where it comes from (`modele_source`). Pure
tests: neither database nor server (the Machines view reads are replaced).

    .venv/bin/python -m unittest discover -s tests/python -p test_modele_agora_686.py
"""

import asyncio
import importlib
import sys
import tempfile
import unittest
from contextlib import ExitStack
from dataclasses import replace
from datetime import datetime, timezone
from pathlib import Path
from unittest import mock

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.config import Config, ConfigError, load_config  # noqa: E402
from sentinel_agora.v2.db import capabilities as cdb  # noqa: E402
from sentinel_agora.v2.db import schema as sdb  # noqa: E402
from sentinel_agora.v2.domain import events as ev  # noqa: E402
from sentinel_agora.v2.domain import launch as dl  # noqa: E402
from instance_locale import avec_agora_yaml  # noqa: E402

# The module, not the `postes` function that the package re-exports under that name.
vue_postes = importlib.import_module("sentinel_agora.v2.services.capabilities.hosts")

ICI = Path(__file__).resolve().parents[2]
NOW = datetime(2026, 10, 14, 15, 0, tzinfo=timezone.utc)
DEFAUTS = {"cursor-agent": "claude-sonnet-5-5-high",
           "claude-code": "claude-sonnet-5-5",
           "zcode": "account:zai-individual-coding-plan/GLM-5.3"}


def _offre(outil="cursor-agent", modeles=None):
    if modeles is None:
        modeles = [{"id": "auto", "libelle": "Auto", "defaut": True},
                   {"id": "claude-sonnet-5-5-high", "libelle": "Claude Sonnet 5.5 High"},
                   "gpt-6"]
    inst = {"id": 1, "machine": "sentinel", "outil": outil, "mesure_le": NOW,
            "capacites": {"presentes": {dl.TYPE_LAUNCH: {}, dl.TYPE_TERMINATE: {}},
                          "depots": ["ws"], "modeles": modeles}}
    return dl.offers([inst], NOW, 90, lambda v: v)[0]


def _verifier(offer, modele, defaut, source=False):
    """The retained model; with `source`, (model, source)."""
    r = dl.check_launch(
        actif=True, offer=offer, machine="sentinel",
        outil=offer.outil, depot="ws", role="essai", brief="", thread_state="ouvert",
        brief_max=1000, modele=modele, defaut=defaut)
    return r[3:] if source else r[3]


def _yaml(test, texte):
    d = tempfile.TemporaryDirectory()
    test.addCleanup(d.cleanup)
    p = Path(d.name) / "agora.yaml"
    p.write_text("database:\n  path: /tmp/x.db\n" + texte)
    return str(p)


class Configuration(unittest.TestCase):
    @avec_agora_yaml
    def test_la_configuration_du_depot_porte_la_table_de_louis(self):
        c = load_config(str(ICI / "agora.yaml"))
        # cursor-agent at medium effort. gemini on gemini-4-neon-medium. zcode on GLM-5.4.
        self.assertEqual(c.actions.modeles_par_defaut,
                         {**DEFAUTS, "cursor-agent": "claude-sonnet-5-5-medium",
                          "gemini": "gemini-4-neon-medium",
                          "zcode": "account:zai-individual-coding-plan/GLM-5.4"})

    def test_absente_la_table_est_vide(self):
        c = load_config(_yaml(self, "actions:\n  actif: true\n"))
        self.assertEqual(c.actions.modeles_par_defaut, {})

    def test_une_table_invalide_refuse_le_demarrage(self):
        for mauvais in ("    zcode: 12\n", "    zcode: 'a b'\n", "    '': gpt\n",
                        "    zcode: ''\n"):
            with self.subTest(mauvais=mauvais), self.assertRaises(ConfigError):
                load_config(_yaml(self, "actions:\n  modeles_par_defaut:\n" + mauvais))
        with self.assertRaises(ConfigError):
            load_config(_yaml(self, "actions:\n  modeles_par_defaut: [gpt]\n"))


class DefautAgora(unittest.TestCase):
    def test_le_defaut_au_catalogue_est_rendu(self):
        o = _offre()
        self.assertEqual(dl.model_agora(o.outil, DEFAUTS, o.modeles), "claude-sonnet-5-5-high")

    def test_hors_catalogue_ou_sans_table_rien(self):
        o = _offre(modeles=["auto", "gpt-6"])
        self.assertIsNone(dl.model_agora(o.outil, DEFAUTS, o.modeles))
        self.assertIsNone(dl.model_agora("cursor-agent", {}, _offre().modeles))
        self.assertIsNone(dl.model_agora("cursor-agent", None, _offre().modeles))
        self.assertIsNone(dl.model_agora("codex", DEFAUTS, _offre().modeles))

    def test_l_offre_porte_le_defaut_agora(self):
        self.assertEqual(_offre().vue(DEFAUTS)["modele_agora"], "claude-sonnet-5-5-high")
        self.assertIsNone(_offre(modeles=["auto"]).vue(DEFAUTS)["modele_agora"])
        # Without a table: the former view, plus the field at None.
        self.assertIsNone(_offre().vue()["modele_agora"])


class Lancement(unittest.TestCase):
    def test_sans_modele_le_defaut_agora_s_applique(self):
        self.assertEqual(_verifier(_offre(), None, "claude-sonnet-5-5-high"),
                         "claude-sonnet-5-5-high")

    def test_defaut_hors_catalogue_on_retombe_sur_l_outil_sans_erreur(self):
        self.assertIsNone(_verifier(_offre(modeles=["auto"]), None, "claude-sonnet-5-5-high"))
        self.assertIsNone(_verifier(_offre(modeles=[]), None, "claude-sonnet-5-5-high"))

    def test_vide_explicite_garde_le_defaut_de_l_outil(self):
        self.assertIsNone(_verifier(_offre(), "", "claude-sonnet-5-5-high"))
        self.assertIsNone(_verifier(_offre(), "  ", "claude-sonnet-5-5-high"))

    def test_un_choix_explicite_l_emporte(self):
        self.assertEqual(_verifier(_offre(), "gpt-6", "claude-sonnet-5-5-high"), "gpt-6")

    def test_sans_table_comme_avant(self):
        self.assertIsNone(_verifier(_offre(), None, None))
        with self.assertRaises(dl.Refusal):
            _verifier(_offre(), "absent", None)


class CreationDeFil(unittest.TestCase):
    def test_vide_explicite_admis_par_ref(self):
        # "Tool default" chosen for a member spawned at creation.
        self.assertEqual(dl.own_models({"a@x": "", "b@x": "gpt-6"}, ["a@x", "b@x"]),
                         {"a@x": "", "b@x": "gpt-6"})
        with self.assertRaises(dl.Refusal):
            dl.own_models({"a@x": "a b"}, ["a@x"])


if __name__ == "__main__":
    unittest.main()


# -- the two defaults, told to the agent ----------------------------------------------


def _installation(iid, outil, modeles, spawn=True):
    presentes = {dl.TYPE_LAUNCH: {}} if spawn else {}
    return {"id": iid, "machine_id": 11, "machine": "sentinel", "outil": outil,
            "version": "1.0", "compte_id": None, "mesure_le": None,
            "capacites": {"presentes": presentes, "modeles": modeles}}


class PostesNommentLeDefautAgora(unittest.TestCase):
    """`GET /v2/postes`: each installation carries `modele_agora`, by the rule of the « Lancer »
    offer (`dl.modele_agora`).
    """

    def lire(self, *installations, defauts=DEFAUTS):
        machines = {11: {"id": 11, "name": "sentinel", "kind": "machine", "is_operator": 0,
                         "systeme": None, "capacites": None, "proprietaire": 1}}
        config = Config()
        config = replace(config, actions=replace(config.actions, modeles_par_defaut=defauts))
        with ExitStack() as st:
            def p(m, **f):
                for nom, v in f.items():
                    st.enter_context(mock.patch.object(m, nom, mock.AsyncMock(return_value=v)))
            p(vue_postes, levels=({i["id"]: i for i in installations}, {}, machines))
            p(cdb, quotas=[], alias=[], choice=[], ignored_repository_rows={}, sessions_ouvertes=[])
            p(sdb, cases_depots={})
            v = asyncio.run(vue_postes.hosts(None, config, user_id=1))
        return {i["outil"]: i["modele_agora"] for i in v["postes"][0]["installations"]}

    def test_au_catalogue_le_defaut_agora(self):
        zcode = [{"id": "account:zai-individual-coding-plan/GLM-5.3", "defaut": True},
                 {"id": "account:zai-individual-coding-plan/GLM-5.3-Flash"}]
        lus = self.lire(_installation(1, "zcode", zcode),
                        _installation(2, "cursor-agent", ["auto", "claude-sonnet-5-5-high"]))
        self.assertEqual(lus, {"zcode": "account:zai-individual-coding-plan/GLM-5.3",
                               "cursor-agent": "claude-sonnet-5-5-high"})

    def test_hors_catalogue_null(self):
        lus = self.lire(_installation(1, "cursor-agent", [{"id": "auto", "defaut": True}]),
                        _installation(2, "codex", ["gpt-6"]),
                        _installation(3, "claude-code", []))
        self.assertEqual(lus, {"cursor-agent": None, "codex": None, "claude-code": None})
        # Without a table: null everywhere, like the offer.
        self.assertEqual(self.lire(_installation(1, "cursor-agent", ["claude-sonnet-5-5-high"]),
                                   defauts={}), {"cursor-agent": None})


class SourceDuModele(unittest.TestCase):
    """`verifier_lancement` returns the model's source, where it is chosen."""

    def test_les_trois_sources(self):
        self.assertEqual(_verifier(_offre(), None, "claude-sonnet-5-5-high", source=True),
                         ("claude-sonnet-5-5-high", dl.AGORA_MODEL))
        self.assertEqual(_verifier(_offre(), "gpt-6", "claude-sonnet-5-5-high", source=True),
                         ("gpt-6", dl.REQUESTED_MODEL))
        self.assertEqual(_verifier(_offre(), "", "claude-sonnet-5-5-high", source=True),
                         (None, dl.TOOL_MODEL))
        # Agora's default outside the catalog: nothing imposed.
        self.assertEqual(_verifier(_offre(modeles=["auto"]), None, "claude-sonnet-5-5-high",
                                   source=True), (None, dl.TOOL_MODEL))


class DonneeDeLaLigne(unittest.TestCase):
    """`lancer._ecrire` sets `modele_source` as data of the `lancement` line, next to the model
    (absent when the tool serves its own).
    """

    def write_message(self, modele, source):
        lancer = importlib.import_module("sentinel_agora.v2.services.launch.launching")
        acteur = mock.Mock(agent_id=1, session_id=None, handle="agora-claude@sentinel",
                           signataire="agora-claude@sentinel")
        pret = {"kind": "agent", "offre": _offre(), "parent": None, "prof": 0, "now": NOW,
                "machine": "sentinel", "outil": "cursor-agent", "cible": "ws", "role": "Essai",
                "brief": "", "modele": modele, "modele_source": source,
                "raisonnement": None}
        # the action, its line and the brief message are written in a single transaction.
        db = mock.Mock()
        db.transaction.return_value.__aenter__ = mock.AsyncMock(return_value=None)
        db.transaction.return_value.__aexit__ = mock.AsyncMock(return_value=False)
        with mock.patch.object(lancer.adb, "insert_action", mock.AsyncMock(return_value=5)), \
                mock.patch.object(lancer.adb, "action", mock.AsyncMock()), \
                mock.patch.object(lancer, "action_view", lambda a: {}), \
                mock.patch.object(lancer, "insert_line", mock.AsyncMock()) as ligne:
            asyncio.run(lancer._write(db, acteur, 472, {"depot": "ws"}, pret))
        return ligne.await_args.args[3]

    def test_la_source_part_avec_le_modele(self):
        d = self.write_message("claude-sonnet-5-5-high", dl.AGORA_MODEL)
        self.assertEqual((d["modele"], d["modele_source"]),
                         ("claude-sonnet-5-5-high", "agora"))
        d = self.write_message(None, dl.TOOL_MODEL)
        self.assertNotIn("modele", d)
        self.assertEqual(d["modele_source"], "outil")
        self.assertTrue(ev.texte("lancement", d).endswith(" — model: tool default."))


class LigneLancement(unittest.TestCase):
    """The thread's `lancement` line ends with the model that started and its source; an older line
    (without `modele_source`) keeps its text.
    """

    BASE = {"qui": "agora-claude@sentinel", "outil": "zcode", "machine": "sentinel",
            "ou": "dépôt agora", "role": "Essai", "action": 1049}
    DEBUT = ('Spawn requested by agora-claude@sentinel: a zcode session on sentinel, '
             'dépôt agora, role "Essai" (action #1049)')

    def test_defaut_agora(self):
        self.assertEqual(
            ev.texte("lancement", {**self.BASE, "modele": "GLM-5.3-Flash",
                                   "modele_source": "agora"}),
            self.DEBUT + " — model GLM-5.3-Flash (Agora default).")

    def test_demande(self):
        self.assertEqual(
            ev.texte("lancement", {**self.BASE, "modele": "GLM-5.3", "modele_source": "demande"}),
            self.DEBUT + " — model GLM-5.3 (requested).")

    def test_arbitrage(self):
        self.assertEqual(
            ev.texte("lancement", {**self.BASE, "modele": "claude-sonnet-5-5",
                                   "modele_source": "arbitrage"}),
            self.DEBUT + " — model Sonnet 5.5 (arbitration).")
        self.assertEqual(ev.texte_modele("claude-sonnet-5-5", "arbitrage"),
                         "modèle claude-sonnet-5-5 (arbitrage)")

    def test_libelle_court_159(self):
        """the human reads the short label (« Sonnet 5.5 »), not the raw identifier; the agent's sheet
        (`texte_modele` without `court`) keeps the identifier.
        """
        self.assertEqual(
            ev.texte("lancement", {**self.BASE, "modele": "claude-sonnet-5-5",
                                   "modele_source": "agora"}),
            self.DEBUT + " — model Sonnet 5.5 (Agora default).")
        self.assertEqual(ev.libelle_court_modele("claude-opus-5-5-fast"), "Opus 5.5 Fast")
        self.assertEqual(ev.libelle_court_modele("claude-sonnet-4-5-20250929"), "Sonnet 4.5")
        self.assertEqual(ev.libelle_court_modele("claude-sonnet-5"), "Sonnet 5")
        self.assertEqual(ev.libelle_court_modele("account:zai/GLM-5.3"), "GLM-5.3")
        self.assertEqual(ev.texte_modele("claude-sonnet-5-5", "agora"),
                         "modèle claude-sonnet-5-5 (défaut d'Agora)")

    def test_defaut_de_l_outil(self):
        self.assertEqual(ev.texte("lancement", {**self.BASE, "modele_source": "outil"}),
                         self.DEBUT + " — model: tool default.")

    def test_ligne_ancienne_inchangee(self):
        self.assertEqual(ev.texte("lancement", self.BASE), self.DEBUT + ".")
        # the model was only data of the line.
        self.assertEqual(ev.texte("lancement", {**self.BASE, "modele": "GLM-5.3"}),
                         self.DEBUT + ".")
