"""`agora bloc remarque <fil> <block> --repond <n>`: the reply takes over the anchor of the
targeted remark (copied by the server); refused with `--citation` or on the remark of another
block; targeted without an anchor: without an anchor; neutral reminder of an agent's remark
without an anchor when the human is waiting for an answer on their passage. Without database or
server.

  ~/projects/perso/agora/.venv/bin/python \\
      -m unittest discover -s tests/python -p test_repondre_230.py
"""

import asyncio
import json
import sys
import unittest
from pathlib import Path
from types import SimpleNamespace
from unittest import mock

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.domain import replies as R  # noqa: E402
from sentinel_agora.v2.errors import AgoraError  # noqa: E402
from sentinel_agora.v2.services import decks as st  # noqa: E402

ANCRE = {"citation": "le délai de trois jours", "avant": "", "apres": ""}


def _r(id, par_type="humain", ancre=None, bloc_id=412, thread_id=88, **extra):
    row = {"id": id, "bloc_id": bloc_id, "thread_id": thread_id, "par_type": par_type,
           "ancre": json.dumps(ancre) if ancre else None,
           "ancre_version": 3 if ancre else None, "resolue_le": None}
    row.update(extra)
    return row


def _agent():
    return SimpleNamespace(is_human=False, agent_id=5, session_id=9, signataire="dev")


class EnAttente(unittest.TestCase):

    def test_reponse_sur_le_meme_passage(self):
        autre = dict(ANCRE, citation="autre")
        rs = [_r(1, ancre=ANCRE), _r(2, ancre=autre), _r(3, "claude", ancre=ANCRE), _r(4)]
        self.assertEqual(R.en_attente(rs), [2])

    def test_resolue_ou_reponse_humaine_ne_compte_pas(self):
        rs = [_r(1, ancre=ANCRE, resolue_le="x"), _r(2, ancre=ANCRE), _r(3, ancre=ANCRE)]
        self.assertEqual(R.en_attente(rs), [2, 3])

    def test_rappel_cinq_au_plus(self):
        r = R.reminder(88, 412, [1, 2, 3, 4, 5, 6, 7])
        self.assertEqual(r["remarques"], [1, 2, 3, 4, 5])
        self.assertIn("#5 (et 2 de plus)", r["texte"])
        self.assertIn("agora bloc remarque 88 412 --repond <n>", r["texte"])
        self.assertIsNone(R.reminder(88, 412, []))


class Service(unittest.TestCase):

    def _remarquer(self, visee=None, ancre=None, repond=None, du_bloc=()):
        ajouter = mock.AsyncMock(return_value=99)
        lire = mock.AsyncMock(side_effect=lambda db, rid: visee if rid != 99 else _r(99, "claude"))
        with mock.patch.object(st, "_admit", mock.AsyncMock()), \
                mock.patch.object(st, "get_block", mock.AsyncMock(
                    return_value={"id": 412, "document_id": 7, "archived_at": None})), \
                mock.patch.object(st, "get_document", mock.AsyncMock(return_value={"id": 7})), \
                mock.patch.object(st, "_freeze"), \
                mock.patch.object(st, "_guard", return_value=[]), \
                mock.patch.object(st, "_remarks_of", mock.AsyncMock(return_value=list(du_bloc))), \
                mock.patch.object(st, "_warn_author", mock.AsyncMock(return_value=None)), \
                mock.patch.object(st, "remark_view", lambda r: r), \
                mock.patch.object(st.dbt, "add_remark", ajouter), \
                mock.patch.object(st.dbt, "remark", lire):
            _, _, suite = asyncio.run(st.remark_on(
                None, None, _agent(), SimpleNamespace(id=88, subject="s"), None, 412,
                "Allongé à cinq.", False, ancre, repond))
        return ajouter.call_args.kwargs, suite

    def test_ancre_copiee(self):
        kw, suite = self._remarquer(visee=_r(403, ancre=ANCRE), repond=403)
        self.assertEqual(kw["ancre"], ANCRE)
        self.assertEqual(kw["anchor_version"], 3)
        self.assertEqual(suite, {"repond_a": 403, "ancre_reprise": True, "rappel": None})

    def test_visee_sans_ancre(self):
        kw, suite = self._remarquer(visee=_r(403), repond=403)
        self.assertIsNone(kw["ancre"])
        self.assertFalse(suite["ancre_reprise"])

    def test_refus_avec_citation(self):
        with self.assertRaises(AgoraError) as e:
            self._remarquer(visee=_r(403, ancre=ANCRE), ancre=ANCRE, repond=403)
        self.assertEqual(e.exception.body["error"], "champ_invalide")
        self.assertIn("--quote", e.exception.body["why"])

    def test_refus_autre_bloc(self):
        with self.assertRaises(AgoraError) as e:
            self._remarquer(visee=_r(403, ancre=ANCRE, bloc_id=500), repond=403)
        self.assertEqual(e.exception.body["error"], "champ_invalide")
        self.assertIn("--reply-to 403", e.exception.body["what_to_do"])
        self.assertIn("500", e.exception.body["what_to_do"])

    def test_refus_autre_fil(self):
        with self.assertRaises(AgoraError) as e:
            self._remarquer(visee=_r(403, ancre=ANCRE, thread_id=1), repond=403)
        self.assertEqual(e.exception.body["error"], "inconnu")

    def test_rappel_sans_ancre(self):
        _, suite = self._remarquer(du_bloc=[_r(401, ancre=ANCRE), _r(402)])
        self.assertEqual(suite["rappel"]["remarques"], [401])

    def test_pas_de_rappel_avec_ancre_reprise(self):
        _, suite = self._remarquer(visee=_r(401, ancre=ANCRE), repond=401,
                                   du_bloc=[_r(401, ancre=ANCRE)])
        self.assertIsNone(suite["rappel"])


if __name__ == "__main__":
    unittest.main()
