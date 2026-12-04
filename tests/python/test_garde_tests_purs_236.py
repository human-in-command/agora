"""The Python suite stays unit and near instant.

The owner's rule on when to write a test: a test that opens a database (even in memory, even
for a migration), starts the application or a server, launches a process or waits for real is
never added nor adapted: it is deleted. SQL, migrations and routes are proven by a trial on a
copy of the database and by acceptance on the deployed application.

This test reads the files of `tests/python/`, nothing else.
"""

import re
import unittest
from pathlib import Path

ICI = Path(__file__).resolve().parent

# The patterns are written in pieces, so that this file does not denounce itself.
INTERDITS = {
    "ouvre une base": re.compile(r"\bDatabase" r"\(|\baio" r"sqlite\b|\bsqlite3" r"\.connect\b"),
    "demarre l'application": re.compile(r"\bcreate_" r"app\("),
    "lance un processus": re.compile(r"\bsub" r"process\."),
    "attend pour de vrai": re.compile(r"\bsle" r"ep\((?!\s*0\s*\))"),
}

REGLE = ("un test Python est unitaire et quasi instantane : ni base (meme en "
         "memoire), ni application, ni serveur, ni processus, ni attente reelle "
         "(AGENT.local.md, « Quand ecrire un test »). Un tel test ne "
         "s'adapte pas, il se retire ; SQL, migrations et routes se prouvent par "
         "l'essai sur une copie de la base et la recette sur l'application deployee.")


class TestsPurs(unittest.TestCase):
    def test_aucun_test_n_ouvre_de_base_ni_ne_demarre_rien(self):
        trouves = []
        for f in sorted(ICI.glob("*.py")):
            for n, ligne in enumerate(f.read_text(encoding="utf-8").splitlines(), 1):
                for motif, r in INTERDITS.items():
                    if r.search(ligne):
                        trouves.append(f"{f.name}:{n} ({motif}) : {ligne.strip()[:80]}")
        self.assertEqual(trouves, [], REGLE + "\n" + "\n".join(trouves))


if __name__ == "__main__":
    unittest.main()
