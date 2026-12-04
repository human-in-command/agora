"""Hand off a session (handoff then successor), instead of compaction. Pure rules
(`domain/relais.py`): lines addressed to the sessions (bounded to the Ariane line), bounded
handoff, place and model of the successor, the successor's instruction, deadlines and
giving up, end of the old one (terminate, close in Agora, mark "relayed"), attachment,
inherited depth; the thread line « X relayée par Y (passation) » (`domain/events`), the "hand
off" right (`policy`), the v52 schema (SQL text), the default configuration and the grammar of
the `agora` command (JSON file). Neither database nor server.

    ~/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_relais.py
"""

import json
import sys
import unittest
from datetime import datetime, timedelta, timezone
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2 import policy  # noqa: E402
from sentinel_agora.v2.config import Config  # noqa: E402
from sentinel_agora.v2.db import handoffs as rdb  # noqa: E402
from sentinel_agora.v2.db import schema  # noqa: E402
from sentinel_agora.v2.domain import events as ev  # noqa: E402
from sentinel_agora.v2.domain import launch as dl  # noqa: E402
from sentinel_agora.v2.domain import handoffs as R  # noqa: E402
from sentinel_agora.v2.domain.refus import RefusDomaine  # noqa: E402
from sentinel_agora.v2.presentation.breadcrumbs import ARIANE_LINE_MAX  # noqa: E402

UTC = timezone.utc
NOW = datetime(2026, 10, 9, 12, 0, tzinfo=UTC)
LONG = "Clara-Marie de la Tour d'Auvergne-Lauraguais"   # a name that overflows


class Lignes(unittest.TestCase):
    """What Agora writes into a session's inbox: an Ariane line, 200 characters at most (the CHECK of
    `breadcrumbs.line`).
    """

    def test_demande_de_passation(self):
        for qui in ("Clara", LONG, LONG * 3):
            with self.subTest(qui=qui[:10]):
                l = R.line_request(qui=qui, delay_min=15)
                self.assertLessEqual(len(l), ARIANE_LINE_MAX)
                self.assertIn("agora aide passation", l)
                self.assertIn("15 min", l)
                # write for yourself, re-read your last messages; the durable instructions are in the template
                # (help).
                self.assertIn("trou de mémoire", l)
                self.assertIn("derniers messages", l)

    def test_demande_previent_des_sous_agents(self):
        """at the head, before the command, the session's sub-agents are lost (wait), detached ones
        survive (note them), even with a very long requester name.
        """
        for qui in ("Clara", LONG * 3):
            with self.subTest(qui=qui[:10]):
                l = R.line_request(qui=qui, delay_min=15)
                self.assertLessEqual(len(l), ARIANE_LINE_MAX)
                self.assertIn("sous-agents", l)
                self.assertIn("perdus", l)
                self.assertIn("attends", l)
                # detached ones are in the template (help).
                self.assertLess(l.index("sous-agents"), l.index("agora aide passation"))

    def test_delai_decimal(self):
        self.assertIn("7,5 min", R.line_request(qui="Clara", delay_min=7.5))

    def test_relayee(self):
        for nom in ("devops", LONG * 3):
            l = R.line_relayed(successor=nom)
            self.assertLessEqual(len(l), ARIANE_LINE_MAX)
            self.assertIn("arrête-toi", l)

    def test_abandon(self):
        l = R.line_abandonment(raison="x" * 400)
        self.assertLessEqual(len(l), ARIANE_LINE_MAX)
        self.assertIn("continue", l)

    def test_releve_tardive(self):
        l = R.late_successor_line(old_session=LONG * 3)
        self.assertLessEqual(len(l), ARIANE_LINE_MAX)
        self.assertIn("arrête-toi", l)


