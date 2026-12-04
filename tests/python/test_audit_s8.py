"""The leftovers of the multi-user work (part S8 of the v41 audit). PURE tests: neither server
nor database.

- Carried over from S1 (D1): erasing a message is reserved to its author, the owner of the
  agent (or of the human row) that wrote it; another participant, or another user's operator,
  receives 403 `pas_auteur` (`services/messages.decider_effacement`).
- Carried over from S5: a text composed for a reader names someone else's agent by its name,
  without its machine (`db/delivery/views.emetteur_vu`, Ariane and welcome sheet); the "pour"
  of an inbox message too (`vues.pour_vu`).
- M9: no more hardcoded first name. The `louis_*` wire fields become `human_*`, the former
  name is still accepted on reading; no string of the code (outside docstrings and comments)
  contains the former first name.
- m16: no more `broadcast` in the models; `refuser_broadcast` keeps its clear refusal, an
  unknown type is an invalid field.
- m15: dead code removed; `thread_steps` probed by /v2/health.
- Carried over from S9: `db/connector_delivery.servable`, without a caller, removed.
- The grammar: `question-louis` stays a hidden alias (`agora aide question-louis` works),
  absent from the welcome sheet.

  ~/projects/perso/agora/.venv/bin/python \\
      -m unittest discover -s tests/python -p test_audit_s8.py
"""

import ast
import builtins
import sys
import unittest
from pathlib import Path

ICI = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ICI))

from sentinel_agora.v2 import grammar as gram  # noqa: E402
from sentinel_agora.v2 import selfdoc  # noqa: E402
from sentinel_agora.v2.db import connector_delivery as ldb  # noqa: E402
from sentinel_agora.v2.db import schema  # noqa: E402
from sentinel_agora.v2.db.delivery import views as dvues  # noqa: E402
from sentinel_agora.v2.db.people import organizations as odb  # noqa: E402
from sentinel_agora.v2.domain import events  # noqa: E402
from sentinel_agora.v2.domain import thread_rules  # noqa: E402
from sentinel_agora.v2.domain.thread_row import Thread  # noqa: E402
from sentinel_agora.v2.domain.refus import RefusDomaine  # noqa: E402
from sentinel_agora.v2.routes import threads as rthreads  # noqa: E402
from sentinel_agora.v2.routes.ui import operations as ui_gestes  # noqa: E402
from sentinel_agora.v2.services import messages as smsg  # noqa: E402
from sentinel_agora.v2.services import metrics as smes  # noqa: E402
from sentinel_agora.v2.services import ui as sui  # noqa: E402
from sentinel_agora.v2.services import thread_views  # noqa: E402

A, B = 1, 2
FIL = Thread(id=12, state="ouvert", type="ferme", created_by=7, closed_reason=None,
          closed_at=None)


def _code(fn, *a, **k):
    try:
        fn(*a, **k)
    except RefusDomaine as e:
        return e.status, e.body["error"]
    return None


# -- carried over from S1: erasing a message (D1) ---------------------------------------------


class Effacement(unittest.TestCase):

    def test_l_auteur_efface(self):
        self.assertIsNone(_code(smsg.decide_erasure, A, A, FIL, 5))

    def test_un_autre_proprietaire_ne_peut_pas(self):
        self.assertEqual(_code(smsg.decide_erasure, B, A, FIL, 5), (403, "pas_auteur"))

    def test_message_sans_auteur_personne(self):
        # A system line has no author: nobody erases it.
        self.assertEqual(_code(smsg.decide_erasure, A, None, FIL, 5), (403, "pas_auteur"))

    def test_appelant_sans_utilisateur(self):
        self.assertEqual(_code(smsg.decide_erasure, None, A, FIL, 5), (403, "pas_auteur"))


# -- carried over from S5: name@machine only at home ------------------------------------------


