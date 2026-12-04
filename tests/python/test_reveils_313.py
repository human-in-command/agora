"""Agreement between the bodies produced by the new Option A panel (`reveils-pur.js`:
`corpsCreationOptionA`, `CRANS_DUREE`) and the server rules (`PoseBody`,
`domain/reveils.planifier`). Pure, without database or process.
"""

import re
import sys
import unittest
from datetime import datetime, timezone
from pathlib import Path

ICI = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ICI))

from sentinel_agora.v2.domain import wakeups as R  # noqa: E402
from sentinel_agora.v2.routes import wakeups as route  # noqa: E402
from sentinel_agora.v2.compat import routes as v3  # noqa: E402

NOW = datetime(2026, 11, 23, 13, 42, tzinfo=timezone.utc)


class AccordOptionAServeur(unittest.TestCase):
    def test_tous_les_crans_et_modes_passent_pose_body_et_planifier(self):
        js = (ICI / "sentinel_agora" / "v2" / "static" / "js" / "wakeups-pure.js").read_text(encoding="utf-8")
        codes = re.findall(r"\{\s*code:\s*'([^']+)',\s*minutes:\s*\d+", js)
        self.assertEqual(len(codes), 18)

        exemples = []
        for code in codes:
            exemples.append({"texte": "test", "dans": code})
            exemples.append({"texte": "test", "dans": code, "toutes": code, "jusqu_a": "1an"})
        exemples.extend([
            {"texte": "demain", "le": "2026-11-24 09:00"},
            {"texte": "auj passe", "a": "09:00"},
            {"texte": "recurrent ouvert", "chaque": "lun,mar,mer,jeu,ven", "a": "09:00", "jusqu_a": "1an"},
            {"texte": "recurrent fois", "chaque": "lun,mar,mer,jeu,ven", "a": "09:00", "fois": 6},
            {"texte": "recurrent date", "chaque": "jour", "a": "08:30", "jusqu_a": "2026-12-31"},
        ])
        for c in exemples:
            path = "/api/v3/ui/threads/{thread_id}/wakeups"
            body = route.SetBody(**v3.rule("POST", path).request.to_new(c))
            dump = v3.stored_request("POST", path, body.model_dump(by_alias=True))
            plan = R.planifier(
                NOW,
                dans=dump["dans"],
                a=dump["a"],
                le=dump["le"],
                toutes=dump["toutes"],
                jusqu_a=dump["jusqu_a"],
                chaque=dump["chaque"],
                fois=dump["fois"],
            )
            self.assertGreater(plan.premier, NOW)
            self.assertGreaterEqual(plan.fin, plan.premier)


if __name__ == "__main__":
    unittest.main()