class Passation(unittest.TestCase):

    def test_plafond_laisse_la_place_de_la_consigne(self):
        self.assertEqual(R.handoff_note_max(32000), 32000 - R.INSTRUCTION_RESERVE)
        self.assertGreaterEqual(R.handoff_note_max(10), 1)

    def test_valide(self):
        self.assertEqual(R.validate_handoff_note("  ## En cours\nX  \n", 100), "## En cours\nX")

    def test_vide(self):
        for t in (None, "", "   \n "):
            with self.assertRaises(RefusDomaine) as e:
                R.validate_handoff_note(t, 100)
            self.assertEqual(e.exception.status, 422)
            self.assertEqual(e.exception.body["error"], "passation_vide")

    def test_trop_longue(self):
        with self.assertRaises(RefusDomaine) as e:
            R.validate_handoff_note("a" * 101, 100)
        self.assertEqual(e.exception.status, 422)
        self.assertEqual(e.exception.body["error"], "champ_invalide")
        self.assertEqual(e.exception.body["fields"][0]["limit"], 100)
        self.assertEqual(e.exception.body["fields"][0]["length"], 101)

    def test_consigne_au_plafond(self):
        """The successor's instruction (handoff at the ceiling, long names, 20 threads with long
        subjects) fits in the ceiling of a brief.
        """
        cm = 32000
        thread_rows = [{"id": i, "sujet": "s" * 200} for i in range(40)]
        # and its living spawned sessions, many with long roles.
        launched_rows = [{"action_id": 100000 + i, "role": "r" * 60} for i in range(20)]
        c = R.consigne(requester=LONG, old_session=LONG, handoff_note="p" * R.handoff_note_max(cm),
                       thread_rows=thread_rows, choix={"modele": "claude-opus-5-5", "raisonnement": "high"},
                       launched_rows=launched_rows)
        self.assertLessEqual(len(c), cm)
        self.assertIn("p" * 100, c)
        self.assertIn("…", c)            # beyond FILS_MAX, the list is abbreviated

    def test_consigne_avec_derniers_messages(self):
        """the last messages of each thread, in the instruction, presented as an excerpt (and how to go
        back), cut at DERNIER_MAX; at most DERNIERS_FILS_MAX threads.
        """
        thread_rows = [{"id": i, "sujet": f"Fil {i}"} for i in range(1, 8)]
        last_ones = {i: [{"id": 100 * i + j, "heure": "21/11 20:00", "auteur": "clara",
                         "texte": ("x" * 2000 if j == 2 else f"message {i}.{j}")}
                        for j in range(3)] for i in range(1, 8)}
        c = R.consigne(requester="Clara", old_session="a#x", handoff_note="## La suite\nY",
                       thread_rows=thread_rows, last_ones=last_ones)
        self.assertIn("Ce n'est qu'un extrait", c)
        self.assertIn("agora lire <fil> -n 10", c)
        self.assertIn("message 1.0", c)
        self.assertIn("[coupé : `agora lire 1 --depuis 101 -n 1`", c)
        self.assertNotIn("x" * (R.LAST_MAX + 1), c)
        self.assertNotIn(f"message {R.LAST_THREADS_MAX + 1}.0", c)  # beyond DERNIERS_FILS_MAX threads
        self.assertNotIn("relis SEULEMENT", c)
        self.assertLess(c.index("Sa passation"), c.index("Ce n'est qu'un extrait"))
        # without excerpt: the former instruction
        self.assertIn("relis SEULEMENT", R.consigne(requester="L", old_session="a", handoff_note="p",
                                                     thread_rows=thread_rows))

    def test_consigne_dit_d_ou_elle_vient(self):
        c = R.consigne(requester="Clara", old_session="sentinel-control-claude#devops",
                       handoff_note="## En cours\nX", thread_rows=[{"id": 88, "sujet": "Agora"}])
        # one header line; the sheet says the role and the transfer.
        self.assertEqual(c.split("\n")[0], "Consigne de relève de "
                         "sentinel-control-claude#devops, demandée par Clara :")
        self.assertNotIn("Tu es la relève", c)
        self.assertNotIn("Dès ta déclaration", c)
        self.assertIn("#88 « Agora »", c)
        self.assertIn("## En cours\nX", c)
        self.assertFalse(c.startswith("-"))   # never a command line option

    def test_consigne_verifier_avant_de_questionner(self):
        """do not ask the human again a question already settled."""
        c = R.consigne(requester="Clara", old_session="a#x", handoff_note="## En cours\nX", thread_rows=[])
        self.assertIn("Avant de poser une question à l'humain, vérifie dans la passation et "
                      "dans les derniers messages du fil qu'il n'y a pas déjà répondu.", c)

    def test_depot_sans_consignes_durables_rappele(self):
        """no refusal, a reminder in the response of the deposit when one of the three continuity
        headings is missing.
        """
        complet = (
            "## Mon rôle et ma posture\n- Pilote\n"
            "## Quand et comment je délègue\n- Par lots bornés\n"
            "## Consignes durables de l'humain\n- x (msg 1)"
        )
        self.assertIsNone(R.reminder_consignes(complet))
        self.assertIn("Consignes durables de l'humain", R.reminder_consignes("## En cours\nX"))
        self.assertIn("Mon rôle et ma posture", R.reminder_consignes("## Consignes durables de l'humain\n- x"))
        self.assertEqual(R.validate_handoff_note("## En cours\nX", 100), "## En cours\nX")

    def test_consigne_demande_le_retour(self):
        """the instruction asks the successor to say, in each of its threads, that it is back: the exact
        line and the command.
        """
        c = R.consigne(requester="clara", old_session="sentinel#devops", handoff_note="P",
                       thread_rows=[{"id": 12, "sujet": "a"}, {"id": 40, "sujet": "b"}])
        self.assertIn(R.line_feedback(old_session="sentinel#devops"), c)
        self.assertIn("agora ecrire 12", c)
        self.assertIn("chacun", c)
        # before the handoff: it is the first thing to do
        self.assertLess(c.index("agora ecrire"), c.index("Sa passation"))

    def test_consigne_dit_de_reprendre_activement(self):
        """after the « prete » line, the successor re-reads little (its last 2 messages, the last 3 of the
        thread), answers, then resumes the « En cours » or says in one line that there is nothing.
        """
        c = R.consigne(requester="clara", old_session="sentinel#devops", handoff_note="P",
                       thread_rows=[{"id": 12, "sujet": "a"}])
        self.assertIn("2 derniers messages", c)
        self.assertIn("3 derniers", c)
        self.assertIn("agora lire <fil> -n 3", c)
        self.assertIn("pas plus loin", c)
        self.assertIn("agora demandes", c)
        self.assertIn("« En cours »", c)
        self.assertIn("en une ligne", c)
        self.assertLess(c.index("Agora attend ce message"), c.index("2 derniers messages"))
        self.assertLess(c.index("2 derniers messages"), c.index("Sa passation"))

    def test_a_annoncer_fils_ouverts_seulement(self):
        """the line « X relayee par Y » is only written in open threads (neither closed nor archived)."""
        thread_rows = [{"id": 1, "state": "ouvert", "archive": False},
                {"id": 2, "state": "ferme", "archive": False},
                {"id": 3, "state": "ouvert", "archive": True},
                {"id": 4, "state": "ouvert", "archive": False}]
        self.assertEqual([f["id"] for f in R.to_announce(thread_rows)], [1, 4])
        self.assertEqual(R.to_announce([]), [])

    def test_transfert_limite_aux_fils_ouverts(self):
        """the transfer does not bring the successor into a closed thread (SQL text, no database opened)."""
        import inspect
        from sentinel_agora.v2.db.identities import sessions as S
        src = inspect.getsource(S._forward) + inspect.getsource(S.relay_on)
        self.assertIn("ouverts_seulement", src)
        self.assertEqual(src.count("state = 'ouvert'"), 3)  # participations, requests, returned threads

    def test_gabarit(self):
        for t in R.TEMPLATE_TITLES:
            self.assertIn(t, R.TEMPLATE)
        self.assertEqual(R.TEMPLATE_TITLES[0], "## Mon rôle et ma posture")
        self.assertEqual(R.TEMPLATE_TITLES[1], "## Quand et comment je délègue")
        self.assertEqual(R.TEMPLATE_TITLES[2], "## Consignes durables de l'humain")


