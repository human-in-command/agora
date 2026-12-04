"""The view of a withdrawn request carries its withdrawal.

Pure: the `Message.vue()` method returns `retire_a` and `retire_raison` as soon as the
request is withdrawn; the interface shows it reduced right from the reading, even if the
`demande_retiree` line is outside the pages read. `retire_par` (a number) and the decision
columns stay out of the view.

    ~/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_carte_retiree_644.py
"""

import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.domain.message import Message  # noqa: E402


def ligne(**kw) -> dict:
    base = {"id": 12575, "thread_id": 253, "kind": "demande",
            "content": "Pour toi : 3 versions de maquette", "summary": None,
            "reply_to": None, "reply_to_defaulted": 1, "created_at": "2026-10-12T09:00:00Z",
            "deleted_at": None, "deleted_by": None, "deleted_reason": None,
            "evidence": None, "secret_like": None, "options": None, "recommandee": None}
    return {**base, **kw}


def demande(**kw) -> Message:
    return Message.depuis_row(ligne(**kw))


class VueRetrait(unittest.TestCase):

    def test_une_demande_retiree_porte_son_retrait(self):
        v = demande(retire_a="2026-10-12T10:10:00Z",
                    retire_raison="remplacée par l assemblage #146",
                    retire_par=7).vue()
        self.assertEqual(v["retire_a"], "2026-10-12T10:10:00Z")
        self.assertEqual(v["retire_raison"], "remplacée par l assemblage #146")
        self.assertNotIn("retire_par", v)

    def test_une_demande_ouverte_ne_porte_rien(self):
        v = demande().vue()
        self.assertNotIn("retire_a", v)
        self.assertNotIn("retire_raison", v)

    def test_un_message_ordinaire_non_plus(self):
        v = Message.depuis_row({**ligne(id=1, kind="message", content="coucou")}).vue()
        self.assertNotIn("retire_a", v)


if __name__ == "__main__":
    unittest.main()
