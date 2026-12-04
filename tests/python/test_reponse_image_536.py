""""Reply on this image": the human's message can reply to a message of the thread (`reply_to`).
Pure tests: the route body and the error of a message outside the thread; the write is checked
on a copy of the database (see the ticket's report).
"""
import unittest

from pydantic import ValidationError

from sentinel_agora.v2.routes.ui.operations import UiMessageBody
from sentinel_agora.v2.services.messages import reply_to_inconnu


class CorpsDuMessage(unittest.TestCase):
    def test_sans_reply_to_comme_avant(self):
        b = UiMessageBody(thread_id=1, content="x")
        self.assertIsNone(b.reply_to)
        self.assertNotIn("reply_to", b.model_fields_set)

    def test_reply_to_admis(self):
        self.assertEqual(UiMessageBody(thread_id=1, content="x", reply_to=42).reply_to, 42)

    def test_reply_to_invalide_refuse(self):
        for v in (0, -3, "a"):
            with self.assertRaises(ValidationError):
                UiMessageBody(thread_id=1, content="x", reply_to=v)


class MessageHorsDuFil(unittest.TestCase):
    def test_erreur_404_nommee(self):
        e = reply_to_inconnu(7, 3)
        self.assertEqual(e.status, 404)
        self.assertEqual(e.body["error"], "reply_to_inconnu")
        self.assertEqual(e.body["thread_id"], 3)


if __name__ == "__main__":
    unittest.main()
