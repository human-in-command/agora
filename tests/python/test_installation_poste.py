"""Instant unit tests of part 0 (the server of the Go machine client): the grammar as data, the
installation code, the manifest and signed message, the bootstrap script, the choices sent up
by the installation. Neither server, nor database, nor network.

    ~/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_installation_poste.py   (from the repository root)
"""

import json
import sys
import unittest
from datetime import datetime, timedelta, timezone
from pathlib import Path

ICI = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ICI))

from sentinel_agora.v2 import grammar as K  # noqa: E402
from sentinel_agora.v2 import selfdoc  # noqa: E402
from sentinel_agora.v2.db import schema  # noqa: E402
from sentinel_agora.v2.domain import installation as R  # noqa: E402
from sentinel_agora.v2.errors import AgoraError  # noqa: E402
from sentinel_agora.v2.services import capabilities as capsvc  # noqa: E402

GRAMMAIRE = ICI / "connector" / "grammaire.json"


class GrammaireEnDonnees(unittest.TestCase):
    def test_une_seule_source(self):
        self.assertEqual(K.GRAMMAR_PATH.resolve(), GRAMMAIRE)
        self.assertIs(selfdoc.gram, K)

    def test_la_table_est_le_json(self):
        g = json.loads(GRAMMAIRE.read_text(encoding="utf-8"))
        self.assertEqual(g["format"], K.KNOWN_FORMAT)
        # The table serves the canonical English names; the French ones stay aliases.
        self.assertEqual([c.get("en") or c["nom"] for c in g["commandes"]], [c.nom for c in K.COMMANDS])
        self.assertEqual([c["nom"] for c in g["commandes"] if "en" in c],
                         [c.alias for c in K.COMMANDS if c.alias])
        for brut in g["commandes"]:
            serve = K.command_named(brut["nom"])
            self.assertIsNotNone(serve, brut["nom"])
            self.assertEqual(serve.nom, brut.get("en") or brut["nom"], brut["nom"])
        self.assertEqual(len(K.COMMANDS), 76)  # + unified `doc` and `file` commands
        statut = next(c for c in K.COMMANDS if c.nom == "status")
        self.assertEqual(statut.args[1].choix, ("in_progress", "done"))
        self.assertEqual(statut.opts[1].drapeaux, ("--result",))
        self.assertIn("entree_standard", g["textes"])
        self.assertEqual(g["limites"]["delai_s"], 120)

    def test_chaque_champ_est_ecrit(self):
        # Go reads zero values by default; the file leaves none implicit (texte_nom is « text » even
        # without text).
        g = json.loads(GRAMMAIRE.read_text(encoding="utf-8"))
        for c in g["commandes"]:
            # `gestes_lecture` is only written where a write command has read gestures (travail, bloc,
            # proposition). `principale` is only written on the main ones. `qui`, where there is a guard to
            # state. `voir`, where the help points to a topic (`agora aide <topic>`).
            self.assertEqual(set(c) - {"gestes_lecture", "principale", "qui", "voir", "en"},
                             {"nom", "famille", "resume", "args", "opts", "texte",
                              "texte_nom", "ecrit", "exemple", "alias", "cachee"}, c["nom"])
            # the length limits (`max`, `nombre_max`, `tronquer`) are only written where there is one, and
            # the English forms (`en`, `en_drapeaux`, `en_choix`) only where English differs.
            for a in c["args"]:
                self.assertEqual(len(set(a) - {"max", "en", "en_choix"}), 7, (c["nom"], a))
            for o in c["opts"]:
                self.assertEqual(len(set(o) - {"max", "nombre_max", "tronquer", "en", "en_drapeaux", "en_choix"}), 8, (c["nom"], o))

    def test_sujets_et_renvois(self):
        # the help topics (`agora aide rendu`) live at the first level, outside commands; a command's
        # `voir` points to one of them.
        g = json.loads(GRAMMAIRE.read_text(encoding="utf-8"))
        commands = {c["nom"] for c in g["commandes"]}
        sujets = {}
        for s in g["sujets"]:
            # `en` is only written where the English name differs (`rendu` / `rendering`).
            self.assertEqual(set(s) - {"en"}, {"nom", "resume", "lignes"}, s.get("nom"))
            self.assertTrue(s["nom"] and s["resume"], s)
            self.assertNotIn(s["nom"], commands)  # `agora help <name>` would be ambiguous
            self.assertNotIn(s.get("en"), commands)
            self.assertTrue(s["lignes"], s["nom"])
            for ligne in s["lignes"]:
                self.assertIsInstance(ligne, str)
                self.assertTrue(ligne.strip(), s["nom"])
            sujets[s["nom"]] = s
        self.assertIn("rendu", sujets)
        # Both names of a topic answer: the canonical English one and the French one.
        self.assertIs(K.topic_named("rendering"), K.topic_named("rendu"))
        self.assertEqual(K.topic_named("rendu"), sujets["rendu"])
        self.assertIsNone(K.topic_named("rien"))
        voirs = {c["nom"]: c["voir"] for c in g["commandes"] if "voir" in c}
        self.assertTrue(voirs)
        for nom, voir in voirs.items():
            self.assertIsInstance(voir, str)
            self.assertRegex(voir, r"^agora help \S+ \(", nom)
            self.assertIsNotNone(K.topic_named(voir.split()[2]), nom)


