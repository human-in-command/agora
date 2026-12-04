"""A host's system.

The system is a property of the MACHINE, not of an installation (an installation
= one tool x one host): `machines.systeme`, as JSON. Two declarers, the latest
one wins (like the measured version):
- the session's hook shim (`systeme` in `POST /v2/sessions`);
- the host service (`systeme` in `PUT /v2/poste/installations`).

The shell is a property of the SESSION (Git Bash or PowerShell on the same
Windows host): `sessions.shell`, taken from the same `systeme.shell` field of
the shim.

Fields (all optional except `os`): `os` (`linux`, `darwin`, `windows`),
`version` (distribution or system version: "Ubuntu 24.04", "15.1", "11"),
`noyau` (kernel), `arch`, `wsl` (bool). Agora adds `source` (`hook` | `poste`)
and `mesure_le`.

Informative: an unreadable declaration never prevents the declaration of the
session or host; it is ignored (and reported in `ignored`).

Everything here is pure: no database, no file, no network (`test_systeme.py`).
"""

from __future__ import annotations

import re
from typing import Any, Mapping, Optional

SOURCES = ("hook", "poste")

RE_OS = re.compile(r"^[a-z][a-z0-9_-]{0,19}$")
# Short, sober text: no newline, no control character, nothing that could carry a
# secret or markup (never displayed other than as text).
RE_TEXT = re.compile(r"^[\w .,()+:/~#-]{1,100}$")
RE_SHELL = re.compile(r"^[A-Za-z0-9._+-]{1,40}$")
TEXTS = {"version": 60, "noyau": 100, "arch": 20}


def lire(data: Any) -> tuple[Optional[dict], Optional[str], list[str]]:
    """Validates a system declaration: returns `(systeme, shell, problemes)`.
    `systeme`: only the known, readable fields (without `source` or
    `mesure_le`, set by the caller), None if `os` is missing or unreadable;
    `shell`: that of the session, None if missing or unreadable; `problemes`:
    what was discarded, one line each. An unknown field is ignored silently (a
    newer client may say more)."""
    if data is None:
        return None, None, []
    if not isinstance(data, Mapping):
        return None, None, ["systeme : objet attendu"]
    problemes: list[str] = []
    out: dict[str, Any] = {}
    os_ = data.get("os")
    os_ = os_.strip().lower() if isinstance(os_, str) else os_
    if not isinstance(os_, str) or not RE_OS.match(os_):
        problemes.append(f"systeme.os : illisible ({str(os_)[:40]!r})")
    else:
        out["os"] = os_
    for field_name, max_value in TEXTS.items():
        v = data.get(field_name)
        if v is None:
            continue
        v = str(v).strip() if isinstance(v, (str, int, float)) else None
        if not v or len(v) > max_value or not RE_TEXT.match(v):
            problemes.append(f"systeme.{field_name} : texte court attendu ({max_value} caractères au plus)")
            continue
        out[field_name] = v.lower() if field_name == "arch" else v
    wsl = data.get("wsl")
    if wsl is not None:
        if isinstance(wsl, bool):
            out["wsl"] = wsl
        else:
            problemes.append("systeme.wsl : booléen attendu")
    shell = data.get("shell")
    if shell is not None:
        if isinstance(shell, str) and RE_SHELL.match(shell.strip()):
            shell = shell.strip()
        else:
            problemes.append("systeme.shell : nom de shell attendu (40 caractères au plus)")
            shell = None
    if "os" not in out:
        return None, shell, problemes
    return out, shell, problemes


def poser(systeme: dict, source: str, now_value: str) -> dict:
    """The shape stored in `machines.systeme`."""
    return {**systeme, "source": source, "mesure_le": now_value}


POWERSHELL_SHELLS = ("powershell", "pwsh")


def under_powershell(os_: Optional[str], shell: Optional[str]) -> bool:
    """Is the session writing from PowerShell? Its declared shell says so; on
    Windows an undeclared shell is one too (Cursor, IDE and CLI). PowerShell
    5.1 turns accents into "?" in a pipe to `agora`: the welcome sheet shows
    `--fichier` there."""
    if isinstance(shell, str) and shell.strip():
        nom = shell.strip().replace("\\", "/").rsplit("/", 1)[-1].lower()
        return nom.removesuffix(".exe") in POWERSHELL_SHELLS
    return os_ == "windows"
