"""The word list used to compose internal names the same way everywhere.

`lexicon.json` maps one old word to one new word. `compose` drafts the new
spelling of an identifier word by word, keeping its style (snake, SCREAMING,
Pascal, camel) and leading underscores. It does not reorder words: the draft is
reviewed before it goes into a rename map. Words it does not know are reported
and kept, so a lot extends the list as it meets them. English words that are not
listed are reported too; list them as `word: word` if they recur.
"""

from __future__ import annotations

import json
import re
from functools import lru_cache
from pathlib import Path

PATH = Path(__file__).with_name("lexicon.json")


@lru_cache(maxsize=None)
def load(path: Path = PATH) -> dict[str, str]:
    return json.loads(path.read_text(encoding="utf-8"))


def split(identifier: str) -> list[str]:
    return [w for w in re.split(r"_+|(?<=[a-z0-9])(?=[A-Z])|(?<=[A-Z])(?=[A-Z][a-z])",
                                identifier) if w]


def compose(identifier: str) -> tuple[str, list[str]]:
    """`(draft, unknown words)`."""
    lead = identifier[:len(identifier) - len(identifier.lstrip("_"))]
    tail = identifier[len(identifier.rstrip("_")):] if identifier.strip("_") else ""
    core = identifier.strip("_")
    unknown, translated = [], []
    table = load()
    for word in split(core):
        low = word.lower()
        if low in table:
            translated.append(table[low])
        else:
            translated.append(low)
            if not low.isdigit():
                unknown.append(low)
    if core.isupper():
        draft = "_".join(translated).upper()
    elif "_" in core or core.islower():
        draft = "_".join(translated)
    else:
        parts = [p for t in translated for p in t.split("_")]
        draft = "".join(p.capitalize() for p in parts)
        if core[:1].islower():
            draft = draft[:1].lower() + draft[1:]
    return lead + draft + tail, unknown
