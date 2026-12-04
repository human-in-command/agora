"""« Reconnecter » a disconnected tool from the card.

The flow lives in memory; the pasted code is returned only once to the connector (then
forgotten), never to the interface; only the human owner of the machine starts, pastes,
cancels; one flow at a time per machine; each step expires; the link returned by the machine
is checked (https, the tool's host).

    ~/projects/perso/agora/.venv/bin/python -m unittest discover -s tests/python -p test_reconnexion_207.py
"""

import time
import unittest

from sentinel_agora.v2.domain import reconnect as dr
from sentinel_agora.v2.services import reconnect as svc


LINK = ("https://claude.com/cai/oauth/authorize?code=true&client_id=x&response_type=code"
        "&redirect_uri=https%3A%2F%2Fplatform.claude.com%2Foauth%2Fcode%2Fcallback&state=s")


class Pur(unittest.TestCase):
    def test_lien(self):
        self.assertTrue(dr.allowed_link("claude-code", LINK))
        self.assertTrue(dr.allowed_link("claude-code", "https://platform.claude.com/oauth/authorize?x"))
        for u in ("http://claude.com/x", "https://claude.com.evil.io/x", "https://evil.io/claude.com",
                  "https://u:p@claude.com/x", "", None, "https://" + "a" * 5000):
            self.assertFalse(dr.allowed_link("claude-code", u), u)
        # ZCode and Cursor, to the point.
        self.assertTrue(dr.allowed_link("zcode", "https://chat.z.ai/x"))
        self.assertTrue(dr.allowed_link("cursor-agent", "https://cursor.com/loginDeepControl?x"))
        for outil, u in (("zcode", "https://faux-z.ai/x"), ("zcode", "http://z.ai/x"),
                         ("cursor-agent", "https://evilcursor.com/x"), ("cursor-agent", "https://z.ai/x"),
                         ("cursor-ide", "https://cursor.com/x")):
            self.assertFalse(dr.allowed_link(outil, u), (outil, u))

    def test_code(self):
        self.assertEqual(dr.readable_code("  abc#def \n"), "abc#def")
        for c in ("", "   ", "a b", "a\nb", "é", "x" * 513, None):
            self.assertIsNone(dr.readable_code(c), c)

    def test_etapes(self):
        self.assertEqual(dr.following_connector(dr.REQUEST, "lien", False), dr.LINK)
        self.assertIsNone(dr.following_connector(dr.LINK, "lien", True))
        self.assertIsNone(dr.following_connector(dr.LINK, "fait", True))     # Claude: the code is needed
        self.assertEqual(dr.following_connector(dr.LINK, "fait", False), dr.DONE)  # ZCode, Cursor
        self.assertEqual(dr.following_connector(dr.VERIFICATION, "fait", True), dr.DONE)
        self.assertEqual(dr.following_connector(dr.LINK, "echoue", True), dr.FAILED)
        self.assertIsNone(dr.following_connector(dr.CANCELLED, "echoue", True))

    def test_zcode_link_deadline(self):
        self.assertEqual(dr.deadline(dr.LINK, 100.0, "zcode"), 100.0 + 5 * 60)
        self.assertEqual(dr.deadline(dr.LINK, 100.0, "claude-code"), 100.0 + 10 * 60)
        self.assertEqual(dr.deadline(dr.LINK, 100.0), 100.0 + 10 * 60)
        self.assertEqual(dr.deadline(dr.REQUEST, 100.0, "zcode"), 100.0 + 90)

    def test_service_purge_uses_zcode_link_deadline(self):
        now = time.monotonic()
        zcode_stream = svc.Stream(
            id="z1", machine_id=9901, machine="m1", outil="zcode",
            user_id=1, carte=1, etape=dr.LINK, step_start=now - 6 * 60,
        )
        claude_stream = svc.Stream(
            id="c1", machine_id=9902, machine="m2", outil="claude-code",
            user_id=1, carte=2, etape=dr.LINK, step_start=now - 6 * 60,
        )
        svc._stream[9901] = zcode_stream
        svc._stream[9902] = claude_stream
        try:
            svc._purge()
            self.assertEqual(zcode_stream.etape, dr.EXPIRE)
            self.assertEqual(claude_stream.etape, dr.LINK)
        finally:
            svc._stream.pop(9901, None)
            svc._stream.pop(9902, None)


if __name__ == "__main__":
    unittest.main()
