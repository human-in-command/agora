"""A PowerShell session only receives, in its sheet, the `--fichier` form (a pipe to `agora`
loses accents under PowerShell 5.1); others keep the heredoc.

Neither server nor database: `fiche.text` on simulated data.

    python3 -m unittest discover -s tests/python -p test_fiche_windows_594.py
"""

import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.routes import messages  # noqa: F401,E402  (import cycle)
from sentinel_agora.v2.domain import system as dsys  # noqa: E402
from sentinel_agora.v2.presentation import welcome_sheet  # noqa: E402
from sentinel_agora.v2.services import welcome  # noqa: E402
from test_welcome import fiche_data  # noqa: E402

ECRIRE_PS = ("Set-Content -Encoding UTF8 -Path $env:TEMP\\agora-nouvelle.txt -Value @'\n"
             "your text, accents and line breaks included\n"
             "'@\n"
             "agora write <id> --file $env:TEMP\\agora-nouvelle.txt")


def donnees(os_, shell=None):
    d = fiche_data()
    d["session"]["os"] = os_
    d["session"]["shell"] = shell
    d["commandes"] = "  agora lire <fil>"
    d["court"] = False
    return d


class FormePowerShell(unittest.TestCase):
    def test_windows_sans_shell_declare(self):
        t = welcome_sheet.text(donnees("windows"), False, "commande")
        self.assertIn(ECRIRE_PS, t)
        self.assertEqual(t.count(welcome_sheet.POWERSHELL_REMINDER), 1)
        self.assertNotIn("<<'EOF'", t)
        self.assertIn("--recommend 1 --file $env:TEMP\\agora-nouvelle.txt", t)

    def test_shell_declare_powershell(self):
        t = welcome_sheet.text(donnees("windows", "powershell"), True, "commande")
        self.assertIn(ECRIRE_PS, t)
        self.assertNotIn("<<'EOF'", t)

    def test_git_bash_sous_windows_garde_le_heredoc(self):
        t = welcome_sheet.text(donnees("windows", "bash"), False, "commande")
        self.assertIn("agora write <id> <<'EOF'", t)
        self.assertNotIn("Set-Content", t)
        self.assertNotIn(welcome_sheet.POWERSHELL_REMINDER, t)

    def test_les_autres_postes_gardent_le_heredoc(self):
        for os_ in ("linux", "darwin", None):
            t = welcome_sheet.text(donnees(os_), False, "commande")
            self.assertIn("agora write <id> <<'EOF'", t)
            self.assertNotIn("Set-Content", t)

    def test_acces_api_sans_la_commande(self):
        self.assertNotIn("Set-Content", welcome_sheet.text(donnees("windows"), False, "api"))


class SousPowerShell(unittest.TestCase):
    def test_shell(self):
        for shell in ("powershell", "pwsh", "PowerShell.exe",
                      r"C:\WINDOWS\System32\WindowsPowerShell\v1.0\powershell.exe"):
            self.assertTrue(dsys.under_powershell("windows", shell), shell)
        for shell in ("bash", "/usr/bin/bash", "cmd", "zsh"):
            self.assertFalse(dsys.under_powershell("windows", shell), shell)
        self.assertTrue(dsys.under_powershell("linux", "pwsh"))

    def test_sans_shell(self):
        self.assertTrue(dsys.under_powershell("windows", None))
        self.assertTrue(dsys.under_powershell("windows", " "))
        self.assertFalse(dsys.under_powershell("linux", None))
        self.assertFalse(dsys.under_powershell(None, None))


class OsDeLaSession(unittest.TestCase):
    def test_lecture(self):
        self.assertEqual(welcome.system_os({"os": "windows", "arch": "amd64"}), "windows")
        self.assertEqual(welcome.system_os({"os": "Windows"}), "windows")
        self.assertIsNone(welcome.system_os(None))
        self.assertIsNone(welcome.system_os({}))
        self.assertIsNone(welcome.system_os({"os": 3}))


if __name__ == "__main__":
    unittest.main()