class Lieu(unittest.TestCase):

    def test_dossier_et_depot(self):
        self.assertEqual(R.target_successor(cwd="/home/l/sc/.claude/worktrees/t1", repo="sentinel-control",
                                        parcourir=True),
                         {"dossier": "/home/l/sc/.claude/worktrees/t1", "depot": "sentinel-control"})

    def test_dossier_sans_depot(self):
        self.assertEqual(R.target_successor(cwd="/tmp/x", repo="aucun", parcourir=True),
                         {"dossier": "/tmp/x", "depot": None})

    def test_sans_navigateur_le_depot(self):
        self.assertEqual(R.target_successor(cwd="/home/l/sc", repo="sentinel-control", parcourir=False),
                         {"dossier": None, "depot": "sentinel-control"})

    def test_sans_dossier_le_depot(self):
        self.assertEqual(R.target_successor(cwd=None, repo="nexus", parcourir=True),
                         {"dossier": None, "depot": "nexus"})

    def test_chemin_impropre_le_depot(self):
        self.assertEqual(R.target_successor(cwd="relatif/x", repo="nexus", parcourir=True),
                         {"dossier": None, "depot": "nexus"})

    def test_nulle_part(self):
        for cwd, parcourir in ((None, True), ("/tmp/x", False)):
            with self.assertRaises(RefusDomaine) as e:
                R.target_successor(cwd=cwd, repo="aucun", parcourir=parcourir)
            self.assertEqual(e.exception.body["error"], "relais_sans_lieu")
            self.assertEqual(e.exception.status, 409)


