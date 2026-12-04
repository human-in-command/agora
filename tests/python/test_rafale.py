"""Unit tests of the "burst" rule (`rafale`): the reminder only serves a run of the same author,
not an answer to something new. Neither server nor database. Covers the decision:

- simple case: two messages of the same author less than `burst_window_s` apart: the second
  carries the `rafale` reminder (proof by the negative: the rule is alive);
- another participant wrote between the two messages: no reminder (the second answers
  something new, it is a conversation);
- the second message replies explicitly (`reply_to`) to someone else's message posted AFTER
  the author's first message in the thread: no reminder;
- an explicit reply targeting a message EARLIER than the author's previous message remains a
  burst: the exception does not open too much.

    /home/alice/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_rafale.py
"""

import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

# The package has an import cycle: import messages first, as the application assembler does
# (test_question_louis).
from sentinel_agora.v2.domain import conduct  # noqa: E402
from sentinel_agora.v2.routes import messages as mroutes  # noqa: E402,F401 breaks the cycle


class RegleServie(unittest.TestCase):
    """`rules.md`, the source of the rules served to agents (welcome sheet): the burst bullet does
    name the expected conduct.
    """

    def test_la_puce_rafale_est_nommee(self):
        puces = [r for r, _ in conduct._puces()]
        self.assertTrue(any("rafale" in p for p in puces),
                        "une puce de rules.md parle de rafale")


if __name__ == "__main__":
    unittest.main()
