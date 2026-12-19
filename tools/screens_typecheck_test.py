import sys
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


if __name__ == "__main__":
    unittest.main()