class Modele(unittest.TestCase):
    CAT = [{"id": "claude-opus-5-5"}, {"id": "claude-sonnet-5-5"}, {"id": "zai/GLM-5.3"},
           {"id": "zai/GLM-5.3-Flash"}]

    def test_exact(self):
        self.assertEqual(R.model_successor("claude-opus-5-5", self.CAT), "claude-opus-5-5")

    def test_servi_sans_fournisseur(self):
        """ZCode measures « GLM-5.3 », the catalog declares « zai/GLM-5.3 »."""
        self.assertEqual(R.model_successor("GLM-5.3", self.CAT), "zai/GLM-5.3")

    def test_inconnu_ou_absent(self):
        self.assertIsNone(R.model_successor("gpt-9", self.CAT))
        self.assertIsNone(R.model_successor(None, self.CAT))
        self.assertIsNone(R.model_successor("claude-opus-5-5", []))

    def test_ambigu(self):
        cat = [{"id": "a/M"}, {"id": "b/M"}]
        self.assertIsNone(R.model_successor("M", cat))


class ModeleDemande(unittest.TestCase):
    """(the user's feedback) the successor takes over the model the old one REALLY served (the
    measured model), Claude Code as ZCode, and the reasoning level goes with it
    (`raisonnement_releve`), the ZCode engine no longer has a reason to refuse. Failing a
    measurement, the model of the original spawn; otherwise the default.
    """
    CAT = [{"id": "claude-opus-5-5"}, {"id": "claude-sonnet-5-5"}, {"id": "zai/GLM-5.3"}]

    def test_mesure_d_abord(self):
        self.assertEqual(R.launched_successor_model({"modele": None}, "GLM-5.3", self.CAT),
                         "zai/GLM-5.3")
        self.assertEqual(R.launched_successor_model({}, "claude-sonnet-5-5", self.CAT),
                         "claude-sonnet-5-5")
        self.assertEqual(R.launched_successor_model({"modele": "claude-opus-5-5"}, "claude-sonnet-5-5",
                                               self.CAT), "claude-sonnet-5-5")

    def test_session_hors_agora_modele_mesure(self):
        """Session held outside Agora (unknown spawn): the measured model."""
        self.assertEqual(R.launched_successor_model(None, "GLM-5.3", self.CAT), "zai/GLM-5.3")

    def test_sans_mesure_le_lancement_d_origine(self):
        self.assertEqual(R.launched_successor_model({"modele": "claude-opus-5-5"}, None, self.CAT),
                         "claude-opus-5-5")
        self.assertEqual(R.launched_successor_model({"modele": "claude-opus-5-5"}, "gpt-9", self.CAT),
                         "claude-opus-5-5")

    def test_rien_de_connu_le_defaut(self):
        self.assertIsNone(R.launched_successor_model(None, None, self.CAT))
        self.assertIsNone(R.launched_successor_model({"modele": "gpt-9"}, "gpt-9", self.CAT))


class RaisonnementDemande(unittest.TestCase):
    """the successor's reasoning level: the one the old one served (measured by its connector,
    ZCode), otherwise that of its spawn, otherwise none (the tool's default, chosen by the
    connector).
    """

    def test_mesure_d_abord(self):
        self.assertEqual(R.reasoning_successor("max", {"raisonnement": "high"}), "max")

    def test_sinon_le_lancement(self):
        self.assertEqual(R.reasoning_successor(None, {"raisonnement": "high"}), "high")

    def test_sinon_rien(self):
        self.assertIsNone(R.reasoning_successor(None, None))
        self.assertIsNone(R.reasoning_successor(None, {}))

    def test_mal_forme_ignore(self):
        for v in ("", "a b", "--model", "x" * 41, 3):
            self.assertIsNone(R.reasoning_successor(v, None), v)
            self.assertIsNone(R.reasoning_successor(None, {"raisonnement": v}), v)


