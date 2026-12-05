"""Unit tests for document list preview metadata (preview_attachment_ids,
excerpt, has_images, has_text, has_files) and v3 contract output.
"""

import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.compat import routes as v3  # noqa: E402
from sentinel_agora.v2.domain import deck_reading as dl  # noqa: E402


class BuildDeckExcerptTests(unittest.TestCase):

    def test_strips_leading_markdown_headings_and_collapses_whitespace(self):
        raw = "  ##   Executive Summary\r\n\r\nFirst   paragraph\twith\nmultiple   lines.\n### Details\n#tag stays"
        got = dl.build_deck_excerpt(raw)
        want = "Executive Summary First paragraph with multiple lines. Details #tag stays"
        self.assertEqual(got, want)

    def test_caps_at_160_characters_on_multibyte_text(self):
        raw = "# En-tête\n\n" + ("Résumé détaillé " * 20)
        got = dl.build_deck_excerpt(raw)
        self.assertEqual(len(got), dl.DECK_PREVIEW_MAX_RUNES)

    def test_empty_or_heading_only_hashes(self):
        self.assertEqual(dl.build_deck_excerpt("   \n\t  "), "")
        self.assertEqual(dl.build_deck_excerpt("###"), "")


class BuildDeckPreviewsTests(unittest.TestCase):

    def test_aggregates_images_text_and_files_with_cap_and_dedup(self):
        rows = [
            # Deck 1: 7 images (including a duplicate and an octet-stream .webp) + text
            {"document_id": 1, "type": "section", "content": "Section title", "piece_id": None, "attachment_name": "", "attachment_type": ""},
            {"document_id": 1, "type": "texte", "content": "## Overview\n\nFirst text block.", "piece_id": None, "attachment_name": "", "attachment_type": ""},
            {"document_id": 1, "type": "texte", "content": "Second text block ignored for excerpt.", "piece_id": None, "attachment_name": "", "attachment_type": ""},
            {"document_id": 1, "type": "piece", "content": "", "piece_id": 10, "attachment_name": "a.png", "attachment_type": "image/png"},
            {"document_id": 1, "type": "piece", "content": "", "piece_id": 10, "attachment_name": "a.png", "attachment_type": "image/png"},
            {"document_id": 1, "type": "piece", "content": "", "piece_id": 11, "attachment_name": "b.webp", "attachment_type": "application/octet-stream"},
            {"document_id": 1, "type": "piece", "content": "", "piece_id": 12, "attachment_name": "c.jpg", "attachment_type": "image/jpeg"},
            {"document_id": 1, "type": "piece", "content": "", "piece_id": 13, "attachment_name": "d.png", "attachment_type": "image/png"},
            {"document_id": 1, "type": "piece", "content": "", "piece_id": 14, "attachment_name": "e.gif", "attachment_type": "image/gif"},
            {"document_id": 1, "type": "piece", "content": "", "piece_id": 15, "attachment_name": "f.png", "attachment_type": "image/png"},
            {"document_id": 1, "type": "piece", "content": "", "piece_id": 16, "attachment_name": "g.png", "attachment_type": "image/png"},
            # Deck 2: PDF file only
            {"document_id": 2, "type": "piece", "content": "", "piece_id": 20, "attachment_name": "spec.pdf", "attachment_type": "application/pdf"},
        ]
        previews = dl.build_deck_previews(rows)

        p1 = previews[1]
        self.assertEqual(p1["preview_attachment_ids"], [10, 11, 12, 13, 14, 15])
        self.assertEqual(p1["excerpt"], "Overview First text block.")
        self.assertTrue(p1["has_images"])
        self.assertTrue(p1["has_text"])
        self.assertTrue(p1["has_files"])

        p2 = previews[2]
        self.assertEqual(p2["preview_attachment_ids"], [])
        self.assertEqual(p2["excerpt"], "")
        self.assertFalse(p2["has_images"])
        self.assertFalse(p2["has_text"])
        self.assertTrue(p2["has_files"])

    def test_v3_contract_preserves_preview_fields(self):
        payload = {
            "items": [{
                "id": 42,
                "thread_id": 7,
                "thread_subject": "Design Review",
                "title": "Visual Sign-Off",
                "nature": "trancher",
                "destinataire": "humain",
                "a_voir": 3,
                "blocs": 4,
                "activite_le": "2026-12-05T10:00:00Z",
                "vu_le": None,
                "nouveautes": {"ajoutes": 0, "modifies": 0, "remarques": 0, "reponses": 0},
                "etat": "nouveau",
                "comment": None,
                "ouvert_le": None,
                "range_le": None,
                "archive_le": None,
                "epingle": False,
                "epingle_le": None,
                "epingle_par": None,
                "auteur": "darum",
                "auteur_role": "Dark Mode Contrast",
                "thread_state": "ouvert",
                "created_at": "2026-12-05T09:00:00Z",
                "version_max": 1,
                "en_reprise": False,
                "preview_attachment_ids": [1, 2, 3],
                "excerpt": "Visual sign-off for dark mode tokens.",
                "has_images": True,
                "has_text": True,
                "has_files": True,
            }],
            "total": 1,
            "has_more": False,
            "next_cursor": None,
            "comptes": {"pour_moi": 0, "a_trancher": 1, "notes": 0, "ranges": 0, "archives": 0, "nouveaux": 1},
        }
        contract = v3.contract("GET", "/api/v3/ui/documents", payload)
        item = contract["items"][0]
        self.assertEqual(item["preview_attachment_ids"], [1, 2, 3])
        self.assertEqual(item["excerpt"], "Visual sign-off for dark mode tokens.")
        self.assertIs(item["has_images"], True)
        self.assertIs(item["has_text"], True)
        self.assertIs(item["has_files"], True)


if __name__ == "__main__":
    unittest.main()
