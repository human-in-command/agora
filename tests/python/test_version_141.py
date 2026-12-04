"""(part 6 of Documents) A new version of a document keeps its number:
`agora deposer --remplace`. The pure rules (who, archive, grouping, line values, mute line),
then the gesture on an in-memory database (never the service's one): the text becomes the next
version of the block (`blocs_versions`), the title changes, the thread line is grouped, the
author alone, nothing written when nothing changes, reading returns the version.

  cd ~/projects/perso/agora && .venv/bin/python -m unittest discover -s tests/python -p test_version_141.py
"""

import json
import unittest

from sentinel_agora.v2.domain import events as ev
from sentinel_agora.v2.domain import document_version as vd
from sentinel_agora.v2.routes import documents as rd

T0 = "2026-10-30T10:00:00Z"
FENETRE = 300


def ligne(agent=3, document=12, version=2, dernier=T0, event="document"):
    return {"caused_by_agent": agent, "event": event,
            "event_data": json.dumps({"par": "agent", "qui": "nexus@sentinel", "titre": "Plan",
                                      "document": document, "version": version,
                                      "mises_a_jour": 1, "dernier": dernier})}


class Regles(unittest.TestCase):

    def test_l_auteur_seul(self):
        self.assertTrue(vd.can_replace(3, 3))
        self.assertFalse(vd.can_replace(4, 3))
        self.assertFalse(vd.can_replace(None, 3))

    def test_le_refus_dit_la_voie(self):
        e = vd.refusal_not_owner(7, 12)
        self.assertEqual((e.status, e.body["error"]), (403, "pas_proprietaire"))
        self.assertIn("agora deposit", e.body["what_to_do"])
        self.assertIn("author", e.body["what_to_do"])

    def test_un_document_archive_se_restaure_d_abord(self):
        self.assertIsNone(vd.refusal_archive(7, 12, None))
        e = vd.refusal_archive(7, 12, T0)
        self.assertEqual((e.status, e.body["error"]), (409, "document_archive"))
        self.assertIn("agora restore-document 7 document 12", e.body["what_to_do"])

    def test_rien_a_dire(self):
        self.assertTrue(vd.unchanged("Plan", "texte", "Plan", "texte"))
        self.assertFalse(vd.unchanged("Plan", "texte", "Plan v2", "texte"))
        self.assertFalse(vd.unchanged("Plan", "texte", "Plan", "autre texte"))

    def test_regroupement(self):
        def r(l, agent=3, document=12, now="2026-10-30T10:04:00Z", fenetre=FENETRE):
            return vd.can_group(l, agent_id=agent, document_id=document, now=now,
                                     window_s=fenetre)
        self.assertTrue(r(ligne()))
        self.assertTrue(r(ligne(), now="2026-10-30T10:05:00Z"))
        self.assertFalse(r(ligne(), now="2026-10-30T10:05:01Z"))
        self.assertFalse(r(ligne(agent=4)))
        self.assertFalse(r(ligne(document=13)))
        self.assertFalse(r(None))
        self.assertFalse(r(ligne(event="renommage")))
        self.assertFalse(r(ligne(), fenetre=0))
        # a file addition line or a deposit is not grouped here
        depot = {"caused_by_agent": 3, "event": "document",
                 "event_data": json.dumps({"par": "agent", "qui": "x", "titre": "P",
                                           "document": 12, "fichiers": 1, "dernier": T0})}
        self.assertFalse(r(depot))

    def test_les_valeurs(self):
        v1 = vd.payload(None, by="agent", who="nexus@sentinel", title_text="Plan", document_id=12,
                        version=2, now=T0)
        self.assertEqual(v1, {"par": "agent", "qui": "nexus@sentinel", "titre": "Plan",
                              "document": 12, "version": 2, "mises_a_jour": 1, "dernier": T0})
        v2 = vd.payload(v1, by="agent", who="nexus@sentinel", title_text="Plan v2", document_id=12,
                        version=3, now="2026-10-30T10:02:00Z")
        self.assertEqual((v2["version"], v2["mises_a_jour"], v2["titre"], v2["dernier"]),
                         (3, 2, "Plan v2", "2026-10-30T10:02:00Z"))

    def test_le_texte_de_la_ligne(self):
        d = vd.payload(None, by="agent", who="nexus@sentinel", title_text="Plan", document_id=12,
                       version=3, now=T0)
        self.assertEqual(ev.texte("document", d), 'nexus@sentinel updated "Plan" (v3)')
        # the other document lines do not move
        self.assertEqual(ev.texte("document", {"par": "agent", "qui": "x", "titre": "R"}),
                         'Document "R" deposited by x')

    def test_la_ligne_ne_reveille_personne(self):
        d = vd.payload(None, by="agent", who="x", title_text="Plan", document_id=12, version=2,
                       now=T0)
        self.assertTrue(ev.sans_livraison("document", d))
        self.assertFalse(ev.sans_livraison("document", {"par": "agent", "qui": "x",
                                                         "titre": "R"}))
        self.assertIn("'$.version'", ev.clause_sans_livraison("m"))


class Corps(unittest.TestCase):

    def test_le_corps_de_la_route(self):
        self.assertIsNone(rd.VersionBody(content="c").title)
        self.assertEqual(rd.VersionBody(title="t", content="c").title, "t")
        with self.assertRaises(Exception):
            rd.VersionBody(content="")
        with self.assertRaises(Exception):
            rd.VersionBody(content="c", destinataire="agents")

    def test_la_route_est_enregistree(self):
        chemins = {r.path for r in rd.router.routes}
        self.assertIn("/api/v3/threads/{thread_id}/documents/{document_id}/version", chemins)


if __name__ == "__main__":
    unittest.main()