class CodeDInstallation(unittest.TestCase):
    T = datetime(2026, 10, 2, 9, 0, tzinfo=timezone.utc)

    def test_forme(self):
        c = R.new_code()
        self.assertEqual(len(c), 8)
        self.assertTrue(set(c) <= set(R.ALPHABET))
        self.assertEqual(R.canonical(R.show(c).lower().replace("-", " ")), c)
        self.assertEqual(len(R.digest(c)), 64)

    def test_preuve_negative_illisible(self):
        for brut in (None, "", "K7QM-2XP", "K7QM-2XPAA", "K0QM-2XPA", "K7QM-2XPI"):
            self.assertIsNone(R.canonical(brut), brut)

    def test_valable_puis_expire_puis_utilise(self):
        fin = self.T + timedelta(seconds=600)
        self.assertIsNone(R.refus(None, fin, self.T + timedelta(seconds=599)))
        self.assertEqual(R.refus(None, fin, fin), R.EXPIRE)              # exactly at 10 min
        self.assertEqual(R.refus("2026-10-02T09:01:00Z", fin, self.T), R.USED)
        # Used THEN expired: we say it was used.
        self.assertEqual(R.refus("2026-10-02T09:01:00Z", fin, fin), R.USED)

    def test_le_code_va_en_argument(self):
        c = R.commands("http://agora.local:7820", "K7QM2XPA")
        self.assertEqual(c["unix"], "curl -fsS http://agora.local:7820/v2/installer | sh -s -- K7QM-2XPA")
        self.assertNotIn("K7QM", c["windows"].split(")))")[0])


def manifeste(**kw):
    m = {"format": 1, "version": "0.1.0", "publie_le": "2026-10-02T09:00:00Z",
         "cle": "d7b3c78540a2b2f9",
         "cibles": {"linux-amd64": {"fichier": "agora-linux-amd64", "sha256": "a" * 64,
                                    "taille": 12, "signature": "c2ln"},
                    "windows-arm64": {"fichier": "agora-windows-arm64.exe",
                                      "sha256": "b" * 64, "taille": 3, "signature": "c2ln"}}}
    m.update(kw)
    return m


class Publication(unittest.TestCase):
    manifeste = staticmethod(manifeste)

    def test_message_signe(self):
        self.assertEqual(R.signed_message("0.1.0", "linux-amd64", "a" * 64),
                         b"agora-poste\n0.1.0\nlinux-amd64\n" + b"a" * 64 + b"\n")

    def test_cibles(self):
        self.assertEqual(len(R.TARGETS), 6)
        self.assertEqual(R.file_of("windows-amd64"), "agora-windows-amd64.exe")
        self.assertEqual(R.file_of("darwin-arm64"), "agora-darwin-arm64")

    def test_manifeste_servi(self):
        s = R.served_manifest(R.validate_manifest(self.manifeste(machines=["sentinel"])),
                              "http://agora.local:7820")
        self.assertEqual(s["cibles"]["linux-amd64"],
                         {"url": "http://agora.local:7820/v2/onboarding/agora/0.1.0/linux-amd64",
                          "sha256": "a" * 64, "taille": 12, "signature": "c2ln"})
        self.assertEqual(s["machines"], ["sentinel"])

    def test_preuve_negative_manifeste(self):
        mauvais = [
            self.manifeste(format=2), self.manifeste(version="../1"), self.manifeste(machines=[]),
            self.manifeste(cibles={}), self.manifeste(cibles={"plan9-amd64": {}}),
            self.manifeste(cibles={"linux-amd64": {"fichier": "../x", "sha256": "a" * 64,
                                                   "taille": 1, "signature": "s"}}),
            self.manifeste(cibles={"linux-amd64": {"fichier": "agora-linux-amd64",
                                                   "sha256": "A" * 64, "taille": 1,
                                                   "signature": "s"}}),
        ]
        for m in mauvais:
            with self.assertRaises(R.InvalidManifest):
                R.validate_manifest(m)

    def test_versions(self):
        for v in ("0.1.0", "1.20.3", "0.2.0-rc.1"):
            self.assertTrue(R.RE_VERSION.match(v), v)
        for v in ("..", "0.1", "0.1.0/..", "v0.1.0", "0.1.0-", "0.1.0\n"):
            self.assertFalse(R.RE_VERSION.match(v), v)


