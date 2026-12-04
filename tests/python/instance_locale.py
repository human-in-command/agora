"""Tests that read the instance's `agora.yaml` (the local one, removed from the public export)
skip themselves when it is absent, so that the Open Source tree passes its suite without it.
"""

import unittest
from pathlib import Path

AGORA_YAML = Path(__file__).resolve().parents[2] / "agora.yaml"

avec_agora_yaml = unittest.skipUnless(
    AGORA_YAML.is_file(), "agora.yaml de l'instance absent (arbre de l'export public)")
