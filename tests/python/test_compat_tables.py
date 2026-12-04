"""The tables of names are sound, and cover what the source serves.

A failure of `SourceCoverageTest` means a route, parameter, field, refusal code,
event or constrained value was added without declaring its name in
`sentinel_agora/v2/compat/names.json`: list it under `renamed` (old to new) or
`unchanged`.
"""

import re
import unittest
from pathlib import Path

from sentinel_agora.v2.compat import completeness, lexicon, lots, names, values
from sentinel_agora.v2.compat.adapter import ListOf, MapOf, OPAQUE, Value, obj
from sentinel_agora.v2.db import schema
from sentinel_agora.v2.domain import events

ROOT = Path(__file__).resolve().parents[2]


class TablesTest(unittest.TestCase):
    def test_no_contradiction(self):
        self.assertEqual(names.problems(), [])

    def test_new_names_are_ascii_identifiers(self):
        for category in names.CATEGORIES:
            for old, new in names.renamed(category).items():
                self.assertRegex(new, r"^[a-z0-9_.-]+$", f"{category} {old}")

    def test_unknown_name_is_not_kept_by_default(self):
        with self.assertRaises(KeyError):
            names.new_name("fields", "no_such_field")
        self.assertEqual(names.new_name("fields", "genre"), "kind")
        self.assertEqual(names.new_name("fields", "title"), "title")

    def test_column_override_wins(self):
        self.assertEqual(names.column_name("blocs_propositions", "motif"), "reason")
        self.assertEqual(names.column_name("blocs_propositions", "raison"), "decision_reason")
        self.assertEqual(names.column_name("quotas", "remise_le"), "resets_at")
        self.assertEqual(names.table_name("reveils"), "wakeups")
        self.assertEqual(names.table_name("threads"), "threads")


class ValuesTest(unittest.TestCase):
    def test_every_domain_goes_back_and_forth(self):
        for domain, table in values.domains().items():
            for old, new in table.items():
                self.assertEqual(values.to_new(domain, old), new, domain)
                self.assertEqual(values.to_old(domain, new), old, domain)

    def test_unknown_value_raises_and_none_passes(self):
        with self.assertRaises(values.UnknownValue):
            values.to_new("threads.state", "perdu")
        self.assertIsNone(values.to_new("threads.state", None))

    def test_same_old_word_depends_on_the_domain(self):
        self.assertEqual(values.to_new("breadcrumbs.kind", "signe"), "life_sign")
        self.assertEqual(values.to_new("breadcrumbs.kind", "signal"), "signal")

    def test_stored_events_are_all_converted(self):
        self.assertLessEqual(set(events.EVENEMENTS), set(values.forward("messages.event")))


class SourceCoverageTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.surface = completeness.scan_tree(ROOT / "sentinel_agora")

    def test_scan_sees_the_server(self):
        self.assertGreater(len(self.surface.routes), 250)
        self.assertGreater(len(self.surface.refusal_codes), 200)
        self.assertGreater(len(self.surface.fields), 200)

    def test_everything_served_is_listed(self):
        self.assertEqual(completeness.unlisted(self.surface, events.EVENEMENTS), [])

    def test_constrained_values_are_listed(self):
        self.assertEqual(completeness.schema_values_gaps(schema.full_sql()), [])


class ScanTest(unittest.TestCase):
    SOURCE = '''
class Base(BaseModel):
    base_field: str

class Body(Base):
    own_field: int

@router.post("/v2/things/{thing_id}/do")
async def do(thing_id: int, body: Body, request: Request, token=Depends(auth),
             since: int = 0, kept: str = Query(None, alias="shown"),
             header: str = Header(None)):
    if not body:
        raise AgoraError(404, "nothing", why="w", what_to_do="t")
    return {"error": "inline_code", "why": "w"}
'''

    def test_scan(self):
        found = completeness.scan_sources({"x.py": self.SOURCE})
        self.assertEqual(found.routes, {("POST", "/v2/things/{thing_id}/do")})
        self.assertEqual(found.segments, {"v2", "things", "do"})
        self.assertEqual(found.query_params, {"since", "shown"})
        self.assertEqual(found.fields, {"base_field", "own_field"})
        self.assertEqual(found.refusal_codes, {"nothing", "inline_code"})
        self.assertIn("path_segments: 'things' is not in the tables", completeness.unlisted(found))


class PayloadTest(unittest.TestCase):
    SHAPE = obj(
        fil=("thread", OPAQUE),
        etat=("state", Value("threads.state")),
        items=ListOf(obj(nom="name")),
        reactions=MapOf(OPAQUE),
    )

    def test_declared_payload_has_no_gap(self):
        payload = {"thread": 1, "state": "open", "items": [{"name": "a"}],
                   "reactions": {"x": 2}}
        self.assertEqual(completeness.payload_gaps(payload, self.SHAPE), [])

    def test_gaps(self):
        payload = {"state": "ouvert", "items": [{"nom": "a"}], "surprise": 1}
        gaps = completeness.payload_gaps(payload, self.SHAPE)
        self.assertEqual(len(gaps), 3, gaps)

    def test_refusal(self):
        context = obj(fil="thread")
        self.assertEqual(completeness.refusal_gaps(
            {"error": "thread_closed", "why": "", "what_to_do": "", "thread": 1}, context), [])
        gaps = completeness.refusal_gaps({"error": "who_knows", "extra": 1}, context)
        self.assertEqual(len(gaps), 2, gaps)


class LexiconTest(unittest.TestCase):
    def test_compose_keeps_the_style(self):
        self.assertEqual(lexicon.compose("_fil_ferme"), ("_thread_closed", []))
        self.assertEqual(lexicon.compose("SEUIL_FIN"), ("THRESHOLD_END", []))
        self.assertEqual(lexicon.compose("FilFerme"), ("ThreadClosed", []))
        self.assertEqual(lexicon.compose("fil_zorglub"), ("thread_zorglub", ["zorglub"]))

    def test_new_words_are_identifier_parts(self):
        for old, new in lexicon.load().items():
            self.assertTrue(re.fullmatch(r"[a-z0-9_]+", old), old)
            self.assertTrue(re.fullmatch(r"[a-z0-9_]+", new), f"{old}: {new}")


class LotsTest(unittest.TestCase):
    def test_no_file_in_two_lots(self):
        found = lots.load()
        self.assertEqual(sorted(found), ["S1", "S2", "S3", "S4a", "S4b", "S5", "shared"])
        self.assertEqual(lots.duplicates(found), [])

    def test_gaps_are_reported_both_ways(self):
        plan = {"S1": ["sentinel_agora/a.py", "sentinel_agora/gone.py", "tools/x"]}
        self.assertEqual(
            lots.gaps(plan, ["sentinel_agora/a.py", "sentinel_agora/new.py"]),
            (["sentinel_agora/new.py"], ["sentinel_agora/gone.py"]))


if __name__ == "__main__":
    unittest.main()
