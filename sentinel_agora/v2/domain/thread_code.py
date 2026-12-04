"""Reversible obfuscation of thread numbers on `/api/…`.

Threads keep their incremental integer `threads.id` in the SQLite database and
on `/v2/…` (the `agora` CLI, Go connector, agents: no change, no migration). At
the `/api/…` boundary (the web interface and DevTools), every thread number
`1 <= tid < 100_000_000` is bijectively turned into a pseudo-random 9-digit
integer in `[100_000_000 .. 999_999_999]`:

- no incremental counter appears in `/fils/<code9>` URLs or in `/api/…` JSON
  responses (DevTools / network);
- the identifier remains an integer in JS (`< 10^9`), so nothing breaks in the
  front end;
- old bookmarks `/fils/<tid>` (`< 100_000_000`) are still accepted as input and
  rewritten to their 9-digit code.

Pure bijection: a 4-round Feistel network over 30 bits (two 15-bit halves,
HMAC-SHA256 round function) with cycle walking on the range
`0 .. 899_999_999`, shifted by `+ 100_000_000`.
"""

from __future__ import annotations

import hashlib
import hmac
import functools
import json
import os
import re
import secrets
from pathlib import Path
from typing import Any, Optional

MIN_CODE = 100_000_000
MAX_CODE = 999_999_999
PORT_RANGE = MAX_CODE - MIN_CODE + 1  # 900_000_000 (< 2^30 = 1_073_741_824)
_HIDDEN_15 = (1 << 15) - 1
_TURNS = 4

_KEY_MEMORY = hashlib.sha256(b"agora-code-fil-memoire-v1").digest()

# /v2/… paths carrying a thread number in their route segment.
_RE_THREAD_PATH = re.compile(
    r"^(/v2(?:/(?:ui|admin))?/threads/)(\d+)(/.*)?$"
)
# Query parameter `thread_id=<N>` (keeps the encoding of the rest of the query
# string).
_RE_THREAD_QS = re.compile(rb"((?:^|&)thread_id=)(\d+)(?=&|$)")

# JSON keys that always designate a thread number.
_KEYS_THREAD = frozenset(("thread_id", "refers_to", "premier_fil", "fil_id"))
# Container keys that may carry short thread objects `{id, sujet}` (or
# `{id, subject}` under the new contract).
_THREAD_CONTAINERS = frozenset(("fils", "ouverts", "fermes", "threads"))


def est_code(val: int) -> bool:
    """True if `val` is in the range of 9-digit obfuscated codes."""
    return isinstance(val, int) and not isinstance(val, bool) and MIN_CODE <= val <= MAX_CODE


def _turn(key_value: bytes, turn: int, half: int) -> int:
    msg = bytes((turn,)) + half.to_bytes(2, "big")
    digest = hmac.new(key_value, msg, hashlib.sha256).digest()
    return int.from_bytes(digest[:2], "big") & _HIDDEN_15


def _feistel_forward(x: int, key_value: bytes) -> int:
    gauche = (x >> 15) & _HIDDEN_15
    droite = x & _HIDDEN_15
    for t in range(_TURNS):
        gauche, droite = droite, gauche ^ _turn(key_value, t, droite)
    return (gauche << 15) | droite


def _feistel_backward(x: int, key_value: bytes) -> int:
    gauche = (x >> 15) & _HIDDEN_15
    droite = x & _HIDDEN_15
    for t in range(_TURNS - 1, -1, -1):
        gauche, droite = droite ^ _turn(key_value, t, gauche), gauche
    return (gauche << 15) | droite


@functools.lru_cache(maxsize=65536, typed=True)
def encode_id(tid: int, key_value: bytes) -> int:
    """Turns a `threads.id` (`1 <= tid < 100_000_000`) into a 9-digit code.
    Idempotent if already a code; leaves an out-of-range integer (`<= 0`)
    untouched. Memorized: one large response carries hundreds of numbers, and
    each costs several HMAC rounds."""
    if not isinstance(tid, int) or isinstance(tid, bool):
        return tid
    if tid <= 0 or est_code(tid) or tid >= MIN_CODE:
        return tid
    x = _feistel_forward(tid, key_value)
    while x >= PORT_RANGE:
        x = _feistel_forward(x, key_value)
    return MIN_CODE + x


def decode(val: int, key_value: bytes) -> int:
    """Recovers the original `threads.id` from a 9-digit code. An integer
    `< 100_000_000` (old bookmark) is returned as is."""
    if not isinstance(val, int) or isinstance(val, bool):
        return val
    if not est_code(val):
        return val
    x = _feistel_backward(val - MIN_CODE, key_value)
    while x >= PORT_RANGE:
        x = _feistel_backward(x, key_value)
    return x


