"""The open question, without invented options. Neither server, nor network, nor database:

- a question (`request.question`) without options passes and stays without options; the
  reminder no longer blames it for lacking options: a neutral `question_ouverte` line repeats
  the rule (rare: otherwise, options);
- `recommandee` without options remains refused;
- the line of its answer does not say « Aucun choix ».
"""

import asyncio
import sys
import unittest
from pathlib import Path
from unittest import mock

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.routes import messages as mroutes  # noqa: E402,F401 breaks the cycle
from sentinel_agora.v2.routes.requests import RequestSpec as RequestModel  # noqa: E402
from types import SimpleNamespace  # noqa: E402
from sentinel_agora.v2.compat import routes as v3  # noqa: E402
from sentinel_agora.v2.services.requests import question as q  # noqa: E402
from sentinel_agora.v2.services.requests.operations import reply_sentence  # noqa: E402
from sentinel_agora.v2.errors import AgoraError  # noqa: E402


def RequestSpec(**fields):
    """The `request` block as the services read it: the body of the contract, stored names."""
    stored = v3.stored_request("POST", "/api/v3/threads/{thread_id}/messages",
                               {"request": RequestModel(**fields).model_dump()})
    return SimpleNamespace(**stored["request"])

LONG = "Le problème : la vue ne dit pas d'où vient la panne ; ce que ça change : on cherche à l'aveugle."
HUMAIN = {"name": "clara", "machine": "agora", "agent_id": 1}


def rappel(options, content, open_one):
    with mock.patch.object(q.identities, "first_human", mock.AsyncMock(return_value=HUMAIN)):
        return asyncio.run(q.poor_question_reminder(None, [1], options, content, open_one=open_one))


class QuestionOuverte(unittest.TestCase):
    def test_acceptee_sans_options(self):
        self.assertEqual(q.check_question(RequestSpec(question=True)), (None, None))

    def test_reco_seule_refusee(self):
        with self.assertRaises(AgoraError):
            q.check_question(RequestSpec(question=True, recommended=0))

    def test_rappel_neutre_pas_de_reproche(self):
        r = rappel(None, LONG, True)
        self.assertEqual(r["rule"], "question_ouverte")
        self.assertIn("pas de vrai choix", r["line"])
        self.assertNotIn("request.options", r["line"])

    def test_trop_courte_reste_pauvre_sans_parler_d_options(self):
        r = rappel(None, "Ton avis ?", True)
        self.assertEqual(r["rule"], "question_trop_pauvre")
        self.assertNotIn("request.options", r["line"])

    def test_demande_sans_question_inchangee(self):
        r = rappel(None, LONG, False)
        self.assertEqual(r["rule"], "question_trop_pauvre")
        self.assertIn("request.options", r["line"])

    def test_a_options_inchangee(self):
        self.assertIsNone(rappel(["A — x", "B — y"], LONG, True))

    def test_reponse_sans_aucun_choix(self):
        ligne = reply_sentence(None, [], "plutôt la seconde piste", "Ton avis sur la vue ?")
        self.assertNotIn("Aucun choix", ligne)
        self.assertEqual(ligne, "Sur « Ton avis sur la vue ? » — plutôt la seconde piste")


if __name__ == "__main__":
    unittest.main()