class EmetteurVu(unittest.TestCase):

    def test_a_soi_le_handle(self):
        self.assertEqual(dvues.sender_seen("nexus-claude", "alien", A, A), "nexus-claude@alien")

    def test_d_autrui_le_nom_seul(self):
        self.assertEqual(dvues.sender_seen("nexus-claude", "alien", A, B), "nexus-claude")

    def test_proprietaire_inconnu_le_nom_seul(self):
        self.assertEqual(dvues.sender_seen("nexus-claude", "alien", None, A), "nexus-claude")
        self.assertEqual(dvues.sender_seen("nexus-claude", "alien", A, None), "nexus-claude")


class PourVu(unittest.TestCase):
    POUR = {"pour_agent": 9, "pour_name": "lien-claude", "pour_type": "claude",
            "pour_repo": "lien", "pour_machine": "alien", "pour_session": None,
            "pour_owner": A}

    def test_a_soi_inchange(self):
        v = dvues.for_seen(self.POUR, A)
        self.assertEqual(v["handle"], "lien-claude@alien")
        self.assertEqual(v["machine"], "alien")
        self.assertNotIn("externe", v)

    def test_d_autrui_sans_machine(self):
        v = dvues.for_seen(self.POUR, B)
        self.assertIsNone(v["handle"])
        self.assertIsNone(v["machine"])
        self.assertIsNone(v["repo"])
        self.assertEqual(v["name"], "lien-claude")
        self.assertTrue(v["externe"])


# -- M9: `human_*` (the former name is no longer accepted) ------------------------------------


class ChampsHumains(unittest.TestCase):

    def test_creation_citation(self):
        b = rthreads.CreateBody(subject="Sujet", human_quote="mot")
        self.assertEqual(b.human_quote, "mot")

    def test_mandat_a_la_creation(self):
        self.assertEqual(rthreads.MandateIn(human_spoke_at="10:00").human_spoke_at, "10:00")

    def test_prise_de_mandat(self):
        b = rthreads.MandateBody(line="x", human_spoke_at="10:00")
        self.assertEqual(b.human_spoke_at, "10:00")

    def test_decision(self):
        self.assertTrue(rthreads.DecisionBody(text="x", said_by_human=True).said_by_human)

    def test_anciens_noms_refuses(self):
        for modele, args in ((rthreads.CreateBody, {"subject": "S", "louis_quote": "m"}),
                             (rthreads.MandateIn, {"louis_spoke_at": "10:00"}),
                             (rthreads.MandateBody, {"line": "x", "louis_spoke_at": "10:00"}),
                             (rthreads.DecisionBody, {"text": "x", "said_by_louis": True})):
            with self.subTest(modele=modele.__name__):
                with self.assertRaises(Exception):
                    modele(**args)

    def test_vue_d_une_decision(self):
        d = {"id": 1, "kind": "decision", "text": "x", "said_by_human": 1, "author_agent": None,
             "session_id": None, "message_id": None, "created_at": "t"}
        v = thread_views.decision_view(d, set())
        self.assertTrue(v["said_by_human"])
        self.assertNotIn("said_by_louis", v)

    def test_mandat_sous_le_nom_generique(self):
        # the former name of older rows is migrated in v88.
        base = {"qui": "a@b", "avant": None, "ligne": "go"}
        self.assertIn("10:00", events.texte("mandat", {**base, "human_a_parle": "10:00"}))

    def test_compactage_voie_humaine(self):
        self.assertEqual(smes.HUMAN_LANE, "humain")
        self.assertEqual(smes.LANE_DAEMON, "couche")


def _sql_v88(v: str) -> bool:
    """The SQL of the 87 -> 88 migration, which renames the former names."""
    return v.startswith(("UPDATE messages SET event_data", "UPDATE actions SET parametres",
                         "SELECT count(*) FROM messages WHERE event_data",
                         "SELECT count(*) FROM actions WHERE parametres"))


