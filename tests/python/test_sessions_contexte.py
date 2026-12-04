"""The « Sessions » view carries what "For You" and « Postes » showed of each session: its
context measurements (the gauge), the open compaction request, and the presence it declares.
Pure test: `vue_session` on a `Session` built by hand, no database, no server.

COMMAND (from the repository root):
  python -m unittest discover -s tests/python -p test_sessions_contexte.py
"""

import unittest
from types import SimpleNamespace

from sentinel_agora.v2.domain.session import Session
from sentinel_agora.v2.services.launch.listing import view_session

FIN = SimpleNamespace(vue=lambda: {"mode": "processus", "via": "pid"})
CTX = {"etat": "a_l_ecoute", "lancement": None, "fin": FIN}
MESURES = {"pourcentage": 54, "contexte_utilise": 108000, "contexte_max": 200000,
           "en_tour": False, "perimee": False, "mesure_le": "2026-10-08T16:30:00Z"}


def session(**extra) -> Session:
    base = dict(id=7, code="xuzig", role="Incubator", name="acme-incubator-claude",
                machine="sentinel", agent_type="claude-code", repo="acme-incubator",
                started_at="2026-10-07T16:00:00Z", presence="disponible",
                presence_note="bmaistre onboardé", presence_at="2026-10-08T15:00:00Z")
    base.update(extra)
    return Session(**base)


class VueSessionContexte(unittest.TestCase):
    def test_mesures_compactage_et_presence_dans_la_ligne(self):
        v = view_session(session(), CTX, [], None, mesures=MESURES, compaction=42)
        self.assertEqual(v["mesures"], MESURES)
        self.assertEqual(v["compactage_demande"], 42)
        self.assertEqual((v["presence"], v["presence_note"], v["presence_at"]),
                         ("disponible", "bmaistre onboardé", "2026-10-08T15:00:00Z"))

    def test_sans_mesure_ni_demande(self):
        v = view_session(session(presence=None, presence_note=None, presence_at=None),
                        CTX, [], None)
        self.assertIsNone(v["mesures"])
        self.assertIsNone(v["compactage_demande"])
        self.assertIsNone(v["presence"])

    def test_une_session_terminee_ne_montre_ni_jauge_ni_presence(self):
        v = view_session(session(ended_at="2026-10-08T10:00:00Z", end_reason="detachee"),
                        CTX, [], None, mesures=MESURES, compaction=42)
        self.assertIsNone(v["mesures"])
        self.assertIsNone(v["compactage_demande"])
        self.assertIsNone(v["presence"])
        self.assertIsNone(v["presence_note"])

    def test_la_forme_d_avant_reste(self):
        v = view_session(session(), CTX, [{"thread_id": 3, "subject": "Incubator",
                                          "state": "ouvert", "participe": 1}], None)
        # `par_session` is added (in its own name, by default).
        self.assertEqual(v["fils"]["ouverts"], [{"id": 3, "sujet": "Incubator", "participe": True,
                                                  "par_session": True}])
        self.assertEqual(v["fin"], {"mode": "processus", "via": "pid"})
        self.assertEqual((v["repo"], v["machine"]), ("acme-incubator", "sentinel"))


if __name__ == "__main__":
    unittest.main()
