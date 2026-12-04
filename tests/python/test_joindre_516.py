"""An agent attaches a file to a thread (`agora joindre <fil> <path>`), with the rules of the
human's deposit. Neither database nor server.

- **Guards**: those of a session's write (`decider_ecriture`): non-participant 403, archived
  thread, closed thread 409.
- **Connector / server agreement**: the shared contract
  (`connector/internal/operations/testdata/contrat_joindre.json`, which the Go test of the gesture
  also checks) is accepted by the route: method, path, query parameters (once, a field absent
  from `MesureIn` got all measurements rejected); the accompanying text goes through
  `PostBody`; the response carries the fields the connector reads.

    ~/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_joindre_516.py
"""

import json
import sys
import unittest
from pathlib import Path

ICI = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ICI))

from sentinel_agora.v2.compat import routes as v3
from sentinel_agora.v2 import grammar as gram  # noqa: E402
from sentinel_agora.v2.actor import Actor  # noqa: E402
from sentinel_agora.v2.domain import attachments as P  # noqa: E402
from sentinel_agora.v2.domain.thread_row import Thread  # noqa: E402
from sentinel_agora.v2.domain.message import Message  # noqa: E402
from sentinel_agora.v2.errors import AgoraError  # noqa: E402
from sentinel_agora.v2.domain.refus import RefusDomaine  # noqa: E402
from sentinel_agora.v2.routes import messages as rmsg  # noqa: E402
from sentinel_agora.v2.routes import attachments as rpieces  # noqa: E402
from sentinel_agora.v2.services import messages as smsg  # noqa: E402

CONTRAT = ICI / "connector" / "internal" / "operations" / "testdata" / "contrat_joindre.json"


def contrat() -> dict:
    return json.loads(CONTRAT.read_text(encoding="utf-8"))


def served(chemin: str, methode: str):
    """The new route and query names behind a route the connector calls."""
    rule = next(r for r in v3.RULES if r.method == methode and r.old_path == chemin)
    return rule.new_path, {old: new for old, (new, _) in rule.query.items()}


def route(chemin: str, methode: str):
    path, _ = served(chemin, methode)
    for r in rpieces.router.routes:
        if r.path == path and methode in r.methods:
            return r
    return None


AGENT = Actor("agent", 7, 61, "incubator-claude@sentinel", None)


class GardesDuDepotAgent(unittest.TestCase):
    """The guards of a writing session, taken as is."""

    def thread_row(self, state="ouvert"):
        return Thread(id=88, type="ferme", state=state, closed_reason="conclu")

    def test_participant_ecrit(self):
        smsg.decide_write(AGENT, {"agent", "participant"}, self.thread_row())

    def test_non_participant_refuse(self):
        with self.assertRaises((AgoraError, RefusDomaine)) as e:
            smsg.decide_write(AGENT, {"agent"}, self.thread_row())
        self.assertEqual(e.exception.status, 403)

    def test_fil_ferme_refuse(self):
        with self.assertRaises((AgoraError, RefusDomaine)) as e:
            smsg.decide_write(AGENT, {"agent", "participant"}, self.thread_row("ferme"))
        self.assertEqual((e.exception.status, e.exception.body["error"]), (409, "fil_ferme"))

    def test_fil_archive_refuse(self):
        with self.assertRaises((AgoraError, RefusDomaine)):
            smsg.decide_write(AGENT, {"agent", "participant"}, self.thread_row("archive"))


class AccordConnecteurServeur(unittest.TestCase):
    """What the connector sends, the route accepts; what it reads, the route returns."""

    def test_la_route_du_depot_existe_au_nom_d_une_session(self):
        c = contrat()["depot"]
        r = route(c["chemin_route"], c["methode"])
        self.assertIsNotNone(r, f"{c['methode']} {c['chemin_route']} absente")
        deps = {d.call.__name__ for d in r.dependant.dependencies}
        self.assertIn("require_session", deps)

    def test_chaque_parametre_envoye_est_accepte(self):
        c = contrat()["depot"]
        r = route(c["chemin_route"], c["methode"])
        acceptes = {q.alias for q in r.dependant.query_params}
        names = served(c["chemin_route"], c["methode"])[1]
        for cle in c["query"]:
            self.assertIn(names.get(cle, cle), acceptes, f"?{cle}= envoye par le connecteur, inconnu de la route")

    def test_le_corps_est_brut_sans_modele(self):
        # The file goes as is; a body model would get it refused (422).
        c = contrat()["depot"]
        r = route(c["chemin_route"], c["methode"])
        self.assertIsNone(r.body_field)
        self.assertEqual(c["content_type"], "application/octet-stream")

    def test_le_nom_envoye_tient_dans_la_borne_de_la_route(self):
        c = contrat()["depot"]
        r = route(c["chemin_route"], c["methode"])
        q = {p.alias: p for p in r.dependant.query_params}["name"]
        bornes = [getattr(m, "max_length", None) for m in q.field_info.metadata]
        self.assertIn(500, bornes)
        self.assertLessEqual(len(c["query"]["nom"]), 500)

    def test_le_texte_qui_accompagne_passe_le_modele_du_message(self):
        c = contrat()["message"]
        self.assertEqual(c["methode"], "POST")
        self.assertTrue(c["chemin"].split("?")[0].endswith("/messages"))
        corps = rmsg.PostBody.model_validate(c["corps"])
        self.assertEqual(corps.content, c["corps"]["content"])

    def test_la_reponse_porte_ce_que_le_connecteur_lit(self):
        c = contrat()
        p = c["reponse_depot"]["piece"]
        ligne = {"id": c["reponse_depot"]["message"]["id"], "thread_id": 88, "kind": "message",
                 "content": P.carrier_text(p["nom"], p["taille"], p["type"], thread=88,
                                            piece_id=p["id"]),
                 "summary": None, "reply_to": None, "reply_to_defaulted": 0,
                 "created_at": "2026-10-09T12:00:00Z", "deleted_at": None, "deleted_by": None,
                 "deleted_reason": None, "evidence": None, "secret_like": None, "options": None,
                 "recommandee": None, "event": None, "piece_id": p["id"],
                 "piece_nom": p["nom"], "piece_type": p["type"], "piece_taille": p["taille"]}
        vue = Message.depuis_row(ligne).vue()
        for cle in c["lu_par_le_connecteur"]["piece"]:
            self.assertIn(cle, vue["piece"])
        for cle in c["lu_par_le_connecteur"]["message"]:
            self.assertIn(cle, vue)
        self.assertEqual(vue["content"], c["reponse_depot"]["message"]["content"])


class CommandeDansLaGrammaire(unittest.TestCase):

    def test_joindre_dans_documents(self):
        cmd = {c["nom"]: c for c in gram.GRAMMAR["commandes"]}["joindre"]
        self.assertEqual(cmd["famille"], "Documents")
        self.assertEqual([a["nom"] for a in cmd["args"]], ["fil", "chemin"])
        self.assertEqual(cmd["texte"], "facultatif")
        self.assertTrue(cmd["ecrit"])
        # --affichage ligne|grand.
        self.assertEqual({o["nom"] for o in cmd["opts"]},
                         {"nom", "secret_ok", "fichier", "affichage"})

    def test_les_regles_disent_joindre(self):
        regles = (ICI / "sentinel_agora" / "v2" / "rules.md").read_text(encoding="utf-8")
        self.assertIn("agora ecrire <fil> --fichier <chemin>", regles)


if __name__ == "__main__":
    unittest.main()