class AucunPrenomEnDur(unittest.TestCase):
    """The lexicon: "no first name or username hardcoded in the code". The strings of the Python
    code (error messages, help, rendered texts) name nobody; docstrings and comments (the history
    of decisions) are not rendered strings.
    """

    # The columns from before v36 (original schema and migrations, below) and `louis_quote`, named
    # alone by migration v35; the former names of the data (`mandat` event, compaction requests)
    # now only live in the SQL of migration v88, which renames them.
    ALIAS = {"louis_quote"}

    def test_aucune_chaine_ne_dit_louis(self):
        trouves = []
        for f in sorted((ICI / "sentinel_agora").rglob("*.py")):
            # a single traversal of the tree, read twice.
            noeuds = list(ast.walk(ast.parse(f.read_text(encoding="utf-8"))))
            docs = set()
            for n in noeuds:
                if isinstance(n, (ast.Module, ast.ClassDef, ast.FunctionDef,
                                  ast.AsyncFunctionDef)) and n.body:
                    premier = n.body[0]
                    if isinstance(premier, ast.Expr) and isinstance(premier.value, ast.Constant):
                        docs.add(id(premier.value))
            for n in noeuds:
                if (isinstance(n, ast.Constant) and isinstance(n.value, str)
                        and id(n) not in docs
                        and ("louis" in n.value.lower() or "sentinel-claude" in n.value.lower())
                        and n.value not in self.ALIAS
                        # The original schema and the migrations name the columns from before v36.
                        and "RENAME COLUMN" not in n.value
                        and "CREATE TABLE" not in n.value
                        and not _sql_v88(n.value)):
                    trouves.append(f"{f.relative_to(ICI)}:{n.lineno}: {n.value[:60]!r}")
        self.assertEqual(trouves, [])


# -- AST guard against any NameError (missing import) and replacer() --------------------------


class AucunNomNonDefini(unittest.IsolatedAsyncioTestCase):

    BUILTINS = set(dir(builtins)) | {
        "__file__", "__name__", "__package__", "__doc__", "__spec__", "__annotations__",
    }

    def test_aucun_nom_global_non_lie_dans_sentinel_agora(self):
        manquants = []
        for f in sorted((ICI / "sentinel_agora").rglob("*.py")):
            arbre = ast.parse(f.read_text(encoding="utf-8"), filename=str(f))
            noeuds = list(ast.walk(arbre))
            lies = set(self.BUILTINS)
            for n in noeuds:
                if isinstance(n, (ast.FunctionDef, ast.AsyncFunctionDef, ast.ClassDef)):
                    lies.add(n.name)
                elif isinstance(n, (ast.Import, ast.ImportFrom)):
                    for alias in n.names:
                        lies.add(alias.asname or alias.name.split(".")[0])
                elif isinstance(n, ast.Name) and isinstance(n.ctx, (ast.Store, ast.Del)):
                    lies.add(n.id)
                elif isinstance(n, ast.arg):
                    lies.add(n.arg)
                elif isinstance(n, ast.ExceptHandler) and n.name:
                    lies.add(n.name)
                elif isinstance(n, (ast.MatchAs, ast.MatchStar)) and getattr(n, "name", None):
                    lies.add(n.name)
            for n in noeuds:
                if isinstance(n, ast.Name) and isinstance(n.ctx, ast.Load) and n.id not in lies:
                    manquants.append(f"{f.relative_to(ICI)}:{n.lineno}: {n.id}")
        self.assertEqual(manquants, [])

    async def test_remplacer_document_resout_la_lignee_inter_outils(self):
        from types import SimpleNamespace
        from unittest.mock import AsyncMock, patch
        from sentinel_agora.v2.actor import Actor
        from sentinel_agora.v2.domain.participant import Participant
        from sentinel_agora.v2.services import documents as sdocs

        doc_v1 = {
            "id": 944, "thread_id": 12, "title": "Spec", "content": "v1",
            "created_by": 10, "created_session": 400, "travail_id": 77, "archive_le": None,
        }
        doc_v2 = {**doc_v1, "content": "v2", "version": 2}
        acteur = Actor(kind="agent", agent_id=20, session_id=401, handle="nexus-zcode@sentinel")
        me = Participant(agent_id=20, session_id=None, role="membre")
        cfg = SimpleNamespace(pieces=SimpleNamespace(regroupement_s=300))

        with (
            patch.object(sdocs.thread_actions, "kinds_of", AsyncMock(return_value={"participant"})),
            patch.object(sdocs, "fetch", AsyncMock(side_effect=[doc_v1, doc_v2])),
            patch.object(sdocs.identities, "lineage", AsyncMock(return_value={400, 401})),
            patch.object(sdocs.ddeck, "body_of", AsyncMock(return_value={"id": 88, "version": 1})),
            patch.object(sdocs.ddb, "replace", AsyncMock(return_value=(2, 999, False))),
        ):
            res = await sdocs.replace(object(), cfg, acteur, FIL, me, 944, None, "v2")
        self.assertEqual(res["version"], 2)
        self.assertFalse(res["inchange"])


