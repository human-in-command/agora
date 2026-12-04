"""The "to look at" count reads a block's text only where it could be a heading
(`db/decks.blocks_to_see`): these tests pin the two facts that read relies on."""

import unittest

from sentinel_agora.v2.domain import decks as dt


class HeaderPrefilter(unittest.TestCase):
    def test_a_heading_starts_with_a_hash_after_blank_space(self):
        self.assertTrue(dt.is_header("texte", "\n  \t# Title\nshort body"))
        for text in ("Title\nbody", "- # not a title", "", None, "| # table"):
            self.assertFalse(dt.is_header("texte", text), text)

    def test_other_block_types_are_never_headings(self):
        self.assertFalse(dt.is_header("piece", "# Title"))
        self.assertFalse(dt.is_header("section", "# Title"))

    def test_a_long_block_is_never_a_heading(self):
        body = "x" * (dt.HEADER_MAX + 1)
        self.assertFalse(dt.is_header("texte", f"# Title\n{body}"))

    def test_count_ignores_headings_and_counts_blocks_without_text(self):
        blocks = [{"document_id": 1, "type": "texte", "contenu": "# Title\nshort"},
                  {"document_id": 1, "type": "texte", "contenu": None},
                  {"document_id": 1, "type": "piece", "contenu": None},
                  {"document_id": 2, "type": "texte", "contenu": None}]
        self.assertEqual(dt.count_to_see(blocks), {1: 2, 2: 1})


if __name__ == "__main__":
    unittest.main()
