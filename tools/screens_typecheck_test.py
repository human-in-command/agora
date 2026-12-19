import json
import sys
import tempfile
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import screens_typecheck as st  # noqa: E402


class ParseCeilingTest(unittest.TestCase):
    def test_absent_line_is_zero(self):
        self.assertEqual(st.parse_ceiling("/*\n"), 0)
        self.assertEqual(st.parse_ceiling(""), 0)
        self.assertEqual(st.parse_ceiling("// @ts-check\n"), 0)

    def test_valid_line(self):
        self.assertEqual(st.parse_ceiling("// typecheck-ceiling: 3\n"), 3)
        self.assertEqual(st.parse_ceiling("// typecheck-ceiling: 26\r\n"), 26)

    def test_malformed_line_is_refused(self):
        for bad in ("// typecheck-ceiling:3\n", "// typecheck-ceiling: x\n",
                    "// typecheck-ceiling: 3 extra\n", "// typecheck-ceiling: -1\n"):
            with self.assertRaises(ValueError, msg=bad):
                st.parse_ceiling(bad)

    def test_nul_ceiling_is_refused(self):
        with self.assertRaises(ValueError):
            st.parse_ceiling("// typecheck-ceiling: 0\n")


class CompareTest(unittest.TestCase):
    def test_within_ceiling(self):
        self.assertEqual(st.compare({"a.js": 2}, {"a.js": 2}), [])
        self.assertEqual(st.compare({}, {}), [])

    def test_over_and_under(self):
        out = st.compare({"a.js": 3, "b.js": 1, "c.js": 1}, {"a.js": 2, "b.js": 2})
        self.assertEqual(len(out), 3)
        self.assertIn("lower the ceiling to 1", out[1])
        self.assertIn("c.js: 1 errors, ceiling 0", out[2])


class StrictCeilingsTest(unittest.TestCase):
    def test_missing_file_is_reported(self):
        with tempfile.TemporaryDirectory() as tmp:
            ceilings, problems = st.read_strict_ceilings(Path(tmp) / "missing.json")
            self.assertEqual(ceilings, {})
            self.assertEqual(len(problems), 1)
            self.assertIn("missing strict ceilings file", problems[0])

    def test_write_and_read_roundtrip_drops_zero(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "ceilings.json"
            st.write_strict_ceilings({"b.js": 3, "a-pure.js": 0, "c.js": 1}, path)
            raw = json.loads(path.read_text(encoding="utf-8"))
            self.assertEqual(list(raw.keys()), ["b.js", "c.js"])
            ceilings, problems = st.read_strict_ceilings(path)
            self.assertEqual(problems, [])
            self.assertEqual(ceilings, {"b.js": 3, "c.js": 1})

    def test_invalid_entries_are_refused(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "ceilings.json"
            path.write_text(json.dumps({
                "ok.js": 2,
                "zero.js": 0,
                "neg.js": -1,
                "flag.js": True,
                "dir/bad.js": 1,
            }), encoding="utf-8")
            ceilings, problems = st.read_strict_ceilings(path)
            self.assertEqual(ceilings, {"ok.js": 2})
            self.assertEqual(len(problems), 4)

    def test_new_module_requires_zero_and_regression_or_unreported_drop_fails(self):
        ceilings = {"existing-pure.js": 4, "improved.js": 5}
        counts = {"existing-pure.js": 6, "improved.js": 2, "new-module.js": 1}
        out = st.compare(counts, ceilings)
        self.assertEqual(out, [
            "existing-pure.js: 6 errors, ceiling 4",
            "improved.js: 2 errors, ceiling 5 — lower the ceiling to 2",
            "new-module.js: 1 errors, ceiling 0",
        ])


if __name__ == "__main__":
    unittest.main()
