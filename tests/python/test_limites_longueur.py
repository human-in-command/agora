"""Tests of the length limits: each limit stated before the refusal, and the refusal in French
naming the field, its length and the limit. Neither database, nor server, nor network:
Pydantic models, format refusal body (`errors.refus_de_format`) and pure guards called
directly. Covers:

- the format refusal (`champ_invalide`) of a too long text says in French the field, the
  received length and the limit (the summary: 200), no longer Pydantic's English message;
- the number of options (6) reaches the question's guard, which says it in French with the
  number received; a too long option is designated by its rank, with its length;
- the reason of an entry request is bounded to 80 right at the route (500 before);
- the grammar of the `agora` command (the connector checks before sending, `agora aide`
  writes them) carries the same figures as the server.

    ~/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_limites_longueur.py
"""

import json
import sys
import unittest
from pathlib import Path
from types import SimpleNamespace

from fastapi.exceptions import RequestValidationError
from pydantic import ValidationError

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2 import errors  # noqa: E402
from sentinel_agora.v2.domain import thread_rules, guard, invitations  # noqa: E402
from sentinel_agora.v2.errors import AgoraError  # noqa: E402
from sentinel_agora.v2.routes.messages import PostBody  # noqa: E402
from sentinel_agora.v2.routes.requests import RequestSpec  # noqa: E402
from sentinel_agora.v2.routes.threads import JoinRequestBody  # noqa: E402
from sentinel_agora.v2.services.requests import question  # noqa: E402

GRAMMAIRE = Path(__file__).resolve().parents[2] / "connector" / "grammaire.json"


def refus_de_format(modele, data) -> dict:
    """The body Agora returns for a refused model (422 `champ_invalide`)."""
    try:
        modele.model_validate(data)
    except ValidationError as e:
        return errors.refus_de_format(RequestValidationError(e.errors(), body=data))
    raise AssertionError(f"{data!r} accepte")


class RefusDeFormatEnAnglais(unittest.TestCase):
    def test_resume_trop_long(self):
        corps = refus_de_format(PostBody, {"content": "x", "summary": "é" * 250})
        self.assertEqual(corps["error"], "champ_invalide")
        self.assertEqual(corps["fields"], [{
            "name": "summary", "problem": "200 characters at most (received: 250)",
            "limit": 200, "length": 250}])
        self.assertIn("summary: 200 characters at most (received: 250)", corps["why"])
        self.assertNotIn("String should", corps["why"])

    def test_resume_a_la_limite(self):
        self.assertEqual(PostBody.model_validate({"content": "x", "summary": "é" * 200}).summary,
                         "é" * 200)

    def test_autre_refus_inchange(self):
        corps = refus_de_format(PostBody, {"content": ""})
        self.assertEqual(corps["fields"][0]["name"], "content")
        self.assertNotIn("limit", corps["fields"][0])


class Options(unittest.TestCase):
    def test_sept_options_arrivent_a_la_garde(self):
        spec = RequestSpec.model_validate({"options": ["o"] * 7})
        with self.assertRaises(AgoraError) as ctx:
            question.check_question(spec)
        self.assertEqual(ctx.exception.body["why"],
                         "request.options: 6 options at most (received: 7).")

    def test_option_longue_designee(self):
        spec = RequestSpec.model_validate({"options": ["A", "o" * 121]})
        with self.assertRaises(AgoraError) as ctx:
            question.check_question(spec)
        corps = ctx.exception.body
        self.assertEqual(corps["why"],
                         "request.options[1]: 120 characters at most (received: 121).")
        self.assertEqual(corps["fields"][0]["name"], "request.options[1]")

    def test_six_options_de_120(self):
        model = RequestSpec.model_validate({"options": ["o" * 120] * 6, "recommended": 0})
        spec = SimpleNamespace(options=model.options, recommandee=model.recommended)
        self.assertEqual(question.check_question(spec), (["o" * 120] * 6, 0))


class MotifDEntree(unittest.TestCase):
    def test_route_alignee_sur_80(self):
        JoinRequestBody.model_validate({"reason": "m" * 80})
        corps = refus_de_format(JoinRequestBody, {"reason": "m" * 81})
        self.assertEqual(corps["fields"][0]["problem"], "80 characters at most (received: 81)")


class GrammaireAuxChiffresDuServeur(unittest.TestCase):
    """The connector checks with the grammar's `max`, `nombre_max`: the same figures as the server
    guards.
    """

    def setUp(self):
        self.cmds = {c["nom"]: c for c in json.loads(GRAMMAIRE.read_text())["commandes"]}

    def borne(self, cmd, nom, cle="max"):
        c = self.cmds[cmd]
        for x in c["args"] + c["opts"]:
            if x["nom"] == nom:
                return x.get(cle)
        raise AssertionError(f"{cmd} : pas de {nom}")

    def test_chiffres(self):
        resume = next(m.max_length for m in PostBody.model_fields["summary"].metadata
                      if hasattr(m, "max_length"))
        attendus = [
            ("ecrire", "resume", resume), ("demander", "resume", resume),
            ("question", "resume", resume),
            ("demander", "option", question.OPTION_MAX),
            ("question", "option", question.OPTION_MAX),
            ("demander-entree", "motif", invitations.REASON_MAX),
            ("fermer", "conclusion", guard.LINE_MAX),
            ("rouvrir", "motif", guard.LINE_MAX),
            ("decider", "texte", thread_rules.DECISION_MAX),
            ("but", "but", thread_rules.GOAL_MAX),
            ("ouvrir", "but", thread_rules.GOAL_MAX),
            ("ouvrir", "sujet", guard.SUBJECT_MAX),
            ("lancer", "nouveau_fil", guard.SUBJECT_MAX),
            ("lancer", "but", thread_rules.GOAL_MAX),
            ("mandat", "ligne", thread_rules.MANDATE_LINE_MAX),
        ]
        for cmd, nom, chiffre in attendus:
            self.assertEqual(self.borne(cmd, nom), chiffre, f"{cmd} {nom}")
        for cmd in ("demander", "question"):
            self.assertEqual(self.borne(cmd, "option", "nombre_max"), question.OPTIONS_MAX)

    def test_seul_le_resume_se_coupe(self):
        for c in self.cmds.values():
            for o in c["opts"]:
                self.assertEqual(bool(o.get("tronquer")), o["nom"] == "resume",
                                 f"{c['nom']} {o['nom']}")


if __name__ == "__main__":
    unittest.main()
