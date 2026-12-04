"""The capability vocabulary: reading and validation of the versioned file, kept
as module state at startup. Split out of `services/capabilities.py`.

`use()` is called once by `create_app`, after `contexte.definir`; if it is
invalid, the service refuses to start.

Module state, not injected: `vocabulaire()` is called from many services that
have neither the configuration nor a request at hand (the validations of
`inventaire.py`, `postes.py`, `effectives.py`…). Parameter injection would
require passing the vocabulary through all those calls, well beyond the scope
of that step. It is NOT the same need as `contexte`: `contexte` carries the raw
configuration, while this one caches a DERIVED object (read once, validated,
built) that is costly to rebuild on each call; `window_s` (the pulse window,
read by `effectives.reveil_de`) does not have that reason: it is only a number
of the configuration, read directly on `contexte`.
"""

from __future__ import annotations

from pathlib import Path
from typing import Optional

import yaml

from ... import context
from ...domain import capabilities as dc

DEFAULT_VOCABULARY = Path(__file__).resolve().parent.parent.parent / "capacites.yaml"

_vocabulary: Optional[dc.Vocabulary] = None


def read_file(file_path: Optional[str] = None) -> dc.Vocabulary:
    """Reads and validates the vocabulary file (raises `VocabulaireInvalide`)."""
    path = Path(file_path) if file_path else DEFAULT_VOCABULARY
    try:
        with open(path, encoding="utf-8") as f:
            data = yaml.safe_load(f)
    except (OSError, yaml.YAMLError) as e:
        raise dc.InvalidVocabulary(
            f"vocabulaire des capacites illisible ({path}) : {e}") from None
    return dc.load_vocabulary(data)


def use() -> dc.Vocabulary:
    """At startup: the vocabulary of the current configuration
    (`capacites.catalogue`, empty: that of the repository).
    """
    global _vocabulary
    voc = read_file(context.current().capacites.catalogue or None)
    _vocabulary = voc
    return voc


def vocabulary_value() -> dc.Vocabulary:
    global _vocabulary
    if _vocabulary is None:
        _vocabulary = read_file()
    return _vocabulary


def window_s() -> float:
    """The pulse window (`pulse.window_s`): the deduced wake-up depends on it
    (`effectives.reveil_de`).
    """
    return float(context.current().pulse.window_s)
