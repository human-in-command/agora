"""The guest documentation served by Agora: generic, without a code."""

import unittest

from sentinel_agora.v2.domain import doc_gateway as pdoc

BASE = "https://agora.exemple"


class DocServie(unittest.TestCase):
    def test_aucun_code_ni_donnee_personnelle(self):
        md = pdoc.public_doc(BASE + "/")
        self.assertIn(f"{BASE}/api/passerelle/activer", md)
        self.assertIn("$AGORA_CODE", md)
        self.assertNotIn("agp-", md)
        self.assertIn("passerelle_fermee", md)
        self.assertIn("apres_depasse", md)

    def test_html_echappe_et_noindex(self):
        page = pdoc.page(BASE)
        self.assertIn('name="robots" content="noindex, nofollow"', page)
        self.assertNotIn("<script", page)
        self.assertIn("<pre><code>", page)
        self.assertIn("&lt;dernier id&gt;", page)
        self.assertIn("<strong>Permis</strong>", page)
        self.assertEqual(pdoc.as_html("<b>x</b> `<i>`"), "<p>&lt;b&gt;x&lt;/b&gt; <code>&lt;i&gt;</code></p>")

    def test_message_a_envoyer(self):
        m = pdoc.to_send(BASE, "Sujet", "Jean", "agp-xyz", "2026-11-21T10:00:00Z")
        self.assertIn("agp-xyz", m)
        self.assertIn(f"{BASE}/passerelle#agp-xyz", m)
        self.assertIn(f"{BASE}/passerelle/doc", m)
        self.assertLess(len(m.splitlines()), 6)
        self.assertIn("21/11/2026 11:00 (heure de Paris)", m)


if __name__ == "__main__":
    unittest.main()