class Retour(unittest.TestCase):
    """the successor says it is back: Agora sees it at its first message in a thread after the
    transfer (`retour_le`), and the human sees a mute successor after the declaration delay.
    """
    FAIT_LE = "2026-10-09T12:00:00.000000Z"

    def test_attendue(self):
        v = R.feedback({"etat": R.DONE, "fait_le": self.FAIT_LE, "retour_le": None},
                     NOW + timedelta(minutes=5), 15)
        self.assertEqual(v["etat"], "attendu")
        self.assertEqual(v["echeance"], "2026-10-09T12:15:00.000000Z")
        self.assertIsNone(v["le"])

    def test_revenue(self):
        v = R.feedback({"etat": R.DONE, "fait_le": self.FAIT_LE,
                      "retour_le": "2026-10-09T12:00:40.000000Z"}, NOW + timedelta(hours=2), 15)
        self.assertEqual(v, {"etat": "revenue", "le": "2026-10-09T12:00:40.000000Z",
                             "echeance": None})

    def test_muette_apres_le_delai(self):
        v = R.feedback({"etat": R.DONE, "fait_le": self.FAIT_LE, "retour_le": None},
                     NOW + timedelta(minutes=16), 15)
        self.assertEqual(v["etat"], "muette")

    def test_pas_de_retour_hors_fait(self):
        for etat in (R.HANDOFF_NOTE, R.LAUNCH, R.ABANDONED):
            self.assertIsNone(R.feedback({"etat": etat, "fait_le": None, "retour_le": None}, NOW, 15))

    def test_ligne_de_retour_courte(self):
        l = R.line_feedback(old_session=LONG + LONG)
        self.assertTrue(l.startswith("Relève de "))
        self.assertIn("passation reçue, je reprends", l)
        self.assertLessEqual(len(l), 200)


class Role(unittest.TestCase):

    def test_le_sien(self):
        self.assertEqual(R.role_successor(" devops ", "kabu"), "devops")

    def test_sans_role(self):
        self.assertEqual(R.role_successor(None, "kabu"), "relève kabu")
        self.assertEqual(R.role_successor("  ", "kabu"), "relève kabu")


class Echeances(unittest.TestCase):

    def test_echeance(self):
        self.assertEqual(R.due_at(NOW, 15), NOW + timedelta(minutes=15))

    def test_echu(self):
        e = NOW + timedelta(minutes=15)
        self.assertIsNone(R.overdue(R.HANDOFF_NOTE, e, NOW))
        self.assertIsNone(R.overdue(R.HANDOFF_NOTE, e, e))
        self.assertIn("passation", R.overdue(R.HANDOFF_NOTE, e, e + timedelta(seconds=1), 15))
        self.assertIn("relève", R.overdue(R.LAUNCH, e, e + timedelta(seconds=1), 15))
        self.assertIsNone(R.overdue(R.DONE, e, e + timedelta(days=1)))
        self.assertIsNone(R.overdue(R.ABANDONED, e, e + timedelta(days=1)))
        self.assertIsNone(R.overdue(R.HANDOFF_NOTE, None, NOW))


class Fin(unittest.TestCase):

    def test_lancee_par_agora_terminee(self):
        self.assertEqual(R.decision_end(dl.ModeEnd(dl.PROCESSUS, via="lancement")), "terminer")

    def test_processus_mort_fermee(self):
        self.assertEqual(R.decision_end(dl.ModeEnd(dl.AGORA_ONLY, raison="x")), "fermer")

    def test_terminal_ou_appli_marquee(self):
        """A session not spawned by Agora (terminal, app, Remote Control) is not stopped, even if its
        machine knows how to find it.
        """
        for m in (dl.ModeEnd(dl.PROCESSUS, via="cle"), dl.ModeEnd(dl.PROCESSUS, via="pid"),
                  dl.ModeEnd(dl.NO, code="pas_lancee", raison="x"),
                  dl.ModeEnd(dl.NO, code="actions_coupees", raison="x")):
            with self.subTest(m=m):
                self.assertEqual(R.decision_end(m), "marquer")