def load_key(db_path: Optional[str]) -> bytes:
    """Loads or creates (mode 0600) `code_fil.cle` next to the SQLite database.
    For an in-memory database (`:memory:`), returns a deterministic key."""
    if not db_path or db_path == ":memory:":
        return _KEY_MEMORY
    fichier = Path(db_path).resolve().parent / "code_fil.cle"
    if fichier.exists():
        data = fichier.read_bytes()
        if len(data) >= 16:
            return data
    key_value = secrets.token_bytes(32)
    fichier.parent.mkdir(parents=True, exist_ok=True)
    try:
        fd = os.open(str(fichier), os.O_CREAT | os.O_EXCL | os.O_WRONLY, 0o600)
        try:
            os.write(fd, key_value)
        finally:
            os.close(fd)
        return key_value
    except FileExistsError:
        return fichier.read_bytes()


def decode_path(v2_path: str, key_value: bytes) -> str:
    """Decodes the thread number of a path `/v2/(ui/|admin/)?threads/<N>…`."""
    m = _RE_THREAD_PATH.match(v2_path)
    if not m:
        return v2_path
    n = int(m.group(2))
    if not est_code(n):
        return v2_path
    return f"{m.group(1)}{decode(n, key_value)}{m.group(3) or ''}"


def decode_query(qs: bytes, key_value: bytes) -> bytes:
    """Decodes `thread_id=<N>` in a raw query string (bytes)."""
    if not qs or b"thread_id=" not in qs:
        return qs

    def _repl(m: re.Match[bytes]) -> bytes:
        n = int(m.group(2))
        if not est_code(n):
            return m.group(0)
        return m.group(1) + str(decode(n, key_value)).encode("ascii")

    return _RE_THREAD_QS.sub(_repl, qs)


def _decode_obj(obj: Any, key_value: bytes) -> bool:
    edited = False
    if isinstance(obj, dict):
        for k, v in obj.items():
            if k in _KEYS_THREAD and isinstance(v, int) and est_code(v):
                obj[k] = decode(v, key_value)
                edited = True
            elif isinstance(v, (dict, list)):
                if _decode_obj(v, key_value):
                    edited = True
    elif isinstance(obj, list):
        for item in obj:
            if isinstance(item, (dict, list)) and _decode_obj(item, key_value):
                edited = True
    return edited


def decode_json_input(body: bytes, key_value: bytes) -> bytes:
    """Decodes `thread_id` / `refers_to` in an incoming JSON body on
    `/api/`."""
    if not body or (b"thread_id" not in body and b"refers_to" not in body and b"fil_id" not in body):
        return body
    try:
        data = json.loads(body)
    except (ValueError, UnicodeDecodeError):
        return body
    if not _decode_obj(data, key_value):
        return body
    return json.dumps(data, ensure_ascii=False, separators=(",", ":")).encode("utf-8")


def _is_thread_object(obj: dict, in_threads: bool) -> bool:
    if "thread_id" in obj:
        return False
    if "subject" in obj:
        return True
    if in_threads and "sujet" in obj:
        return True
    return False


def _coder_obj(obj: Any, key_value: bytes, in_threads: bool = False) -> bool:
    edited = False
    if isinstance(obj, dict):
        if "id" in obj and _is_thread_object(obj, in_threads):
            v = obj["id"]
            if isinstance(v, int) and not isinstance(v, bool) and 0 < v < MIN_CODE:
                obj["id"] = encode_id(v, key_value)
                edited = True
        for k, v in obj.items():
            if k in _KEYS_THREAD and isinstance(v, int) and not isinstance(v, bool) and 0 < v < MIN_CODE:
                obj[k] = encode_id(v, key_value)
                edited = True
            elif isinstance(v, (dict, list)):
                subthreads = k in _THREAD_CONTAINERS or (in_threads and k in ("ouverts", "fermes"))
                if _coder_obj(v, key_value, subthreads):
                    edited = True
    elif isinstance(obj, list):
        for item in obj:
            if isinstance(item, (dict, list)) and _coder_obj(item, key_value, in_threads):
                edited = True
    return edited


def encode_json_output(body: bytes, key_value: bytes) -> bytes:
    """Encodes every thread number of an outgoing JSON response on `/api/`."""
    if not body:
        return body
    try:
        data = json.loads(body)
    except (ValueError, UnicodeDecodeError):
        return body
    if not _coder_obj(data, key_value):
        return body
    return json.dumps(data, ensure_ascii=False, separators=(",", ":")).encode("utf-8")
