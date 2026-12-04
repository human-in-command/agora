"""The 409 `version_perimee` of a gesture on a block returns the block's current state WITH its
remarks: it returned them empty, the view being built without them in the write transaction.
Pure: the `_verifier` check on a block row, without database or server.
"""

import asyncio
import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.domain.refus import RefusDomaine  # noqa: E402
from sentinel_agora.v2.services import decks as st  # noqa: E402

ROW = {"id": 412, "document_id": 7, "thread_id": 88, "position": 1, "type": "texte",
       "contenu": "courant", "piece_id": None, "legende": None, "version": 4, "section": None,
       "statut": None, "created_session": None, "updated_session": None,
       "created_at": "2026-10-09T20:00:00Z", "updated_at": "2026-10-09T20:05:00Z",
       "archived_at": None, "secret_like": None, "owner_agent": 5}

REMARQUE = {"id": 31, "bloc_id": 412, "texte": "à revoir", "par_session": None,
            "le": "2026-10-09T20:06:00Z", "secret_like": None}


class Acteur:
    agent_id = 5


class Refus409(unittest.TestCase):

    def refus(self, remarques):
        verifier = st._check(Acteur(), 3, lambda row: None, remarques)
        with self.assertRaises(RefusDomaine) as cm:
            verifier(dict(ROW))
        return cm.exception

    def test_porte_les_remarques_du_bloc(self):
        e = self.refus([REMARQUE])
        self.assertEqual((e.status, e.body["error"]), (409, "version_perimee"))
        self.assertEqual([r["texte"] for r in e.body["bloc"]["remarques"]], ["à revoir"])
        self.assertEqual(e.body["bloc"]["contenu"], "courant")

    def test_sans_remarque(self):
        self.assertEqual(self.refus([]).body["bloc"]["remarques"], [])

    def test_la_bonne_version_passe(self):
        st._check(Acteur(), 4, lambda row: None, [REMARQUE])(dict(ROW))

    def test_remarques_lues_avant_l_ecriture(self):
        class Db:
            pass

        async def remarques(db, ids):
            return {412: [REMARQUE]}
        ancien = st.dbt.remarks
        st.dbt.remarks = remarques
        try:
            got = asyncio.run(st._remarks_of(Db(), 412))
        finally:
            st.dbt.remarks = ancien
        self.assertEqual(got, [REMARQUE])


if __name__ == "__main__":
    unittest.main()