class Declenchement(unittest.TestCase):

    def test_ouverte_sans_relais(self):
        R.check_declenchement(session_terminated=False, handoff_active=None)

    def test_terminee(self):
        with self.assertRaises(RefusDomaine) as e:
            R.check_declenchement(session_terminated=True, handoff_active=None)
        self.assertEqual((e.exception.status, e.exception.body["error"]), (409, "session_close"))

    def test_un_seul_a_la_fois(self):
        with self.assertRaises(RefusDomaine) as e:
            R.check_declenchement(session_terminated=False,
                                     handoff_active={"id": 4, "etat": R.HANDOFF_NOTE})
        self.assertEqual((e.exception.status, e.exception.body["error"]), (409, "relais_en_cours"))
        self.assertEqual(e.exception.body["relais"], 4)


class Depot(unittest.TestCase):

    def test_attendue(self):
        R.check_repository({"id": 1, "etat": R.HANDOFF_NOTE})

    def test_aucun_relais(self):
        with self.assertRaises(RefusDomaine) as e:
            R.check_repository(None)
        self.assertEqual((e.exception.status, e.exception.body["error"]), (404, "pas_de_relais"))

    def test_deja_deposee(self):
        with self.assertRaises(RefusDomaine) as e:
            R.check_repository({"id": 1, "etat": R.LAUNCH})
        self.assertEqual((e.exception.status, e.exception.body["error"]), (409, "passation_deposee"))


class Rattachement(unittest.TestCase):

    def test_meme_agent(self):
        self.assertIsNone(R.check_rattachement(agent_old=3, agent_successor=3))

    def test_autre_agent(self):
        """The successor's repository is not that of the old one: its threads do not pass (the
        participations carry the agent).
        """
        self.assertIn("autre agent", R.check_rattachement(agent_old=3, agent_successor=9))


class Profondeur(unittest.TestCase):

    def test_releve_d_une_session_non_lancee(self):
        """The successor of a terminal keeps the right to spawn: it counts as not spawned."""
        p = {"profondeur": 1, "parametres": {"relais": 7, "profondeur_heritee": None}}
        self.assertIsNone(R.launch_for_depth(p))
        self.assertEqual(dl.profondeur(R.launch_for_depth(p)), 1)

    def test_releve_d_une_session_lancee(self):
        p = {"profondeur": 1, "parametres": {"relais": 7, "profondeur_heritee": 1}}
        self.assertEqual(dl.profondeur(R.launch_for_depth(p)), 2)

    def test_lancement_ordinaire(self):
        p = {"profondeur": 1, "parametres": {}}
        self.assertIs(R.launch_for_depth(p), p)
        self.assertIsNone(R.launch_for_depth(None))


class Vue(unittest.TestCase):

    def test_vue(self):
        row = {"id": 5, "session_id": 10, "etat": R.DONE, "raison": None,
               "passation_longueur": 120, "releve_session": 11, "action_id": 70,
               "fin_mode": "marquee", "demandeur_handle": "clara@sentinel",
               "demande_le": "2026-10-09T12:00:00Z", "echeance": None,
               "depose_le": "2026-10-09T12:05:00Z", "fait_le": "2026-10-09T12:07:00Z",
               "abandonne_le": None, "vu_le": None}
        v = R.vue(row, names={10: "a#devops", 11: "a#devops2"})
        self.assertEqual(v["etat"], "fait")
        self.assertTrue(v["passation"])
        self.assertEqual(v["releve"], {"id": 11, "nom": "a#devops2"})
        self.assertEqual(v["ancienne"], {"id": 10, "nom": "a#devops"})
        self.assertEqual(v["fin_mode"], "marquee")
        self.assertNotIn("texte", v)       # the handoff is read separately
        self.assertIsNone(v["retour"])     # without a clock, no computed return

    def test_vue_avec_retour(self):
        row = {"id": 5, "session_id": 10, "etat": R.DONE, "passation_longueur": 3,
               "releve_session": 11, "fait_le": "2026-10-09T12:00:00.000000Z", "retour_le": None}
        v = R.vue(row, names={}, now=NOW + timedelta(minutes=20), delai_retour_min=15)
        self.assertEqual(v["retour"]["etat"], "muette")

    def test_vue_sans_passation(self):
        v = R.vue({"id": 5, "session_id": 10, "etat": R.HANDOFF_NOTE, "passation_longueur": None},
                  names={})
        self.assertFalse(v["passation"])
        self.assertIsNone(v["releve"])


class LigneDuFil(unittest.TestCase):

    def test_relayee(self):
        self.assertEqual(ev.texte("invitation", {"par": "relais", "ancienne": "x#devops",
                                                 "releve": "x#kabu"}),
                         "x#devops handed off to x#kabu (handoff)")

    def test_invitation_inchangee(self):
        self.assertEqual(ev.texte("invitation", {"invite": "a", "qui": "b"}), "a invited by b")


