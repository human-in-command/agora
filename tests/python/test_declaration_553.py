"""POST /v2/sessions reads in the capabilities and in openapi, with a complete body example; the
`sans_session` error carries that example; a session declared through the API without the
connector stays in polling, and the texts say so. Pure tests: the OpenAPI is built on an
application reduced to the single route, without database or server.
"""

import json
import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from fastapi import FastAPI  # noqa: E402

from sentinel_agora import naming  # noqa: E402
from sentinel_agora.v2 import auth, config, selfdoc  # noqa: E402
from sentinel_agora.v2 import doc_declaration as dd  # noqa: E402
from sentinel_agora.v2.domain import pulse  # noqa: E402
from sentinel_agora.v2.routes import messages  # noqa: F401,E402
from sentinel_agora.v2.routes import sessions as routes_sessions  # noqa: E402


def _spec() -> dict:
    app = FastAPI()
    app.include_router(routes_sessions.router)
    return app.openapi()


class ExempleDeCorps(unittest.TestCase):
    def test_complet_et_admis(self):
        for champ in ("agent_type", "repo", "adapter"):
            self.assertTrue(dd.EXEMPLE[champ], champ)
        self.assertIn(dd.EXEMPLE["agent_type"], config.DEFAULT_AGENT_TYPES)
        self.assertNotEqual(dd.EXEMPLE["agent_type"], naming.FREE_NAME_TYPE)

    def test_l_exemple_honnete_est_en_sondage(self):
        """The example of the API without connector announces an adapter that reads by itself: the mode
        set is the one it will really have.
        """
        self.assertEqual(pulse.mode_a_la_declaration("poste", dd.EXEMPLE["adapter"]),
                         pulse.POLL)

    def test_valeurs_admises_lues_du_code(self):
        texte = dd.description()
        for t in config.DEFAULT_AGENT_TYPES:
            self.assertIn(f"`{t}`", texte)
        for a in pulse.ADAPTERS_WITHOUT_DELIVERER:
            self.assertIn(f"`{a}`", texte)
        self.assertIn(json.dumps(dd.EXEMPLE, ensure_ascii=False), texte)
        self.assertIn(f"`{naming.FREE_NAME_TYPE}`", texte)
        self.assertIn("`name`", texte)

    def test_dit_le_sondage_et_le_chemin_normal(self):
        texte = dd.description()
        self.assertIn("polling", texte)
        self.assertIn("no pushed wake-up", texte)
        self.assertIn("pause on compaction", texte)
        self.assertIn("shim", texte)
        self.assertIn("connector", texte)


class ErreurSansSession(unittest.TestCase):
    def test_porte_l_exemple_de_corps(self):
        self.assertIn(json.dumps(dd.EXEMPLE, ensure_ascii=False), auth._DECLARE)
        self.assertIn("agora install", auth._DECLARE)
        self.assertIn("machine's token", auth._DECLARE)

    def test_dit_le_sondage(self):
        self.assertIn("polling", auth._DECLARE)


class Reveil(unittest.TestCase):
    def test_note_seulement_sans_reveil_pousse(self):
        self.assertIsNone(dd.note_wakeup(True))
        note = dd.note_wakeup(False)
        self.assertIn("polling", note)
        self.assertIn("shim", note)

    def test_raison_sans_livreur_nomme_le_chemin_normal(self):
        self.assertIn("API", pulse.REASON_WITHOUT_DELIVERER)
        self.assertIn("shim", pulse.REASON_WITHOUT_DELIVERER)


class DansOpenapiEtCapacites(unittest.TestCase):
    def test_route_dans_l_audience_agents_et_clients(self):
        op = _spec()["paths"]["/api/v3/sessions"]["post"]
        self.assertIn("agents", op["tags"])
        self.assertIn("clients", op["tags"])
        agents = selfdoc.filter_spec(_spec(), "agents")
        self.assertIn("post", agents["paths"]["/api/v3/sessions"])
        self.assertIn("post", selfdoc.filter_spec(_spec(), "clients")["paths"]["/api/v3/sessions"])

    def test_corps_exemple_dans_le_schema(self):
        spec = _spec()
        nom = next(n for n in spec["components"]["schemas"] if n.endswith("DeclareBody"))
        self.assertEqual(spec["components"]["schemas"][nom]["examples"], [dd.EXEMPLE])

    def test_capabilities_md(self):
        md = selfdoc.markdown(_spec())
        self.assertIn("**POST /api/v3/sessions**", md)
        self.assertIn(json.dumps(dd.EXEMPLE, ensure_ascii=False), md)
        self.assertIn("no pushed wake-up", md)
        self.assertIn("`adapter`", md)
        self.assertIn("## Sessions and wake-ups", md)


if __name__ == "__main__":
    unittest.main()
