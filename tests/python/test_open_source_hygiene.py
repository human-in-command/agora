"""Static Open Source guard: forbids any return of personal, professional or internal-host
specific data in the delivered code and tests (`sentinel_agora/`, `connector/`, `tests/`,
`agora.example.yaml`).
"""

import re
import sys
import unittest
from pathlib import Path

ICI = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ICI))

from sentinel_agora import naming  # noqa: E402
from sentinel_agora.v2.config import load_config  # noqa: E402
from sentinel_agora.v2.domain import installation as dinst  # noqa: E402
from sentinel_agora.v2.domain import passkeys as dp  # noqa: E402

# Patterns assembled in pieces so that this file does not trigger itself.
MOTIFS_INTERDITS: tuple[tuple[str, re.Pattern[str]], ...] = (
    ("domaine interne", re.compile(r"loud" + r"si\.org", re.IGNORECASE)),
    ("bundle interne", re.compile(r"org\.loud" + r"si", re.IGNORECASE)),
    ("chemin personnel", re.compile(r"/home/loud" + r"si", re.IGNORECASE)),
    ("nom personnel", re.compile(r"louis" + r"maistre", re.IGNORECASE)),
    ("organisation pro", re.compile(r"\bast" + r"ek\b", re.IGNORECASE)),
    ("forge pro", re.compile(r"forge-" + r"pro", re.IGNORECASE)),
    ("projet pro", re.compile(r"fin" + r"ops", re.IGNORECASE)),
    ("url lan en dur", re.compile(r"sentinel:7820", re.IGNORECASE)),
    ("ip lan en dur", re.compile(r"192\.168\.1\.159")),
    ("cle ed25519 en dur", re.compile(r"y1pd18MkRFlx9OzuspzkVp6txCV7iB4WBcb0i4wJg\+4=")),
    ("compteur prod perso (117k)", re.compile(r"\b117[\s,.\u00a0]?7\d\d\b|\b117k\b", re.IGNORECASE)),
    ("compteur prod perso (pic)", re.compile(r"\b7[\s,.\u00a0]?849\b|\b3[\s,.\u00a0]?972\b")),
)

DOSSIERS_SCANNES = ("sentinel_agora", "connector", "tests", "site")
FICHIERS_SCANNES = ("agora.example.yaml", "README.md", "ARCHITECTURE.md", "SECURITY.md", "CONTRIBUTING.md")
IGNORES = (
    "sentinel_agora/v2/static/vendor/",
    "tests/python/test_open_source_hygiene.py",
)


class HygieneOpenSource(unittest.TestCase):

    def test_aucune_donnee_personnelle_dans_code_et_tests(self):
        trouves = []
        fichiers = [ICI / f for f in FICHIERS_SCANNES if (ICI / f).is_file()]
        for d in DOSSIERS_SCANNES:
            racine = ICI / d
            if racine.is_dir():
                fichiers.extend(p for p in sorted(racine.rglob("*")) if p.is_file())
        for chemin in fichiers:
            rel = chemin.relative_to(ICI).as_posix()
            if any(rel.startswith(ig) for ig in IGNORES):
                continue
            if "__pycache__/" in rel or rel.endswith((".pyc", ".png", ".woff2", ".ico")):
                continue
            brut = chemin.read_bytes()
            if b"\x00" in brut[:4096]:
                continue
            texte = brut.decode("utf-8", errors="replace")
            for idx, ligne in enumerate(texte.splitlines(), 1):
                for libelle, rx in MOTIFS_INTERDITS:
                    if rx.search(ligne):
                        trouves.append(f"{rel}:{idx} [{libelle}] : {ligne.strip()[:100]}")
                        break
        self.assertEqual(trouves, [], "Marqueurs personnels trouvés :\n" + "\n".join(trouves[:30]))

    def test_agora_example_yaml_est_valide_et_generique(self):
        exemple = ICI / "agora.example.yaml"
        self.assertTrue(exemple.is_file(), "agora.example.yaml manquant")
        cfg = load_config(str(exemple))
        self.assertEqual(cfg.interface.passkey_rp_id, "")
        self.assertEqual(cfg.interface.url_publique, "")
        self.assertEqual(cfg.poste.cle_publique, "")
        self.assertEqual(cfg.naming.repo_aliases, {})

    def test_naming_alias_vide_par_defaut_et_configurable(self):
        orig = dict(naming.ALIAS_REPOSITORIES)
        try:
            naming.configure_aliases({})
            self.assertEqual(naming.normalize_repository("sentinel"), "sentinel")
            naming.configure_aliases({"old_repo": "new-repo"})
            self.assertEqual(naming.normalize_repository("Old_Repo"), "new-repo")
        finally:
            naming.configure_aliases(orig)

    def test_passkey_indisponible_generique(self):
        err_sans = dp.unavailable("")
        self.assertNotIn("loud", err_sans.body["why"].lower())
        self.assertIn("passkey_rp_id", err_sans.body["why"])
        err_avec = dp.unavailable("agora.example.com")
        self.assertIn("agora.example.com", err_avec.body["why"])
        self.assertIn("https://agora.example.com", err_avec.body["what_to_do"])

    def test_manifeste_accepte_cle_publique_valide_et_refuse_invalide(self):
        import base64
        cle_ok = base64.b64encode(b"k" * 32).decode()
        base = {
            "format": 1, "version": "1.0.0", "publie_le": "2026-11-27T00:00:00Z",
            "cle": "0123456789abcdef",
            "cibles": {"linux-amd64": {
                "fichier": "agora-linux-amd64",
                "sha256": "a" * 64, "taille": 1024, "signature": "sig==",
            }},
        }
        self.assertEqual(dinst.validate_manifest({**base, "cle_publique": cle_ok})["cle_publique"], cle_ok)
        with self.assertRaises(dinst.InvalidManifest):
            dinst.validate_manifest({**base, "cle_publique": "not-32-bytes"})


if __name__ == "__main__":
    unittest.main()
