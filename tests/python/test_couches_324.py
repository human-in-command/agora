"""Architecture and pure unit tests (without database or server):
- neither `db/` nor `domain/` import `presentation`;
- `routes/ui/gestes.py` no longer imports `db` directly;
- `services/pins.py` orchestrates scope, validation and writing of the marks.
"""

import ast
import unittest
from pathlib import Path
from unittest.mock import AsyncMock, patch

from sentinel_agora.v2.domain import breadcrumbs as dom_ariane
from sentinel_agora.v2.domain.refus import RefusDomaine
from sentinel_agora.v2.presentation import breadcrumbs as pres_ariane
from sentinel_agora.v2.services import pins as epingles_svc

V2 = Path(__file__).resolve().parents[2] / "sentinel_agora" / "v2"


def _cibles_import(py_file: Path) -> list[str]:
    pkg = py_file.relative_to(V2.parents[1]).with_suffix("").parts
    arbre = ast.parse(py_file.read_text(encoding="utf-8"), filename=str(py_file))
    cibles: list[str] = []
    for n in ast.walk(arbre):
        if isinstance(n, ast.Import):
            cibles.extend(a.name for a in n.names)
        elif isinstance(n, ast.ImportFrom):
            base = list(pkg[:-n.level]) if n.level else []
            if n.module:
                base.extend(n.module.split("."))
            mod = ".".join(base)
            cibles.append(mod)
            for a in n.names:
                cibles.append(f"{mod}.{a.name}" if mod else a.name)
    return cibles


class TestFrontieresCouches(unittest.TestCase):
    def test_db_et_domain_n_importent_jamais_presentation(self):
        violations = []
        for sous in ("db", "domain"):
            for f in sorted((V2 / sous).rglob("*.py")):
                for c in _cibles_import(f):
                    if c == "sentinel_agora.v2.presentation" or c.startswith("sentinel_agora.v2.presentation."):
                        violations.append(f"{f.relative_to(V2)} -> {c}")
        self.assertEqual(violations, [])

    def test_routes_ui_gestes_n_importe_pas_db(self):
        gestes = V2 / "routes" / "ui" / "operations.py"
        violations = [
            c for c in _cibles_import(gestes)
            if c == "sentinel_agora.v2.db" or c.startswith("sentinel_agora.v2.db.")
        ]
        self.assertEqual(violations, [])

    def test_reexport_presentation_ariane_compatible(self):
        self.assertEqual(pres_ariane.ARIANE_LINE_MAX, dom_ariane.ARIANE_LINE_MAX)
        self.assertIs(pres_ariane.ariane_line, dom_ariane.ariane_line)
        self.assertIs(pres_ariane.thread_link, dom_ariane.thread_link)


class TestServiceEpingles(unittest.IsolatedAsyncioTestCase):
    async def test_epingler_marquer_desepingler(self):
        with (
            patch.object(epingles_svc.pdb, "visible_threads", AsyncMock(return_value={12})),
            patch.object(epingles_svc.edb, "pin_item", AsyncMock(return_value=True)) as ep_m,
            patch.object(epingles_svc.edb, "mark_it", AsyncMock(return_value=None)) as mq_m,
            patch.object(epingles_svc.edb, "de", AsyncMock(return_value={
                12: {"kind": "attente", "note": "retour Clara", "depuis": "2026-11-24T18:00:00Z"},
            })),
            patch.object(epingles_svc.edb, "unpin_item", AsyncMock()) as des_m,
        ):
            r_ep = await epingles_svc.pin_item(None, operator=True, user_id=1, thread_id=12)
            self.assertEqual(r_ep, {"thread_id": 12, "epingle": True, "deja": False})
            ep_m.assert_awaited_once()

            r_mq = await epingles_svc.mark_it(
                None, operator=True, user_id=1, thread_id=12,
                kind_raw="attente", note_raw="  retour Clara  ",
            )
            self.assertEqual(r_mq["epingle"], False)
            self.assertEqual(r_mq["marque"]["note"], "retour Clara")
            mq_m.assert_awaited_once()

            r_des = await epingles_svc.unpin_item(None, operator=True, user_id=1, thread_id=12)
            self.assertEqual(r_des, {"thread_id": 12, "epingle": False, "marque": None})
            des_m.assert_awaited_once_with(None, 1, 12)

    async def test_refus_agent_et_hors_portee(self):
        with self.assertRaises(RefusDomaine) as cm:
            await epingles_svc.pin_item(None, operator=False, user_id=1, thread_id=12)
        self.assertEqual(cm.exception.status, 403)

        with patch.object(epingles_svc.pdb, "visible_threads", AsyncMock(return_value=set())):
            with self.assertRaises(RefusDomaine) as cm2:
                await epingles_svc.pin_item(None, operator=True, user_id=1, thread_id=99)
        self.assertEqual(cm2.exception.status, 404)


if __name__ == "__main__":
    unittest.main()