class Droits(unittest.TestCase):

    def g(self, kind, lineage_chain=(), cible=10, launch=None):
        return dl.kinds_end(kind=kind, lineage_chain=lineage_chain, session_target=cible, launch=launch)

    def test_humain_operateur(self):
        self.assertTrue(policy.can("relayer", self.g("humain")))
        self.assertTrue(policy.can("relayer", self.g("operateur")))

    def test_soi_et_lanceur(self):
        self.assertTrue(policy.can("relayer", self.g("agent", lineage_chain={10})))
        self.assertTrue(policy.can("relayer", self.g("agent", lineage_chain={4},
                                                     launch={"demandeur_session": 4})))

    def test_autre_agent(self):
        self.assertFalse(policy.can("relayer", self.g("agent", lineage_chain={4})))


class Schema(unittest.TestCase):

    def test_version(self):
        self.assertEqual(schema.VERSION, 100)  # v75 follows v74, v76 follows v75, v77 follows v76, v78 follows v77, v79 follows v78, v80 follows v79; v81 (for whom); v85 (creator_absent, "without me"); v86 (the attached video); v87 (the attached audio); v88 ("said by" a named human); v89 (automatic handoff); v90 (enrollment account); v91 (the ⏳ line); v92 (e-mail address); v93 (passkeys); v94 (the human without a machine); v95 (the code gateway), v96 (its history); v97 (its presence); v98 (pinned documents); v100 (the place of shortcuts)

    def test_bloc_v53(self):
        """the measured reasoning level, a column of `sessions` (ALTER, one statement), bounded like the
        domain.
        """
        from sentinel_agora.v2.db.capabilities import schema as cs
        sql = "\n".join(cs.SQL_V53)
        self.assertIn("ALTER TABLE sessions ADD COLUMN raisonnement TEXT", sql)
        self.assertIn("length(raisonnement) BETWEEN 1 AND 40", sql)
        self.assertTrue(schema.full_sql_v53().endswith("".join(x + ";\n" for x in cs.SQL_V53)))

    def test_bloc_v52(self):
        sql = "\n".join(rdb.SQL_V52)
        self.assertIn("CREATE TABLE relais", sql)
        self.assertIn("ux_relais_actif", sql)
        self.assertIn("WHERE etat IN ('passation', 'lancement')", sql)
        for e in R.STATES:
            self.assertIn(f"'{e}'", sql)
        self.assertIn(f"length(passation) <= {R.HANDOFF_NOTE_MAX_BASE}", sql)
        self.assertIn("relais", rdb.TABLES_V52)

    def test_forme_complete(self):
        self.assertIn("".join(s + ";\n" for s in rdb.SQL_V52), schema.full_sql())
        self.assertIn("relais", schema.TABLES)


class Configuration(unittest.TestCase):

    def test_defauts(self):
        c = Config()
        self.assertEqual(c.relais.delai_passation_min, 15)
        self.assertEqual(c.relais.delai_releve_min, 15)

    def test_plafond_en_base_couvre_la_config(self):
        """The database CHECK bounds the handoff above the ceiling served by the default configuration."""
        self.assertGreaterEqual(R.HANDOFF_NOTE_MAX_BASE, R.handoff_note_max(Config().messages.content_max))


class Grammaire(unittest.TestCase):

    @classmethod
    def setUpClass(cls):
        g = json.loads((Path(__file__).resolve().parents[2] / "connector" / "grammaire.json")
                       .read_text(encoding="utf-8"))
        cls.cmd = {c["nom"]: c for c in g["commandes"]}

    def test_passation(self):
        c = self.cmd["passation"]
        self.assertEqual(c["texte"], "requis")
        self.assertTrue(c["ecrit"])
        for t in R.TEMPLATE_TITLES:
            self.assertIn(t, c["exemple"])
        # the rule of each heading, where the template is shown.
        self.assertIn("Copy this heading faithfully from one relay to the next",
                      c["exemple"])
        self.assertIn("without restating the specification", c["exemple"])

    def test_relais(self):
        c = self.cmd["relais"]
        self.assertTrue(c["ecrit"])
        self.assertEqual([a["nom"] for a in c["args"]], ["session"])


if __name__ == "__main__":
    unittest.main()
