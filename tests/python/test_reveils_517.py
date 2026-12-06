"""Wake-ups from the interface (part 2 of scheduled wake-ups). Neither database nor server.

- **Creation by the human**: `POST /v2/ui/threads/{id}/reveils`, same rules as the command
  (`PoseBody`, `domain/reveils.planifier`); pure guards (`services/reveils.refus_pose`):
  participating session, or interface human; never the operator alone (no identity to set it).
- **Recently finished** (24 h): window, labels, view.
- **Front / server agreement**: the body `corpsCreation` builds (reveils-pur.js, replayed by
  node) is accepted by the route model (`extra="forbid"`) AND by the server parsing; a new
  field must be accepted on both sides.
- **Agent rule**: `rules.md` and the help of `agora reveil` say to set an Agora wake-up, not
  the tool's timer.

    ~/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_reveils_517.py
"""

import json
import sys
import unittest
from datetime import datetime, timedelta, timezone
from pathlib import Path

ICI = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ICI))

from sentinel_agora.v2 import clock  # noqa: E402
from sentinel_agora.v2.actor import Actor  # noqa: E402
from sentinel_agora.v2.domain import conduct  # noqa: E402
from sentinel_agora.v2.domain import wakeups as R  # noqa: E402
from sentinel_agora.v2.domain.thread_row import Thread  # noqa: E402
from sentinel_agora.v2.domain.refus import RefusDomaine  # noqa: E402
from sentinel_agora.v2.services import wakeups as S  # noqa: E402

UTC = timezone.utc
NOW = datetime(2026, 10, 9, 15, 0, tzinfo=UTC)
GRAMMAIRE = ICI / "connector" / "grammaire.json"

AGENT = Actor("agent", 7, 61, "incubator-claude@sentinel")
HUMAIN = Actor("humain", 3, None, "clara@sentinel", "Clara")
OPERATEUR = Actor("operateur", None, None, "sentinel", "Clara")


def thread_row(state="ouvert"):
    return Thread(id=99, type="ferme", state=state, closed_reason="conclu")


def codes(f, *a):
    try:
        f(*a)
    except RefusDomaine as e:
        return e.body["error"]
    return None


class GardesDeLaPose(unittest.TestCase):
    def test_session_participante_et_humain_posent(self):
        me = object()
        self.assertIsNone(codes(S.refusal_set, AGENT, thread_row(), me))
        # the interface human sees the thread without taking part in it
        self.assertIsNone(codes(S.refusal_set, HUMAIN, thread_row(), None))

    def test_session_non_participante_refusee(self):
        self.assertEqual(codes(S.refusal_set, AGENT, thread_row(), None), "non_participant")

    def test_operateur_seul_refuse(self):
        self.assertEqual(codes(S.refusal_set, OPERATEUR, thread_row(), None), "reserve_aux_sessions")

    def test_fil_ferme_ou_archive_refuse(self):
        me = object()
        self.assertEqual(codes(S.refusal_set, HUMAIN, thread_row("ferme"), me), "fil_ferme")
        self.assertEqual(codes(S.refusal_set, AGENT, thread_row("archive"), me), "fil_archive")


LIGNE = {
    "numero": 2, "thread_id": 99, "texte": "t", "etat": "fini", "premier_a": "2026-10-09T14:00:00.000000Z",
    "intervalle_s": None, "fin_a": "2026-10-09T14:00:00.000000Z", "prochain_a": None, "fois": 1,
    "dernier_a": "2026-10-09T14:01:00.000000Z", "dernier_livre_a": 2, "pose_par_nom": "clara",
    "pose_par_machine": "sentinel", "pose_par_agent": 3, "pose_par_code": None,
    "pose_le": "2026-10-09T13:30:00.000000Z", "fin_raison": "fin_atteinte",
    "fini_le": "2026-10-09T14:01:00.000000Z",
}


class Termines(unittest.TestCase):
    def test_fenetre_de_24_heures(self):
        self.assertEqual(R.TERMINATED_HOURS, 24)
        self.assertEqual(R.since_termines(NOW), clock.format_dt(NOW - timedelta(hours=24)))

    def test_fin_lisible(self):
        self.assertEqual(R.readable_end("fini", "fin_atteinte"), "finished")
        self.assertEqual(R.readable_end("retire", "retire"), "removed")
        self.assertEqual(R.readable_end("arrete", "fil_ferme"), "stopped: thread closed")
        self.assertEqual(R.readable_end("arrete", "sans_destinataire"),
                         "stopped: no recipients left to deliver to")
        self.assertIsNone(R.readable_end("actif", None))

    def test_la_vue_dit_comment_et_quand_il_s_est_fini(self):
        v = S.vue(LIGNE, set(), NOW)
        self.assertEqual(v["fin"], "finished")
        self.assertEqual(v["fini"], "16:01")  # 14:01 UTC = 16:01 in Paris
        actif = S.vue({**LIGNE, "etat": "actif", "prochain_a": "2026-10-09T16:00:00.000000Z",
                       "fini_le": None, "fin_raison": None}, set(), NOW)
        self.assertIsNone(actif["fin"])
        self.assertIsNone(actif["fini"])

    def test_la_fiche_du_fil_porte_les_termines(self):
        src = (ICI / "sentinel_agora" / "v2" / "services" / "thread_views.py").read_text(encoding="utf-8")
        self.assertIn('"reveils_termines"', src)


class RegleDesAgents(unittest.TestCase):
    def test_la_regle_est_dans_rules_md_et_rappelee(self):
        regles = [r for r, _ in conduct._puces() if "agora wake" in r]
        self.assertTrue(regles, "no rule quotes `agora wake`")
        r = regles[0]
        self.assertIn("timer", r)
        self.assertTrue("[fiche]" in r or "reminder:" in r, "a rule neither marked nor reminded")

    def test_l_aide_de_agora_reveil_le_dit(self):
        g = json.loads(GRAMMAIRE.read_text(encoding="utf-8"))
        c = next(x for x in g["commandes"] if x["nom"] == "reveil")
        texte = c["resume"] + c["exemple"]
        self.assertIn("timer", texte)
        self.assertIn("alarm", texte.lower())


if __name__ == "__main__":
    unittest.main()