class Amorcage(unittest.TestCase):
    M = manifeste()

    def test_unix(self):
        s = R.script_unix("http://agora.local:7820", self.M)
        self.assertIn("  linux-amd64) sha='" + "a" * 64 + "' ;;", s)
        self.assertNotIn("b" * 64, s)                     # the Windows target is not there
        self.assertIn("sha256sum", s)
        self.assertIn('set -- --url "$URL" --code "$code"', s)
        self.assertIn('set -- --url "$URL"\n', s)

    def test_unix_rend_le_terminal(self):
        # `curl … | sh` gives the binary the script's pipe as input; it is the script that returns
        # /dev/tty if it opens, otherwise as is.
        s = R.script_unix("http://agora.local:7820", self.M)
        self.assertIn("if (: </dev/tty) 2>/dev/null; then", s)
        self.assertIn('exec "$dest/agora" installer "$@" </dev/tty', s)
        self.assertEqual(s.count("</dev/tty"), 2)         # the open test, the redirection
        fin = s.rstrip().splitlines()[-1]
        self.assertEqual(fin, 'exec "$dest/agora" installer "$@"')   # fallback: input unchanged
        self.assertLess(s.index("</dev/tty"), s.rindex(fin))

    def test_windows_sans_dev_tty(self):
        self.assertNotIn("/dev/tty", R.script_windows("http://agora.local:7820", self.M))

    def test_windows(self):
        s = R.script_windows("http://agora.local:7820", self.M)
        self.assertIn("'windows-arm64' = '" + "b" * 64 + "'", s)
        self.assertNotIn("a" * 64, s)
        # the name the binary reads (connector/internal/etat: exe + ".precedent")
        self.assertIn("'agora.exe.precedent'", s)
        self.assertNotIn("agora.precedent.exe", s)
        self.assertIn("$ProgressPreference = 'SilentlyContinue'", s)

    def test_sans_version(self):
        self.assertIn("exit 1", R.script_unix("http://agora.local:7820", None))

    def test_preuve_negative_adresse(self):
        for base in ("http://agora.local:7820", "http://192.168.1.10:7820", "https://agora.lan"):
            self.assertTrue(R.RE_BASE.match(base), base)
        for base in ("http://x';rm -rf ~;'", "http://a b", "file:///etc", "http://x/$(id)"):
            self.assertFalse(R.RE_BASE.match(base), base)


class ChoixDuPoste(unittest.TestCase):
    def test_lus(self):
        out = capsvc.read_host_choice({"claude-code": "confirme"}, {"/home/alice": "exclu"},
                                         {"anthropic:abc": "exclu"})
        self.assertEqual(out, [("outil", "claude-code", "confirme"),
                               ("racine", "/home/alice", "exclu"),
                               ("compte", "anthropic:abc", "exclu")])

    def test_preuve_negative(self):
        for kw in ({"outils": {"Claude Code": "confirme"}}, {"racines": {"home": "exclu"}},
                   {"racines": {"/a/../b": "exclu"}}, {"comptes": {"ab": "exclu"}},
                   {"outils": {"zcode": "detecte"}}):
            args = {"outils": {}, "racines": {}, "comptes": {}, **kw}
            with self.assertRaises(AgoraError, msg=kw):
                capsvc.read_host_choice(args["outils"], args["racines"], args["comptes"])


class Schema(unittest.TestCase):
    def test_v27(self):
        # the current version moved to 28 (v27 -> v28 migration, audit); this test only concerns the
        # table set up in v27, still present.
        self.assertGreaterEqual(schema.VERSION, 27)
        self.assertIn("installation_codes", schema.TABLES)
        self.assertIn("CREATE TABLE IF NOT EXISTS installation_codes", schema.full_sql())


if __name__ == "__main__":
    unittest.main()