# -- m16: the broadcast -----------------------------------------------------------------------


class Broadcast(unittest.TestCase):

    def test_refus_clair_garde(self):
        self.assertEqual(_code(thread_rules.reject_kind, "broadcast"),
                         (422, "broadcast_supprime"))

    def test_type_inconnu_champ_invalide(self):
        self.assertEqual(_code(thread_rules.reject_kind, "diffusion"), (422, "champ_invalide"))

    def test_ferme_et_rien_passent(self):
        self.assertIsNone(_code(thread_rules.reject_kind, "ferme"))
        self.assertIsNone(_code(thread_rules.reject_kind, None))

    def test_les_modeles_ne_nomment_plus_broadcast(self):
        for modele in (rthreads.CreateBody, ui_gestes.UiThreadBody):
            with self.subTest(modele=modele.__name__):
                self.assertNotIn("broadcast", str(modele.model_fields["type"].annotation))
                # The clear refusal still goes through: the model lets the value come.
                modele(subject="Sujet", type="broadcast")


# -- m15 and carried over from S9: dead code ---------------------------------------------------


class CodeMort(unittest.TestCase):

    def test_retire(self):
        for module, nom in ((ldb, "servable"), (sui, "quotas_comptes"),
                            (sui, "historique_quotas"), (odb, "membre_d_equipe"),
                            (events, "serialiser")):
            with self.subTest(nom=nom):
                self.assertFalse(hasattr(module, nom))

    def test_thread_steps_sondee(self):
        self.assertIn("thread_steps", schema.TABLES)


# -- the grammar: no more alias named after a person -------------------------------------------


class Grammaire(unittest.TestCase):

    def test_absent_de_la_fiche(self):
        self.assertNotIn("question-louis", selfdoc.main_commands())
        # The canonical English name is served; the French one stays an alias.
        self.assertIs(gram.command_named("ask"), gram.command_named("question"))
        q = gram.command_named("ask")
        self.assertEqual(q.alias, "question")
        self.assertIn("agora ask ", gram.synopsis_court(q))
        self.assertNotIn("agora question ", gram.synopsis_court(q))

    def test_retire_de_la_table(self):
        noms = [c["nom"] for c in gram.GRAMMAR["commandes"]]
        self.assertNotIn("question-louis", noms)

    def test_aucun_texte_de_la_grammaire_ne_nomme_louis(self):
        import json as _json
        self.assertNotIn("louis", _json.dumps(gram.GRAMMAR, ensure_ascii=False).lower())

    def test_aucune_option_ne_nomme_louis(self):
        for c in gram.GRAMMAR["commandes"]:
            for o in c.get("opts", ()):
                with self.subTest(cmd=c["nom"], opt=o["nom"]):
                    self.assertNotIn("louis", o["nom"])
                    self.assertNotIn("louis", o["drapeaux"][-1])
                    self.assertNotIn("Louis", o.get("aide", ""))
                    self.assertNotIn("broadcast", o["nom"])
            self.assertNotIn("Louis", c["resume"])


if __name__ == "__main__":
    unittest.main()
